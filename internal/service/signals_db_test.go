//go:build cgo

package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/stats"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func signalDate(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

// signalServiceFixture builds two weeks of sessions, a top blogger with two
// winning articles, and long calls that reach the consensus threshold on
// different mornings.
func signalServiceFixture(t *testing.T) (*SignalService, *gorm.DB, *time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range []string{
		`CREATE TABLE bloggers(id INTEGER PRIMARY KEY, name TEXT, normalized_name TEXT, institution TEXT)`,
		`CREATE TABLE documents(id INTEGER PRIMARY KEY, created_at DATETIME)`,
		`CREATE TABLE recommendation_events(id INTEGER PRIMARY KEY, blogger_id INTEGER, source_document_id INTEGER, symbol TEXT, asset_type TEXT, market TEXT,
			direction TEXT, recommend_date DATE, thesis TEXT, status TEXT, reference_price REAL, confidence REAL, dedupe_key TEXT, created_at DATETIME,
			participation_type TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE security_master(ts_code TEXT PRIMARY KEY, name TEXT, sector_type TEXT, industry TEXT NOT NULL DEFAULT '', asset_type TEXT NOT NULL DEFAULT '', list_date DATE)`,
		`CREATE TABLE recommendation_event_window_metrics(id INTEGER PRIMARY KEY, recommendation_event_id INTEGER, blogger_id INTEGER, security_master_id INTEGER,
			ts_code TEXT, symbol TEXT, security_name TEXT, asset_type TEXT, market TEXT, industry TEXT, sector_type TEXT, direction TEXT, recommend_date DATE,
			window_days INTEGER, status TEXT, reason_code TEXT, reason_message TEXT, quote_source TEXT, calc_version TEXT, entry_date DATE, entry_price REAL,
			exit_date DATE, exit_close_price REAL, adjustment_factor REAL, raw_return_ratio REAL, direction_return_ratio REAL, max_favorable_return_ratio REAL,
			max_adverse_return_ratio REAL, max_drawdown_ratio REAL, win_flag INTEGER, benchmark_ts_code TEXT, benchmark_return_ratio REAL, excess_return_ratio REAL)`,
		`CREATE TABLE stock_daily_quotes(id INTEGER PRIMARY KEY, ts_code TEXT, source TEXT, trade_date DATE, open_price REAL, close_price REAL, high_price REAL,
			low_price REAL, volume REAL, pct_chg REAL, pre_close_price REAL)`,
		`CREATE TABLE notification_deliveries (id INTEGER PRIMARY KEY AUTOINCREMENT, scheduled_task_run_id INTEGER NOT NULL DEFAULT 0, channel TEXT NOT NULL,
			kind TEXT NOT NULL, item_key TEXT NOT NULL, symbol TEXT NOT NULL DEFAULT '', blogger_id INTEGER NOT NULL DEFAULT 0,
			recommendation_event_id INTEGER NOT NULL DEFAULT 0, blogger_count INTEGER NOT NULL DEFAULT 0, message_id TEXT NOT NULL DEFAULT '', created_at DATETIME NOT NULL)`,
		`CREATE TABLE scheduled_task_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, task_type INTEGER NOT NULL, task_key TEXT NOT NULL,
			status TEXT NOT NULL DEFAULT 'QUEUED', scheduled_at DATETIME NOT NULL, input_json BLOB NOT NULL, output_json BLOB, error_message TEXT NOT NULL DEFAULT '',
			worker_id TEXT NOT NULL DEFAULT '', attempt_count INTEGER NOT NULL DEFAULT 0, started_at DATETIME, finished_at DATETIME, config_version INTEGER NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, UNIQUE(task_type, task_key))`,
		`CREATE TABLE external_document_ingestions(id INTEGER PRIMARY KEY, source_type INTEGER, document_id INTEGER, file_name TEXT NOT NULL DEFAULT '', article_date DATE)`,
		`CREATE TABLE blogger_pool_accounts(id INTEGER PRIMARY KEY, source_type INTEGER, user_id INTEGER, push_eligible_from DATETIME)`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		require.NoError(t, db.Exec(query, args...).Error)
	}
	exec(`INSERT INTO bloggers VALUES(1,'高手','高手',''),(2,'新手','新手',''),(3,'丙','丙',''),(4,'丁','丁',''),(5,'戊','戊','')`)
	exec(`INSERT INTO security_master(ts_code, name, sector_type) VALUES('600001.SH','一号',''),('600002.SH','二号',''),('600003.SH','三号',''),('600009.SH','九号',''),('510300.SH','沪深300ETF','')`)
	sessions := []string{"2026-11-26", "2026-11-27", "2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-07"}
	quoteID := 1
	for index, session := range sessions {
		for code, base := range map[string]float64{"510300.SH": 4, "600001.SH": 10, "600002.SH": 20, "600003.SH": 30} {
			open := base + float64(index)*0.1
			exec(`INSERT INTO stock_daily_quotes VALUES(?,?,?,?,?,?,?,?,0,0,?)`, quoteID, code, "TUSHARE", signalDate(session), open, open+0.05, open+0.1, open-0.1, open-0.05)
			quoteID++
		}
	}
	exec(`ALTER TABLE stock_daily_quotes ADD COLUMN amount REAL NOT NULL DEFAULT 0`)
	// arrive is the Asia/Shanghai wall clock the database keeps for documents.
	arrive := func(value string) time.Time {
		parsed, err := time.Parse("2006-01-02 15:04", value)
		require.NoError(t, err)
		return parsed
	}
	event := func(id int, bloggerID int, symbol string, date string, arrivedAt string) {
		exec(`INSERT INTO documents VALUES(?,?)`, id, arrive(arrivedAt))
		exec(`INSERT INTO recommendation_events VALUES(?,?,?,?,'A_SHARE','SH','LONG',?,'观点','ACTIVE',10,0.8,?,?,'')`, id, bloggerID, id, symbol, signalDate(date), "key-"+symbol+"-"+date+"-"+string(rune('0'+bloggerID)), arrive(arrivedAt))
	}
	// The top blogger's two closed winning articles and the rival's two losses.
	for index, past := range []struct {
		id, blogger int
		date, exit  string
		win         int
	}{{101, 1, "2026-11-26", "2026-11-27", 1}, {102, 1, "2026-11-27", "2026-11-30", 1}, {103, 2, "2026-11-26", "2026-11-27", 0}, {104, 2, "2026-11-27", "2026-11-30", 0}} {
		event(past.id, past.blogger, "600009", past.date, past.date+" 20:00")
		ret := -0.02
		if past.win == 1 {
			ret = 0.03
		}
		exec(`INSERT INTO recommendation_event_window_metrics(id,recommendation_event_id,blogger_id,security_master_id,ts_code,symbol,security_name,asset_type,market,industry,sector_type,direction,recommend_date,window_days,status,reason_code,reason_message,quote_source,calc_version,entry_date,exit_date,direction_return_ratio,win_flag)
			VALUES(?,?,?,1,'600009.SH','600009','九号','STOCK','SH','','','LONG',?,1,'READY','','','TUSHARE','v4',?,?,?,?)`, index+1, past.id, past.blogger, signalDate(past.date), signalDate(past.exit), signalDate(past.exit), ret, past.win)
	}
	// The top blogger's new call, and 600001 reaching three bloggers overnight.
	event(201, 1, "600003", "2026-12-01", "2026-12-01 20:00")
	event(202, 2, "600001", "2026-12-01", "2026-12-01 21:00")
	event(203, 3, "600001", "2026-12-01", "2026-12-01 21:00")
	event(204, 4, "600001", "2026-12-01", "2026-12-01 21:00")
	// 600002's third blogger arrives after the 12-02 push.
	event(205, 3, "600002", "2026-12-01", "2026-12-01 21:00")
	event(206, 4, "600002", "2026-12-01", "2026-12-01 21:00")
	event(207, 5, "600002", "2026-12-02", "2026-12-02 10:00")
	// What actually went out on 12-02 at 08:30.
	exec(`INSERT INTO notification_deliveries(channel,kind,item_key,symbol,created_at) VALUES('NTFY','CONSENSUS','600001.SH','600001.SH',?)`, time.Date(2026, 12, 2, 0, 30, 0, 0, time.UTC))

	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Scheduler.TopBloggerNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Notifications.Ntfy = config.NtfyNotificationConfig{Enabled: true, BaseURL: "http://127.0.0.1:1", Topic: "notify", RequestTimeoutMS: 1000, Priority: 3}
	cfg.Notifications.Consensus = config.ConsensusNotificationConfig{Enabled: true, LookbackDays: 3, MinBloggers: 3, CooldownDays: 7, MaxItems: 15}
	cfg.Notifications.TopBloggers = config.TopBloggerNotificationConfig{Enabled: true, WindowDays: 1, RankingLookbackDays: 10, TopN: 1, MinSampleCount: 1, MinArticleCount: 2, RecommendationLookbackDays: 3, MaxItems: 30}
	cfg.Evaluation.RecommendationPerformance.Windows = []int{1}
	cfg.Evaluation.RecommendationPerformance.QuoteSource = "TUSHARE"
	cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode = "510300.SH"
	runtime := config.NewRuntime(&config.Snapshot{Config: cfg})
	statsService := stats.NewService(db, runtime)
	notifications := NewNotificationService(db, runtime, statsService, &fakePublisher{}, nil)
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, config.ChinaLocation)
	notifications.now = func() time.Time { return now }
	service := NewSignalService(db, runtime, statsService, notifications)
	service.now = func() time.Time { return now }
	return service, db, &now
}

func groupByKey(t *testing.T, response *SignalBacktestResponse, key string) stats.SignalGroupReport {
	t.Helper()
	for _, group := range response.Groups {
		if group.Key == key {
			return group
		}
	}
	t.Fatalf("group %s missing", key)
	return stats.SignalGroupReport{}
}

func daySymbols(group stats.SignalGroupReport) map[string][]string {
	result := map[string][]string{}
	for _, day := range group.Days {
		for _, item := range day.Items {
			result[day.Date] = append(result[day.Date], item.TSCode)
		}
	}
	return result
}

func TestSignalBacktestReplaysTheRulesPointInTime(t *testing.T) {
	service, _, _ := signalServiceFixture(t)
	from, to := signalDate("2026-12-02"), signalDate("2026-12-03")
	response, err := service.Backtest(context.Background(), SignalBacktestRequest{DateFrom: &from, DateTo: &to, HoldDays: 1})
	require.NoError(t, err)
	require.Equal(t, "2026-12-02", response.Params.DateFrom)
	require.Equal(t, 1, response.Params.TopN)

	actual := groupByKey(t, response, SignalGroupActualConsensus)
	require.Equal(t, map[string][]string{"2026-12-02": {"600001.SH"}}, daySymbols(actual))
	require.Equal(t, "2026-12-02", actual.Days[0].Items[0].EntryDate, "sent at 08:30, bought at that open")

	replay := groupByKey(t, response, SignalGroupReplayConsensus)
	require.Equal(t, map[string][]string{"2026-12-02": {"600001.SH"}, "2026-12-03": {"600002.SH"}}, daySymbols(replay),
		"600002 reached three bloggers only after the 12-02 push, and 600001 is in cooldown on 12-03")

	top := groupByKey(t, response, SignalGroupReplayTopBlogger)
	require.Equal(t, map[string][]string{"2026-12-02": {"600003.SH"}}, daySymbols(top), "a pushed call does not repeat")

	pool := groupByKey(t, response, SignalGroupPool)
	require.Equal(t, 6, pool.ItemCount, "three symbols on each morning")
	require.Empty(t, pool.Days[0].Items, "the pool is summarized, not listed")

	one := replay.Windows[0]
	require.Equal(t, 1, one.WindowDays)
	require.Equal(t, 2, one.SampleCount)
	require.Equal(t, 2, one.WinCount, "every fixture session closes above its open")
	require.Zero(t, one.PendingCount)
	require.NotEmpty(t, response.BenchmarkCurve)

	_, err = service.Backtest(context.Background(), SignalBacktestRequest{DateFrom: &to, DateTo: &from})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
	_, err = service.Backtest(context.Background(), SignalBacktestRequest{TopN: 99})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
	_, hasRule := groupsByKey(response)[SignalGroupRulePool]
	require.False(t, hasRule, "no candidate rule, no rule groups")
	require.Nil(t, response.Params.Rule)
}

func groupsByKey(response *SignalBacktestResponse) map[string]stats.SignalGroupReport {
	result := map[string]stats.SignalGroupReport{}
	for _, group := range response.Groups {
		result[group.Key] = group
	}
	return result
}

// A candidate rule cuts the replayed digests and the pool on the data as it
// stood at each push: 600002's third blogger arrived after the 12-02 push.
func TestSignalBacktestCutsTheReplayWithTheCandidateRule(t *testing.T) {
	service, _, _ := signalServiceFixture(t)
	from, to := signalDate("2026-12-02"), signalDate("2026-12-03")
	response, err := service.Backtest(context.Background(), SignalBacktestRequest{DateFrom: &from, DateTo: &to, HoldDays: 1, Rule: stats.SignalRule{MaxBloggers: 2}})
	require.NoError(t, err)
	require.Equal(t, &stats.SignalRule{MaxBloggers: 2}, response.Params.Rule)
	require.Equal(t, 30, response.Params.FirstMentionDays)
	groups := groupsByKey(response)
	require.Empty(t, daySymbols(groups[SignalGroupRuleConsensus]), "both consensus picks had three bloggers when pushed")
	require.Equal(t, map[string][]string{"2026-12-02": {"600003.SH"}}, daySymbols(groups[SignalGroupRuleTopBlogger]))
	pool := groups[SignalGroupRulePool]
	require.Equal(t, 3, pool.ItemCount, "600002 and 600003 on 12-02, only 600003 on 12-03")
	require.Equal(t, 6, groups[SignalGroupPool].ItemCount, "the pool itself is untouched")
	require.Equal(t, SignalGroupPool, pool.BaseKey)
	require.Len(t, pool.Versus, 4, "compared with the pool at every window")
	require.Equal(t, 2, pool.Versus[0].DayCount)
	require.Empty(t, groups[SignalGroupPool].Versus)
	require.Equal(t, SignalGroupRulePool, response.Groups[len(response.Groups)-1].Key)

	_, err = service.Backtest(context.Background(), SignalBacktestRequest{DateFrom: &from, DateTo: &to, Rule: stats.SignalRule{Sources: []string{"weibo"}}})
	require.ErrorIs(t, err, stats.ErrInvalidFilter)
}

// By default the replay and the pool leave out a chased limit-up as the push
// does with exclude_limit_up on; include_limit_up keeps it. The candidates'
// bases keep it even with the push switch on, and today's preview lists it.
func TestSignalBacktestLeavesOutChasedLimitUps(t *testing.T) {
	service, db, _ := signalServiceFixture(t)
	ctx := context.Background()
	require.NoError(t, db.Exec(`UPDATE security_master SET asset_type = 'STOCK' WHERE ts_code IN ('600001.SH','600002.SH','600003.SH')`).Error)
	// 600002 closed at its up limit on 12-02, the session before the 12-03 buy.
	require.NoError(t, db.Exec(`UPDATE stock_daily_quotes SET pre_close_price = 20, high_price = 22, close_price = 22 WHERE ts_code = '600002.SH' AND trade_date = ?`, signalDate("2026-12-02")).Error)
	from, to := signalDate("2026-12-02"), signalDate("2026-12-03")

	response, err := service.Backtest(ctx, SignalBacktestRequest{DateFrom: &from, DateTo: &to, HoldDays: 1})
	require.NoError(t, err)
	require.False(t, response.Params.IncludeLimitUp)
	require.Equal(t, map[string]int{SignalGroupReplayConsensus: 1, SignalGroupReplayTopBlogger: 0, SignalGroupPool: 1}, response.Params.LimitUpExcluded)
	groups := groupsByKey(response)
	require.Equal(t, map[string][]string{"2026-12-02": {"600001.SH"}}, daySymbols(groups[SignalGroupReplayConsensus]), "600002 closed at its limit the session before the 12-03 buy")
	require.Equal(t, map[string][]string{"2026-12-02": {"600003.SH"}}, daySymbols(groups[SignalGroupReplayTopBlogger]))
	require.Equal(t, 5, groups[SignalGroupPool].ItemCount, "600002 stays in the 12-02 pool, bought before its limit-up")
	require.Equal(t, map[string][]string{"2026-12-02": {"600001.SH"}}, daySymbols(groups[SignalGroupActualConsensus]), "what went out is history")

	included, err := service.Backtest(ctx, SignalBacktestRequest{DateFrom: &from, DateTo: &to, HoldDays: 1, IncludeLimitUp: true})
	require.NoError(t, err)
	require.True(t, included.Params.IncludeLimitUp)
	require.Nil(t, included.Params.LimitUpExcluded)
	groups = groupsByKey(included)
	require.Equal(t, map[string][]string{"2026-12-02": {"600001.SH"}, "2026-12-03": {"600002.SH"}}, daySymbols(groups[SignalGroupReplayConsensus]))
	require.Equal(t, 6, groups[SignalGroupPool].ItemCount)

	cfg := service.runtime.Config()
	cfg.Notifications.Consensus.ExcludeLimitUp = true
	cfg.Notifications.CandidateRules = config.CandidateRulesConfig{WindowDays: 1, MinSignalDays: 2, Rules: []config.CandidateRuleConfig{
		{Key: "consensus_few", Label: "多人共识 · 少人推荐", Base: "consensus", FrozenFrom: "2026-12-02", MaxBloggers: 10},
	}}
	candidates, err := service.Candidates(ctx, SignalCandidateRequest{})
	require.NoError(t, err)
	require.Equal(t, 2, candidates.Candidates[0].BaseGroup.ItemCount, "the frozen base still holds 600002 on 12-03")

	today, err := service.Today(ctx)
	require.NoError(t, err)
	preview := today.Entries[0].Result
	require.Equal(t, "NOTHING_NEW", preview.SkipReason, "600001 is in cooldown and 600002 chases its limit-up")
	require.Equal(t, []string{"600002.SH"}, itemSymbols(preview.LimitUpItems))
	require.Equal(t, "CLOSED", preview.LimitUpItems[0].LimitUp)
}

func TestSignalFeaturesCheckTheRequest(t *testing.T) {
	service, _, _ := signalServiceFixture(t)
	report, err := service.Features(context.Background(), SignalFeatureRequest{WindowDays: 1})
	require.NoError(t, err)
	require.Equal(t, "2026-10-05", report.DateFrom, "60 days up to today")
	require.Equal(t, "2026-12-03", report.DateTo)
	require.Equal(t, "A_SHARE", report.AssetType)
	require.Equal(t, 3, report.ConsensusLookbackDays)
	require.Equal(t, 30, report.FirstMentionDays)
	require.Equal(t, 1, report.RankingWindowDays)
	require.Equal(t, 2, report.Overall.SignalCount, "four 600009 calls bought at two sessions")

	_, err = service.Features(context.Background(), SignalFeatureRequest{WindowDays: 7})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
	from := signalDate("2026-01-01")
	_, err = service.Features(context.Background(), SignalFeatureRequest{DateFrom: &from})
	require.ErrorIs(t, err, ErrInvalidSignalRequest)
	_, err = service.Features(context.Background(), SignalFeatureRequest{AssetType: "bond"})
	require.ErrorIs(t, err, stats.ErrInvalidFilter)
}

func TestSignalTodayPreviewsUntilTheDigestGoesOut(t *testing.T) {
	service, db, now := signalServiceFixture(t)
	ctx := context.Background()
	today, err := service.Today(ctx)
	require.NoError(t, err)
	require.Equal(t, "2026-12-03", today.Date)
	require.Len(t, today.Entries, 2)
	consensus := today.Entries[0]
	require.Equal(t, SignalTodayPreview, consensus.Status)
	require.True(t, consensus.Result.DryRun)
	require.Len(t, consensus.Result.Items, 1)
	require.Equal(t, "600002.SH", consensus.Result.Items[0].Symbol, "600001 went out yesterday and is in cooldown")

	*now = time.Date(2026, 12, 3, 8, 40, 0, 0, config.ChinaLocation)
	waiting, err := service.Today(ctx)
	require.NoError(t, err)
	require.Equal(t, SignalTodayWaiting, waiting.Entries[0].Status, "past 08:30 without a run means it waits for ingestion")

	sent, err := json.Marshal(NotificationResult{Kind: NotificationKindConsensus, Sent: true, Title: "多人共识 · 12月3日", Items: []NotificationItem{{Symbol: "600002.SH", SecurityName: "二号", BloggerCount: 3}}})
	require.NoError(t, err)
	nothing, err := json.Marshal(NotificationResult{Kind: NotificationKindTopBlogger, SkipReason: "NOTHING_NEW", Items: []NotificationItem{}})
	require.NoError(t, err)
	scheduled := time.Date(2026, 12, 3, 0, 30, 0, 0, time.UTC)
	finished := scheduled.Add(time.Minute)
	require.NoError(t, db.Exec(`INSERT INTO scheduled_task_runs(task_type,task_key,status,scheduled_at,input_json,output_json,config_version,finished_at) VALUES
		(14,'2026-12-03','SUCCEEDED',?,'{}',?,1,?),(15,'2026-12-03','SUCCEEDED',?,'{}',?,1,?)`, scheduled, sent, finished, scheduled, nothing, finished).Error)
	pushed, err := service.Today(ctx)
	require.NoError(t, err)
	require.Equal(t, SignalTodaySent, pushed.Entries[0].Status)
	require.Equal(t, "多人共识 · 12月3日", pushed.Entries[0].Result.Title)
	require.False(t, pushed.Entries[0].Result.DryRun)
	require.Equal(t, SignalTodayNothingNew, pushed.Entries[1].Status)
}

// A candidate rule is tracked from its freeze day: it cuts its replayed base
// as of each push and waits for enough signal days before a verdict.
func TestSignalCandidatesTrackTheFrozenRules(t *testing.T) {
	service, _, _ := signalServiceFixture(t)
	candidates := &service.runtime.Config().Notifications.CandidateRules
	*candidates = config.CandidateRulesConfig{WindowDays: 1, MinSignalDays: 2, Rules: []config.CandidateRuleConfig{
		{Key: "pool_few", Label: "全部新推荐 · 少人推荐", Base: "pool", FrozenFrom: "2026-12-02", MaxBloggers: 2},
		{Key: "later", Label: "以后再看", Base: "consensus", FrozenFrom: "2026-12-10", FirstMentionOnly: true},
	}}
	report, err := service.Candidates(context.Background(), SignalCandidateRequest{})
	require.NoError(t, err)
	require.Equal(t, "2026-12-03", report.Date)
	require.Len(t, report.Candidates, 2)

	few := report.Candidates[0]
	require.Equal(t, "同期全部新推荐（含追涨）", few.BaseLabel, "the frozen bases keep chased limit-ups")
	require.Equal(t, "2026-12-02", few.DateFrom)
	require.Equal(t, 2, few.Rule.MaxBloggers)
	require.Equal(t, 6, few.BaseGroup.ItemCount, "three symbols on each morning")
	require.Equal(t, 3, few.Candidate.ItemCount, "600002 and 600003 on 12-02; 600003 alone once 600002 had a third blogger")
	require.Equal(t, 2, few.SignalDays)
	require.NotNil(t, few.Versus)
	require.Less(t, *few.Versus.AvgDiff, 0.0, "the fixture's cheaper stocks gain more per session")
	require.Equal(t, SignalCandidateEven, few.Status, "two days leave a wide interval")
	require.Empty(t, few.Candidate.Days[0].Items, "the record is summarized, not listed")

	later := report.Candidates[1]
	require.Equal(t, SignalCandidateNotStarted, later.Status)
	require.Nil(t, later.Candidate)
	require.Empty(t, later.DateFrom)

	candidates.MinSignalDays = 3
	report, err = service.Candidates(context.Background(), SignalCandidateRequest{})
	require.NoError(t, err)
	require.Equal(t, SignalCandidateCollecting, report.Candidates[0].Status)

	candidates.Rules = nil
	report, err = service.Candidates(context.Background(), SignalCandidateRequest{})
	require.NoError(t, err)
	require.Empty(t, report.Candidates)
}
