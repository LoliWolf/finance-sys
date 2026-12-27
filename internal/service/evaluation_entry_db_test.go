//go:build cgo

package service

import (
	"context"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// FIRST_OPEN_AFTER_PUBLISH reads the wire desks' publish times (the earliest
// when a post was ingested twice) and ignores OpenList upload times.
func TestEvaluationEntryRuleReadsWireDeskPublishTimes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.Exec(`CREATE TABLE external_document_ingestions(id INTEGER PRIMARY KEY, source_type INTEGER NOT NULL, document_id INTEGER, remote_modified_at DATETIME)`).Error)
	utc := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	for _, row := range []struct {
		id, sourceType, documentID int
		at                         time.Time
	}{
		{1, 3, 10, utc(21, 0, 10)}, // THS 08:10 in Shanghai
		{2, 3, 10, utc(21, 5, 0)},  // the same post ingested again later
		{3, 1, 11, utc(20, 16, 5)}, // OpenList upload at 00:05
		{4, 2, 12, utc(21, 2, 0)},  // Xueqiu 10:00
	} {
		require.NoError(t, db.Exec(`INSERT INTO external_document_ingestions(id, source_type, document_id, remote_modified_at) VALUES(?,?,?,?)`, row.id, row.sourceType, row.documentID, row.at).Error)
	}
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	service := NewRecommendationEvaluationService(db, config.NewRuntime(&config.Snapshot{Config: cfg}), nil)
	monday := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	events := []db_model.RecommendationEvent{{SourceDocumentID: 10, RecommendDate: monday}, {SourceDocumentID: 11, RecommendDate: monday},
		{SourceDocumentID: 12, RecommendDate: monday}, {SourceDocumentID: 13, RecommendDate: monday}}
	stock := &db_model.SecurityMaster{AssetType: "STOCK"}
	ctx := context.Background()

	rule, err := service.newEvaluationEntryRule(ctx, config.EntryPriceRuleFirstOpenAfterPublish, events)
	require.NoError(t, err)
	got := make([]bool, 0, len(events))
	for _, event := range events {
		got = append(got, rule.onRecommendDate(event, stock))
	}
	require.Equal(t, []bool{true, false, false, false}, got, "pre-market THS post; OpenList upload time ignored; Xueqiu after the open; no ingestion")

	legacy, err := service.newEvaluationEntryRule(ctx, config.EntryPriceRuleNextTradeOpen, events)
	require.NoError(t, err)
	require.False(t, legacy.onRecommendDate(events[0], stock))
}
