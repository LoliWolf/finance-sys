//go:build cgo

package stats

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func rankingRanks(items []BloggerRankingItem) []int {
	ranks := make([]int, 0, len(items))
	for _, item := range items {
		ranks = append(ranks, item.Rank)
	}
	return ranks
}

func TestBloggerRankingNameSearchKeepsFullRankingPositions(t *testing.T) {
	s := pageReportFixture(t, 12)
	ctx := context.Background()
	require.NoError(t, s.db.Exec("UPDATE bloggers SET name='Alpha  Research' WHERE id=7").Error)
	base := Filter{WindowDays: 30, MinSampleCount: 1}

	all, err := s.BloggerRankings(ctx, base)
	require.NoError(t, err)
	require.Len(t, all.Items, 12)

	search := base
	search.BloggerName = "博主1"
	found, err := s.BloggerRankings(ctx, search)
	require.NoError(t, err)
	require.Equal(t, []int{1, 10, 11, 12}, rankingRanks(found.Items))
	require.Equal(t, all.Overview, found.Overview, "the overview still covers every blogger")

	search.Limit, search.Offset = 2, 1
	page, err := s.BloggerRankings(ctx, search)
	require.NoError(t, err)
	require.Equal(t, []int{10, 11}, rankingRanks(page.Items))

	alpha := base
	alpha.BloggerName = "  alpha research "
	matched, err := s.BloggerRankings(ctx, alpha)
	require.NoError(t, err)
	require.Len(t, matched.Items, 1)
	require.Equal(t, 7, matched.Items[0].Rank)

	missing := base
	missing.BloggerName = "不存在"
	none, err := s.BloggerRankings(ctx, missing)
	require.NoError(t, err)
	require.Empty(t, none.Items)
}

func TestDashboardExportAppliesBloggerNameSearch(t *testing.T) {
	s := pageReportFixture(t, 12)
	report, err := s.PageExport(context.Background(), PageExportRequest{Kind: "dashboard", Filter: Filter{WindowDays: 30, MinSampleCount: 1, BloggerName: "博主1"}})
	require.NoError(t, err)
	require.Equal(t, []int{1, 10, 11, 12}, rankingRanks(report.Dashboard.Items))
	require.Equal(t, "博主1", report.Filters["blogger_name"])
	require.Equal(t, 12, report.Dashboard.Overview.TotalBloggers)
}
