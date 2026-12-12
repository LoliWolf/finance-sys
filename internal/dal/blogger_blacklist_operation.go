package dal

import (
	"context"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
)

var BloggerBlacklistOperations = &BloggerBlacklistOperationDML{}

type BloggerBlacklistOperationDML struct{}

func (*BloggerBlacklistOperationDML) CreateBatch(ctx context.Context, db *gorm.DB, models []db_model.BloggerBlacklistOperation) error {
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).Omit("id").CreateInBatches(models, 200).Error
}

// ListRecent returns the newest operations first.
func (*BloggerBlacklistOperationDML) ListRecent(ctx context.Context, db *gorm.DB, limit int) ([]db_model.BloggerBlacklistOperation, error) {
	var models []db_model.BloggerBlacklistOperation
	err := db.WithContext(ctx).Order("created_at DESC, id DESC").Limit(limit).Find(&models).Error
	return models, err
}
