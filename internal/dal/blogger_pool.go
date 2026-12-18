package dal

import (
	"context"
	"errors"
	"time"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
)

var (
	BloggerPoolAccounts    = &BloggerPoolAccountDML{}
	BloggerPoolSamples     = &BloggerPoolSampleDML{}
	BloggerPoolEvaluations = &BloggerPoolEvaluationDML{}
	BloggerPoolDecisions   = &BloggerPoolDecisionDML{}
)

type BloggerPoolAccountDML struct{}

func (*BloggerPoolAccountDML) Create(ctx context.Context, db *gorm.DB, model *db_model.BloggerPoolAccount) error {
	return db.WithContext(ctx).Omit("id").Create(model).Error
}

// ListBySource returns every account of one desk.
func (*BloggerPoolAccountDML) ListBySource(ctx context.Context, db *gorm.DB, sourceType uint16) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	err := db.WithContext(ctx).Where("source_type = ?", sourceType).Order("id").Find(&models).Error
	return models, err
}

// ListByStatuses returns the accounts in any of the statuses, oldest first.
func (*BloggerPoolAccountDML) ListByStatuses(ctx context.Context, db *gorm.DB, statuses ...string) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	err := db.WithContext(ctx).Where("status IN ?", statuses).Order("id").Find(&models).Error
	return models, err
}

// ListOpenProposals returns the accounts with a proposal awaiting a decision.
func (*BloggerPoolAccountDML) ListOpenProposals(ctx context.Context, db *gorm.DB) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	err := db.WithContext(ctx).Where("proposal_action <> ''").Order("proposed_at, id").Find(&models).Error
	return models, err
}

// ListNoted returns the accounts carrying a note tag.
func (*BloggerPoolAccountDML) ListNoted(ctx context.Context, db *gorm.DB) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	err := db.WithContext(ctx).Where("note_rule <> ''").Order("id").Find(&models).Error
	return models, err
}

// ListRecentlyChanged returns accounts in the statuses changed since, newest first.
func (*BloggerPoolAccountDML) ListRecentlyChanged(ctx context.Context, db *gorm.DB, since time.Time, limit int, statuses ...string) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	err := db.WithContext(ctx).Where("status IN ? AND status_changed_at >= ?", statuses, since).
		Order("status_changed_at DESC, id DESC").Limit(limit).Find(&models).Error
	return models, err
}

func (*BloggerPoolAccountDML) GetByIDs(ctx context.Context, db *gorm.DB, ids []int64) ([]db_model.BloggerPoolAccount, error) {
	var models []db_model.BloggerPoolAccount
	if len(ids) == 0 {
		return models, nil
	}
	err := db.WithContext(ctx).Where("id IN ?", ids).Order("id").Find(&models).Error
	return models, err
}

func (*BloggerPoolAccountDML) GetByID(ctx context.Context, db *gorm.DB, id int64) (*db_model.BloggerPoolAccount, error) {
	var model db_model.BloggerPoolAccount
	if err := db.WithContext(ctx).Where("id = ?", id).Take(&model).Error; err != nil {
		return nil, normalizeNotFound(err)
	}
	return &model, nil
}

func (*BloggerPoolAccountDML) GetByKey(ctx context.Context, db *gorm.DB, sourceType uint16, userID int64) (*db_model.BloggerPoolAccount, error) {
	var model db_model.BloggerPoolAccount
	if err := db.WithContext(ctx).Where("source_type = ? AND user_id = ?", sourceType, userID).Take(&model).Error; err != nil {
		return nil, normalizeNotFound(err)
	}
	return &model, nil
}

func (*BloggerPoolAccountDML) UpdateByID(ctx context.Context, db *gorm.DB, id int64, updates map[string]any) error {
	return db.WithContext(ctx).Model(&db_model.BloggerPoolAccount{}).Where("id = ?", id).Updates(updates).Error
}

// StatusCounts counts accounts by desk and status.
func (*BloggerPoolAccountDML) StatusCounts(ctx context.Context, db *gorm.DB) ([]BloggerPoolStatusCount, error) {
	var rows []BloggerPoolStatusCount
	err := db.WithContext(ctx).Model(&db_model.BloggerPoolAccount{}).
		Select("source_type, status, COUNT(*) AS count").Group("source_type, status").Scan(&rows).Error
	return rows, err
}

type BloggerPoolStatusCount struct {
	SourceType uint16
	Status     string
	Count      int
}

type BloggerPoolSampleDML struct{}

func (*BloggerPoolSampleDML) CreateBatch(ctx context.Context, db *gorm.DB, models []db_model.BloggerPoolSample) error {
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).Omit("id").CreateInBatches(models, 100).Error
}

// ListByAccountIDs returns the samples of the accounts, newest first.
func (*BloggerPoolSampleDML) ListByAccountIDs(ctx context.Context, db *gorm.DB, accountIDs []int64) ([]db_model.BloggerPoolSample, error) {
	var models []db_model.BloggerPoolSample
	if len(accountIDs) == 0 {
		return models, nil
	}
	err := db.WithContext(ctx).Where("account_id IN ?", accountIDs).Order("analyzed_at DESC, id DESC").Find(&models).Error
	return models, err
}

type BloggerPoolEvaluationDML struct{}

// CreateBatch inserts the evaluations and fills their ids.
func (*BloggerPoolEvaluationDML) CreateBatch(ctx context.Context, db *gorm.DB, models []db_model.BloggerPoolEvaluation) error {
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).Omit("id").CreateInBatches(models, 200).Error
}

func (*BloggerPoolEvaluationDML) GetByIDs(ctx context.Context, db *gorm.DB, ids []int64) ([]db_model.BloggerPoolEvaluation, error) {
	var models []db_model.BloggerPoolEvaluation
	if len(ids) == 0 {
		return models, nil
	}
	err := db.WithContext(ctx).Where("id IN ?", ids).Find(&models).Error
	return models, err
}

// ListByAccount returns the account's evaluations, newest first.
func (*BloggerPoolEvaluationDML) ListByAccount(ctx context.Context, db *gorm.DB, accountID int64, limit int) ([]db_model.BloggerPoolEvaluation, error) {
	var models []db_model.BloggerPoolEvaluation
	err := db.WithContext(ctx).Where("account_id = ?", accountID).Order("created_at DESC, id DESC").Limit(limit).Find(&models).Error
	return models, err
}

type BloggerPoolDecisionDML struct{}

func (*BloggerPoolDecisionDML) Create(ctx context.Context, db *gorm.DB, model *db_model.BloggerPoolDecision) error {
	return db.WithContext(ctx).Omit("id").Create(model).Error
}

func (*BloggerPoolDecisionDML) CreateBatch(ctx context.Context, db *gorm.DB, models []db_model.BloggerPoolDecision) error {
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).Omit("id").CreateInBatches(models, 200).Error
}

func (*BloggerPoolDecisionDML) GetByID(ctx context.Context, db *gorm.DB, id int64) (*db_model.BloggerPoolDecision, error) {
	var model db_model.BloggerPoolDecision
	if err := db.WithContext(ctx).Where("id = ?", id).Take(&model).Error; err != nil {
		return nil, normalizeNotFound(err)
	}
	return &model, nil
}

// ListRecent returns the newest decisions except the given actions.
func (*BloggerPoolDecisionDML) ListRecent(ctx context.Context, db *gorm.DB, limit int, excludeActions ...string) ([]db_model.BloggerPoolDecision, error) {
	var models []db_model.BloggerPoolDecision
	query := db.WithContext(ctx).Order("created_at DESC, id DESC").Limit(limit)
	if len(excludeActions) > 0 {
		query = query.Where("action NOT IN ?", excludeActions)
	}
	err := query.Find(&models).Error
	return models, err
}

// ListByAccount returns the account's decisions, newest first.
func (*BloggerPoolDecisionDML) ListByAccount(ctx context.Context, db *gorm.DB, accountID int64, limit int) ([]db_model.BloggerPoolDecision, error) {
	var models []db_model.BloggerPoolDecision
	err := db.WithContext(ctx).Where("account_id = ?", accountID).Order("created_at DESC, id DESC").Limit(limit).Find(&models).Error
	return models, err
}

// CountBySourceSince counts one action per desk since a time; a non-empty
// rule narrows it to decisions of that rule.
func (*BloggerPoolDecisionDML) CountBySourceSince(ctx context.Context, db *gorm.DB, action string, rule string, since time.Time) (map[uint16]int, error) {
	var rows []struct {
		SourceType uint16
		Count      int
	}
	query := db.WithContext(ctx).Table("blogger_pool_decisions AS d").
		Select("a.source_type, COUNT(*) AS count").
		Joins("JOIN blogger_pool_accounts AS a ON a.id = d.account_id").
		Where("d.action = ? AND d.created_at >= ?", action, since)
	if rule != "" {
		query = query.Where("d.rule = ?", rule)
	}
	err := query.Group("a.source_type").Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	counts := make(map[uint16]int, len(rows))
	for _, row := range rows {
		counts[row.SourceType] = row.Count
	}
	return counts, nil
}

func (*BloggerPoolDecisionDML) MarkUndone(ctx context.Context, db *gorm.DB, id int64, at time.Time) error {
	return db.WithContext(ctx).Model(&db_model.BloggerPoolDecision{}).Where("id = ? AND undone_at IS NULL", id).Update("undone_at", at).Error
}

// normalizeNotFound maps GORM's missing-record error to ErrNotFound.
func normalizeNotFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ErrNotFound
	}
	return err
}
