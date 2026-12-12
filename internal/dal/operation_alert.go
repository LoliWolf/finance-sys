package dal

import (
	"context"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var OperationAlerts = &OperationAlertDML{}

type OperationAlertDML struct{}

// CreateIfAbsent inserts the alert unless its dedupe key already exists; the
// boolean reports whether this call inserted it.
func (*OperationAlertDML) CreateIfAbsent(ctx context.Context, db *gorm.DB, model *db_model.OperationAlert) (bool, error) {
	result := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "dedupe_key"}},
		DoNothing: true,
	}).Omit("id", "created_at", "updated_at").Create(model)
	return result.RowsAffected > 0, result.Error
}

func (*OperationAlertDML) UpdateByID(ctx context.Context, db *gorm.DB, id int64, values map[string]any) error {
	return ApplyUpdate(ctx, db.Model(&db_model.OperationAlert{}), UpdateParam{
		Where:          []Condition{Eq("id", id)},
		Values:         values,
		TouchUpdatedAt: true,
	}).Error
}

// ListRetryable returns alerts whose delivery failed fewer than maxAttempts times.
func (*OperationAlertDML) ListRetryable(ctx context.Context, db *gorm.DB, maxAttempts int) ([]db_model.OperationAlert, error) {
	var models []db_model.OperationAlert
	err := db.WithContext(ctx).
		Where("status = ? AND attempt_count < ?", "FAILED", maxAttempts).
		Order("id ASC").
		Find(&models).Error
	return models, err
}

// ListRecent returns the newest alerts first.
func (*OperationAlertDML) ListRecent(ctx context.Context, db *gorm.DB, limit int) ([]db_model.OperationAlert, error) {
	var models []db_model.OperationAlert
	err := db.WithContext(ctx).Order("detected_at DESC, id DESC").Limit(limit).Find(&models).Error
	return models, err
}
