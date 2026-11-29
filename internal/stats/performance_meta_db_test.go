//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func insertDatedMetric(t *testing.T, s *Service, id int, bloggerID int, date string, win bool, excess float64) {
	t.Helper()
	ret, flag := -0.02, 0
	if win {
		ret, flag = 0.03, 1
	}
	require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,raw_return_ratio,direction_return_ratio,win_flag,benchmark_ts_code,benchmark_return_ratio,excess_return_ratio)
		VALUES(?,?,?,1,'600000.SH','600000.SH','浦发银行','STOCK','SH','银行','','LONG',?,30,'READY','','','TUSHARE','v4',?,?,?,'510300.SH',0,?)`,
		id, id, bloggerID, date, ret, ret, flag, excess).Error)
}

// Three bloggers whose ranking fully reverses between the halves.
func TestRankingPersistenceDetectsReversal(t *testing.T) {
	s := pageReportFixture(t, 0)
	id := 1
	for bloggerID, wins := range map[int][2]int{1: {3, 0}, 2: {2, 1}, 3: {0, 3}} {
		require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(?,?,?,'')`, bloggerID, "博主", "博主").Error)
		for index := 0; index < 3; index++ {
			insertDatedMetric(t, s, id, bloggerID, "2026-03-02", index < wins[0], float64(wins[0])/10)
			id++
			insertDatedMetric(t, s, id, bloggerID, "2026-06-01", index < wins[1], float64(wins[1])/10)
			id++
		}
	}

	response, err := s.RankingPersistence(context.Background(), Filter{WindowDays: 30, MinSampleCount: 3}, nil)
	require.NoError(t, err)
	require.Equal(t, "2026-04-16", response.SplitDate, "the default split is the midpoint of the sample dates")
	require.Len(t, response.Bloggers, 3)
	require.Equal(t, int64(1), response.Bloggers[0].BloggerID, "ordered by the earlier win rate")
	require.Len(t, response.Metrics, 2)
	for _, metric := range response.Metrics {
		require.Equal(t, 3, metric.BloggerCount, metric.Metric)
		require.InDelta(t, -1, *metric.RankCorrelation, 0.000001, metric.Metric)
		require.InDelta(t, 1.385904, *metric.SignificanceThreshold, 0.000001)
	}
	winRate := response.Metrics[0]
	require.Equal(t, "win_rate", winRate.Metric)
	require.InDelta(t, 0, *winRate.TopThirdAfter, 0.000001, "the earlier leader wins nothing later")
	require.InDelta(t, 1, *winRate.BottomThirdAfter, 0.000001)

	split := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	empty, err := s.RankingPersistence(context.Background(), Filter{WindowDays: 30, MinSampleCount: 3}, &split)
	require.NoError(t, err)
	require.Empty(t, empty.Bloggers, "nobody has samples before the split")
	require.Nil(t, empty.Metrics[0].RankCorrelation)
}
