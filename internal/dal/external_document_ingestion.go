package dal

import (
	"context"
	"errors"
	"time"

	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ExternalDocumentIngestions = &ExternalDocumentIngestionDML{}

type ExternalDocumentIngestionDML struct{}

func (*ExternalDocumentIngestionDML) QueryByDocumentID(ctx context.Context, db *gorm.DB, id int64) ([]db_model.ExternalDocumentIngestion, error) {
	var rows []db_model.ExternalDocumentIngestion
	err := db.WithContext(ctx).Where("document_id = ?", id).Order("id ASC").Find(&rows).Error
	return rows, err
}

// QueryPublishTimes returns, per document, the earliest remote_modified_at
// its ingestions from the given sources recorded; documents without one are
// absent. Queried in batches of document IDs.
func (*ExternalDocumentIngestionDML) QueryPublishTimes(ctx context.Context, db *gorm.DB, documentIDs []int64, sourceTypes []domain.ExternalDocumentSourceType) (map[int64]time.Time, error) {
	result := make(map[int64]time.Time)
	if len(documentIDs) == 0 || len(sourceTypes) == 0 {
		return result, nil
	}
	types := make([]uint16, 0, len(sourceTypes))
	for _, sourceType := range sourceTypes {
		types = append(types, uint16(sourceType))
	}
	const queryBatchSize = 1000
	for start := 0; start < len(documentIDs); start += queryBatchSize {
		var rows []struct {
			DocumentID       int64
			RemoteModifiedAt time.Time
		}
		err := db.WithContext(ctx).Model(&db_model.ExternalDocumentIngestion{}).
			Select("document_id", "remote_modified_at").
			Where("document_id IN ? AND source_type IN ? AND remote_modified_at IS NOT NULL", documentIDs[start:min(start+queryBatchSize, len(documentIDs))], types).
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if current, ok := result[row.DocumentID]; !ok || row.RemoteModifiedAt.Before(current) {
				result[row.DocumentID] = row.RemoteModifiedAt
			}
		}
	}
	return result, nil
}

// ExternalDocumentDailyCount counts ingestion rows per local discovery day,
// source, ingestion status and the linked document's status ("" when the
// document does not exist yet).
type ExternalDocumentDailyCount struct {
	Day             string
	SourceType      int32
	IngestionStatus int32
	DocumentStatus  string
	Count           int64
}

// DailyCounts groups rows discovered at or after since by local day. The
// application stores UTC instants, so utcOffsetSeconds shifts them into the
// configured timezone before taking the date.
func (*ExternalDocumentIngestionDML) DailyCounts(ctx context.Context, db *gorm.DB, since time.Time, utcOffsetSeconds int) ([]ExternalDocumentDailyCount, error) {
	var rows []ExternalDocumentDailyCount
	err := db.WithContext(ctx).Raw(`SELECT DATE_FORMAT(DATE_ADD(e.discovered_at, INTERVAL ? SECOND), '%Y-%m-%d') AS day,
		e.source_type, e.status AS ingestion_status, COALESCE(d.status, '') AS document_status, COUNT(*) AS count
		FROM external_document_ingestions e
		LEFT JOIN documents d ON d.id = e.document_id
		WHERE e.discovered_at >= ?
		GROUP BY day, e.source_type, e.status, document_status`, utcOffsetSeconds, since.UTC()).Scan(&rows).Error
	return rows, err
}

func (*ExternalDocumentIngestionDML) FinishDocumentRetry(ctx context.Context, db *gorm.DB, id int64, succeeded bool, message string) error {
	values := map[string]any{"status": 6, "last_error": message, "updated_at": gorm.Expr("CURRENT_TIMESTAMP")}
	if succeeded {
		values["status"], values["last_error"], values["analyzed_at"] = 5, "", time.Now().UTC()
	}
	return db.WithContext(ctx).Model(&db_model.ExternalDocumentIngestion{}).Where("document_id = ? AND status <> 5", id).Updates(values).Error
}

func (*ExternalDocumentIngestionDML) BeginDocumentRetry(ctx context.Context, db *gorm.DB, id int64) error {
	return db.WithContext(ctx).Model(&db_model.ExternalDocumentIngestion{}).Where("document_id = ? AND status <> 5", id).
		Updates(map[string]any{"status": 4, "attempt_count": gorm.Expr("attempt_count + 1"), "last_error": "", "updated_at": gorm.Expr("CURRENT_TIMESTAMP")}).Error
}

func (*ExternalDocumentIngestionDML) Ensure(ctx context.Context, db *gorm.DB, model *db_model.ExternalDocumentIngestion) (*db_model.ExternalDocumentIngestion, bool, error) {
	result := db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "source_type"},
			{Name: "source_path_hash"},
			{Name: "source_version"},
		},
		DoNothing: true,
	}).Create(model)
	if result.Error != nil {
		return nil, false, result.Error
	}
	if result.RowsAffected > 0 {
		return model, true, nil
	}
	existing, err := ExternalDocumentIngestions.QueryBySourceVersion(ctx, db, domain.ExternalDocumentSourceType(model.SourceType), model.SourcePathHash, model.SourceVersion)
	return existing, false, err
}

func (*ExternalDocumentIngestionDML) QueryBySourceVersion(ctx context.Context, db *gorm.DB, sourceType domain.ExternalDocumentSourceType, pathHash string, sourceVersion string) (*db_model.ExternalDocumentIngestion, error) {
	var model db_model.ExternalDocumentIngestion
	err := db.WithContext(ctx).
		Where("source_type = ? AND source_path_hash = ? AND source_version = ?", uint16(sourceType), pathHash, sourceVersion).
		First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &model, nil
}

func (*ExternalDocumentIngestionDML) MarkDownloading(ctx context.Context, db *gorm.DB, id int64) error {
	return ApplyUpdate(ctx, db.Model(&db_model.ExternalDocumentIngestion{}), UpdateParam{
		Where: []Condition{Eq("id", id)},
		Values: map[string]any{
			"status":        uint8(domain.ExternalDocumentIngestionStatusDownloading),
			"attempt_count": gorm.Expr("attempt_count + 1"),
			"last_error":    "",
		},
		TouchUpdatedAt: true,
	}).Error
}

func (*ExternalDocumentIngestionDML) MarkIngested(ctx context.Context, db *gorm.DB, id int64, documentID int64, contentSHA256 string, downloadedAt time.Time) error {
	return ApplyUpdate(ctx, db.Model(&db_model.ExternalDocumentIngestion{}), UpdateParam{
		Where: []Condition{Eq("id", id)},
		Values: map[string]any{
			"status":         uint8(domain.ExternalDocumentIngestionStatusIngested),
			"document_id":    documentID,
			"content_sha256": contentSHA256,
			"downloaded_at":  downloadedAt,
			"last_error":     "",
		},
		TouchUpdatedAt: true,
	}).Error
}

func (*ExternalDocumentIngestionDML) MarkAnalyzing(ctx context.Context, db *gorm.DB, id int64) error {
	return ApplyUpdate(ctx, db.Model(&db_model.ExternalDocumentIngestion{}), UpdateParam{
		Where:          []Condition{Eq("id", id)},
		Values:         map[string]any{"status": uint8(domain.ExternalDocumentIngestionStatusAnalyzing), "last_error": ""},
		TouchUpdatedAt: true,
	}).Error
}

func (*ExternalDocumentIngestionDML) MarkSucceeded(ctx context.Context, db *gorm.DB, id int64, analyzedAt time.Time) error {
	return ApplyUpdate(ctx, db.Model(&db_model.ExternalDocumentIngestion{}), UpdateParam{
		Where: []Condition{Eq("id", id)},
		Values: map[string]any{
			"status":      uint8(domain.ExternalDocumentIngestionStatusSucceeded),
			"analyzed_at": analyzedAt,
			"last_error":  "",
		},
		TouchUpdatedAt: true,
	}).Error
}

func (*ExternalDocumentIngestionDML) MarkFailed(ctx context.Context, db *gorm.DB, id int64, message string) error {
	return ApplyUpdate(ctx, db.Model(&db_model.ExternalDocumentIngestion{}), UpdateParam{
		Where: []Condition{Eq("id", id)},
		Values: map[string]any{
			"status":     uint8(domain.ExternalDocumentIngestionStatusFailed),
			"last_error": message,
		},
		TouchUpdatedAt: true,
	}).Error
}
