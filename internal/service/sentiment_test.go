package service

import (
	"context"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/stats"

	"github.com/stretchr/testify/require"
)

// sentimentStats records the filters the sentiment endpoints pass on.
type sentimentStats struct {
	signalStats
	heat     stats.SentimentFilter
	crowding stats.SentimentCrowdingFilter
}

func (f *sentimentStats) SentimentHeat(_ context.Context, filter stats.SentimentFilter) (*stats.SentimentReport, error) {
	f.heat = filter
	return &stats.SentimentReport{}, nil
}

func (f *sentimentStats) SentimentCrowding(_ context.Context, filter stats.SentimentCrowdingFilter) (*stats.SentimentCrowdingReport, error) {
	f.crowding = filter
	return &stats.SentimentCrowdingReport{}, nil
}

func TestSentimentDefaultsToYesterdayAndTheConsensusLookback(t *testing.T) {
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.Notifications.Consensus.LookbackDays = 3
	fake := &sentimentStats{}
	service := NewSignalService(nil, config.NewRuntime(&config.Snapshot{Config: cfg}), fake, nil)
	// 00:30 in Shanghai is still the previous evening in UTC.
	service.now = func() time.Time { return time.Date(2026, 12, 14, 16, 30, 0, 0, time.UTC) }

	_, err := service.Sentiment(context.Background(), SentimentRequest{})
	require.NoError(t, err)
	require.Equal(t, "2026-12-14", fake.heat.Date.Format(time.DateOnly), "yesterday in Shanghai")
	require.Equal(t, 3, fake.heat.LookbackDays)
	require.Equal(t, defaultSentimentBaselineDays, fake.heat.BaselineDays)

	future := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	_, err = service.Sentiment(context.Background(), SentimentRequest{Date: &future})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
	_, err = service.Sentiment(context.Background(), SentimentRequest{LookbackDays: maxSentimentLookbackDays + 1})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)

	_, err = service.SentimentCrowding(context.Background(), SentimentCrowdingRequest{BaselineDays: 30})
	require.NoError(t, err)
	require.Equal(t, "2026-12-15", fake.crowding.DateTo.Format(time.DateOnly))
	require.Equal(t, "2026-10-17", fake.crowding.DateFrom.Format(time.DateOnly))
	require.Equal(t, 5, fake.crowding.WindowDays)
	require.Equal(t, 30, fake.crowding.BaselineDays)
	_, err = service.SentimentCrowding(context.Background(), SentimentCrowdingRequest{WindowDays: 7})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
}
