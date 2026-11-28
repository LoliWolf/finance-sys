package service

import (
	"testing"
	"time"

	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
)

func TestDocumentCoverageListsRecommendedSecuritiesOnTheirDate(t *testing.T) {
	date := time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)
	events := []db_model.RecommendationEvent{
		{Symbol: "300476.sz", RecommendDate: date, Status: "NEEDS_REVIEW"},
		{Symbol: "BK0478.DC", RecommendDate: date, Status: "ACTIVE"},
		{Symbol: "600000.SH", RecommendDate: date.AddDate(0, 0, -3), Status: "SUPERSEDED"},
	}
	plans := []db_model.TradeCandidatePlan{{Symbol: "588170.SH", TradeDate: date}}

	covered, err := documentCoverage(events, plans, date)
	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"300476.SZ": {}, "BK0478.DC": {}, "588170.SH": {}}, covered)

	_, err = documentCoverage(events, plans, date.AddDate(0, 0, 1))
	require.ErrorIs(t, err, ErrDocumentRetryDateConflict)
	plans[0].TradeDate = date.AddDate(0, 0, 1)
	_, err = documentCoverage(nil, plans, date)
	require.ErrorIs(t, err, ErrDocumentRetryDateConflict)
}

func TestSplitSupplementIntentsOnlyAddsEachGapOnce(t *testing.T) {
	intent := func(code string, direction domain.TradeDirection) domain.TrackablePlanIntent {
		return domain.TrackablePlanIntent{TSCode: code, Direction: direction}
	}
	added, kept, ignored := splitSupplementIntents([]domain.TrackablePlanIntent{
		intent("300476.SZ", domain.TradeDirectionShort), // covered: the recorded LONG stays
		intent("BK0478.DC", domain.TradeDirectionLong),
		intent("bk0478.dc", domain.TradeDirectionLong),
		intent("300750.SZ", domain.TradeDirectionLong),
		intent("300476.SZ", domain.TradeDirectionLong),
		intent("600000.SH", domain.TradeDirectionLong), // never a gap of this document
	}, map[string]struct{}{"300476.SZ": {}}, map[string][]int64{"BK0478.DC": {7}, "300750.SZ": {8, 9}})

	require.Equal(t, []string{"BK0478.DC", "300750.SZ"}, []string{added[0].TSCode, added[1].TSCode})
	require.Len(t, added, 2)
	require.Equal(t, []string{"300476.SZ"}, kept)
	require.Equal(t, []string{"600000.SH"}, ignored)
}

func TestSupplementFoundNothingOnlyForContentOutcomes(t *testing.T) {
	resolution := func(status domain.InstrumentResolutionStatus, reason string) domain.InstrumentResolution {
		return domain.InstrumentResolution{Status: status, Reason: reason}
	}
	require.True(t, supplementFoundNothing([]domain.InstrumentResolution{
		resolution(domain.InstrumentResolutionStatusNotFound, "no active security matched"),
		resolution(domain.InstrumentResolutionStatusAmbiguous, "matched 2 active securities"),
		resolution(domain.InstrumentResolutionStatusUntrackable, "index is not directly tradable in M3"),
	}))
	require.False(t, supplementFoundNothing(nil))
	require.False(t, supplementFoundNothing([]domain.InstrumentResolution{resolution(domain.InstrumentResolutionStatusNotFound, "database is locked")}))
	require.False(t, supplementFoundNothing([]domain.InstrumentResolution{resolution(domain.InstrumentResolutionStatusResolved, "matched active security master")}))
}

func TestLiveAnalysisRunNeedsARecentStart(t *testing.T) {
	now := time.Now()
	running := db_model.InstrumentResolutionRun{Status: "RUNNING", StartedAt: now.Add(-10 * time.Minute)}
	require.True(t, liveAnalysisRun(running, 1000*time.Second, now))
	require.True(t, liveAnalysisRun(running, 0, now), "an unbounded budget never ages out")
	running.StartedAt = now.Add(-2 * time.Hour)
	require.False(t, liveAnalysisRun(running, 1000*time.Second, now))
	require.False(t, liveAnalysisRun(db_model.InstrumentResolutionRun{Status: "SUCCEEDED", StartedAt: now}, time.Hour, now))
}
