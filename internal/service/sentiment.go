package service

import (
	"context"
	"fmt"
	"time"

	"finance-sys/internal/stats"
)

const (
	// defaultSentimentBaselineDays is the span a look-back's crowd is
	// compared with: two weeks, long enough to smooth one busy day.
	defaultSentimentBaselineDays = 14
	maxSentimentLookbackDays     = 14
	maxSentimentBaselineDays     = 60
)

// SentimentRequest picks the sentiment board's day and spans; zero values
// take yesterday (the last complete day of posts on any morning), the
// consensus digest's look-back and a two-week baseline.
type SentimentRequest struct {
	Date         *time.Time
	LookbackDays int
	BaselineDays int
}

// SentimentCrowdingRequest picks the entry sessions of the crowding test;
// zero values take the last 60 days, the 5-session window and the board's
// spans.
type SentimentCrowdingRequest struct {
	DateFrom     *time.Time
	DateTo       *time.Time
	WindowDays   int
	LookbackDays int
	BaselineDays int
}

// Sentiment shows which industries the bloggers crowd into over the
// look-back ending on the requested day, against the span before it.
func (s *SignalService) Sentiment(ctx context.Context, request SentimentRequest) (*stats.SentimentReport, error) {
	today, lookback, baseline, err := s.sentimentSpans(request.LookbackDays, request.BaselineDays)
	if err != nil {
		return nil, err
	}
	day := today.AddDate(0, 0, -1)
	if request.Date != nil {
		day = calendarDate(*request.Date)
	}
	if day.After(today) {
		return nil, fmt.Errorf("%w: date must not be in the future", ErrInvalidSignalRequest)
	}
	return s.stats.SentimentHeat(ctx, stats.SentimentFilter{Date: day, LookbackDays: lookback, BaselineDays: baseline})
}

// SentimentCrowding tests whether the crowded industries of each morning
// went on to beat or trail the others.
func (s *SignalService) SentimentCrowding(ctx context.Context, request SentimentCrowdingRequest) (*stats.SentimentCrowdingReport, error) {
	today, lookback, baseline, err := s.sentimentSpans(request.LookbackDays, request.BaselineDays)
	if err != nil {
		return nil, err
	}
	to := today
	if request.DateTo != nil {
		to = calendarDate(*request.DateTo)
	}
	if to.After(today) {
		to = today
	}
	from := to.AddDate(0, 0, -(defaultSignalFeatureDays - 1))
	if request.DateFrom != nil {
		from = calendarDate(*request.DateFrom)
	}
	window := request.WindowDays
	if window == 0 {
		window = 5
	}
	switch {
	case from.After(to):
		return nil, fmt.Errorf("%w: date_from must not be after date_to", ErrInvalidSignalRequest)
	case int(to.Sub(from).Hours()/24) >= maxSignalFeatureDays:
		return nil, fmt.Errorf("%w: at most %d days per crowding test", ErrInvalidSignalRequest, maxSignalFeatureDays)
	case !containsInt(signalBacktestWindows, window):
		return nil, fmt.Errorf("%w: window_days must be one of %v", ErrInvalidSignalRequest, signalBacktestWindows)
	}
	return s.stats.SentimentCrowding(ctx, stats.SentimentCrowdingFilter{DateFrom: from, DateTo: to, WindowDays: window, LookbackDays: lookback, BaselineDays: baseline})
}

// sentimentSpans resolves today in the configured time zone and the look-back
// and baseline, defaulting to the consensus look-back and two weeks.
func (s *SignalService) sentimentSpans(lookbackDays int, baselineDays int) (time.Time, int, int, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return time.Time{}, 0, 0, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return time.Time{}, 0, 0, fmt.Errorf("load signal timezone %q: %w", cfg.Meta.Timezone, err)
	}
	if lookbackDays == 0 {
		lookbackDays = cfg.Notifications.Consensus.LookbackDays
	}
	if baselineDays == 0 {
		baselineDays = defaultSentimentBaselineDays
	}
	switch {
	case lookbackDays < 1 || lookbackDays > maxSentimentLookbackDays:
		return time.Time{}, 0, 0, fmt.Errorf("%w: lookback_days must be between 1 and %d", ErrInvalidSignalRequest, maxSentimentLookbackDays)
	case baselineDays < 1 || baselineDays > maxSentimentBaselineDays:
		return time.Time{}, 0, 0, fmt.Errorf("%w: baseline_days must be between 1 and %d", ErrInvalidSignalRequest, maxSentimentBaselineDays)
	}
	return calendarDate(s.now().In(location)), lookbackDays, baselineDays, nil
}
