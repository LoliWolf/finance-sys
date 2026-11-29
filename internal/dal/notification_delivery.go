package dal

import (
	"context"
	"time"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
)

var NotificationDeliveries = &NotificationDeliveryDML{}

type NotificationDeliveryDML struct{}

func (*NotificationDeliveryDML) CreateBatch(ctx context.Context, db *gorm.DB, models []db_model.NotificationDelivery) error {
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).Omit("id").CreateInBatches(models, 200).Error
}

// QueryDeliveredSince returns the latest delivery per item key of one kind
// created at or after since; item keys without a delivery are absent.
func (*NotificationDeliveryDML) QueryDeliveredSince(ctx context.Context, db *gorm.DB, kind string, itemKeys []string, since time.Time) (map[string]db_model.NotificationDelivery, error) {
	result := make(map[string]db_model.NotificationDelivery, len(itemKeys))
	if len(itemKeys) == 0 {
		return result, nil
	}
	var models []db_model.NotificationDelivery
	err := db.WithContext(ctx).
		Where("kind = ?", kind).
		Where("item_key IN ?", itemKeys).
		Where("created_at >= ?", since.UTC()).
		Order("created_at ASC, id ASC").
		Find(&models).Error
	if err != nil {
		return nil, err
	}
	for _, model := range models {
		result[model.ItemKey] = model
	}
	return result, nil
}
