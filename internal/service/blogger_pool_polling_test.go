//go:build cgo

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
	"finance-sys/internal/wiredesk"

	"github.com/stretchr/testify/require"
)

type fakePollingDesk struct {
	*fakePoolDesk
	sent [][]wiredesk.PollPriority
	err  error
}

func (d *fakePollingDesk) SetPollPriorities(_ context.Context, items []wiredesk.PollPriority) (wiredesk.PollPriorityResult, error) {
	d.sent = append(d.sent, items)
	if d.err != nil {
		return wiredesk.PollPriorityResult{}, d.err
	}
	return wiredesk.PollPriorityResult{Changed: len(items) - 1, Unchanged: 1, Missing: []int64{}}, nil
}

func TestPoolPollingSendsDesksTheirAccountsPriorities(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	cfg := f.service.runtime.Config()
	cfg.BloggerPool.Polling = config.BloggerPoolPollingConfig{Sources: []string{"ths"}, LookbackDays: 30, HighMinRecommendedDocs: 15, LowMinSubscribedDays: 14}
	desk := &fakePollingDesk{fakePoolDesk: f.desks["ths"]}
	f.service.newDesk = func(string, config.WireDeskDocumentSourceConfig) (poolDesk, error) { return desk, nil }
	old, recent := f.now.AddDate(0, -3, 0), f.now.AddDate(0, 0, -5)
	desk.subscriptions = []wiredesk.Subscription{
		{ID: 1, UserID: 201, Enabled: true, CreatedAt: old},    // busy: high
		{ID: 2, UserID: 202, Enabled: true, CreatedAt: old},    // some: normal
		{ID: 3, UserID: 203, Enabled: true, CreatedAt: old},    // none for long: low
		{ID: 4, UserID: 204, Enabled: true, CreatedAt: recent}, // none yet, new: normal
		{ID: 5, UserID: 205, Enabled: false, CreatedAt: old},   // paused: not sent
	}
	_, err := f.service.Sync(ctx) // imports the legacy pool
	require.NoError(t, err)
	// Subscribed on the desk afterwards: a trial, never low.
	desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: 6, UserID: 206, Enabled: true, CreatedAt: f.now.AddDate(0, 0, -20)})
	f.stats.counts.Accounts[ths(201)] = &stats.PoolAccountMetrics{Docs: 40, RecommendedDocs: 15}
	f.stats.counts.Accounts[ths(202)] = &stats.PoolAccountMetrics{Docs: 9, RecommendedDocs: 3}
	f.stats.counts.Accounts[ths(203)] = &stats.PoolAccountMetrics{Docs: 12}

	result, err := f.service.RunPolling(ctx)
	require.NoError(t, err)
	require.Equal(t, "2026-11-22", result.WindowFrom)
	require.Equal(t, "2026-12-21", result.WindowTo)
	require.Equal(t, time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC), f.stats.request.From)
	require.Len(t, result.Sources, 1)
	summary := result.Sources[0]
	require.Equal(t, PoolPollingSource{Source: "ths", Label: "同花顺", High: 1, Normal: 3, Low: 1, Changed: 4, Unchanged: 1}, summary)
	require.Len(t, desk.sent, 1)
	sent := map[int64]wiredesk.PollPriority{}
	for _, item := range desk.sent[0] {
		sent[item.UserID] = item
	}
	require.Len(t, sent, 5, "the paused account is not sent")
	require.Equal(t, wiredesk.PollPriority{UserID: 201, Priority: "high", Note: "近 30 天出推荐的文章 15 篇"}, sent[201])
	require.Equal(t, wiredesk.PollPriority{UserID: 202, Priority: "normal", Note: "近 30 天出推荐的文章 3 篇"}, sent[202])
	require.Equal(t, wiredesk.PollPriority{UserID: 203, Priority: "low", Note: "近 30 天没有出推荐的文章"}, sent[203])
	require.Equal(t, "normal", sent[204].Priority)
	require.Contains(t, sent[204].Note, "订阅不满 14 天")
	require.Equal(t, wiredesk.PollPriority{UserID: 206, Priority: "normal", Note: "试用或验证中，至少按标准巡检"}, sent[206])
	require.Equal(t, string(domain.BloggerPoolStatusTrial), f.account(t, 206).Status)

	// A desk that refuses fails the run; one without the endpoint is skipped.
	desk.err = errors.New("http 500")
	_, err = f.service.RunPolling(ctx)
	require.ErrorContains(t, err, "同花顺：http 500")
	plain := f.desks["ths"]
	f.service.newDesk = func(string, config.WireDeskDocumentSourceConfig) (poolDesk, error) { return plain, nil }
	result, err = f.service.RunPolling(ctx)
	require.NoError(t, err)
	require.Equal(t, "订阅台还不支持巡检优先级", result.Sources[0].Skipped)
	plain.failRead = errors.New("connection refused")
	result, err = f.service.RunPolling(ctx)
	require.NoError(t, err)
	require.Equal(t, "订阅台不可用", result.Sources[0].Skipped)
}

func TestPollPriorityOf(t *testing.T) {
	now := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	polling := config.BloggerPoolPollingConfig{LookbackDays: 30, HighMinRecommendedDocs: 15, LowMinSubscribedDays: 14}
	at := func(days int) *time.Time {
		value := now.AddDate(0, 0, -days)
		return &value
	}
	for name, tc := range map[string]struct {
		status      domain.BloggerPoolStatus
		subscribed  *time.Time
		recommended int
		want        string
	}{
		"busy":              {domain.BloggerPoolStatusActive, at(100), 15, "high"},
		"busy trial":        {domain.BloggerPoolStatusTrial, at(3), 40, "high"},
		"some":              {domain.BloggerPoolStatusActive, at(100), 14, "normal"},
		"quiet":             {domain.BloggerPoolStatusActive, at(14), 0, "low"},
		"quiet but new":     {domain.BloggerPoolStatusActive, at(13), 0, "normal"},
		"quiet trial":       {domain.BloggerPoolStatusTrial, at(100), 0, "normal"},
		"verifying":         {domain.BloggerPoolStatusVerifying, at(100), 0, "normal"},
		"unknown subscribe": {domain.BloggerPoolStatusActive, nil, 0, "low"},
	} {
		account := db_model.BloggerPoolAccount{UserID: 7, Status: string(tc.status), SubscribedAt: tc.subscribed, CreatedAt: now.AddDate(0, 0, -60)}
		if got := pollPriorityOf(account, tc.recommended, polling, now); got.Priority != tc.want || got.UserID != 7 || got.Note == "" {
			t.Errorf("%s: %+v; want %s", name, got, tc.want)
		}
	}
}
