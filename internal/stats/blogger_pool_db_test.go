//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"finance-sys/internal/config"

	"github.com/stretchr/testify/require"
)

func poolStatsFixture(t *testing.T) *Service {
	t.Helper()
	s := pageReportFixture(t, 0)
	for _, ddl := range []string{
		`CREATE TABLE external_document_ingestions(id INTEGER PRIMARY KEY, source_type INTEGER, document_id INTEGER, file_name TEXT NOT NULL DEFAULT '', article_date DATE)`,
		`CREATE TABLE blogger_pool_accounts(id INTEGER PRIMARY KEY, source_type INTEGER, user_id INTEGER, push_eligible_from DATETIME)`,
	} {
		require.NoError(t, s.db.Exec(ddl).Error)
	}
	return s
}

func TestPoolAccountCountsAggregatesDeskAccounts(t *testing.T) {
	s := poolStatsFixture(t)
	db := s.db
	require.NoError(t, db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙','')`).Error)
	for _, document := range []struct {
		id         int
		status     string
		sourceType int
		file       string
		date       string
	}{
		{1, "PLANNED", 3, "ths-101-11.txt", "2026-12-01"},
		{2, "INVALID", 3, "ths-101-12.txt", "2026-12-02"},
		{3, "PLANNED", 3, "ths-101-13.txt", "2026-11-01"},
		{4, "PLANNED", 2, "xueqiu-202-14.txt", "2026-12-03"},
		{5, "PLANNED", 1, "openlist.pdf", "2026-12-03"},
	} {
		require.NoError(t, db.Exec(`INSERT INTO documents(id,title,file_name,author,institution,status,config_version) VALUES(?,?,?,'','',?,1)`, document.id, document.file, document.file, document.status).Error)
		require.NoError(t, db.Exec(`INSERT INTO external_document_ingestions VALUES(?,?,?,?,?)`, document.id, document.sourceType, document.id, document.file, day(document.date)).Error)
	}
	require.NoError(t, db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,participation_type) VALUES
		(1,1,1,'600001','A_SHARE','SH','LONG',?,'','ACTIVE',10,0.8,'RECOMMEND'),
		(2,1,1,'600002','A_SHARE','SH','LONG',?,'','ACTIVE',10,0.8,'REPORT'),
		(3,2,4,'600003','A_SHARE','SH','LONG',?,'','ACTIVE',10,0.8,''),
		(4,1,3,'600004','A_SHARE','SH','LONG',?,'','ACTIVE',10,0.8,'BUY'),
		(5,1,1,'600005','A_SHARE','SH','LONG',?,'','SUPERSEDED',10,0.8,'BUY'),
		(6,2,5,'600006','A_SHARE','SH','LONG',?,'','ACTIVE',10,0.8,'BUY')`,
		day("2026-12-01"), day("2026-12-01"), day("2026-12-03"), day("2026-11-01"), day("2026-12-01"), day("2026-12-03")).Error)
	for _, metric := range []struct {
		id     int
		date   string
		ret    float64
		win    int
		excess float64
	}{{1, "2026-12-01", 0.03, 1, 0.01}, {2, "2026-12-01", -0.02, 0, -0.03}, {3, "2026-12-03", 0.05, 1, 0.04}, {4, "2026-11-01", 0.05, 1, 0.04}} {
		require.NoError(t, db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,direction_return_ratio,win_flag,excess_return_ratio)
			VALUES(?,?,1,1,'600001.SH','600001.SH','','STOCK','SH','','','LONG',?,5,'READY','','','TUSHARE','v4',?,?,?)`, metric.id, metric.id, day(metric.date), metric.ret, metric.win, metric.excess).Error)
	}
	ctx := context.Background()
	counts, err := s.PoolAccountCounts(ctx, PoolCountsRequest{From: day("2026-12-01"), To: day("2026-12-05"), WindowDays: 5})
	require.NoError(t, err)
	ths, xueqiu := PoolAccountKey{SourceType: 3, UserID: 101}, PoolAccountKey{SourceType: 2, UserID: 202}
	require.Len(t, counts.Accounts, 2, "OpenList documents have no desk account")
	got := counts.Account(ths)
	require.Equal(t, 2, got.Docs)
	require.Equal(t, 2, got.AnalyzedDocs)
	require.Equal(t, 1, got.RecommendedDocs)
	require.Equal(t, 2, got.EventCount, "the superseded event does not count")
	require.Equal(t, 2, got.LabelledEvents)
	require.Equal(t, 1, got.ReportEvents)
	require.Equal(t, 1, got.EvaluatedArticles)
	require.Equal(t, 0, got.ArticleWins, "one win and one loss tie")
	require.InDelta(t, -0.01, *got.AvgExcess, 1e-9)
	require.InDelta(t, 0.5, *got.ReportShare(), 1e-9)
	require.Equal(t, 1, counts.Account(xueqiu).ArticleWins)
	require.Equal(t, day("2026-12-02"), counts.LastArticleDate[ths], "the newest article at any time")

	counts, err = s.PoolAccountCounts(ctx, PoolCountsRequest{From: day("2026-12-01"), To: day("2026-12-05"), WindowDays: 5,
		AccountFrom: map[PoolAccountKey]time.Time{ths: day("2026-12-02")}})
	require.NoError(t, err)
	got = counts.Account(ths)
	require.Equal(t, 1, got.Docs, "a trial counts from its own start")
	require.Zero(t, got.EventCount)
	require.Zero(t, got.EvaluatedArticles)
}

// Recommendations of pool accounts the digests do not count yet stay out of
// the live digest queries; replays count them only from when the account
// became eligible.
func TestDigestsLeaveOutHeldOutPoolAccounts(t *testing.T) {
	s := signalFixture(t)
	db := s.db
	require.NoError(t, db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙',''),(3,'丙','丙','')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO documents(id,title,file_name,author,institution,status,config_version,created_at,updated_at,raw_content) VALUES
		(1,'a','ths-101-1.txt','甲','','PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00',''),
		(2,'b','ths-102-2.txt','乙','','PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00',''),
		(3,'c','ths-103-3.txt','丙','','PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00','')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO external_document_ingestions(id, source_type, document_id, file_name, article_date) VALUES
		(1,3,1,'ths-101-1.txt',?),(2,3,2,'ths-102-2.txt',?),(3,3,3,'ths-103-3.txt',?)`, day("2026-12-01"), day("2026-12-01"), day("2026-12-01")).Error)
	require.NoError(t, db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,dedupe_key,created_at) VALUES
		(1,1,1,'600001','A_SHARE','SH','LONG',?,'甲','ACTIVE',10,0.8,'k1','2026-12-01 20:05:00'),
		(2,2,2,'600001','A_SHARE','SH','LONG',?,'乙','ACTIVE',10,0.8,'k2','2026-12-01 20:05:00'),
		(3,3,3,'600001','A_SHARE','SH','LONG',?,'丙','ACTIVE',10,0.8,'k3','2026-12-01 20:05:00')`, day("2026-12-01"), day("2026-12-01"), day("2026-12-01")).Error)
	require.NoError(t, db.Exec(`INSERT INTO security_master(ts_code,name,sector_type) VALUES('600001.SH','一号股份','')`).Error)
	// 101 is legacy, 102 is still on trial, 103 was promoted on 12-03 09:00
	// Shanghai time (01:00 UTC).
	require.NoError(t, db.Exec(`INSERT INTO blogger_pool_accounts VALUES(1,3,101,?),(2,3,102,NULL),(3,3,103,?)`,
		PoolLegacyEligibleFrom, time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC)).Error)
	ctx := context.Background()

	live, err := s.ConsensusCandidates(ctx, day("2026-11-29"), day("2026-12-01"), 1)
	require.NoError(t, err)
	require.Len(t, live, 1)
	require.Equal(t, 2, live[0].BloggerCount, "the trial account's call does not count today")
	recent, err := s.RecentRecommendations(ctx, []int64{1, 2, 3}, day("2026-11-29"), "LONG")
	require.NoError(t, err)
	require.Len(t, recent, 2)

	history, err := s.LoadSignalHistory(ctx, day("2026-11-25"), day("2026-12-05"), 1)
	require.NoError(t, err)
	before, err := history.AsOf(time.Date(2026, 12, 2, 8, 30, 0, 0, config.ChinaLocation)).ConsensusCandidates(ctx, day("2026-11-29"), day("2026-12-02"), 1)
	require.NoError(t, err)
	require.Equal(t, 1, before[0].BloggerCount, "before its promotion 103 did not count either")
	after, err := history.AsOf(time.Date(2026, 12, 3, 9, 30, 0, 0, config.ChinaLocation)).ConsensusCandidates(ctx, day("2026-11-29"), day("2026-12-03"), 1)
	require.NoError(t, err)
	require.Equal(t, 2, after[0].BloggerCount, "from its promotion 103 counts, 102 still does not")
}
