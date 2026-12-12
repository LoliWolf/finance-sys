package stats

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/evaluation"

	"gorm.io/gorm"
)

// ErrInvalidFilter marks a request the caller can fix (HTTP 400).
var ErrInvalidFilter = errors.New("invalid filter")

// metricSource is one way recommendations reach the system: an ingestion
// source recorded in external_document_ingestions, or a manual upload with
// no ingestion record.
type metricSource struct {
	key        string
	label      string
	sourceType domain.ExternalDocumentSourceType
	manual     bool
}

var metricSources = []metricSource{
	{key: "ths", label: "同花顺", sourceType: domain.ExternalDocumentSourceTypeTHS},
	{key: "eastmoney", label: "东方财富", sourceType: domain.ExternalDocumentSourceTypeEastmoney},
	{key: "xueqiu", label: "雪球", sourceType: domain.ExternalDocumentSourceTypeXueqiu},
	{key: "openlist", label: "OpenList", sourceType: domain.ExternalDocumentSourceTypeOpenList},
	{key: "manual", label: "手动上传", manual: true},
}

func metricSourceByKey(key string) (metricSource, bool) {
	for _, source := range metricSources {
		if source.key == key {
			return source, true
		}
	}
	return metricSource{}, false
}

// ValidateSource accepts an empty source (all) or one of metricSources.
func ValidateSource(key string) error {
	if _, ok := metricSourceByKey(key); key != "" && !ok {
		return fmt.Errorf("%w: unknown source %q", ErrInvalidFilter, key)
	}
	return nil
}

// benchmarkChoice resolves the requested benchmark. Empty or the configured
// default keeps the stored excess returns (reprice false); any other value
// must be one of the configured options.
func (s *Service) benchmarkChoice(filter Filter) (tsCode string, reprice bool, err error) {
	var performance config.RecommendationPerformanceConfig
	if s.runtime != nil {
		if cfg := s.runtime.Config(); cfg != nil {
			performance = cfg.Evaluation.RecommendationPerformance
		}
	}
	requested := strings.ToUpper(strings.TrimSpace(filter.Benchmark))
	if requested == "" || requested == performance.BenchmarkTSCode {
		return performance.BenchmarkTSCode, false, nil
	}
	for _, option := range performance.BenchmarkOptions {
		if option == requested {
			return requested, true, nil
		}
	}
	return "", false, fmt.Errorf("%w: benchmark %q is not one of the configured benchmarks", ErrInvalidFilter, filter.Benchmark)
}

// benchmarkWindow is one stored evaluation window to price on a benchmark.
type benchmarkWindow struct {
	status          string
	direction       string
	windowDays      int
	entryDate       *time.Time
	exitDate        *time.Time
	directionReturn *float64
}

type windowSpan struct {
	entry time.Time
	exit  time.Time
}

// benchmarkPricer prices stored windows on another benchmark exactly as the
// evaluation prices its configured one: the same fixed market sessions and
// the same ex-rights adjustment, so pricing the default benchmark this way
// reproduces the stored values.
type benchmarkPricer struct {
	series *evaluation.Series
	dates  []time.Time
	cache  map[windowSpan]*float64
}

// newBenchmarkPricer loads the benchmark quotes covering every window. Nil
// when no window can be priced.
func newBenchmarkPricer(ctx context.Context, db *gorm.DB, source string, tsCode string, windows []benchmarkWindow) (*benchmarkPricer, error) {
	var first, last time.Time
	for _, window := range windows {
		if !window.priceable() {
			continue
		}
		entry, exit := dateOnlyUTC(*window.entryDate), dateOnlyUTC(*window.exitDate)
		if first.IsZero() || entry.Before(first) {
			first = entry
		}
		if exit.After(last) {
			last = exit
		}
	}
	if first.IsZero() {
		return nil, nil
	}
	models, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, db, tsCode, source, first, last)
	if err != nil {
		return nil, fmt.Errorf("load benchmark %s quotes: %w", tsCode, err)
	}
	quotes := make([]evaluation.Quote, 0, len(models))
	dates := make([]time.Time, 0, len(models))
	for _, model := range models {
		quotes = append(quotes, evaluation.Quote{TradeDate: model.TradeDate, Open: model.OpenPrice, High: model.HighPrice, Low: model.LowPrice, Close: model.ClosePrice, PreClose: model.PreClosePrice})
		dates = append(dates, dateOnlyUTC(model.TradeDate))
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i].Before(dates[j]) })
	return &benchmarkPricer{series: evaluation.NewSeries(quotes), dates: dates, cache: make(map[windowSpan]*float64)}, nil
}

func (w benchmarkWindow) priceable() bool {
	return evaluation.Status(w.status) == evaluation.StatusReady && w.entryDate != nil && w.exitDate != nil && w.directionReturn != nil && w.windowDays > 0
}

// price returns the benchmark and excess return of one window, or nils when
// the window is not READY or the benchmark missed one of its sessions. A READY
// window spans exactly windowDays market sessions, and benchmark sessions are
// market sessions, so the benchmark traded every session of the window exactly
// when it has windowDays quotes between entry and exit.
func (p *benchmarkPricer) price(window benchmarkWindow) (*float64, *float64) {
	if p == nil || !window.priceable() {
		return nil, nil
	}
	span := windowSpan{entry: dateOnlyUTC(*window.entryDate), exit: dateOnlyUTC(*window.exitDate)}
	benchmarkReturn, cached := p.cache[span]
	if !cached {
		start := sort.Search(len(p.dates), func(i int) bool { return !p.dates[i].Before(span.entry) })
		end := sort.Search(len(p.dates), func(i int) bool { return p.dates[i].After(span.exit) })
		if end-start == window.windowDays {
			if value, ok := evaluation.BenchmarkWindowReturn(p.series, p.dates[start:end]); ok {
				benchmarkReturn = &value
			}
		}
		p.cache[span] = benchmarkReturn
	}
	if benchmarkReturn == nil {
		return nil, nil
	}
	benchmark := *benchmarkReturn
	excess := evaluation.ExcessReturn(window.direction, *window.directionReturn, benchmark)
	return &benchmark, &excess
}

// repriceMetricRows replaces the stored benchmark comparison of every row with
// the chosen benchmark when it is not the configured default. HK rows keep
// their HK benchmark: the A-share options trade on another calendar.
func (s *Service) repriceMetricRows(ctx context.Context, filter Filter, rows []metricRow) error {
	tsCode, reprice, err := s.benchmarkChoice(filter)
	if err != nil || !reprice {
		return err
	}
	windows := make([]benchmarkWindow, len(rows))
	for index, row := range rows {
		if isHKTSCode(row.TSCode) {
			continue
		}
		windows[index] = benchmarkWindow{status: row.Status, direction: row.Direction, windowDays: row.WindowDays, entryDate: row.EntryDate, exitDate: row.ExitDate, directionReturn: row.DirectionReturnRatio}
	}
	pricer, err := newBenchmarkPricer(ctx, s.db, configuredQuoteSource(s.runtime), tsCode, windows)
	if err != nil {
		return err
	}
	for index := range rows {
		if isHKTSCode(rows[index].TSCode) {
			continue
		}
		rows[index].BenchmarkReturnRatio, rows[index].ExcessReturnRatio = pricer.price(windows[index])
	}
	return nil
}

// repricePerformanceItems does the same for one page of recommendation rows.
func (s *Service) repricePerformanceItems(ctx context.Context, filter Filter, items []RecommendationPerformanceItem) error {
	tsCode, reprice, err := s.benchmarkChoice(filter)
	if err != nil || !reprice {
		return err
	}
	windows := make([]benchmarkWindow, len(items))
	for index, item := range items {
		if isHKTSCode(item.TSCode) {
			continue
		}
		windows[index] = benchmarkWindow{status: item.Status, direction: item.Direction, windowDays: item.WindowDays, entryDate: item.EntryDate, exitDate: item.ExitDate, directionReturn: item.DirectionReturnRatio}
	}
	pricer, err := newBenchmarkPricer(ctx, s.db, configuredQuoteSource(s.runtime), tsCode, windows)
	if err != nil {
		return err
	}
	for index := range items {
		if isHKTSCode(items[index].TSCode) {
			continue
		}
		items[index].BenchmarkReturnRatio, items[index].ExcessReturnRatio = pricer.price(windows[index])
	}
	return nil
}
