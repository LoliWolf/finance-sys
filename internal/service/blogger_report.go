package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/wiredesk"

	"gorm.io/gorm"
)

// Blogger report categories, from what a blogger's analysed articles produced.
const (
	BloggerCategoryRecommended      = "RECOMMENDED"
	BloggerCategoryNeverRecommended = "NEVER_RECOMMENDED"
	BloggerCategoryUnanalyzed       = "UNANALYZED"
	BloggerCategoryNoDocs           = "NO_DOCS"

	BlacklistOperationSucceeded = "SUCCEEDED"
	BlacklistOperationFailed    = "FAILED"

	maxBlacklistItems       = 1000
	maxBlacklistReasonRunes = 255
	blacklistAckedBy        = "system:blacklist"
	bloggerReportOperations = 50
	pendingScanPageSize     = 200
)

// ErrInvalidBlacklistRequest marks a blacklist request the caller can fix.
var ErrInvalidBlacklistRequest = errors.New("invalid blacklist request")

type bloggerDesk interface {
	Subscriptions(ctx context.Context) ([]wiredesk.Subscription, error)
	Blacklist(ctx context.Context) ([]wiredesk.BlacklistEntry, error)
	AddToBlacklist(ctx context.Context, items []wiredesk.BlacklistItem) (wiredesk.BlacklistResult, error)
	Pending(ctx context.Context, afterID int64, limit int) (wiredesk.Page, error)
	Ack(ctx context.Context, ids []int64, by string) (wiredesk.AckResult, error)
}

type bloggerReportSource struct {
	key        string
	label      string
	sourceType domain.ExternalDocumentSourceType
	// desk is nil for OpenList, whose authors have no desk to blacklist on.
	desk func(*config.Config) config.WireDeskDocumentSourceConfig
}

var bloggerReportSources = []bloggerReportSource{
	{"ths", "同花顺", domain.ExternalDocumentSourceTypeTHS, func(cfg *config.Config) config.WireDeskDocumentSourceConfig { return cfg.ExternalDocuments.THS }},
	{"eastmoney", "东方财富", domain.ExternalDocumentSourceTypeEastmoney, func(cfg *config.Config) config.WireDeskDocumentSourceConfig { return cfg.ExternalDocuments.Eastmoney }},
	{"xueqiu", "雪球", domain.ExternalDocumentSourceTypeXueqiu, func(cfg *config.Config) config.WireDeskDocumentSourceConfig { return cfg.ExternalDocuments.Xueqiu }},
	{"openlist", "OpenList", domain.ExternalDocumentSourceTypeOpenList, nil},
}

func bloggerReportSourceByKey(key string) (bloggerReportSource, bool) {
	for _, source := range bloggerReportSources {
		if source.key == key {
			return source, true
		}
	}
	return bloggerReportSource{}, false
}

// BloggerReportService lists every desk blogger (source plus platform user
// id, as in the file names the desks give their posts) and OpenList author
// with what their articles produced, and blacklists selected desk accounts.
type BloggerReportService struct {
	db      *gorm.DB
	runtime *config.Runtime
	newDesk func(name string, cfg config.WireDeskDocumentSourceConfig) (bloggerDesk, error)
	now     func() time.Time
}

func NewBloggerReportService(db *gorm.DB, runtime *config.Runtime) *BloggerReportService {
	return &BloggerReportService{
		db: db, runtime: runtime, now: time.Now,
		newDesk: func(name string, cfg config.WireDeskDocumentSourceConfig) (bloggerDesk, error) {
			return wiredesk.New(name, cfg)
		},
	}
}

type BloggerReportRow struct {
	Source string `json:"source"`
	// UserID is the platform user id as text (East Money ids exceed what
	// JavaScript numbers hold); for OpenList it is the author name.
	UserID           string     `json:"user_id"`
	Name             string     `json:"name"`
	Docs             int        `json:"docs"`
	AnalyzedDocs     int        `json:"analyzed_docs"`
	RecommendedDocs  int        `json:"recommended_docs"`
	PlanCount        int        `json:"plan_count"`
	EventCount       int        `json:"event_count"`
	UntrackableDocs  int        `json:"untrackable_docs"`
	FirstArticleDate string     `json:"first_article_date,omitempty"`
	LastArticleDate  string     `json:"last_article_date,omitempty"`
	Category         string     `json:"category"`
	Subscribed       bool       `json:"subscribed"`
	Enabled          bool       `json:"enabled"`
	FollowersCount   *int64     `json:"followers_count"`
	PendingCount     int        `json:"pending_count"`
	ProfileURL       string     `json:"profile_url,omitempty"`
	Blacklisted      bool       `json:"blacklisted"`
	BlacklistReason  string     `json:"blacklist_reason,omitempty"`
	BlacklistedAt    *time.Time `json:"blacklisted_at,omitempty"`
	Blacklistable    bool       `json:"blacklistable"`
	latestDocumentID int64
}

type BloggerReportDesk struct {
	Source        string `json:"source"`
	Label         string `json:"label"`
	Reachable     bool   `json:"reachable"`
	Error         string `json:"error,omitempty"`
	Subscriptions int    `json:"subscriptions"`
	Blacklisted   int    `json:"blacklisted"`
}

type BloggerReport struct {
	GeneratedAt time.Time                            `json:"generated_at"`
	Desks       []BloggerReportDesk                  `json:"desks"`
	Rows        []BloggerReportRow                   `json:"rows"`
	Operations  []db_model.BloggerBlacklistOperation `json:"operations"`
}

type bloggerDocumentRow struct {
	SourceType       int
	DocumentID       int64
	FileName         string
	Author           string
	Status           string
	ArticleDate      *time.Time
	PlanCount        int
	EventCount       int
	UntrackableCount int
}

// Report aggregates every ingested document by blogger and joins the desks'
// subscriptions and blacklists. A blogger never recommended has analysed
// articles but no planned article, candidate plan or recommendation event.
func (s *BloggerReportService) Report(ctx context.Context) (*BloggerReport, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	var documents []bloggerDocumentRow
	err := s.db.WithContext(ctx).Raw(`SELECT e.source_type, d.id AS document_id, d.file_name, d.author, d.status, e.article_date,
			(SELECT COUNT(*) FROM trade_candidate_plans AS p WHERE p.document_id = d.id) AS plan_count,
			(SELECT COUNT(*) FROM recommendation_events AS re WHERE re.source_document_id = d.id) AS event_count,
			(SELECT COUNT(*) FROM untrackable_targets AS u WHERE u.document_id = d.id AND u.is_active = 1) AS untrackable_count
		FROM external_document_ingestions AS e
		JOIN documents AS d ON d.id = e.document_id
		WHERE e.id IN (SELECT MIN(id) FROM external_document_ingestions WHERE document_id IS NOT NULL GROUP BY document_id)`).
		Scan(&documents).Error
	if err != nil {
		return nil, fmt.Errorf("aggregate blogger documents: %w", err)
	}
	rows := map[string]*BloggerReportRow{}
	rowOf := func(source string, userID string) *BloggerReportRow {
		key := source + "|" + userID
		row := rows[key]
		if row == nil {
			row = &BloggerReportRow{Source: source, UserID: userID}
			rows[key] = row
		}
		return row
	}
	for _, document := range documents {
		source, userID, ok := bloggerOfDocument(document)
		if !ok {
			continue
		}
		row := rowOf(source, userID)
		row.Docs++
		switch document.Status {
		case "PLANNED":
			row.AnalyzedDocs++
			row.RecommendedDocs++
		case "INVALID":
			row.AnalyzedDocs++
		}
		row.PlanCount += document.PlanCount
		row.EventCount += document.EventCount
		if document.UntrackableCount > 0 {
			row.UntrackableDocs++
		}
		if document.DocumentID > row.latestDocumentID {
			row.latestDocumentID, row.Name = document.DocumentID, strings.TrimSpace(document.Author)
		}
		if document.ArticleDate != nil {
			date := document.ArticleDate.Format(time.DateOnly)
			if row.FirstArticleDate == "" || date < row.FirstArticleDate {
				row.FirstArticleDate = date
			}
			if date > row.LastArticleDate {
				row.LastArticleDate = date
			}
		}
	}

	report := &BloggerReport{GeneratedAt: s.now(), Desks: []BloggerReportDesk{}, Rows: []BloggerReportRow{}}
	for _, desk := range s.readDesks(ctx, cfg) {
		report.Desks = append(report.Desks, desk.summary)
		for _, subscription := range desk.subscriptions {
			row := rowOf(desk.summary.Source, strconv.FormatInt(subscription.UserID, 10))
			followers := subscription.FollowersCount
			row.Subscribed, row.Enabled, row.FollowersCount = true, subscription.Enabled, &followers
			row.PendingCount, row.ProfileURL = subscription.PendingCount, subscription.ProfileURL
			if row.Name == "" {
				row.Name = subscription.ScreenName
			}
		}
		for _, entry := range desk.blacklist {
			row := rowOf(desk.summary.Source, strconv.FormatInt(entry.UserID, 10))
			listedAt := entry.CreatedAt
			row.Blacklisted, row.BlacklistReason, row.BlacklistedAt = true, entry.Reason, &listedAt
			if row.Name == "" {
				row.Name = entry.ScreenName
			}
		}
	}
	for _, row := range rows {
		row.Category = bloggerCategory(*row)
		row.Blacklistable = row.Source != "openlist" && !row.Blacklisted
		report.Rows = append(report.Rows, *row)
	}
	order := map[string]int{}
	for index, source := range bloggerReportSources {
		order[source.key] = index
	}
	sort.Slice(report.Rows, func(i, j int) bool {
		left, right := report.Rows[i], report.Rows[j]
		if left.Source != right.Source {
			return order[left.Source] < order[right.Source]
		}
		if left.Docs != right.Docs {
			return left.Docs > right.Docs
		}
		return left.UserID < right.UserID
	})
	if report.Operations, err = dal.BloggerBlacklistOperations.ListRecent(ctx, s.db, bloggerReportOperations); err != nil {
		return nil, fmt.Errorf("list blacklist operations: %w", err)
	}
	return report, nil
}

// bloggerOfDocument keys a document by its blogger: the platform user id the
// desks put second in the file name (for example ths-839457105-2434365635.txt),
// or the author of an OpenList document.
func bloggerOfDocument(document bloggerDocumentRow) (string, string, bool) {
	for _, source := range bloggerReportSources {
		if int(source.sourceType) != document.SourceType {
			continue
		}
		if source.desk == nil {
			author := strings.TrimSpace(document.Author)
			if author == "" {
				author = "(无署名)"
			}
			return source.key, author, true
		}
		parts := strings.Split(document.FileName, "-")
		if len(parts) < 3 || parts[0] != source.key {
			return "", "", false
		}
		if userID, err := strconv.ParseInt(parts[1], 10, 64); err == nil && userID > 0 {
			return source.key, parts[1], true
		}
		return "", "", false
	}
	return "", "", false
}

func bloggerCategory(row BloggerReportRow) string {
	switch {
	case row.Docs == 0:
		return BloggerCategoryNoDocs
	case row.RecommendedDocs > 0 || row.PlanCount > 0 || row.EventCount > 0:
		return BloggerCategoryRecommended
	case row.AnalyzedDocs > 0:
		return BloggerCategoryNeverRecommended
	default:
		return BloggerCategoryUnanalyzed
	}
}

type deskSnapshot struct {
	summary       BloggerReportDesk
	subscriptions []wiredesk.Subscription
	blacklist     []wiredesk.BlacklistEntry
}

// readDesks asks the three desks for their subscriptions and blacklists at
// once; an unreachable desk is reported, not fatal.
func (s *BloggerReportService) readDesks(ctx context.Context, cfg *config.Config) []deskSnapshot {
	var sources []bloggerReportSource
	for _, source := range bloggerReportSources {
		if source.desk != nil {
			sources = append(sources, source)
		}
	}
	snapshots := make([]deskSnapshot, len(sources))
	var wait sync.WaitGroup
	for index, source := range sources {
		wait.Add(1)
		go func(index int, source bloggerReportSource) {
			defer wait.Done()
			snapshot := deskSnapshot{summary: BloggerReportDesk{Source: source.key, Label: source.label}}
			defer func() { snapshots[index] = snapshot }()
			desk, err := s.newDesk(source.label+"订阅台", source.desk(cfg))
			if err == nil {
				snapshot.subscriptions, err = desk.Subscriptions(ctx)
			}
			if err == nil {
				snapshot.blacklist, err = desk.Blacklist(ctx)
			}
			if err != nil {
				snapshot.summary.Error = err.Error()
				snapshot.subscriptions, snapshot.blacklist = nil, nil
				return
			}
			snapshot.summary.Reachable = true
			snapshot.summary.Subscriptions, snapshot.summary.Blacklisted = len(snapshot.subscriptions), len(snapshot.blacklist)
		}(index, source)
	}
	wait.Wait()
	return snapshots
}

type BloggerBlacklistTarget struct {
	Source     string `json:"source"`
	UserID     string `json:"user_id"`
	ScreenName string `json:"screen_name"`
}

type BloggerBlacklistRequest struct {
	Reason string                   `json:"reason"`
	Items  []BloggerBlacklistTarget `json:"items"`
}

type BloggerBlacklistSourceResult struct {
	Source                string `json:"source"`
	Label                 string `json:"label"`
	Requested             int    `json:"requested"`
	Added                 int    `json:"added"`
	AlreadyListed         int    `json:"already_listed"`
	DisabledSubscriptions int    `json:"disabled_subscriptions"`
	AckedPending          int    `json:"acked_pending"`
	Error                 string `json:"error,omitempty"`
}

type BloggerBlacklistResponse struct {
	BatchID string                         `json:"batch_id"`
	Results []BloggerBlacklistSourceResult `json:"results"`
}

// Blacklist lists the selected accounts on their desks, which also disables
// their subscriptions, then ACKs their posts still waiting for FinanceSys so
// they are not analysed; every item is recorded with the desk's outcome.
func (s *BloggerReportService) Blacklist(ctx context.Context, request BloggerBlacklistRequest) (*BloggerBlacklistResponse, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	reason := strings.TrimSpace(request.Reason)
	switch {
	case reason == "":
		return nil, fmt.Errorf("%w: reason is required", ErrInvalidBlacklistRequest)
	case utf8.RuneCountInString(reason) > maxBlacklistReasonRunes:
		return nil, fmt.Errorf("%w: reason must be at most %d characters", ErrInvalidBlacklistRequest, maxBlacklistReasonRunes)
	case len(request.Items) == 0 || len(request.Items) > maxBlacklistItems:
		return nil, fmt.Errorf("%w: between 1 and %d accounts per request", ErrInvalidBlacklistRequest, maxBlacklistItems)
	}
	type pending struct {
		source bloggerReportSource
		items  []wiredesk.BlacklistItem
	}
	bySource := map[string]*pending{}
	seen := map[string]struct{}{}
	for _, item := range request.Items {
		source, ok := bloggerReportSourceByKey(item.Source)
		if !ok {
			return nil, fmt.Errorf("%w: unknown source %q", ErrInvalidBlacklistRequest, item.Source)
		}
		if source.desk == nil {
			return nil, fmt.Errorf("%w: %s authors cannot be blacklisted", ErrInvalidBlacklistRequest, source.label)
		}
		userID, err := strconv.ParseInt(strings.TrimSpace(item.UserID), 10, 64)
		if err != nil || userID <= 0 {
			return nil, fmt.Errorf("%w: user_id %q must be a positive integer", ErrInvalidBlacklistRequest, item.UserID)
		}
		key := source.key + "|" + strconv.FormatInt(userID, 10)
		if _, duplicated := seen[key]; duplicated {
			continue
		}
		seen[key] = struct{}{}
		if bySource[source.key] == nil {
			bySource[source.key] = &pending{source: source}
		}
		bySource[source.key].items = append(bySource[source.key].items, wiredesk.BlacklistItem{UserID: userID, ScreenName: strings.TrimSpace(item.ScreenName), Reason: reason})
	}
	batch := make([]byte, 16)
	if _, err := rand.Read(batch); err != nil {
		return nil, fmt.Errorf("generate blacklist batch id: %w", err)
	}
	response := &BloggerBlacklistResponse{BatchID: hex.EncodeToString(batch), Results: []BloggerBlacklistSourceResult{}}
	var operations []db_model.BloggerBlacklistOperation
	for _, source := range bloggerReportSources {
		group := bySource[source.key]
		if group == nil {
			continue
		}
		result := BloggerBlacklistSourceResult{Source: source.key, Label: source.label, Requested: len(group.items)}
		status, message := BlacklistOperationSucceeded, ""
		listed, err := s.blacklistOnDesk(ctx, source, source.desk(cfg), group.items, &result)
		if err != nil {
			result.Error, message = err.Error(), truncateRunes(err.Error(), 500)
			if !listed {
				status = BlacklistOperationFailed
			}
		}
		response.Results = append(response.Results, result)
		createdAt := s.now().UTC()
		for _, item := range group.items {
			operations = append(operations, db_model.BloggerBlacklistOperation{
				BatchID: response.BatchID, Source: source.key, UserID: strconv.FormatInt(item.UserID, 10),
				ScreenName: truncateRunes(item.ScreenName, 128), Reason: reason, Status: status, ErrorMessage: message, CreatedAt: createdAt,
			})
		}
	}
	// The desks have already changed; record what happened even if the
	// caller has gone away.
	if err := dal.BloggerBlacklistOperations.CreateBatch(context.WithoutCancel(ctx), s.db, operations); err != nil {
		return response, fmt.Errorf("blacklist batch %s reached the desks but its record failed: %w", response.BatchID, err)
	}
	return response, nil
}

// blacklistOnDesk lists the accounts, then ACKs their pending posts; listed
// reports whether the accounts made it onto the blacklist.
func (s *BloggerReportService) blacklistOnDesk(ctx context.Context, source bloggerReportSource, cfg config.WireDeskDocumentSourceConfig, items []wiredesk.BlacklistItem, result *BloggerBlacklistSourceResult) (bool, error) {
	desk, err := s.newDesk(source.label+"订阅台", cfg)
	if err != nil {
		return false, err
	}
	listed, err := desk.AddToBlacklist(ctx, items)
	if err != nil {
		return false, err
	}
	result.Added, result.AlreadyListed, result.DisabledSubscriptions = listed.Added, listed.AlreadyListed, listed.DisabledSubscriptions
	authors := make(map[int64]struct{}, len(items))
	for _, item := range items {
		authors[item.UserID] = struct{}{}
	}
	var ids []int64
	for afterID := int64(0); ; {
		page, err := desk.Pending(ctx, afterID, pendingScanPageSize)
		if err != nil {
			return true, fmt.Errorf("listed, but reading pending posts failed: %w", err)
		}
		for _, article := range page.Items {
			if _, ok := authors[article.Author.ID]; ok {
				ids = append(ids, article.ID)
			}
		}
		if !page.HasMore || page.NextAfterID <= afterID {
			break
		}
		afterID = page.NextAfterID
	}
	if len(ids) > 0 {
		acked, err := desk.Ack(ctx, ids, blacklistAckedBy)
		if err != nil {
			return true, fmt.Errorf("listed, but acknowledging their pending posts failed: %w", err)
		}
		result.AckedPending = len(acked.Acked)
	}
	return true, nil
}
