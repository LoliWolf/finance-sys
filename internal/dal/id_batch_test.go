package dal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// recordQueryVars captures the bound values of every query a DryRun session
// builds, one entry per statement.
func recordQueryVars(t *testing.T) (*gorm.DB, *[][]any) {
	t.Helper()
	db, _ := batchRetryDB(t)
	db = db.Session(&gorm.Session{DryRun: true})
	statements := &[][]any{}
	require.NoError(t, db.Callback().Query().After("gorm:query").Register("test:id-batch", func(tx *gorm.DB) {
		*statements = append(*statements, append([]any(nil), tx.Statement.Vars...))
	}))
	return db, statements
}

func sequentialIDs(n int) []int64 {
	ids := make([]int64, n)
	for i := range ids {
		ids[i] = int64(n - i)
	}
	return ids
}

func TestWindowMetricQueryByEventIDsBatchesUnderPlaceholderLimit(t *testing.T) {
	db, statements := recordQueryVars(t)
	models, err := RecommendationEventWindowMetrics.QueryByEventIDsAndSource(context.Background(), db, sequentialIDs(2*idQueryBatchSize+1), "tushare")
	require.NoError(t, err)
	require.NotNil(t, models)
	require.Len(t, *statements, 3)
	for i, want := range []int{idQueryBatchSize, idQueryBatchSize, 1} {
		vars := (*statements)[i]
		// The event IDs plus the quote source.
		require.Len(t, vars, want+1)
		require.Equal(t, "tushare", vars[len(vars)-1])
	}
}

func TestEvidenceQueryByEventIDsBatchesSortedUniqueIDs(t *testing.T) {
	db, statements := recordQueryVars(t)
	ids := append(sequentialIDs(idQueryBatchSize+1), 1, int64(idQueryBatchSize+1))
	models, err := RecommendationEventEvidences.QueryByEventIDs(context.Background(), db, ids)
	require.NoError(t, err)
	require.NotNil(t, models)
	require.Len(t, *statements, 2)
	require.Len(t, (*statements)[0], idQueryBatchSize)
	require.Equal(t, int64(1), (*statements)[0][0])
	require.Equal(t, []any{int64(idQueryBatchSize + 1)}, (*statements)[1])
}

func TestEventIDQueriesSkipTheDatabaseWithoutIDs(t *testing.T) {
	db, statements := recordQueryVars(t)
	metrics, err := RecommendationEventWindowMetrics.QueryByEventIDsAndSource(context.Background(), db, nil, "tushare")
	require.NoError(t, err)
	require.Empty(t, metrics)
	require.NotNil(t, metrics)
	evidences, err := RecommendationEventEvidences.QueryByEventIDs(context.Background(), db, nil)
	require.NoError(t, err)
	require.Empty(t, evidences)
	require.NotNil(t, evidences)
	require.Empty(t, *statements)
}
