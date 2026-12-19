package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"
)

const (
	poolOverviewDecisions  = 100
	poolOverviewRecentDays = 30
	poolOverviewRecentMax  = 300
	poolOverviewRuns       = 20
	poolDetailEvaluations  = 30
	poolDetailDecisions    = 50
)

// poolTaskTypes are the pool's scheduled task types by run kind.
var poolTaskTypes = map[string]domain.ScheduledTaskType{
	"discovery": domain.ScheduledTaskTypeBloggerPoolDiscovery,
	"admission": domain.ScheduledTaskTypeBloggerPoolAdmission,
	"trial":     domain.ScheduledTaskTypeBloggerPoolTrial,
	"review":    domain.ScheduledTaskTypeBloggerPoolReview,
	"polling":   domain.ScheduledTaskTypeBloggerPoolPolling,
}

func poolRunKind(taskType domain.ScheduledTaskType) string {
	for kind, candidate := range poolTaskTypes {
		if candidate == taskType {
			return kind
		}
	}
	return ""
}

type PoolEvaluationView struct {
	ID                int64           `json:"id"`
	Kind              string          `json:"kind"`
	WindowFrom        string          `json:"window_from"`
	WindowTo          string          `json:"window_to"`
	Docs              int             `json:"docs"`
	AnalyzedDocs      int             `json:"analyzed_docs"`
	RecommendedDocs   int             `json:"recommended_docs"`
	EventCount        int             `json:"event_count"`
	LabelledEvents    int             `json:"labelled_events"`
	ReportEvents      int             `json:"report_events"`
	EvaluatedArticles int             `json:"evaluated_articles"`
	ArticleWins       int             `json:"article_wins"`
	WinRate           *float64        `json:"win_rate"`
	WinRateLower      *float64        `json:"win_rate_lower"`
	WinRateUpper      *float64        `json:"win_rate_upper"`
	PoolMedian        *float64        `json:"pool_median"`
	AvgExcess         *float64        `json:"avg_excess"`
	ReportShare       *float64        `json:"report_share"`
	LastArticleDate   string          `json:"last_article_date,omitempty"`
	Outcome           string          `json:"outcome"`
	Rules             json.RawMessage `json:"rules"`
	CreatedAt         time.Time       `json:"created_at"`
}

type PoolSampleView struct {
	ID            int64              `json:"id"`
	DeskArticleID int64              `json:"desk_article_id"`
	StatusID      int64              `json:"status_id"`
	Title         string             `json:"title"`
	URL           string             `json:"url,omitempty"`
	PublishedAt   *time.Time         `json:"published_at"`
	TextChars     int                `json:"text_chars"`
	Outcome       string             `json:"outcome"`
	IntentCount   int                `json:"intent_count"`
	TargetCount   int                `json:"target_count"`
	Targets       []poolSampleTarget `json:"targets"`
	Error         string             `json:"error,omitempty"`
	Model         string             `json:"model,omitempty"`
	AgentVersion  string             `json:"agent_version,omitempty"`
	AnalyzedAt    time.Time          `json:"analyzed_at"`
}

type PoolAccountView struct {
	ID              int64               `json:"id"`
	Source          string              `json:"source"`
	SourceLabel     string              `json:"source_label"`
	UserID          string              `json:"user_id"`
	ScreenName      string              `json:"screen_name"`
	FollowersCount  *int64              `json:"followers_count"`
	Status          string              `json:"status"`
	StatusReason    string              `json:"status_reason,omitempty"`
	StatusChangedAt time.Time           `json:"status_changed_at"`
	Origin          string              `json:"origin"`
	DiscoveredVia   string              `json:"discovered_via,omitempty"`
	SubscribedAt    *time.Time          `json:"subscribed_at,omitempty"`
	CandidateAt     *time.Time          `json:"candidate_at,omitempty"`
	VerifiedAt      *time.Time          `json:"verified_at,omitempty"`
	TrialStartedAt  *time.Time          `json:"trial_started_at,omitempty"`
	TrialEndsAt     *time.Time          `json:"trial_ends_at,omitempty"`
	PromotedAt      *time.Time          `json:"promoted_at,omitempty"`
	PushEligible    bool                `json:"push_eligible"`
	RejectUntil     *time.Time          `json:"reject_until,omitempty"`
	SnoozedUntil    *time.Time          `json:"snoozed_until,omitempty"`
	ProposalAction  string              `json:"proposal_action,omitempty"`
	ProposalRule    string              `json:"proposal_rule,omitempty"`
	ProposalReason  string              `json:"proposal_reason,omitempty"`
	ProposedAt      *time.Time          `json:"proposed_at,omitempty"`
	NoteRule        string              `json:"note_rule,omitempty"`
	Evaluation      *PoolEvaluationView `json:"evaluation,omitempty"`
	Samples         []PoolSampleView    `json:"samples,omitempty"`
}

type PoolDecisionView struct {
	ID            int64     `json:"id"`
	AccountID     int64     `json:"account_id"`
	Source        string    `json:"source"`
	UserID        string    `json:"user_id"`
	ScreenName    string    `json:"screen_name"`
	AccountStatus string    `json:"account_status"`
	Action        string    `json:"action"`
	FromStatus    string    `json:"from_status"`
	ToStatus      string    `json:"to_status"`
	Rule          string    `json:"rule"`
	Reason        string    `json:"reason"`
	DecidedBy     string    `json:"decided_by"`
	DeskError     string    `json:"desk_error,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type PoolSourceView struct {
	Source string         `json:"source"`
	Label  string         `json:"label"`
	Counts map[string]int `json:"counts"`
	// InPool counts active, trial and verifying accounts.
	InPool      int  `json:"in_pool"`
	Target      int  `json:"target"`
	BelowTarget bool `json:"below_target"`
}

type PoolRunView struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	Status      string          `json:"status"`
	Manual      bool            `json:"manual"`
	ScheduledAt time.Time       `json:"scheduled_at"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
	Error       string          `json:"error,omitempty"`
	Output      json.RawMessage `json:"output,omitempty"`
}

type PoolScheduleView struct {
	Discovery config.WeeklyTaskScheduleConfig `json:"discovery"`
	Admission config.DailyTaskScheduleConfig  `json:"admission"`
	Trial     config.DailyTaskScheduleConfig  `json:"trial"`
	Review    config.WeeklyTaskScheduleConfig `json:"review"`
	Polling   config.DailyTaskScheduleConfig  `json:"polling"`
}

// PoolOverview is the pool page: the funnel per desk, the open proposals,
// trials, candidates, recent automatic outcomes and tags, the decision log
// and the pool task runs.
type PoolOverview struct {
	GeneratedAt time.Time                `json:"generated_at"`
	Enabled     bool                     `json:"enabled"`
	Settings    config.BloggerPoolConfig `json:"settings"`
	Schedule    PoolScheduleView         `json:"schedule"`
	Sources     []PoolSourceView         `json:"sources"`
	Proposals   []PoolAccountView        `json:"proposals"`
	Trials      []PoolAccountView        `json:"trials"`
	Candidates  []PoolAccountView        `json:"candidates"`
	Recent      []PoolAccountView        `json:"recent"`
	Notes       []PoolAccountView        `json:"notes"`
	Decisions   []PoolDecisionView       `json:"decisions"`
	Runs        []PoolRunView            `json:"runs"`
}

// Overview reads the pool page from the database; it does not call the desks.
func (s *BloggerPoolService) Overview(ctx context.Context) (*PoolOverview, error) {
	cfg, err := s.config()
	if err != nil {
		return nil, err
	}
	overview := &PoolOverview{
		GeneratedAt: s.now(), Enabled: cfg.BloggerPool.Enabled, Settings: cfg.BloggerPool,
		Schedule: PoolScheduleView{Discovery: cfg.Scheduler.BloggerPoolDiscovery, Admission: cfg.Scheduler.BloggerPoolAdmission,
			Trial: cfg.Scheduler.BloggerPoolTrial, Review: cfg.Scheduler.BloggerPoolReview, Polling: cfg.Scheduler.BloggerPoolPolling},
		Sources: []PoolSourceView{}, Proposals: []PoolAccountView{}, Trials: []PoolAccountView{}, Candidates: []PoolAccountView{},
		Recent: []PoolAccountView{}, Notes: []PoolAccountView{}, Decisions: []PoolDecisionView{}, Runs: []PoolRunView{},
	}
	counts, err := dal.BloggerPoolAccounts.StatusCounts(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("count pool accounts: %w", err)
	}
	for _, source := range poolSources() {
		view := PoolSourceView{Source: source.key, Label: source.label, Counts: map[string]int{}, Target: cfg.BloggerPool.TargetEnabled[source.key]}
		for _, row := range counts {
			if row.SourceType == uint16(source.sourceType) {
				view.Counts[row.Status] = row.Count
				if domain.BloggerPoolStatus(row.Status).Subscribed() {
					view.InPool += row.Count
				}
			}
		}
		view.BelowTarget = view.Target > 0 && float64(view.InPool) < float64(view.Target)*(1-cfg.BloggerPool.TargetTolerance)
		overview.Sources = append(overview.Sources, view)
	}

	proposals, err := dal.BloggerPoolAccounts.ListOpenProposals(ctx, s.db)
	if err != nil {
		return nil, err
	}
	trials, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusTrial))
	if err != nil {
		return nil, err
	}
	candidates, err := dal.BloggerPoolAccounts.ListByStatuses(ctx, s.db, string(domain.BloggerPoolStatusCandidate), string(domain.BloggerPoolStatusVerifying))
	if err != nil {
		return nil, err
	}
	recent, err := dal.BloggerPoolAccounts.ListRecentlyChanged(ctx, s.db, s.now().UTC().AddDate(0, 0, -poolOverviewRecentDays), poolOverviewRecentMax,
		string(domain.BloggerPoolStatusRejected), string(domain.BloggerPoolStatusDropped), string(domain.BloggerPoolStatusUnsubscribed),
		string(domain.BloggerPoolStatusBlacklisted), string(domain.BloggerPoolStatusActive))
	if err != nil {
		return nil, err
	}
	notes, err := dal.BloggerPoolAccounts.ListNoted(ctx, s.db)
	if err != nil {
		return nil, err
	}
	// Only real changes: accounts still in the status they were stored with
	// (the legacy import, blacklist entries seen on a desk) would flood the
	// list, and recently changed active accounts are the promoted ones.
	recentChanges := recent[:0]
	for _, account := range recent {
		if account.StatusChangedAt.Equal(account.CreatedAt) {
			continue
		}
		if account.Status != string(domain.BloggerPoolStatusActive) || account.PromotedAt != nil {
			recentChanges = append(recentChanges, account)
		}
	}
	views, err := s.accountViews(ctx, [][]db_model.BloggerPoolAccount{proposals, trials, candidates, recentChanges, notes})
	if err != nil {
		return nil, err
	}
	overview.Proposals, overview.Trials, overview.Candidates, overview.Recent, overview.Notes = views[0], views[1], views[2], views[3], views[4]
	sort.SliceStable(overview.Trials, func(i, j int) bool {
		return timeOrZero(overview.Trials[i].TrialEndsAt).Before(timeOrZero(overview.Trials[j].TrialEndsAt))
	})

	decisions, err := dal.BloggerPoolDecisions.ListRecent(ctx, s.db, poolOverviewDecisions, domain.BloggerPoolActionImport)
	if err != nil {
		return nil, err
	}
	if overview.Decisions, err = s.decisionViews(ctx, decisions); err != nil {
		return nil, err
	}
	types := make([]domain.ScheduledTaskType, 0, len(poolTaskTypes))
	for _, taskType := range poolTaskTypes {
		types = append(types, taskType)
	}
	runs, err := dal.ScheduledTaskRuns.ListScheduledSince(ctx, s.db, s.now().UTC().AddDate(0, 0, -30), poolOverviewRuns, types...)
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		view := PoolRunView{ID: run.ID, Kind: poolRunKind(domain.ScheduledTaskType(run.TaskType)), Status: run.Status, Manual: len(run.TaskKey) > 7 && run.TaskKey[:7] == "manual-",
			ScheduledAt: run.ScheduledAt, StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, Error: truncateRunes(run.ErrorMessage, 600)}
		if len(run.OutputJSON) > 0 {
			view.Output = json.RawMessage(run.OutputJSON)
		}
		overview.Runs = append(overview.Runs, view)
	}
	return overview, nil
}

func timeOrZero(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

// accountViews renders groups of accounts with their latest evaluation and,
// for accounts that went through admission, their samples.
func (s *BloggerPoolService) accountViews(ctx context.Context, groups [][]db_model.BloggerPoolAccount) ([][]PoolAccountView, error) {
	var evaluationIDs, sampleAccounts []int64
	for _, group := range groups {
		for _, account := range group {
			if id := latestEvaluationID(account); id != nil {
				evaluationIDs = append(evaluationIDs, *id)
			}
			if account.Origin != domain.BloggerPoolOriginLegacy && account.VerifiedAt != nil || account.Status == string(domain.BloggerPoolStatusVerifying) {
				sampleAccounts = append(sampleAccounts, account.ID)
			}
		}
	}
	evaluations, err := dal.BloggerPoolEvaluations.GetByIDs(ctx, s.db, uniqueIDs(evaluationIDs))
	if err != nil {
		return nil, fmt.Errorf("load pool evaluations: %w", err)
	}
	evaluationByID := make(map[int64]db_model.BloggerPoolEvaluation, len(evaluations))
	for _, evaluation := range evaluations {
		evaluationByID[evaluation.ID] = evaluation
	}
	samples, err := dal.BloggerPoolSamples.ListByAccountIDs(ctx, s.db, uniqueIDs(sampleAccounts))
	if err != nil {
		return nil, fmt.Errorf("load pool samples: %w", err)
	}
	samplesByAccount := map[int64][]PoolSampleView{}
	for _, sample := range samples {
		samplesByAccount[sample.AccountID] = append(samplesByAccount[sample.AccountID], poolSampleView(sample))
	}
	result := make([][]PoolAccountView, len(groups))
	for index, group := range groups {
		result[index] = make([]PoolAccountView, 0, len(group))
		for _, account := range group {
			view := poolAccountView(account)
			if id := latestEvaluationID(account); id != nil {
				if evaluation, ok := evaluationByID[*id]; ok {
					evaluationView := poolEvaluationView(evaluation)
					view.Evaluation = &evaluationView
				}
			}
			view.Samples = samplesByAccount[account.ID]
			result[index] = append(result[index], view)
		}
	}
	return result, nil
}

// latestEvaluationID prefers the evaluation behind an open proposal.
func latestEvaluationID(account db_model.BloggerPoolAccount) *int64 {
	if account.ProposalEvaluationID != nil {
		return account.ProposalEvaluationID
	}
	return account.LastEvaluationID
}

func poolAccountView(account db_model.BloggerPoolAccount) PoolAccountView {
	source, _ := poolSourceByType(account.SourceType)
	return PoolAccountView{
		ID: account.ID, Source: source.key, SourceLabel: source.label, UserID: poolUserIDText(account.UserID), ScreenName: account.ScreenName,
		FollowersCount: account.FollowersCount, Status: account.Status, StatusReason: account.StatusReason, StatusChangedAt: account.StatusChangedAt,
		Origin: account.Origin, DiscoveredVia: account.DiscoveredVia, SubscribedAt: account.SubscribedAt, CandidateAt: account.CandidateAt,
		VerifiedAt: account.VerifiedAt, TrialStartedAt: account.TrialStartedAt, TrialEndsAt: account.TrialEndsAt, PromotedAt: account.PromotedAt,
		PushEligible: account.PushEligibleFrom != nil, RejectUntil: account.RejectUntil, SnoozedUntil: account.SnoozedUntil,
		ProposalAction: account.ProposalAction, ProposalRule: account.ProposalRule, ProposalReason: account.ProposalReason,
		ProposedAt: account.ProposedAt, NoteRule: account.NoteRule,
	}
}

func poolEvaluationView(evaluation db_model.BloggerPoolEvaluation) PoolEvaluationView {
	view := PoolEvaluationView{
		ID: evaluation.ID, Kind: evaluation.Kind, WindowFrom: evaluation.WindowFrom.Format(time.DateOnly), WindowTo: evaluation.WindowTo.Format(time.DateOnly),
		Docs: int(evaluation.Docs), AnalyzedDocs: int(evaluation.AnalyzedDocs), RecommendedDocs: int(evaluation.RecommendedDocs),
		EventCount: int(evaluation.EventCount), LabelledEvents: int(evaluation.LabelledEvents), ReportEvents: int(evaluation.ReportEvents),
		EvaluatedArticles: int(evaluation.EvaluatedArticles), ArticleWins: int(evaluation.ArticleWins),
		WinRate: evaluation.WinRate, WinRateLower: evaluation.WinRateLower, WinRateUpper: evaluation.WinRateUpper,
		PoolMedian: evaluation.PoolMedian, AvgExcess: evaluation.AvgExcess, Outcome: evaluation.Outcome,
		Rules: json.RawMessage(evaluation.RulesJSON), CreatedAt: evaluation.CreatedAt,
	}
	view.ReportShare = stats.PoolAccountMetrics{LabelledEvents: view.LabelledEvents, ReportEvents: view.ReportEvents}.ReportShare()
	if evaluation.LastArticleDate != nil {
		view.LastArticleDate = evaluation.LastArticleDate.Format(time.DateOnly)
	}
	if len(view.Rules) == 0 {
		view.Rules = json.RawMessage("[]")
	}
	return view
}

func poolSampleView(sample db_model.BloggerPoolSample) PoolSampleView {
	view := PoolSampleView{
		ID: sample.ID, DeskArticleID: sample.DeskArticleID, StatusID: sample.StatusID, Title: sample.Title, URL: sample.URL,
		PublishedAt: sample.PublishedAt, TextChars: int(sample.TextChars), Outcome: sample.Outcome, IntentCount: int(sample.IntentCount),
		TargetCount: int(sample.TargetCount), Targets: []poolSampleTarget{}, Error: sample.ErrorMessage, Model: sample.Model,
		AgentVersion: sample.AgentVersion, AnalyzedAt: sample.AnalyzedAt,
	}
	if len(sample.TargetsJSON) > 0 {
		_ = json.Unmarshal(sample.TargetsJSON, &view.Targets)
	}
	return view
}

func (s *BloggerPoolService) decisionViews(ctx context.Context, decisions []db_model.BloggerPoolDecision) ([]PoolDecisionView, error) {
	ids := make([]int64, 0, len(decisions))
	for _, decision := range decisions {
		ids = append(ids, decision.AccountID)
	}
	accounts, err := dal.BloggerPoolAccounts.GetByIDs(ctx, s.db, uniqueIDs(ids))
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]db_model.BloggerPoolAccount, len(accounts))
	for _, account := range accounts {
		byID[account.ID] = account
	}
	views := make([]PoolDecisionView, 0, len(decisions))
	for _, decision := range decisions {
		account := byID[decision.AccountID]
		source, _ := poolSourceByType(account.SourceType)
		views = append(views, PoolDecisionView{
			ID: decision.ID, AccountID: decision.AccountID, Source: source.key, UserID: poolUserIDText(account.UserID), ScreenName: account.ScreenName,
			AccountStatus: account.Status, Action: decision.Action, FromStatus: decision.FromStatus, ToStatus: decision.ToStatus, Rule: decision.Rule,
			Reason: decision.Reason, DecidedBy: decision.DecidedBy, DeskError: decision.DeskError, CreatedAt: decision.CreatedAt,
		})
	}
	return views, nil
}

// PoolAccountDetail is one account with its evaluation history, samples and
// decisions.
type PoolAccountDetail struct {
	Account     PoolAccountView      `json:"account"`
	Evaluations []PoolEvaluationView `json:"evaluations"`
	Decisions   []PoolDecisionView   `json:"decisions"`
}

func (s *BloggerPoolService) Account(ctx context.Context, id int64) (*PoolAccountDetail, error) {
	account, err := dal.BloggerPoolAccounts.GetByID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	views, err := s.accountViews(ctx, [][]db_model.BloggerPoolAccount{{*account}})
	if err != nil {
		return nil, err
	}
	detail := &PoolAccountDetail{Account: views[0][0], Evaluations: []PoolEvaluationView{}}
	samples, err := dal.BloggerPoolSamples.ListByAccountIDs(ctx, s.db, []int64{account.ID})
	if err != nil {
		return nil, err
	}
	detail.Account.Samples = make([]PoolSampleView, 0, len(samples))
	for _, sample := range samples {
		detail.Account.Samples = append(detail.Account.Samples, poolSampleView(sample))
	}
	evaluations, err := dal.BloggerPoolEvaluations.ListByAccount(ctx, s.db, account.ID, poolDetailEvaluations)
	if err != nil {
		return nil, err
	}
	for _, evaluation := range evaluations {
		detail.Evaluations = append(detail.Evaluations, poolEvaluationView(evaluation))
	}
	decisions, err := dal.BloggerPoolDecisions.ListByAccount(ctx, s.db, account.ID, poolDetailDecisions)
	if err != nil {
		return nil, err
	}
	if detail.Decisions, err = s.decisionViews(ctx, decisions); err != nil {
		return nil, err
	}
	return detail, nil
}

// PoolTaskInput is the input of the pool's scheduled task runs.
type PoolTaskInput struct {
	Manual bool `json:"manual,omitempty"`
}

func (s *BloggerPoolService) HandleAdmissionTask(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.RunAdmission(ctx)
}

func (s *BloggerPoolService) HandleTrialTask(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.RunTrial(ctx)
}

func (s *BloggerPoolService) HandleReviewTask(ctx context.Context, _ json.RawMessage) (any, error) {
	return s.RunReview(ctx)
}

// EnqueueRun queues a run of one pool task (discovery, admission, trial,
// review or polling) now.
func (s *BloggerPoolService) EnqueueRun(ctx context.Context, kind string) (*db_model.ScheduledTaskRun, error) {
	taskType, ok := poolTaskTypes[kind]
	if !ok {
		return nil, fmt.Errorf("%w: unknown run kind %q (expected discovery, admission, trial, review or polling)", ErrInvalidPoolRequest, kind)
	}
	if _, err := s.enabledConfig(); err != nil {
		return nil, err
	}
	if s.tasks == nil {
		return nil, fmt.Errorf("scheduled task service is unavailable")
	}
	active, err := s.tasks.CountActive(ctx, taskType)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, fmt.Errorf("%w: %s", ErrTaskAlreadyActive, taskType)
	}
	now := s.now()
	_, run, err := s.tasks.Enqueue(ctx, taskType, "manual-"+now.UTC().Format("20060102T150405.000000000Z"), now, PoolTaskInput{Manual: true})
	return run, err
}
