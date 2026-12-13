package stats

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/dal"
	"finance-sys/internal/evaluation"
)

// marketOpenMinute is 09:30 in minutes after midnight, Asia/Shanghai: a
// signal sent earlier can still be bought at that session's open.
const marketOpenMinute = 9*60 + 30

// SignalPosition is one signal item, bought at the first opening auction
// after it went out and held for a fixed number of sessions.
type SignalPosition struct {
	Group  string
	Day    time.Time // signal day, date only
	SentAt time.Time // send time, in the digest's time zone
	TSCode string
	Name   string
	// Detail marks positions listed one by one in the daily breakdown.
	Detail bool
}

// SignalGroup names one group of positions in report order. BaseKey, when
// set, names the group it was cut from, to compare the two day by day.
type SignalGroup struct {
	Key     string
	Label   string
	BaseKey string
}

type SignalWindowStats struct {
	WindowDays int `json:"window_days"`
	// SampleCount positions closed the window with complete quotes; pending
	// ones have not reached the exit session, missing ones lack quotes.
	SampleCount          int      `json:"sample_count"`
	PendingCount         int      `json:"pending_count"`
	MissingCount         int      `json:"missing_count"`
	WinCount             int      `json:"win_count"`
	WinRate              *float64 `json:"win_rate"`
	AvgReturnRatio       *float64 `json:"avg_return_ratio"`
	MedianReturnRatio    *float64 `json:"median_return_ratio"`
	ExcessSampleCount    int      `json:"excess_sample_count"`
	AvgExcessReturnRatio *float64 `json:"avg_excess_return_ratio"`
	BeatRate             *float64 `json:"beat_rate"`
}

type SignalCurvePoint struct {
	Date      string  `json:"date"`
	Equity    float64 `json:"equity"`
	Positions int     `json:"positions"`
}

type SignalItemOutcome struct {
	TSCode string `json:"ts_code"`
	Name   string `json:"name"`
	// EntryDate is the session bought at the open; empty when none came yet.
	EntryDate            string   `json:"entry_date"`
	ReturnRatio          *float64 `json:"return_ratio"`
	ExcessReturnRatio    *float64 `json:"excess_return_ratio"`
	Status               string   `json:"status"`
	BenchmarkReturnRatio *float64 `json:"benchmark_return_ratio"`
}

// SignalDayStats summarizes one group's signals of one day over the holding
// period; Items lists them when the group is listed in detail.
type SignalDayStats struct {
	Date                 string              `json:"date"`
	ItemCount            int                 `json:"item_count"`
	SampleCount          int                 `json:"sample_count"`
	AvgReturnRatio       *float64            `json:"avg_return_ratio"`
	AvgExcessReturnRatio *float64            `json:"avg_excess_return_ratio"`
	Items                []SignalItemOutcome `json:"items,omitempty"`
}

type SignalGroupReport struct {
	Key        string              `json:"key"`
	Label      string              `json:"label"`
	SignalDays int                 `json:"signal_days"`
	ItemCount  int                 `json:"item_count"`
	Windows    []SignalWindowStats `json:"windows"`
	Curve      []SignalCurvePoint  `json:"curve"`
	Days       []SignalDayStats    `json:"days"`
	BaseKey    string              `json:"base_key,omitempty"`
	// Versus compares the group with its base, one entry per window.
	Versus []SignalVersusStats `json:"versus,omitempty"`
}

// SignalVersusStats compares a group with the base it was cut from on the
// signal days both have closed windows: the mean, over those days, of the
// group's average return minus the base's, with its 95% interval. The group
// is a subset of its base bought at the same opens, so the difference is
// what the cut added; a day's market move cancels out.
type SignalVersusStats struct {
	WindowDays int      `json:"window_days"`
	DayCount   int      `json:"day_count"`
	AvgDiff    *float64 `json:"avg_diff"`
	DiffLower  *float64 `json:"diff_lower"`
	DiffUpper  *float64 `json:"diff_upper"`
}

type SignalOutcomeReport struct {
	BenchmarkTSCode string              `json:"benchmark_ts_code"`
	LatestSession   string              `json:"latest_session"`
	HoldDays        int                 `json:"hold_days"`
	Windows         []int               `json:"windows"`
	Groups          []SignalGroupReport `json:"groups"`
	BenchmarkCurve  []SignalCurvePoint  `json:"benchmark_curve"`
}

// Position outcome statuses.
const (
	SignalOutcomeReady   = "READY"
	SignalOutcomePending = "PENDING"
	SignalOutcomeMissing = "MISSING"
)

// SignalOutcomes prices every position like the recommendation evaluation
// prices a window: buy at the entry session's open, sell at the ex-rights
// adjusted close windowDays sessions later, compared with the benchmark over
// the same sessions. The market sessions are the default benchmark's quote
// dates. The equity curve holds every position for holdDays sessions with
// equal weight across the positions open each session.
func (s *Service) SignalOutcomes(ctx context.Context, positions []SignalPosition, groups []SignalGroup, windows []int, holdDays int, benchmark string) (*SignalOutcomeReport, error) {
	axisCode, _, err := s.benchmarkChoice(Filter{})
	if err != nil {
		return nil, err
	}
	if axisCode == "" {
		return nil, fmt.Errorf("evaluation.recommendation_performance.benchmark_ts_code is required to know the market sessions")
	}
	benchmarkCode, _, err := s.benchmarkChoice(Filter{Benchmark: benchmark})
	if err != nil {
		return nil, err
	}
	report := &SignalOutcomeReport{BenchmarkTSCode: benchmarkCode, HoldDays: holdDays, Windows: windows, Groups: []SignalGroupReport{}, BenchmarkCurve: []SignalCurvePoint{}}
	first := time.Time{}
	for _, position := range positions {
		if first.IsZero() || position.Day.Before(first) {
			first = position.Day
		}
	}
	source := configuredQuoteSource(s.runtime)
	var sessions []time.Time
	quotes := map[string]map[time.Time]evaluation.Quote{}
	if !first.IsZero() {
		axis, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, s.db, axisCode, source, first, time.Time{})
		if err != nil {
			return nil, fmt.Errorf("load market sessions from %s: %w", axisCode, err)
		}
		for _, quote := range axis {
			sessions = append(sessions, dateOnlyUTC(quote.TradeDate))
		}
		if len(sessions) > 0 {
			codes := map[string]struct{}{strings.ToUpper(benchmarkCode): {}}
			for _, position := range positions {
				codes[strings.ToUpper(position.TSCode)] = struct{}{}
			}
			list := make([]string, 0, len(codes))
			for code := range codes {
				list = append(list, code)
			}
			sort.Strings(list)
			models, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodesRange(ctx, s.db, list, source, sessions[0], sessions[len(sessions)-1])
			if err != nil {
				return nil, fmt.Errorf("load signal quotes: %w", err)
			}
			for _, model := range models {
				code := strings.ToUpper(model.TSCode)
				if quotes[code] == nil {
					quotes[code] = map[time.Time]evaluation.Quote{}
				}
				quotes[code][dateOnlyUTC(model.TradeDate)] = evaluation.Quote{TradeDate: model.TradeDate, Open: model.OpenPrice, High: model.HighPrice, Low: model.LowPrice, Close: model.ClosePrice, PreClose: model.PreClosePrice}
			}
			report.LatestSession = sessions[len(sessions)-1].Format(time.DateOnly)
		}
	}
	pricer := signalPricer{sessions: sessions, quotes: quotes, series: map[string]*evaluation.Series{}, benchmark: strings.ToUpper(benchmarkCode), winThreshold: s.winThreshold()}
	curveStart := len(sessions)
	byGroup := make(map[string][]SignalPosition, len(groups))
	for _, position := range positions {
		byGroup[position.Group] = append(byGroup[position.Group], position)
		if entry := pricer.entryIndex(position.SentAt); entry < curveStart {
			curveStart = entry
		}
	}
	for _, group := range groups {
		groupReport := pricer.groupReport(group, byGroup[group.Key], windows, holdDays, curveStart)
		if group.BaseKey != "" {
			groupReport.BaseKey = group.BaseKey
			for _, windowDays := range windows {
				groupReport.Versus = append(groupReport.Versus, pricer.versus(byGroup[group.Key], byGroup[group.BaseKey], windowDays))
			}
		}
		report.Groups = append(report.Groups, groupReport)
	}
	report.BenchmarkCurve = pricer.benchmarkCurve(curveStart)
	return report, nil
}

// versus pairs the group's and the base's closed windows by signal day.
func (p signalPricer) versus(positions []SignalPosition, base []SignalPosition, windowDays int) SignalVersusStats {
	stats := SignalVersusStats{WindowDays: windowDays}
	returnsByDay := func(list []SignalPosition) map[time.Time][]float64 {
		result := map[time.Time][]float64{}
		for _, position := range list {
			if outcome := p.outcome(position, windowDays); outcome.Status == SignalOutcomeReady {
				result[position.Day] = append(result[position.Day], *outcome.ReturnRatio)
			}
		}
		return result
	}
	own, reference := returnsByDay(positions), returnsByDay(base)
	days := make([]time.Time, 0, len(own))
	for day := range own {
		if _, ok := reference[day]; ok {
			days = append(days, day)
		}
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	diffs := make([]float64, 0, len(days))
	for _, day := range days {
		diffs = append(diffs, rawMean(own[day])-rawMean(reference[day]))
	}
	stats.DayCount = len(diffs)
	if len(diffs) > 0 {
		stats.AvgDiff = roundedPointer(rawMean(diffs))
		stats.DiffLower, stats.DiffUpper = meanInterval(diffs)
	}
	return stats
}

func (s *Service) winThreshold() float64 {
	if s.runtime != nil {
		if cfg := s.runtime.Config(); cfg != nil {
			return cfg.Evaluation.RecommendationPerformance.WinThresholdRatio
		}
	}
	return 0
}

type signalPricer struct {
	sessions     []time.Time
	quotes       map[string]map[time.Time]evaluation.Quote
	series       map[string]*evaluation.Series
	benchmark    string
	winThreshold float64
}

// entryIndex is the first session whose open comes after sentAt; len(sessions)
// when that session has no quotes yet.
func (p signalPricer) entryIndex(sentAt time.Time) int {
	day := signalEntryDay(sentAt)
	return sort.Search(len(p.sessions), func(i int) bool { return !p.sessions[i].Before(day) })
}

func (p signalPricer) seriesOf(code string) *evaluation.Series {
	series, ok := p.series[code]
	if !ok {
		values := make([]evaluation.Quote, 0, len(p.quotes[code]))
		for _, quote := range p.quotes[code] {
			values = append(values, quote)
		}
		series = evaluation.NewSeries(values)
		p.series[code] = series
	}
	return series
}

// outcome prices one position over windowDays sessions.
func (p signalPricer) outcome(position SignalPosition, windowDays int) SignalItemOutcome {
	code := strings.ToUpper(position.TSCode)
	result := SignalItemOutcome{TSCode: code, Name: position.Name, Status: SignalOutcomePending}
	entry := p.entryIndex(position.SentAt)
	if entry < len(p.sessions) {
		result.EntryDate = p.sessions[entry].Format(time.DateOnly)
	}
	if entry+windowDays > len(p.sessions) {
		return result
	}
	window := p.sessions[entry : entry+windowDays]
	value, ok := evaluation.BenchmarkWindowReturn(p.seriesOf(code), window)
	if !ok {
		result.Status = SignalOutcomeMissing
		return result
	}
	result.Status, result.ReturnRatio = SignalOutcomeReady, &value
	if benchmark, ok := evaluation.BenchmarkWindowReturn(p.seriesOf(p.benchmark), window); ok {
		excess := evaluation.ExcessReturn("LONG", value, benchmark)
		result.BenchmarkReturnRatio, result.ExcessReturnRatio = &benchmark, &excess
	}
	return result
}

func (p signalPricer) groupReport(group SignalGroup, positions []SignalPosition, windows []int, holdDays int, curveStart int) SignalGroupReport {
	report := SignalGroupReport{Key: group.Key, Label: group.Label, ItemCount: len(positions), Windows: make([]SignalWindowStats, 0, len(windows)), Days: []SignalDayStats{}}
	for _, windowDays := range windows {
		stats := SignalWindowStats{WindowDays: windowDays}
		var returns, excess []float64
		for _, position := range positions {
			outcome := p.outcome(position, windowDays)
			switch outcome.Status {
			case SignalOutcomePending:
				stats.PendingCount++
				continue
			case SignalOutcomeMissing:
				stats.MissingCount++
				continue
			}
			returns = append(returns, *outcome.ReturnRatio)
			if *outcome.ReturnRatio > p.winThreshold {
				stats.WinCount++
			}
			if outcome.ExcessReturnRatio != nil {
				excess = append(excess, *outcome.ExcessReturnRatio)
			}
		}
		stats.SampleCount, stats.ExcessSampleCount = len(returns), len(excess)
		if len(returns) > 0 {
			winRate, mean, middle := ratio(stats.WinCount, len(returns)), average(returns), median(returns)
			stats.WinRate, stats.AvgReturnRatio, stats.MedianReturnRatio = &winRate, &mean, &middle
		}
		if len(excess) > 0 {
			beat := 0
			for _, value := range excess {
				if value > 0 {
					beat++
				}
			}
			mean, beatRate := average(excess), ratio(beat, len(excess))
			stats.AvgExcessReturnRatio, stats.BeatRate = &mean, &beatRate
		}
		report.Windows = append(report.Windows, stats)
	}

	byDay := map[time.Time][]SignalPosition{}
	for _, position := range positions {
		byDay[position.Day] = append(byDay[position.Day], position)
	}
	days := make([]time.Time, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	report.SignalDays = len(days)
	for _, day := range days {
		entry := SignalDayStats{Date: day.Format(time.DateOnly), ItemCount: len(byDay[day])}
		var returns, excess []float64
		for _, position := range byDay[day] {
			outcome := p.outcome(position, holdDays)
			if outcome.Status == SignalOutcomeReady {
				returns = append(returns, *outcome.ReturnRatio)
				if outcome.ExcessReturnRatio != nil {
					excess = append(excess, *outcome.ExcessReturnRatio)
				}
			}
			if position.Detail {
				entry.Items = append(entry.Items, outcome)
			}
		}
		entry.SampleCount = len(returns)
		if len(returns) > 0 {
			mean := average(returns)
			entry.AvgReturnRatio = &mean
		}
		if len(excess) > 0 {
			mean := average(excess)
			entry.AvgExcessReturnRatio = &mean
		}
		report.Days = append(report.Days, entry)
	}
	report.Curve = p.curve(positions, holdDays, curveStart)
	return report
}

// curve compounds, from curveStart, the mean daily return of the positions
// held each session. A position earns the open-to-close move of its entry
// session, then each close over the ex-rights reference close. Positions with
// a missing session up to the latest one stay out, as in the window results.
func (p signalPricer) curve(positions []SignalPosition, holdDays int, curveStart int) []SignalCurvePoint {
	if curveStart >= len(p.sessions) {
		return []SignalCurvePoint{}
	}
	sums := make([]float64, len(p.sessions))
	counts := make([]int, len(p.sessions))
	for _, position := range positions {
		code := strings.ToUpper(position.TSCode)
		entry := p.entryIndex(position.SentAt)
		end := min(entry+holdDays, len(p.sessions))
		daily := make([]float64, 0, holdDays)
		for index := entry; index < end; index++ {
			value, ok := p.sessionReturn(code, index, index == entry)
			if !ok {
				daily = nil
				break
			}
			daily = append(daily, value)
		}
		for offset, value := range daily {
			sums[entry+offset] += value
			counts[entry+offset]++
		}
	}
	points := make([]SignalCurvePoint, 0, len(p.sessions)-curveStart)
	equity := 1.0
	for index := curveStart; index < len(p.sessions); index++ {
		if counts[index] > 0 {
			equity *= 1 + sums[index]/float64(counts[index])
		}
		points = append(points, SignalCurvePoint{Date: p.sessions[index].Format(time.DateOnly), Equity: round(equity, 8), Positions: counts[index]})
	}
	return points
}

// sessionReturn is one session's return of a held code: open to close on the
// entry session, otherwise close over the ex-rights reference close.
func (p signalPricer) sessionReturn(code string, index int, entry bool) (float64, bool) {
	quote, ok := p.quotes[code][p.sessions[index]]
	if !ok || quote.Close <= 0 {
		return 0, false
	}
	if entry {
		if quote.Open <= 0 {
			return 0, false
		}
		return quote.Close/quote.Open - 1, true
	}
	if quote.PreClose > 0 {
		return quote.Close/quote.PreClose - 1, true
	}
	previous, ok := p.quotes[code][p.sessions[index-1]]
	if !ok || previous.Close <= 0 {
		return 0, false
	}
	return quote.Close/previous.Close - 1, true
}

// benchmarkCurve buys the benchmark at curveStart's open and holds it.
func (p signalPricer) benchmarkCurve(curveStart int) []SignalCurvePoint {
	points := []SignalCurvePoint{}
	equity := 1.0
	for index := curveStart; index < len(p.sessions); index++ {
		if value, ok := p.sessionReturn(p.benchmark, index, index == curveStart); ok {
			equity *= 1 + value
		}
		points = append(points, SignalCurvePoint{Date: p.sessions[index].Format(time.DateOnly), Equity: round(equity, 8), Positions: 1})
	}
	return points
}
