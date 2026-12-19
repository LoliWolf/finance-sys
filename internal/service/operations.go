package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/openlist"
	"finance-sys/internal/wiredesk"

	"gorm.io/gorm"
)

const (
	operationsDefaultDays = 7
	operationsMaxDays     = 31
	operationsMaxRuns     = 600
	deskProbeTimeout      = 5 * time.Second
	deskProbeMaxAge       = 30 * time.Second
	openListProbeTimeout  = 30 * time.Second
	openListProbeMaxAge   = 10 * time.Minute
)

// operationTask describes one daily task on the operations page and in the
// alert rules.
type operationTask struct {
	taskType domain.ScheduledTaskType
	key      string
	label    string
	group    string
	schedule func(*config.Config) config.DailyTaskScheduleConfig
	// active reports whether the feature behind the task is switched on.
	active func(*config.Config) bool
	// weekday is set for weekly tasks (1 = Monday); schedule then gives the
	// time of that day.
	weekday func(*config.Config) int
}

// scheduledOn is the task's schedule for the day of now: weekly tasks are
// not scheduled on their other days.
func (t operationTask) scheduledOn(cfg *config.Config, now time.Time) config.DailyTaskScheduleConfig {
	schedule := t.schedule(cfg)
	if t.weekday != nil && isoWeekday(now) != t.weekday(cfg) {
		schedule.Enabled = false
	}
	return schedule
}

// isoWeekday numbers Monday 1 to Sunday 7.
func isoWeekday(at time.Time) int {
	if at.Weekday() == time.Sunday {
		return 7
	}
	return int(at.Weekday())
}

func weeklyAsDaily(schedule config.WeeklyTaskScheduleConfig) config.DailyTaskScheduleConfig {
	return config.DailyTaskScheduleConfig{Enabled: schedule.Enabled, Hour: schedule.Hour, Minute: schedule.Minute}
}

func bloggerPoolActive(c *config.Config) bool { return c.BloggerPool.Enabled }

var operationTasks = []operationTask{
	{domain.ScheduledTaskTypeSecurityMasterRefresh, "security_master_refresh", "证券主数据刷新", "market",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.SecurityMasterRefresh }, alwaysActive, nil},
	{domain.ScheduledTaskTypeStockDailyPreviousDay, "stock_daily_previous_day", "行情同步", "market",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.StockDailyPreviousDay }, alwaysActive, nil},
	{domain.ScheduledTaskTypeHKDailySync, "hk_daily_sync", "港股行情同步", "market",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.HKDailySync },
		func(c *config.Config) bool { return c.MarketData.Enabled && c.MarketData.HK.Enabled }, nil},
	{domain.ScheduledTaskTypeEvaluationRecent, "recommendation_evaluation_recent", "推荐表现评估", "market",
		func(c *config.Config) config.DailyTaskScheduleConfig {
			return c.Scheduler.RecommendationEvaluationRecent
		}, alwaysActive, nil},
	{domain.ScheduledTaskTypeTHSDocuments, "ths_document_ingestion", "同花顺入库", "ingestion",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.THSDocumentIngestion },
		func(c *config.Config) bool { return c.ExternalDocuments.THS.Enabled }, nil},
	{domain.ScheduledTaskTypeEastmoneyDocuments, "eastmoney_document_ingestion", "东方财富入库", "ingestion",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.EastmoneyDocumentIngestion },
		func(c *config.Config) bool { return c.ExternalDocuments.Eastmoney.Enabled }, nil},
	{domain.ScheduledTaskTypeXueqiuDocuments, "xueqiu_document_ingestion", "雪球入库", "ingestion",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.XueqiuDocumentIngestion },
		func(c *config.Config) bool { return c.ExternalDocuments.Xueqiu.Enabled }, nil},
	{domain.ScheduledTaskTypeOpenListDocuments, "openlist_document_ingestion", "OpenList 入库", "ingestion",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.OpenListDocumentIngestion },
		func(c *config.Config) bool { return c.ExternalDocuments.OpenList.Enabled }, nil},
	{domain.ScheduledTaskTypeConsensusNotification, "consensus_notification", "多人共识推送", "notification",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.ConsensusNotification },
		func(c *config.Config) bool { return c.Notifications.Ntfy.Enabled && c.Notifications.Consensus.Enabled }, nil},
	{domain.ScheduledTaskTypeTopBloggerNotification, "top_blogger_notification", "高胜率博主推送", "notification",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.TopBloggerNotification },
		func(c *config.Config) bool {
			return c.Notifications.Ntfy.Enabled && c.Notifications.TopBloggers.Enabled
		}, nil},
	{domain.ScheduledTaskTypeBloggerPoolDiscovery, "blogger_pool_discovery", "博主池发现候选", "pool",
		func(c *config.Config) config.DailyTaskScheduleConfig {
			return weeklyAsDaily(c.Scheduler.BloggerPoolDiscovery)
		},
		bloggerPoolActive, func(c *config.Config) int { return c.Scheduler.BloggerPoolDiscovery.Weekday }},
	{domain.ScheduledTaskTypeBloggerPoolAdmission, "blogger_pool_admission", "博主池准入验证", "pool",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.BloggerPoolAdmission }, bloggerPoolActive, nil},
	{domain.ScheduledTaskTypeBloggerPoolTrial, "blogger_pool_trial", "博主池试用评估", "pool",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.BloggerPoolTrial }, bloggerPoolActive, nil},
	{domain.ScheduledTaskTypeBloggerPoolReview, "blogger_pool_review", "博主池复审", "pool",
		func(c *config.Config) config.DailyTaskScheduleConfig {
			return weeklyAsDaily(c.Scheduler.BloggerPoolReview)
		},
		bloggerPoolActive, func(c *config.Config) int { return c.Scheduler.BloggerPoolReview.Weekday }},
	{domain.ScheduledTaskTypeBloggerPoolPolling, "blogger_pool_polling", "博主池巡检优先级", "pool",
		func(c *config.Config) config.DailyTaskScheduleConfig { return c.Scheduler.BloggerPoolPolling }, bloggerPoolActive, nil},
}

func alwaysActive(*config.Config) bool { return true }

func operationTaskByType(taskType domain.ScheduledTaskType) (operationTask, bool) {
	for _, task := range operationTasks {
		if task.taskType == taskType {
			return task, true
		}
	}
	return operationTask{}, false
}

func operationTaskTypes() []domain.ScheduledTaskType {
	types := make([]domain.ScheduledTaskType, len(operationTasks))
	for i, task := range operationTasks {
		types[i] = task.taskType
	}
	return types
}

// wireDeskProbeSources are the desks whose queues the operations page shows.
var wireDeskProbeSources = []struct {
	key    string
	label  string
	config func(*config.Config) config.WireDeskDocumentSourceConfig
}{
	{"ths", "同花顺", func(c *config.Config) config.WireDeskDocumentSourceConfig { return c.ExternalDocuments.THS }},
	{"eastmoney", "东方财富", func(c *config.Config) config.WireDeskDocumentSourceConfig { return c.ExternalDocuments.Eastmoney }},
	{"xueqiu", "雪球", func(c *config.Config) config.WireDeskDocumentSourceConfig { return c.ExternalDocuments.Xueqiu }},
}

// DeskStatus is one wire desk as seen from FinanceSys.
type DeskStatus struct {
	Source    string          `json:"source"`
	Label     string          `json:"label"`
	Enabled   bool            `json:"enabled"`
	Reachable bool            `json:"reachable"`
	Stats     *wiredesk.Stats `json:"stats,omitempty"`
	Error     string          `json:"error,omitempty"`
	CheckedAt time.Time       `json:"checked_at"`
}

// OpenListStatus compares the newest upstream date directory with the
// previous trading day.
type OpenListStatus struct {
	Enabled         bool       `json:"enabled"`
	LatestDate      string     `json:"latest_date,omitempty"`
	LatestFileCount int        `json:"latest_file_count"`
	LatestModified  *time.Time `json:"latest_modified_at,omitempty"`
	ExpectedDate    string     `json:"expected_date,omitempty"`
	Behind          bool       `json:"behind"`
	Error           string     `json:"error,omitempty"`
	CheckedAt       time.Time  `json:"checked_at"`
}

// OperationsProbe caches the live checks the operations page and the alert
// rules share, so neither hammers the desks or the OpenList listing.
type OperationsProbe struct {
	now func() time.Time

	deskMu  sync.Mutex
	desks   []DeskStatus
	desksAt time.Time

	openListMu  sync.Mutex
	openList    OpenListStatus
	openListAt  time.Time
	openListFor string
}

func NewOperationsProbe() *OperationsProbe {
	return &OperationsProbe{now: time.Now}
}

// Desks probes every configured desk unless a probe younger than maxAge exists.
func (p *OperationsProbe) Desks(ctx context.Context, cfg *config.Config, maxAge time.Duration) []DeskStatus {
	p.deskMu.Lock()
	defer p.deskMu.Unlock()
	if p.desks != nil && p.now().Sub(p.desksAt) < maxAge {
		return append([]DeskStatus(nil), p.desks...)
	}
	statuses := make([]DeskStatus, len(wireDeskProbeSources))
	var wg sync.WaitGroup
	for i, source := range wireDeskProbeSources {
		sourceCfg := source.config(cfg)
		statuses[i] = DeskStatus{Source: source.key, Label: source.label, Enabled: sourceCfg.Enabled, CheckedAt: p.now()}
		if !sourceCfg.Enabled {
			continue
		}
		wg.Add(1)
		go func(status *DeskStatus, name string, sourceCfg config.WireDeskDocumentSourceConfig) {
			defer wg.Done()
			client, err := wiredesk.New(name, sourceCfg)
			if err != nil {
				status.Error = err.Error()
				return
			}
			probeCtx, cancel := context.WithTimeout(ctx, deskProbeTimeout)
			defer cancel()
			stats, err := client.Stats(probeCtx)
			if err != nil {
				status.Error = err.Error()
				return
			}
			status.Reachable, status.Stats = true, &stats
		}(&statuses[i], source.label+"订阅台", sourceCfg)
	}
	wg.Wait()
	p.desks, p.desksAt = statuses, p.now()
	return append([]DeskStatus(nil), statuses...)
}

// OpenList lists the upstream directories unless a listing younger than
// maxAge exists for the same OpenList root.
func (p *OperationsProbe) OpenList(ctx context.Context, cfg *config.Config, maxAge time.Duration) OpenListStatus {
	openListCfg := cfg.ExternalDocuments.OpenList
	if !openListCfg.Enabled {
		return OpenListStatus{Enabled: false, CheckedAt: p.now()}
	}
	cacheKey := openListCfg.BaseURL + "|" + openListCfg.RootPath
	p.openListMu.Lock()
	defer p.openListMu.Unlock()
	if p.openListFor == cacheKey && p.now().Sub(p.openListAt) < maxAge {
		return p.openList
	}
	status := OpenListStatus{Enabled: true, CheckedAt: p.now()}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		status.Error = fmt.Sprintf("load timezone %q: %v", cfg.Meta.Timezone, err)
		return status
	}
	today := p.now().In(location)
	status.ExpectedDate = previousTradingDay(cfg, today).Format(time.DateOnly)
	client, err := openlist.New(openListCfg)
	if err != nil {
		status.Error = err.Error()
	} else {
		listCtx, cancel := context.WithTimeout(ctx, openListProbeTimeout)
		latest, files, ok, listErr := client.LatestDateDirectory(listCtx, openListCfg.RootPath, location)
		cancel()
		switch {
		case listErr != nil:
			status.Error = listErr.Error()
		case !ok:
			status.Error = "OpenList root has no dated directory"
		default:
			status.LatestDate = latest.ArticleDate.Format(time.DateOnly)
			status.LatestFileCount = files
			if !latest.Modified.IsZero() {
				modified := latest.Modified
				status.LatestModified = &modified
			}
			status.Behind = status.LatestDate < status.ExpectedDate
		}
	}
	p.openList, p.openListAt, p.openListFor = status, p.now(), cacheKey
	return status
}

// previousTradingDay is the last trading day strictly before day. Outside the
// configured trading calendar it falls back to weekdays.
func previousTradingDay(cfg *config.Config, day time.Time) time.Time {
	for back := 1; back <= 20; back++ {
		candidate := day.AddDate(0, 0, -back)
		open, err := cfg.Trading.Calendar.IsOpen(candidate)
		if err != nil {
			open = candidate.Weekday() != time.Saturday && candidate.Weekday() != time.Sunday
		}
		if open {
			return time.Date(candidate.Year(), candidate.Month(), candidate.Day(), 0, 0, 0, 0, day.Location())
		}
	}
	return day.AddDate(0, 0, -1)
}

// isTradingDay reports whether the date-only value is a trading day, using
// weekdays outside the configured calendar.
func isTradingDay(cfg *config.Config, day time.Time) bool {
	open, err := cfg.Trading.Calendar.IsOpen(day)
	if err != nil {
		return day.Weekday() != time.Saturday && day.Weekday() != time.Sunday
	}
	return open
}

// OperationsService assembles the operations page and queues reruns.
type OperationsService struct {
	db        *gorm.DB
	runtime   *config.Runtime
	tasks     *ScheduledTaskService
	scheduler *AutomaticScheduler
	pools     *ProcessingPools
	probe     *OperationsProbe
	now       func() time.Time
}

func NewOperationsService(db *gorm.DB, runtime *config.Runtime, tasks *ScheduledTaskService, scheduler *AutomaticScheduler, pools *ProcessingPools, probe *OperationsProbe) *OperationsService {
	return &OperationsService{db: db, runtime: runtime, tasks: tasks, scheduler: scheduler, pools: pools, probe: probe, now: time.Now}
}

type OperationScheduleEntry struct {
	TaskType int    `json:"task_type"`
	Key      string `json:"key"`
	Label    string `json:"label"`
	Group    string `json:"group"`
	Enabled  bool   `json:"enabled"`
	Time     string `json:"time"`
	// Weekday is set for weekly tasks (1 = Monday).
	Weekday    int  `json:"weekday,omitempty"`
	Rerunnable bool `json:"rerunnable"`
}

type OperationRunView struct {
	ID              int64          `json:"id"`
	TaskType        int            `json:"task_type"`
	Label           string         `json:"label"`
	TaskKey         string         `json:"task_key"`
	Manual          bool           `json:"manual"`
	Status          string         `json:"status"`
	ScheduledAt     time.Time      `json:"scheduled_at"`
	StartedAt       *time.Time     `json:"started_at"`
	FinishedAt      *time.Time     `json:"finished_at"`
	DurationSeconds *int64         `json:"duration_seconds"`
	Error           string         `json:"error,omitempty"`
	Summary         map[string]any `json:"summary"`
}

type OperationSourceDay struct {
	Date       string `json:"date"`
	Discovered int64  `json:"discovered"`
	Planned    int64  `json:"planned"`
	Invalid    int64  `json:"invalid"`
	Failed     int64  `json:"failed"`
	InProgress int64  `json:"in_progress"`
}

type OperationSource struct {
	SourceType int                  `json:"source_type"`
	Source     string               `json:"source"`
	Label      string               `json:"label"`
	Days       []OperationSourceDay `json:"days"`
}

type OperationMarketSync struct {
	ID           int64      `json:"id"`
	TradeDate    string     `json:"trade_date"`
	TradingDay   bool       `json:"trading_day"`
	Status       string     `json:"status"`
	MissingCount int32      `json:"missing_count"`
	Upserted     int32      `json:"upserted_count"`
	FinishedAt   *time.Time `json:"finished_at"`
	Error        string     `json:"error,omitempty"`
}

type OperationEvaluationRun struct {
	ID              int64      `json:"id"`
	RunType         string     `json:"run_type"`
	Status          string     `json:"status"`
	TargetEvents    int32      `json:"target_event_count"`
	EvaluatedEvents int32      `json:"evaluated_event_count"`
	PendingCount    int32      `json:"pending_count"`
	IncompleteCount int32      `json:"incomplete_count"`
	FailedCount     int32      `json:"failed_count"`
	StartedAt       *time.Time `json:"started_at"`
	FinishedAt      *time.Time `json:"finished_at"`
	Error           string     `json:"error,omitempty"`
}

type OperationAlertView struct {
	ID         int64      `json:"id"`
	Rule       string     `json:"rule"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Status     string     `json:"status"`
	DetectedAt time.Time  `json:"detected_at"`
	SentAt     *time.Time `json:"sent_at"`
	Error      string     `json:"error,omitempty"`
}

type OperationsOverview struct {
	GeneratedAt    time.Time                `json:"generated_at"`
	Timezone       string                   `json:"timezone"`
	Days           int                      `json:"days"`
	LLMPool        PoolStats                `json:"llm_pool"`
	LLMMaxQPS      float64                  `json:"llm_max_qps"`
	Schedule       []OperationScheduleEntry `json:"schedule"`
	DigestDeadline string                   `json:"digest_deadline,omitempty"`
	Runs           []OperationRunView       `json:"runs"`
	Sources        []OperationSource        `json:"sources"`
	Desks          []DeskStatus             `json:"desks"`
	OpenList       OpenListStatus           `json:"openlist"`
	MarketSyncs    []OperationMarketSync    `json:"market_syncs"`
	EvaluationRuns []OperationEvaluationRun `json:"evaluation_runs"`
	AlertsEnabled  bool                     `json:"alerts_enabled"`
	AlertTopic     string                   `json:"alert_topic,omitempty"`
	Alerts         []OperationAlertView     `json:"alerts"`
}

// Overview reports the last days of operations; days is clamped to [1,31].
func (s *OperationsService) Overview(ctx context.Context, days int) (*OperationsOverview, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return nil, fmt.Errorf("load timezone %q: %w", cfg.Meta.Timezone, err)
	}
	if days <= 0 {
		days = operationsDefaultDays
	}
	if days > operationsMaxDays {
		days = operationsMaxDays
	}
	now := s.now().In(location)
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, location)
	since := startOfToday.AddDate(0, 0, -(days - 1))

	overview := &OperationsOverview{
		GeneratedAt:   now,
		Timezone:      cfg.Meta.Timezone,
		Days:          days,
		LLMPool:       s.pools.LLMStats(),
		LLMMaxQPS:     cfg.Processing.LLMMaxQPS,
		Schedule:      operationSchedule(cfg),
		AlertsEnabled: cfg.Notifications.Alerts.Enabled,
		AlertTopic:    cfg.Notifications.Alerts.Topic,
	}
	if deadline := cfg.Scheduler.NotificationIngestionDeadline; deadline.Enabled {
		overview.DigestDeadline = fmt.Sprintf("%02d:%02d", deadline.Hour, deadline.Minute)
	}

	syncs, err := dal.MarketDataSyncRuns.QueryByParam(ctx, s.db, dal.QueryParam{
		Where:  []dal.Condition{dal.Eq("sync_type", "stock_daily")},
		Orders: []dal.OrderParam{dal.OrderBy("id", true)},
		Limit:  days + 7,
	})
	if err != nil {
		return nil, fmt.Errorf("list market data sync runs: %w", err)
	}
	evaluations, err := dal.RecommendationEvaluationRuns.QueryByParam(ctx, s.db, dal.QueryParam{
		Orders: []dal.OrderParam{dal.OrderBy("id", true)},
		Limit:  days + 7,
	})
	if err != nil {
		return nil, fmt.Errorf("list recommendation evaluation runs: %w", err)
	}
	runs, err := s.tasks.ListSince(ctx, since, operationsMaxRuns, operationTaskTypes()...)
	if err != nil {
		return nil, fmt.Errorf("list scheduled task runs: %w", err)
	}
	overview.Runs = operationRunViews(runs, syncs, evaluations)
	overview.MarketSyncs = operationMarketSyncs(cfg, syncs)
	overview.EvaluationRuns = operationEvaluationRuns(evaluations)

	_, offset := now.Zone()
	counts, err := dal.ExternalDocumentIngestions.DailyCounts(ctx, s.db, since, offset)
	if err != nil {
		return nil, fmt.Errorf("count ingested documents: %w", err)
	}
	overview.Sources = operationSources(counts, since, days)

	alerts, err := dal.OperationAlerts.ListRecent(ctx, s.db, 30)
	if err != nil {
		return nil, fmt.Errorf("list operation alerts: %w", err)
	}
	overview.Alerts = make([]OperationAlertView, 0, len(alerts))
	for _, alert := range alerts {
		overview.Alerts = append(overview.Alerts, OperationAlertView{ID: alert.ID, Rule: alert.Rule, Title: alert.Title, Body: alert.Body,
			Status: alert.Status, DetectedAt: alert.DetectedAt, SentAt: alert.SentAt, Error: alert.ErrorMessage})
	}

	overview.Desks = s.probe.Desks(ctx, cfg, deskProbeMaxAge)
	overview.OpenList = s.probe.OpenList(ctx, cfg, openListProbeMaxAge)
	return overview, nil
}

// Rerun queues a manual repeat of a scheduled run.
func (s *OperationsService) Rerun(ctx context.Context, runID int64) (*db_model.ScheduledTaskRun, error) {
	if s.scheduler == nil {
		return nil, fmt.Errorf("automatic scheduler is unavailable")
	}
	return s.scheduler.RerunTask(ctx, runID)
}

// EnqueueHKDailySync queues a manual HK quote sync.
func (s *OperationsService) EnqueueHKDailySync(ctx context.Context, request HKDailySyncRequest) (*db_model.ScheduledTaskRun, error) {
	if s.scheduler == nil {
		return nil, fmt.Errorf("automatic scheduler is unavailable")
	}
	return s.scheduler.EnqueueManualHKDailySync(ctx, request)
}

func operationSchedule(cfg *config.Config) []OperationScheduleEntry {
	entries := make([]OperationScheduleEntry, 0, len(operationTasks))
	for _, task := range operationTasks {
		schedule := task.schedule(cfg)
		entry := OperationScheduleEntry{
			TaskType:   int(task.taskType),
			Key:        task.key,
			Label:      task.label,
			Group:      task.group,
			Enabled:    cfg.Scheduler.Enabled && schedule.Enabled && task.active(cfg),
			Time:       fmt.Sprintf("%02d:%02d", schedule.Hour, schedule.Minute),
			Rerunnable: rerunnableTaskTypes[task.taskType],
		}
		if task.weekday != nil {
			entry.Weekday = task.weekday(cfg)
		}
		entries = append(entries, entry)
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Time < entries[j].Time })
	return entries
}

func operationRunViews(runs []db_model.ScheduledTaskRun, syncs []db_model.MarketDataSyncRun, evaluations []db_model.RecommendationEvaluationRun) []OperationRunView {
	syncByID := make(map[int64]db_model.MarketDataSyncRun, len(syncs))
	for _, run := range syncs {
		syncByID[run.ID] = run
	}
	evaluationByID := make(map[int64]db_model.RecommendationEvaluationRun, len(evaluations))
	for _, run := range evaluations {
		evaluationByID[run.ID] = run
	}
	views := make([]OperationRunView, 0, len(runs))
	for _, run := range runs {
		taskType := domain.ScheduledTaskType(run.TaskType)
		task, _ := operationTaskByType(taskType)
		view := OperationRunView{
			ID:          run.ID,
			TaskType:    int(run.TaskType),
			Label:       task.label,
			TaskKey:     run.TaskKey,
			Manual:      strings.HasPrefix(run.TaskKey, "manual-"),
			Status:      run.Status,
			ScheduledAt: run.ScheduledAt,
			StartedAt:   run.StartedAt,
			FinishedAt:  run.FinishedAt,
			Error:       truncateRunes(strings.TrimSpace(run.ErrorMessage), 600),
			Summary:     runSummary(taskType, run.OutputJSON, syncByID, evaluationByID),
		}
		if run.StartedAt != nil && run.FinishedAt != nil {
			seconds := int64(run.FinishedAt.Sub(*run.StartedAt).Seconds())
			view.DurationSeconds = &seconds
		}
		views = append(views, view)
	}
	return views
}

// runSummary extracts the few numbers worth showing from a run's output.
func runSummary(taskType domain.ScheduledTaskType, raw []byte, syncs map[int64]db_model.MarketDataSyncRun, evaluations map[int64]db_model.RecommendationEvaluationRun) map[string]any {
	summary := map[string]any{}
	if len(raw) == 0 {
		return summary
	}
	var skipped struct {
		SkipReason string `json:"skip_reason"`
	}
	if json.Unmarshal(raw, &skipped) == nil && skipped.SkipReason != "" {
		summary["skip_reason"] = skipped.SkipReason
		return summary
	}
	switch taskType {
	case domain.ScheduledTaskTypeStockDailyPreviousDay:
		var output StockDailySyncResponse
		if json.Unmarshal(raw, &output) == nil {
			summary["trade_date"] = output.TradeDate
			if sync, ok := syncs[output.SyncRunID]; ok {
				summary["sync_status"] = sync.Status
				summary["missing"] = sync.MissingCount
				summary["upserted"] = sync.UpsertedCount
			}
		}
	case domain.ScheduledTaskTypeEvaluationRecent:
		var output struct {
			RunID int64 `json:"run_id"`
		}
		if json.Unmarshal(raw, &output) == nil {
			if run, ok := evaluations[output.RunID]; ok {
				summary["evaluation_status"] = run.Status
				summary["evaluated"] = run.EvaluatedEventCount
				summary["target"] = run.TargetEventCount
			}
		}
	case domain.ScheduledTaskTypeSecurityMasterRefresh:
		var output SecurityMasterRefreshResponse
		if json.Unmarshal(raw, &output) == nil {
			summary["upserted"] = output.UpsertedCount
			if output.HKUpsertedCount > 0 {
				summary["hk_upserted"] = output.HKUpsertedCount
			}
		}
	case domain.ScheduledTaskTypeHKDailySync:
		var output HKDailySyncResponse
		if json.Unmarshal(raw, &output) == nil {
			summary["tracked"] = output.TrackedCount
			summary["latest_session"] = output.LatestSession
			summary["upserted"] = output.UpsertedCount
			summary["failed"] = output.FailedCount
			if len(output.Errors) > 0 {
				summary["first_error"] = output.Errors[0]
			}
		}
	case domain.ScheduledTaskTypeOpenListDocuments:
		var output OpenListDocumentIngestionResponse
		if json.Unmarshal(raw, &output) == nil {
			summary["discovered"] = output.DiscoveredCount
			summary["succeeded"] = output.SucceededCount
			summary["failed"] = output.FailedCount
			summary["skipped"] = output.SkippedCount
		}
	case domain.ScheduledTaskTypeXueqiuDocuments, domain.ScheduledTaskTypeTHSDocuments, domain.ScheduledTaskTypeEastmoneyDocuments:
		var output WireDeskIngestionResponse
		if json.Unmarshal(raw, &output) == nil {
			summary["fetched"] = output.FetchedCount
			summary["succeeded"] = output.SucceededCount
			summary["failed"] = output.FailedCount
			summary["not_stored"] = output.NotStoredCount
			summary["skipped"] = output.SkippedCount
			summary["acked"] = output.AckedCount
			if len(output.Errors) > 0 {
				summary["first_error"] = truncateRunes(strings.TrimSpace(output.Errors[0]), 240)
			}
		}
	case domain.ScheduledTaskTypeConsensusNotification, domain.ScheduledTaskTypeTopBloggerNotification:
		var output NotificationResult
		if json.Unmarshal(raw, &output) == nil {
			summary["sent"] = output.Sent
			summary["items"] = len(output.Items)
			if output.SkipReason != "" {
				summary["skip_reason"] = output.SkipReason
			}
		}
	}
	return summary
}

func operationMarketSyncs(cfg *config.Config, syncs []db_model.MarketDataSyncRun) []OperationMarketSync {
	views := make([]OperationMarketSync, 0, len(syncs))
	for _, run := range syncs {
		views = append(views, OperationMarketSync{
			ID:           run.ID,
			TradeDate:    run.TradeDate.Format(time.DateOnly),
			TradingDay:   isTradingDay(cfg, run.TradeDate),
			Status:       run.Status,
			MissingCount: run.MissingCount,
			Upserted:     run.UpsertedCount,
			FinishedAt:   run.FinishedAt,
			Error:        truncateRunes(strings.TrimSpace(run.ErrorMessage), 300),
		})
	}
	return views
}

func operationEvaluationRuns(runs []db_model.RecommendationEvaluationRun) []OperationEvaluationRun {
	views := make([]OperationEvaluationRun, 0, len(runs))
	for _, run := range runs {
		views = append(views, OperationEvaluationRun{
			ID: run.ID, RunType: run.RunType, Status: run.Status,
			TargetEvents: run.TargetEventCount, EvaluatedEvents: run.EvaluatedEventCount,
			PendingCount: run.PendingCount, IncompleteCount: run.IncompleteCount, FailedCount: run.FailedCount,
			StartedAt: run.StartedAt, FinishedAt: run.FinishedAt, Error: truncateRunes(strings.TrimSpace(run.ErrorMessage), 300),
		})
	}
	return views
}

var operationSourceLabels = []struct {
	sourceType domain.ExternalDocumentSourceType
	key        string
	label      string
}{
	{domain.ExternalDocumentSourceTypeTHS, "ths", "同花顺"},
	{domain.ExternalDocumentSourceTypeEastmoney, "eastmoney", "东方财富"},
	{domain.ExternalDocumentSourceTypeXueqiu, "xueqiu", "雪球"},
	{domain.ExternalDocumentSourceTypeOpenList, "openlist", "OpenList"},
}

// operationSources lays the counts out as one row per source and day, newest
// day first, including days without any document.
func operationSources(counts []dal.ExternalDocumentDailyCount, since time.Time, days int) []OperationSource {
	type key struct {
		day        string
		sourceType int32
	}
	byKey := map[key]*OperationSourceDay{}
	for _, row := range counts {
		entry := byKey[key{row.Day, row.SourceType}]
		if entry == nil {
			entry = &OperationSourceDay{Date: row.Day}
			byKey[key{row.Day, row.SourceType}] = entry
		}
		entry.Discovered += row.Count
		switch {
		case domain.ExternalDocumentIngestionStatus(row.IngestionStatus) == domain.ExternalDocumentIngestionStatusFailed || row.DocumentStatus == "FAILED":
			entry.Failed += row.Count
		case row.DocumentStatus == "PLANNED":
			entry.Planned += row.Count
		case row.DocumentStatus == "INVALID":
			entry.Invalid += row.Count
		default:
			entry.InProgress += row.Count
		}
	}
	sources := make([]OperationSource, 0, len(operationSourceLabels))
	for _, source := range operationSourceLabels {
		item := OperationSource{SourceType: int(source.sourceType), Source: source.key, Label: source.label, Days: make([]OperationSourceDay, 0, days)}
		for offset := days - 1; offset >= 0; offset-- {
			day := since.AddDate(0, 0, offset).Format(time.DateOnly)
			if entry := byKey[key{day, int32(source.sourceType)}]; entry != nil {
				item.Days = append(item.Days, *entry)
			} else {
				item.Days = append(item.Days, OperationSourceDay{Date: day})
			}
		}
		sources = append(sources, item)
	}
	return sources
}
