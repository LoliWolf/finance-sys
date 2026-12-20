//go:build cgo

package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
	"finance-sys/internal/wiredesk"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakePoolDesk keeps subscriptions, a blacklist, stored posts and a pending
// queue like a desk does.
type fakePoolDesk struct {
	subscriptions []wiredesk.Subscription
	blacklist     []wiredesk.BlacklistEntry
	articles      map[int64][]wiredesk.Article
	pending       []wiredesk.Article
	followers     map[int64]int64
	notSynced     map[int64]bool
	failRead      error
	nextID        int64
	subscribed    []int64
	deleted       []int64
	acked         []int64
	now           time.Time
	// timeOut makes Subscribe create the subscription yet answer with a
	// timeout, as when the desk finishes after the caller gave up.
	timeOut map[int64]bool
}

func (d *fakePoolDesk) Subscriptions(context.Context) ([]wiredesk.Subscription, error) {
	return append([]wiredesk.Subscription(nil), d.subscriptions...), d.failRead
}

func (d *fakePoolDesk) Blacklist(context.Context) ([]wiredesk.BlacklistEntry, error) {
	return d.blacklist, d.failRead
}

func (d *fakePoolDesk) Subscribe(_ context.Context, userID int64, ackBaseline bool) (wiredesk.Subscription, error) {
	if !ackBaseline {
		return wiredesk.Subscription{}, errors.New("pool subscriptions must ACK their first posts")
	}
	for _, entry := range d.blacklist {
		if entry.UserID == userID {
			return wiredesk.Subscription{}, wiredesk.ErrBlacklisted
		}
	}
	for _, subscription := range d.subscriptions {
		if subscription.UserID == userID {
			return wiredesk.Subscription{}, wiredesk.ErrAlreadySubscribed
		}
	}
	d.nextID++
	subscription := wiredesk.Subscription{ID: 1000 + d.nextID, UserID: userID, ScreenName: fmt.Sprintf("用户%d", userID), Enabled: true,
		FollowersCount: d.followers[userID], BaselineDone: !d.notSynced[userID], CreatedAt: d.now, Origin: wiredesk.OriginPool}
	d.subscriptions = append(d.subscriptions, subscription)
	d.subscribed = append(d.subscribed, userID)
	if d.timeOut[userID] {
		return wiredesk.Subscription{}, fmt.Errorf("desk POST /api/subscriptions: %w", context.DeadlineExceeded)
	}
	return subscription, nil
}

func (d *fakePoolDesk) SetSubscriptionEnabled(_ context.Context, id int64, enabled bool) (wiredesk.Subscription, error) {
	for index := range d.subscriptions {
		if d.subscriptions[index].ID == id {
			d.subscriptions[index].Enabled = enabled
			return d.subscriptions[index], nil
		}
	}
	return wiredesk.Subscription{}, &wiredesk.APIError{StatusCode: 404}
}

func (d *fakePoolDesk) DeleteSubscription(_ context.Context, id int64, _ bool) error {
	for index, subscription := range d.subscriptions {
		if subscription.ID == id {
			d.subscriptions = append(d.subscriptions[:index], d.subscriptions[index+1:]...)
			d.deleted = append(d.deleted, subscription.UserID)
			return nil
		}
	}
	return &wiredesk.APIError{StatusCode: 404}
}

func (d *fakePoolDesk) AuthorArticles(_ context.Context, authorID int64, _ int) ([]wiredesk.Article, error) {
	return d.articles[authorID], nil
}

func (d *fakePoolDesk) Pending(_ context.Context, afterID int64, _ int) (wiredesk.Page, error) {
	var page wiredesk.Page
	for _, article := range d.pending {
		if article.ID > afterID {
			page.Items = append(page.Items, article)
		}
	}
	return page, nil
}

func (d *fakePoolDesk) Ack(_ context.Context, ids []int64, _ string) (wiredesk.AckResult, error) {
	d.acked = append(d.acked, ids...)
	return wiredesk.AckResult{Acked: ids}, nil
}

func (d *fakePoolDesk) subscription(userID int64) *wiredesk.Subscription {
	for index := range d.subscriptions {
		if d.subscriptions[index].UserID == userID {
			return &d.subscriptions[index]
		}
	}
	return nil
}

// fakePoolAnalyzer recommends in posts that say 推荐 and fails on 失败.
type fakePoolAnalyzer struct{ inputs []DryRunInput }

func (a *fakePoolAnalyzer) DryRunAnalysis(_ context.Context, input DryRunInput) (*DryRunResult, error) {
	a.inputs = append(a.inputs, input)
	text := string(input.Content)
	switch {
	case strings.Contains(text, "失败"):
		return nil, errors.New("llm http 503")
	case strings.Contains(text, "推荐"):
		return &DryRunResult{Intents: []domain.PlanIntent{{Symbol: "600001.SH"}}, Trackable: []domain.TrackablePlanIntent{{TSCode: "600001.SH", SecurityName: "一号股份",
			AssetType: domain.AssetTypeAShare, Direction: domain.TradeDirectionLong, ParticipationType: "RECOMMEND", Evidence: []domain.EvidenceSpan{{Text: "明确推荐一号股份"}}}}}, nil
	}
	return &DryRunResult{}, nil
}

type fakePoolStats struct {
	counts  *stats.PoolCounts
	request stats.PoolCountsRequest
}

func (f *fakePoolStats) PoolAccountCounts(_ context.Context, request stats.PoolCountsRequest) (*stats.PoolCounts, error) {
	f.request = request
	return f.counts, nil
}

type fakePoolBlacklister struct{ requests []BloggerBlacklistRequest }

func (f *fakePoolBlacklister) Blacklist(_ context.Context, request BloggerBlacklistRequest) (*BloggerBlacklistResponse, error) {
	f.requests = append(f.requests, request)
	return &BloggerBlacklistResponse{BatchID: "b1", Results: []BloggerBlacklistSourceResult{{Source: "ths", Requested: len(request.Items), Added: len(request.Items)}}}, nil
}

// poolSQLiteDDL mirrors migrations/20261219_blogger_pool.sql with types the
// SQLite driver scans into time.Time.
var poolSQLiteDDL = []string{
	`CREATE TABLE blogger_pool_accounts (id INTEGER PRIMARY KEY AUTOINCREMENT, source_type INTEGER NOT NULL, user_id INTEGER NOT NULL,
		screen_name TEXT NOT NULL DEFAULT '', followers_count INTEGER, status TEXT NOT NULL, status_reason TEXT NOT NULL DEFAULT '',
		status_changed_at DATETIME NOT NULL, origin TEXT NOT NULL, discovered_via TEXT NOT NULL DEFAULT '', desk_subscription_id INTEGER,
		subscribed_at DATETIME, candidate_at DATETIME, verified_at DATETIME, trial_started_at DATETIME, trial_ends_at DATETIME,
		promoted_at DATETIME, push_eligible_from DATETIME, reject_until DATETIME, proposal_action TEXT NOT NULL DEFAULT '',
		proposal_rule TEXT NOT NULL DEFAULT '', proposal_reason TEXT NOT NULL DEFAULT '', proposal_evaluation_id INTEGER,
		proposed_at DATETIME, snoozed_until DATETIME, note_rule TEXT NOT NULL DEFAULT '', last_evaluation_id INTEGER,
		created_at DATETIME NOT NULL, updated_at DATETIME NOT NULL, UNIQUE (source_type, user_id))`,
	`CREATE TABLE blogger_pool_samples (id INTEGER PRIMARY KEY AUTOINCREMENT, account_id INTEGER NOT NULL, desk_article_id INTEGER NOT NULL,
		status_id INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '', url TEXT NOT NULL DEFAULT '', published_at DATETIME,
		text_chars INTEGER NOT NULL DEFAULT 0, outcome TEXT NOT NULL, intent_count INTEGER NOT NULL DEFAULT 0, target_count INTEGER NOT NULL DEFAULT 0,
		targets_json TEXT, error_message TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '', agent_version TEXT NOT NULL DEFAULT '',
		config_version INTEGER NOT NULL, analyzed_at DATETIME NOT NULL)`,
	`CREATE TABLE blogger_pool_evaluations (id INTEGER PRIMARY KEY AUTOINCREMENT, account_id INTEGER NOT NULL, kind TEXT NOT NULL,
		window_from DATE NOT NULL, window_to DATE NOT NULL, docs INTEGER NOT NULL DEFAULT 0, analyzed_docs INTEGER NOT NULL DEFAULT 0,
		recommended_docs INTEGER NOT NULL DEFAULT 0, event_count INTEGER NOT NULL DEFAULT 0, labelled_events INTEGER NOT NULL DEFAULT 0,
		report_events INTEGER NOT NULL DEFAULT 0, evaluated_articles INTEGER NOT NULL DEFAULT 0, article_wins INTEGER NOT NULL DEFAULT 0,
		win_rate REAL, win_rate_lower REAL, win_rate_upper REAL, pool_median REAL, avg_excess REAL, last_article_date DATE,
		outcome TEXT NOT NULL, rules_json TEXT NOT NULL, config_version INTEGER NOT NULL, created_at DATETIME NOT NULL)`,
	`CREATE TABLE blogger_pool_decisions (id INTEGER PRIMARY KEY AUTOINCREMENT, account_id INTEGER NOT NULL, action TEXT NOT NULL,
		from_status TEXT NOT NULL DEFAULT '', to_status TEXT NOT NULL DEFAULT '', rule TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '',
		evaluation_id INTEGER, decided_by TEXT NOT NULL, desk_error TEXT NOT NULL DEFAULT '', undone_at DATETIME, created_at DATETIME NOT NULL)`,
}

type poolFixture struct {
	service     *BloggerPoolService
	db          *gorm.DB
	desks       map[string]*fakePoolDesk
	analyzer    *fakePoolAnalyzer
	stats       *fakePoolStats
	blacklister *fakePoolBlacklister
	now         *time.Time
}

func newPoolFixture(t *testing.T) *poolFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range poolSQLiteDDL {
		require.NoError(t, db.Exec(ddl).Error)
	}
	cfg := &config.Config{Meta: config.MetaConfig{Timezone: "Asia/Shanghai", ConfigVersion: 9}}
	cfg.LLM.Model = "test-model"
	for _, desk := range []*config.WireDeskDocumentSourceConfig{&cfg.ExternalDocuments.THS, &cfg.ExternalDocuments.Eastmoney, &cfg.ExternalDocuments.Xueqiu} {
		desk.Enabled, desk.BaseURL, desk.RequestTimeoutMS = true, "http://desk.test", 1000
	}
	cfg.ExternalDocuments.Eastmoney.Enabled, cfg.ExternalDocuments.Xueqiu.Enabled = false, false
	cfg.BloggerPool = config.BloggerPoolConfig{
		Enabled: true, WindowDays: 5, TargetEnabled: map[string]int{"ths": 4}, TargetTolerance: 0.1, ReportShareMinLabelled: 5,
		Admission: config.BloggerPoolAdmissionConfig{MinFollowers: 100, SampleLookbackDays: 30, SampleArticles: 3, DailyLimitPerSource: 4,
			WeeklyLimitPerSource: 30, Concurrency: 2, BaselineWaitSeconds: 0, RejectCooldownDays: 90},
		Trial:  config.BloggerPoolTrialConfig{Days: 30, MinRecommendedDocs: 1, MaxReportShare: 0.8, MinEvaluatedArticles: 8},
		Review: config.BloggerPoolReviewConfig{LookbackDays: 60, InactiveDays: 30, NeverRecommendedMinAnalyzed: 10, PoorMinEvaluatedArticles: 20, ReportShareNote: 0.8, SnoozeDays: 28},
	}
	now := time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC) // 11:00 in Shanghai
	fixture := &poolFixture{db: db, desks: map[string]*fakePoolDesk{}, analyzer: &fakePoolAnalyzer{}, now: &now,
		stats:       &fakePoolStats{counts: &stats.PoolCounts{Accounts: map[stats.PoolAccountKey]*stats.PoolAccountMetrics{}, LastArticleDate: map[stats.PoolAccountKey]time.Time{}}},
		blacklister: &fakePoolBlacklister{}}
	for _, key := range []string{"ths", "eastmoney", "xueqiu"} {
		fixture.desks[key] = &fakePoolDesk{articles: map[int64][]wiredesk.Article{}, followers: map[int64]int64{}, notSynced: map[int64]bool{}, now: now}
	}
	service := NewBloggerPoolService(db, config.NewRuntime(&config.Snapshot{Config: cfg}), fixture.stats, fixture.analyzer, fixture.blacklister, nil, nil)
	service.now = func() time.Time { return *fixture.now }
	service.sleep = func(context.Context, time.Duration) error { return nil }
	service.newDesk = func(name string, _ config.WireDeskDocumentSourceConfig) (poolDesk, error) {
		for key, label := range map[string]string{"ths": "同花顺", "eastmoney": "东方财富", "xueqiu": "雪球"} {
			if strings.HasPrefix(name, label) {
				return fixture.desks[key], nil
			}
		}
		return nil, fmt.Errorf("unknown desk %s", name)
	}
	fixture.service = service
	return fixture
}

func (f *poolFixture) account(t *testing.T, userID int64) db_model.BloggerPoolAccount {
	t.Helper()
	account, err := dal.BloggerPoolAccounts.GetByKey(context.Background(), f.db, uint16(domain.ExternalDocumentSourceTypeTHS), userID)
	require.NoError(t, err)
	return *account
}

func (f *poolFixture) insert(t *testing.T, account db_model.BloggerPoolAccount) db_model.BloggerPoolAccount {
	t.Helper()
	account.SourceType = uint16(domain.ExternalDocumentSourceTypeTHS)
	if account.Origin == "" {
		account.Origin = domain.BloggerPoolOriginLegacy
	}
	if account.StatusChangedAt.IsZero() {
		account.StatusChangedAt = f.now.AddDate(0, 0, -100)
	}
	account.CreatedAt, account.UpdatedAt = account.StatusChangedAt, account.StatusChangedAt
	require.NoError(t, dal.BloggerPoolAccounts.Create(context.Background(), f.db, &account))
	return account
}

func ths(userID int64) stats.PoolAccountKey {
	return stats.PoolAccountKey{SourceType: int(domain.ExternalDocumentSourceTypeTHS), UserID: userID}
}

func TestPoolSyncImportsLegacyAccountsThenFollowsTheDesk(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	created := f.now.AddDate(0, -6, 0)
	desk.subscriptions = []wiredesk.Subscription{
		{ID: 1, UserID: 101, ScreenName: "甲", Enabled: true, FollowersCount: 500, CreatedAt: created},
		{ID: 2, UserID: 102, ScreenName: "乙", Enabled: false, CreatedAt: created},
		{ID: 3, UserID: 103, ScreenName: "丙", Enabled: false, Blacklisted: true, CreatedAt: created},
	}
	desk.blacklist = []wiredesk.BlacklistEntry{{UserID: 103, ScreenName: "丙"}, {UserID: 104, ScreenName: "丁", Reason: "从未出推荐"}}

	result, err := f.service.Sync(ctx)
	require.NoError(t, err)
	require.Equal(t, 4, result.Sources[0].Imported)
	require.Equal(t, 1, result.Sources[0].Enabled)
	require.False(t, result.Sources[1].Reachable, "a disabled desk is skipped")
	active := f.account(t, 101)
	require.Equal(t, string(domain.BloggerPoolStatusActive), active.Status)
	require.Equal(t, domain.BloggerPoolOriginLegacy, active.Origin)
	require.NotNil(t, active.PushEligibleFrom, "legacy accounts always count for the digests")
	require.Equal(t, string(domain.BloggerPoolStatusUnsubscribed), f.account(t, 102).Status)
	require.Equal(t, string(domain.BloggerPoolStatusBlacklisted), f.account(t, 103).Status)
	require.Equal(t, string(domain.BloggerPoolStatusBlacklisted), f.account(t, 104).Status)
	require.NotNil(t, f.account(t, 104).PushEligibleFrom, "a blacklisted legacy account's old posts keep counting in replays")

	// Subscribed on the desk after the pool existed: a trial, out of the digests.
	desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: 5, UserID: 105, ScreenName: "戊", Enabled: true, FollowersCount: 300, CreatedAt: f.now.AddDate(0, 0, -2)})
	desk.subscriptions[0].Enabled = false
	result, err = f.service.Sync(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.Sources[0].Added)
	require.Equal(t, 1, result.Sources[0].Changed)
	trial := f.account(t, 105)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), trial.Status)
	require.Equal(t, domain.BloggerPoolOriginManual, trial.Origin)
	require.Nil(t, trial.PushEligibleFrom)
	require.WithinDuration(t, f.now.AddDate(0, 0, 28), *trial.TrialEndsAt, time.Second, "the trial started when the desk subscribed")
	require.Equal(t, string(domain.BloggerPoolStatusUnsubscribed), f.account(t, 101).Status, "paused on the desk")

	// Resumed on the desk: active again; removed on the desk: out.
	desk.subscriptions[0].Enabled = true
	desk.subscriptions = desk.subscriptions[:3]
	_, err = f.service.Sync(ctx)
	require.NoError(t, err)
	require.Equal(t, string(domain.BloggerPoolStatusActive), f.account(t, 101).Status)
	require.Equal(t, string(domain.BloggerPoolStatusUnsubscribed), f.account(t, 105).Status)

	desk.failRead = errors.New("connection refused")
	result, err = f.service.Sync(ctx)
	require.NoError(t, err)
	require.False(t, result.Sources[0].Reachable)
	require.Equal(t, string(domain.BloggerPoolStatusActive), f.account(t, 101).Status, "an unreachable desk changes nothing")
}

func samplePost(id int64, author int64, text string, published time.Time) wiredesk.Article {
	return wiredesk.Article{ID: id, StatusID: 9000 + id, Author: wiredesk.Author{ID: author, Name: fmt.Sprintf("用户%d", author)}, Text: text, PublishedAt: &published, SyncedAt: published}
}

func TestPoolAdmissionSamplesCandidatesWithinBudget(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	desk.subscriptions = []wiredesk.Subscription{{ID: 1, UserID: 100, Enabled: true, FollowersCount: 900, CreatedAt: f.now.AddDate(-1, 0, 0)}}
	_, err := f.service.Sync(ctx) // imports the legacy pool
	require.NoError(t, err)

	fifty := int64(50)
	recent := f.now.Add(-48 * time.Hour)
	for index, userID := range []int64{201, 202, 203, 204, 205, 206} {
		candidate := db_model.BloggerPoolAccount{UserID: userID, Status: string(domain.BloggerPoolStatusCandidate), Origin: domain.BloggerPoolOriginDiscovery}
		at := f.now.Add(time.Duration(index) * time.Minute)
		candidate.CandidateAt = &at
		if userID == 201 {
			candidate.FollowersCount = &fifty
		}
		f.insert(t, candidate)
		desk.followers[userID] = 1000
	}
	desk.articles[202] = []wiredesk.Article{samplePost(1, 202, "今天推荐一号股份", recent), samplePost(2, 202, "闲聊", recent)}
	desk.articles[203] = []wiredesk.Article{samplePost(3, 203, "闲聊", recent), samplePost(4, 203, "复盘", recent)}
	desk.articles[204] = []wiredesk.Article{samplePost(5, 204, "推荐但太旧", f.now.AddDate(0, 0, -40))}
	desk.articles[205] = []wiredesk.Article{samplePost(6, 205, "模型失败", recent)}

	result, err := f.service.RunAdmission(ctx)
	require.NoError(t, err)
	summary := result.source("ths")
	require.Equal(t, 4, summary.Budget)
	require.Equal(t, 4, summary.Started, "the low-follower candidate is turned down without subscribing")
	require.Equal(t, []int64{202, 203, 204, 205}, desk.subscribed)
	require.Equal(t, 1, summary.Admitted)
	require.Equal(t, 3, summary.Rejected)
	require.Equal(t, 1, summary.Failed)
	require.Equal(t, 1, result.SampleFailures)

	require.Equal(t, string(domain.BloggerPoolStatusRejected), f.account(t, 201).Status)
	admitted := f.account(t, 202)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), admitted.Status)
	require.Nil(t, admitted.PushEligibleFrom, "trials stay out of the digests")
	require.WithinDuration(t, f.now.AddDate(0, 0, 30), *admitted.TrialEndsAt, time.Second)
	require.NotNil(t, desk.subscription(202), "the admitted subscription stays")
	for _, userID := range []int64{203, 204} {
		rejected := f.account(t, userID)
		require.Equal(t, string(domain.BloggerPoolStatusRejected), rejected.Status)
		require.WithinDuration(t, f.now.AddDate(0, 0, 90), *rejected.RejectUntil, time.Second)
		require.Nil(t, desk.subscription(userID), "rejected candidates leave the desk")
	}
	require.Equal(t, domain.BloggerPoolRuleNoRecentArticles, latestDecision(t, f, 204).Rule)
	require.Equal(t, string(domain.BloggerPoolStatusVerifying), f.account(t, 205).Status, "failed samples are retried")
	require.Equal(t, string(domain.BloggerPoolStatusCandidate), f.account(t, 206).Status, "over today's budget")

	samples, err := dal.BloggerPoolSamples.ListByAccountIDs(ctx, f.db, []int64{admitted.ID})
	require.NoError(t, err)
	require.Len(t, samples, 2)
	require.Contains(t, []string{samples[0].Outcome, samples[1].Outcome}, poolSampleRecommended)
	require.Equal(t, "test-model", samples[0].Model)
	require.Contains(t, f.analyzer.inputs[0].FileName, "ths-")
	require.Contains(t, string(f.analyzer.inputs[0].Content), "作者：", "samples are rendered like ingested posts")

	// The next day the failed one is analysed again and the waiting one starts.
	*f.now = f.now.Add(24 * time.Hour)
	desk.articles[205] = []wiredesk.Article{samplePost(7, 205, "推荐一号股份", f.now.Add(-time.Hour))}
	result, err = f.service.RunAdmission(ctx)
	require.NoError(t, err)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), f.account(t, 205).Status)
	require.Equal(t, string(domain.BloggerPoolStatusRejected), f.account(t, 206).Status, "no posts at all")
}

func TestPoolAdmissionSamplesASubscriptionThatOutlivedItsTimeout(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	desk.subscriptions = []wiredesk.Subscription{{ID: 1, UserID: 100, Enabled: true, FollowersCount: 900, CreatedAt: f.now.AddDate(-1, 0, 0)}}
	_, err := f.service.Sync(ctx) // imports the legacy pool
	require.NoError(t, err)

	at := *f.now
	f.insert(t, db_model.BloggerPoolAccount{UserID: 301, Status: string(domain.BloggerPoolStatusCandidate), Origin: domain.BloggerPoolOriginDiscovery, CandidateAt: &at})
	desk.followers[301] = 1000
	desk.timeOut = map[int64]bool{301: true}
	desk.articles[301] = []wiredesk.Article{samplePost(1, 301, "今天推荐一号股份", f.now.Add(-time.Hour))}

	result, err := f.service.RunAdmission(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, result.source("ths").Started)
	require.Equal(t, domain.BloggerPoolRuleSubscribeFailed, latestDecision(t, f, 301).Rule)
	require.NotNil(t, desk.subscription(301), "the desk finished the subscribe after the caller gave up")

	// Any later sync sees the enabled subscription the pool made; it must not
	// start a trial that skips the sample check.
	_, err = f.service.Sync(ctx)
	require.NoError(t, err)
	waiting := f.account(t, 301)
	require.Equal(t, string(domain.BloggerPoolStatusCandidate), waiting.Status)
	require.Equal(t, desk.subscription(301).ID, *waiting.DeskSubscriptionID)

	// The next admission adopts the subscription instead of subscribing again.
	*f.now = f.now.Add(24 * time.Hour)
	desk.timeOut = nil
	result, err = f.service.RunAdmission(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, result.source("ths").Started)
	require.Equal(t, []int64{301}, desk.subscribed, "subscribed once")
	admitted := f.account(t, 301)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), admitted.Status)
	require.Equal(t, domain.BloggerPoolRuleAdmitted, latestDecision(t, f, 301).Rule)
	require.NotEmpty(t, f.analyzer.inputs, "the account was sampled")
}

func TestPoolSyncStartsTrialForSubscriptionMadeOnTheDesk(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	desk.subscriptions = []wiredesk.Subscription{{ID: 1, UserID: 100, Enabled: true, FollowersCount: 900, CreatedAt: f.now.AddDate(-1, 0, 0)}}
	_, err := f.service.Sync(ctx)
	require.NoError(t, err)

	at := *f.now
	f.insert(t, db_model.BloggerPoolAccount{UserID: 302, Status: string(domain.BloggerPoolStatusCandidate), Origin: domain.BloggerPoolOriginDiscovery, CandidateAt: &at})
	desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: 2, UserID: 302, Enabled: true, FollowersCount: 900, CreatedAt: *f.now, Origin: "manual"})
	_, err = f.service.Sync(ctx)
	require.NoError(t, err)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), f.account(t, 302).Status)
	require.Equal(t, domain.BloggerPoolRuleDeskEnabled, latestDecision(t, f, 302).Rule)
}

func latestDecision(t *testing.T, f *poolFixture, userID int64) db_model.BloggerPoolDecision {
	t.Helper()
	decisions, err := dal.BloggerPoolDecisions.ListByAccount(context.Background(), f.db, f.account(t, userID).ID, 1)
	require.NoError(t, err)
	require.NotEmpty(t, decisions)
	return decisions[0]
}

func TestPoolTrialPromotesAndDropsFinishedTrials(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	started, ended, running := f.now.AddDate(0, 0, -31), f.now.AddDate(0, 0, -1), f.now.AddDate(0, 0, 10)
	for _, userID := range []int64{301, 302, 303} {
		desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: userID, UserID: userID, Enabled: true, FollowersCount: 500, CreatedAt: started})
	}
	desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: 400, UserID: 400, Enabled: true, FollowersCount: 500, CreatedAt: started})
	desk.pending = []wiredesk.Article{samplePost(77, 302, "待分析", *f.now)}
	f.insert(t, db_model.BloggerPoolAccount{UserID: 400, Status: string(domain.BloggerPoolStatusActive), PushEligibleFrom: &stats.PoolLegacyEligibleFrom})
	for userID, ends := range map[int64]time.Time{301: ended, 302: ended, 303: running} {
		ends := ends
		f.insert(t, db_model.BloggerPoolAccount{UserID: userID, Status: string(domain.BloggerPoolStatusTrial), Origin: domain.BloggerPoolOriginDiscovery,
			TrialStartedAt: &started, TrialEndsAt: &ends})
	}
	f.stats.counts.Accounts[ths(301)] = &stats.PoolAccountMetrics{Docs: 6, AnalyzedDocs: 6, RecommendedDocs: 3, EventCount: 4, LabelledEvents: 4}
	f.stats.counts.Accounts[ths(303)] = &stats.PoolAccountMetrics{Docs: 2, AnalyzedDocs: 2}

	result, err := f.service.RunTrial(ctx)
	require.NoError(t, err)
	require.Equal(t, 3, result.Evaluated)
	require.Equal(t, 1, result.Promoted)
	require.Equal(t, 1, result.Dropped)
	promoted := f.account(t, 301)
	require.Equal(t, string(domain.BloggerPoolStatusActive), promoted.Status)
	require.NotNil(t, promoted.PushEligibleFrom, "promoted accounts count for the digests from now on")
	require.WithinDuration(t, *f.now, *promoted.PushEligibleFrom, time.Second)
	dropped := f.account(t, 302)
	require.Equal(t, string(domain.BloggerPoolStatusDropped), dropped.Status)
	require.False(t, desk.subscription(302).Enabled, "dropped accounts are paused, not deleted")
	require.Equal(t, []int64{77}, desk.acked, "their pending posts are ACKed")
	require.Equal(t, domain.BloggerPoolRuleTrialNoArticles, latestDecision(t, f, 302).Rule)
	running303 := f.account(t, 303)
	require.Equal(t, string(domain.BloggerPoolStatusTrial), running303.Status)
	require.NotNil(t, running303.LastEvaluationID)
	require.Equal(t, day0(started), f.stats.request.AccountFrom[ths(303)], "a trial counts from its start")

	// Restoring the dropped account makes it active again on the desk.
	actions, err := f.service.Act(ctx, PoolActionRequest{Action: PoolActionPromote, AccountIDs: []int64{dropped.ID}})
	require.NoError(t, err)
	require.True(t, actions.Items[0].OK, actions.Items[0].Error)
	require.True(t, desk.subscription(302).Enabled)
	require.Equal(t, string(domain.BloggerPoolStatusActive), f.account(t, 302).Status)
}

// day0 is the Shanghai calendar day of at, as the trial counts use it.
func day0(at time.Time) time.Time {
	local := at.In(time.FixedZone("CST", 8*3600))
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

func TestPoolReviewProposesAndOperatorsDecide(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	desk := f.desks["ths"]
	longAgo := f.now.AddDate(-1, 0, 0)
	snoozed := f.now.AddDate(0, 0, 5)
	for _, userID := range []int64{401, 402, 403, 404, 405, 406, 407, 410, 411, 412} {
		desk.subscriptions = append(desk.subscriptions, wiredesk.Subscription{ID: userID, UserID: userID, Enabled: true, FollowersCount: 500, CreatedAt: longAgo})
		account := db_model.BloggerPoolAccount{UserID: userID, Status: string(domain.BloggerPoolStatusActive), PushEligibleFrom: &stats.PoolLegacyEligibleFrom, SubscribedAt: &longAgo}
		switch userID {
		case 406:
			account.ProposalAction, account.ProposalRule, account.ProposalReason = domain.BloggerPoolProposalUnsubscribe, domain.BloggerPoolRuleInactive, "旧建议"
		case 407:
			account.SnoozedUntil = &snoozed
		}
		f.insert(t, account)
	}
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	recent := today.AddDate(0, 0, -3)
	for _, userID := range []int64{402, 403, 404, 405, 406, 410, 411, 412} {
		f.stats.counts.LastArticleDate[ths(userID)] = recent
	}
	f.stats.counts.LastArticleDate[ths(401)] = today.AddDate(0, 0, -45)
	f.stats.counts.LastArticleDate[ths(407)] = today.AddDate(0, 0, -45)
	accounts := f.stats.counts.Accounts
	accounts[ths(402)] = &stats.PoolAccountMetrics{Docs: 12, AnalyzedDocs: 12}
	accounts[ths(403)] = &stats.PoolAccountMetrics{Docs: 30, AnalyzedDocs: 30, RecommendedDocs: 30, EventCount: 30, EvaluatedArticles: 25, ArticleWins: 3}
	accounts[ths(404)] = &stats.PoolAccountMetrics{Docs: 10, AnalyzedDocs: 10, RecommendedDocs: 10, EventCount: 10, LabelledEvents: 10, ReportEvents: 9}
	for _, userID := range []int64{405, 406, 410, 411, 412} {
		accounts[ths(userID)] = &stats.PoolAccountMetrics{Docs: 30, AnalyzedDocs: 30, RecommendedDocs: 20, EventCount: 20, EvaluatedArticles: 25, ArticleWins: 14}
	}
	desk.pending = []wiredesk.Article{samplePost(88, 401, "待分析", *f.now)}

	result, err := f.service.RunReview(ctx)
	require.NoError(t, err)
	require.Equal(t, 10, result.Evaluated)
	require.Equal(t, 3, result.NewProposals)
	require.Equal(t, 1, result.Resolved)
	require.Equal(t, 1, result.Notes)
	require.Equal(t, map[string]int{domain.BloggerPoolRuleInactive: 1, domain.BloggerPoolRuleNeverRecommended: 1, domain.BloggerPoolRulePoorWinRate: 1}, result.Open)
	require.Equal(t, domain.BloggerPoolProposalUnsubscribe, f.account(t, 401).ProposalAction)
	require.Equal(t, domain.BloggerPoolProposalBlacklist, f.account(t, 402).ProposalAction)
	require.Equal(t, domain.BloggerPoolRulePoorWinRate, f.account(t, 403).ProposalRule)
	require.Equal(t, domain.BloggerPoolRuleReportHeavy, f.account(t, 404).NoteRule)
	require.Empty(t, f.account(t, 404).ProposalAction, "a report-heavy account is only tagged")
	require.Empty(t, f.account(t, 405).ProposalAction)
	require.Empty(t, f.account(t, 406).ProposalAction, "a proposal that no longer applies is withdrawn")
	require.Empty(t, f.account(t, 407).ProposalAction, "a dismissed account stays quiet while snoozed")
	require.Equal(t, string(domain.BloggerPoolStatusActive), f.account(t, 401).Status, "the review only proposes")

	// A second review keeps the open proposals without raising them again.
	result, err = f.service.RunReview(ctx)
	require.NoError(t, err)
	require.Zero(t, result.NewProposals)
	require.Equal(t, 3, len(result.Open))

	actions, err := f.service.Act(ctx, PoolActionRequest{Action: PoolActionConfirm, AccountIDs: []int64{f.account(t, 401).ID, f.account(t, 402).ID}})
	require.NoError(t, err)
	for _, item := range actions.Items {
		require.True(t, item.OK, item.Error)
	}
	require.Equal(t, string(domain.BloggerPoolStatusUnsubscribed), f.account(t, 401).Status)
	require.False(t, desk.subscription(401).Enabled)
	require.Equal(t, []int64{88}, desk.acked)
	require.Equal(t, string(domain.BloggerPoolStatusBlacklisted), f.account(t, 402).Status)
	require.Len(t, f.blacklister.requests, 1)
	require.Equal(t, "402", f.blacklister.requests[0].Items[0].UserID)

	_, err = f.service.Act(ctx, PoolActionRequest{Action: PoolActionDismiss, AccountIDs: []int64{f.account(t, 403).ID}})
	require.NoError(t, err)
	dismissed := f.account(t, 403)
	require.Empty(t, dismissed.ProposalAction)
	require.WithinDuration(t, f.now.AddDate(0, 0, 28), *dismissed.SnoozedUntil, time.Second)

	_, err = f.service.Act(ctx, PoolActionRequest{Action: PoolActionRetrial, AccountIDs: []int64{f.account(t, 405).ID}})
	require.NoError(t, err)
	failed, err := f.service.Act(ctx, PoolActionRequest{Action: PoolActionRetrial, AccountIDs: []int64{f.account(t, 405).ID}})
	require.NoError(t, err)
	require.False(t, failed.Items[0].OK, "legacy accounts have no trial")
	_, err = f.service.Act(ctx, PoolActionRequest{Action: "explode", AccountIDs: []int64{1}})
	require.ErrorIs(t, err, ErrInvalidPoolRequest)
}

func TestPoolAddCandidatesSkipsKnownAccounts(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	coolingUntil := f.now.AddDate(0, 0, 10)
	f.insert(t, db_model.BloggerPoolAccount{UserID: 501, Status: string(domain.BloggerPoolStatusActive)})
	f.insert(t, db_model.BloggerPoolAccount{UserID: 502, Status: string(domain.BloggerPoolStatusRejected), RejectUntil: &coolingUntil})
	f.insert(t, db_model.BloggerPoolAccount{UserID: 503, Status: string(domain.BloggerPoolStatusBlacklisted)})
	f.insert(t, db_model.BloggerPoolAccount{UserID: 504, Status: string(domain.BloggerPoolStatusDropped)})
	result, err := f.service.AddCandidates(ctx, PoolCandidateRequest{Note: "手动挑的", Items: []PoolCandidateTarget{
		{Source: "ths", UserID: "501"}, {Source: "ths", UserID: "502"}, {Source: "ths", UserID: "503"}, {Source: "ths", UserID: "504"},
		{Source: "ths", UserID: "505", ScreenName: "新人"}, {Source: "ths", UserID: "505"},
	}})
	require.NoError(t, err)
	require.Len(t, result.Items, 5, "duplicates are folded")
	added := map[string]bool{}
	for _, item := range result.Items {
		added[item.UserID] = item.Added
	}
	require.Equal(t, map[string]bool{"501": false, "502": false, "503": false, "504": true, "505": true}, added)
	candidate := f.account(t, 505)
	require.Equal(t, string(domain.BloggerPoolStatusCandidate), candidate.Status)
	require.Equal(t, "新人", candidate.ScreenName)
	require.Contains(t, candidate.DiscoveredVia, "手动挑的")
	_, err = f.service.AddCandidates(ctx, PoolCandidateRequest{Items: []PoolCandidateTarget{{Source: "openlist", UserID: "1"}}})
	require.ErrorIs(t, err, ErrInvalidPoolRequest)
}

// fakeDiscoveryDesk adds a discovery run that finishes on the first poll.
type fakeDiscoveryDesk struct {
	*fakePoolDesk
	candidates []wiredesk.DiscoveryCandidate
	requested  []int
	run        wiredesk.DiscoveryRun
}

func (d *fakeDiscoveryDesk) StartDiscovery(_ context.Context, maxRequests int, maxCandidates int) (wiredesk.DiscoveryRun, error) {
	d.requested = append(d.requested, maxCandidates)
	d.run = wiredesk.DiscoveryRun{ID: 7, Status: wiredesk.DiscoveryRunning, MaxRequests: maxRequests, MaxCandidates: maxCandidates}
	return d.run, nil
}

func (d *fakeDiscoveryDesk) DiscoveryRunByID(context.Context, int64) (wiredesk.DiscoveryRun, error) {
	d.run.Status, d.run.Requests, d.run.Candidates = wiredesk.DiscoverySucceeded, 42, len(d.candidates)
	return d.run, nil
}

func (d *fakeDiscoveryDesk) DiscoveryCandidates(context.Context, int64, int) ([]wiredesk.DiscoveryCandidate, error) {
	return d.candidates, nil
}

func TestPoolDiscoveryQueuesNewCandidatesWithinTheWeeklyBudget(t *testing.T) {
	f := newPoolFixture(t)
	ctx := context.Background()
	cfg := f.service.runtime.Config()
	cfg.BloggerPool.Discovery = config.BloggerPoolDiscoveryConfig{Sources: []string{"ths"}, MaxRequests: 100, MaxCandidatesPerSource: 2, RunTimeoutMinutes: 5}
	discovery := &fakeDiscoveryDesk{fakePoolDesk: f.desks["ths"]}
	f.service.newDesk = func(string, config.WireDeskDocumentSourceConfig) (poolDesk, error) { return discovery, nil }
	discovery.subscriptions = []wiredesk.Subscription{{ID: 1, UserID: 603, Enabled: true, CreatedAt: f.now.AddDate(-1, 0, 0)}}
	_, err := f.service.Sync(ctx)
	require.NoError(t, err)
	expired := f.now.AddDate(0, 0, -1)
	f.insert(t, db_model.BloggerPoolAccount{UserID: 604, Status: string(domain.BloggerPoolStatusRejected), Origin: domain.BloggerPoolOriginDiscovery, RejectUntil: &expired})
	for index, candidate := range []struct {
		userID    int64
		followers int64
	}{{601, 500}, {602, 50}, {603, 900}, {604, 300}, {605, 300}, {606, 300}, {607, 300}} {
		followers := &candidate.followers
		if candidate.userID == 606 {
			followers = nil // not shown by the channel: admission checks it
		}
		discovery.candidates = append(discovery.candidates, wiredesk.DiscoveryCandidate{RunID: 7, UserID: candidate.userID, ScreenName: fmt.Sprintf("候选%d", candidate.userID),
			FollowersCount: followers, Channels: []string{"热帖"}, SignalScore: 1 - float64(index)/10})
	}

	result, err := f.service.RunDiscovery(ctx)
	require.NoError(t, err)
	summary := result.Sources[0]
	require.Equal(t, 4, summary.Budget, "the desk is below target, so the budget doubles")
	require.Equal(t, []int{12}, discovery.requested)
	require.Equal(t, wiredesk.DiscoverySucceeded, summary.RunStatus)
	require.Equal(t, 4, summary.Added)
	require.Equal(t, 1, summary.Known)
	for _, userID := range []int64{601, 604, 605, 606} {
		account := f.account(t, userID)
		require.Equal(t, string(domain.BloggerPoolStatusCandidate), account.Status)
		require.Contains(t, account.DiscoveredVia, "热帖")
	}
	_, err = dal.BloggerPoolAccounts.GetByKey(ctx, f.db, uint16(domain.ExternalDocumentSourceTypeTHS), 602)
	require.ErrorIs(t, err, dal.ErrNotFound, "too few followers to be worth a sample")

	result, err = f.service.RunDiscovery(ctx)
	require.NoError(t, err)
	require.Equal(t, "本周名额已满或池子已达目标", result.Sources[0].Skipped, "the week's budget is used up")
}
