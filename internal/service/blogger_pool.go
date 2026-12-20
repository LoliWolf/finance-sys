package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
	"finance-sys/internal/wiredesk"

	"gorm.io/gorm"
)

const (
	poolDecidedBySystem   = "system"
	poolDecidedByOperator = "operator"
	poolDecidedByDesk     = "desk"
	poolAckedBy           = "system:blogger-pool"
	maxPoolReasonRunes    = 255
)

// ErrInvalidPoolRequest marks a blogger pool request the caller can fix.
var ErrInvalidPoolRequest = errors.New("invalid blogger pool request")

// ErrPoolDisabled means blogger_pool.enabled is off.
var ErrPoolDisabled = errors.New("blogger pool is disabled (blogger_pool.enabled)")

type poolDesk interface {
	Subscriptions(ctx context.Context) ([]wiredesk.Subscription, error)
	Blacklist(ctx context.Context) ([]wiredesk.BlacklistEntry, error)
	Subscribe(ctx context.Context, userID int64, ackBaseline bool) (wiredesk.Subscription, error)
	SetSubscriptionEnabled(ctx context.Context, subscriptionID int64, enabled bool) (wiredesk.Subscription, error)
	DeleteSubscription(ctx context.Context, subscriptionID int64, purge bool) error
	AuthorArticles(ctx context.Context, authorID int64, limit int) ([]wiredesk.Article, error)
	Pending(ctx context.Context, afterID int64, limit int) (wiredesk.Page, error)
	Ack(ctx context.Context, ids []int64, by string) (wiredesk.AckResult, error)
}

type poolStats interface {
	PoolAccountCounts(ctx context.Context, request stats.PoolCountsRequest) (*stats.PoolCounts, error)
}

type poolAnalyzer interface {
	DryRunAnalysis(ctx context.Context, input DryRunInput) (*DryRunResult, error)
}

type poolBlacklister interface {
	Blacklist(ctx context.Context, request BloggerBlacklistRequest) (*BloggerBlacklistResponse, error)
}

// BloggerPoolService runs the blogger pool of the three desks: it mirrors the
// desks' subscriptions, admits candidates on sample posts, tries them out,
// promotes or drops them, and proposes removals of active accounts for an
// operator to confirm. The desks remain the source of truth for what is
// subscribed and blacklisted.
type BloggerPoolService struct {
	db          *gorm.DB
	runtime     *config.Runtime
	stats       poolStats
	analyzer    poolAnalyzer
	blacklister poolBlacklister
	tasks       *ScheduledTaskService
	newDesk     func(name string, cfg config.WireDeskDocumentSourceConfig) (poolDesk, error)
	logger      *slog.Logger
	now         func() time.Time
	sleep       func(context.Context, time.Duration) error
	// mu serialises every change of pool state; model calls run outside it.
	mu sync.Mutex
}

func NewBloggerPoolService(db *gorm.DB, runtime *config.Runtime, statsService poolStats, analyzer poolAnalyzer, blacklister poolBlacklister, tasks *ScheduledTaskService, logger *slog.Logger) *BloggerPoolService {
	return &BloggerPoolService{
		db: db, runtime: runtime, stats: statsService, analyzer: analyzer, blacklister: blacklister, tasks: tasks, logger: logger,
		now: time.Now, sleep: sleepContext,
		newDesk: func(name string, cfg config.WireDeskDocumentSourceConfig) (poolDesk, error) {
			return wiredesk.New(name, cfg)
		},
	}
}

// poolSources are the desk sources of the blogger report (OpenList authors
// cannot be subscribed and stay out of the pool).
func poolSources() []bloggerReportSource {
	sources := make([]bloggerReportSource, 0, len(bloggerReportSources))
	for _, source := range bloggerReportSources {
		if source.desk != nil {
			sources = append(sources, source)
		}
	}
	return sources
}

func poolSourceByKey(key string) (bloggerReportSource, bool) {
	source, ok := bloggerReportSourceByKey(key)
	return source, ok && source.desk != nil
}

func poolSourceByType(sourceType uint16) (bloggerReportSource, bool) {
	for _, source := range poolSources() {
		if uint16(source.sourceType) == sourceType {
			return source, true
		}
	}
	return bloggerReportSource{}, false
}

func poolAccountKey(account db_model.BloggerPoolAccount) stats.PoolAccountKey {
	return stats.PoolAccountKey{SourceType: int(account.SourceType), UserID: account.UserID}
}

func (s *BloggerPoolService) config() (*config.Config, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	return cfg, nil
}

func (s *BloggerPoolService) enabledConfig() (*config.Config, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	if !cfg.BloggerPool.Enabled {
		return nil, ErrPoolDisabled
	}
	return cfg, nil
}

func (s *BloggerPoolService) desk(cfg *config.Config, source bloggerReportSource) (poolDesk, error) {
	return s.newDesk(source.label+"订阅台", source.desk(cfg))
}

// today is the calendar day in the configured time zone, as a UTC date.
func (s *BloggerPoolService) today(cfg *config.Config) time.Time {
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		location = time.UTC
	}
	local := s.now().In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

// poolChange is one status change or action on an account, recorded with
// its rule and evidence.
type poolChange struct {
	action       string
	to           domain.BloggerPoolStatus
	rule         string
	reason       string
	by           string
	evaluationID *int64
	deskErr      string
	// set holds further columns to write with the change.
	set map[string]any
}

// apply writes the change and its decision in one transaction and returns
// the account as stored afterwards.
func (s *BloggerPoolService) apply(ctx context.Context, account db_model.BloggerPoolAccount, change poolChange) (*db_model.BloggerPoolAccount, error) {
	now := s.now().UTC()
	updates := map[string]any{"updated_at": now}
	for column, value := range change.set {
		updates[column] = value
	}
	to := domain.BloggerPoolStatus(account.Status)
	if change.to != "" {
		to = change.to
		updates["status_reason"] = truncateRunes(change.reason, maxPoolReasonRunes)
		if string(change.to) != account.Status {
			updates["status"] = string(change.to)
			updates["status_changed_at"] = now
		}
	}
	decision := db_model.BloggerPoolDecision{
		AccountID: account.ID, Action: change.action, FromStatus: account.Status, ToStatus: string(to),
		Rule: change.rule, Reason: truncateRunes(change.reason, maxPoolReasonRunes), EvaluationID: change.evaluationID,
		DecidedBy: change.by, DeskError: truncateRunes(change.deskErr, 500), CreatedAt: now,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dal.BloggerPoolAccounts.UpdateByID(ctx, tx, account.ID, updates); err != nil {
			return err
		}
		return dal.BloggerPoolDecisions.Create(ctx, tx, &decision)
	})
	if err != nil {
		return nil, fmt.Errorf("record blogger pool %s of account %d: %w", change.action, account.ID, err)
	}
	return dal.BloggerPoolAccounts.GetByID(ctx, s.db, account.ID)
}

// clearProposal empties an open proposal along with a change.
func clearProposal(set map[string]any) map[string]any {
	if set == nil {
		set = map[string]any{}
	}
	set["proposal_action"], set["proposal_rule"], set["proposal_reason"] = "", "", ""
	set["proposal_evaluation_id"], set["proposed_at"] = nil, nil
	return set
}

// PoolSyncSource is one desk's part of a sync.
type PoolSyncSource struct {
	Source    string `json:"source"`
	Label     string `json:"label"`
	Reachable bool   `json:"reachable"`
	Error     string `json:"error,omitempty"`
	// Enabled counts the desk's enabled subscriptions that are not blacklisted.
	Enabled  int `json:"enabled"`
	Imported int `json:"imported"`
	Added    int `json:"added"`
	Changed  int `json:"changed"`
}

type PoolSyncResult struct {
	Sources []PoolSyncSource `json:"sources"`
}

// Sync mirrors the desks into the pool. The first sync of a desk imports its
// subscriptions as ACTIVE legacy accounts. Afterwards a subscription made
// directly on a desk starts a trial (no admission sample: someone chose it),
// and pausing, deleting or blacklisting on the desk takes the account out.
// An unreachable desk is reported and left as it was.
func (s *BloggerPoolService) Sync(ctx context.Context) (*PoolSyncResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncLocked(ctx, cfg)
}

func (s *BloggerPoolService) syncLocked(ctx context.Context, cfg *config.Config) (*PoolSyncResult, error) {
	result := &PoolSyncResult{Sources: []PoolSyncSource{}}
	for _, source := range poolSources() {
		summary := PoolSyncSource{Source: source.key, Label: source.label}
		if !source.desk(cfg).Enabled {
			summary.Error = "订阅台未启用"
			result.Sources = append(result.Sources, summary)
			continue
		}
		if err := s.syncSource(ctx, cfg, source, &summary); err != nil {
			if errors.Is(err, errPoolDeskUnreachable) {
				summary.Error = err.Error()
				result.Sources = append(result.Sources, summary)
				continue
			}
			return nil, err
		}
		summary.Reachable = true
		result.Sources = append(result.Sources, summary)
	}
	return result, nil
}

var errPoolDeskUnreachable = errors.New("desk unreachable")

func (s *BloggerPoolService) syncSource(ctx context.Context, cfg *config.Config, source bloggerReportSource, summary *PoolSyncSource) error {
	desk, err := s.desk(cfg, source)
	if err != nil {
		return fmt.Errorf("%w: %v", errPoolDeskUnreachable, err)
	}
	subscriptions, err := desk.Subscriptions(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", errPoolDeskUnreachable, err)
	}
	blacklist, err := desk.Blacklist(ctx)
	if err != nil {
		return fmt.Errorf("%w: %v", errPoolDeskUnreachable, err)
	}
	sourceType := uint16(source.sourceType)
	accounts, err := dal.BloggerPoolAccounts.ListBySource(ctx, s.db, sourceType)
	if err != nil {
		return fmt.Errorf("list %s pool accounts: %w", source.key, err)
	}
	first := len(accounts) == 0
	byUser := make(map[int64]db_model.BloggerPoolAccount, len(accounts))
	for _, account := range accounts {
		byUser[account.UserID] = account
	}
	listed := make(map[int64]wiredesk.BlacklistEntry, len(blacklist))
	for _, entry := range blacklist {
		listed[entry.UserID] = entry
	}
	now := s.now().UTC()
	trialDays := cfg.BloggerPool.Trial.Days
	var imports []db_model.BloggerPoolAccount
	subscribed := make(map[int64]struct{}, len(subscriptions))
	for _, subscription := range subscriptions {
		subscribed[subscription.UserID] = struct{}{}
		_, onList := listed[subscription.UserID]
		blacklisted := subscription.Blacklisted || onList
		if subscription.Enabled && !blacklisted {
			summary.Enabled++
		}
		account, known := byUser[subscription.UserID]
		if !known {
			model := newPoolAccount(sourceType, subscription.UserID, subscription.ScreenName, now)
			followers := subscription.FollowersCount
			model.FollowersCount, model.DeskSubscriptionID = &followers, poolInt64(subscription.ID)
			model.SubscribedAt = poolTime(subscription.CreatedAt)
			switch {
			case first:
				model.Origin, model.PushEligibleFrom = domain.BloggerPoolOriginLegacy, poolTime(stats.PoolLegacyEligibleFrom)
				model.Status, model.StatusReason = string(domain.BloggerPoolStatusUnsubscribed), "接入博主池时订阅已暂停"
				if subscription.Enabled {
					model.Status, model.StatusReason = string(domain.BloggerPoolStatusActive), "接入博主池时已订阅"
				}
				if blacklisted {
					model.Status, model.StatusReason = string(domain.BloggerPoolStatusBlacklisted), "接入博主池时已在订阅台黑名单"
				}
				imports = append(imports, model)
				continue
			case blacklisted:
				model.Origin, model.Status, model.StatusReason = domain.BloggerPoolOriginManual, string(domain.BloggerPoolStatusBlacklisted), "订阅台黑名单"
			case subscription.Enabled:
				model.Origin, model.DiscoveredVia = domain.BloggerPoolOriginManual, "desk"
				model.Status, model.StatusReason = string(domain.BloggerPoolStatusTrial), "在订阅台直接订阅，开始试用"
				started := trialStart(subscription.CreatedAt, now, trialDays)
				model.TrialStartedAt, model.TrialEndsAt = poolTime(started), poolTime(started.AddDate(0, 0, trialDays))
			default:
				model.Origin, model.Status, model.StatusReason = domain.BloggerPoolOriginManual, string(domain.BloggerPoolStatusUnsubscribed), "在订阅台订阅后已暂停"
			}
			if err := s.insertAccount(ctx, &model, domain.BloggerPoolActionDeskSync, domain.BloggerPoolRuleDeskSubscribed, poolDecidedByDesk); err != nil {
				return err
			}
			summary.Added++
			continue
		}
		set := map[string]any{}
		if name := strings.TrimSpace(subscription.ScreenName); name != "" && name != account.ScreenName {
			set["screen_name"] = truncateRunes(name, 128)
		}
		if account.FollowersCount == nil || *account.FollowersCount != subscription.FollowersCount {
			set["followers_count"] = subscription.FollowersCount
		}
		if account.DeskSubscriptionID == nil || *account.DeskSubscriptionID != subscription.ID {
			set["desk_subscription_id"] = subscription.ID
		}
		if account.SubscribedAt == nil && !subscription.CreatedAt.IsZero() {
			set["subscribed_at"] = subscription.CreatedAt.UTC()
		}
		status := domain.BloggerPoolStatus(account.Status)
		var change *poolChange
		switch {
		case blacklisted && status != domain.BloggerPoolStatusBlacklisted:
			change = &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusBlacklisted, rule: domain.BloggerPoolRuleBlacklisted, reason: "订阅台黑名单", set: clearProposal(set)}
		case !blacklisted && !subscription.Enabled && status.Subscribed():
			change = &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusUnsubscribed, rule: domain.BloggerPoolRuleDeskDisabled, reason: "在订阅台暂停了订阅", set: clearProposal(set)}
		case !blacklisted && subscription.Enabled && status == domain.BloggerPoolStatusCandidate && subscription.Origin == wiredesk.OriginPool:
			// The pool's own subscribe outlived its timeout on the desk. The
			// next admission adopts the subscription and samples the account;
			// starting a trial here would skip that check.
		case !blacklisted && subscription.Enabled && !status.Subscribed():
			change = deskReenabled(account, subscription, now, trialDays, set)
		}
		if change != nil {
			change.by = poolDecidedByDesk
			if _, err := s.apply(ctx, account, *change); err != nil {
				return err
			}
			summary.Changed++
			continue
		}
		if len(set) > 0 {
			set["updated_at"] = now
			if err := dal.BloggerPoolAccounts.UpdateByID(ctx, s.db, account.ID, set); err != nil {
				return fmt.Errorf("update pool account %d: %w", account.ID, err)
			}
		}
	}
	for _, account := range accounts {
		if _, ok := subscribed[account.UserID]; ok {
			continue
		}
		status := domain.BloggerPoolStatus(account.Status)
		_, onList := listed[account.UserID]
		var change *poolChange
		switch {
		case onList && status != domain.BloggerPoolStatusBlacklisted:
			change = &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusBlacklisted, rule: domain.BloggerPoolRuleBlacklisted, reason: "订阅台黑名单", set: clearProposal(map[string]any{"desk_subscription_id": nil})}
		case !onList && status.Subscribed():
			change = &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusUnsubscribed, rule: domain.BloggerPoolRuleDeskRemoved, reason: "订阅台已删除这个订阅", set: clearProposal(map[string]any{"desk_subscription_id": nil})}
		}
		if change != nil {
			change.by = poolDecidedByDesk
			if _, err := s.apply(ctx, account, *change); err != nil {
				return err
			}
			summary.Changed++
		}
	}
	for userID, entry := range listed {
		if _, ok := byUser[userID]; ok {
			continue
		}
		if _, ok := subscribed[userID]; ok {
			continue
		}
		model := newPoolAccount(sourceType, userID, entry.ScreenName, now)
		model.Status, model.StatusReason = string(domain.BloggerPoolStatusBlacklisted), truncateRunes("订阅台黑名单："+entry.Reason, maxPoolReasonRunes)
		model.Origin = domain.BloggerPoolOriginManual
		if first {
			// Their past posts counted for the digests like every legacy account's.
			model.Origin, model.PushEligibleFrom = domain.BloggerPoolOriginLegacy, poolTime(stats.PoolLegacyEligibleFrom)
			imports = append(imports, model)
			continue
		}
		if err := s.insertAccount(ctx, &model, domain.BloggerPoolActionDeskSync, domain.BloggerPoolRuleBlacklisted, poolDecidedByDesk); err != nil {
			return err
		}
		summary.Added++
	}
	if len(imports) > 0 {
		if err := s.importAccounts(ctx, imports); err != nil {
			return err
		}
		summary.Imported = len(imports)
	}
	return nil
}

// deskReenabled handles a subscription enabled on the desk for an account
// the pool had out: one that once counted for the digests is active again,
// anything else (candidate, rejected, dropped) starts a trial.
func deskReenabled(account db_model.BloggerPoolAccount, subscription wiredesk.Subscription, now time.Time, trialDays int, set map[string]any) *poolChange {
	set = clearProposal(set)
	if account.PushEligibleFrom != nil {
		return &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusActive, rule: domain.BloggerPoolRuleDeskEnabled, reason: "在订阅台恢复了订阅", set: set}
	}
	started := trialStart(subscription.CreatedAt, now, trialDays)
	if account.Status != string(domain.BloggerPoolStatusCandidate) {
		// A resumed subscription restarts the trial now, not at its old creation.
		started = now
	}
	set["trial_started_at"], set["trial_ends_at"], set["reject_until"] = started, started.AddDate(0, 0, trialDays), nil
	return &poolChange{action: domain.BloggerPoolActionDeskSync, to: domain.BloggerPoolStatusTrial, rule: domain.BloggerPoolRuleDeskEnabled, reason: "在订阅台订阅，开始试用", set: set}
}

// trialStart starts a trial when the desk subscription was made, unless that
// is longer ago than a whole trial or unknown.
func trialStart(createdAt time.Time, now time.Time, trialDays int) time.Time {
	if createdAt.IsZero() || createdAt.After(now) || createdAt.Before(now.AddDate(0, 0, -trialDays)) {
		return now
	}
	return createdAt.UTC()
}

func newPoolAccount(sourceType uint16, userID int64, screenName string, now time.Time) db_model.BloggerPoolAccount {
	return db_model.BloggerPoolAccount{
		SourceType: sourceType, UserID: userID, ScreenName: truncateRunes(strings.TrimSpace(screenName), 128),
		StatusChangedAt: now, CreatedAt: now, UpdatedAt: now,
	}
}

func (s *BloggerPoolService) insertAccount(ctx context.Context, model *db_model.BloggerPoolAccount, action string, rule string, by string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := dal.BloggerPoolAccounts.Create(ctx, tx, model); err != nil {
			return fmt.Errorf("create pool account %d/%d: %w", model.SourceType, model.UserID, err)
		}
		return dal.BloggerPoolDecisions.Create(ctx, tx, &db_model.BloggerPoolDecision{
			AccountID: model.ID, Action: action, ToStatus: model.Status, Rule: rule, Reason: model.StatusReason,
			DecidedBy: by, CreatedAt: model.CreatedAt,
		})
	})
}

// importAccounts stores the first sync of a desk with one IMPORT decision per
// account.
func (s *BloggerPoolService) importAccounts(ctx context.Context, models []db_model.BloggerPoolAccount) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.WithContext(ctx).Omit("id").CreateInBatches(&models, 200).Error; err != nil {
			return fmt.Errorf("import pool accounts: %w", err)
		}
		decisions := make([]db_model.BloggerPoolDecision, 0, len(models))
		for _, model := range models {
			decisions = append(decisions, db_model.BloggerPoolDecision{
				AccountID: model.ID, Action: domain.BloggerPoolActionImport, ToStatus: model.Status, Rule: domain.BloggerPoolRuleLegacyImport,
				Reason: model.StatusReason, DecidedBy: poolDecidedBySystem, CreatedAt: model.CreatedAt,
			})
		}
		return dal.BloggerPoolDecisions.CreateBatch(ctx, tx, decisions)
	})
}

func poolTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	utc := value.UTC()
	return &utc
}

func poolInt64(value int64) *int64 {
	if value <= 0 {
		return nil
	}
	return &value
}

func poolUserIDText(userID int64) string { return strconv.FormatInt(userID, 10) }
