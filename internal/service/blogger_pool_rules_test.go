package service

import (
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/stats"

	"github.com/stretchr/testify/require"
)

func testPoolConfig() config.BloggerPoolConfig {
	return config.BloggerPoolConfig{
		ReportShareMinLabelled: 5,
		Trial:                  config.BloggerPoolTrialConfig{Days: 30, MinRecommendedDocs: 1, MaxReportShare: 0.8, MinEvaluatedArticles: 8},
		Review:                 config.BloggerPoolReviewConfig{LookbackDays: 60, InactiveDays: 30, NeverRecommendedMinAnalyzed: 10, PoorMinEvaluatedArticles: 20, ReportShareNote: 0.8},
	}
}

func TestTrialVerdict(t *testing.T) {
	pool := testPoolConfig()
	median := 0.55
	for name, test := range map[string]struct {
		metrics stats.PoolAccountMetrics
		winRate *stats.PoolWinRate
		rule    string
	}{
		"no articles":           {stats.PoolAccountMetrics{}, nil, domain.BloggerPoolRuleTrialNoArticles},
		"no recommendation":     {stats.PoolAccountMetrics{Docs: 9, AnalyzedDocs: 9}, nil, domain.BloggerPoolRuleTrialNoRecommend},
		"research reposts":      {stats.PoolAccountMetrics{Docs: 9, RecommendedDocs: 4, LabelledEvents: 10, ReportEvents: 8}, nil, domain.BloggerPoolRuleTrialReportHeavy},
		"few labels":            {stats.PoolAccountMetrics{Docs: 9, RecommendedDocs: 4, LabelledEvents: 4, ReportEvents: 4}, nil, domain.BloggerPoolRuleTrialPassed},
		"clearly poor":          {stats.PoolAccountMetrics{Docs: 20, RecommendedDocs: 12, EvaluatedArticles: 12, ArticleWins: 1}, &stats.PoolWinRate{Mean: 0.3, Upper: 0.5}, domain.BloggerPoolRuleTrialPoorWinRate},
		"too few to judge poor": {stats.PoolAccountMetrics{Docs: 20, RecommendedDocs: 12, EvaluatedArticles: 7, ArticleWins: 0}, &stats.PoolWinRate{Mean: 0.3, Upper: 0.5}, domain.BloggerPoolRuleTrialPassed},
		"passes":                {stats.PoolAccountMetrics{Docs: 20, RecommendedDocs: 12, EvaluatedArticles: 12, ArticleWins: 6}, &stats.PoolWinRate{Mean: 0.52, Upper: 0.7}, domain.BloggerPoolRuleTrialPassed},
	} {
		verdict := trialVerdict(pool, poolEvidence{WindowDays: 30, Metrics: test.metrics, WinRate: test.winRate, PoolMedian: &median})
		require.Equal(t, test.rule, verdict.Rule, name)
		require.NotEmpty(t, verdict.Reason, name)
	}
}

func TestReviewFindings(t *testing.T) {
	pool := testPoolConfig()
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	median := 0.55
	old, recent, subscribedLongAgo, subscribedLately := today.AddDate(0, 0, -31), today.AddDate(0, 0, -2), today.AddDate(0, -3, 0), today.AddDate(0, 0, -10)

	hits := reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, LastArticleDate: &old})
	require.Equal(t, domain.BloggerPoolRuleInactive, hits[0].Rule)
	require.Empty(t, reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, SubscribedAt: &subscribedLately}), "a new subscription is not inactive yet")
	hits = reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, SubscribedAt: &subscribedLongAgo})
	require.Equal(t, domain.BloggerPoolProposalUnsubscribe, hits[0].Action, "subscribed for months without a single article")

	hits = reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, LastArticleDate: &old, Metrics: stats.PoolAccountMetrics{Docs: 10, AnalyzedDocs: 10}})
	proposal, ok := proposalOf(hits)
	require.True(t, ok)
	require.Equal(t, domain.BloggerPoolRuleNeverRecommended, proposal.Rule, "blacklisting wins over unsubscribing")

	hits = reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, LastArticleDate: &recent, PoolMedian: &median,
		Metrics: stats.PoolAccountMetrics{Docs: 30, AnalyzedDocs: 30, RecommendedDocs: 30, EventCount: 30, EvaluatedArticles: 20, ArticleWins: 2, LabelledEvents: 30, ReportEvents: 27},
		WinRate: &stats.PoolWinRate{Mean: 0.3, Upper: 0.45}})
	proposal, _ = proposalOf(hits)
	require.Equal(t, domain.BloggerPoolRulePoorWinRate, proposal.Rule)
	require.Equal(t, domain.BloggerPoolRuleReportHeavy, noteOf(hits), "a proposal can come with a tag")

	require.Empty(t, reviewFindings(pool, poolEvidence{WindowDays: 60, Today: today, LastArticleDate: &recent, PoolMedian: &median,
		Metrics: stats.PoolAccountMetrics{Docs: 30, AnalyzedDocs: 30, RecommendedDocs: 3, EventCount: 3, EvaluatedArticles: 19, ArticleWins: 2},
		WinRate: &stats.PoolWinRate{Mean: 0.3, Upper: 0.45}}), "under 20 evaluated articles the review does not judge performance")
}

func TestWeeklyScheduledAtFindsThisWeeksDay(t *testing.T) {
	location := time.FixedZone("CST", 8*3600)
	thursday := time.Date(2026, 12, 17, 15, 0, 0, 0, location)
	monday := weeklyScheduledAt(thursday, 1, 11, 30)
	require.Equal(t, time.Date(2026, 12, 14, 11, 30, 0, 0, location), monday)
	sunday := weeklyScheduledAt(thursday, 7, 9, 0)
	require.Equal(t, time.Date(2026, 12, 20, 9, 0, 0, 0, location), sunday)
	require.Equal(t, monday, weeklyScheduledAt(time.Date(2026, 12, 20, 23, 0, 0, 0, location), 1, 11, 30), "Sunday still belongs to the week")
}
