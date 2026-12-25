//go:build cgo

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/ntfy"
	"finance-sys/internal/stats"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeNotificationStats struct {
	consensus       []stats.ConsensusCandidate
	consensusFrom   time.Time
	ranking         []stats.BloggerRankingItem
	rankingFilter   stats.Filter
	recommendations []stats.RecentRecommendation
	limitUps        map[string]stats.LimitUp
	limitUpCalls    []time.Time
}

func (f *fakeNotificationStats) BloggerRankings(_ context.Context, filter stats.Filter) (*stats.BloggerRankingResponse, error) {
	f.rankingFilter = filter
	return &stats.BloggerRankingResponse{Items: f.ranking}, nil
}

func (f *fakeNotificationStats) ConsensusCandidates(_ context.Context, from time.Time, _ time.Time, _ int) ([]stats.ConsensusCandidate, error) {
	f.consensusFrom = from
	return f.consensus, nil
}

func (f *fakeNotificationStats) RecentRecommendations(_ context.Context, _ []int64, _ time.Time, _ string) ([]stats.RecentRecommendation, error) {
	return f.recommendations, nil
}

func (f *fakeNotificationStats) LimitUps(_ context.Context, codes []string, sentAt time.Time) (map[string]stats.LimitUp, error) {
	f.limitUpCalls = append(f.limitUpCalls, sentAt)
	result := make(map[string]stats.LimitUp, len(codes))
	for _, code := range codes {
		result[strings.ToUpper(code)] = f.limitUps[strings.ToUpper(code)]
	}
	return result, nil
}

type fakePublisher struct{ messages []ntfy.Message }

func (f *fakePublisher) Publish(_ context.Context, _ string, _ time.Duration, message ntfy.Message) (string, error) {
	f.messages = append(f.messages, message)
	return fmt.Sprintf("msg-%d", len(f.messages)), nil
}

func notificationFixture(t *testing.T) (*NotificationService, *fakeNotificationStats, *fakePublisher, *gorm.DB, *time.Time) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec(`CREATE TABLE notification_deliveries (
		id INTEGER PRIMARY KEY AUTOINCREMENT, scheduled_task_run_id INTEGER NOT NULL DEFAULT 0, channel TEXT NOT NULL,
		kind TEXT NOT NULL, item_key TEXT NOT NULL, symbol TEXT NOT NULL DEFAULT '', blogger_id INTEGER NOT NULL DEFAULT 0,
		recommendation_event_id INTEGER NOT NULL DEFAULT 0, blogger_count INTEGER NOT NULL DEFAULT 0,
		message_id TEXT NOT NULL DEFAULT '', created_at DATETIME NOT NULL)`).Error)
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.Notifications.Ntfy = config.NtfyNotificationConfig{Enabled: true, BaseURL: "http://ntfy.test", Topic: "notify", LinkBaseURL: "http://console.test/", RequestTimeoutMS: 1000, Priority: 3}
	cfg.Notifications.Consensus = config.ConsensusNotificationConfig{Enabled: true, LookbackDays: 3, MinBloggers: 5, CooldownDays: 7, MaxItems: 15}
	cfg.Notifications.TopBloggers = config.TopBloggerNotificationConfig{Enabled: true, WindowDays: 5, RankingLookbackDays: 30, TopN: 3, MinSampleCount: 1, MinArticleCount: 3, RecommendationLookbackDays: 3, MaxItems: 30}
	fakeStats, publisher := &fakeNotificationStats{}, &fakePublisher{}
	service := NewNotificationService(db, config.NewRuntime(&config.Snapshot{Config: cfg}), fakeStats, publisher, nil)
	now := time.Date(2026, time.November, 30, 8, 30, 0, 0, config.ChinaLocation)
	service.now = func() time.Time { return now }
	return service, fakeStats, publisher, db, &now
}

func TestConsensusDigestPushesEachSymbolOncePerCooldown(t *testing.T) {
	service, fakeStats, publisher, db, now := notificationFixture(t)
	latest := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	fakeStats.consensus = []stats.ConsensusCandidate{
		{TSCode: "603256.SH", SecurityName: "宏和科技", AssetType: "A_SHARE", BloggerCount: 7, BloggerNames: []string{"甲", "乙", "丙", "丁"}, LatestRecommendDate: latest},
		{TSCode: "BK1136.DC", SecurityName: "光通信模块", AssetType: "SECTOR", BloggerCount: 5, BloggerNames: []string{"甲", "乙"}, LatestRecommendDate: latest},
	}
	ctx := context.WithValue(context.Background(), scheduledTaskRunIDKey{}, int64(42))

	first, err := service.Run(ctx, NotificationKindConsensus, false)
	require.NoError(t, err)
	require.True(t, first.Sent)
	require.Equal(t, "2026-11-28", fakeStats.consensusFrom.Format(time.DateOnly), "a 3-day lookback includes today")
	require.Len(t, publisher.messages, 1)
	message := publisher.messages[0]
	require.Equal(t, "多人共识 · 11月30日", message.Title)
	require.Equal(t, "notify", message.Topic)
	require.Equal(t, "http://console.test/signals", message.Click, "messages open today's signals")
	require.Contains(t, message.Message, "1. 宏和科技 603256.SH · 7 位：甲、乙、丙 等")
	require.Contains(t, message.Message, "2. 光通信模块 BK1136.DC（板块） · 5 位：甲、乙")
	var deliveries []db_model.NotificationDelivery
	require.NoError(t, db.Order("id").Find(&deliveries).Error)
	require.Len(t, deliveries, 2)
	require.Equal(t, int64(42), deliveries[0].ScheduledTaskRunID)
	require.Equal(t, "603256.SH", deliveries[0].ItemKey)
	require.EqualValues(t, 7, deliveries[0].BloggerCount)
	require.Equal(t, "msg-1", deliveries[0].MessageID)

	again, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.False(t, again.Sent)
	require.Equal(t, "NOTHING_NEW", again.SkipReason)
	require.Len(t, publisher.messages, 1, "nothing new means no message")

	*now = now.AddDate(0, 0, 8)
	afterCooldown, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.True(t, afterCooldown.Sent)
	require.Len(t, afterCooldown.Items, 2)
}

func TestConsensusDigestTruncatesAtMaxItemsAndKeepsTheRestPending(t *testing.T) {
	service, fakeStats, publisher, db, _ := notificationFixture(t)
	service.runtime.Config().Notifications.Consensus.MaxItems = 2
	for index := 0; index < 5; index++ {
		fakeStats.consensus = append(fakeStats.consensus, stats.ConsensusCandidate{TSCode: fmt.Sprintf("60000%d.SH", index), SecurityName: "标的", BloggerCount: 9 - index, BloggerNames: []string{"甲"}})
	}
	result, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	require.Equal(t, 3, result.TruncatedCount)
	require.Contains(t, publisher.messages[0].Message, "…另有 3 只")
	var count int64
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Count(&count).Error)
	require.EqualValues(t, 2, count, "truncated symbols are not recorded and go out next time")
}

func itemSymbols(items []NotificationItem) []string {
	symbols := make([]string, 0, len(items))
	for _, item := range items {
		symbols = append(symbols, item.Symbol)
	}
	return symbols
}

// With exclude_limit_up on, a symbol whose last session before the buy closed
// at or touched the up limit stays out of the message and the ledger, so it
// goes out once it no longer chases. The switch off asks nothing.
func TestConsensusDigestLeavesOutChasedLimitUps(t *testing.T) {
	service, fakeStats, publisher, db, now := notificationFixture(t)
	latest := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	fakeStats.consensus = []stats.ConsensusCandidate{
		{TSCode: "603256.SH", SecurityName: "宏和科技", BloggerCount: 7, BloggerNames: []string{"甲"}, LatestRecommendDate: latest},
		{TSCode: "600001.SH", SecurityName: "一号", BloggerCount: 6, BloggerNames: []string{"乙"}, LatestRecommendDate: latest},
		{TSCode: "300001.SZ", SecurityName: "特锐德", BloggerCount: 5, BloggerNames: []string{"丙"}, LatestRecommendDate: latest},
	}
	fakeStats.limitUps = map[string]stats.LimitUp{"603256.SH": stats.LimitUpClosed, "300001.SZ": stats.LimitUpTouched, "600001.SH": stats.LimitUpNone}

	preview, err := service.Run(context.Background(), NotificationKindConsensus, true)
	require.NoError(t, err)
	require.Len(t, preview.Items, 3, "the switch is off")
	require.Empty(t, fakeStats.limitUpCalls)

	service.runtime.Config().Notifications.Consensus.ExcludeLimitUp = true
	result, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.True(t, result.Sent)
	require.Equal(t, []string{"600001.SH"}, itemSymbols(result.Items))
	require.Equal(t, []string{"603256.SH", "300001.SZ"}, itemSymbols(result.LimitUpItems))
	require.Equal(t, "CLOSED", result.LimitUpItems[0].LimitUp)
	require.Equal(t, "TOUCHED", result.LimitUpItems[1].LimitUp)
	require.Equal(t, 7, result.LimitUpItems[0].BloggerCount)
	require.Len(t, fakeStats.limitUpCalls, 1)
	require.True(t, fakeStats.limitUpCalls[0].Equal(*now), "judged as of the push")
	require.True(t, strings.HasPrefix(publisher.messages[0].Message, "近 3 天有 1 只标的新获 5 位以上博主同时看多：\n另有 2 只前一交易日涨停或炸板，不追涨，未列入。\n1. 一号 600001.SH · 6 位：乙"), publisher.messages[0].Message)
	var keys []string
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Order("id").Pluck("item_key", &keys).Error)
	require.Equal(t, []string{"600001.SH"}, keys, "chased symbols are not recorded as pushed")

	*now = now.AddDate(0, 0, 1)
	fakeStats.limitUps = map[string]stats.LimitUp{"300001.SZ": stats.LimitUpClosed}
	next, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.Equal(t, []string{"603256.SH"}, itemSymbols(next.Items), "no longer chasing, so it goes out")
	require.Equal(t, []string{"300001.SZ"}, itemSymbols(next.LimitUpItems))

	*now = now.AddDate(0, 0, 1)
	nothing, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.False(t, nothing.Sent)
	require.Equal(t, "NOTHING_NEW", nothing.SkipReason, "only a chased symbol is new")
	require.Equal(t, []string{"300001.SZ"}, itemSymbols(nothing.LimitUpItems))
	require.Len(t, publisher.messages, 2)
}

func TestMessageBodyStaysUnderNtfyLimit(t *testing.T) {
	service, fakeStats, publisher, _, _ := notificationFixture(t)
	service.runtime.Config().Notifications.Consensus.MaxItems = 50
	long := strings.Repeat("超长的标的名称", 12)
	for index := 0; index < 50; index++ {
		fakeStats.consensus = append(fakeStats.consensus, stats.ConsensusCandidate{TSCode: fmt.Sprintf("%06d.SZ", index), SecurityName: long, BloggerCount: 60 - index, BloggerNames: []string{long, long, long}})
	}
	result, err := service.Run(context.Background(), NotificationKindConsensus, false)
	require.NoError(t, err)
	require.Greater(t, result.TruncatedCount, 0)
	require.LessOrEqual(t, len(publisher.messages[0].Message), maxNotificationBodyBytes)
	require.Equal(t, 50, len(result.Items)+result.TruncatedCount)
}

func TestTopBloggerDigestListsNewRecommendationsByRank(t *testing.T) {
	service, fakeStats, publisher, db, _ := notificationFixture(t)
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	fakeStats.ranking = []stats.BloggerRankingItem{
		{Rank: 1, BloggerID: 7, BloggerName: "超人一手投研", EvaluatedCount: 156, WinCount: 148, WinRate: 148.0 / 156.0, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 19, ArticleWinCount: 18, ArticleWinRate: 18.0 / 19.0}, BenchmarkStats: stats.BenchmarkStats{ExcessSampleCount: 156, BeatRate: 0.87}},
		{Rank: 2, BloggerID: 9, BloggerName: "老李炒股记2", EvaluatedCount: 34, WinCount: 29, WinRate: 29.0 / 34.0, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 3, ArticleWinCount: 3, ArticleWinRate: 1}},
	}
	fakeStats.recommendations = []stats.RecentRecommendation{
		{RecommendationEventID: 101, BloggerID: 7, DedupeKey: "k101", TSCode: "688836.SH", SecurityName: "宇树科技-W", RecommendDate: day, Thesis: "机器人调整期推荐组合成员之一，逢调整布局"},
		{RecommendationEventID: 102, BloggerID: 7, DedupeKey: "k102", TSCode: "000700.SZ", SecurityName: "模塑科技", RecommendDate: day},
	}

	preview, err := service.Run(context.Background(), NotificationKindTopBlogger, true)
	require.NoError(t, err)
	require.False(t, preview.Sent)
	require.Len(t, preview.Items, 2)
	require.Empty(t, publisher.messages, "a dry run never publishes")
	require.Equal(t, stats.Filter{WindowDays: 5, DateFrom: fakeStats.rankingFilter.DateFrom, DateTo: fakeStats.rankingFilter.DateTo, Direction: "LONG", MinSampleCount: 1, MinArticleCount: 3, Sort: "article_win_rate_lower", Limit: 3, PushEligibleOnly: true}, fakeStats.rankingFilter, "trial accounts stay out of the ranking")
	require.Equal(t, "2026-11-01", fakeStats.rankingFilter.DateFrom.Format(time.DateOnly), "30 days including today")

	result, err := service.Run(context.Background(), NotificationKindTopBlogger, false)
	require.NoError(t, err)
	require.True(t, result.Sent)
	message := publisher.messages[0]
	require.Equal(t, "高胜率博主新推荐 · 11月30日", message.Title)
	require.True(t, strings.HasPrefix(message.Message, "近 30 天文章的 5 日文章胜率前 3 位（篇数多、胜率高者优先，至少 3 篇已出结果的文章）：\n"), message.Message)
	require.Contains(t, message.Message, "1. 超人一手投研 · 文章胜率 95%（18/19 篇） · 推荐胜率 95%（148/156） · 跑赢基准 87%")
	require.Contains(t, message.Message, "  · 11-28 宇树科技-W 688836.SH：机器人调整期推荐组合成员之一，逢调整…")
	require.Contains(t, message.Message, "2. 老李炒股记2 · 文章胜率 100%（3/3 篇） · 推荐胜率 85%（29/34）\n  · 暂无新推荐")
	require.Equal(t, 18, result.Bloggers[0].ArticleWinCount)
	require.Len(t, message.Actions, 2)
	require.Equal(t, "http://console.test/bloggers/7", message.Actions[0].URL)
	var keys []string
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Order("id").Pluck("item_key", &keys).Error)
	require.Equal(t, []string{"k101", "k102"}, keys)

	again, err := service.Run(context.Background(), NotificationKindTopBlogger, false)
	require.NoError(t, err)
	require.Equal(t, "NOTHING_NEW", again.SkipReason)
	require.Len(t, publisher.messages, 1)
}

// A top blogger's chased call stays out of the message and the ledger; the
// note counts a stock two bloggers called once.
func TestTopBloggerDigestLeavesOutChasedLimitUps(t *testing.T) {
	service, fakeStats, publisher, db, _ := notificationFixture(t)
	service.runtime.Config().Notifications.TopBloggers.ExcludeLimitUp = true
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	fakeStats.ranking = []stats.BloggerRankingItem{
		{Rank: 1, BloggerID: 7, BloggerName: "甲", EvaluatedCount: 10, WinCount: 9, WinRate: 0.9, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 5, ArticleWinCount: 5, ArticleWinRate: 1}},
		{Rank: 2, BloggerID: 9, BloggerName: "乙", EvaluatedCount: 10, WinCount: 8, WinRate: 0.8, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 4, ArticleWinCount: 3, ArticleWinRate: 0.75}},
	}
	fakeStats.recommendations = []stats.RecentRecommendation{
		{RecommendationEventID: 101, BloggerID: 7, DedupeKey: "k101", TSCode: "688836.SH", SecurityName: "宇树科技", RecommendDate: day},
		{RecommendationEventID: 102, BloggerID: 7, DedupeKey: "k102", TSCode: "000700.SZ", SecurityName: "模塑科技", RecommendDate: day},
		{RecommendationEventID: 201, BloggerID: 9, DedupeKey: "k201", TSCode: "688836.sh", SecurityName: "宇树科技", RecommendDate: day},
	}
	fakeStats.limitUps = map[string]stats.LimitUp{"688836.SH": stats.LimitUpClosed}

	result, err := service.Run(context.Background(), NotificationKindTopBlogger, false)
	require.NoError(t, err)
	require.Equal(t, []string{"000700.SZ"}, itemSymbols(result.Items))
	require.Len(t, result.LimitUpItems, 2)
	require.Equal(t, "甲", result.LimitUpItems[0].BloggerName, "listed in ranking order")
	require.Equal(t, "乙", result.LimitUpItems[1].BloggerName)
	require.Equal(t, []int{1, 0}, []int{result.Bloggers[0].NewCount, result.Bloggers[1].NewCount})
	body := publisher.messages[0].Message
	require.Contains(t, body, "）：\n另有 1 只前一交易日涨停或炸板，不追涨，未列入。\n1. 甲 · ")
	require.Contains(t, body, "2. 乙 · 文章胜率 75%（3/4 篇） · 推荐胜率 80%（8/10）\n  · 暂无新推荐")
	require.NotContains(t, body, "688836.SH")
	var keys []string
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Order("id").Pluck("item_key", &keys).Error)
	require.Equal(t, []string{"k102"}, keys, "the chased calls stay undelivered")
}

func TestTopBloggerDigestSharesItemsAndKeepsEveryHeader(t *testing.T) {
	service, fakeStats, publisher, db, _ := notificationFixture(t)
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	fakeStats.ranking = []stats.BloggerRankingItem{
		{Rank: 1, BloggerID: 1, BloggerName: "甲", EvaluatedCount: 55, WinCount: 55, WinRate: 1, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 5, ArticleWinCount: 5, ArticleWinRate: 1}},
		{Rank: 2, BloggerID: 2, BloggerName: "乙", EvaluatedCount: 20, WinCount: 16, WinRate: 0.8, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 5, ArticleWinCount: 4, ArticleWinRate: 0.8}},
		{Rank: 3, BloggerID: 3, BloggerName: "丙", EvaluatedCount: 10, WinCount: 7, WinRate: 0.7, ArticleWinStats: stats.ArticleWinStats{EvaluatedArticleCount: 4, ArticleWinCount: 3, ArticleWinRate: 0.75}},
	}
	for index := 0; index < 40; index++ {
		fakeStats.recommendations = append(fakeStats.recommendations, stats.RecentRecommendation{RecommendationEventID: int64(1000 + index), BloggerID: 1, DedupeKey: fmt.Sprintf("a%d", index), TSCode: fmt.Sprintf("%06d.SZ", index), RecommendDate: day})
	}
	for index := 0; index < 5; index++ {
		fakeStats.recommendations = append(fakeStats.recommendations, stats.RecentRecommendation{RecommendationEventID: int64(2000 + index), BloggerID: 2, DedupeKey: fmt.Sprintf("b%d", index), TSCode: fmt.Sprintf("%06d.SH", 600000+index), RecommendDate: day})
	}
	// The same symbol two days running is one line and both calls are delivered.
	fakeStats.recommendations = append(fakeStats.recommendations, stats.RecentRecommendation{RecommendationEventID: 2999, BloggerID: 2, DedupeKey: "b-repeat", TSCode: "600000.SH", RecommendDate: day.AddDate(0, 0, -1)})

	result, err := service.Run(context.Background(), NotificationKindTopBlogger, false)
	require.NoError(t, err)
	require.Len(t, result.Items, 30)
	require.Equal(t, 15, result.TruncatedCount)
	require.Equal(t, []int{40, 5, 0}, []int{result.Bloggers[0].NewCount, result.Bloggers[1].NewCount, result.Bloggers[2].NewCount})
	body := publisher.messages[0].Message
	require.Contains(t, body, "1. 甲 · 文章胜率 100%（5/5 篇） · 推荐胜率 100%（55/55）")
	require.Contains(t, body, "  · …另有 15 只，下次推送或在系统中查看\n2. 乙")
	require.Contains(t, body, "3. 丙 · 文章胜率 75%（3/4 篇） · 推荐胜率 70%（7/10）\n  · 暂无新推荐")
	require.Equal(t, 1, strings.Count(body, "600000.SH"))

	var keys []string
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Where("blogger_id = ?", 2).Order("id").Pluck("item_key", &keys).Error)
	require.Equal(t, []string{"b0", "b-repeat", "b1", "b2", "b3", "b4"}, keys)
	var repeatEvent int64
	require.NoError(t, db.Model(&db_model.NotificationDelivery{}).Where("item_key = ?", "b-repeat").Pluck("recommendation_event_id", &repeatEvent).Error)
	require.Equal(t, int64(2999), repeatEvent)

	next, err := service.Run(context.Background(), NotificationKindTopBlogger, true)
	require.NoError(t, err)
	require.Len(t, next.Items, 15, "the truncated symbols stay pending")
}

func TestTopBloggerDigestFitsTheBodyLimitWithEveryHeader(t *testing.T) {
	service, fakeStats, publisher, _, _ := notificationFixture(t)
	service.runtime.Config().Notifications.TopBloggers.MaxItems = 100
	service.runtime.Config().Notifications.TopBloggers.MinSampleCount = 10
	day := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	long := strings.Repeat("超长名称", 10)
	for blogger := int64(1); blogger <= 3; blogger++ {
		fakeStats.ranking = append(fakeStats.ranking, stats.BloggerRankingItem{Rank: int(blogger), BloggerID: blogger, BloggerName: fmt.Sprintf("博主%d", blogger), EvaluatedCount: 10, WinCount: 9, WinRate: 0.9})
		for index := 0; index < 40; index++ {
			fakeStats.recommendations = append(fakeStats.recommendations, stats.RecentRecommendation{RecommendationEventID: blogger*100 + int64(index), BloggerID: blogger, DedupeKey: fmt.Sprintf("%d-%d", blogger, index), TSCode: fmt.Sprintf("%06d.SZ", index), SecurityName: long, RecommendDate: day, Thesis: long})
		}
	}
	result, err := service.Run(context.Background(), NotificationKindTopBlogger, false)
	require.NoError(t, err)
	body := publisher.messages[0].Message
	require.LessOrEqual(t, len(body), maxNotificationBodyBytes)
	require.True(t, strings.HasPrefix(body, "近 30 天文章的 5 日文章胜率前 3 位（篇数多、胜率高者优先，至少 3 篇已出结果的文章、10 条已评估推荐）：\n"), "an extra sample floor is named in the intro")
	for blogger := 1; blogger <= 3; blogger++ {
		require.Contains(t, body, fmt.Sprintf("%d. 博主%d · ", blogger, blogger))
	}
	require.Equal(t, 120, len(result.Items)+result.TruncatedCount)
	require.Greater(t, result.TruncatedCount, 0)
}

func TestShareEvenlyGivesUnusedSharesToOthers(t *testing.T) {
	require.Equal(t, []int{30, 0, 0}, shareEvenly([]int{51, 0, 0}, 30))
	require.Equal(t, []int{13, 12, 5}, shareEvenly([]int{51, 20, 5}, 30))
	require.Equal(t, []int{2, 3, 1}, shareEvenly([]int{2, 3, 1}, 30))
	require.Equal(t, []int{1, 1, 0}, shareEvenly([]int{5, 5, 5}, 2))
}

func TestNotificationSkipReasons(t *testing.T) {
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.Scheduler.Enabled = true
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Notifications.Ntfy.Enabled = true
	cfg.Notifications.Consensus.Enabled = true
	now := time.Date(2026, time.November, 30, 15, 0, 0, 0, config.ChinaLocation)
	scheduledAt := time.Date(2026, time.November, 30, 8, 30, 0, 0, config.ChinaLocation)
	run := &db_model.ScheduledTaskRun{TaskKey: "2026-11-30", ScheduledAt: scheduledAt.UTC(), AttemptCount: 1, InputJSON: []byte(`{}`)}

	reason, err := consensusNotificationSkipReason(run, cfg, now)
	require.NoError(t, err)
	require.Empty(t, reason, "a same-day catch-up still runs")

	stale := *run
	stale.TaskKey = "2026-11-29"
	reason, err = consensusNotificationSkipReason(&stale, cfg, now)
	require.NoError(t, err)
	require.Equal(t, "OBSOLETE_CONSENSUS_NOTIFICATION_SCHEDULE", reason)

	retried := *run
	retried.AttemptCount = 2
	reason, err = consensusNotificationSkipReason(&retried, cfg, now)
	require.NoError(t, err)
	require.Equal(t, "CONSENSUS_NOTIFICATION_ATTEMPT_ALREADY_STARTED", reason)

	manual := *run
	manual.TaskKey = "manual-20261130T070000.000000000Z"
	manual.InputJSON, _ = json.Marshal(NotificationTaskInput{Manual: true})
	cfg.Scheduler.ConsensusNotification.Enabled = false
	reason, err = consensusNotificationSkipReason(&manual, cfg, now)
	require.NoError(t, err)
	require.Empty(t, reason, "manual runs ignore the schedule")

	cfg.Notifications.Ntfy.Enabled = false
	reason, err = consensusNotificationSkipReason(&manual, cfg, now)
	require.NoError(t, err)
	require.Equal(t, "CONSENSUS_NOTIFICATION_DISABLED", reason)
}

func TestNotificationDigestsEnqueueOncePerDayAfterTheirTime(t *testing.T) {
	scheduler, tasks, cfg, _ := openListScheduleFixture(t)
	cfg.Scheduler.OpenListDocumentIngestion.Enabled = false
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Scheduler.TopBloggerNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	ctx := context.Background()
	countRuns := func() int64 {
		var count int64
		require.NoError(t, tasks.db.Model(&db_model.ScheduledTaskRun{}).Count(&count).Error)
		return count
	}

	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, time.Date(2026, time.November, 30, 8, 29, 0, 0, config.ChinaLocation)))
	require.Zero(t, countRuns(), "nothing before the digest time")

	lateAfterRestart := time.Date(2026, time.November, 30, 14, 0, 0, 0, config.ChinaLocation)
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, lateAfterRestart))
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, lateAfterRestart.Add(time.Minute)))
	var runs []db_model.ScheduledTaskRun
	require.NoError(t, tasks.db.Order("task_type").Find(&runs).Error)
	require.Len(t, runs, 2, "one run per digest per day")
	require.EqualValues(t, 14, runs[0].TaskType)
	require.EqualValues(t, 15, runs[1].TaskType)
	require.Equal(t, "2026-11-30", runs[0].TaskKey)
}
