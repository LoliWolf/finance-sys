//go:build cgo

package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/wiredesk"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeBloggerDesk struct {
	subscriptions []wiredesk.Subscription
	blacklist     []wiredesk.BlacklistEntry
	pending       []wiredesk.Article
	failRead      error
	failAdd       error
	added         [][]wiredesk.BlacklistItem
	acked         []int64
	ackedBy       string
}

func (d *fakeBloggerDesk) Subscriptions(context.Context) ([]wiredesk.Subscription, error) {
	return d.subscriptions, d.failRead
}

func (d *fakeBloggerDesk) Blacklist(context.Context) ([]wiredesk.BlacklistEntry, error) {
	return d.blacklist, d.failRead
}

func (d *fakeBloggerDesk) AddToBlacklist(_ context.Context, items []wiredesk.BlacklistItem) (wiredesk.BlacklistResult, error) {
	if d.failAdd != nil {
		return wiredesk.BlacklistResult{}, d.failAdd
	}
	d.added = append(d.added, items)
	return wiredesk.BlacklistResult{Added: len(items), DisabledSubscriptions: 1}, nil
}

// Pending pages two posts at a time.
func (d *fakeBloggerDesk) Pending(_ context.Context, afterID int64, _ int) (wiredesk.Page, error) {
	var page wiredesk.Page
	for _, article := range d.pending {
		if article.ID > afterID && len(page.Items) < 2 {
			page.Items = append(page.Items, article)
		}
	}
	if len(page.Items) > 0 {
		page.NextAfterID = page.Items[len(page.Items)-1].ID
		page.HasMore = page.NextAfterID < d.pending[len(d.pending)-1].ID
	}
	return page, nil
}

func (d *fakeBloggerDesk) Ack(_ context.Context, ids []int64, by string) (wiredesk.AckResult, error) {
	d.acked, d.ackedBy = append(d.acked, ids...), by
	return wiredesk.AckResult{Acked: ids}, nil
}

func bloggerReportFixture(t *testing.T) (*BloggerReportService, *gorm.DB, map[string]*fakeBloggerDesk) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range []string{
		`CREATE TABLE documents(id INTEGER PRIMARY KEY, file_name TEXT, author TEXT, status TEXT)`,
		`CREATE TABLE external_document_ingestions(id INTEGER PRIMARY KEY, source_type INTEGER, document_id INTEGER, article_date DATE)`,
		`CREATE TABLE trade_candidate_plans(id INTEGER PRIMARY KEY, document_id INTEGER)`,
		`CREATE TABLE recommendation_events(id INTEGER PRIMARY KEY, source_document_id INTEGER)`,
		`CREATE TABLE untrackable_targets(id INTEGER PRIMARY KEY, document_id INTEGER, is_active INTEGER)`,
		`CREATE TABLE blogger_blacklist_operations(id INTEGER PRIMARY KEY AUTOINCREMENT, batch_id TEXT NOT NULL, source TEXT NOT NULL, user_id TEXT NOT NULL,
			screen_name TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL, status TEXT NOT NULL, error_message TEXT NOT NULL DEFAULT '', created_at DATETIME NOT NULL)`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for _, document := range []struct {
		id         int
		sourceType int
		fileName   string
		author     string
		status     string
	}{
		{1, 3, "ths-111-1.txt", "老名字", "PLANNED"},
		{2, 3, "ths-111-2.txt", "新名字", "INVALID"},
		{3, 3, "ths-222-3.txt", "空谈", "INVALID"},
		{4, 3, "ths-222-4.txt", "空谈", "INVALID"},
		{5, 3, "ths-333-5.txt", "失败", "FAILED"},
		{6, 4, "eastmoney-9923206485682514-6.txt", "东财号", "INVALID"},
		{7, 1, "九财花12.10持仓.pdf", "九财花", "PLANNED"},
	} {
		require.NoError(t, db.Exec(`INSERT INTO documents VALUES(?,?,?,?)`, document.id, document.fileName, document.author, document.status).Error)
		require.NoError(t, db.Exec(`INSERT INTO external_document_ingestions VALUES(?,?,?,?)`, document.id, document.sourceType, document.id, day.AddDate(0, 0, document.id)).Error)
	}
	// OpenList can ingest one document twice; it still counts once.
	require.NoError(t, db.Exec(`INSERT INTO external_document_ingestions VALUES(70,1,7,?)`, day).Error)
	require.NoError(t, db.Exec(`INSERT INTO recommendation_events VALUES(1,1),(2,1),(3,7)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO trade_candidate_plans VALUES(1,1)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO untrackable_targets VALUES(1,3,1),(2,4,0)`).Error)

	desks := map[string]*fakeBloggerDesk{
		"同花顺": {
			subscriptions: []wiredesk.Subscription{{UserID: 222, ScreenName: "空谈", Enabled: true, FollowersCount: 500, PendingCount: 3}, {UserID: 444, ScreenName: "新订阅", Enabled: true, FollowersCount: 120}},
			blacklist:     []wiredesk.BlacklistEntry{{UserID: 333, ScreenName: "失败", Reason: "旧原因", CreatedAt: day}},
			pending:       []wiredesk.Article{{ID: 5, Author: wiredesk.Author{ID: 222}}, {ID: 6, Author: wiredesk.Author{ID: 999}}, {ID: 7, Author: wiredesk.Author{ID: 222}}},
		},
		"东方财富": {failRead: errors.New("connection refused")},
		"雪球":   {},
	}
	cfg := &config.Config{}
	runtime := config.NewRuntime(&config.Snapshot{Config: cfg})
	service := NewBloggerReportService(db, runtime)
	service.newDesk = func(name string, _ config.WireDeskDocumentSourceConfig) (bloggerDesk, error) {
		return desks[strings.TrimSuffix(name, "订阅台")], nil
	}
	return service, db, desks
}

func reportRow(t *testing.T, report *BloggerReport, source string, userID string) BloggerReportRow {
	t.Helper()
	for _, row := range report.Rows {
		if row.Source == source && row.UserID == userID {
			return row
		}
	}
	t.Fatalf("row %s %s missing", source, userID)
	return BloggerReportRow{}
}

func TestBloggerReportCategorizesBloggersAndJoinsTheDesks(t *testing.T) {
	service, _, _ := bloggerReportFixture(t)
	report, err := service.Report(context.Background())
	require.NoError(t, err)

	recommended := reportRow(t, report, "ths", "111")
	require.Equal(t, BloggerCategoryRecommended, recommended.Category)
	require.Equal(t, "新名字", recommended.Name, "the latest document names the blogger")
	require.Equal(t, 2, recommended.Docs)
	require.Equal(t, 2, recommended.EventCount)
	require.Equal(t, "2026-12-11", recommended.FirstArticleDate)
	require.Equal(t, "2026-12-12", recommended.LastArticleDate)

	never := reportRow(t, report, "ths", "222")
	require.Equal(t, BloggerCategoryNeverRecommended, never.Category)
	require.Equal(t, 1, never.UntrackableDocs, "only active untrackable targets count")
	require.True(t, never.Subscribed)
	require.Equal(t, int64(500), *never.FollowersCount)
	require.Equal(t, 3, never.PendingCount)
	require.True(t, never.Blacklistable)

	listed := reportRow(t, report, "ths", "333")
	require.Equal(t, BloggerCategoryUnanalyzed, listed.Category)
	require.True(t, listed.Blacklisted)
	require.Equal(t, "旧原因", listed.BlacklistReason)
	require.False(t, listed.Blacklistable)

	require.Equal(t, BloggerCategoryNoDocs, reportRow(t, report, "ths", "444").Category)
	require.Equal(t, BloggerCategoryNeverRecommended, reportRow(t, report, "eastmoney", "9923206485682514").Category, "16-digit ids stay exact")

	openList := reportRow(t, report, "openlist", "九财花")
	require.Equal(t, 1, openList.Docs, "a document ingested twice counts once")
	require.False(t, openList.Blacklistable, "OpenList authors cannot be blacklisted")

	require.Len(t, report.Desks, 3)
	require.Equal(t, "ths", report.Desks[0].Source)
	require.True(t, report.Desks[0].Reachable)
	require.Equal(t, 2, report.Desks[0].Subscriptions)
	require.False(t, report.Desks[1].Reachable)
	require.Contains(t, report.Desks[1].Error, "connection refused")
}

func TestBloggerBlacklistListsOnDesksAcksPendingPostsAndRecords(t *testing.T) {
	service, db, desks := bloggerReportFixture(t)
	desks["东方财富"].failAdd = errors.New("http 500")
	ctx := context.Background()
	response, err := service.Blacklist(ctx, BloggerBlacklistRequest{Reason: " 从未出推荐 ", Items: []BloggerBlacklistTarget{
		{Source: "ths", UserID: "222", ScreenName: "空谈"}, {Source: "ths", UserID: "222", ScreenName: "空谈"},
		{Source: "eastmoney", UserID: "9923206485682514", ScreenName: "东财号"},
	}})
	require.NoError(t, err)
	require.Len(t, response.BatchID, 32)
	require.Len(t, response.Results, 2)
	ths := response.Results[0]
	require.Equal(t, "ths", ths.Source)
	require.Equal(t, 1, ths.Requested, "duplicates collapse")
	require.Equal(t, 1, ths.Added)
	require.Equal(t, 2, ths.AckedPending)
	require.Empty(t, ths.Error)
	require.Equal(t, []wiredesk.BlacklistItem{{UserID: 222, ScreenName: "空谈", Reason: "从未出推荐"}}, desks["同花顺"].added[0])
	require.Equal(t, []int64{5, 7}, desks["同花顺"].acked, "only the listed author's pending posts")
	require.Equal(t, "system:blacklist", desks["同花顺"].ackedBy)
	require.Contains(t, response.Results[1].Error, "http 500")

	var operations []db_model.BloggerBlacklistOperation
	require.NoError(t, db.Order("source").Find(&operations).Error)
	require.Len(t, operations, 2)
	require.Equal(t, "9923206485682514", operations[0].UserID)
	require.Equal(t, BlacklistOperationFailed, operations[0].Status)
	require.Equal(t, BlacklistOperationSucceeded, operations[1].Status)
	require.Equal(t, response.BatchID, operations[1].BatchID)

	for _, request := range []BloggerBlacklistRequest{
		{Reason: "x", Items: []BloggerBlacklistTarget{{Source: "openlist", UserID: "九财花"}}},
		{Reason: "", Items: []BloggerBlacklistTarget{{Source: "ths", UserID: "1"}}},
		{Reason: "x", Items: []BloggerBlacklistTarget{{Source: "ths", UserID: "abc"}}},
		{Reason: "x"},
	} {
		_, err := service.Blacklist(ctx, request)
		require.ErrorIs(t, err, ErrInvalidBlacklistRequest)
	}
}
