//go:build cgo

package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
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

type fakePlanAnalyzer struct {
	intents []domain.PlanIntent
	err     error
	calls   int
}

func (f *fakePlanAnalyzer) Analyze(context.Context, domain.Document, domain.ParseRun) ([]domain.PlanIntent, error) {
	f.calls++
	return f.intents, f.err
}

// unexpectedRules fails the test: these flows must not generate a plan.
type unexpectedRules struct{ t *testing.T }

func (r unexpectedRules) Generate(intent domain.TrackablePlanIntent, _ config.RulesConfig, _ time.Time, _ int64) domain.CandidatePlan {
	r.t.Fatalf("unexpected plan for %s", intent.TSCode)
	return domain.CandidatePlan{}
}

var supplementDate = time.Date(2026, 11, 26, 0, 0, 0, 0, time.UTC)

func supplementIntent(symbol string) domain.PlanIntent {
	return domain.PlanIntent{Analyst: "博主甲", Institution: "同花顺", Symbol: symbol, Direction: domain.TradeDirectionLong, Thesis: "看好", Confidence: 0.7, Evidence: []domain.EvidenceSpan{{Text: symbol}}}
}

// supplementTestService has document 1 recommending 胜宏科技 (plan 20, event 30)
// on 2026-11-26 with a saved parse run. Its run 9 left three untrackable
// targets: "宁德" now resolves to 宁德时代 (a gap), "胜宏" to the recommended
// 胜宏科技, and the third still resolves to nothing.
func supplementTestService(t *testing.T, status string) (*DocumentService, *fakePlanAnalyzer) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&db_model.Document{}, &db_model.ParseRun{}, &db_model.UntrackableTarget{},
		&db_model.RecommendationEvent{}, &db_model.TradeCandidatePlan{}, &db_model.SecurityMaster{}, &db_model.SecurityAlias{}))
	// SQLite cannot parse the CURRENT_TIMESTAMP(3) defaults of these two models.
	for _, ddl := range []string{
		`CREATE TABLE instrument_resolution_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, document_id INTEGER NOT NULL, parse_run_id INTEGER,
			config_version INTEGER NOT NULL DEFAULT 0, agent_mode TEXT NOT NULL DEFAULT '', route TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
			schema_version TEXT NOT NULL DEFAULT '', agent_version TEXT NOT NULL DEFAULT '', skill_name TEXT NOT NULL DEFAULT '',
			skill_version TEXT NOT NULL DEFAULT '', skill_hash TEXT NOT NULL DEFAULT '', fallback_used NUMERIC NOT NULL DEFAULT 0,
			raw_target_count INTEGER NOT NULL DEFAULT 0, candidate_plan_input_count INTEGER NOT NULL DEFAULT 0, candidate_plan_count INTEGER NOT NULL DEFAULT 0,
			untrackable_count INTEGER NOT NULL DEFAULT 0, tool_call_count INTEGER NOT NULL DEFAULT 0, error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '', started_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP, finished_at DATETIME, duration_ms INTEGER NOT NULL DEFAULT 0,
			targets_json TEXT NOT NULL, tool_traces_json TEXT NOT NULL, shadow_compare_json TEXT NOT NULL, raw_metadata_json TEXT NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP)`,
		`CREATE TABLE external_document_ingestions (id INTEGER PRIMARY KEY, document_id INTEGER, article_date DATE, status INTEGER)`,
	} {
		require.NoError(t, db.Exec(ddl).Error)
	}
	require.NoError(t, db.Create(&db_model.Document{ID: 1, Status: status, Author: "博主甲", Institution: "同花顺", FileName: "ths-1.txt", RawContent: []byte("看好胜宏科技")}).Error)
	require.NoError(t, db.Create(&db_model.ParseRun{ID: 5, DocumentID: 1, Status: "PARSED", CleanedText: "看好胜宏科技", ChunksJSON: []byte(`[{"index":0,"text":"看好胜宏科技"}]`), RawMetadataJSON: []byte(`{}`)}).Error)
	require.NoError(t, db.Create(&db_model.InstrumentResolutionRun{ID: 9, DocumentID: 1, Status: "SUCCEEDED", StartedAt: time.Now(), TargetsJSON: []byte(`[]`), ToolTracesJSON: []byte(`[]`), ShadowCompareJSON: []byte(`{}`), RawMetadataJSON: []byte(`{"trade_date":"2026-11-26"}`)}).Error)
	for _, master := range []db_model.SecurityMaster{
		{ID: 1, TSCode: "300476.SZ", Symbol: "300476", Name: "胜宏科技", Market: "SZ", AssetType: "STOCK"},
		{ID: 2, TSCode: "300750.SZ", Symbol: "300750", Name: "宁德时代", Market: "SZ", AssetType: "STOCK"},
		{ID: 3, TSCode: "000725.SZ", Symbol: "000725", Name: "京东方Ａ", Market: "SZ", AssetType: "STOCK"},
	} {
		master.ListStatus, master.IsActive, master.Source, master.RawJSON = "L", true, "TEST", []byte("{}")
		require.NoError(t, db.Create(&master).Error)
	}
	for _, alias := range []db_model.SecurityAlias{{SecurityMasterID: 1, AliasName: "胜宏"}, {SecurityMasterID: 2, AliasName: "宁德"}} {
		alias.NormalizedAlias, alias.AliasType, alias.Source, alias.Confidence, alias.IsActive = alias.AliasName, "SHORT_NAME", "TEST", 0.8, true
		require.NoError(t, db.Create(&alias).Error)
	}
	for id, raw := range map[int64]string{40: "宁德", 41: "胜宏", 42: "某个查不到的标的"} {
		require.NoError(t, db.Create(&db_model.UntrackableTarget{ID: id, ResolutionRunID: 9, DocumentID: 1, RawTarget: raw, TargetKind: "UNKNOWN", ReasonCode: "SECURITY_NOT_FOUND", EvidenceJSON: []byte(`[]`), CandidatesJSON: []byte(`[]`), IsActive: true}).Error)
	}
	if status == "PLANNED" {
		planID := int64(20)
		require.NoError(t, db.Create(&db_model.TradeCandidatePlan{ID: planID, DocumentID: 1, ParseRunID: 5, Symbol: "300476.SZ", AssetType: "A_SHARE", Market: "SZ", Direction: "LONG", TradeDate: supplementDate, Status: "NEEDS_REVIEW", Thesis: "原判断", RisksJSON: []byte(`[]`), EvidenceJSON: []byte(`[]`)}).Error)
		require.NoError(t, db.Create(&db_model.RecommendationEvent{ID: 30, BloggerID: 1, SourceDocumentID: 1, PlanID: &planID, ParseRunID: 5, Symbol: "300476.SZ", AssetType: "A_SHARE", Market: "SZ", Direction: "LONG", RecommendDate: supplementDate, Status: "NEEDS_REVIEW", Thesis: "原判断", DedupeKey: "k30"}).Error)
	}
	cfg := &config.Config{}
	cfg.Meta.ConfigVersion = 87
	cfg.LLM.TimeoutMS = 600000
	cfg.Agent.Observation = config.ObservationConfig{Enabled: true, PersistSuccess: true, PersistFailure: true, MaxJSONBytes: 1 << 20}
	analyzer := &fakePlanAnalyzer{}
	s := NewDocumentService(db, config.NewRuntime(&config.Snapshot{Config: cfg}), nil, analyzer, NewCandidateAssembler(NewSecurityService(db, nil), nil), unexpectedRules{t}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return s, analyzer
}

func requireRecordedRecommendationUntouched(t *testing.T, s *DocumentService) {
	t.Helper()
	var plans []db_model.TradeCandidatePlan
	require.NoError(t, s.db.Find(&plans).Error)
	require.Len(t, plans, 1)
	require.Equal(t, int64(20), plans[0].ID)
	var events []db_model.RecommendationEvent
	require.NoError(t, s.db.Find(&events).Error)
	require.Len(t, events, 1)
	require.Equal(t, int64(30), events[0].ID)
	require.Equal(t, "原判断", events[0].Thesis)
	var document db_model.Document
	require.NoError(t, s.db.First(&document, 1).Error)
	require.Equal(t, "PLANNED", document.Status)
}

func latestSupplementRun(t *testing.T, s *DocumentService) db_model.InstrumentResolutionRun {
	t.Helper()
	var run db_model.InstrumentResolutionRun
	require.NoError(t, s.db.Order("id DESC").First(&run).Error)
	require.NotEqual(t, int64(9), run.ID)
	require.Contains(t, string(run.RawMetadataJSON), `"operation":"supplement"`)
	require.Contains(t, string(run.RawMetadataJSON), `"trade_date":"2026-11-26"`)
	return run
}

// activeUntrackableIDs lists the document's open untrackable targets.
func activeUntrackableIDs(t *testing.T, s *DocumentService) []int64 {
	t.Helper()
	var ids []int64
	require.NoError(t, s.db.Model(&db_model.UntrackableTarget{}).Where("is_active = ?", true).Order("id").Pluck("id", &ids).Error)
	return ids
}

func TestSupplementOnlyFillsGapsAndKeepsRecordedRecommendations(t *testing.T) {
	s, analyzer := supplementTestService(t, "PLANNED")
	rerun := supplementIntent("胜宏科技")
	rerun.Direction, rerun.Thesis = domain.TradeDirectionShort, "新的说法"
	// The rerun misses the 宁德 gap and finds 京东方, which was never a gap.
	analyzer.intents = []domain.PlanIntent{rerun, supplementIntent("京东方Ａ"), supplementIntent("某个查不到的标的")}

	result, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.NoError(t, err)
	require.Empty(t, result.Added)
	require.Equal(t, []string{"300476.SZ"}, result.Kept)
	require.Equal(t, []string{"000725.SZ"}, result.Ignored)
	require.Equal(t, "rerun did not find the untrackable targets again", result.Note)
	require.Equal(t, "PLANNED", result.Status)
	require.Equal(t, "2026-11-26", result.TradeDate)
	requireRecordedRecommendationUntouched(t, s)
	run := latestSupplementRun(t, s)
	require.Equal(t, "SUCCEEDED", run.Status)
	require.Equal(t, run.ID, result.ResolutionRunID)
	// The open gap stays recorded for a later supplement; the target that now
	// names a recommended security is closed; the rerun's view is not stored.
	require.Equal(t, []int64{40, 42}, activeUntrackableIDs(t, s))
}

func TestSupplementSkipsADocumentWithoutGapsWithoutAnalyzing(t *testing.T) {
	s, analyzer := supplementTestService(t, "PLANNED")
	require.NoError(t, s.db.Model(&db_model.UntrackableTarget{}).Where("id = ?", 40).Update("is_active", false).Error)

	result, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.NoError(t, err)
	require.Zero(t, analyzer.calls)
	require.Equal(t, "no untrackable target resolves to a new security", result.Note)
	require.Zero(t, result.ResolutionRunID)
	requireRecordedRecommendationUntouched(t, s)
	require.Equal(t, []int64{42}, activeUntrackableIDs(t, s))
}

func TestSupplementLeavesTheDocumentAloneWhenTheRerunFindsNothing(t *testing.T) {
	s, analyzer := supplementTestService(t, "PLANNED")
	analyzer.intents = []domain.PlanIntent{supplementIntent("某个查不到的标的")}

	result, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.NoError(t, err)
	require.Equal(t, "rerun resolved no trackable target", result.Note)
	require.Empty(t, result.Added)
	requireRecordedRecommendationUntouched(t, s)
	require.Equal(t, "FAILED", latestSupplementRun(t, s).Status)
	require.Equal(t, []int64{40, 41, 42}, activeUntrackableIDs(t, s))
}

func TestSupplementAnalyzerFailureKeepsTheFinishedStatus(t *testing.T) {
	s, analyzer := supplementTestService(t, "PLANNED")
	analyzer.err = errors.New("model timeout")

	_, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.ErrorContains(t, err, "model timeout")
	requireRecordedRecommendationUntouched(t, s)
	require.Equal(t, "FAILED", latestSupplementRun(t, s).Status)
	require.Equal(t, []int64{40, 41, 42}, activeUntrackableIDs(t, s))
	_, err = s.acquireDocumentAnalysis(1)
	require.NoError(t, err, "the document lock is released")
}

func TestSupplementTreatsAnEmptyRerunAsNothingToAdd(t *testing.T) {
	s, _ := supplementTestService(t, "PLANNED")

	result, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.NoError(t, err)
	require.Equal(t, "rerun extracted no recommendation", result.Note)
	requireRecordedRecommendationUntouched(t, s)
	require.Equal(t, "FAILED", latestSupplementRun(t, s).Status)
}

func TestSupplementIgnoresARunningRecordLeftByAStoppedProcess(t *testing.T) {
	s, analyzer := supplementTestService(t, "PLANNED")
	require.NoError(t, s.db.Model(&db_model.InstrumentResolutionRun{}).Where("id = ?", 9).
		Updates(map[string]any{"status": "RUNNING", "started_at": time.Now().Add(-48 * time.Hour)}).Error)
	analyzer.intents = []domain.PlanIntent{supplementIntent("胜宏科技")}

	result, err := s.SupplementParsedDocument(context.Background(), 1, nil)

	require.NoError(t, err)
	require.Equal(t, 1, analyzer.calls)
	require.Equal(t, []string{"300476.SZ"}, result.Kept)
}

func TestSupplementRejectsUnfinishedOrConflictingDocumentsBeforeAnalysis(t *testing.T) {
	for _, status := range []string{"FAILED", "PARSED", "INGESTED", "ANALYZING"} {
		s, analyzer := supplementTestService(t, status)
		_, err := s.SupplementParsedDocument(context.Background(), 1, nil)
		require.ErrorIs(t, err, ErrDocumentSupplementNotAllowed, status)
		require.Zero(t, analyzer.calls)
	}
	ctx := context.Background()
	for name, prepare := range map[string]func(*DocumentService) (*time.Time, error){
		"running analysis": func(s *DocumentService) (*time.Time, error) {
			return nil, s.db.Model(&db_model.InstrumentResolutionRun{}).Where("id = ?", 9).Update("status", "RUNNING").Error
		},
		"other recorded date": func(s *DocumentService) (*time.Time, error) {
			return nil, s.db.Model(&db_model.RecommendationEvent{}).Where("id = ?", 30).Update("recommend_date", supplementDate.AddDate(0, 0, 1)).Error
		},
		"other requested date": func(s *DocumentService) (*time.Time, error) {
			other := supplementDate.AddDate(0, 0, -1)
			return &other, nil
		},
		"no saved text": func(s *DocumentService) (*time.Time, error) {
			return nil, s.db.Model(&db_model.ParseRun{}).Where("id = ?", 5).Update("status", "FAILED").Error
		},
	} {
		s, analyzer := supplementTestService(t, "PLANNED")
		requested, err := prepare(s)
		require.NoError(t, err, name)
		_, err = s.SupplementParsedDocument(ctx, 1, requested)
		switch name {
		case "running analysis":
			require.ErrorIs(t, err, ErrDocumentAnalysisBusy)
		case "no saved text":
			require.ErrorIs(t, err, ErrDocumentSupplementNoParsedText)
		default:
			require.ErrorIs(t, err, ErrDocumentRetryDateConflict, name)
		}
		require.Zero(t, analyzer.calls, name)
		requireRecordedRecommendationUntouched(t, s)
	}
}
