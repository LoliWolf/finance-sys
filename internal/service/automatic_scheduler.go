package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	tradingservice "finance-sys/internal/trading/service"
)

const maxScheduledTasksPerTick = 100

// ingestionTaskTypes are the document sources whose same-day results the
// morning digests wait for.
var ingestionTaskTypes = []domain.ScheduledTaskType{
	domain.ScheduledTaskTypeOpenListDocuments,
	domain.ScheduledTaskTypeXueqiuDocuments,
	domain.ScheduledTaskTypeTHSDocuments,
	domain.ScheduledTaskTypeEastmoneyDocuments,
}

var (
	// ErrTaskAlreadyActive means a run of the same task is still queued or running.
	ErrTaskAlreadyActive = errors.New("a run of this task is already queued or running")
	// ErrTaskNotRerunnable means the task type cannot be rerun from the operations page.
	ErrTaskNotRerunnable = errors.New("task type cannot be rerun")
)

type AutomaticScheduler struct {
	tasks             *ScheduledTaskService
	marketData        *MarketDataService
	evaluation        *RecommendationEvaluationService
	externalDocuments *ExternalDocumentIngestionService
	notifications     *NotificationService
	alerts            *OperationAlertService
	trading           *tradingservice.Service
	runtime           *config.Runtime
	logger            *slog.Logger
	workerID          string
	now               func() time.Time
	// digestHoldLoggedFor is only touched by the enqueue lane.
	digestHoldLoggedFor string
}

func NewAutomaticScheduler(
	tasks *ScheduledTaskService,
	marketData *MarketDataService,
	evaluation *RecommendationEvaluationService,
	externalDocuments *ExternalDocumentIngestionService,
	notifications *NotificationService,
	alerts *OperationAlertService,
	trading *tradingservice.Service,
	runtime *config.Runtime,
	logger *slog.Logger,
) (*AutomaticScheduler, error) {
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown-host"
	}
	scheduler := &AutomaticScheduler{
		tasks:             tasks,
		marketData:        marketData,
		evaluation:        evaluation,
		externalDocuments: externalDocuments,
		notifications:     notifications,
		alerts:            alerts,
		trading:           trading,
		runtime:           runtime,
		logger:            logger,
		workerID:          host + "-automatic-scheduler",
		now:               time.Now,
	}
	if tasks == nil {
		return nil, fmt.Errorf("scheduled task service is required")
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeStockDailyPreviousDay, scheduler.handleStockDailyPreviousDay); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeEvaluationRecent, scheduler.handleEvaluationRecent); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeOpenListDocuments, scheduler.handleOpenListDocuments); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeXueqiuDocuments, scheduler.handleXueqiuDocuments); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTHSDocuments, scheduler.handleTHSDocuments); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeEastmoneyDocuments, scheduler.handleEastmoneyDocuments); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeSecurityMasterRefresh, scheduler.handleSecurityMasterRefresh); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeHKDailySync, scheduler.handleHKDailySync); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeConsensusNotification, scheduler.notificationHandler(NotificationKindConsensus)); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTopBloggerNotification, scheduler.notificationHandler(NotificationKindTopBlogger)); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingPreopenDecision, scheduler.handleTradingDecision); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingExitMonitor, scheduler.handleTradingDecision); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingReconciliation, scheduler.handleTradingReconciliation); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingEODSnapshot, scheduler.handleTradingReconciliation); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingPreflight, scheduler.handleTradingPreflight); err != nil {
		return nil, err
	}
	if err := tasks.RegisterHandler(domain.ScheduledTaskTypeTradingCancelOpen, scheduler.handleTradingCancelOpen); err != nil {
		return nil, err
	}
	return scheduler, nil
}

func (s *AutomaticScheduler) Run(ctx context.Context) {
	if s == nil || s.tasks == nil || s.runtime == nil {
		return
	}
	var lanes sync.WaitGroup
	for _, lane := range []string{"enqueue", "general", "trading", "xueqiu", "ths", "eastmoney", "notify", "supplement", "pool"} {
		lanes.Add(1)
		go func(lane string) { defer lanes.Done(); s.runLane(ctx, lane) }(lane)
	}
	if s.alerts != nil {
		lanes.Add(1)
		go func() { defer lanes.Done(); s.runAlertLane(ctx) }()
	}
	lanes.Wait()
}

// runAlertLane checks for operational problems on its own clock so a slow
// OpenList listing or desk probe never delays task claims.
func (s *AutomaticScheduler) runAlertLane(ctx context.Context) {
	for {
		interval := time.Minute
		if cfg := s.runtime.Config(); cfg != nil && cfg.Notifications.Alerts.Enabled {
			interval = time.Duration(cfg.Notifications.Alerts.CheckIntervalSeconds) * time.Second
			if err := s.alerts.Check(ctx, cfg); err != nil && s.logger != nil {
				s.logger.ErrorContext(ctx, "operation alert check failed", "error", err.Error())
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// Scheduling and trading task claims remain responsive while OCR/OpenList jobs
// occupy the single general worker. Trading handlers only persist queued work.
func (s *AutomaticScheduler) runLane(ctx context.Context, lane string) {
	interval := time.Second
	for {
		cfg := s.runtime.Config()
		if cfg != nil && cfg.Scheduler.Enabled {
			if cfg.Scheduler.PollIntervalMS > 0 {
				interval = time.Duration(cfg.Scheduler.PollIntervalMS) * time.Millisecond
			}
			var err error
			if lane == "enqueue" {
				location, e := time.LoadLocation(cfg.Meta.Timezone)
				if e != nil {
					err = e
				} else {
					err = s.enqueueDueTasks(ctx, cfg, s.now().In(location))
				}
			} else {
				types := []domain.ScheduledTaskType{domain.ScheduledTaskTypeStockDailyPreviousDay, domain.ScheduledTaskTypeEvaluationRecent, domain.ScheduledTaskTypeOpenListDocuments, domain.ScheduledTaskTypeSecurityMasterRefresh, domain.ScheduledTaskTypeHKDailySync}
				if lane == "trading" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeTradingPreopenDecision, domain.ScheduledTaskTypeTradingExitMonitor, domain.ScheduledTaskTypeTradingReconciliation, domain.ScheduledTaskTypeTradingEODSnapshot, domain.ScheduledTaskTypeTradingPreflight, domain.ScheduledTaskTypeTradingCancelOpen}
				}
				// Wire desk runs analyze posts for an hour or more; their own
				// lanes keep them from delaying the 05:00 OpenList start or each
				// other (a THS run queued behind Xueqiu would miss its start
				// minute and be skipped).
				if lane == "xueqiu" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeXueqiuDocuments}
				}
				if lane == "ths" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeTHSDocuments}
				}
				if lane == "eastmoney" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeEastmoneyDocuments}
				}
				// The morning digests must not queue behind a long OpenList run.
				if lane == "notify" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeConsensusNotification, domain.ScheduledTaskTypeTopBloggerNotification}
				}
				// Target supplements run model analyses for an hour or more.
				if lane == "supplement" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeTargetSupplement}
				}
				// The blogger pool tasks share state, so one lane runs them
				// one at a time; admission waits for desks and model calls.
				if lane == "pool" {
					types = []domain.ScheduledTaskType{domain.ScheduledTaskTypeBloggerPoolDiscovery, domain.ScheduledTaskTypeBloggerPoolAdmission,
						domain.ScheduledTaskTypeBloggerPoolTrial, domain.ScheduledTaskTypeBloggerPoolReview, domain.ScheduledTaskTypeBloggerPoolPolling}
				}
				for n := 0; n < maxScheduledTasksPerTick; n++ {
					var claimed bool
					claimed, err = s.tasks.ClaimAndExecuteNext(ctx, s.workerID+"-"+lane, time.Duration(cfg.Scheduler.ClaimTimeoutMS)*time.Millisecond, types...)
					if err != nil || !claimed {
						break
					}
				}
			}
			if err != nil && s.logger != nil {
				s.logger.ErrorContext(ctx, "automatic scheduler lane failed", "lane", lane, "error", err.Error())
			}
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *AutomaticScheduler) tick(ctx context.Context, cfg *config.Config) error {
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return fmt.Errorf("load scheduler timezone %q: %w", cfg.Meta.Timezone, err)
	}
	now := s.now().In(location)
	if err := s.enqueueDueTasks(ctx, cfg, now); err != nil {
		return err
	}
	claimTimeout := time.Duration(cfg.Scheduler.ClaimTimeoutMS) * time.Millisecond
	for i := 0; i < maxScheduledTasksPerTick; i++ {
		claimed, executeErr := s.tasks.ClaimAndExecuteNext(ctx, s.workerID, claimTimeout)
		if executeErr != nil {
			return executeErr
		}
		if !claimed {
			return nil
		}
	}
	return nil
}

func (s *AutomaticScheduler) enqueueDueTasks(ctx context.Context, cfg *config.Config, now time.Time) error {
	masterSchedule := cfg.Scheduler.SecurityMasterRefresh
	if masterSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, masterSchedule.Hour, masterSchedule.Minute)
		if !now.Before(scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeSecurityMasterRefresh,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				SecurityMasterRefreshRequest{AsOfDate: scheduledAt.Format(time.DateOnly)},
			); err != nil {
				return fmt.Errorf("enqueue security master refresh task: %w", err)
			}
		}
	}

	stockSchedule := cfg.Scheduler.StockDailyPreviousDay
	if stockSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, stockSchedule.Hour, stockSchedule.Minute)
		if !now.Before(scheduledAt) {
			tradeDate := scheduledAt.AddDate(0, 0, -1).Format(time.DateOnly)
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeStockDailyPreviousDay,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				StockDailySyncRequest{TradeDate: tradeDate},
			); err != nil {
				return fmt.Errorf("enqueue previous-day stock daily task: %w", err)
			}
		}
	}

	hkSchedule := cfg.Scheduler.HKDailySync
	if hkSchedule.Enabled && cfg.MarketData.HK.Enabled {
		scheduledAt := dailyScheduledAt(now, hkSchedule.Hour, hkSchedule.Minute)
		if !now.Before(scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeHKDailySync,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				HKDailySyncRequest{EndDate: scheduledAt.AddDate(0, 0, -1).Format(time.DateOnly)},
			); err != nil {
				return fmt.Errorf("enqueue HK daily sync task: %w", err)
			}
		}
	}

	evaluationSchedule := cfg.Scheduler.RecommendationEvaluationRecent
	if evaluationSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, evaluationSchedule.Hour, evaluationSchedule.Minute)
		if !now.Before(scheduledAt) {
			// Select by unfinished windows rather than a recommend-date lookback:
			// a 90-trading-day window spans up to ~143 calendar days, and late
			// quote backfills can complete windows of any age.
			onlyActive := false
			request := RecommendationEvaluationRequest{
				ForceRebuild:   false,
				OnlyActive:     &onlyActive,
				OnlyUnfinished: true,
			}
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeEvaluationRecent,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				request,
			); err != nil {
				return fmt.Errorf("enqueue recent recommendation evaluation task: %w", err)
			}
		}
	}

	openListSchedule := cfg.Scheduler.OpenListDocumentIngestion
	if openListSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, openListSchedule.Hour, openListSchedule.Minute)
		if withinScheduledMinute(now, scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeOpenListDocuments,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				OpenListDocumentIngestionRequest{FullScan: false},
			); err != nil {
				return fmt.Errorf("enqueue OpenList document ingestion task: %w", err)
			}
		}
	}

	xueqiuSchedule := cfg.Scheduler.XueqiuDocumentIngestion
	if xueqiuSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, xueqiuSchedule.Hour, xueqiuSchedule.Minute)
		if withinScheduledMinute(now, scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeXueqiuDocuments,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				WireDeskIngestionRequest{},
			); err != nil {
				return fmt.Errorf("enqueue Xueqiu document ingestion task: %w", err)
			}
		}
	}

	thsSchedule := cfg.Scheduler.THSDocumentIngestion
	if thsSchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, thsSchedule.Hour, thsSchedule.Minute)
		if withinScheduledMinute(now, scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeTHSDocuments,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				WireDeskIngestionRequest{},
			); err != nil {
				return fmt.Errorf("enqueue THS document ingestion task: %w", err)
			}
		}
	}

	eastmoneySchedule := cfg.Scheduler.EastmoneyDocumentIngestion
	if eastmoneySchedule.Enabled {
		scheduledAt := dailyScheduledAt(now, eastmoneySchedule.Hour, eastmoneySchedule.Minute)
		if withinScheduledMinute(now, scheduledAt) {
			if _, _, err := s.tasks.Enqueue(
				ctx,
				domain.ScheduledTaskTypeEastmoneyDocuments,
				scheduledAt.Format(time.DateOnly),
				scheduledAt,
				WireDeskIngestionRequest{},
			); err != nil {
				return fmt.Errorf("enqueue Eastmoney document ingestion task: %w", err)
			}
		}
	}

	if err := s.enqueueBloggerPoolTasks(ctx, cfg, now); err != nil {
		return err
	}

	// Digests catch up later the same day after a restart; the delivery ledger
	// keeps a late run from repeating anything.
	holdChecked, holdDigests := false, false
	for _, notification := range []struct {
		taskType domain.ScheduledTaskType
		schedule config.DailyTaskScheduleConfig
	}{
		{domain.ScheduledTaskTypeConsensusNotification, cfg.Scheduler.ConsensusNotification},
		{domain.ScheduledTaskTypeTopBloggerNotification, cfg.Scheduler.TopBloggerNotification},
	} {
		if !notification.schedule.Enabled {
			continue
		}
		scheduledAt := dailyScheduledAt(now, notification.schedule.Hour, notification.schedule.Minute)
		if !now.Before(scheduledAt) {
			if !holdChecked {
				hold, err := s.holdDigestsForIngestion(ctx, cfg, now)
				if err != nil {
					return err
				}
				holdChecked, holdDigests = true, hold
			}
			if holdDigests {
				continue
			}
			if _, _, err := s.tasks.Enqueue(ctx, notification.taskType, scheduledAt.Format(time.DateOnly), scheduledAt, NotificationTaskInput{}); err != nil {
				return fmt.Errorf("enqueue %s task: %w", notification.taskType, err)
			}
		}
	}

	tradingOpen, calendarErr := cfg.Trading.Calendar.IsOpen(now)
	if cfg.Trading.Scheduler.Enabled && calendarErr == nil && tradingOpen {
		preflight := cfg.Trading.Scheduler.Preflight
		if preflight.Enabled {
			scheduledAt := dailyScheduledAt(now, preflight.Hour, preflight.Minute)
			if !now.Before(scheduledAt) {
				if _, _, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingPreflight, fmt.Sprintf("%s-v%d", scheduledAt.Format(time.DateOnly), cfg.Meta.ConfigVersion), scheduledAt, map[string]any{"trade_date": scheduledAt.Format(time.DateOnly)}); err != nil {
					return fmt.Errorf("enqueue trading preflight: %w", err)
				}
			}
		}
		preOpen := cfg.Trading.Scheduler.PreOpenDecision
		if preOpen.Enabled {
			scheduledAt := dailyScheduledAt(now, preOpen.Hour, preOpen.Minute)
			if !now.Before(scheduledAt) {
				request := tradingservice.RunRequest{TriggerType: "PRE_OPEN", AsOfTime: scheduledAt, DryRun: cfg.Trading.KillSwitch || !cfg.Trading.Enabled}
				if _, _, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingPreopenDecision, scheduledAt.Format(time.DateOnly), scheduledAt, request); err != nil {
					return fmt.Errorf("enqueue trading pre-open decision: %w", err)
				}
			}
		}

		for label, schedule := range map[string]config.DailyTaskScheduleConfig{"MORNING": cfg.Trading.Scheduler.MorningCancel, "AFTERNOON": cfg.Trading.Scheduler.AfternoonCancel} {
			if !schedule.Enabled {
				continue
			}
			scheduledAt := dailyScheduledAt(now, schedule.Hour, schedule.Minute)
			if !now.Before(scheduledAt) {
				if _, _, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingCancelOpen, scheduledAt.Format(time.DateOnly)+"-"+label, scheduledAt, map[string]any{"session": label}); err != nil {
					return fmt.Errorf("enqueue trading open-order cancellation: %w", err)
				}
			}
		}

		interval := cfg.Trading.Reconciliation.IntervalSeconds
		if cfg.Trading.Reconciliation.Enabled && interval > 0 && now.Format("15:04:05") >= "08:50:00" && now.Format("15:04:05") <= "15:15:00" {
			scheduledAt := now.Truncate(time.Duration(interval) * time.Second)
			if _, _, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingReconciliation, scheduledAt.Format("2006-01-02T15:04:05"), scheduledAt, map[string]string{"run_type": "INTERVAL"}); err != nil {
				return fmt.Errorf("enqueue trading reconciliation: %w", err)
			}
		}

		eod := cfg.Trading.Scheduler.EndOfDayReconcile
		if eod.Enabled {
			scheduledAt := dailyScheduledAt(now, eod.Hour, eod.Minute)
			if !now.Before(scheduledAt) {
				if _, _, err := s.tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingEODSnapshot, scheduledAt.Format(time.DateOnly), scheduledAt, map[string]string{"run_type": "EOD"}); err != nil {
					return fmt.Errorf("enqueue trading EOD reconciliation: %w", err)
				}
			}
		}
	}
	return nil
}

func dailyScheduledAt(now time.Time, hour int, minute int) time.Time {
	year, month, day := now.Date()
	return time.Date(year, month, day, hour, minute, 0, 0, now.Location())
}

// weeklyScheduledAt is the start in now's ISO week (Monday first) on the
// weekday (1 = Monday) at the time.
func weeklyScheduledAt(now time.Time, weekday int, hour int, minute int) time.Time {
	day := dailyScheduledAt(now, hour, minute)
	return day.AddDate(0, 0, weekday-isoWeekday(now))
}

// enqueueBloggerPoolTasks queues the pool's daily tasks once their time has
// passed today, and the weekly ones within a day of their start, so a
// restart catches up without running a missed week at night.
func (s *AutomaticScheduler) enqueueBloggerPoolTasks(ctx context.Context, cfg *config.Config, now time.Time) error {
	if !cfg.BloggerPool.Enabled {
		return nil
	}
	for _, daily := range []struct {
		taskType domain.ScheduledTaskType
		schedule config.DailyTaskScheduleConfig
	}{
		{domain.ScheduledTaskTypeBloggerPoolAdmission, cfg.Scheduler.BloggerPoolAdmission},
		{domain.ScheduledTaskTypeBloggerPoolTrial, cfg.Scheduler.BloggerPoolTrial},
		{domain.ScheduledTaskTypeBloggerPoolPolling, cfg.Scheduler.BloggerPoolPolling},
	} {
		if !daily.schedule.Enabled {
			continue
		}
		scheduledAt := dailyScheduledAt(now, daily.schedule.Hour, daily.schedule.Minute)
		if now.Before(scheduledAt) {
			continue
		}
		if _, _, err := s.tasks.Enqueue(ctx, daily.taskType, scheduledAt.Format(time.DateOnly), scheduledAt, PoolTaskInput{}); err != nil {
			return fmt.Errorf("enqueue %s task: %w", daily.taskType, err)
		}
	}
	for _, weekly := range []struct {
		taskType domain.ScheduledTaskType
		schedule config.WeeklyTaskScheduleConfig
	}{
		{domain.ScheduledTaskTypeBloggerPoolDiscovery, cfg.Scheduler.BloggerPoolDiscovery},
		{domain.ScheduledTaskTypeBloggerPoolReview, cfg.Scheduler.BloggerPoolReview},
	} {
		if !weekly.schedule.Enabled {
			continue
		}
		scheduledAt := weeklyScheduledAt(now, weekly.schedule.Weekday, weekly.schedule.Hour, weekly.schedule.Minute)
		if now.Before(scheduledAt) || !now.Before(scheduledAt.Add(24*time.Hour)) {
			continue
		}
		if _, _, err := s.tasks.Enqueue(ctx, weekly.taskType, scheduledAt.Format(time.DateOnly), scheduledAt, PoolTaskInput{}); err != nil {
			return fmt.Errorf("enqueue %s task: %w", weekly.taskType, err)
		}
	}
	return nil
}

// holdDigestsForIngestion keeps the morning digests waiting while any of
// today's document ingestion runs (daily or manual) is still queued or
// running, so the digest includes their recommendations, but never past the
// configured deadline. A source that never started today does not hold
// anything.
func (s *AutomaticScheduler) holdDigestsForIngestion(ctx context.Context, cfg *config.Config, now time.Time) (bool, error) {
	deadline := cfg.Scheduler.NotificationIngestionDeadline
	if !deadline.Enabled || !now.Before(dailyScheduledAt(now, deadline.Hour, deadline.Minute)) {
		return false, nil
	}
	today := now.Format(time.DateOnly)
	unfinished, err := s.tasks.CountUnfinishedForDay(ctx, dailyScheduledAt(now, 0, 0), ingestionTaskTypes...)
	if err != nil {
		return false, fmt.Errorf("check unfinished document ingestion before the digests: %w", err)
	}
	if unfinished > 0 && s.digestHoldLoggedFor != today {
		s.digestHoldLoggedFor = today
		if s.logger != nil {
			s.logger.InfoContext(ctx, "morning digests wait for document ingestion", "unfinished_runs", unfinished,
				"deadline", fmt.Sprintf("%02d:%02d", deadline.Hour, deadline.Minute))
		}
	}
	return unfinished > 0, nil
}

// OpenList never catches up outside its daily start minute after a restart.
func withinScheduledMinute(now, scheduledAt time.Time) bool {
	return !now.Before(scheduledAt) && now.Before(scheduledAt.Add(time.Minute))
}

func (s *AutomaticScheduler) handleStockDailyPreviousDay(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.marketData == nil {
		return nil, fmt.Errorf("market data service is unavailable")
	}
	var request StockDailySyncRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode stock daily scheduled task input: %w", err)
	}
	return s.marketData.CreateStockDailySyncRun(ctx, request)
}

func (s *AutomaticScheduler) handleSecurityMasterRefresh(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.marketData == nil {
		return nil, fmt.Errorf("market data service is unavailable")
	}
	var request SecurityMasterRefreshRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode security master refresh scheduled task input: %w", err)
	}
	return s.marketData.RefreshSecurityMaster(ctx, request)
}

func (s *AutomaticScheduler) handleHKDailySync(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.marketData == nil {
		return nil, fmt.Errorf("market data service is unavailable")
	}
	var request HKDailySyncRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode HK daily sync scheduled task input: %w", err)
	}
	return s.marketData.SyncHKDaily(ctx, request)
}

// EnqueueManualHKDailySync queues an out-of-schedule HK sync for the general
// lane (admin API).
func (s *AutomaticScheduler) EnqueueManualHKDailySync(ctx context.Context, request HKDailySyncRequest) (*db_model.ScheduledTaskRun, error) {
	cfg := s.runtime.Config()
	if cfg == nil || !cfg.MarketData.Enabled || !cfg.MarketData.HK.Enabled {
		return nil, fmt.Errorf("market_data.hk is disabled")
	}
	if _, err := hkSyncEndDate(request.EndDate, cfg, s.now()); err != nil {
		return nil, err
	}
	active, err := s.tasks.CountActive(ctx, domain.ScheduledTaskTypeHKDailySync)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, fmt.Errorf("%w: %s", ErrTaskAlreadyActive, domain.ScheduledTaskTypeHKDailySync)
	}
	return s.enqueueManual(ctx, domain.ScheduledTaskTypeHKDailySync, request)
}

func (s *AutomaticScheduler) handleEvaluationRecent(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.evaluation == nil {
		return nil, fmt.Errorf("recommendation evaluation service is unavailable")
	}
	var request RecommendationEvaluationRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode evaluation scheduled task input: %w", err)
	}
	return s.evaluation.CreateScheduledRun(ctx, request)
}

func (s *AutomaticScheduler) handleOpenListDocuments(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.externalDocuments == nil {
		return nil, fmt.Errorf("external document ingestion service is unavailable")
	}
	var request OpenListDocumentIngestionRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode OpenList document ingestion scheduled task input: %w", err)
	}
	return s.externalDocuments.SyncOpenList(ctx, request)
}

func (s *AutomaticScheduler) handleXueqiuDocuments(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.externalDocuments == nil {
		return nil, fmt.Errorf("external document ingestion service is unavailable")
	}
	var request WireDeskIngestionRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode Xueqiu document ingestion scheduled task input: %w", err)
	}
	return s.externalDocuments.SyncXueqiu(ctx, request)
}

func (s *AutomaticScheduler) handleTHSDocuments(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.externalDocuments == nil {
		return nil, fmt.Errorf("external document ingestion service is unavailable")
	}
	var request WireDeskIngestionRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode THS document ingestion scheduled task input: %w", err)
	}
	return s.externalDocuments.SyncTHS(ctx, request)
}

func (s *AutomaticScheduler) handleEastmoneyDocuments(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.externalDocuments == nil {
		return nil, fmt.Errorf("external document ingestion service is unavailable")
	}
	var request WireDeskIngestionRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode Eastmoney document ingestion scheduled task input: %w", err)
	}
	return s.externalDocuments.SyncEastmoney(ctx, request)
}

// EnqueueManualXueqiuRun queues an out-of-schedule Xueqiu run for the xueqiu
// lane (admin API). It never runs inline in the HTTP request.
func (s *AutomaticScheduler) EnqueueManualXueqiuRun(ctx context.Context, request WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error) {
	return s.enqueueManualWireDeskRun(ctx, xueqiuWireDesk, domain.ScheduledTaskTypeXueqiuDocuments, request)
}

// EnqueueManualTHSRun queues an out-of-schedule Tonghuashun run for the ths
// lane (admin API). It never runs inline in the HTTP request.
func (s *AutomaticScheduler) EnqueueManualTHSRun(ctx context.Context, request WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error) {
	return s.enqueueManualWireDeskRun(ctx, thsWireDesk, domain.ScheduledTaskTypeTHSDocuments, request)
}

// EnqueueManualEastmoneyRun queues an out-of-schedule East Money run for the eastmoney
// lane (admin API). It never runs inline in the HTTP request.
func (s *AutomaticScheduler) EnqueueManualEastmoneyRun(ctx context.Context, request WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error) {
	return s.enqueueManualWireDeskRun(ctx, eastmoneyWireDesk, domain.ScheduledTaskTypeEastmoneyDocuments, request)
}

func (s *AutomaticScheduler) enqueueManualWireDeskRun(ctx context.Context, desc wireDeskSource, taskType domain.ScheduledTaskType, request WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error) {
	cfg := s.runtime.Config()
	if cfg == nil || !desc.config(cfg).Enabled {
		return nil, fmt.Errorf("%s document ingestion is disabled", desc.label)
	}
	if request.MaxArticles < 0 {
		return nil, fmt.Errorf("max_articles must not be negative")
	}
	request.Manual = true
	return s.enqueueManual(ctx, taskType, request)
}

// enqueueManual queues an out-of-schedule run that the task's own lane picks
// up immediately; it never runs inline in an HTTP request.
func (s *AutomaticScheduler) enqueueManual(ctx context.Context, taskType domain.ScheduledTaskType, input any) (*db_model.ScheduledTaskRun, error) {
	now := s.now()
	_, run, err := s.tasks.Enqueue(ctx, taskType, "manual-"+now.UTC().Format("20060102T150405.000000000Z"), now, input)
	return run, err
}

// EnqueueManualOpenListRun queues an out-of-schedule OpenList scan.
func (s *AutomaticScheduler) EnqueueManualOpenListRun(ctx context.Context, request OpenListDocumentIngestionRequest) (*db_model.ScheduledTaskRun, error) {
	cfg := s.runtime.Config()
	if cfg == nil || !cfg.ExternalDocuments.OpenList.Enabled {
		return nil, fmt.Errorf("OpenList document ingestion is disabled")
	}
	request.Manual = true
	return s.enqueueManual(ctx, domain.ScheduledTaskTypeOpenListDocuments, request)
}

// RerunTask queues a manual run of the same task with the same input as an
// earlier run. Trading tasks stay with their own controls.
func (s *AutomaticScheduler) RerunTask(ctx context.Context, runID int64) (*db_model.ScheduledTaskRun, error) {
	original, err := s.tasks.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	taskType := domain.ScheduledTaskType(original.TaskType)
	if !rerunnableTaskTypes[taskType] {
		return nil, fmt.Errorf("%w: %s", ErrTaskNotRerunnable, taskType)
	}
	active, err := s.tasks.CountActive(ctx, taskType)
	if err != nil {
		return nil, err
	}
	if active > 0 {
		return nil, fmt.Errorf("%w: %s", ErrTaskAlreadyActive, taskType)
	}
	switch taskType {
	case domain.ScheduledTaskTypeOpenListDocuments:
		var request OpenListDocumentIngestionRequest
		if err := json.Unmarshal(original.InputJSON, &request); err != nil {
			return nil, fmt.Errorf("decode OpenList run %d input: %w", runID, err)
		}
		return s.EnqueueManualOpenListRun(ctx, request)
	case domain.ScheduledTaskTypeXueqiuDocuments, domain.ScheduledTaskTypeTHSDocuments, domain.ScheduledTaskTypeEastmoneyDocuments:
		var request WireDeskIngestionRequest
		if err := json.Unmarshal(original.InputJSON, &request); err != nil {
			return nil, fmt.Errorf("decode %s run %d input: %w", taskType, runID, err)
		}
		desc := map[domain.ScheduledTaskType]wireDeskSource{
			domain.ScheduledTaskTypeXueqiuDocuments:    xueqiuWireDesk,
			domain.ScheduledTaskTypeTHSDocuments:       thsWireDesk,
			domain.ScheduledTaskTypeEastmoneyDocuments: eastmoneyWireDesk,
		}[taskType]
		return s.enqueueManualWireDeskRun(ctx, desc, taskType, request)
	case domain.ScheduledTaskTypeConsensusNotification:
		return s.EnqueueManualNotificationRun(ctx, NotificationKindConsensus)
	case domain.ScheduledTaskTypeTopBloggerNotification:
		return s.EnqueueManualNotificationRun(ctx, NotificationKindTopBlogger)
	default:
		// Market data, evaluation and master data runs repeat their input as is.
		return s.enqueueManual(ctx, taskType, json.RawMessage(original.InputJSON))
	}
}

var rerunnableTaskTypes = map[domain.ScheduledTaskType]bool{
	domain.ScheduledTaskTypeStockDailyPreviousDay:  true,
	domain.ScheduledTaskTypeEvaluationRecent:       true,
	domain.ScheduledTaskTypeOpenListDocuments:      true,
	domain.ScheduledTaskTypeSecurityMasterRefresh:  true,
	domain.ScheduledTaskTypeXueqiuDocuments:        true,
	domain.ScheduledTaskTypeTHSDocuments:           true,
	domain.ScheduledTaskTypeEastmoneyDocuments:     true,
	domain.ScheduledTaskTypeConsensusNotification:  true,
	domain.ScheduledTaskTypeTopBloggerNotification: true,
	domain.ScheduledTaskTypeHKDailySync:            true,
	domain.ScheduledTaskTypeBloggerPoolDiscovery:   true,
	domain.ScheduledTaskTypeBloggerPoolAdmission:   true,
	domain.ScheduledTaskTypeBloggerPoolTrial:       true,
	domain.ScheduledTaskTypeBloggerPoolReview:      true,
	domain.ScheduledTaskTypeBloggerPoolPolling:     true,
}

func (s *AutomaticScheduler) notificationHandler(kind string) ScheduledTaskHandler {
	return func(ctx context.Context, _ json.RawMessage) (any, error) {
		if s.notifications == nil {
			return nil, fmt.Errorf("notification service is unavailable")
		}
		return s.notifications.Run(ctx, kind, false)
	}
}

// PreviewNotification builds a digest without publishing or recording it.
func (s *AutomaticScheduler) PreviewNotification(ctx context.Context, kind string) (*NotificationResult, error) {
	if s.notifications == nil {
		return nil, fmt.Errorf("notification service is unavailable")
	}
	return s.notifications.Run(ctx, kind, true)
}

// EnqueueManualNotificationRun queues an out-of-schedule digest for the
// notify lane (admin API); it never publishes inline in the HTTP request.
func (s *AutomaticScheduler) EnqueueManualNotificationRun(ctx context.Context, kind string) (*db_model.ScheduledTaskRun, error) {
	taskType := domain.ScheduledTaskTypeConsensusNotification
	switch kind {
	case NotificationKindConsensus:
	case NotificationKindTopBlogger:
		taskType = domain.ScheduledTaskTypeTopBloggerNotification
	default:
		return nil, fmt.Errorf("unsupported notification kind %q", kind)
	}
	return s.enqueueManual(ctx, taskType, NotificationTaskInput{Manual: true})
}

func (s *AutomaticScheduler) handleTradingDecision(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.trading == nil {
		return nil, fmt.Errorf("trading service is unavailable")
	}
	var request tradingservice.RunRequest
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode trading decision scheduled task input: %w", err)
	}
	if request.TriggerType == "PRE_OPEN" && s.now().In(config.ChinaLocation).Format("15:04:05") >= "10:00:00" {
		return map[string]any{"skipped": "MISSED_PREOPEN_WINDOW"}, nil
	}
	return s.trading.StartRun(ctx, request)
}

func (s *AutomaticScheduler) handleTradingReconciliation(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.trading == nil {
		return nil, fmt.Errorf("trading service is unavailable")
	}
	var request struct {
		RunType string `json:"run_type"`
	}
	if err := json.Unmarshal(rawInput, &request); err != nil {
		return nil, fmt.Errorf("decode trading reconciliation scheduled task input: %w", err)
	}
	return s.trading.QueueReconciliation(ctx, request.RunType, s.now())
}

func (s *AutomaticScheduler) handleTradingPreflight(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.trading == nil {
		return nil, fmt.Errorf("trading service is unavailable")
	}
	return s.trading.QueueReconciliation(ctx, "PREFLIGHT", s.now())
}

func (s *AutomaticScheduler) handleTradingCancelOpen(ctx context.Context, rawInput json.RawMessage) (any, error) {
	if s.trading == nil {
		return nil, fmt.Errorf("trading service is unavailable")
	}
	return s.trading.QueueReconciliation(ctx, "CANCEL_SESSION_END", s.now())
}
