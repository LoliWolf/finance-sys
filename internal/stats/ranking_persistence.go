package stats

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/evaluation"
)

// Defaults of the rolling predictive test: rank on two weeks of closed
// outcomes, test on the next week, roll weekly, and require three samples per
// blogger in each period.
const (
	DefaultPersistenceRankDays   = 10
	DefaultPersistenceTestDays   = 5
	DefaultPersistenceStepDays   = 5
	DefaultPersistenceMinSamples = 3
	maxPersistenceDays           = 120
)

// persistenceMetrics pairs each ranking score with the test-period outcome
// it is supposed to predict.
var persistenceMetrics = []string{"win_rate", "win_rate_shrunk", "excess_return", "excess_return_shrunk"}

// RankingPersistence runs the rolling predictive test. Every fold ranks
// bloggers only on outcomes already known when its test period starts (their
// window closed during the ranking period), then checks the recommendations
// entering during the test period. Folds are aligned to the latest test
// period whose windows have all closed.
func (s *Service) RankingPersistence(ctx context.Context, filter Filter, params RankingPersistenceParams) (*RankingPersistenceResponse, error) {
	for name, value := range map[string]int{"rank_days": params.RankDays, "test_days": params.TestDays, "step_days": params.StepDays} {
		if value < 1 || value > maxPersistenceDays {
			return nil, fmt.Errorf("%w: %s must be between 1 and %d", ErrInvalidFilter, name, maxPersistenceDays)
		}
	}
	if filter.MinSampleCount < 1 {
		filter.MinSampleCount = DefaultPersistenceMinSamples
	}
	filter = s.normalizeFilter(filter)
	filter.Status = string(evaluation.StatusReady)
	benchmark, _, err := s.benchmarkChoice(filter)
	if err != nil {
		return nil, err
	}
	rows, err := s.metricRows(ctx, filter)
	if err != nil {
		return nil, err
	}
	response := &RankingPersistenceResponse{
		WindowDays: filter.WindowDays, RankDays: params.RankDays, TestDays: params.TestDays, StepDays: params.StepDays,
		MinSampleCount: filter.MinSampleCount, Source: filter.Source, BenchmarkTSCode: benchmark,
		Summaries: []RankingPersistenceSummary{}, Folds: []RankingPersistenceFold{},
	}
	axis, err := s.persistenceAxis(ctx, rows)
	if err != nil {
		return nil, err
	}
	position := make(map[time.Time]int, len(axis))
	for index, date := range axis {
		position[date] = index
	}
	byEntry, byExit := make([][]int, len(axis)), make([][]int, len(axis))
	latest := -1
	for index, row := range rows {
		if row.EntryDate == nil || row.ExitDate == nil {
			continue
		}
		entry, entryOK := position[dateOnlyUTC(*row.EntryDate)]
		exit, exitOK := position[dateOnlyUTC(*row.ExitDate)]
		if !entryOK || !exitOK {
			// Only an HK row can enter or exit on a day A-shares were closed.
			continue
		}
		byEntry[entry] = append(byEntry[entry], index)
		byExit[exit] = append(byExit[exit], index)
		latest = max(latest, exit)
	}
	// The last test entry closes WindowDays-1 sessions after it enters.
	var starts []int
	for start := latest - params.TestDays - filter.WindowDays + 2; start-params.RankDays >= 0; start -= params.StepDays {
		starts = append(starts, start)
	}
	sort.Ints(starts)
	for _, start := range starts {
		ranking := groupPersistenceRows(rows, byExit[start-params.RankDays:start])
		test := groupPersistenceRows(rows, byEntry[start:start+params.TestDays])
		fold := RankingPersistenceFold{
			RankFrom: axis[start-params.RankDays].Format(time.DateOnly), RankTo: axis[start-1].Format(time.DateOnly),
			TestFrom: axis[start].Format(time.DateOnly), TestTo: axis[start+params.TestDays-1].Format(time.DateOnly),
		}
		fold.Metrics = persistenceFoldMetrics(ranking, test, filter.MinSampleCount)
		response.Folds = append(response.Folds, fold)
	}
	for index, metric := range persistenceMetrics {
		response.Summaries = append(response.Summaries, summarizePersistence(metric, response.Folds, index))
	}
	return response, nil
}

// persistenceAxis lists the market sessions spanned by the rows: the default
// benchmark's quote dates plus every entry and exit date, so a benchmark gap
// cannot drop a session that recommendations traded. HK rows fall onto this
// A-share axis without adding their own sessions to it.
func (s *Service) persistenceAxis(ctx context.Context, rows []metricRow) ([]time.Time, error) {
	seen := make(map[time.Time]struct{})
	var first, last time.Time
	for _, row := range rows {
		if isHKTSCode(row.TSCode) {
			continue
		}
		for _, value := range []*time.Time{row.EntryDate, row.ExitDate} {
			if value == nil {
				continue
			}
			date := dateOnlyUTC(*value)
			seen[date] = struct{}{}
			if first.IsZero() || date.Before(first) {
				first = date
			}
			if date.After(last) {
				last = date
			}
		}
	}
	if first.IsZero() {
		return nil, nil
	}
	if tsCode, _, err := s.benchmarkChoice(Filter{}); err != nil {
		return nil, err
	} else if tsCode != "" {
		quotes, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, s.db, tsCode, configuredQuoteSource(s.runtime), first, last)
		if err != nil {
			return nil, fmt.Errorf("load trading sessions from %s: %w", tsCode, err)
		}
		for _, quote := range quotes {
			seen[dateOnlyUTC(quote.TradeDate)] = struct{}{}
		}
	}
	axis := make([]time.Time, 0, len(seen))
	for date := range seen {
		axis = append(axis, date)
	}
	sort.Slice(axis, func(i, j int) bool { return axis[i].Before(axis[j]) })
	return axis, nil
}

func groupPersistenceRows(rows []metricRow, buckets [][]int) map[int64]*shrinkageGroup {
	groups := make(map[int64]*shrinkageGroup)
	for _, bucket := range buckets {
		for _, index := range bucket {
			row := rows[index]
			group := groups[row.BloggerID]
			if group == nil {
				group = &shrinkageGroup{}
				groups[row.BloggerID] = group
			}
			group.evaluated++
			if row.WinFlag != nil && *row.WinFlag {
				group.wins++
			}
			if row.ExcessReturnRatio != nil {
				group.excess = append(group.excess, *row.ExcessReturnRatio)
			}
		}
	}
	return groups
}

// persistenceFoldMetrics scores qualifying bloggers on the ranking period and
// pairs each score with the test-period outcome, in persistenceMetrics order.
// The shrinkage priors come from every blogger of the ranking period.
func persistenceFoldMetrics(ranking map[int64]*shrinkageGroup, test map[int64]*shrinkageGroup, minimum int) []RankingPersistenceMetric {
	bloggerIDs := make([]int64, 0, len(ranking))
	for bloggerID := range ranking {
		bloggerIDs = append(bloggerIDs, bloggerID)
	}
	sort.Slice(bloggerIDs, func(i, j int) bool { return bloggerIDs[i] < bloggerIDs[j] })
	groups := make([]shrinkageGroup, 0, len(bloggerIDs))
	for _, bloggerID := range bloggerIDs {
		groups = append(groups, *ranking[bloggerID])
	}
	prior := estimateShrinkage(groups)

	before := make([][]float64, len(persistenceMetrics))
	after := make([][]float64, len(persistenceMetrics))
	for _, bloggerID := range bloggerIDs {
		ranked, tested := ranking[bloggerID], test[bloggerID]
		if tested == nil {
			continue
		}
		if ranked.evaluated >= minimum && tested.evaluated >= minimum {
			outcome := ratio(tested.wins, tested.evaluated)
			before[0], after[0] = append(before[0], ratio(ranked.wins, ranked.evaluated)), append(after[0], outcome)
			before[1], after[1] = append(before[1], prior.shrunkWinRate(ranked.wins, ranked.evaluated)), append(after[1], outcome)
		}
		if len(ranked.excess) >= minimum && len(tested.excess) >= minimum {
			outcome := average(tested.excess)
			before[2], after[2] = append(before[2], average(ranked.excess)), append(after[2], outcome)
			before[3], after[3] = append(before[3], *prior.shrunkExcess(ranked.excess)), append(after[3], outcome)
		}
	}
	metrics := make([]RankingPersistenceMetric, 0, len(persistenceMetrics))
	for index, metric := range persistenceMetrics {
		metrics = append(metrics, persistenceMetric(metric, before[index], after[index]))
	}
	return metrics
}

// persistenceMetric ranks bloggers on the before values and reports the rank
// correlation with the after values plus the after-period mean of the top and
// bottom thirds by the before ranking.
func persistenceMetric(metric string, before []float64, after []float64) RankingPersistenceMetric {
	result := RankingPersistenceMetric{Metric: metric, BloggerCount: len(before)}
	if len(after) > 0 {
		value := average(after)
		result.AllAfter = &value
	}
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

// summarizePersistence pools metric index over the folds where a correlation
// could be computed.
func summarizePersistence(metric string, folds []RankingPersistenceFold, index int) RankingPersistenceSummary {
	summary := RankingPersistenceSummary{Metric: metric}
	var correlations, tops, bottoms, spreads, alls []float64
	bloggers := 0
	for _, fold := range folds {
		value := fold.Metrics[index]
		if value.RankCorrelation == nil {
			continue
		}
		correlations = append(correlations, *value.RankCorrelation)
		bloggers += value.BloggerCount
		if *value.RankCorrelation > 0 {
			if value.SignificanceThreshold != nil && *value.RankCorrelation >= *value.SignificanceThreshold {
				summary.SignificantPositive++
			}
		} else if value.SignificanceThreshold != nil && *value.RankCorrelation <= -*value.SignificanceThreshold {
			summary.SignificantNegative++
		}
		if value.TopThirdAfter != nil && value.BottomThirdAfter != nil {
			tops = append(tops, *value.TopThirdAfter)
			bottoms = append(bottoms, *value.BottomThirdAfter)
			spreads = append(spreads, *value.TopThirdAfter-*value.BottomThirdAfter)
		}
		if value.AllAfter != nil {
			alls = append(alls, *value.AllAfter)
		}
	}
	summary.FoldCount = len(correlations)
	if summary.FoldCount == 0 {
		return summary
	}
	summary.MeanBloggerCount = round(float64(bloggers)/float64(summary.FoldCount), 2)
	meanCorrelation := average(correlations)
	summary.MeanCorrelation = &meanCorrelation
	positive := 0
	for _, value := range correlations {
		if value > 0 {
			positive++
		}
	}
	share := ratio(positive, summary.FoldCount)
	summary.PositiveShare = &share
	summary.CorrelationT = tStatistic(correlations)
	if summary.FoldCount >= 2 {
		threshold := round(studentT975(summary.FoldCount-1), 4)
		summary.TThreshold = &threshold
	}
	if len(spreads) > 0 {
		top, bottom := average(tops), average(bottoms)
		summary.MeanTopThirdAfter, summary.MeanBottomThirdAfter = &top, &bottom
		summary.SpreadT = tStatistic(spreads)
	}
	if len(alls) > 0 {
		all := average(alls)
		summary.MeanAllAfter = &all
	}
	return summary
}

// tStatistic is the one-sample t statistic of the mean against zero; nil with
// fewer than two values or no spread.
func tStatistic(values []float64) *float64 {
	if len(values) < 2 {
		return nil
	}
	mean := rawMean(values)
	squares := 0.0
	for _, value := range values {
		squares += (value - mean) * (value - mean)
	}
	deviation := math.Sqrt(squares / float64(len(values)-1))
	if deviation == 0 {
		return nil
	}
	value := round(mean/(deviation/math.Sqrt(float64(len(values)))), 4)
	return &value
}
