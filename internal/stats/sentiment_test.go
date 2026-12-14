package stats

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestIndustryReturnCompoundsFromTheEntryOpen(t *testing.T) {
	sessions := weekdays("2026-12-07", 3)
	byDate := map[time.Time]industrySession{
		sessions[0]: {OpenClose: 0.02, CloseClose: 0.5, Stocks: 5},
		sessions[1]: {OpenClose: 0.9, CloseClose: 0.01, Stocks: 5},
		sessions[2]: {OpenClose: 0.9, CloseClose: -0.03, Stocks: 6},
	}
	ret, ok := industryReturn(byDate, sessions)
	require.True(t, ok)
	require.InDelta(t, 1.02*1.01*0.97-1, ret, 1e-12, "the entry session counts from its open, later ones close to close")

	thin := map[time.Time]industrySession{sessions[0]: {OpenClose: 0.02, Stocks: 5}, sessions[1]: {CloseClose: 0.01, Stocks: 4}}
	_, ok = industryReturn(thin, sessions[:2])
	require.False(t, ok, "four priced stocks do not make an industry")
	_, ok = industryReturn(byDate, append(sessions, date("2026-12-10")))
	require.False(t, ok, "a missing session")

	runUp := industryRunUp(byDate, sessions, sessions[2], 2)
	require.InDelta(t, 1.01*0.97-1, *runUp, 1e-8)
	require.Nil(t, industryRunUp(byDate, sessions, sessions[0], 2), "too few sessions before the day")
}

func TestCrowdWindowsCompareLikeWithLike(t *testing.T) {
	var mentions []sentimentMention
	add := func(on string, blogger int64, industry string) {
		mentions = append(mentions, sentimentMention{RecommendDate: date(on), BloggerID: blogger, Industry: industry})
	}
	for blogger := int64(1); blogger <= 20; blogger++ {
		add("2026-12-01", blogger, "甲")
		if blogger <= 10 {
			add("2026-12-02", blogger, "乙")
		}
	}
	add("2026-12-03", 1, "乙")
	windows := newCrowdWindows(newIndustryCrowd(mentions), 1)
	require.Equal(t, crowdWindow{counts: map[string]int{"甲": 20}, active: 20}, windows.at(date("2026-12-01")))
	shares, active, known := windows.baseline(date("2026-12-01"), date("2026-12-03"))
	require.True(t, known)
	require.InDelta(t, 20, active, 1e-12, "the 10- and 1-blogger windows are too thin to count")
	require.Equal(t, map[string]float64{"甲": 1}, shares)
	_, _, known = windows.baseline(date("2026-12-02"), date("2026-12-03"))
	require.False(t, known)

	require.Equal(t, map[string]int{"乙": 1, "甲": 2, "丙": 3}, industryRanks(map[string]int{"乙": 4, "甲": 4, "丙": 1, "丁": 0}), "ties go by name (code point order); nobody gets no rank")
	require.InDelta(t, 7.0/8, *concentration(map[string]int{"a": 1, "b": 1, "c": 1, "d": 1, "e": 2, "f": 2}), 1e-8, "the top five hold 7 of 8")
	require.Nil(t, concentration(map[string]int{}))
	require.Nil(t, heatRatio(0.5, 0, true), "a newcomer has no ratio")
	require.Nil(t, heatRatio(0.5, 0.2, false))
	require.InDelta(t, 2.5, *heatRatio(0.5, 0.2, true), 1e-8)
}
