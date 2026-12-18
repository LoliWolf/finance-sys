package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
	"finance-sys/internal/wiredesk"
)

// Evaluation outcomes besides the trial verdicts and proposal actions.
const (
	poolOutcomeInTrial = "IN_TRIAL"
	poolOutcomeKeep    = "KEEP"
	poolOutcomeSnoozed = "SNOOZED"
	poolOutcomeNote    = "NOTE"
	poolRuleResolved   = "RESOLVED"
)

// PoolTargetGap is a desk holding fewer accounts in the pool (active, trial
// or being verified) than its target allows.
type PoolTargetGap struct {
	Source  string `json:"source"`
	Label   string `json:"label"`
	Current int    `json:"current"`
	Target  int    `json:"target"`
}

// PoolRunDecision is one automatic promotion or drop, for the run summary.
type PoolRunDecision struct {
	Source     string `json:"source"`
	UserID     string `json:"user_id"`
	ScreenName string `json:"screen_name"`
	Action     string `json:"action"`
	Rule       string `json:"rule"`
	Reason     string `json:"reason"`
	Error      string `json:"error,omitempty"`
}

// PoolTrialResult is what one trial run did.
type PoolTrialResult struct {
	Sync        *PoolSyncResult   `json:"sync"`
	Evaluated   int               `json:"evaluated"`
	Promoted    int               `json:"promoted"`
	Dropped     int               `json:"dropped"`
	Failed      int               `json:"failed"`
	PoolMedian  *float64          `json:"pool_median"`
	Decisions   []PoolRunDecision `json:"decisions"`
	BelowTarget []PoolTargetGap   `json:"below_target"`
}

// PoolReviewResult is what one weekly review did.
type PoolReviewResult struct {
	Sync      *PoolSyncResult `json:"sync"`
	Evaluated int             `json:"evaluated"`
	// Open counts the proposals awaiting a decision after the run, by rule.
	Open         map[string]int  `json:"open"`
	NewProposals int             `json:"new_proposals"`
	Resolved     int             `json:"resolved"`
	Notes        int             `json:"notes"`
	PoolMedian   *float64        `json:"pool_median"`
	BelowTarget  []PoolTargetGap `json:"below_target"`
}

// poolReference is the pool-wide yardstick of one run: every desk account's
// counts over the review look-back, the win-rate prior fitted on them and
// the median shrunk win rate of the active accounts.
type poolReference struct {
	today  time.Time
	from   time.Time
	counts *stats.PoolCounts
	prior  stats.PoolPrior
	median *float64
}

func (s *BloggerPoolService) reference(ctx context.Context, cfg *config.Config, actives []db_model.BloggerPoolAccount, accountFrom map[stats.PoolAccountKey]time.Time) (*poolReference, error) {
	today := s.today(cfg)
	from := today.AddDate(0, 0, -(cfg.BloggerPool.Review.LookbackDays - 1))
	counts, err := s.stats.PoolAccountCounts(ctx, stats.PoolCountsRequest{From: from, To: today, WindowDays: cfg.BloggerPool.WindowDays, AccountFrom: accountFrom})
	if err != nil {
		return nil, err
	}
	records := make([]stats.PoolRecord, 0, len(counts.Accounts))
	for _, metrics := range counts.Accounts {
		if metrics.EvaluatedArticles > 0 {
			records = append(records, stats.PoolRecord{Wins: metrics.ArticleWins, Evaluated: metrics.EvaluatedArticles})
		}
	}
	reference := &poolReference{today: today, from: from, counts: counts, prior: stats.FitPoolPrior(records)}
	means := make([]float64, 0, len(actives))
	for _, account := range actives {
		metrics := counts.Account(poolAccountKey(account))
		if estimate, ok := reference.prior.Estimate(metrics.ArticleWins, metrics.EvaluatedArticles); ok {
			means = append(means, estimate.Mean)
		}
	}
	reference.median = stats.Median(means)
	return reference, nil
}

func (r *poolReference) evidence(account db_model.BloggerPoolAccount, windowDays int) poolEvidence {
	key := poolAccountKey(account)
	metrics := r.counts.Account(key)
	evidence := poolEvidence{WindowDays: windowDays, Metrics: metrics, PoolMedian: r.median, SubscribedAt: account.SubscribedAt, Today: r.today}
	if estimate, ok := r.prior.Estimate(metrics.ArticleWins, metrics.EvaluatedArticles); ok {
		evidence.WinRate = &estimate
	}
	if last, ok := r.counts.LastArticleDate[key]; ok {
		evidence.LastArticleDate = &last
	}
	return evidence
}

func poolEvaluation(account db_model.BloggerPoolAccount, kind string, from time.Time, to time.Time, evidence poolEvidence, outcome string, hits []poolRuleHit, configVersion int64, now time.Time) db_model.BloggerPoolEvaluation {
	if hits == nil {
		hits = []poolRuleHit{}
	}
	rules, _ := json.Marshal(hits)
	metrics := evidence.Metrics
	evaluation := db_model.BloggerPoolEvaluation{
		AccountID: account.ID, Kind: kind, WindowFrom: from, WindowTo: to,
		Docs: int32(metrics.Docs), AnalyzedDocs: int32(metrics.AnalyzedDocs), RecommendedDocs: int32(metrics.RecommendedDocs),
		EventCount: int32(metrics.EventCount), LabelledEvents: int32(metrics.LabelledEvents), ReportEvents: int32(metrics.ReportEvents),
		EvaluatedArticles: int32(metrics.EvaluatedArticles), ArticleWins: int32(metrics.ArticleWins),
		PoolMedian: evidence.PoolMedian, AvgExcess: metrics.AvgExcess, LastArticleDate: evidence.LastArticleDate,
		Outcome: outcome, RulesJSON: rules, ConfigVersion: configVersion, CreatedAt: now,
	}
	if evidence.WinRate != nil {
		mean, lower, upper := evidence.WinRate.Mean, evidence.WinRate.Lower, evidence.WinRate.Upper
		evaluation.WinRate, evaluation.WinRateLower, evaluation.WinRateUpper = &mean, &lower, &upper
	}
	return evaluation
}

// RunTrial evaluates every trial account and decides the finished ones:
// promoted accounts count for the digests from now on; dropped ones are
// paused on their desk (restorable from the pool page).
func (s *BloggerPoolService) RunTrial(ctx context.Context) (*PoolTrialResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := &PoolTrialResult{Decisions: []PoolRunDecision{}, BelowTarget: []PoolTargetGap{}}
	if result.Sync, err = s.syncLocked(ctx, cfg); err != nil {
		return nil, err
	}
	trials, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusTrial))
	if err != nil {
		return nil, fmt.Errorf("list trial pool accounts: %w", err)
	}
	actives, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusActive))
	if err != nil {
		return nil, fmt.Errorf("list active pool accounts: %w", err)
	}
	if result.BelowTarget, err = s.targetGaps(ctx, cfg); err != nil {
		return nil, err
	}
	if len(trials) == 0 {
		return result, nil
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load pool time zone: %w", err)
	}
	starts := make(map[stats.PoolAccountKey]time.Time, len(trials))
	for _, account := range trials {
		starts[poolAccountKey(account)] = poolTrialStartDay(account, location)
	}
	reference, err := s.reference(ctx, cfg, actives, starts)
	if err != nil {
		return nil, err
	}
	result.PoolMedian = reference.median
	now := s.now().UTC()
	evaluations := make([]db_model.BloggerPoolEvaluation, 0, len(trials))
	verdicts := make([]poolRuleHit, 0, len(trials))
	for _, account := range trials {
		start := starts[poolAccountKey(account)]
		days := int(math.Max(1, math.Round(reference.today.Sub(start).Hours()/24)+1))
		evidence := reference.evidence(account, days)
		verdict := trialVerdict(cfg.BloggerPool, evidence)
		outcome := poolOutcomeInTrial
		if poolTrialFinished(account, now) {
			outcome = verdict.Action
		}
		evaluations = append(evaluations, poolEvaluation(account, domain.BloggerPoolEvaluationTrial, maxTime(start, reference.from), reference.today, evidence, outcome, []poolRuleHit{verdict}, cfg.Meta.ConfigVersion, now))
		verdicts = append(verdicts, verdict)
	}
	if err := dal.BloggerPoolEvaluations.CreateBatch(ctx, s.db, evaluations); err != nil {
		return nil, fmt.Errorf("store trial evaluations: %w", err)
	}
	result.Evaluated = len(evaluations)
	for index, account := range trials {
		evaluationID := evaluations[index].ID
		if !poolTrialFinished(account, now) {
			if err := dal.BloggerPoolAccounts.UpdateByID(ctx, s.db, account.ID, map[string]any{"last_evaluation_id": evaluationID, "updated_at": now}); err != nil {
				return nil, err
			}
			continue
		}
		decision, err := s.finishTrial(ctx, cfg, account, verdicts[index], evaluationID)
		if err != nil {
			return nil, err
		}
		switch {
		case decision.Error != "":
			result.Failed++
		case decision.Action == domain.BloggerPoolActionPromote:
			result.Promoted++
		default:
			result.Dropped++
		}
		result.Decisions = append(result.Decisions, decision)
	}
	return result, nil
}

func poolTrialFinished(account db_model.BloggerPoolAccount, now time.Time) bool {
	return account.TrialEndsAt != nil && !now.Before(*account.TrialEndsAt)
}

// poolTrialStartDay is the local calendar day the trial began.
func poolTrialStartDay(account db_model.BloggerPoolAccount, location *time.Location) time.Time {
	started := account.StatusChangedAt
	if account.TrialStartedAt != nil {
		started = *account.TrialStartedAt
	}
	local := started.In(location)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

func maxTime(left time.Time, right time.Time) time.Time {
	if left.After(right) {
		return left
	}
	return right
}

// finishTrial promotes or drops a trial account whose trial ended.
func (s *BloggerPoolService) finishTrial(ctx context.Context, cfg *config.Config, account db_model.BloggerPoolAccount, verdict poolRuleHit, evaluationID int64) (PoolRunDecision, error) {
	source, _ := poolSourceByType(account.SourceType)
	decision := PoolRunDecision{Source: source.key, UserID: poolUserIDText(account.UserID), ScreenName: account.ScreenName, Rule: verdict.Rule, Reason: verdict.Reason}
	now := s.now().UTC()
	set := map[string]any{"last_evaluation_id": evaluationID}
	if verdict.Action == poolHitPromote {
		decision.Action = domain.BloggerPoolActionPromote
		set["promoted_at"], set["push_eligible_from"] = now, now
		_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionPromote, to: domain.BloggerPoolStatusActive, rule: verdict.Rule,
			reason: verdict.Reason, by: poolDecidedBySystem, evaluationID: &evaluationID, set: set})
		return decision, err
	}
	decision.Action = domain.BloggerPoolActionDrop
	if deskErr := s.pauseOnDesk(ctx, cfg, account); deskErr != nil {
		decision.Error = deskErr.Error()
		_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionDrop, rule: verdict.Rule,
			reason: "试用未达标但订阅台暂停失败，下次再试：" + verdict.Reason, by: poolDecidedBySystem, evaluationID: &evaluationID, deskErr: deskErr.Error(), set: set})
		return decision, err
	}
	_, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionDrop, to: domain.BloggerPoolStatusDropped, rule: verdict.Rule,
		reason: verdict.Reason, by: poolDecidedBySystem, evaluationID: &evaluationID, set: set})
	return decision, err
}

// RunReview evaluates every active account over the look-back and keeps one
// open proposal per account for an operator: proposals that no longer apply
// are withdrawn, dismissed ones stay quiet until snoozed_until. NOTE findings
// only tag the account.
func (s *BloggerPoolService) RunReview(ctx context.Context) (*PoolReviewResult, error) {
	cfg, err := s.enabledConfig()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result := &PoolReviewResult{Open: map[string]int{}, BelowTarget: []PoolTargetGap{}}
	if result.Sync, err = s.syncLocked(ctx, cfg); err != nil {
		return nil, err
	}
	actives, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusActive))
	if err != nil {
		return nil, fmt.Errorf("list active pool accounts: %w", err)
	}
	if result.BelowTarget, err = s.targetGaps(ctx, cfg); err != nil {
		return nil, err
	}
	reference, err := s.reference(ctx, cfg, actives, nil)
	if err != nil {
		return nil, err
	}
	result.PoolMedian = reference.median
	now := s.now().UTC()
	lookback := cfg.BloggerPool.Review.LookbackDays
	evaluations := make([]db_model.BloggerPoolEvaluation, 0, len(actives))
	findings := make([][]poolRuleHit, 0, len(actives))
	for _, account := range actives {
		evidence := reference.evidence(account, lookback)
		hits := reviewFindings(cfg.BloggerPool, evidence)
		outcome := poolOutcomeKeep
		if proposal, ok := proposalOf(hits); ok {
			outcome = "PROPOSE_" + proposal.Action
			if account.SnoozedUntil != nil && now.Before(*account.SnoozedUntil) {
				outcome = poolOutcomeSnoozed
			}
		} else if noteOf(hits) != "" {
			outcome = poolOutcomeNote
		}
		evaluations = append(evaluations, poolEvaluation(account, domain.BloggerPoolEvaluationReview, reference.from, reference.today, evidence, outcome, hits, cfg.Meta.ConfigVersion, now))
		findings = append(findings, hits)
	}
	if err := dal.BloggerPoolEvaluations.CreateBatch(ctx, s.db, evaluations); err != nil {
		return nil, fmt.Errorf("store review evaluations: %w", err)
	}
	result.Evaluated = len(evaluations)
	for index, account := range actives {
		evaluationID := evaluations[index].ID
		hits := findings[index]
		set := map[string]any{"last_evaluation_id": evaluationID, "note_rule": noteOf(hits), "updated_at": now}
		if set["note_rule"] != "" {
			result.Notes++
		}
		proposal, proposed := proposalOf(hits)
		snoozed := account.SnoozedUntil != nil && now.Before(*account.SnoozedUntil)
		switch {
		case proposed && !snoozed && account.ProposalAction == proposal.Action && account.ProposalRule == proposal.Rule:
			set["proposal_reason"], set["proposal_evaluation_id"] = truncateRunes(proposal.Reason, maxPoolReasonRunes), evaluationID
		case proposed && !snoozed:
			set["proposal_action"], set["proposal_rule"] = proposal.Action, proposal.Rule
			set["proposal_reason"], set["proposal_evaluation_id"], set["proposed_at"] = truncateRunes(proposal.Reason, maxPoolReasonRunes), evaluationID, now
			if _, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionPropose, rule: proposal.Rule, reason: proposal.Reason,
				by: poolDecidedBySystem, evaluationID: &evaluationID, set: set}); err != nil {
				return nil, err
			}
			result.NewProposals++
			result.Open[proposal.Rule]++
			continue
		case account.ProposalAction != "":
			if _, err := s.apply(ctx, account, poolChange{action: domain.BloggerPoolActionDismiss, rule: poolRuleResolved,
				reason: "复审不再触发：" + account.ProposalReason, by: poolDecidedBySystem, evaluationID: &evaluationID, set: clearProposal(set)}); err != nil {
				return nil, err
			}
			result.Resolved++
			continue
		}
		if proposed && !snoozed {
			result.Open[proposal.Rule]++
		}
		if err := dal.BloggerPoolAccounts.UpdateByID(ctx, s.db, account.ID, set); err != nil {
			return nil, fmt.Errorf("update reviewed pool account %d: %w", account.ID, err)
		}
	}
	return result, nil
}

// targetGaps lists the desks whose pool (active, trial and verifying
// accounts) fell below target by more than the tolerance.
func (s *BloggerPoolService) targetGaps(ctx context.Context, cfg *config.Config) ([]PoolTargetGap, error) {
	counts, err := dal.BloggerPoolAccounts.StatusCounts(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("count pool accounts: %w", err)
	}
	current := map[uint16]int{}
	for _, row := range counts {
		if domain.BloggerPoolStatus(row.Status).Subscribed() {
			current[row.SourceType] += row.Count
		}
	}
	gaps := []PoolTargetGap{}
	for _, source := range poolSources() {
		target := cfg.BloggerPool.TargetEnabled[source.key]
		have := current[uint16(source.sourceType)]
		if target > 0 && float64(have) < float64(target)*(1-cfg.BloggerPool.TargetTolerance) {
			gaps = append(gaps, PoolTargetGap{Source: source.key, Label: source.label, Current: have, Target: target})
		}
	}
	return gaps, nil
}

// pauseOnDesk pauses the account's desk subscription and ACKs its posts
// still waiting for FinanceSys, so nothing more of it is analysed.
func (s *BloggerPoolService) pauseOnDesk(ctx context.Context, cfg *config.Config, account db_model.BloggerPoolAccount) error {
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
	if subscriptionID > 0 {
		if _, err := desk.SetSubscriptionEnabled(ctx, subscriptionID, false); err != nil && !deskNotFound(err) {
			return err
		}
	}
	if _, err := ackPendingPostsOf(ctx, desk, map[int64]struct{}{account.UserID: {}}, poolAckedBy); err != nil {
		return fmt.Errorf("paused, but acknowledging pending posts failed: %w", err)
	}
	return nil
}

// deskSubscriptionID is the account's subscription on the desk, 0 when the
// desk has none.
func (s *BloggerPoolService) deskSubscriptionID(ctx context.Context, desk poolDesk, account db_model.BloggerPoolAccount) (int64, error) {
	subscriptions, err := desk.Subscriptions(ctx)
	if err != nil {
		return 0, err
	}
	for _, subscription := range subscriptions {
		if subscription.UserID == account.UserID {
			return subscription.ID, nil
		}
	}
	return 0, nil
}

// pendingDesk is the part of a desk that reads and ACKs the pending queue.
type pendingDesk interface {
	Pending(ctx context.Context, afterID int64, limit int) (wiredesk.Page, error)
	Ack(ctx context.Context, ids []int64, by string) (wiredesk.AckResult, error)
}

// ackPendingPostsOf ACKs the posts of the authors still waiting for
// FinanceSys and returns how many the desk ACKed.
func ackPendingPostsOf(ctx context.Context, desk pendingDesk, authors map[int64]struct{}, by string) (int, error) {
	var ids []int64
	for afterID := int64(0); ; {
		page, err := desk.Pending(ctx, afterID, pendingScanPageSize)
		if err != nil {
			return 0, err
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
	if len(ids) == 0 {
		return 0, nil
	}
	acked, err := desk.Ack(ctx, ids, by)
	if err != nil {
		return 0, err
	}
	return len(acked.Acked), nil
}
