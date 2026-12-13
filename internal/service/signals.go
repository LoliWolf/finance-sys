package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/stats"

	"gorm.io/gorm"
)

// Signal backtest groups, in report order.
const (
	SignalGroupActualConsensus  = "actual_consensus"
	SignalGroupActualTopBlogger = "actual_top_blogger"
	SignalGroupReplayConsensus  = "replay_consensus"
	SignalGroupReplayTopBlogger = "replay_top_blogger"
	SignalGroupPool             = "pool"
	// The candidate rule's groups filter the replayed digests and the pool.
	SignalGroupRuleConsensus  = "rule_consensus"
	SignalGroupRuleTopBlogger = "rule_top_blogger"
	SignalGroupRulePool       = "rule_pool"

	maxSignalBacktestDays = 120
	// signalFirstMentionDays is the span before the consensus look-back in
	// which nobody may have recommended a symbol for it to be a first mention.
	signalFirstMentionDays = 30
	// The feature report covers 60 days by default and at most 180.
	defaultSignalFeatureDays = 60
	maxSignalFeatureDays     = 180
)

var signalBacktestWindows = []int{1, 3, 5, 10}

// ErrInvalidSignalRequest marks a backtest request the caller can fix.
var ErrInvalidSignalRequest = errors.New("invalid signal request")

type signalStats interface {
	LoadSignalHistory(ctx context.Context, from time.Time, to time.Time, windowDays int) (*stats.SignalHistory, error)
	SignalOutcomes(ctx context.Context, positions []stats.SignalPosition, groups []stats.SignalGroup, windows []int, holdDays int, benchmark string) (*stats.SignalOutcomeReport, error)
	FilterSignalPositions(ctx context.Context, history *stats.SignalHistory, positions []stats.SignalPosition, rule stats.SignalRule, lookbackDays int, firstMentionDays int) ([]stats.SignalPosition, error)
	SignalFeatures(ctx context.Context, filter stats.SignalFeatureFilter) (*stats.SignalFeatureReport, error)
}

// SignalService backs the signal page: today's digests and how pushed and
// replayed digests performed.
type SignalService struct {
	db            *gorm.DB
	runtime       *config.Runtime
	stats         signalStats
	notifications *NotificationService
	now           func() time.Time
}

func NewSignalService(db *gorm.DB, runtime *config.Runtime, statsService signalStats, notifications *NotificationService) *SignalService {
	return &SignalService{db: db, runtime: runtime, stats: statsService, notifications: notifications, now: time.Now}
}

// SignalBacktestRequest overrides the digest rules for the replay; zero
// values keep the configured rules. An active Rule adds groups that keep
// only the replayed and pool signals it passes.
type SignalBacktestRequest struct {
	DateFrom            *time.Time
	DateTo              *time.Time
	HoldDays            int
	Benchmark           string
	TopN                int
	RankingLookbackDays int
	MinBloggers         int
	Rule                stats.SignalRule
}

type SignalBacktestParams struct {
	DateFrom                   string `json:"date_from"`
	DateTo                     string `json:"date_to"`
	HoldDays                   int    `json:"hold_days"`
	TopN                       int    `json:"top_n"`
	RankingLookbackDays        int    `json:"ranking_lookback_days"`
	RankingWindowDays          int    `json:"ranking_window_days"`
	MinArticleCount            int    `json:"min_article_count"`
	RecommendationLookbackDays int    `json:"recommendation_lookback_days"`
	MinBloggers                int    `json:"min_bloggers"`
	ConsensusLookbackDays      int    `json:"consensus_lookback_days"`
	CooldownDays               int    `json:"cooldown_days"`
	ConsensusTime              string `json:"consensus_time"`
	TopBloggerTime             string `json:"top_blogger_time"`
	FirstMentionDays           int    `json:"first_mention_days"`
	// Rule echoes the candidate rule; nil when none was set.
	Rule *stats.SignalRule `json:"rule,omitempty"`
}

type SignalBacktestResponse struct {
	Params SignalBacktestParams `json:"params"`
	*stats.SignalOutcomeReport
}

// Backtest compares, over one range of days, what the digests actually
// pushed, what the current rules would have pushed from the data available
// at push time (a replay), and every symbol newly recommended over the same
// lookback (the pool the digests choose from). A candidate rule adds the
// replayed digests and the pool cut to the signals it passes, judged on the
// same point-in-time data.
func (s *SignalService) Backtest(ctx context.Context, request SignalBacktestRequest) (*SignalBacktestResponse, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load signal timezone %q: %w", cfg.Meta.Timezone, err)
	}
	today := calendarDate(s.now().In(location))
	to, from := today, today.AddDate(0, 0, -29)
	if request.DateTo != nil {
		to = calendarDate(*request.DateTo)
	}
	if request.DateFrom != nil {
		from = calendarDate(*request.DateFrom)
	} else if request.DateTo != nil {
		from = to.AddDate(0, 0, -29)
	}
	if to.After(today) {
		to = today
	}
	replay := *cfg
	top, consensus := &replay.Notifications.TopBloggers, &replay.Notifications.Consensus
	top.Enabled, consensus.Enabled = true, true
	for _, override := range []struct {
		name     string
		value    int
		min, max int
		target   *int
	}{
		{"top_n", request.TopN, 1, 50, &top.TopN},
		{"ranking_lookback_days", request.RankingLookbackDays, 1, 180, &top.RankingLookbackDays},
		{"min_bloggers", request.MinBloggers, 2, 100, &consensus.MinBloggers},
	} {
		if override.value == 0 {
			continue
		}
		if override.value < override.min || override.value > override.max {
			return nil, fmt.Errorf("%w: %s must be between %d and %d", ErrInvalidSignalRequest, override.name, override.min, override.max)
		}
		*override.target = override.value
	}
	hold := request.HoldDays
	if hold == 0 {
		hold = 5
	}
	switch {
	case from.After(to):
		return nil, fmt.Errorf("%w: date_from must not be after date_to", ErrInvalidSignalRequest)
	case int(to.Sub(from).Hours()/24) >= maxSignalBacktestDays:
		return nil, fmt.Errorf("%w: at most %d days per backtest", ErrInvalidSignalRequest, maxSignalBacktestDays)
	case hold < 1 || hold > 20:
		return nil, fmt.Errorf("%w: hold_days must be between 1 and 20", ErrInvalidSignalRequest)
	}
	if err := request.Rule.Validate(); err != nil {
		return nil, err
	}

	positions, err := s.actualPositions(ctx, from, to, location)
	if err != nil {
		return nil, err
	}
	warmUp := max(consensus.CooldownDays, top.RecommendationLookbackDays)
	lookback := max(top.RankingLookbackDays, top.RecommendationLookbackDays, consensus.LookbackDays)
	historyFrom := from.AddDate(0, 0, -(warmUp + lookback))
	if request.Rule.FirstMentionOnly {
		historyFrom = minDate(historyFrom, from.AddDate(0, 0, -(consensus.LookbackDays+signalFirstMentionDays)))
	}
	history, err := s.stats.LoadSignalHistory(ctx, historyFrom, to, top.WindowDays)
	if err != nil {
		return nil, err
	}
	replayed, err := s.replayPositions(ctx, &replay, history, from, to, location)
	if err != nil {
		return nil, err
	}
	positions = append(positions, replayed...)
	groups := []stats.SignalGroup{
		{Key: SignalGroupActualConsensus, Label: "实际推送 · 多人共识"},
		{Key: SignalGroupActualTopBlogger, Label: "实际推送 · 高胜率博主"},
		{Key: SignalGroupReplayConsensus, Label: "规则回放 · 多人共识"},
		{Key: SignalGroupReplayTopBlogger, Label: "规则回放 · 高胜率博主"},
		{Key: SignalGroupPool, Label: "同期全部新推荐"},
	}
	var rule *stats.SignalRule
	if request.Rule.Active() {
		ruled, err := s.ruledPositions(ctx, history, replayed, request.Rule, consensus.LookbackDays)
		if err != nil {
			return nil, err
		}
		positions = append(positions, ruled...)
		groups = append(groups,
			stats.SignalGroup{Key: SignalGroupRuleConsensus, Label: "候选规则 · 多人共识"},
			stats.SignalGroup{Key: SignalGroupRuleTopBlogger, Label: "候选规则 · 高胜率博主"},
			stats.SignalGroup{Key: SignalGroupRulePool, Label: "候选规则 · 全部新推荐"},
		)
		rule = &request.Rule
	}
	report, err := s.stats.SignalOutcomes(ctx, positions, groups, signalBacktestWindows, hold, request.Benchmark)
	if err != nil {
		return nil, err
	}
	schedule := replay.Scheduler
	return &SignalBacktestResponse{
		Params: SignalBacktestParams{
			DateFrom: from.Format(time.DateOnly), DateTo: to.Format(time.DateOnly), HoldDays: hold,
			TopN: top.TopN, RankingLookbackDays: top.RankingLookbackDays, RankingWindowDays: top.WindowDays, MinArticleCount: top.MinArticleCount,
			RecommendationLookbackDays: top.RecommendationLookbackDays, MinBloggers: consensus.MinBloggers,
			ConsensusLookbackDays: consensus.LookbackDays, CooldownDays: consensus.CooldownDays,
			ConsensusTime:    fmt.Sprintf("%02d:%02d", schedule.ConsensusNotification.Hour, schedule.ConsensusNotification.Minute),
			TopBloggerTime:   fmt.Sprintf("%02d:%02d", schedule.TopBloggerNotification.Hour, schedule.TopBloggerNotification.Minute),
			FirstMentionDays: signalFirstMentionDays, Rule: rule,
		},
		SignalOutcomeReport: report,
	}, nil
}

// ruledPositions keeps the replayed digests' and the pool's positions the
// rule passes, moved to the rule's groups.
func (s *SignalService) ruledPositions(ctx context.Context, history *stats.SignalHistory, replayed []stats.SignalPosition, rule stats.SignalRule, lookbackDays int) ([]stats.SignalPosition, error) {
	kept, err := s.stats.FilterSignalPositions(ctx, history, replayed, rule, lookbackDays, signalFirstMentionDays)
	if err != nil {
		return nil, err
	}
	groups := map[string]string{
		SignalGroupReplayConsensus:  SignalGroupRuleConsensus,
		SignalGroupReplayTopBlogger: SignalGroupRuleTopBlogger,
		SignalGroupPool:             SignalGroupRulePool,
	}
	ruled := make([]stats.SignalPosition, 0, len(kept))
	for _, position := range kept {
		group, ok := groups[position.Group]
		if !ok {
			return nil, fmt.Errorf("signal rule kept a position of unexpected group %q", position.Group)
		}
		position.Group = group
		ruled = append(ruled, position)
	}
	return ruled, nil
}

func minDate(left time.Time, right time.Time) time.Time {
	if right.Before(left) {
		return right
	}
	return left
}

// SignalFeatureRequest picks the recommendations the feature report buckets;
// zero values take the defaults: the last 60 days, the 5-day window and A
// shares.
type SignalFeatureRequest struct {
	DateFrom   *time.Time
	DateTo     *time.Time
	WindowDays int
	AssetType  string
}

// Features buckets recent signals by what was known before they could be
// bought and shows which buckets beat every signal of the same days. The
// consensus look-back and blogger ranking follow the digests' configuration.
func (s *SignalService) Features(ctx context.Context, request SignalFeatureRequest) (*stats.SignalFeatureReport, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load signal timezone %q: %w", cfg.Meta.Timezone, err)
	}
	today := calendarDate(s.now().In(location))
	to := today
	if request.DateTo != nil {
		to = calendarDate(*request.DateTo)
	}
	if to.After(today) {
		to = today
	}
	from := to.AddDate(0, 0, -(defaultSignalFeatureDays - 1))
	if request.DateFrom != nil {
		from = calendarDate(*request.DateFrom)
	}
	window := request.WindowDays
	if window == 0 {
		window = 5
	}
	assetType := strings.ToUpper(strings.TrimSpace(request.AssetType))
	if assetType == "" {
		assetType = "A_SHARE"
	}
	switch {
	case from.After(to):
		return nil, fmt.Errorf("%w: date_from must not be after date_to", ErrInvalidSignalRequest)
	case int(to.Sub(from).Hours()/24) >= maxSignalFeatureDays:
		return nil, fmt.Errorf("%w: at most %d days per feature report", ErrInvalidSignalRequest, maxSignalFeatureDays)
	case !containsInt(signalBacktestWindows, window):
		return nil, fmt.Errorf("%w: window_days must be one of %v", ErrInvalidSignalRequest, signalBacktestWindows)
	}
	consensus, top := cfg.Notifications.Consensus, cfg.Notifications.TopBloggers
	if consensus.LookbackDays < 1 || top.WindowDays < 1 || top.RankingLookbackDays < 1 {
		return nil, fmt.Errorf("notifications.consensus.lookback_days and notifications.top_bloggers window and ranking look-back must be configured for signal features")
	}
	return s.stats.SignalFeatures(ctx, stats.SignalFeatureFilter{
		DateFrom: from, DateTo: to, WindowDays: window, AssetType: assetType,
		ConsensusLookbackDays: consensus.LookbackDays, FirstMentionDays: signalFirstMentionDays,
		RankingWindowDays: top.WindowDays, RankingLookbackDays: top.RankingLookbackDays,
	})
}

func containsInt(values []int, target int) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// actualPositions reads the delivery ledger: each kind's distinct symbols of
// one day, bought after the message went out.
func (s *SignalService) actualPositions(ctx context.Context, from time.Time, to time.Time, location *time.Location) ([]stats.SignalPosition, error) {
	start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, location)
	end := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, location).AddDate(0, 0, 1)
	var deliveries []db_model.NotificationDelivery
	err := s.db.WithContext(ctx).
		Where("created_at >= ? AND created_at < ?", start.UTC(), end.UTC()).
		Order("created_at ASC, id ASC").
		Find(&deliveries).Error
	if err != nil {
		return nil, fmt.Errorf("list notification deliveries: %w", err)
	}
	codes := make([]string, 0, len(deliveries))
	for _, delivery := range deliveries {
		codes = append(codes, strings.ToUpper(delivery.Symbol))
	}
	names, err := s.securityNames(ctx, codes)
	if err != nil {
		return nil, err
	}
	positions := make([]stats.SignalPosition, 0, len(deliveries))
	seen := map[string]struct{}{}
	for _, delivery := range deliveries {
		group := SignalGroupActualConsensus
		if delivery.Kind == NotificationKindTopBlogger {
			group = SignalGroupActualTopBlogger
		}
		sentAt := delivery.CreatedAt.In(location)
		day := calendarDate(sentAt)
		code := strings.ToUpper(delivery.Symbol)
		key := group + "|" + day.Format(time.DateOnly) + "|" + code
		if _, duplicated := seen[key]; duplicated {
			continue
		}
		seen[key] = struct{}{}
		positions = append(positions, stats.SignalPosition{Group: group, Day: day, SentAt: sentAt, TSCode: code, Name: names[code], Detail: true})
	}
	return positions, nil
}

func (s *SignalService) securityNames(ctx context.Context, codes []string) (map[string]string, error) {
	unique := map[string]struct{}{}
	list := make([]string, 0, len(codes))
	for _, code := range codes {
		if _, seen := unique[code]; !seen {
			unique[code] = struct{}{}
			list = append(list, code)
		}
	}
	securities, err := dal.SecurityMasters.QueryByTSCodes(ctx, s.db, list)
	if err != nil {
		return nil, fmt.Errorf("load signal security names: %w", err)
	}
	names := make(map[string]string, len(securities))
	for _, security := range securities {
		names[strings.ToUpper(security.TSCode)] = security.Name
	}
	return names, nil
}

// replayPositions runs the production digest code day by day on the data as
// it stood at each push time, with its own delivery ledger. A warm-up before
// the range fills the cooldown and dedupe memory as a live run would have, so
// the history must start the warm-up plus the digests' look-backs before it.
func (s *SignalService) replayPositions(ctx context.Context, cfg *config.Config, history *stats.SignalHistory, from time.Time, to time.Time, location *time.Location) ([]stats.SignalPosition, error) {
	top, consensus := cfg.Notifications.TopBloggers, cfg.Notifications.Consensus
	warmUp := max(consensus.CooldownDays, top.RecommendationLookbackDays)
	ledger := &memoryDeliveryLedger{deliveries: map[string]map[string]time.Time{}}
	replica := &NotificationService{db: s.db, ledger: ledger}
	schedule := cfg.Scheduler
	var positions []stats.SignalPosition
	for day := from.AddDate(0, 0, -warmUp); !day.After(to); day = day.AddDate(0, 0, 1) {
		record := !day.Before(from)
		for _, digest := range []struct {
			kind  string
			group string
			at    config.DailyTaskScheduleConfig
			run   func(context.Context, *config.Config, time.Time) (*NotificationResult, error)
		}{
			{NotificationKindConsensus, SignalGroupReplayConsensus, schedule.ConsensusNotification, replica.consensusDigest},
			{NotificationKindTopBlogger, SignalGroupReplayTopBlogger, schedule.TopBloggerNotification, replica.topBloggerDigest},
		} {
			sentAt := time.Date(day.Year(), day.Month(), day.Day(), digest.at.Hour, digest.at.Minute, 0, 0, location)
			replica.stats = history.AsOf(sentAt)
			result, err := digest.run(ctx, cfg, sentAt)
			if err != nil {
				return nil, fmt.Errorf("replay %s digest of %s: %w", digest.kind, day.Format(time.DateOnly), err)
			}
			seen := map[string]struct{}{}
			for _, item := range result.Items {
				keys := make([]string, 0, len(item.deliveries))
				for _, delivery := range item.deliveries {
					keys = append(keys, delivery.itemKey)
				}
				ledger.record(digest.kind, keys, sentAt)
				code := strings.ToUpper(item.Symbol)
				if _, duplicated := seen[code]; duplicated || !record {
					continue
				}
				seen[code] = struct{}{}
				positions = append(positions, stats.SignalPosition{Group: digest.group, Day: day, SentAt: sentAt, TSCode: code, Name: item.SecurityName, Detail: true})
			}
		}
		if !record {
			continue
		}
		poolAt := time.Date(day.Year(), day.Month(), day.Day(), schedule.ConsensusNotification.Hour, schedule.ConsensusNotification.Minute, 0, 0, location)
		for _, code := range history.AsOf(poolAt).RecommendedSymbols(day.AddDate(0, 0, -(consensus.LookbackDays-1)), day) {
			positions = append(positions, stats.SignalPosition{Group: SignalGroupPool, Day: day, SentAt: poolAt, TSCode: code})
		}
	}
	return positions, nil
}

// memoryDeliveryLedger is the replay's delivery ledger: latest send time per
// kind and item key.
type memoryDeliveryLedger struct {
	deliveries map[string]map[string]time.Time
}

func (l *memoryDeliveryLedger) DeliveredSince(_ context.Context, kind string, itemKeys []string, since time.Time) (map[string]struct{}, error) {
	result := map[string]struct{}{}
	for _, key := range itemKeys {
		if at, ok := l.deliveries[kind][key]; ok && !at.Before(since) {
			result[key] = struct{}{}
		}
	}
	return result, nil
}

func (l *memoryDeliveryLedger) record(kind string, itemKeys []string, at time.Time) {
	if l.deliveries[kind] == nil {
		l.deliveries[kind] = map[string]time.Time{}
	}
	for _, key := range itemKeys {
		l.deliveries[kind][key] = at
	}
}

// Statuses of one digest on the signal page.
const (
	SignalTodaySent       = "SENT"
	SignalTodayNothingNew = "NOTHING_NEW"
	SignalTodaySkipped    = "SKIPPED"
	SignalTodayWaiting    = "WAITING"
	SignalTodayPreview    = "PREVIEW"
	SignalTodayFailed     = "FAILED"
	SignalTodayDisabled   = "DISABLED"
)

type SignalTodayEntry struct {
	Kind          string              `json:"kind"`
	Label         string              `json:"label"`
	Status        string              `json:"status"`
	ScheduledTime string              `json:"scheduled_time"`
	RunID         int64               `json:"run_id,omitempty"`
	FinishedAt    *time.Time          `json:"finished_at,omitempty"`
	Error         string              `json:"error,omitempty"`
	Result        *NotificationResult `json:"result,omitempty"`
}

type SignalToday struct {
	Date              string             `json:"date"`
	GeneratedAt       time.Time          `json:"generated_at"`
	IngestionDeadline string             `json:"ingestion_deadline,omitempty"`
	Entries           []SignalTodayEntry `json:"entries"`
}

// Today shows each digest as pushed today, or what it would push now: a
// preview before its run, while it waits for document ingestion, or after a
// failure.
func (s *SignalService) Today(ctx context.Context) (*SignalToday, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load signal timezone %q: %w", cfg.Meta.Timezone, err)
	}
	now := s.now().In(location)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	today := dayStart.Format(time.DateOnly)
	result := &SignalToday{Date: today, GeneratedAt: now, Entries: []SignalTodayEntry{}}
	if deadline := cfg.Scheduler.NotificationIngestionDeadline; deadline.Enabled {
		result.IngestionDeadline = fmt.Sprintf("%02d:%02d", deadline.Hour, deadline.Minute)
	}
	runs, err := dal.ScheduledTaskRuns.ListScheduledSince(ctx, s.db, dayStart.UTC(), 50,
		domain.ScheduledTaskTypeConsensusNotification, domain.ScheduledTaskTypeTopBloggerNotification)
	if err != nil {
		return nil, fmt.Errorf("list today's digest runs: %w", err)
	}
	for _, digest := range []struct {
		kind     string
		label    string
		taskType domain.ScheduledTaskType
		schedule config.DailyTaskScheduleConfig
	}{
		{NotificationKindConsensus, "多人共识", domain.ScheduledTaskTypeConsensusNotification, cfg.Scheduler.ConsensusNotification},
		{NotificationKindTopBlogger, "高胜率博主", domain.ScheduledTaskTypeTopBloggerNotification, cfg.Scheduler.TopBloggerNotification},
	} {
		entry := SignalTodayEntry{Kind: digest.kind, Label: digest.label, ScheduledTime: fmt.Sprintf("%02d:%02d", digest.schedule.Hour, digest.schedule.Minute)}
		run := todaysDigestRun(runs, digest.taskType, today)
		switch {
		case run == nil:
			entry.Status = SignalTodayPreview
			if !digest.schedule.Enabled {
				entry.Status = SignalTodayDisabled
			} else if !now.Before(time.Date(now.Year(), now.Month(), now.Day(), digest.schedule.Hour, digest.schedule.Minute, 0, 0, location)) {
				// Past its time without a run: the scheduler is holding it for ingestion.
				entry.Status = SignalTodayWaiting
			}
		case run.Status == ScheduledTaskStatusSucceeded:
			entry.RunID, entry.FinishedAt = run.ID, run.FinishedAt
			var output NotificationResult
			if err := json.Unmarshal(run.OutputJSON, &output); err != nil {
				return nil, fmt.Errorf("decode digest run %d output: %w", run.ID, err)
			}
			entry.Result = &output
			switch {
			case output.Sent:
				entry.Status = SignalTodaySent
			case output.SkipReason == "NOTHING_NEW":
				entry.Status = SignalTodayNothingNew
			default:
				entry.Status = SignalTodaySkipped
			}
		case run.Status == ScheduledTaskStatusFailed:
			entry.Status, entry.RunID, entry.FinishedAt, entry.Error = SignalTodayFailed, run.ID, run.FinishedAt, run.ErrorMessage
		default:
			entry.Status, entry.RunID = SignalTodayWaiting, run.ID
		}
		if entry.Result == nil && entry.Status != SignalTodayDisabled {
			preview, err := s.notifications.Run(ctx, digest.kind, true)
			if err != nil {
				entry.Error = strings.TrimSpace(strings.Join([]string{entry.Error, "预览失败：" + err.Error()}, "\n"))
			} else {
				entry.Result = preview
			}
		}
		result.Entries = append(result.Entries, entry)
	}
	return result, nil
}

// todaysDigestRun picks the run that sent today's message, else the latest
// run of the day; runs arrive newest first.
func todaysDigestRun(runs []db_model.ScheduledTaskRun, taskType domain.ScheduledTaskType, today string) *db_model.ScheduledTaskRun {
	var latest *db_model.ScheduledTaskRun
	candidates := make([]*db_model.ScheduledTaskRun, 0, len(runs))
	for index := range runs {
		run := &runs[index]
		if domain.ScheduledTaskType(run.TaskType) != taskType || (run.TaskKey != today && !strings.HasPrefix(run.TaskKey, "manual-")) {
			continue
		}
		candidates = append(candidates, run)
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].ID > candidates[j].ID })
	for _, run := range candidates {
		if latest == nil {
			latest = run
		}
		if run.Status != ScheduledTaskStatusSucceeded {
			continue
		}
		var output struct {
			Sent bool `json:"sent"`
		}
		if json.Unmarshal(run.OutputJSON, &output) == nil && output.Sent {
			return run
		}
	}
	return latest
}
