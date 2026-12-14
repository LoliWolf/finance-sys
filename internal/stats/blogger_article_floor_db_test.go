//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBloggerRankingArticleFloorAndArticleWinRateSort(t *testing.T) {
	s := pageReportFixture(t, 4)
	ctx := context.Background()
	date := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	insert := func(eventID, bloggerID, documentID int64, win bool) {
		t.Helper()
		flag, ret := 1, 0.05
		if !win {
			flag, ret = 0, -0.05
		}
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events VALUES(?,?,?,'600000.SH','A_SHARE','SH','LONG',?,'观点','ACTIVE',10,0.8,'')`, eventID, bloggerID, documentID, date).Error)
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,raw_return_ratio,direction_return_ratio,win_flag) VALUES(?,?,?,0,'600000.SH','600000.SH','证券','A_SHARE','SH','行业','','LONG',?,5,'READY','','','TUSHARE','v4',?,?,?)`,
			eventID, eventID, bloggerID, date, ret, ret, flag).Error)
	}
	// Blogger 1: three articles, all profitable.
	insert(101, 1, 11, true)
	insert(102, 1, 12, true)
	insert(103, 1, 13, true)
	// Blogger 2: one bulk article of five profitable symbols.
	for offset := int64(0); offset < 5; offset++ {
		insert(201+offset, 2, 21, true)
	}
	// Blogger 3: four articles, three profitable.
	insert(301, 3, 31, true)
	insert(302, 3, 32, true)
	insert(303, 3, 33, true)
	insert(304, 3, 34, false)
	// Blogger 4: eleven articles, ten profitable.
	for offset := int64(0); offset < 11; offset++ {
		insert(401+offset, 4, 41+offset, offset < 10)
	}

	floored, err := s.BloggerRankings(ctx, Filter{WindowDays: 5, MinSampleCount: 1, MinArticleCount: 3, Sort: "article_win_rate"})
	require.NoError(t, err)
	require.Len(t, floored.Items, 3, "the one-article bulk poster is left out")
	require.EqualValues(t, []int64{1, 4, 3}, []int64{floored.Items[0].BloggerID, floored.Items[1].BloggerID, floored.Items[2].BloggerID})
	require.Equal(t, []int{1, 2, 3}, rankingRanks(floored.Items))
	require.Equal(t, 3, floored.Items[0].EvaluatedArticleCount)
	require.InDelta(t, 0.75, floored.Items[2].ArticleWinRate, 1e-9)

	// The lower bound balances count and rate: 10 of 11 beats 3 of 3.
	balanced, err := s.BloggerRankings(ctx, Filter{WindowDays: 5, MinSampleCount: 1, MinArticleCount: 3, Sort: "article_win_rate_lower"})
	require.NoError(t, err)
	require.EqualValues(t, []int64{4, 1, 3}, []int64{balanced.Items[0].BloggerID, balanced.Items[1].BloggerID, balanced.Items[2].BloggerID})
	require.InDelta(t, 0.6225, *balanced.Items[0].ArticleWinRateLower, 1e-3)
	require.InDelta(t, 0.4385, *balanced.Items[1].ArticleWinRateLower, 1e-3)
	require.InDelta(t, 1.0, *balanced.Items[1].ArticleWinRateUpper, 1e-9)

	// Without the floor the bulk poster ties at 100% and only the article
	// count keeps the three-article blogger ahead.
	all, err := s.BloggerRankings(ctx, Filter{WindowDays: 5, MinSampleCount: 1, Sort: "article_win_rate"})
	require.NoError(t, err)
	require.EqualValues(t, []int64{1, 2, 4, 3}, []int64{all.Items[0].BloggerID, all.Items[1].BloggerID, all.Items[2].BloggerID, all.Items[3].BloggerID})
	require.Equal(t, 1, all.Items[1].EvaluatedArticleCount)
	require.NotNil(t, all.Items[1].ArticleWinRateLower, "a single evaluated article still has an interval")
	require.InDelta(t, 0.2065, *all.Items[1].ArticleWinRateLower, 1e-3)
}
