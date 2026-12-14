package dal

import (
	"context"
	"errors"
	"time"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var RecommendationEvents = &RecommendationEventDML{}

type RecommendationEventDML struct{}

type RecommendationEventEvaluationFilter struct {
	DateFrom          *time.Time
	DateTo            *time.Time
	DocumentIDs       []int64
	BloggerIDs        []int64
	Symbols           []string
	EventIDs          []int64
	OnlyActive        bool
	ExcludeSuperseded bool
	// Unfinished, when set, keeps only events that still lack a READY metric
	// of the calc version for one of the windows, including windows that
	// have no metric row yet.
	Unfinished *UnfinishedMetricFilter
	AfterID    int64
	Limit      int
}

type UnfinishedMetricFilter struct {
	Windows     []int
	CalcVersion string
	QuoteSource string
}

func (*RecommendationEventDML) Create(ctx context.Context, db *gorm.DB, model *db_model.RecommendationEvent) error {
	return db.WithContext(ctx).Create(model).Error
}

func (*RecommendationEventDML) UpsertByDedupeKey(ctx context.Context, db *gorm.DB, model *db_model.RecommendationEvent) error {
	sameSourceDocument := "source_document_id = VALUES(source_document_id)"
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "dedupe_key"}},
		DoUpdates: clause.Assignments(map[string]any{
			"plan_id":            gorm.Expr("IF(" + sameSourceDocument + ", VALUES(plan_id), plan_id)"),
			"parse_run_id":       gorm.Expr("IF(" + sameSourceDocument + ", VALUES(parse_run_id), parse_run_id)"),
			"reference_price":    gorm.Expr("IF(" + sameSourceDocument + ", VALUES(reference_price), reference_price)"),
			"confidence":         gorm.Expr("IF(" + sameSourceDocument + ", VALUES(confidence), confidence)"),
			"participation_type": gorm.Expr("IF(" + sameSourceDocument + ", VALUES(participation_type), participation_type)"),
			"status":             gorm.Expr("IF(" + sameSourceDocument + ", VALUES(status), status)"),
			"thesis":             gorm.Expr("IF(" + sameSourceDocument + ", VALUES(thesis), thesis)"),
			"config_version":     gorm.Expr("IF(" + sameSourceDocument + ", VALUES(config_version), config_version)"),
			"rule_version":       gorm.Expr("IF(" + sameSourceDocument + ", VALUES(rule_version), rule_version)"),
			"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
		}),
	}).Create(model).Error
}

func (*RecommendationEventDML) QueryByID(ctx context.Context, db *gorm.DB, id int64) (*db_model.RecommendationEvent, error) {
	var model db_model.RecommendationEvent
	err := ApplyQuery(ctx, db, QueryParam{
		Where: []Condition{Eq("id", id)},
		Limit: 1,
	}).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &model, nil
}

func (*RecommendationEventDML) QueryByDedupeKey(ctx context.Context, db *gorm.DB, dedupeKey string) (*db_model.RecommendationEvent, error) {
	var model db_model.RecommendationEvent
	err := ApplyQuery(ctx, db, QueryParam{
		Where: []Condition{Eq("dedupe_key", dedupeKey)},
		Limit: 1,
	}).First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &model, nil
}

func (*RecommendationEventDML) QueryByDocumentID(ctx context.Context, db *gorm.DB, documentID int64) ([]db_model.RecommendationEvent, error) {
	return RecommendationEvents.QueryByParam(ctx, db, QueryParam{
		Where:  []Condition{Eq("source_document_id", documentID)},
		Orders: []OrderParam{OrderBy("created_at", true), OrderBy("id", true)},
	})
}

func (*RecommendationEventDML) DeleteDirectSectorEventsByDocumentID(ctx context.Context, db *gorm.DB, documentID int64) error {
	return RecommendationEvents.DeleteDirectEventsByDocumentID(ctx, db, documentID, []string{"SECTOR"})
}

// TrackedSymbol is a recommended symbol with its earliest recommendation date
// in the queried range.
type TrackedSymbol struct {
	Symbol             string    `gorm:"column:symbol"`
	FirstRecommendDate time.Time `gorm:"column:first_recommend_date"`
}

// QueryTrackedSymbols lists the symbols of one asset type with a
// non-superseded recommendation dated on or after since.
func (*RecommendationEventDML) QueryTrackedSymbols(ctx context.Context, db *gorm.DB, assetType string, since time.Time) ([]TrackedSymbol, error) {
	var rows []TrackedSymbol
	err := db.WithContext(ctx).
		Model(&db_model.RecommendationEvent{}).
		Select("symbol, MIN(recommend_date) AS first_recommend_date").
		Where("asset_type = ? AND status <> ? AND recommend_date >= ?", assetType, "SUPERSEDED", since).
		Group("symbol").
		Order("symbol ASC").
		Scan(&rows).Error
	return rows, err
}

// DeleteDirectEventsByDocumentID removes the document's plan-less events of
// the given asset types, which a reanalysis writes again.
func (*RecommendationEventDML) DeleteDirectEventsByDocumentID(ctx context.Context, db *gorm.DB, documentID int64, assetTypes []string) error {
	if len(assetTypes) == 0 {
		return nil
	}
	return db.WithContext(ctx).
		Where("source_document_id = ? AND asset_type IN ? AND plan_id IS NULL", documentID, assetTypes).
		Delete(&db_model.RecommendationEvent{}).Error
}

func (*RecommendationEventDML) QueryLatest(ctx context.Context, db *gorm.DB, limit int) ([]db_model.RecommendationEvent, error) {
	return RecommendationEvents.QueryByParam(ctx, db, QueryParam{
		Orders: []OrderParam{OrderBy("created_at", true), OrderBy("id", true)},
		Limit:  limit,
	})
}

func (*RecommendationEventDML) QueryByParam(ctx context.Context, db *gorm.DB, param QueryParam) ([]db_model.RecommendationEvent, error) {
	var models []db_model.RecommendationEvent
	if err := ApplyQuery(ctx, db, param).Find(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}

func (*RecommendationEventDML) QueryForEvaluation(ctx context.Context, db *gorm.DB, filter RecommendationEventEvaluationFilter) ([]db_model.RecommendationEvent, error) {
	var models []db_model.RecommendationEvent
	tx := db.WithContext(ctx).Order("id ASC")
	if filter.DateFrom != nil {
		tx = tx.Where("recommend_date >= ?", *filter.DateFrom)
	}
	if filter.DateTo != nil {
		tx = tx.Where("recommend_date <= ?", *filter.DateTo)
	}
	if len(filter.DocumentIDs) > 0 {
		tx = tx.Where("source_document_id IN ?", filter.DocumentIDs)
	}
	if len(filter.BloggerIDs) > 0 {
		tx = tx.Where("blogger_id IN ?", filter.BloggerIDs)
	}
	if len(filter.Symbols) > 0 {
		tx = tx.Where("symbol IN ?", filter.Symbols)
	}
	if len(filter.EventIDs) > 0 {
		tx = tx.Where("id IN ?", filter.EventIDs)
	}
	if filter.OnlyActive {
		tx = tx.Where("status = ?", "ACTIVE")
	} else if filter.ExcludeSuperseded {
		tx = tx.Where("status <> ?", "SUPERSEDED")
	}
	if unfinished := filter.Unfinished; unfinished != nil {
		windows := make([]int, 0, len(unfinished.Windows))
		seen := make(map[int]struct{}, len(unfinished.Windows))
		for _, window := range unfinished.Windows {
			if _, duplicated := seen[window]; !duplicated {
				seen[window] = struct{}{}
				windows = append(windows, window)
			}
		}
		if len(windows) == 0 || unfinished.CalcVersion == "" || unfinished.QuoteSource == "" {
			return nil, errors.New("unfinished evaluation filter requires windows, calc version and quote source")
		}
		tx = tx.Where(`(SELECT COUNT(*) FROM recommendation_event_window_metrics AS m
			WHERE m.recommendation_event_id = recommendation_events.id AND m.quote_source = ?
			AND m.window_days IN ? AND m.status = ? AND m.calc_version = ?) < ?`,
			unfinished.QuoteSource, windows, "READY", unfinished.CalcVersion, len(windows))
	}
	if filter.AfterID > 0 {
		tx = tx.Where("id > ?", filter.AfterID)
	}
	if filter.Limit > 0 {
		tx = tx.Limit(filter.Limit)
	}
	if err := tx.Find(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}

func (*RecommendationEventDML) QueryForTrading(ctx context.Context, db *gorm.DB, asOf time.Time, recommendFrom, recommendThrough string, minConfidence float64, afterID int64, limit int) ([]db_model.RecommendationEvent, error) {
	var models []db_model.RecommendationEvent
	tx := db.WithContext(ctx).
		Where("asset_type IN ?", []string{"A_SHARE", "STOCK", "ETF"}).
		Where("market IN ?", []string{"SH", "SZ"}).
		Where("direction IN ?", []string{"LONG", "BUY"}).
		// Missing source prices do not invalidate a recommendation fact. Only
		// admit this specific review reason; all other review states fail closed.
		Where(`(status = ? OR (status = ? AND reference_price = 0 AND EXISTS (
			SELECT 1 FROM trade_candidate_plans p
			WHERE p.id = recommendation_events.plan_id AND p.status = ?
			AND p.reference_price = 0 AND p.pricing_note = ?
		)))`, "ACTIVE", "NEEDS_REVIEW", "NEEDS_REVIEW", "missing explicit price in source text").
		Where("confidence >= ?", minConfidence).
		Where("recommend_date >= ? AND recommend_date <= ?", recommendFrom, recommendThrough).
		Where("created_at <= ?", asOf).
		Where("updated_at <= ?", asOf).
		// ID keyset order matches after_id, including late-ingested older dates.
		Order("id DESC")
	if afterID > 0 {
		tx = tx.Where("id < ?", afterID)
	}
	if limit > 0 {
		tx = tx.Limit(limit)
	}
	if err := tx.Find(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}
