//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// insertRankingMetrics adds count READY 30-day metrics for a blogger, the
// first wins of them winning; every sample has the given excess return.
func insertRankingMetrics(t *testing.T, s *Service, bloggerID int, name string, count int, wins int, excess float64, firstID int) {
	t.Helper()
	date := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(?,?,?,'')`, bloggerID, name, name).Error)
	for index := 0; index < count; index++ {
		id := firstID + index
		ret, win := -0.02, 0
		if index < wins {
			ret, win = 0.05, 1
		}
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,raw_return_ratio,direction_return_ratio,win_flag,benchmark_ts_code,benchmark_return_ratio,excess_return_ratio)
			VALUES(?,?,?,1,'600000.SH','600000.SH','浦发银行','STOCK','SH','银行','','LONG',?,30,'READY','','','TUSHARE','v4',?,?,?,'510300.SH',0.01,?)`,
			id, id, bloggerID, date, ret, ret, win, excess).Error)
	}
}

func TestRankingByWinRateLowerBoundOutranksLuckyFewSamples(t *testing.T) {
	s := pageReportFixture(t, 0)
	ctx := context.Background()
	insertRankingMetrics(t, s, 1, "三连胜", 3, 3, 0.02, 1)
	insertRankingMetrics(t, s, 2, "长期记录", 60, 50, -0.01, 100)

	byWinRate, err := s.BloggerRankings(ctx, Filter{WindowDays: 30, MinSampleCount: 1, Sort: "win_rate"})
	require.NoError(t, err)
	require.Equal(t, []int64{1, 2}, rankingBloggerIDs(byWinRate.Items))

	byLowerBound, err := s.BloggerRankings(ctx, Filter{WindowDays: 30, MinSampleCount: 1, Sort: "win_rate_lower"})
	require.NoError(t, err)
	require.Equal(t, []int64{2, 1}, rankingBloggerIDs(byLowerBound.Items))
	long := byLowerBound.Items[0]
	require.InDelta(t, 50.0/60.0, long.WinRate, 0.000001)
	require.InDelta(t, 0.7197, *long.WinRateLower, 0.0001)
	require.Equal(t, 60, long.ExcessSampleCount)
	require.Zero(t, long.BeatCount)
	require.InDelta(t, -0.01, long.AvgExcessReturnRatio, 0.000001)
	require.InDelta(t, 0.01, long.AvgBenchmarkReturnRatio, 0.000001)

	byExcess, err := s.BloggerRankings(ctx, Filter{WindowDays: 30, MinSampleCount: 1, Sort: "excess_return"})
	require.NoError(t, err)
	require.Equal(t, []int64{1, 2}, rankingBloggerIDs(byExcess.Items))
	require.Equal(t, 63, byExcess.Overview.ExcessSampleCount)
	require.Equal(t, 3, byExcess.Overview.BeatCount)
}

// Metrics copy the security master type STOCK; the A-share filter must still match.
func TestAShareFilterMatchesStockMetrics(t *testing.T) {
	s := pageReportFixture(t, 0)
	insertRankingMetrics(t, s, 1, "股票博主", 2, 1, 0.01, 1)

	response, err := s.BloggerRankings(context.Background(), Filter{WindowDays: 30, MinSampleCount: 1, AssetType: "A_SHARE"})
	require.NoError(t, err)
	require.Len(t, response.Items, 1)
	require.Equal(t, 2, response.Overview.EvaluatedRecommendations)
}

func rankingBloggerIDs(items []BloggerRankingItem) []int64 {
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.BloggerID)
	}
	return ids
}
