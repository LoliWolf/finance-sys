package service

import (
	"fmt"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/stats"
)

// poolEvidence is what one evaluation of an account decides on.
type poolEvidence struct {
	// WindowDays spans the counts (the trial so far, or the review look-back).
	WindowDays int
	Metrics    stats.PoolAccountMetrics
	// WinRate is the shrunk article win rate, nil without evaluated articles.
	WinRate    *stats.PoolWinRate
	PoolMedian *float64
	// LastArticleDate is the newest article ever stored, nil for none.
	LastArticleDate *time.Time
	// SubscribedAt is when the desk subscription was created, if known.
	SubscribedAt *time.Time
	Today        time.Time
}

// poolRuleHit is one rule an evaluation triggered.
type poolRuleHit struct {
	Rule string `json:"rule"`
	// Action is what the rule leads to: UNSUBSCRIBE or BLACKLIST (a review
	// proposal), NOTE (a tag), DROP or PROMOTE (a finished trial).
	Action string `json:"action"`
	Reason string `json:"reason"`
}

const (
	poolHitNote    = "NOTE"
	poolHitDrop    = "DROP"
	poolHitPromote = "PROMOTE"
)

// reportHeavy reports whether research and news lists (participation REPORT)
// make up at least limit of the account's labelled recommendations, once it
// has minLabelled of them.
func reportHeavy(metrics stats.PoolAccountMetrics, minLabelled int, limit float64) (bool, float64) {
	share := metrics.ReportShare()
	if share == nil || metrics.LabelledEvents < max(1, minLabelled) {
		return false, 0
	}
	return *share >= limit, *share
}

// trialVerdict decides a finished trial: promote unless the account posted
// nothing, produced too few recommended articles, mostly reposted research,
// or - with enough evaluated articles - its article win rate stays below the
// pool median even at its upper bound.
func trialVerdict(pool config.BloggerPoolConfig, evidence poolEvidence) poolRuleHit {
	trial, metrics := pool.Trial, evidence.Metrics
	switch {
	case metrics.Docs == 0:
		return poolRuleHit{Rule: domain.BloggerPoolRuleTrialNoArticles, Action: poolHitDrop, Reason: fmt.Sprintf("试用 %d 天没有新文章进入 FinanceSys", evidence.WindowDays)}
	case metrics.RecommendedDocs < trial.MinRecommendedDocs:
		return poolRuleHit{Rule: domain.BloggerPoolRuleTrialNoRecommend, Action: poolHitDrop,
			Reason: fmt.Sprintf("试用期 %d 篇文章、%d 篇出推荐，少于要求的 %d 篇", metrics.Docs, metrics.RecommendedDocs, trial.MinRecommendedDocs)}
	}
	if heavy, share := reportHeavy(metrics, pool.ReportShareMinLabelled, trial.MaxReportShare); heavy {
		return poolRuleHit{Rule: domain.BloggerPoolRuleTrialReportHeavy, Action: poolHitDrop,
			Reason: fmt.Sprintf("推荐里研报/资讯清单占 %s（%d/%d），达到 %s", percentLabel(share), metrics.ReportEvents, metrics.LabelledEvents, percentLabel(trial.MaxReportShare))}
	}
	if poor, reason := poorWinRate(evidence, trial.MinEvaluatedArticles); poor {
		return poolRuleHit{Rule: domain.BloggerPoolRuleTrialPoorWinRate, Action: poolHitDrop, Reason: reason}
	}
	return poolRuleHit{Rule: domain.BloggerPoolRuleTrialPassed, Action: poolHitPromote,
		Reason: fmt.Sprintf("试用期 %d 篇文章、%d 篇出推荐、%d 篇已评估，达标", metrics.Docs, metrics.RecommendedDocs, metrics.EvaluatedArticles)}
}

// poorWinRate is true when the account has at least minEvaluated evaluated
// articles and the upper end of its shrunk article win rate's 95% interval
// is below the pool median: a record that bad is unlikely to be bad luck.
func poorWinRate(evidence poolEvidence, minEvaluated int) (bool, string) {
	metrics := evidence.Metrics
	if metrics.EvaluatedArticles < max(1, minEvaluated) || evidence.WinRate == nil || evidence.PoolMedian == nil {
		return false, ""
	}
	if evidence.WinRate.Upper >= *evidence.PoolMedian {
		return false, ""
	}
	return true, fmt.Sprintf("%d 篇已评估文章胜 %d 篇，收缩胜率 %s，95%% 上限 %s 低于全池中位数 %s",
		metrics.EvaluatedArticles, metrics.ArticleWins, percentLabel(evidence.WinRate.Mean), percentLabel(evidence.WinRate.Upper), percentLabel(*evidence.PoolMedian))
}

// reviewFindings lists what the weekly review raises for an active account,
// the proposal first (blacklisting the never-recommending, then unsubscribing
// the inactive or the clearly poor), then a NOTE tag. Proposals only; an
// operator confirms them.
func reviewFindings(pool config.BloggerPoolConfig, evidence poolEvidence) []poolRuleHit {
	review, metrics := pool.Review, evidence.Metrics
	var hits []poolRuleHit
	if metrics.AnalyzedDocs >= review.NeverRecommendedMinAnalyzed && metrics.RecommendedDocs == 0 && metrics.EventCount == 0 {
		hits = append(hits, poolRuleHit{Rule: domain.BloggerPoolRuleNeverRecommended, Action: domain.BloggerPoolProposalBlacklist,
			Reason: fmt.Sprintf("近 %d 天分析了 %d 篇文章，没有一篇出推荐", evidence.WindowDays, metrics.AnalyzedDocs)})
	}
	inactiveSince := evidence.Today.AddDate(0, 0, -review.InactiveDays)
	switch {
	case evidence.LastArticleDate != nil && evidence.LastArticleDate.Before(inactiveSince):
		hits = append(hits, poolRuleHit{Rule: domain.BloggerPoolRuleInactive, Action: domain.BloggerPoolProposalUnsubscribe,
			Reason: fmt.Sprintf("%d 天没有新文章，最近一篇是 %s", review.InactiveDays, evidence.LastArticleDate.Format(time.DateOnly))})
	case evidence.LastArticleDate == nil && evidence.SubscribedAt != nil && evidence.SubscribedAt.Before(inactiveSince):
		hits = append(hits, poolRuleHit{Rule: domain.BloggerPoolRuleInactive, Action: domain.BloggerPoolProposalUnsubscribe,
			Reason: fmt.Sprintf("%s 订阅以来没有一篇文章进入 FinanceSys", evidence.SubscribedAt.Format(time.DateOnly))})
	}
	if poor, reason := poorWinRate(evidence, review.PoorMinEvaluatedArticles); poor {
		hits = append(hits, poolRuleHit{Rule: domain.BloggerPoolRulePoorWinRate, Action: domain.BloggerPoolProposalUnsubscribe, Reason: "表现差：" + reason})
	}
	if heavy, share := reportHeavy(metrics, pool.ReportShareMinLabelled, review.ReportShareNote); heavy {
		hits = append(hits, poolRuleHit{Rule: domain.BloggerPoolRuleReportHeavy, Action: poolHitNote,
			Reason: fmt.Sprintf("推荐里研报/资讯清单占 %s（%d/%d）", percentLabel(share), metrics.ReportEvents, metrics.LabelledEvents)})
	}
	return hits
}

// proposalOf picks the proposal among the findings: the first one that is not
// a NOTE.
func proposalOf(hits []poolRuleHit) (poolRuleHit, bool) {
	for _, hit := range hits {
		if hit.Action == domain.BloggerPoolProposalUnsubscribe || hit.Action == domain.BloggerPoolProposalBlacklist {
			return hit, true
		}
	}
	return poolRuleHit{}, false
}

func noteOf(hits []poolRuleHit) string {
	for _, hit := range hits {
		if hit.Action == poolHitNote {
			return hit.Rule
		}
	}
	return ""
}

func percentLabel(value float64) string {
	return fmt.Sprintf("%.0f%%", value*100)
}
