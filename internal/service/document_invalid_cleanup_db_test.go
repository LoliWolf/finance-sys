//go:build cgo

package service

import (
	"context"
	"testing"

	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func invalidCleanupTestService(t *testing.T) *DocumentService {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&db_model.Document{}))
	for _, ddl := range []string{
		`CREATE TABLE recommendation_events (id INTEGER PRIMARY KEY, source_document_id INTEGER, asset_type TEXT, plan_id INTEGER)`,
		`CREATE TABLE trade_candidate_plans (id INTEGER PRIMARY KEY, document_id INTEGER)`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	require.NoError(t, db.Create(&db_model.Document{ID: 1, Sha256: "sha-1", Status: "PARSED", FileName: "post.txt", RawContent: []byte("source")}).Error)
	require.NoError(t, db.Create(&db_model.Document{ID: 2, Sha256: "sha-2", Status: "PLANNED", FileName: "other.txt", RawContent: []byte("other")}).Error)
	for _, statement := range []string{
		// The previous run of document 1: one plan plus plan-less sector and HK events.
		`INSERT INTO trade_candidate_plans(id,document_id) VALUES(10,1)`,
		`INSERT INTO recommendation_events(id,source_document_id,asset_type,plan_id) VALUES(100,1,'SECTOR',NULL)`,
		`INSERT INTO recommendation_events(id,source_document_id,asset_type,plan_id) VALUES(101,1,'HK_STOCK',NULL)`,
		// Another document's results must survive.
		`INSERT INTO trade_candidate_plans(id,document_id) VALUES(20,2)`,
		`INSERT INTO recommendation_events(id,source_document_id,asset_type,plan_id) VALUES(200,2,'SECTOR',NULL)`,
	} {
		require.NoError(t, db.Exec(statement).Error)
	}
	return &DocumentService{db: db}
}

func countRows(t *testing.T, db *gorm.DB, query string, args ...any) int64 {
	t.Helper()
	var count int64
	require.NoError(t, db.Raw(query, args...).Scan(&count).Error)
	return count
}

func TestInvalidReanalysisRemovesPreviousResults(t *testing.T) {
	s := invalidCleanupTestService(t)
	s.finishUnsuccessfulAnalysis(context.Background(), 1, domain.DocumentStatusInvalid)

	document, err := dal.Documents.QueryMetadataByID(context.Background(), s.db, 1)
	require.NoError(t, err)
	require.Equal(t, "INVALID", document.Status)
	require.Zero(t, countRows(t, s.db, `SELECT COUNT(*) FROM trade_candidate_plans WHERE document_id = ?`, 1))
	require.Zero(t, countRows(t, s.db, `SELECT COUNT(*) FROM recommendation_events WHERE source_document_id = ?`, 1))
	require.EqualValues(t, 1, countRows(t, s.db, `SELECT COUNT(*) FROM trade_candidate_plans WHERE document_id = ?`, 2))
	require.EqualValues(t, 1, countRows(t, s.db, `SELECT COUNT(*) FROM recommendation_events WHERE source_document_id = ?`, 2))
}

func TestFailedAnalysisKeepsPreviousResults(t *testing.T) {
	s := invalidCleanupTestService(t)
	s.finishUnsuccessfulAnalysis(context.Background(), 1, domain.DocumentStatusFailed)

	document, err := dal.Documents.QueryMetadataByID(context.Background(), s.db, 1)
	require.NoError(t, err)
	require.Equal(t, "FAILED", document.Status)
	require.EqualValues(t, 1, countRows(t, s.db, `SELECT COUNT(*) FROM trade_candidate_plans WHERE document_id = ?`, 1))
	require.EqualValues(t, 2, countRows(t, s.db, `SELECT COUNT(*) FROM recommendation_events WHERE source_document_id = ?`, 1))
}

func TestInvalidReanalysisFallsBackToFailedWhenCleanupFails(t *testing.T) {
	s := invalidCleanupTestService(t)
	require.NoError(t, s.db.Exec(`DROP TABLE trade_candidate_plans`).Error)
	s.finishUnsuccessfulAnalysis(context.Background(), 1, domain.DocumentStatusInvalid)

	document, err := dal.Documents.QueryMetadataByID(context.Background(), s.db, 1)
	require.NoError(t, err)
	require.Equal(t, "FAILED", document.Status)
	// The failed transaction rolled back, so the events are still there.
	require.EqualValues(t, 2, countRows(t, s.db, `SELECT COUNT(*) FROM recommendation_events WHERE source_document_id = ?`, 1))
}
