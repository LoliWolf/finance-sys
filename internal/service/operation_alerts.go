package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/ntfy"

	"gorm.io/gorm"
)

const (
	// alertLookback bounds how old a finished run may be and still raise an
	// alert, so the first check after a deployment does not replay history.
	alertLookback = 6 * time.Hour
	// alertMissingGrace is how long after its start time a daily task may
	// still be missing before it counts as not started.
	alertMissingGrace = 15 * time.Minute
	// alertDeskFailureThreshold consecutive failed probes mark a desk down.
	alertDeskFailureThreshold = 3
	alertMaxDeliveryAttempts  = 5
	alertBodyLimit            = 900
)

// manualAlertTasks are operator-started task types outside the daily
// schedule. Their failures alert like a daily task's; trading tasks keep
// their own controls.
var manualAlertTasks = []struct {
	taskType domain.ScheduledTaskType
	label    string
}{
	{domain.ScheduledTaskTypeTargetSupplement, "标的补分析"},
}

// alertTaskTypes are the task types whose runs the alert rules read.
func alertTaskTypes() []domain.ScheduledTaskType {
	types := operationTaskTypes()
	for _, task := range manualAlertTasks {
		types = append(types, task.taskType)
	}
	return types
}

// operationAlert is one problem worth telling the operator about.
type operationAlert struct {
	rule  string
	key   string
	title string
	body  string
}

// OperationAlertService turns operational problems into ntfy messages on the
// alert topic, each at most once (operation_alerts.dedupe_key).
type OperationAlertService struct {
	db        *gorm.DB
	tasks     *ScheduledTaskService
	probe     *OperationsProbe
	publisher NotificationPublisher
	logger    *slog.Logger
	now       func() time.Time
	// deskFailures counts consecutive failed probes; only the alert lane
	// touches it.
	deskFailures map[string]int
}

func NewOperationAlertService(db *gorm.DB, tasks *ScheduledTaskService, probe *OperationsProbe, publisher NotificationPublisher, logger *slog.Logger) *OperationAlertService {
	return &OperationAlertService{db: db, tasks: tasks, probe: probe, publisher: publisher, logger: logger, now: time.Now, deskFailures: map[string]int{}}
}

// Check evaluates every rule once, raises new alerts and retries failed
// deliveries. A failing rule does not stop the others.
func (s *OperationAlertService) Check(ctx context.Context, cfg *config.Config) error {
	if s == nil || cfg == nil || !cfg.Notifications.Alerts.Enabled {
		return nil
	}
	location, err := time.LoadLocation(cfg.Meta.Timezone)
	if err != nil {
		return fmt.Errorf("load alert timezone %q: %w", cfg.Meta.Timezone, err)
	}
	now := s.now().In(location)
	runs, err := s.tasks.ListSince(ctx, now.Add(-48*time.Hour), operationsMaxRuns, alertTaskTypes()...)
	if err != nil {
		return fmt.Errorf("list scheduled task runs for alerts: %w", err)
	}
	alerts := failedTaskAlerts(runs, now)
	alerts = append(alerts, ingestionErrorAlerts(runs, now)...)
	alerts = append(alerts, supplementErrorAlerts(runs, now)...)
	alerts = append(alerts, missingTaskAlerts(cfg, runs, now)...)
	alerts = append(alerts, digestDeadlineAlerts(cfg, runs, now)...)
	alerts = append(alerts, bloggerPoolAlerts(runs, now)...)
	var problems []error
	if found, err := s.evaluationAlerts(ctx, now); err != nil {
		problems = append(problems, err)
	} else {
		alerts = append(alerts, found...)
	}
	if found, err := s.marketSyncAlerts(ctx, cfg, now); err != nil {
		problems = append(problems, err)
	} else {
		alerts = append(alerts, found...)
	}
	alerts = append(alerts, s.deskAlerts(ctx, cfg, now)...)
	alerts = append(alerts, s.openListAlerts(ctx, cfg, now)...)
	for _, alert := range alerts {
		if err := s.raise(ctx, cfg, alert, now); err != nil {
			problems = append(problems, err)
		}
	}
	if err := s.retryFailed(ctx, cfg, now); err != nil {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}

func recentlyFinished(run db_model.ScheduledTaskRun, now time.Time) bool {
	return run.FinishedAt != nil && now.Sub(*run.FinishedAt) <= alertLookback
}

// runOfDay reports whether the run belongs to the local day of now: the daily
// run keyed by that date, or a manual run queued that day.
func runOfDay(run db_model.ScheduledTaskRun, now time.Time) bool {
	today := now.Format(time.DateOnly)
	if run.TaskKey == today {
		return true
	}
	return strings.HasPrefix(run.TaskKey, "manual-") && run.ScheduledAt.In(now.Location()).Format(time.DateOnly) == today
}

func operationLabel(taskType domain.ScheduledTaskType) string {
	if task, ok := operationTaskByType(taskType); ok {
		return task.label
	}
	for _, task := range manualAlertTasks {
		if task.taskType == taskType {
			return task.label
		}
	}
	return taskType.String()
}

func localClock(at time.Time, location *time.Location) string {
	return at.In(location).Format("01-02 15:04")
}

func failedTaskAlerts(runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	var alerts []operationAlert
	for _, run := range runs {
		if run.Status != ScheduledTaskStatusFailed || !recentlyFinished(run, now) {
			continue
		}
		alerts = append(alerts, operationAlert{
			rule:  "task_failed",
			key:   fmt.Sprintf("task_failed:%d", run.ID),
			title: operationLabel(domain.ScheduledTaskType(run.TaskType)) + "失败",
			body: fmt.Sprintf("计划 %s，%s 结束。\n%s", localClock(run.ScheduledAt, now.Location()), localClock(*run.FinishedAt, now.Location()),
				truncateRunes(strings.TrimSpace(run.ErrorMessage), 400)),
		})
	}
	return alerts
}

func ingestionErrorAlerts(runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	var alerts []operationAlert
	for _, run := range runs {
		taskType := domain.ScheduledTaskType(run.TaskType)
		if run.Status != ScheduledTaskStatusSucceeded || !recentlyFinished(run, now) || !wireDeskTaskType(taskType) {
			continue
		}
		var output WireDeskIngestionResponse
		if err := json.Unmarshal(run.OutputJSON, &output); err != nil || (output.FailedCount == 0 && output.NotStoredCount == 0) {
			continue
		}
		body := fmt.Sprintf("抓取 %d 篇：成功 %d，分析失败 %d，未入库 %d（留在队列等下次）。", output.FetchedCount, output.SucceededCount, output.FailedCount, output.NotStoredCount)
		if len(output.Errors) > 0 {
			body += "\n首个错误：" + truncateRunes(strings.TrimSpace(output.Errors[0]), 300)
		}
		alerts = append(alerts, operationAlert{
			rule:  "ingestion_errors",
			key:   fmt.Sprintf("ingestion_errors:%d", run.ID),
			title: fmt.Sprintf("%s有 %d 篇没处理成功", operationLabel(taskType), output.FailedCount+output.NotStoredCount),
			body:  body,
		})
	}
	return alerts
}

func wireDeskTaskType(taskType domain.ScheduledTaskType) bool {
	return taskType == domain.ScheduledTaskTypeXueqiuDocuments || taskType == domain.ScheduledTaskTypeTHSDocuments || taskType == domain.ScheduledTaskTypeEastmoneyDocuments
}

// supplementErrorAlerts flags target supplements that left documents behind
// with an error. The run itself succeeds; the failed documents keep their
// untrackable targets for another supplement.
func supplementErrorAlerts(runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	var alerts []operationAlert
	for _, run := range runs {
		if domain.ScheduledTaskType(run.TaskType) != domain.ScheduledTaskTypeTargetSupplement || run.Status != ScheduledTaskStatusSucceeded || !recentlyFinished(run, now) {
			continue
		}
		var output TargetSupplementOutput
		if err := json.Unmarshal(run.OutputJSON, &output); err != nil || output.Failed == 0 {
			continue
		}
		body := fmt.Sprintf("任务 #%d 共 %d 篇：补出推荐 %d 篇，无新增 %d 篇，失败 %d 篇。失败的文章保留未追踪记录，可在标的治理页重新提交。",
			run.ID, output.Documents, output.Supplemented, output.Unchanged, output.Failed)
		if len(output.Errors) > 0 {
			body += "\n首个错误：" + truncateRunes(strings.TrimSpace(output.Errors[0]), 300)
		}
		alerts = append(alerts, operationAlert{
			rule:  "supplement_errors",
			key:   fmt.Sprintf("supplement_errors:%d", run.ID),
			title: fmt.Sprintf("标的补分析有 %d 篇失败", output.Failed),
			body:  body,
		})
	}
	return alerts
}

// missingTaskAlerts flags enabled daily tasks with no run for today well
// after their start time. Document sources never catch up a missed start
// minute, so a missing run means the source is skipped for the day.
func missingTaskAlerts(cfg *config.Config, runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	if !cfg.Scheduler.Enabled {
		return nil
	}
	today := now.Format(time.DateOnly)
	seen := map[domain.ScheduledTaskType]bool{}
	for _, run := range runs {
		if runOfDay(run, now) {
			seen[domain.ScheduledTaskType(run.TaskType)] = true
		}
	}
	var alerts []operationAlert
	for _, task := range operationTasks {
		schedule := task.scheduledOn(cfg, now)
		if !schedule.Enabled || !task.active(cfg) || seen[task.taskType] {
			continue
		}
		expected := dailyScheduledAt(now, schedule.Hour, schedule.Minute)
		if task.group == "notification" {
			// Digests may wait for document ingestion until the deadline.
			if deadline := cfg.Scheduler.NotificationIngestionDeadline; deadline.Enabled {
				if limit := dailyScheduledAt(now, deadline.Hour, deadline.Minute); limit.After(expected) {
					expected = limit
				}
			}
		}
		if now.Before(expected.Add(alertMissingGrace)) {
			continue
		}
		alerts = append(alerts, operationAlert{
			rule:  "task_missing",
			key:   fmt.Sprintf("task_missing:%d:%s", task.taskType, today),
			title: task.label + "今天没有启动",
			body: fmt.Sprintf("计划 %02d:%02d 启动，到 %s 仍没有运行记录。服务若在启动那一分钟不在线，入库任务不会补跑，可在运行监控页手动重跑。",
				schedule.Hour, schedule.Minute, now.Format("15:04")),
		})
	}
	return alerts
}

// digestDeadlineAlerts flags a day whose digests went out at the deadline
// while a document source was still running.
func digestDeadlineAlerts(cfg *config.Config, runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	deadlineCfg := cfg.Scheduler.NotificationIngestionDeadline
	if !deadlineCfg.Enabled {
		return nil
	}
	deadline := dailyScheduledAt(now, deadlineCfg.Hour, deadlineCfg.Minute)
	today := now.Format(time.DateOnly)
	var digestStart *time.Time
	for _, run := range runs {
		taskType := domain.ScheduledTaskType(run.TaskType)
		if run.TaskKey != today || run.StartedAt == nil ||
			(taskType != domain.ScheduledTaskTypeConsensusNotification && taskType != domain.ScheduledTaskTypeTopBloggerNotification) {
			continue
		}
		if digestStart == nil || run.StartedAt.Before(*digestStart) {
			digestStart = run.StartedAt
		}
	}
	if digestStart == nil || digestStart.Before(deadline) {
		return nil
	}
	var unfinished []string
	for _, run := range runs {
		taskType := domain.ScheduledTaskType(run.TaskType)
		if !runOfDay(run, now) || !isIngestionTaskType(taskType) {
			continue
		}
		if run.FinishedAt == nil || run.FinishedAt.After(*digestStart) {
			unfinished = append(unfinished, operationLabel(taskType))
		}
	}
	if len(unfinished) == 0 {
		return nil
	}
	sort.Strings(unfinished)
	return []operationAlert{{
		rule:  "digest_deadline",
		key:   "digest_deadline:" + today,
		title: "推送等到截止时间仍有入库未完成",
		body: fmt.Sprintf("%s 推送已按截止时间 %02d:%02d 发出，%s 还没跑完，这部分推荐要等下一次推送。",
			digestStart.In(now.Location()).Format("15:04"), deadlineCfg.Hour, deadlineCfg.Minute, strings.Join(unfinished, "、")),
	}}
}

func isIngestionTaskType(taskType domain.ScheduledTaskType) bool {
	for _, candidate := range ingestionTaskTypes {
		if candidate == taskType {
			return true
		}
	}
	return false
}

func (s *OperationAlertService) evaluationAlerts(ctx context.Context, now time.Time) ([]operationAlert, error) {
	runs, err := dal.RecommendationEvaluationRuns.QueryByParam(ctx, s.db, dal.QueryParam{
		Orders: []dal.OrderParam{dal.OrderBy("id", true)},
		Limit:  20,
	})
	if err != nil {
		return nil, fmt.Errorf("list evaluation runs for alerts: %w", err)
	}
	var alerts []operationAlert
	for _, run := range runs {
		if run.Status != "FAILED" || run.FinishedAt == nil || now.Sub(*run.FinishedAt) > alertLookback {
			continue
		}
		alerts = append(alerts, operationAlert{
			rule:  "evaluation_failed",
			key:   fmt.Sprintf("evaluation_failed:%d", run.ID),
			title: "推荐表现评估失败",
			body:  fmt.Sprintf("评估任务 #%d（%s）失败：%s", run.ID, run.RunType, truncateRunes(strings.TrimSpace(run.ErrorMessage), 400)),
		})
	}
	return alerts, nil
}

// marketSyncAlerts flags failed syncs of trading days and missing-item counts
// well above their recent median, or a missing benchmark. Non-trading days
// legitimately return nothing.
func (s *OperationAlertService) marketSyncAlerts(ctx context.Context, cfg *config.Config, now time.Time) ([]operationAlert, error) {
	syncs, err := dal.MarketDataSyncRuns.QueryByParam(ctx, s.db, dal.QueryParam{
		Where:  []dal.Condition{dal.Eq("sync_type", "stock_daily")},
		Orders: []dal.OrderParam{dal.OrderBy("id", true)},
		Limit:  20,
	})
	if err != nil {
		return nil, fmt.Errorf("list market data syncs for alerts: %w", err)
	}
	trading := make([]db_model.MarketDataSyncRun, 0, len(syncs))
	for _, run := range syncs {
		if isTradingDay(cfg, run.TradeDate) {
			trading = append(trading, run)
		}
	}
	benchmark := strings.TrimSpace(cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode)
	var alerts []operationAlert
	for i, run := range trading {
		if run.FinishedAt == nil || now.Sub(*run.FinishedAt) > alertLookback {
			continue
		}
		tradeDate := run.TradeDate.Format(time.DateOnly)
		alert := operationAlert{rule: "market_sync", key: fmt.Sprintf("market_sync:%d", run.ID)}
		switch run.Status {
		case "FAILED":
			alert.title = "行情同步失败"
			alert.body = fmt.Sprintf("%s 的日线同步失败：%s", tradeDate, truncateRunes(strings.TrimSpace(run.ErrorMessage), 300))
		case "PARTIAL_FAILED":
			baseline := medianMissing(trading[i+1:], 7)
			if baseline > 0 && float64(run.MissingCount) > baseline*cfg.Notifications.Alerts.MarketMissingSpikeRatio {
				alert.title = "行情同步缺失明显增多"
				alert.body = fmt.Sprintf("%s 缺 %d 只，近 7 次中位数 %.0f 只。", tradeDate, run.MissingCount, baseline)
			}
			if benchmark != "" {
				missing, err := dal.MarketDataSyncMissingItems.ExistsForSymbol(ctx, s.db, run.ID, benchmark)
				if err != nil {
					return alerts, fmt.Errorf("check benchmark in sync %d: %w", run.ID, err)
				}
				if missing {
					alert.title = "行情同步缺少基准"
					alert.body = strings.TrimSpace(fmt.Sprintf("%s 缺少基准 %s 的日线，超额收益无法计算。%s", tradeDate, benchmark, alert.body))
				}
			}
		}
		if alert.title != "" {
			alerts = append(alerts, alert)
		}
	}
	return alerts, nil
}

func medianMissing(runs []db_model.MarketDataSyncRun, limit int) float64 {
	values := make([]float64, 0, limit)
	for _, run := range runs {
		if len(values) == limit {
			break
		}
		if run.Status == "PARTIAL_FAILED" || run.Status == "SUCCEEDED" {
			values = append(values, float64(run.MissingCount))
		}
	}
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return values[middle]
	}
	return (values[middle-1] + values[middle]) / 2
}

// deskAlerts raises once when a desk fails alertDeskFailureThreshold probes in
// a row; it alerts again only after the desk answered in between.
func (s *OperationAlertService) deskAlerts(ctx context.Context, cfg *config.Config, now time.Time) []operationAlert {
	var alerts []operationAlert
	for _, desk := range s.probe.Desks(ctx, cfg, 0) {
		if !desk.Enabled || desk.Reachable {
			s.deskFailures[desk.Source] = 0
			continue
		}
		s.deskFailures[desk.Source]++
		if s.deskFailures[desk.Source] != alertDeskFailureThreshold {
			continue
		}
		alerts = append(alerts, operationAlert{
			rule:  "desk_down",
			key:   fmt.Sprintf("desk_down:%s:%s", desk.Source, now.Format("2006-01-02T15")),
			title: desk.Label + "订阅台连不上",
			body:  fmt.Sprintf("连续 %d 次请求失败：%s", alertDeskFailureThreshold, truncateRunes(desk.Error, 300)),
		})
	}
	return alerts
}

// openListAlerts checks, once the configured time has passed, whether the
// previous trading day's directory has arrived upstream.
func (s *OperationAlertService) openListAlerts(ctx context.Context, cfg *config.Config, now time.Time) []operationAlert {
	check := cfg.Notifications.Alerts.OpenListCheck
	if !check.Enabled || !cfg.ExternalDocuments.OpenList.Enabled || now.Before(dailyScheduledAt(now, check.Hour, check.Minute)) {
		return nil
	}
	status := s.probe.OpenList(ctx, cfg, openListProbeMaxAge)
	today := now.Format(time.DateOnly)
	switch {
	case status.Error != "":
		return []operationAlert{{
			rule:  "openlist_unreachable",
			key:   "openlist_unreachable:" + today,
			title: "OpenList 目录读取失败",
			body:  truncateRunes(status.Error, 300),
		}}
	case status.Behind:
		return []operationAlert{{
			rule:  "openlist_gap",
			key:   "openlist_gap:" + status.ExpectedDate,
			title: "OpenList 缺少 " + status.ExpectedDate + " 的目录",
			body: fmt.Sprintf("上游最新目录是 %s（%d 个文件）。可能是网盘同步没跑，或上传者当天没有上传。",
				status.LatestDate, status.LatestFileCount),
		}}
	}
	return nil
}

// raise records the alert once and publishes it; a failed publish stays
// FAILED for retryFailed.
func (s *OperationAlertService) raise(ctx context.Context, cfg *config.Config, alert operationAlert, now time.Time) error {
	model := &db_model.OperationAlert{
		Rule:       alert.rule,
		DedupeKey:  alert.key,
		Title:      truncateRunes(alert.title, 120),
		Body:       truncateRunes(alert.body, alertBodyLimit),
		Status:     "PENDING",
		DetectedAt: now.UTC(),
	}
	created, err := dal.OperationAlerts.CreateIfAbsent(ctx, s.db, model)
	if err != nil {
		return fmt.Errorf("record alert %s: %w", alert.key, err)
	}
	if !created {
		return nil
	}
	return s.deliver(ctx, cfg, *model, now)
}

func (s *OperationAlertService) retryFailed(ctx context.Context, cfg *config.Config, now time.Time) error {
	failed, err := dal.OperationAlerts.ListRetryable(ctx, s.db, alertMaxDeliveryAttempts)
	if err != nil {
		return fmt.Errorf("list failed alerts: %w", err)
	}
	var problems []error
	for _, alert := range failed {
		if err := s.deliver(ctx, cfg, alert, now); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (s *OperationAlertService) deliver(ctx context.Context, cfg *config.Config, alert db_model.OperationAlert, now time.Time) error {
	ntfyConfig := cfg.Notifications.Ntfy
	alerts := cfg.Notifications.Alerts
	message := ntfy.Message{Topic: alerts.Topic, Title: "运维告警 · " + alert.Title, Message: alert.Body, Tags: []string{"warning"}, Priority: alerts.Priority}
	if base := strings.TrimRight(strings.TrimSpace(ntfyConfig.LinkBaseURL), "/"); base != "" {
		message.Click = base + "/operations"
	}
	messageID, publishErr := s.publisher.Publish(ctx, ntfyConfig.BaseURL, time.Duration(ntfyConfig.RequestTimeoutMS)*time.Millisecond, message)
	values := map[string]any{"attempt_count": alert.AttemptCount + 1}
	if publishErr != nil {
		values["status"], values["error_message"] = "FAILED", truncateRunes(publishErr.Error(), 500)
	} else {
		values["status"], values["message_id"], values["error_message"], values["sent_at"] = "SENT", messageID, "", now.UTC()
	}
	if err := dal.OperationAlerts.UpdateByID(ctx, s.db, alert.ID, values); err != nil {
		return fmt.Errorf("record delivery of alert %s: %w", alert.DedupeKey, err)
	}
	if publishErr != nil {
		return fmt.Errorf("publish alert %s: %w", alert.DedupeKey, publishErr)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "operation alert sent", "rule", alert.Rule, "dedupe_key", alert.DedupeKey)
	}
	return nil
}
