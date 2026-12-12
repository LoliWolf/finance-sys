//go:build cgo

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/ntfy"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func digestGateFixture(t *testing.T) (*AutomaticScheduler, *ScheduledTaskService, *config.Config, func(hour, minute int) time.Time, func() int64) {
	t.Helper()
	scheduler, tasks, cfg, _ := openListScheduleFixture(t)
	cfg.Scheduler.OpenListDocumentIngestion.Enabled = false
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Scheduler.TopBloggerNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	cfg.Scheduler.NotificationIngestionDeadline = config.DailyTaskScheduleConfig{Enabled: true, Hour: 9, Minute: 15}
	at := func(hour, minute int) time.Time {
		return time.Date(2026, time.December, 14, hour, minute, 0, 0, config.ChinaLocation)
	}
	digests := func() int64 {
		var count int64
		require.NoError(t, tasks.db.Model(&db_model.ScheduledTaskRun{}).Where("task_type IN ?", []int{14, 15}).Count(&count).Error)
		return count
	}
	return scheduler, tasks, cfg, at, digests
}

func setRunStatus(t *testing.T, tasks *ScheduledTaskService, id int64, status string) {
	t.Helper()
	require.NoError(t, tasks.db.Model(&db_model.ScheduledTaskRun{}).Where("id = ?", id).Update("status", status).Error)
}

func TestDigestsWaitForTodaysIngestionToFinish(t *testing.T) {
	scheduler, tasks, cfg, at, digests := digestGateFixture(t)
	ctx := context.Background()
	_, ths, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", at(1, 0), WireDeskIngestionRequest{})
	require.NoError(t, err)
	setRunStatus(t, tasks, ths.ID, ScheduledTaskStatusRunning)
	// Yesterday's leftover run must not hold today's digests.
	_, old, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeEastmoneyDocuments, "2026-12-13", at(3, 0).AddDate(0, 0, -1), WireDeskIngestionRequest{})
	require.NoError(t, err)
	setRunStatus(t, tasks, old.ID, ScheduledTaskStatusRunning)

	for _, now := range []time.Time{at(8, 30), at(9, 0)} {
		require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, now))
		require.Zero(t, digests(), "digests wait while THS still runs at %s", now.Format("15:04"))
	}
	setRunStatus(t, tasks, ths.ID, ScheduledTaskStatusSucceeded)
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(9, 1)))
	require.EqualValues(t, 2, digests())

	var digest db_model.ScheduledTaskRun
	require.NoError(t, tasks.db.Where("task_type = ?", 14).First(&digest).Error)
	require.Equal(t, "2026-12-14", digest.TaskKey)
	require.True(t, digest.ScheduledAt.Equal(at(8, 30)), "the run keeps its scheduled time; started_at shows the wait")
}

func TestDigestsGoOutAtTheDeadlineWhileIngestionStillRuns(t *testing.T) {
	scheduler, tasks, cfg, at, digests := digestGateFixture(t)
	ctx := context.Background()
	_, eastmoney, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeEastmoneyDocuments, "2026-12-14", at(3, 0), WireDeskIngestionRequest{})
	require.NoError(t, err)
	setRunStatus(t, tasks, eastmoney.ID, ScheduledTaskStatusRunning)

	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(9, 14)))
	require.Zero(t, digests())
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(9, 15)))
	require.EqualValues(t, 2, digests())
}

func TestDigestsDoNotWaitWithoutADeadline(t *testing.T) {
	scheduler, tasks, cfg, at, digests := digestGateFixture(t)
	cfg.Scheduler.NotificationIngestionDeadline.Enabled = false
	ctx := context.Background()
	_, ths, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeTHSDocuments, "2026-12-14", at(1, 0), WireDeskIngestionRequest{})
	require.NoError(t, err)
	setRunStatus(t, tasks, ths.ID, ScheduledTaskStatusRunning)
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(8, 30)))
	require.EqualValues(t, 2, digests())
}

func TestDigestsAlsoWaitForTodaysManualIngestion(t *testing.T) {
	scheduler, tasks, cfg, at, digests := digestGateFixture(t)
	ctx := context.Background()
	_, manual, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeTHSDocuments, "manual-20261213T175500.000000000Z", at(1, 55), WireDeskIngestionRequest{Manual: true})
	require.NoError(t, err)
	setRunStatus(t, tasks, manual.ID, ScheduledTaskStatusRunning)
	// A manual run queued yesterday does not count for today.
	_, old, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeXueqiuDocuments, "manual-20261212T100000.000000000Z", at(18, 0).AddDate(0, 0, -2), WireDeskIngestionRequest{Manual: true})
	require.NoError(t, err)
	setRunStatus(t, tasks, old.ID, ScheduledTaskStatusRunning)

	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(8, 40)))
	require.Zero(t, digests())
	setRunStatus(t, tasks, manual.ID, ScheduledTaskStatusSucceeded)
	require.NoError(t, scheduler.enqueueDueTasks(ctx, cfg, at(8, 41)))
	require.EqualValues(t, 2, digests())
}

func TestRerunTaskRepeatsTheRunAsAManualRun(t *testing.T) {
	scheduler, tasks, cfg, now := openListScheduleFixture(t)
	cfg.ExternalDocuments.THS = config.WireDeskDocumentSourceConfig{Enabled: true}
	scheduler.runtime = config.NewRuntime(&config.Snapshot{Config: cfg})
	scheduler.now = func() time.Time { return now }
	ctx := context.Background()

	_, stock, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeStockDailyPreviousDay, "2026-11-06", now, StockDailySyncRequest{TradeDate: "2026-11-05"})
	require.NoError(t, err)
	setRunStatus(t, tasks, stock.ID, ScheduledTaskStatusFailed)
	rerun, err := scheduler.RerunTask(ctx, stock.ID)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(rerun.TaskKey, "manual-"))
	require.JSONEq(t, `{"trade_date":"2026-11-05"}`, string(rerun.InputJSON))
	_, err = scheduler.RerunTask(ctx, stock.ID)
	require.ErrorIs(t, err, ErrTaskAlreadyActive, "the queued manual run blocks a second click")

	_, ths, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeTHSDocuments, "2026-11-06", now, WireDeskIngestionRequest{})
	require.NoError(t, err)
	setRunStatus(t, tasks, ths.ID, ScheduledTaskStatusSucceeded)
	thsRerun, err := scheduler.RerunTask(ctx, ths.ID)
	require.NoError(t, err)
	var request WireDeskIngestionRequest
	require.NoError(t, json.Unmarshal(thsRerun.InputJSON, &request))
	require.True(t, request.Manual, "a wire desk rerun bypasses the start-minute check")

	_, trading, err := tasks.Enqueue(ctx, domain.ScheduledTaskTypeTradingPreflight, "2026-11-06-v1", now, map[string]any{})
	require.NoError(t, err)
	_, err = scheduler.RerunTask(ctx, trading.ID)
	require.ErrorIs(t, err, ErrTaskNotRerunnable)
	_, err = scheduler.RerunTask(ctx, 999999)
	require.ErrorIs(t, err, dal.ErrNotFound)
}

type flakyPublisher struct {
	failures int
	messages []ntfy.Message
}

func (p *flakyPublisher) Publish(_ context.Context, _ string, _ time.Duration, message ntfy.Message) (string, error) {
	if p.failures > 0 {
		p.failures--
		return "", errors.New("ntfy unavailable")
	}
	p.messages = append(p.messages, message)
	return fmt.Sprintf("alert-%d", len(p.messages)), nil
}

func TestOperationAlertsAreSentOnceAndRetriedAfterAFailedPublish(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec(`CREATE TABLE operation_alerts (
		id INTEGER PRIMARY KEY AUTOINCREMENT, rule TEXT NOT NULL, dedupe_key TEXT NOT NULL UNIQUE, title TEXT NOT NULL,
		body TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'PENDING', attempt_count INTEGER NOT NULL DEFAULT 0,
		message_id TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '', detected_at DATETIME NOT NULL,
		sent_at DATETIME, created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP)`).Error)
	cfg := &config.Config{}
	cfg.Notifications.Ntfy = config.NtfyNotificationConfig{BaseURL: "http://ntfy.test", Topic: "notify", LinkBaseURL: "http://console.test/", RequestTimeoutMS: 1000}
	cfg.Notifications.Alerts = config.OperationAlertConfig{Enabled: true, Topic: "financesys-alerts", Priority: 4}
	publisher := &flakyPublisher{failures: 1}
	service := NewOperationAlertService(db, nil, nil, publisher, nil)
	now := time.Date(2026, time.December, 14, 9, 0, 0, 0, config.ChinaLocation)
	ctx := context.Background()
	alert := operationAlert{rule: "task_failed", key: "task_failed:7", title: "同花顺入库失败", body: "llm http 429"}

	require.Error(t, service.raise(ctx, cfg, alert, now), "the first publish fails")
	require.NoError(t, service.raise(ctx, cfg, alert, now), "the same key is never raised twice")
	require.Empty(t, publisher.messages)

	require.NoError(t, service.retryFailed(ctx, cfg, now))
	require.Len(t, publisher.messages, 1)
	message := publisher.messages[0]
	require.Equal(t, "financesys-alerts", message.Topic)
	require.Equal(t, "运维告警 · 同花顺入库失败", message.Title)
	require.Equal(t, "http://console.test/operations", message.Click)

	var stored db_model.OperationAlert
	require.NoError(t, db.First(&stored).Error)
	require.Equal(t, "SENT", stored.Status)
	require.EqualValues(t, 2, stored.AttemptCount)
	require.Equal(t, "alert-1", stored.MessageID)

	require.NoError(t, service.retryFailed(ctx, cfg, now))
	require.Len(t, publisher.messages, 1, "a sent alert is not repeated")
}
