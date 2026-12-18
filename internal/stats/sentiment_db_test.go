//go:build cgo

package stats

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// crowdEvent adds one long recommendation; asset type follows the symbol's
// security master row.
func crowdEvent(t *testing.T, s *Service, id int, blogger int, symbol string, date string, participation string) {
	t.Helper()
	require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,participation_type,dedupe_key,created_at)
		VALUES(?,?,?,?,'A_SHARE','SH','LONG',?,'观点','ACTIVE',0,0.8,?,?,?)`, id, blogger, id, symbol, day(date), participation, fmt.Sprintf("k%d", id), day(date)).Error)
}

func TestSentimentHeatComparesTheCrowdWithItsBaseline(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type,industry,asset_type) VALUES
		('600001.SH','软一','','软件服务','STOCK'),('600002.SH','软二','','软件服务','STOCK'),('600003.SH','芯一','','半导体','STOCK'),
		('600004.SH','景一','','旅游景点','STOCK'),('BK0001.DC','华为概念','CONCEPT','','SECTOR')`).Error)
	id := 0
	next := func() int { id++; return id }
	// Baseline: 12-03..12-08, 25 bloggers on software every day, five of
	// them on chips too.
	for current := day("2026-12-03"); !current.After(day("2026-12-08")); current = current.AddDate(0, 0, 1) {
		for blogger := 1; blogger <= 25; blogger++ {
			crowdEvent(t, s, next(), blogger, "600001.SH", current.Format(time.DateOnly), "")
			if blogger <= 5 {
				crowdEvent(t, s, next(), blogger, "600003.SH", current.Format(time.DateOnly), "")
			}
		}
	}
	// Look-back 12-09..12-11: travel takes over.
	for blogger := 1; blogger <= 30; blogger++ {
		switch {
		case blogger <= 10:
			crowdEvent(t, s, next(), blogger, "600001.SH", "2026-12-09", "")
			crowdEvent(t, s, next(), blogger, "600002.SH", "2026-12-10", "")
		default:
			participation := ""
			if blogger == 11 {
				participation = "BUY"
			} else if blogger == 12 {
				participation = "HOLD"
			}
			crowdEvent(t, s, next(), blogger, "600004.SH", "2026-12-11", participation)
		}
		if blogger <= 5 {
			crowdEvent(t, s, next(), blogger, "600003.SH", "2026-12-11", "")
		}
	}
	board := next()
	crowdEvent(t, s, board, 1, "BK0001.DC", "2026-12-10", "")
	crowdEvent(t, s, next(), 2, "BK0001.DC", "2026-12-06", "")
	// Blogger 11's travel post came through the THS desk.
	travel := 0
	require.NoError(t, s.db.Raw(`SELECT id FROM recommendation_events WHERE blogger_id = 11 AND symbol = '600004.SH'`).Scan(&travel).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO external_document_ingestions(id, source_type, document_id) VALUES(1,3,?)`, travel).Error)

	report, err := s.SentimentHeat(context.Background(), SentimentFilter{Date: day("2026-12-11"), LookbackDays: 3, BaselineDays: 4})
	require.NoError(t, err)
	require.Equal(t, "2026-12-09", report.WindowFrom)
	require.Equal(t, "2026-12-05", report.BaselineFrom)
	require.Equal(t, "2026-12-08", report.BaselineTo)
	require.Equal(t, 30, report.ActiveBloggers)
	require.Equal(t, 25, report.BaselineBloggers, "each baseline window had the same 25")
	require.Equal(t, 45, report.Pairs, "10 bloggers x 2 software stocks, 20 on travel, 5 on chips")

	require.Len(t, report.Industries, 3)
	travelRow, software, chips := report.Industries[0], report.Industries[1], report.Industries[2]
	require.Equal(t, "旅游景点", travelRow.Industry)
	require.Equal(t, 1, travelRow.Rank)
	require.InDelta(t, 20.0/30, travelRow.Share, 1e-8)
	require.NotNil(t, travelRow.BaselineShare)
	require.Zero(t, *travelRow.BaselineShare)
	require.Nil(t, travelRow.HeatRatio, "nobody recommended travel before: a newcomer")
	require.Equal(t, "软件服务", software.Industry)
	require.Equal(t, 2, software.StockCount)
	require.InDelta(t, 1.0, *software.BaselineShare, 1e-8)
	require.InDelta(t, (10.0/30)/1.0, *software.HeatRatio, 1e-8)
	require.Equal(t, []SentimentStockRef{{TSCode: "600001.SH", Name: "软一", Bloggers: 10}, {TSCode: "600002.SH", Name: "软二", Bloggers: 10}}, software.TopStocks)
	require.Equal(t, "半导体", chips.Industry)
	require.InDelta(t, (5.0/30)/(5.0/25), *chips.HeatRatio, 1e-8)

	require.Equal(t, "600004.SH", report.Stocks[0].TSCode)
	require.Equal(t, 20, report.Stocks[0].Bloggers)
	require.Zero(t, report.Stocks[0].BaselineBloggers)
	require.Equal(t, []string{"ths", "manual"}, report.Stocks[0].Sources)
	require.Equal(t, map[string]int{"BUY": 1, "HOLD": 1, "unlabelled": 18}, report.Stocks[0].Participation)
	chipStock := report.Stocks[len(report.Stocks)-1]
	require.Equal(t, "600003.SH", chipStock.TSCode)
	require.Equal(t, 5, chipStock.BaselineBloggers)

	require.Equal(t, []SentimentSector{{TSCode: "BK0001.DC", Name: "华为概念", SectorType: "CONCEPT", Bloggers: 1, BaselineBloggers: 1}}, report.Sectors)
	require.Len(t, report.Timeline, sentimentTimelineDays)
	last := report.Timeline[len(report.Timeline)-1]
	require.Equal(t, "2026-12-11", last.Date)
	require.Equal(t, 25, last.Bloggers, "20 on travel plus the five chip bloggers")
	require.Equal(t, 25, last.Pairs)

	_, err = s.SentimentHeat(context.Background(), SentimentFilter{Date: day("2026-12-11"), LookbackDays: 0, BaselineDays: 4})
	require.ErrorIs(t, err, ErrInvalidFilter)
}

// quoteRun prices one stock from first for the sessions: each opens at the
// last close and moves by step.
func quoteRun(t *testing.T, s *Service, firstID int, code string, sessions []time.Time, step float64) {
	t.Helper()
	close := 10.0
	for index, session := range sessions {
		open := close
		close = open * (1 + step)
		require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price,amount) VALUES(?,?,?,?,?,?,?,?,0,0,?,100)`,
			firstID+index, code, "TUSHARE", session, open, close, close, open, open).Error)
	}
}

func TestSentimentCrowdingComparesIndustriesOnTheSameSessions(t *testing.T) {
	s := signalFixture(t)
	sessions := []time.Time{day("2026-12-07"), day("2026-12-08"), day("2026-12-09"), day("2026-12-10"), day("2026-12-11")}
	for index := 1; index <= 5; index++ {
		hot, cold := fmt.Sprintf("60000%d.SH", index), fmt.Sprintf("60010%d.SH", index)
		require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type,industry,asset_type) VALUES(?,?,'','热门','STOCK'),(?,?,'','冷门','STOCK')`, hot, hot, cold, cold).Error)
		quoteRun(t, s, index*100, hot, sessions, 0.02)
		quoteRun(t, s, index*100+50, cold, sessions, -0.01)
	}
	// One stock alone is too few for an industry return.
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type,industry,asset_type) VALUES('600201.SH','孤','','稀少','STOCK')`).Error)
	quoteRun(t, s, 2000, "600201.SH", sessions, 0.05)
	// 25 bloggers recommend the hot industry every day from 12-03 to 12-09;
	// nobody recommends anything on 12-10.
	id := 0
	for current := day("2026-12-03"); !current.After(day("2026-12-09")); current = current.AddDate(0, 0, 1) {
		for blogger := 1; blogger <= 25; blogger++ {
			id++
			crowdEvent(t, s, id, blogger, "600001.SH", current.Format(time.DateOnly), "")
		}
	}

	report, err := s.SentimentCrowding(context.Background(), SentimentCrowdingFilter{DateFrom: day("2026-12-07"), DateTo: day("2026-12-11"), WindowDays: 2, LookbackDays: 1, BaselineDays: 2})
	require.NoError(t, err)
	// Entries 12-07..12-10 have a second session; 12-11 does not. The 12-07
	// entry looks back to 12-06 and 12-08..12-10 to days with the crowd, but
	// 12-11 looks back to the empty 12-10.
	require.Equal(t, 4, report.Overall.DayCount)
	require.Equal(t, 8, report.Overall.SignalCount, "two industries a session; the thin one is never priced")
	buckets := map[string]map[string]SignalFeatureBucket{}
	for _, feature := range report.Features {
		buckets[feature.Key] = map[string]SignalFeatureBucket{}
		for _, bucket := range feature.Buckets {
			buckets[feature.Key][bucket.Key] = bucket
		}
	}
	hot, cold := 1.02*1.02-1, 0.99*0.99-1
	mean := (hot + cold) / 2
	require.InDelta(t, hot-mean, *buckets["rank"]["top5"].SameDayDiff, 1e-8)
	require.InDelta(t, cold-mean, *buckets["rank"]["none"].SameDayDiff, 1e-8)
	require.InDelta(t, hot, *buckets["rank"]["top5"].AvgReturnRatio, 1e-8)
	require.Equal(t, 4, buckets["rank"]["top5"].WinCount)
	// The first entry's baseline windows (12-04, 12-05) and the later ones all
	// had the same crowd, so the hot industry held steady.
	require.Equal(t, 4, buckets["heat"]["flat"].SignalCount)
	require.NotContains(t, buckets["heat"], "new")

	_, err = s.SentimentCrowding(context.Background(), SentimentCrowdingFilter{DateFrom: day("2026-12-07"), DateTo: day("2026-12-11"), WindowDays: 0, LookbackDays: 1, BaselineDays: 2})
	require.ErrorIs(t, err, ErrInvalidFilter)
}
