package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func operationsTestConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.Scheduler.Enabled = true
	cfg.Scheduler.THSDocumentIngestion = config.DailyTaskScheduleConfig{Enabled: true, Hour: 1}
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Scheduler.NotificationIngestionDeadline = config.DailyTaskScheduleConfig{Enabled: true, Hour: 9, Minute: 15}
	cfg.ExternalDocuments.THS.Enabled = true
	cfg.Notifications.Ntfy.Enabled = true
	cfg.Notifications.Consensus.Enabled = true
	return cfg
}

func clock(day time.Time, hour, minute int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, config.ChinaLocation)
}

func timePointer(at time.Time) *time.Time { return &at }

func taskRun(id int64, taskType domain.ScheduledTaskType, key, status string, startedAt, finishedAt *time.Time, output any) db_model.ScheduledTaskRun {
	raw, _ := json.Marshal(output)
	return db_model.ScheduledTaskRun{ID: id, TaskType: uint16(taskType), TaskKey: key, Status: status, StartedAt: startedAt, FinishedAt: finishedAt, OutputJSON: raw}
}

func TestFailedTaskAlertsOnlyCoverRecentFailures(t *testing.T) {
	now := time.Date(2026, time.December, 14, 9, 0, 0, 0, config.ChinaLocation)
	runs := []db_model.ScheduledTaskRun{
		taskRun(1, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", "FAILED", nil, timePointer(now.Add(-time.Hour)), nil),
		taskRun(2, domain.ScheduledTaskTypeOpenListDocuments, "2026-12-13", "FAILED", nil, timePointer(now.Add(-7*time.Hour)), nil),
		taskRun(3, domain.ScheduledTaskTypeXueqiuDocuments, "2026-12-14", "SUCCEEDED", nil, timePointer(now.Add(-time.Hour)), nil),
	}
	runs[0].ErrorMessage = "agent returned FAILED status"
	alerts := failedTaskAlerts(runs, now)
	require.Len(t, alerts, 1)
	require.Equal(t, "task_failed:1", alerts[0].key)
	require.Equal(t, "同花顺入库失败", alerts[0].title)
	require.Contains(t, alerts[0].body, "agent returned FAILED status")
}

func TestIngestionErrorAlertsCountFailedAndUnstoredPosts(t *testing.T) {
	now := time.Date(2026, time.December, 14, 9, 0, 0, 0, config.ChinaLocation)
	finished := timePointer(now.Add(-30 * time.Minute))
	runs := []db_model.ScheduledTaskRun{
		taskRun(1, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", "SUCCEEDED", nil, finished,
			WireDeskIngestionResponse{FetchedCount: 100, SucceededCount: 97, FailedCount: 2, NotStoredCount: 1, Errors: []string{"post 1: llm http 429"}}),
		taskRun(2, domain.ScheduledTaskTypeXueqiuDocuments, "2026-12-14", "SUCCEEDED", nil, finished, WireDeskIngestionResponse{FetchedCount: 10, SucceededCount: 10}),
		taskRun(3, domain.ScheduledTaskTypeOpenListDocuments, "2026-12-14", "SUCCEEDED", nil, finished, OpenListDocumentIngestionResponse{FailedCount: 3}),
	}
	alerts := ingestionErrorAlerts(runs, now)
	require.Len(t, alerts, 1)
	require.Equal(t, "同花顺入库有 3 篇没处理成功", alerts[0].title)
	require.Contains(t, alerts[0].body, "llm http 429")
}

func TestManualTargetSupplementFailuresAlert(t *testing.T) {
	now := time.Date(2026, time.December, 14, 15, 0, 0, 0, config.ChinaLocation)
	finished := timePointer(now.Add(-20 * time.Minute))
	runs := []db_model.ScheduledTaskRun{
		taskRun(1, domain.ScheduledTaskTypeTargetSupplement, "manual-a", "FAILED", nil, finished, nil),
		taskRun(2, domain.ScheduledTaskTypeTargetSupplement, "manual-b", "SUCCEEDED", nil, finished,
			TargetSupplementOutput{Documents: 40, Supplemented: 30, Unchanged: 7, Failed: 3, Errors: []string{"document 9: llm http 429"}}),
		taskRun(3, domain.ScheduledTaskTypeTargetSupplement, "manual-c", "SUCCEEDED", nil, finished, TargetSupplementOutput{Documents: 5, Supplemented: 5}),
		taskRun(4, domain.ScheduledTaskTypeTargetSupplement, "manual-d", "SUCCEEDED", nil, timePointer(now.Add(-7*time.Hour)), TargetSupplementOutput{Documents: 5, Failed: 5}),
	}
	runs[0].ErrorMessage = "queue evaluation of supplemented documents: deadlock"

	failed := failedTaskAlerts(runs, now)
	require.Len(t, failed, 1)
	require.Equal(t, "标的补分析失败", failed[0].title)
	require.Contains(t, failed[0].body, "deadlock")

	partial := supplementErrorAlerts(runs, now)
	require.Len(t, partial, 1, "a clean run and one finished before the lookback stay quiet")
	require.Equal(t, "supplement_errors:2", partial[0].key)
	require.Equal(t, "标的补分析有 3 篇失败", partial[0].title)
	require.Contains(t, partial[0].body, "llm http 429")
	require.Contains(t, alertTaskTypes(), domain.ScheduledTaskTypeTargetSupplement)
}

func TestMissingTaskAlertsWaitForTheGraceAndTheDigestDeadline(t *testing.T) {
	cfg := operationsTestConfig()
	day := time.Date(2026, time.December, 14, 0, 0, 0, 0, config.ChinaLocation)
	require.Empty(t, missingTaskAlerts(cfg, nil, clock(day, 1, 10)), "within the grace period")

	alerts := missingTaskAlerts(cfg, nil, clock(day, 1, 20))
	require.Len(t, alerts, 1)
	require.Equal(t, "task_missing:12:2026-12-14", alerts[0].key)

	started := []db_model.ScheduledTaskRun{taskRun(1, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", "RUNNING", nil, nil, nil)}
	require.Empty(t, missingTaskAlerts(cfg, started, clock(day, 1, 20)))

	manual := taskRun(2, domain.ScheduledTaskTypeTHSDocuments, "manual-20261213T175500.000000000Z", "SUCCEEDED", nil, nil, nil)
	manual.ScheduledAt = clock(day, 1, 55)
	require.Empty(t, missingTaskAlerts(cfg, []db_model.ScheduledTaskRun{manual}, clock(day, 3, 0)), "a manual run today counts as today's run")

	// The digest may legitimately wait until 09:15, so it only counts as
	// missing 15 minutes after the deadline.
	require.Len(t, missingTaskAlerts(cfg, started, clock(day, 9, 20)), 0)
	alerts = missingTaskAlerts(cfg, started, clock(day, 9, 31))
	require.Len(t, alerts, 1)
	require.Equal(t, "多人共识推送今天没有启动", alerts[0].title)

	cfg.ExternalDocuments.THS.Enabled = false
	require.Len(t, missingTaskAlerts(cfg, nil, clock(day, 2, 0)), 0, "a disabled source is not expected to run")
}

func TestDigestDeadlineAlertNamesTheUnfinishedSources(t *testing.T) {
	cfg := operationsTestConfig()
	day := time.Date(2026, time.December, 14, 0, 0, 0, 0, config.ChinaLocation)
	digest := taskRun(10, domain.ScheduledTaskTypeConsensusNotification, "2026-12-14", "SUCCEEDED", timePointer(clock(day, 9, 15)), timePointer(clock(day, 9, 16)), nil)
	ths := taskRun(11, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", "SUCCEEDED", timePointer(clock(day, 1, 0)), timePointer(clock(day, 9, 40)), nil)
	xueqiu := taskRun(12, domain.ScheduledTaskTypeXueqiuDocuments, "2026-12-14", "SUCCEEDED", timePointer(clock(day, 5, 0)), timePointer(clock(day, 6, 0)), nil)

	alerts := digestDeadlineAlerts(cfg, []db_model.ScheduledTaskRun{digest, ths, xueqiu}, clock(day, 9, 20))
	require.Len(t, alerts, 1)
	require.Contains(t, alerts[0].body, "同花顺入库")
	require.NotContains(t, alerts[0].body, "雪球入库")

	early := digest
	early.StartedAt = timePointer(clock(day, 8, 45))
	require.Empty(t, digestDeadlineAlerts(cfg, []db_model.ScheduledTaskRun{early, ths}, clock(day, 9, 20)), "digests that went out before the deadline did not wait in vain")
}

func TestMedianMissingUsesUpToSevenComparableSyncs(t *testing.T) {
	runs := []db_model.MarketDataSyncRun{
		{Status: "PARTIAL_FAILED", MissingCount: 500}, {Status: "FAILED", MissingCount: 8000},
		{Status: "PARTIAL_FAILED", MissingCount: 700}, {Status: "SUCCEEDED", MissingCount: 510},
	}
	require.Equal(t, 510.0, medianMissing(runs, 7))
	require.Equal(t, 600.0, medianMissing(runs, 2))
	require.Zero(t, medianMissing(nil, 7))
}

func TestRunSummaryPicksTheUsefulNumbers(t *testing.T) {
	raw, _ := json.Marshal(WireDeskIngestionResponse{FetchedCount: 9, SucceededCount: 7, FailedCount: 1, NotStoredCount: 1, AckedCount: 8, Errors: []string{"  boom  "}})
	summary := runSummary(domain.ScheduledTaskTypeTHSDocuments, raw, nil, nil)
	require.Equal(t, 9, summary["fetched"])
	require.Equal(t, 1, summary["failed"])
	require.Equal(t, "boom", summary["first_error"])

	skipped, _ := json.Marshal(map[string]string{"skip_reason": "MISSED_THS_START_WINDOW"})
	require.Equal(t, map[string]any{"skip_reason": "MISSED_THS_START_WINDOW"}, runSummary(domain.ScheduledTaskTypeTHSDocuments, skipped, nil, nil))

	stock, _ := json.Marshal(StockDailySyncResponse{SyncRunID: 7, TradeDate: "2026-12-11"})
	summary = runSummary(domain.ScheduledTaskTypeStockDailyPreviousDay, stock, map[int64]db_model.MarketDataSyncRun{7: {Status: "PARTIAL_FAILED", MissingCount: 523}}, nil)
	require.Equal(t, "PARTIAL_FAILED", summary["sync_status"])
	require.EqualValues(t, 523, summary["missing"])
}

func TestOperationSourcesFillEveryDayNewestFirst(t *testing.T) {
	since := time.Date(2026, time.December, 12, 0, 0, 0, 0, config.ChinaLocation)
	counts := []dal.ExternalDocumentDailyCount{
		{Day: "2026-12-12", SourceType: 3, IngestionStatus: 5, DocumentStatus: "PLANNED", Count: 4},
		{Day: "2026-12-12", SourceType: 3, IngestionStatus: 5, DocumentStatus: "INVALID", Count: 6},
		{Day: "2026-12-12", SourceType: 3, IngestionStatus: 6, DocumentStatus: "INVALID", Count: 1},
		{Day: "2026-12-13", SourceType: 3, IngestionStatus: 4, DocumentStatus: "", Count: 2},
	}
	sources := operationSources(counts, since, 2)
	require.Equal(t, "ths", sources[0].Source)
	require.Equal(t, []OperationSourceDay{
		{Date: "2026-12-13", Discovered: 2, InProgress: 2},
		{Date: "2026-12-12", Discovered: 11, Planned: 4, Invalid: 6, Failed: 1},
	}, sources[0].Days)
	require.Equal(t, []OperationSourceDay{{Date: "2026-12-13"}, {Date: "2026-12-12"}}, sources[3].Days, "OpenList without documents still lists both days")
}

func TestPreviousTradingDayUsesTheCalendarAndFallsBackToWeekdays(t *testing.T) {
	cfg := &config.Config{}
	cfg.Trading.Calendar = config.TradingCalendarConfig{CoverageFrom: "2026-12-01", CoverageTo: "2026-12-31",
		OpenDates: []string{"2026-12-10", "2026-12-11", "2026-12-14"}}
	sunday := time.Date(2026, time.December, 13, 7, 30, 0, 0, config.ChinaLocation)
	require.Equal(t, "2026-12-11", previousTradingDay(cfg, sunday).Format(time.DateOnly))

	cfg.Trading.Calendar = config.TradingCalendarConfig{}
	monday := time.Date(2027, time.January, 4, 7, 30, 0, 0, config.ChinaLocation)
	require.Equal(t, "2027-01-01", previousTradingDay(cfg, monday).Format(time.DateOnly), "outside the calendar weekdays stand in")
}

func TestManualOpenListRunSkipsTheStartWindowButNotACrashedAttempt(t *testing.T) {
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	cfg.ExternalDocuments.OpenList.Enabled = true
	input, err := json.Marshal(OpenListDocumentIngestionRequest{Manual: true})
	require.NoError(t, err)
	run := &db_model.ScheduledTaskRun{TaskKey: "manual-20261213T100000.000000000Z", InputJSON: input, AttemptCount: 1}
	reason, err := openListScheduledRunSkipReason(run, cfg, time.Date(2026, time.December, 13, 15, 0, 0, 0, config.ChinaLocation))
	require.NoError(t, err)
	require.Empty(t, reason, "manual runs ignore the disabled schedule and the start minute")

	run.AttemptCount = 2
	reason, err = openListScheduledRunSkipReason(run, cfg, time.Now())
	require.NoError(t, err)
	require.Equal(t, "OPENLIST_ATTEMPT_ALREADY_STARTED", reason)

	run.AttemptCount = 1
	cfg.ExternalDocuments.OpenList.Enabled = false
	reason, err = openListScheduledRunSkipReason(run, cfg, time.Now())
	require.NoError(t, err)
	require.Equal(t, "OPENLIST_SOURCE_DISABLED", reason)
}

func TestLLMPoolStatsReportInUseSlots(t *testing.T) {
	pools, err := NewProcessingPools(1, 2)
	require.NoError(t, err)
	release, err := pools.AcquireLLM(context.Background())
	require.NoError(t, err)
	require.Equal(t, PoolStats{Capacity: 2, InUse: 1}, pools.LLMStats())
	release()
	require.Equal(t, PoolStats{Capacity: 2}, pools.LLMStats())
}

func TestWaitForIdleLLMYieldsToWaitingRequests(t *testing.T) {
	pools, err := NewProcessingPools(1, 1)
	require.NoError(t, err)
	held, err := pools.AcquireLLM(context.Background())
	require.NoError(t, err)

	blocked, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, pools.WaitForIdleLLM(blocked, 5*time.Millisecond), context.DeadlineExceeded, "no free slot")

	// A foreground request queues behind the held slot and takes it on release.
	taken := make(chan func(), 1)
	go func() {
		release, err := pools.AcquireLLM(context.Background())
		if err == nil {
			taken <- release
		}
	}()
	require.Eventually(t, func() bool { return pools.LLMStats().Waiting == 1 }, time.Second, time.Millisecond)
	held()
	foreground := <-taken
	stillBusy, cancelBusy := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelBusy()
	require.Error(t, pools.WaitForIdleLLM(stillBusy, 5*time.Millisecond), "the freed slot went to the waiting request")

	foreground()
	require.NoError(t, pools.WaitForIdleLLM(context.Background(), 5*time.Millisecond))
}
