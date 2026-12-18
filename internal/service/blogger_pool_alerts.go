package service

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
)

// poolRuleLabels name the review and trial rules in alerts.
var poolRuleLabels = map[string]string{
	domain.BloggerPoolRuleInactive:         "长期不发文",
	domain.BloggerPoolRuleNeverRecommended: "从未出推荐",
	domain.BloggerPoolRulePoorWinRate:      "表现差",
	domain.BloggerPoolRuleTrialNoArticles:  "试用期没发文",
	domain.BloggerPoolRuleTrialNoRecommend: "试用期没出推荐",
	domain.BloggerPoolRuleTrialReportHeavy: "多为研报转贴",
	domain.BloggerPoolRuleTrialPoorWinRate: "试用期表现差",
	domain.BloggerPoolRuleTrialPassed:      "达标",
	domain.BloggerPoolRuleNoRecommendation: "样本没出推荐",
	domain.BloggerPoolRuleNoRecentArticles: "近期没发文",
	domain.BloggerPoolRuleLowFollowers:     "粉丝不足",
}

func poolRuleLabel(rule string) string {
	if label, ok := poolRuleLabels[rule]; ok {
		return label
	}
	return rule
}

// bloggerPoolAlerts summarises finished pool runs for the alert topic: new
// review proposals waiting for a decision, trial promotions and drops,
// admission samples that failed (usually the model or the Agent) and desks
// below their target size.
func bloggerPoolAlerts(runs []db_model.ScheduledTaskRun, now time.Time) []operationAlert {
	var alerts []operationAlert
	for _, run := range runs {
		if run.Status != ScheduledTaskStatusSucceeded || !recentlyFinished(run, now) {
			continue
		}
		switch domain.ScheduledTaskType(run.TaskType) {
		case domain.ScheduledTaskTypeBloggerPoolReview:
			var output PoolReviewResult
			if json.Unmarshal(run.OutputJSON, &output) != nil {
				continue
			}
			if output.NewProposals > 0 {
				alerts = append(alerts, operationAlert{
					rule:  "pool_review",
					key:   fmt.Sprintf("pool_review:%d", run.ID),
					title: fmt.Sprintf("博主池复审：%d 条新的淘汰建议待确认", output.NewProposals),
					body:  fmt.Sprintf("待确认共 %s。到博主报表页的「博主池」里勾选确认或忽略；不确认不会退订。", poolCountsText(output.Open)),
				})
			}
			alerts = append(alerts, poolTargetAlerts(run, output.BelowTarget)...)
		case domain.ScheduledTaskTypeBloggerPoolTrial:
			var output PoolTrialResult
			if json.Unmarshal(run.OutputJSON, &output) != nil {
				continue
			}
			if output.Promoted+output.Dropped+output.Failed > 0 {
				alerts = append(alerts, operationAlert{
					rule:  "pool_trial",
					key:   fmt.Sprintf("pool_trial:%d", run.ID),
					title: fmt.Sprintf("博主池试用期满：转正 %d，自动退订 %d", output.Promoted, output.Dropped),
					body:  poolTrialAlertBody(output),
				})
			}
		case domain.ScheduledTaskTypeBloggerPoolDiscovery:
			alerts = append(alerts, poolDiscoveryAlerts(run)...)
		case domain.ScheduledTaskTypeBloggerPoolAdmission:
			var output PoolAdmissionResult
			if json.Unmarshal(run.OutputJSON, &output) != nil || output.SampleFailures == 0 {
				continue
			}
			alerts = append(alerts, operationAlert{
				rule:  "pool_admission",
				key:   fmt.Sprintf("pool_admission:%d", run.ID),
				title: fmt.Sprintf("博主池准入：%d 篇样本分析失败", output.SampleFailures),
				body:  "样本分析走的是正常的抽取模型和 Agent，失败多半是模型额度或 Agent 出了问题；这些候选会在下次准入时重试。",
			})
		}
	}
	return alerts
}

func poolCountsText(counts map[string]int) string {
	if len(counts) == 0 {
		return "0 条"
	}
	rules := make([]string, 0, len(counts))
	for rule := range counts {
		rules = append(rules, rule)
	}
	sort.Strings(rules)
	parts := make([]string, 0, len(rules))
	for _, rule := range rules {
		parts = append(parts, fmt.Sprintf("%s %d", poolRuleLabel(rule), counts[rule]))
	}
	return strings.Join(parts, "、")
}

func poolTrialAlertBody(output PoolTrialResult) string {
	lines := make([]string, 0, len(output.Decisions)+1)
	for index, decision := range output.Decisions {
		if index == 15 {
			lines = append(lines, fmt.Sprintf("…另有 %d 个，见博主池页", len(output.Decisions)-index))
			break
		}
		verb := "转正"
		if decision.Action == domain.BloggerPoolActionDrop {
			verb = "退订"
		}
		if decision.Error != "" {
			verb = "退订失败"
		}
		lines = append(lines, fmt.Sprintf("%s %s（%s）：%s", verb, decision.ScreenName, poolRuleLabel(decision.Rule), truncateRunes(decision.Reason, 60)))
	}
	lines = append(lines, "自动退订可在博主池页一键恢复。")
	return strings.Join(lines, "\n")
}

func poolTargetAlerts(run db_model.ScheduledTaskRun, gaps []PoolTargetGap) []operationAlert {
	if len(gaps) == 0 {
		return nil
	}
	parts := make([]string, 0, len(gaps))
	for _, gap := range gaps {
		parts = append(parts, fmt.Sprintf("%s %d / 目标 %d", gap.Label, gap.Current, gap.Target))
	}
	return []operationAlert{{
		rule:  "pool_below_target",
		key:   fmt.Sprintf("pool_below_target:%d", run.ID),
		title: "博主池低于目标规模",
		body:  "在池账号（正式、试用、验证中）：" + strings.Join(parts, "，") + "。发现任务会提高这些订阅台的候选数。",
	}}
}
