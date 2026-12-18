package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/wiredesk"
)

// Operator actions on pool accounts.
const (
	// PoolActionConfirm carries out an open proposal (unsubscribe or blacklist).
	PoolActionConfirm = "confirm"
	// PoolActionDismiss withdraws an open proposal and keeps the account
	// quiet for review.snooze_days.
	PoolActionDismiss = "dismiss"
	// PoolActionPromote makes a trial, dropped, rejected or unsubscribed
	// account active now (resubscribing where needed).
	PoolActionPromote = "promote"
	// PoolActionRetrial starts a new trial for a dropped, rejected or
	// unsubscribed account, or sends a promoted account back to trial.
	PoolActionRetrial = "retrial"
	// PoolActionDrop ends a trial early (the subscription is paused).
	PoolActionDrop = "drop"
	// PoolActionUnsubscribe pauses an active or trial account's subscription.
	PoolActionUnsubscribe = "unsubscribe"
	// PoolActionReject turns a candidate down without sampling it.
	PoolActionReject = "reject"
	// PoolActionRequeue sends a rejected, dropped or unsubscribed account
	// back to the admission queue, ignoring its cooldown.
	PoolActionRequeue = "requeue"

	maxPoolActionItems    = 500
	maxPoolCandidateItems = 500
)

// PoolActionRequest applies one action to the listed accounts.
type PoolActionRequest struct {
	Action     string  `json:"action"`
	AccountIDs []int64 `json:"account_ids"`
	Reason     string  `json:"reason"`
}

type PoolActionItem struct {
	AccountID  int64  `json:"account_id"`
	Source     string `json:"source"`
	UserID     string `json:"user_id"`
	ScreenName string `json:"screen_name"`
	OK         bool   `json:"ok"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
}

type PoolActionResult struct {
	Action string           `json:"action"`
	Items  []PoolActionItem `json:"items"`
	// Blacklist is the desks' answer when confirmed proposals blacklisted
	// accounts.
	Blacklist *BloggerBlacklistResponse `json:"blacklist,omitempty"`
}

// Act applies an operator action. Each account succeeds or fails on its
// own; a desk that refuses leaves its accounts as they were.
func (s *BloggerPoolService) Act(ctx context.Context, request PoolActionRequest) (*PoolActionResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(request.Reason)
	switch {
	case len(request.AccountIDs) == 0 || len(request.AccountIDs) > maxPoolActionItems:
		return nil, fmt.Errorf("%w: between 1 and %d accounts per request", ErrInvalidPoolRequest, maxPoolActionItems)
	case utf8.RuneCountInString(reason) > maxPoolReasonRunes:
		return nil, fmt.Errorf("%w: reason must be at most %d characters", ErrInvalidPoolRequest, maxPoolReasonRunes)
	}
	switch request.Action {
	case PoolActionConfirm, PoolActionDismiss, PoolActionPromote, PoolActionRetrial, PoolActionDrop, PoolActionUnsubscribe, PoolActionReject, PoolActionRequeue:
	default:
		return nil, fmt.Errorf("%w: unknown action %q", ErrInvalidPoolRequest, request.Action)
	}
	ids := uniqueIDs(request.AccountIDs)
	for _, id := range ids {
		if id <= 0 {
			return nil, fmt.Errorf("%w: account ids must be positive", ErrInvalidPoolRequest)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts, err := dal.BloggerPoolAccounts.GetByIDs(ctx, s.db, ids)
	if err != nil {
		return nil, fmt.Errorf("load pool accounts: %w", err)
	}
	if len(accounts) != len(ids) {
		return nil, fmt.Errorf("%w: unknown account id", ErrInvalidPoolRequest)
	}
	result := &PoolActionResult{Action: request.Action, Items: make([]PoolActionItem, 0, len(accounts))}
	var blacklist []db_model.BloggerPoolAccount
	for _, account := range accounts {
		if request.Action == PoolActionConfirm && account.ProposalAction == domain.BloggerPoolProposalBlacklist {
			blacklist = append(blacklist, account)
			continue
		}
		updated, err := s.actOn(ctx, cfg, request.Action, account, reason)
		result.Items = append(result.Items, poolActionItem(account, updated, err))
	}
	if len(blacklist) > 0 {
		items, response, err := s.confirmBlacklist(ctx, blacklist, reason)
		if err != nil {
			return nil, err
		}
		result.Items, result.Blacklist = append(result.Items, items...), response
	}
	return result, nil
}

func poolActionItem(account db_model.BloggerPoolAccount, updated *db_model.BloggerPoolAccount, err error) PoolActionItem {
	source, _ := poolSourceByType(account.SourceType)
	item := PoolActionItem{AccountID: account.ID, Source: source.key, UserID: poolUserIDText(account.UserID), ScreenName: account.ScreenName, Status: account.Status}
	if updated != nil {
		item.Status = updated.Status
	}
	if err != nil {
		item.Error = err.Error()
		return item
	}
	item.OK = true
	return item
}

var errPoolActionNotAllowed = errors.New("当前状态不能这样操作")

func (s *BloggerPoolService) actOn(ctx context.Context, cfg *config.Config, action string, account db_model.BloggerPoolAccount, reason string) (*db_model.BloggerPoolAccount, error) {
	status := domain.BloggerPoolStatus(account.Status)
	now := s.now().UTC()
	operatorReason := func(fallback string) string {
		if reason != "" {
			return reason
		}
		return fallback
	}
	switch action {
	case PoolActionConfirm:
		if account.ProposalAction != domain.BloggerPoolProposalUnsubscribe || status != domain.BloggerPoolStatusActive {
			return nil, fmt.Errorf("%w：没有待确认的退订建议", errPoolActionNotAllowed)
		}
		if err := s.pauseOnDesk(ctx, cfg, account); err != nil {
			return nil, err
		}
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionUnsubscribe, to: domain.BloggerPoolStatusUnsubscribed, rule: account.ProposalRule,
			reason: operatorReason(account.ProposalReason), by: poolDecidedByOperator, evaluationID: account.ProposalEvaluationID, set: clearProposal(nil)})
	case PoolActionDismiss:
		if account.ProposalAction == "" {
			return nil, fmt.Errorf("%w：没有待确认的建议", errPoolActionNotAllowed)
		}
		set := clearProposal(nil)
		set["snoozed_until"] = now.AddDate(0, 0, cfg.BloggerPool.Review.SnoozeDays)
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionDismiss, rule: domain.BloggerPoolRuleOperatorDismissed,
			reason: operatorReason("忽略：" + account.ProposalReason), by: poolDecidedByOperator, evaluationID: account.ProposalEvaluationID, set: set})
	case PoolActionDrop, PoolActionUnsubscribe:
		if action == PoolActionDrop && status != domain.BloggerPoolStatusTrial || action == PoolActionUnsubscribe && status != domain.BloggerPoolStatusActive && status != domain.BloggerPoolStatusTrial {
			return nil, errPoolActionNotAllowed
		}
		if err := s.pauseOnDesk(ctx, cfg, account); err != nil {
			return nil, err
		}
		change := poolChange{action: domain.BloggerPoolActionUnsubscribe, to: domain.BloggerPoolStatusUnsubscribed, rule: domain.BloggerPoolRuleOperator,
			reason: operatorReason("手动退订"), by: poolDecidedByOperator, set: clearProposal(nil)}
		if action == PoolActionDrop {
			change.action, change.to, change.reason = domain.BloggerPoolActionDrop, domain.BloggerPoolStatusDropped, operatorReason("手动终止试用")
		}
		return s.apply(ctx, account, change)
	case PoolActionPromote:
		if status == domain.BloggerPoolStatusActive || status == domain.BloggerPoolStatusBlacklisted || status == domain.BloggerPoolStatusCandidate || status == domain.BloggerPoolStatusVerifying {
			return nil, errPoolActionNotAllowed
		}
		set := map[string]any{"promoted_at": now, "reject_until": nil}
		if account.PushEligibleFrom == nil {
			set["push_eligible_from"] = now
		}
		if status != domain.BloggerPoolStatusTrial {
			if err := s.resumeOnDesk(ctx, cfg, account, set); err != nil {
				return nil, err
			}
		}
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionPromote, to: domain.BloggerPoolStatusActive, rule: domain.BloggerPoolRuleOperator,
			reason: operatorReason("手动转为正式"), by: poolDecidedByOperator, set: set})
	case PoolActionRetrial:
		legacy := account.Origin == domain.BloggerPoolOriginLegacy
		switch {
		case status == domain.BloggerPoolStatusActive && legacy:
			return nil, fmt.Errorf("%w：存量账号没有试用期", errPoolActionNotAllowed)
		case status == domain.BloggerPoolStatusTrial || status == domain.BloggerPoolStatusBlacklisted || status == domain.BloggerPoolStatusCandidate || status == domain.BloggerPoolStatusVerifying:
			return nil, errPoolActionNotAllowed
		}
		days := cfg.BloggerPool.Trial.Days
		set := map[string]any{"trial_started_at": now, "trial_ends_at": now.AddDate(0, 0, days), "push_eligible_from": nil, "promoted_at": nil, "reject_until": nil}
		if status != domain.BloggerPoolStatusActive {
			if err := s.resumeOnDesk(ctx, cfg, account, set); err != nil {
				return nil, err
			}
		}
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionRestore, to: domain.BloggerPoolStatusTrial, rule: domain.BloggerPoolRuleOperator,
			reason: operatorReason(fmt.Sprintf("手动开始 %d 天试用", days)), by: poolDecidedByOperator, set: clearProposal(set)})
	case PoolActionReject:
		if status != domain.BloggerPoolStatusCandidate && status != domain.BloggerPoolStatusVerifying {
			return nil, errPoolActionNotAllowed
		}
		set := map[string]any{"reject_until": now.AddDate(0, 0, cfg.BloggerPool.Admission.RejectCooldownDays)}
		if account.DeskSubscriptionID != nil {
			if err := s.removeFromDesk(ctx, cfg, account); err != nil {
				return nil, err
			}
			set["desk_subscription_id"] = nil
		}
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionReject, to: domain.BloggerPoolStatusRejected, rule: domain.BloggerPoolRuleOperator,
			reason: operatorReason("手动拒绝"), by: poolDecidedByOperator, set: set})
	case PoolActionRequeue:
		if status != domain.BloggerPoolStatusRejected && status != domain.BloggerPoolStatusDropped && status != domain.BloggerPoolStatusUnsubscribed {
			return nil, errPoolActionNotAllowed
		}
		set := map[string]any{"reject_until": nil, "candidate_at": now}
		if account.DeskSubscriptionID != nil {
			if err := s.removeFromDesk(ctx, cfg, account); err != nil {
				return nil, err
			}
			set["desk_subscription_id"] = nil
		}
		return s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionAddCandidate, to: domain.BloggerPoolStatusCandidate, rule: domain.BloggerPoolRuleOperator,
			reason: operatorReason("重新进入准入验证"), by: poolDecidedByOperator, set: set})
	}
	return nil, fmt.Errorf("%w: unknown action %q", ErrInvalidPoolRequest, action)
}

// resumeOnDesk enables the account's paused subscription, or subscribes it
// again (first posts ACKed) when the desk no longer has one.
func (s *BloggerPoolService) resumeOnDesk(ctx context.Context, cfg *config.Config, account db_model.BloggerPoolAccount, set map[string]any) error {
	source, ok := poolSourceByType(account.SourceType)
	if !ok {
		return fmt.Errorf("unknown pool source %d", account.SourceType)
	}
	desk, err := s.desk(cfg, source)
	if err != nil {
		return err
	}
	subscriptionID, err := s.deskSubscriptionID(ctx, desk, account)
	if err != nil {
		return err
	}
	var subscription wiredesk.Subscription
	if subscriptionID > 0 {
		subscription, err = desk.SetSubscriptionEnabled(ctx, subscriptionID, true)
	} else {
		subscription, err = desk.Subscribe(ctx, account.UserID, true)
	}
	if err != nil {
		return err
	}
	set["desk_subscription_id"], set["followers_count"] = subscription.ID, subscription.FollowersCount
	if account.SubscribedAt == nil {
		set["subscribed_at"] = poolTime(subscription.CreatedAt)
	}
	return nil
}

// removeFromDesk deletes the account's subscription and its stored posts.
func (s *BloggerPoolService) removeFromDesk(ctx context.Context, cfg *config.Config, account db_model.BloggerPoolAccount) error {
	source, ok := poolSourceByType(account.SourceType)
	if !ok {
		return fmt.Errorf("unknown pool source %d", account.SourceType)
	}
	desk, err := s.desk(cfg, source)
	if err != nil {
		return err
	}
	subscriptionID, err := s.deskSubscriptionID(ctx, desk, account)
	if err != nil || subscriptionID == 0 {
		return err
	}
	if err := desk.DeleteSubscription(ctx, subscriptionID, true); err != nil && !deskNotFound(err) {
		return err
	}
	return nil
}

// confirmBlacklist blacklists the accounts through the blogger report, which
// also pauses them and ACKs their pending posts and records the operation.
func (s *BloggerPoolService) confirmBlacklist(ctx context.Context, accounts []db_model.BloggerPoolAccount, reason string) ([]PoolActionItem, *BloggerBlacklistResponse, error) {
	if s.blacklister == nil {
		return nil, nil, fmt.Errorf("blacklisting is not available")
	}
	if reason == "" {
		reason = "博主池复审：近期分析的文章没有一篇出推荐"
	}
	request := BloggerBlacklistRequest{Reason: reason}
	for _, account := range accounts {
		source, _ := poolSourceByType(account.SourceType)
		request.Items = append(request.Items, BloggerBlacklistTarget{Source: source.key, UserID: poolUserIDText(account.UserID), ScreenName: account.ScreenName})
	}
	response, err := s.blacklister.Blacklist(ctx, request)
	if err != nil && response == nil {
		return nil, nil, err
	}
	failed := map[string]string{}
	for _, desk := range response.Results {
		if desk.Error != "" && desk.Added+desk.AlreadyListed == 0 {
			failed[desk.Source] = desk.Error
		}
	}
	items := make([]PoolActionItem, 0, len(accounts))
	for _, account := range accounts {
		source, _ := poolSourceByType(account.SourceType)
		if message, ok := failed[source.key]; ok {
			items = append(items, poolActionItem(account, nil, errors.New(message)))
			continue
		}
		updated, applyErr := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionBlacklist, to: domain.BloggerPoolStatusBlacklisted, rule: account.ProposalRule,
			reason: reason, by: poolDecidedByOperator, evaluationID: account.ProposalEvaluationID, set: clearProposal(nil)})
		items = append(items, poolActionItem(account, updated, applyErr))
	}
	return items, response, nil
}

// PoolCandidateTarget is one account to verify.
type PoolCandidateTarget struct {
	Source     string `json:"source"`
	UserID     string `json:"user_id"`
	ScreenName string `json:"screen_name"`
}

type PoolCandidateRequest struct {
	Items []PoolCandidateTarget `json:"items"`
	Note  string                `json:"note"`
}

type PoolCandidateItem struct {
	Source  string `json:"source"`
	UserID  string `json:"user_id"`
	Added   bool   `json:"added"`
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type PoolCandidateResult struct {
	Items []PoolCandidateItem `json:"items"`
}

// AddCandidates queues accounts for admission. Accounts already in the pool,
// blacklisted, or rejected and still cooling down are skipped and reported.
func (s *BloggerPoolService) AddCandidates(ctx context.Context, request PoolCandidateRequest) (*PoolCandidateResult, error) {
	if _, err := s.enabledConfig(); err != nil {
		return nil, err
	}
	note := strings.TrimSpace(request.Note)
	if len(request.Items) == 0 || len(request.Items) > maxPoolCandidateItems {
		return nil, fmt.Errorf("%w: between 1 and %d accounts per request", ErrInvalidPoolRequest, maxPoolCandidateItems)
	}
	if utf8.RuneCountInString(note) > 200 {
		return nil, fmt.Errorf("%w: note must be at most 200 characters", ErrInvalidPoolRequest)
	}
	type target struct {
		source bloggerReportSource
		userID int64
		name   string
	}
	targets := make([]target, 0, len(request.Items))
	seen := map[string]struct{}{}
	for _, item := range request.Items {
		source, ok := poolSourceByKey(item.Source)
		if !ok {
			return nil, fmt.Errorf("%w: unknown source %q (expected ths, eastmoney or xueqiu)", ErrInvalidPoolRequest, item.Source)
		}
		userID, err := strconv.ParseInt(strings.TrimSpace(item.UserID), 10, 64)
		if err != nil || userID <= 0 {
			return nil, fmt.Errorf("%w: user_id %q must be a positive integer", ErrInvalidPoolRequest, item.UserID)
		}
		key := source.key + "|" + strconv.FormatInt(userID, 10)
		if _, duplicated := seen[key]; duplicated {
			continue
		}
		seen[key] = struct{}{}
		targets = append(targets, target{source: source, userID: userID, name: item.ScreenName})
	}
	via := "pool_page"
	if note != "" {
		via = truncateRunes("pool_page："+note, 255)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := &PoolCandidateResult{Items: make([]PoolCandidateItem, 0, len(targets))}
	now := s.now().UTC()
	for _, target := range targets {
		item := PoolCandidateItem{Source: target.source.key, UserID: strconv.FormatInt(target.userID, 10)}
		existing, err := dal.BloggerPoolAccounts.GetByKey(ctx, s.db, uint16(target.source.sourceType), target.userID)
		switch {
		case errors.Is(err, dal.ErrNotFound):
			model := newPoolAccount(uint16(target.source.sourceType), target.userID, target.name, now)
			model.Status, model.StatusReason = string(domain.BloggerPoolStatusCandidate), "手动加入候选，等待准入验证"
			model.Origin, model.DiscoveredVia, model.CandidateAt = domain.BloggerPoolOriginManual, via, &now
			if err := s.insertAccount(ctx, &model, domain.BloggerPoolActionAddCandidate, domain.BloggerPoolRuleManualAdd, poolDecidedByOperator); err != nil {
				return nil, err
			}
			item.Added, item.Status = true, model.Status
		case err != nil:
			return nil, err
		default:
			item.Status = existing.Status
			status := domain.BloggerPoolStatus(existing.Status)
			switch {
			case status == domain.BloggerPoolStatusBlacklisted:
				item.Message = "在订阅台黑名单里"
			case status == domain.BloggerPoolStatusRejected && existing.RejectUntil != nil && now.Before(*existing.RejectUntil):
				item.Message = "准入未通过，冷却到 " + existing.RejectUntil.Format("2006-01-02") + "（可在博主池里重新验证）"
			case status == domain.BloggerPoolStatusRejected || status == domain.BloggerPoolStatusDropped || status == domain.BloggerPoolStatusUnsubscribed:
				updated, err := s.actOn(ctx, s.runtime.Config(), PoolActionRequeue, *existing, "重新加入候选")
				if err != nil {
					item.Message = err.Error()
					break
				}
				item.Added, item.Status = true, updated.Status
			default:
				item.Message = "已在博主池中"
			}
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}
