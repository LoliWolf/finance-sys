//go:build cgo

package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fakeSupplementer struct {
	mu    sync.Mutex
	added map[int64][]string
	fail  map[int64]error
	seen  []int64
	waits int
}

func (f *fakeSupplementer) SupplementParsedDocument(_ context.Context, id int64, _ *time.Time) (*DocumentSupplementResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, id)
	if err := f.fail[id]; err != nil {
		return nil, err
	}
	return &DocumentSupplementResult{DocumentID: id, Added: f.added[id]}, nil
}

func (f *fakeSupplementer) WaitForIdleAnalysisSlot(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waits++
	return nil
}

type fakeEvaluationCreator struct {
	requests []RecommendationEvaluationRequest
}

func (f *fakeEvaluationCreator) CreateRun(_ context.Context, request RecommendationEvaluationRequest) (*RecommendationEvaluationRunResponse, error) {
	f.requests = append(f.requests, request)
	return &RecommendationEvaluationRunResponse{RunID: int64(len(f.requests))}, nil
}

func targetGovernanceFixture(t *testing.T) (*TargetGovernanceService, *gorm.DB, *fakeSupplementer, *fakeEvaluationCreator) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	for _, ddl := range []string{
		`CREATE TABLE untrackable_targets(id INTEGER PRIMARY KEY, document_id INTEGER, raw_target TEXT, normalized_target TEXT, target_kind TEXT, reason_code TEXT, is_active INTEGER, created_at DATETIME)`,
		`CREATE TABLE security_master(id INTEGER PRIMARY KEY, ts_code TEXT, symbol TEXT, name TEXT, full_name TEXT, asset_type TEXT, market TEXT, is_active INTEGER, list_status TEXT, raw_json TEXT)`,
		`CREATE TABLE security_aliases(id INTEGER PRIMARY KEY AUTOINCREMENT, security_master_id INTEGER, alias TEXT, normalized_alias TEXT, alias_type TEXT, source TEXT, confidence REAL, is_active INTEGER,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, UNIQUE(normalized_alias, security_master_id, alias_type))`,
		`CREATE TABLE target_governance_decisions(id INTEGER PRIMARY KEY AUTOINCREMENT, normalized_target TEXT NOT NULL UNIQUE, raw_target TEXT NOT NULL, decision TEXT NOT NULL,
			security_master_id INTEGER, ts_code TEXT NOT NULL DEFAULT '', security_name TEXT NOT NULL DEFAULT '', supplement_task_run_id INTEGER, created_at DATETIME NOT NULL, updated_at DATETIME NOT NULL)`,
		`CREATE TABLE scheduled_task_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, task_type INTEGER NOT NULL, task_key TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'QUEUED', scheduled_at DATETIME NOT NULL,
			input_json BLOB NOT NULL, output_json BLOB, error_message TEXT NOT NULL DEFAULT '', worker_id TEXT NOT NULL DEFAULT '', attempt_count INTEGER NOT NULL DEFAULT 0, started_at DATETIME,
			finished_at DATETIME, config_version INTEGER NOT NULL, created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, UNIQUE(task_type, task_key))`,
		`CREATE TABLE stock_daily_quotes(id INTEGER PRIMARY KEY, ts_code TEXT, source TEXT, trade_date DATE, amount REAL)`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	recorded := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	require.NoError(t, db.Exec(`INSERT INTO security_master VALUES
		(1,'600410.SH','600410','华胜天成','','STOCK','SH',1,'L',''),(2,'000963.SZ','000963','华东医药','','STOCK','SZ',1,'L',''),
		(3,'002248.SZ','002248','华东数控','','STOCK','SZ',1,'L',''),(4,'600111.SH','600111','北方稀土','','STOCK','SH',1,'L','')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO untrackable_targets VALUES
		(1,11,'华胜','华胜','UNKNOWN','SECURITY_NOT_FOUND',1,?),(2,12,'华胜','华胜','UNKNOWN','SECURITY_NOT_FOUND',1,?),(3,12,'华胜','华胜','UNKNOWN','SECURITY_NOT_FOUND',1,?),
		(4,13,'华东','华东','UNKNOWN','SECURITY_NOT_FOUND',1,?),(5,14,'消费','消费','BROAD_PHRASE','THEME_NOT_TRADABLE',1,?),
		(6,15,'北方','北方','UNKNOWN','SECURITY_NOT_FOUND',1,?),(7,16,'华胜','华胜','UNKNOWN','SECURITY_NOT_FOUND',0,?)`,
		recorded, recorded, recorded, recorded, recorded, recorded, recorded).Error)
	// "北方" already names another security through an alias.
	require.NoError(t, db.Exec(`INSERT INTO security_aliases(security_master_id, alias, normalized_alias, alias_type, source, confidence, is_active) VALUES(3,'北方','北方','SHORT_NAME','TUSHARE',0.9,1)`).Error)
	cfg := &config.Config{}
	cfg.Meta.Timezone = "Asia/Shanghai"
	runtime := config.NewRuntime(&config.Snapshot{Config: cfg})
	supplementer, evaluation := &fakeSupplementer{added: map[int64][]string{11: {"600410.SH"}}, fail: map[int64]error{12: errors.New("analysis busy")}}, &fakeEvaluationCreator{}
	service := NewTargetGovernanceService(db, runtime, NewScheduledTaskService(db, runtime, nil), supplementer, evaluation, nil)
	service.now = func() time.Time { return time.Date(2026, 12, 13, 3, 0, 0, 0, config.ChinaLocation) }
	return service, db, supplementer, evaluation
}

func TestTargetGovernanceDecisionsAliasAndQueueOneSupplement(t *testing.T) {
	service, db, supplementer, evaluation := targetGovernanceFixture(t)
	ctx := context.Background()
	overview, err := service.Overview(ctx, 14)
	require.NoError(t, err)
	require.Equal(t, "2026-11-30", overview.Since)
	require.Equal(t, "华胜", overview.Groups[0].NormalizedTarget, "most mentioned first")
	require.Equal(t, 3, overview.Groups[0].Mentions, "the settled (inactive) target is not counted")
	require.Equal(t, 2, overview.Groups[0].Documents)
	require.Equal(t, TargetSuggestionUnique, overview.Groups[0].Suggestion)

	response, err := service.Decide(ctx, TargetDecisionRequest{Items: []TargetDecisionItem{
		{NormalizedTarget: "华胜", Action: TargetDecisionAlias, SecurityMasterID: 1},
		{NormalizedTarget: "消费", Action: TargetDecisionNonTarget},
		{NormalizedTarget: "北方", Action: TargetDecisionAlias, SecurityMasterID: 4},
		{NormalizedTarget: "没有", Action: TargetDecisionNonTarget},
	}})
	require.NoError(t, err)
	require.Equal(t, 2, response.Applied)
	require.Len(t, response.Skipped, 2)
	require.Contains(t, response.Skipped[0].Reason, "多义")
	require.Equal(t, 2, response.Documents)
	require.NotNil(t, response.SupplementRunID)

	var alias db_model.SecurityAlias
	require.NoError(t, db.Where("normalized_alias = ? AND alias_type = ?", "华胜", "GOVERNANCE").First(&alias).Error)
	require.Equal(t, int64(1), alias.SecurityMasterID)
	require.True(t, alias.IsActive)
	var decision db_model.TargetGovernanceDecision
	require.NoError(t, db.Where("normalized_target = ?", "华胜").First(&decision).Error)
	require.Equal(t, "600410.SH", decision.TSCode)
	require.Equal(t, *response.SupplementRunID, *decision.SupplementTaskRunID)

	var run db_model.ScheduledTaskRun
	require.NoError(t, db.First(&run, *response.SupplementRunID).Error)
	require.Equal(t, domain.ScheduledTaskTypeTargetSupplement, domain.ScheduledTaskType(run.TaskType))
	output, err := service.HandleSupplementTask(ctx, json.RawMessage(run.InputJSON))
	require.NoError(t, err)
	result := output.(TargetSupplementOutput)
	require.ElementsMatch(t, []int64{11, 12}, supplementer.seen)
	require.Equal(t, 2, supplementer.waits, "every document first waits for an idle analysis slot")
	require.Equal(t, 1, result.Supplemented)
	require.Equal(t, 1, result.Failed)
	require.Contains(t, result.Errors[0], "analysis busy")
	require.Len(t, evaluation.requests, 1)
	require.Equal(t, []int64{11}, evaluation.requests[0].DocumentIDs, "only documents that gained a recommendation are evaluated")

	// Undoing the mapping stops later analyses from using it.
	_, err = service.Decide(ctx, TargetDecisionRequest{Items: []TargetDecisionItem{{NormalizedTarget: "华胜", Action: TargetActionReset}}})
	require.NoError(t, err)
	require.NoError(t, db.First(&alias, alias.ID).Error)
	require.False(t, alias.IsActive)
	var count int64
	require.NoError(t, db.Model(&db_model.TargetGovernanceDecision{}).Where("normalized_target = ?", "华胜").Count(&count).Error)
	require.Zero(t, count)

	_, err = service.Decide(ctx, TargetDecisionRequest{})
	require.ErrorIs(t, err, ErrInvalidTargetDecision)
}
