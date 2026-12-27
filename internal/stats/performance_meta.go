package stats

import (
	"context"
	"fmt"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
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
		Benchmarks:            []BenchmarkOption{},
		Sources:               make([]SourceOption, 0, len(metricSources)),
		QuoteSource:           configuredQuoteSource(s.runtime),
		CalcVersion:           performance.CalcVersion,
		EntryPriceRule:        performance.EntryPriceRule,
	}
	for _, source := range metricSources {
		meta.Sources = append(meta.Sources, SourceOption{Key: source.key, Label: source.label})
	}
	if performance.BenchmarkTSCode == "" {
		return meta, nil
	}
	codes := append([]string{performance.BenchmarkTSCode}, performance.BenchmarkOptions...)
	securities, err := dal.SecurityMasters.QueryByTSCodes(ctx, s.db, codes)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(securities))
	for _, security := range securities {
		names[security.TSCode] = security.Name
	}
	for index, code := range codes {
		meta.Benchmarks = append(meta.Benchmarks, BenchmarkOption{TSCode: code, Name: names[code], Default: index == 0})
	}
	meta.BenchmarkName = names[performance.BenchmarkTSCode]
	return meta, nil
}

func dateOnlyUTC(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
