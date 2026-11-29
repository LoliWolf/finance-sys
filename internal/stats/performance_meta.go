package stats

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/evaluation"
)

func (s *Service) PerformanceMeta(ctx context.Context) (*PerformanceMeta, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	defaults := s.normalizeFilter(Filter{})
	performance := cfg.Evaluation.RecommendationPerformance
	meta := &PerformanceMeta{
		Windows:               configuredWindows(s.runtime),
		DefaultWindowDays:     defaults.WindowDays,
		DefaultMinSampleCount: defaults.MinSampleCount,
		DefaultSort:           defaults.Sort,
		Sorts:                 append([]string(nil), config.RankingSorts...),
		BenchmarkTSCode:       performance.BenchmarkTSCode,
		QuoteSource:           configuredQuoteSource(s.runtime),
		CalcVersion:           performance.CalcVersion,
	}
	if meta.BenchmarkTSCode != "" {
		security, err := dal.SecurityMasters.QueryByTSCode(ctx, s.db, meta.BenchmarkTSCode)
		if err != nil && !errors.Is(err, dal.ErrNotFound) {
			return nil, err
		}
		if security != nil {
			meta.BenchmarkName = security.Name
		}
	}
	return meta, nil
}

type persistenceHalves struct {
	name        string
	institution string
	before      aggregate
	after       aggregate
}

// RankingPersistence splits the READY samples of one window at splitDate (by
// recommendation date, default the midpoint of the samples' date range) and
// asks whether ranking bloggers on the earlier half predicts the later half.
// Only bloggers with at least the minimum sample count in both halves count.
func (s *Service) RankingPersistence(ctx context.Context, filter Filter, splitDate *time.Time) (*RankingPersistenceResponse, error) {
	filter = s.normalizeFilter(filter)
	filter.Status = string(evaluation.StatusReady)
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	response := &RankingPersistenceResponse{
		WindowDays:     filter.WindowDays,
		MinSampleCount: filter.MinSampleCount,
		Metrics:        []RankingPersistenceMetric{},
		Bloggers:       []RankingPersistenceBlogger{},
	}
	if len(rows) == 0 {
		return response, nil
	}
	first, last := rows[0].RecommendDate, rows[0].RecommendDate
	for _, row := range rows[1:] {
		if row.RecommendDate.Before(first) {
			first = row.RecommendDate
		}
		if row.RecommendDate.After(last) {
			last = row.RecommendDate
		}
	}
	split := dateOnlyUTC(first.Add(last.Sub(first) / 2))
	if splitDate != nil {
		split = dateOnlyUTC(*splitDate)
	}
	response.SplitDate = split.Format(time.DateOnly)
	response.BeforeFrom = dateOnlyUTC(first).Format(time.DateOnly)
	response.AfterTo = dateOnlyUTC(last).Format(time.DateOnly)

	grouped := make(map[int64]*persistenceHalves)
	for _, row := range rows {
		entry := grouped[row.BloggerID]
		if entry == nil {
			entry = &persistenceHalves{name: row.BloggerName, institution: row.Institution}
			grouped[row.BloggerID] = entry
		}
		if dateOnlyUTC(row.RecommendDate).Before(split) {
			addMetric(&entry.before, row)
		} else {
			addMetric(&entry.after, row)
		}
	}
	minimum := filter.MinSampleCount
	if minimum < 1 {
		minimum = 1
	}
	var winBefore, winAfter, excessBefore, excessAfter []float64
	for bloggerID, entry := range grouped {
		if entry.before.evaluatedCount < minimum || entry.after.evaluatedCount < minimum {
			continue
		}
		item := RankingPersistenceBlogger{
			BloggerID:   bloggerID,
			BloggerName: entry.name,
			Institution: entry.institution,
			Before:      persistencePeriod(entry.before),
			After:       persistencePeriod(entry.after),
		}
		response.Bloggers = append(response.Bloggers, item)
	}
	sort.SliceStable(response.Bloggers, func(i, j int) bool {
		if response.Bloggers[i].Before.WinRate != response.Bloggers[j].Before.WinRate {
			return response.Bloggers[i].Before.WinRate > response.Bloggers[j].Before.WinRate
		}
		return response.Bloggers[i].BloggerID < response.Bloggers[j].BloggerID
	})
	for _, item := range response.Bloggers {
		winBefore = append(winBefore, item.Before.WinRate)
		winAfter = append(winAfter, item.After.WinRate)
		if item.Before.ExcessSampleCount >= minimum && item.After.ExcessSampleCount >= minimum {
			excessBefore = append(excessBefore, *item.Before.AvgExcessReturnRatio)
			excessAfter = append(excessAfter, *item.After.AvgExcessReturnRatio)
		}
	}
	response.Metrics = append(response.Metrics,
		persistenceMetric("win_rate", winBefore, winAfter),
		persistenceMetric("excess_return", excessBefore, excessAfter),
	)
	return response, nil
}

func persistencePeriod(values aggregate) RankingPersistencePeriod {
	period := RankingPersistencePeriod{
		EvaluatedCount:    values.evaluatedCount,
		WinRate:           ratio(values.winCount, values.evaluatedCount),
		ExcessSampleCount: len(values.excess),
	}
	if len(values.excess) > 0 {
		value := average(values.excess)
		period.AvgExcessReturnRatio = &value
	}
	return period
}

// persistenceMetric ranks bloggers on the before values and reports the rank
// correlation with the after values plus the after-period mean of the top and
// bottom thirds by the before ranking.
func persistenceMetric(metric string, before []float64, after []float64) RankingPersistenceMetric {
	result := RankingPersistenceMetric{Metric: metric, BloggerCount: len(before)}
	result.RankCorrelation = spearman(before, after)
	if len(before) >= 3 {
		threshold := round(z975/math.Sqrt(float64(len(before)-1)), 6)
		result.SignificanceThreshold = &threshold
		order := make([]int, len(before))
		for index := range order {
			order[index] = index
		}
		sort.SliceStable(order, func(i, j int) bool { return before[order[i]] > before[order[j]] })
		third := len(order) / 3
		top, bottom := make([]float64, 0, third), make([]float64, 0, third)
		for position := 0; position < third; position++ {
			top = append(top, after[order[position]])
			bottom = append(bottom, after[order[len(order)-1-position]])
		}
		topValue, bottomValue := average(top), average(bottom)
		result.TopThirdAfter, result.BottomThirdAfter = &topValue, &bottomValue
	}
	return result
}

func dateOnlyUTC(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
