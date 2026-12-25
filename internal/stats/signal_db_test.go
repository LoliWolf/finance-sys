//go:build cgo

package stats

import (
	"context"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/evaluation"

	"github.com/stretchr/testify/require"
)

// signalFixture extends the page report fixture with the columns the signal
// history reads and a configured default benchmark.
func signalFixture(t *testing.T) *Service {
	t.Helper()
	s := pageReportFixture(t, 0)
	for _, ddl := range []string{
		`ALTER TABLE recommendation_events ADD COLUMN dedupe_key TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE recommendation_events ADD COLUMN created_at DATETIME`,
		`ALTER TABLE stock_daily_quotes ADD COLUMN amount REAL NOT NULL DEFAULT 0`,
		`CREATE TABLE external_document_ingestions(id INTEGER PRIMARY KEY, source_type INTEGER, document_id INTEGER, file_name TEXT NOT NULL DEFAULT '', article_date DATE)`,
		`CREATE TABLE blogger_pool_accounts(id INTEGER PRIMARY KEY, source_type INTEGER, user_id INTEGER, push_eligible_from DATETIME)`,
	} {
		require.NoError(t, s.db.Exec(ddl).Error)
	}
	performance := &s.runtime.Config().Evaluation.RecommendationPerformance
	performance.BenchmarkTSCode = "510300.SH"
	performance.BenchmarkOptions = []string{"510500.SH"}
	return s
}

func day(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

// The history answers as of a cutoff: an event exists from its creation, so
// a late analysis or a retried failure is invisible before it ran, and an
// outcome whose window has not closed before the cutoff day is pending.
func TestSignalHistoryIsPointInTime(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙',''),(3,'丙','丙','')`).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO documents(id,title,file_name,author,institution,status,config_version,created_at,updated_at,raw_content) VALUES
		(1,'a','a','甲','', 'PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00',''),
		(2,'b','b','乙','', 'PLANNED',1,'2026-12-03 10:00:00','2026-12-03 10:00:00',''),
		(3,'c','c','丙','', 'PLANNED',1,'2026-12-01 20:00:00','2026-12-01 20:00:00','')`).Error)
	// Event 2 was analysed after the 12-03 push; event 3's document arrived
	// in time but its analysis failed and only a retry on 12-08 produced it.
	require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,dedupe_key,created_at) VALUES
		(1,1,1,'600001','A_SHARE','SH','LONG',?,'观点甲','ACTIVE',10,0.8,'k1','2026-12-01 20:05:00'),
		(2,2,2,'600001','A_SHARE','SH','LONG',?,'观点乙','ACTIVE',10,0.8,'k2','2026-12-03 10:05:00'),
		(3,3,3,'600001','A_SHARE','SH','LONG',?,'观点丙','ACTIVE',10,0.8,'k3','2026-12-08 20:00:00')`, day("2026-12-01"), day("2026-12-02"), day("2026-12-01")).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type) VALUES('600001.SH','一号股份','')`).Error)
	for id, exit := range map[int]string{1: "2026-12-02", 2: "2026-12-03", 3: "2026-12-02"} {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,win_flag)
			VALUES(?,?,?,1,'600001.SH','600001.SH','一号股份','STOCK','SH','','','LONG',?,1,'READY','','','TUSHARE','v4',?,?,0.02,1)`, id, id, id, day("2026-11-30"), day(exit), day(exit)).Error)
	}
	ctx := context.Background()
	history, err := s.LoadSignalHistory(ctx, day("2026-11-25"), day("2026-12-05"), 1)
	require.NoError(t, err)

	morning := history.AsOf(time.Date(2026, 12, 3, 8, 30, 0, 0, config.ChinaLocation))
	ranking, err := morning.BloggerRankings(ctx, Filter{WindowDays: 1, Direction: "LONG", MinSampleCount: 1, Sort: "win_rate"})
	require.NoError(t, err)
	require.Len(t, ranking.Items, 1, "events 2 and 3 did not exist at 08:30")
	require.Equal(t, int64(1), ranking.Items[0].BloggerID)
	require.Equal(t, 1, ranking.Items[0].EvaluatedCount, "its window closed on 12-02, before the push day")

	candidates, err := morning.ConsensusCandidates(ctx, day("2026-11-30"), day("2026-12-03"), 1)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, 1, candidates[0].BloggerCount)
	require.Equal(t, []string{"600001.SH"}, morning.RecommendedSymbols(day("2026-11-30"), day("2026-12-03")))

	recent, err := morning.RecentRecommendations(ctx, []int64{1, 2, 3}, day("2026-11-30"), "LONG")
	require.NoError(t, err)
	require.Len(t, recent, 1)
	require.Equal(t, "k1", recent[0].DedupeKey)

	next := history.AsOf(time.Date(2026, 12, 4, 8, 30, 0, 0, config.ChinaLocation))
	ranking, err = next.BloggerRankings(ctx, Filter{WindowDays: 1, Direction: "LONG", MinSampleCount: 1, Sort: "win_rate"})
	require.NoError(t, err)
	require.Len(t, ranking.Items, 2, "event 2 now exists and its window closed on 12-03")
	candidates, err = next.ConsensusCandidates(ctx, day("2026-11-30"), day("2026-12-04"), 2)
	require.NoError(t, err)
	require.Len(t, candidates, 1)
	require.Equal(t, 2, candidates[0].BloggerCount, "the retried event 3 still did not exist")

	_, err = next.BloggerRankings(ctx, Filter{WindowDays: 5, Direction: "LONG"})
	require.Error(t, err, "the history holds one window only")
}

func insertQuote(t *testing.T, s *Service, id int, code string, date string, open, close, preClose float64) {
	t.Helper()
	require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price) VALUES(?,?,?,?,?,?,?,?,0,0,?)`,
		id, code, "TUSHARE", day(date), open, close, close, open, preClose).Error)
}

// insertTurnoverRun stores one bar per weekday of a code, rising 1% a day
// on a turnover of 100, ending on the last date with the given turnover.
func insertTurnoverRun(t *testing.T, s *Service, firstID int, code string, last string, sessions int, lastAmount float64) {
	t.Helper()
	var days []time.Time
	for current := day(last); len(days) < sessions; current = current.AddDate(0, 0, -1) {
		if current.Weekday() != time.Saturday && current.Weekday() != time.Sunday {
			days = append([]time.Time{current}, days...)
		}
	}
	price := 10.0
	for index, session := range days {
		amount := 100.0
		if index == len(days)-1 {
			amount = lastAmount
		}
		require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price,amount) VALUES(?,?,?,?,?,?,?,?,0,0,?,?)`,
			firstID+index, code, "TUSHARE", session, price, price*1.01, price*1.01, price, price, amount).Error)
		price *= 1.01
	}
}

// A signal is one symbol bought at one session, however many bloggers and
// sources recommended it; each feature buckets it by what was known before.
func TestSignalFeaturesBucketEachSymbolOncePerEntry(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙',''),(3,'丙','丙','')`).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type,industry,asset_type) VALUES('600001.SH','一号','','软件服务','STOCK'),('600002.SH','二号','','软件服务','STOCK'),('600003.SH','三号','','半导体','STOCK')`).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO external_document_ingestions(id, source_type, document_id) VALUES(1,3,1),(2,2,2),(5,4,5)`).Error)
	for _, event := range []struct {
		id, blogger          int
		symbol, date, thesis string
	}{
		{1, 1, "600001", "2026-12-02", "作者实际买入"},
		{2, 2, "600001", "2026-12-02", "属于关注性质"},
		{3, 3, "600002", "2026-12-02", "光储条目推荐标的"},
		// 600002 was recommended a month earlier, inside the first-mention span.
		{4, 1, "600002", "2026-11-05", "观点"},
		{5, 2, "600003", "2026-12-03", "观点"},
	} {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,dedupe_key,created_at) VALUES(?,?,?,?,'A_SHARE','SH','LONG',?,?,'ACTIVE',10,0.8,?,?)`,
			event.id, event.blogger, event.id, event.symbol, day(event.date), event.thesis, "k"+string(rune('0'+event.id)), day(event.date)).Error)
	}
	// Event 5 predates the label and stays unlabelled.
	require.NoError(t, s.db.Exec(`UPDATE recommendation_events SET participation_type = CASE id WHEN 1 THEN 'BUY' WHEN 2 THEN 'WATCH' WHEN 3 THEN 'REPORT' ELSE '' END`).Error)
	for _, metric := range []struct {
		id                  int
		symbol, date, entry string
		ret                 float64
	}{
		{1, "600001.SH", "2026-12-02", "2026-12-03", 0.03},
		{2, "600001.SH", "2026-12-02", "2026-12-03", 0.03},
		{3, "600002.SH", "2026-12-02", "2026-12-03", -0.01},
		{5, "600003.SH", "2026-12-03", "2026-12-04", 0.02},
	} {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,excess_return_ratio,win_flag)
			VALUES(?,?,0,1,?,?,'','STOCK','SH','','','LONG',?,1,'READY','','','TUSHARE','v4',?,?,?,?,?)`, metric.id, metric.id, metric.symbol, metric.symbol, day(metric.date), day(metric.entry), day(metric.entry), metric.ret, metric.ret-0.001, metric.ret > 0).Error)
	}
	insertTurnoverRun(t, s, 1000, "600001.SH", "2026-12-02", 22, 300)
	// The benchmark's bars mark the sessions; 600001 closed at its up limit
	// on 12-02, the session before its 12-03 entry.
	insertTurnoverRun(t, s, 2000, "510300.SH", "2026-12-04", 30, 100)
	require.NoError(t, s.db.Exec(`UPDATE stock_daily_quotes SET pre_close_price = 12.32, high_price = 13.55, close_price = 13.55 WHERE ts_code = '600001.SH' AND trade_date = ?`, day("2026-12-02")).Error)

	report, err := s.SignalFeatures(context.Background(), SignalFeatureFilter{DateFrom: day("2026-12-01"), DateTo: day("2026-12-05"), WindowDays: 1, AssetType: "A_SHARE",
		ConsensusLookbackDays: 3, FirstMentionDays: 30, RankingWindowDays: 5, RankingLookbackDays: 30})
	require.NoError(t, err)
	require.Equal(t, "510300.SH", report.BenchmarkTSCode)
	require.Equal(t, 3, report.Overall.SignalCount, "600001 counts once for its two bloggers")
	require.Equal(t, 2, report.Overall.DayCount)
	require.Equal(t, "2026-12-04", report.SplitDate)
	require.Nil(t, report.Overall.SameDayDiff)

	buckets := map[string]map[string]SignalFeatureBucket{}
	for _, feature := range report.Features {
		buckets[feature.Key] = map[string]SignalFeatureBucket{}
		for _, bucket := range feature.Buckets {
			buckets[feature.Key][bucket.Label] = bucket
		}
	}
	two := buckets["consensus"]["2 位"]
	require.Equal(t, 1, two.SignalCount)
	require.InDelta(t, 0.02, *two.SameDayDiff, 1e-8, "0.03 against the session's mean of 0.01")
	require.Equal(t, 2, buckets["consensus"]["1 位"].SignalCount)
	require.Equal(t, 2, buckets["first_mention"]["首次提及"].SignalCount)
	require.Equal(t, 1, buckets["first_mention"]["此前有人推荐过"].SignalCount)
	for label, count := range map[string]int{"同花顺": 1, "雪球": 1, "东方财富": 1, "手动上传": 1} {
		require.Equal(t, count, buckets["source"][label].SignalCount, label)
	}
	require.Equal(t, 1, buckets["stance"]["实盘买入/加仓"].SignalCount)
	require.Equal(t, 1, buckets["stance"]["关注/观察"].SignalCount)
	require.Equal(t, 2, buckets["stance"]["其他看多"].SignalCount)
	for label, count := range map[string]int{"本人买入": 1, "观察/附条件": 1, "研报/资讯清单": 1, "未标注": 1} {
		require.Equal(t, count, buckets["participation"][label].SignalCount, label)
	}
	require.NotContains(t, buckets["participation"], "继续持有", "empty buckets are left out")
	// Software led both look-backs; chips came second on 12-03.
	require.Equal(t, 3, buckets["industry_heat"]["最热前 5"].SignalCount)
	require.Equal(t, 1, buckets["volume_ratio"]["3 倍以上"].SignalCount, "the last bar before the entry traded 3x")
	require.Equal(t, 2, buckets["volume_ratio"]["数据不足"].SignalCount)
	require.Equal(t, 1, buckets["limit_up"]["收盘涨停"].SignalCount, "12.32 × 1.1 rounds to 13.55")
	require.Equal(t, 2, buckets["limit_up"]["无法判断"].SignalCount, "600002 and 600003 have no bars")
	require.Equal(t, 3, buckets["blogger_record"]["无记录"].SignalCount)
	require.InDelta(t, 2.0/3, *report.Overall.WinRate, 1e-8)

	_, err = s.SignalFeatures(context.Background(), SignalFeatureFilter{DateFrom: day("2026-12-01"), DateTo: day("2026-12-05"), WindowDays: 1, AssetType: "BOND",
		ConsensusLookbackDays: 3, FirstMentionDays: 30, RankingWindowDays: 5, RankingLookbackDays: 30})
	require.ErrorIs(t, err, ErrInvalidFilter)
}

// A push judges the last session before the open it buys at: one sent before
// 09:30 buys that day's open, one sent later the next session's.
func TestLimitUpsJudgeTheSessionBeforeTheBuy(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type,asset_type) VALUES('600001.SH','一号','','STOCK'),('510500.SH','中证500ETF','','ETF')`).Error)
	insertTurnoverRun(t, s, 1000, "600001.SH", "2026-12-02", 22, 100)
	insertTurnoverRun(t, s, 2000, "510300.SH", "2026-12-04", 30, 100)
	insertTurnoverRun(t, s, 3000, "510500.SH", "2026-12-02", 22, 100)
	require.NoError(t, s.db.Exec(`UPDATE stock_daily_quotes SET pre_close_price = 12.32, high_price = 13.55, close_price = 13.20 WHERE ts_code = '600001.SH' AND trade_date = ?`, day("2026-12-02")).Error)
	ctx := context.Background()
	at := func(value string) time.Time {
		parsed, err := time.ParseInLocation("2006-01-02 15:04", value, config.ChinaLocation)
		require.NoError(t, err)
		return parsed
	}
	codes := []string{"600001.sh", "510500.SH", "BK0001.DC"}

	morning, err := s.LimitUps(ctx, codes, at("2026-12-03 08:30"))
	require.NoError(t, err)
	require.Equal(t, map[string]LimitUp{"600001.SH": LimitUpTouched, "510500.SH": LimitUpUnknown, "BK0001.DC": LimitUpUnknown}, morning)
	afternoon, err := s.LimitUps(ctx, codes, at("2026-12-02 10:00"))
	require.NoError(t, err)
	require.Equal(t, LimitUpTouched, afternoon["600001.SH"], "bought at the 12-03 open too")
	before, err := s.LimitUps(ctx, codes, at("2026-12-02 08:30"))
	require.NoError(t, err)
	require.Equal(t, LimitUpNone, before["600001.SH"], "the 12-01 session rose 1%")
	stale, err := s.LimitUps(ctx, codes, at("2026-12-04 08:30"))
	require.NoError(t, err)
	require.Equal(t, LimitUpUnknown, stale["600001.SH"], "no bar on 12-03")

	s.runtime.Config().Evaluation.RecommendationPerformance.BenchmarkTSCode = ""
	_, err = s.LimitUps(ctx, codes, at("2026-12-03 08:30"))
	require.ErrorContains(t, err, "benchmark_ts_code")
}

// A candidate rule judges each position by the recommendations that existed
// when it went out and the bars before the session it is bought in.
func TestFilterSignalPositionsJudgesWhatExisted(t *testing.T) {
	s := signalFixture(t)
	require.NoError(t, s.db.Exec(`INSERT INTO bloggers VALUES(1,'甲','甲',''),(2,'乙','乙',''),(3,'丙','丙','')`).Error)
	require.NoError(t, s.db.Exec(`INSERT INTO security_master(ts_code,name,sector_type) VALUES('600001.SH','一号',''),('600002.SH','二号','')`).Error)
	// Only blogger 3's document came through the Xueqiu desk.
	require.NoError(t, s.db.Exec(`INSERT INTO external_document_ingestions(id, source_type, document_id) VALUES(1,2,3)`).Error)
	for _, event := range []struct {
		id, blogger    int
		symbol, date   string
		createdAt      string
		sourceDocument int
	}{
		{1, 1, "600001", "2026-12-01", "2026-12-01 20:00:00", 1},
		{2, 2, "600001", "2026-12-01", "2026-12-01 20:00:00", 2},
		// Analysed after the 12-02 push.
		{3, 3, "600001", "2026-12-02", "2026-12-02 10:00:00", 3},
		{4, 1, "600002", "2026-11-10", "2026-11-10 20:00:00", 4},
		{5, 2, "600002", "2026-12-01", "2026-12-01 20:00:00", 5},
	} {
		require.NoError(t, s.db.Exec(`INSERT INTO recommendation_events(id,blogger_id,source_document_id,symbol,asset_type,market,direction,recommend_date,thesis,status,reference_price,confidence,dedupe_key,created_at) VALUES(?,?,?,?,'A_SHARE','SH','LONG',?,'观点','ACTIVE',10,0.8,?,?)`,
			event.id, event.blogger, event.sourceDocument, event.symbol, day(event.date), "k"+string(rune('0'+event.id)), event.createdAt).Error)
	}
	require.NoError(t, s.db.Exec(`UPDATE recommendation_events SET participation_type = CASE id WHEN 1 THEN 'WATCH' WHEN 3 THEN 'BUY' ELSE '' END`).Error)
	// 600001 traded 3x its usual turnover on 12-01 and a third of it on 12-02.
	insertTurnoverRun(t, s, 1000, "600001.SH", "2026-12-01", 22, 300)
	require.NoError(t, s.db.Exec(`INSERT INTO stock_daily_quotes(id,ts_code,source,trade_date,open_price,close_price,high_price,low_price,volume,pct_chg,pre_close_price,amount) VALUES(2000,'600001.SH','TUSHARE',?,13,13,13,13,0,0,13,33)`, day("2026-12-02")).Error)

	ctx := context.Background()
	history, err := s.LoadSignalHistory(ctx, day("2026-10-25"), day("2026-12-05"), 1)
	require.NoError(t, err)
	china := config.ChinaLocation
	positions := []SignalPosition{
		{Group: "pool", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "600001.SH"},
		{Group: "pool", Day: day("2026-12-03"), SentAt: time.Date(2026, 12, 3, 8, 30, 0, 0, china), TSCode: "600001.SH"},
		{Group: "pool", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "600002.SH"},
	}
	keep := func(rule SignalRule) []string {
		t.Helper()
		kept, err := s.FilterSignalPositions(ctx, history, positions, rule, 3, 30)
		require.NoError(t, err)
		result := []string{}
		for _, position := range kept {
			result = append(result, position.Day.Format("01-02")+" "+position.TSCode)
		}
		return result
	}
	require.Equal(t, []string{"12-02 600001.SH", "12-02 600002.SH"}, keep(SignalRule{MaxBloggers: 2}), "the third blogger came after the 12-02 push")
	require.Equal(t, []string{"12-03 600001.SH"}, keep(SignalRule{Sources: []string{"xueqiu"}}))
	require.Equal(t, []string{"12-03 600001.SH"}, keep(SignalRule{Participation: []string{"BUY"}}), "the buy was analysed after the 12-02 push")
	require.Equal(t, []string{"12-02 600001.SH", "12-03 600001.SH"}, keep(SignalRule{Participation: []string{"WATCH", "HOLD"}}))
	require.Empty(t, keep(SignalRule{Participation: []string{"BUY"}, Sources: []string{"ths"}}), "both conditions must hold")
	require.Equal(t, []string{"12-02 600001.SH", "12-03 600001.SH"}, keep(SignalRule{FirstMentionOnly: true}), "600002 was recommended on 11-10")
	capVolume := 2.0
	require.Equal(t, []string{"12-03 600001.SH"}, keep(SignalRule{MaxVolumeRatio: &capVolume}), "bought on 12-02 after the 3x day; 600002 has no bars")
	require.Len(t, keep(SignalRule{}), 3)
	bad := 0.0
	_, err = s.FilterSignalPositions(ctx, history, positions, SignalRule{MaxVolumeRatio: &bad}, 3, 30)
	require.ErrorIs(t, err, ErrInvalidFilter)
}

func TestSignalOutcomesBuyAtTheNextOpen(t *testing.T) {
	s := signalFixture(t)
	sessions := []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-07"}
	id := 100
	for index, date := range sessions {
		base := 4.0 + float64(index)*0.04
		insertQuote(t, s, id, "510300.SH", date, base, base+0.02, base-0.02)
		id++
		price := 10.0 + float64(index)
		insertQuote(t, s, id, "600001.SH", date, price, price+0.5, price-0.5)
		id++
	}
	china := config.ChinaLocation
	positions := []SignalPosition{
		// Sent before the open: bought at 12-02's open.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// Sent after the open: bought at 12-03's open.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 15, 12, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// Sent on Saturday: bought on Monday 12-07.
		{Group: "g", Day: day("2026-12-05"), SentAt: time.Date(2026, 12, 5, 8, 30, 0, 0, china), TSCode: "600001.SH", Detail: true},
		// No quotes at all.
		{Group: "g", Day: day("2026-12-02"), SentAt: time.Date(2026, 12, 2, 8, 30, 0, 0, china), TSCode: "999999.SH", Detail: true},
	}
	report, err := s.SignalOutcomes(context.Background(), positions, []SignalGroup{{Key: "g", Label: "组"}}, []int{1, 2}, 2, "")
	require.NoError(t, err)
	require.Equal(t, "2026-12-07", report.LatestSession)
	require.Equal(t, "510300.SH", report.BenchmarkTSCode)
	group := report.Groups[0]
	one := group.Windows[0]
	require.Equal(t, 3, one.SampleCount)
	require.Equal(t, 1, one.MissingCount)
	require.Zero(t, one.PendingCount)
	two := group.Windows[1]
	require.Equal(t, 2, two.SampleCount)
	require.Equal(t, 1, two.PendingCount, "the Monday entry needs one more session")

	series := evaluation.NewSeries([]evaluation.Quote{
		{TradeDate: day("2026-12-02"), Open: 11, High: 11.5, Low: 11, Close: 11.5, PreClose: 10.5},
		{TradeDate: day("2026-12-03"), Open: 12, High: 12.5, Low: 12, Close: 12.5, PreClose: 11.5},
	})
	want, ok := evaluation.BenchmarkWindowReturn(series, []time.Time{day("2026-12-02"), day("2026-12-03")})
	require.True(t, ok)
	require.Len(t, group.Days, 2)
	first := group.Days[0]
	require.Equal(t, "2026-12-02", first.Date)
	require.Equal(t, "2026-12-02", first.Items[0].EntryDate)
	require.Equal(t, "2026-12-03", first.Items[1].EntryDate)
	require.Equal(t, want, *first.Items[0].ReturnRatio)
	require.Equal(t, SignalOutcomeMissing, first.Items[2].Status)
	require.Equal(t, "2026-12-07", group.Days[1].Items[0].EntryDate)
	require.Equal(t, SignalOutcomePending, group.Days[1].Items[0].Status)

	// The curve starts at the first entry and averages the positions held.
	require.Equal(t, "2026-12-02", group.Curve[0].Date)
	require.Equal(t, 1, group.Curve[0].Positions)
	require.InDelta(t, 11.5/11, group.Curve[0].Equity, 1e-7)
	require.Equal(t, 2, group.Curve[1].Positions, "the 12-02 entry's second day and the 12-03 entry")
	require.InDelta(t, 11.5/11*(1+(12.5/11.5-1+12.5/12-1)/2), group.Curve[1].Equity, 1e-8)
	require.Len(t, report.BenchmarkCurve, len(group.Curve))
}

// A group cut from a base is compared with it day by day, over the days both
// have closed windows.
func TestSignalOutcomesCompareACutWithItsBase(t *testing.T) {
	s := signalFixture(t)
	id := 100
	for index, date := range []string{"2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-07"} {
		insertQuote(t, s, id, "510300.SH", date, 4, 4.02, 3.98)
		price := 10.0 + float64(index)
		insertQuote(t, s, id+1, "600001.SH", date, price, price+0.5, price-0.5)
		insertQuote(t, s, id+2, "600002.SH", date, 20, 20, 20)
		id += 3
	}
	china := config.ChinaLocation
	var positions []SignalPosition
	for _, date := range []string{"2026-12-02", "2026-12-03"} {
		sentAt := time.Date(day(date).Year(), day(date).Month(), day(date).Day(), 8, 30, 0, 0, china)
		positions = append(positions,
			SignalPosition{Group: "base", Day: day(date), SentAt: sentAt, TSCode: "600001.SH"},
			SignalPosition{Group: "base", Day: day(date), SentAt: sentAt, TSCode: "600002.SH"},
			SignalPosition{Group: "cut", Day: day(date), SentAt: sentAt, TSCode: "600001.SH"})
	}
	report, err := s.SignalOutcomes(context.Background(), positions, []SignalGroup{{Key: "base", Label: "基础"}, {Key: "cut", Label: "过滤", BaseKey: "base"}}, []int{1, 4}, 1, "")
	require.NoError(t, err)
	require.Empty(t, report.Groups[0].Versus)
	cut := report.Groups[1]
	require.Equal(t, "base", cut.BaseKey)
	require.Len(t, cut.Versus, 2)
	one := cut.Versus[0]
	require.Equal(t, 2, one.DayCount)
	// 600001 gains 0.5 on its open each session while 600002 stays flat, so
	// the cut beats the base by half of 600001's return each day.
	want := ((11.5/11-1)/2 + (12.5/12-1)/2) / 2
	require.InDelta(t, want, *one.AvgDiff, 1e-8)
	require.NotNil(t, one.DiffLower)
	require.Less(t, *one.DiffLower, *one.AvgDiff)
	four := cut.Versus[1]
	require.Equal(t, 1, four.DayCount, "four sessions from 12-03 run past the last quote")
	require.InDelta(t, (14.5/11-1)/2, *four.AvgDiff, 1e-8)
	require.Nil(t, four.DiffLower, "one day has no interval")
}
