//go:build cgo

package dal

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func unfinishedEvaluationFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec(`CREATE TABLE recommendation_events (
		id INTEGER PRIMARY KEY, blogger_id INTEGER NOT NULL DEFAULT 0, source_document_id INTEGER NOT NULL DEFAULT 0,
		symbol TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'ACTIVE', recommend_date DATE NOT NULL)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE recommendation_event_window_metrics (
		id INTEGER PRIMARY KEY AUTOINCREMENT, recommendation_event_id INTEGER NOT NULL, window_days INTEGER NOT NULL,
		quote_source TEXT NOT NULL, status TEXT NOT NULL, calc_version TEXT NOT NULL)`).Error)
	day := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	for id, status := range map[int64]string{1: "ACTIVE", 2: "NEEDS_REVIEW", 3: "SUPERSEDED", 4: "ACTIVE", 5: "ACTIVE", 6: "ACTIVE"} {
		require.NoError(t, db.Exec(`INSERT INTO recommendation_events (id, status, recommend_date) VALUES (?, ?, ?)`, id, status, day).Error)
	}
	metrics := []struct {
		event   int64
		window  int
		source  string
		status  string
		version string
	}{
		{1, 5, "TUSHARE", "READY", "v4"}, {1, 10, "TUSHARE", "READY", "v4"},
		{2, 5, "TUSHARE", "READY", "v4"}, {2, 10, "TUSHARE", "PENDING", "v4"},
		// Event 3 has no metric rows yet.
		{4, 5, "TUSHARE", "READY", "v4"}, {4, 10, "TUSHARE", "READY", "v3"},
		{5, 5, "TUSHARE", "READY", "v4"}, {5, 10, "OTHER", "READY", "v4"},
		// A window outside the run does not make event 6 unfinished.
		{6, 5, "TUSHARE", "READY", "v4"}, {6, 10, "TUSHARE", "READY", "v4"}, {6, 30, "TUSHARE", "PENDING", "v4"},
	}
	for _, metric := range metrics {
		require.NoError(t, db.Exec(`INSERT INTO recommendation_event_window_metrics (recommendation_event_id, window_days, quote_source, status, calc_version) VALUES (?, ?, ?, ?, ?)`,
			metric.event, metric.window, metric.source, metric.status, metric.version).Error)
	}
	return db
}

func evaluationEventIDs(t *testing.T, db *gorm.DB, filter RecommendationEventEvaluationFilter) []int64 {
	t.Helper()
	events, err := RecommendationEvents.QueryForEvaluation(context.Background(), db, filter)
	require.NoError(t, err)
	ids := make([]int64, 0, len(events))
	for _, event := range events {
		ids = append(ids, event.ID)
	}
	return ids
}

func TestQueryForEvaluationUnfinishedSelectsEventsMissingACurrentReadyWindow(t *testing.T) {
	db := unfinishedEvaluationFixture(t)
	unfinished := &UnfinishedMetricFilter{Windows: []int{5, 10}, CalcVersion: "v4", QuoteSource: "TUSHARE"}

	require.Equal(t, []int64{2, 3, 4, 5}, evaluationEventIDs(t, db, RecommendationEventEvaluationFilter{Unfinished: unfinished}))
	require.Equal(t, []int64{2, 4, 5}, evaluationEventIDs(t, db, RecommendationEventEvaluationFilter{Unfinished: unfinished, ExcludeSuperseded: true}))
	require.Equal(t, []int64{3, 4}, evaluationEventIDs(t, db, RecommendationEventEvaluationFilter{Unfinished: unfinished, AfterID: 2, Limit: 2}))

	duplicated := &UnfinishedMetricFilter{Windows: []int{10, 5, 10}, CalcVersion: "v4", QuoteSource: "TUSHARE"}
	require.Equal(t, []int64{2, 3, 4, 5}, evaluationEventIDs(t, db, RecommendationEventEvaluationFilter{Unfinished: duplicated}))

	require.Equal(t, []int64{1, 2, 3, 4, 5, 6}, evaluationEventIDs(t, db, RecommendationEventEvaluationFilter{}))

	_, err := RecommendationEvents.QueryForEvaluation(context.Background(), db, RecommendationEventEvaluationFilter{Unfinished: &UnfinishedMetricFilter{CalcVersion: "v4", QuoteSource: "TUSHARE"}})
	require.ErrorContains(t, err, "requires windows")
}
