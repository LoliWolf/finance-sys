package dal

import (
	"context"
	"errors"
	"time"

	"finance-sys/internal/domain/db_model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var StockDailyQuotes = &StockDailyQuoteDML{}

type StockDailyQuoteDML struct{}

func (*StockDailyQuoteDML) UpsertBatch(ctx context.Context, db *gorm.DB, models []db_model.StockDailyQuote) error {
	if len(models) == 0 {
		return nil
	}
	// GORM backfills IDs even if a later batch rolls back. Never reuse those IDs
	// for an upsert: MySQL also matches conflicts on the primary key.
	models = append([]db_model.StockDailyQuote(nil), models...)
	const batchSize = 300
	return db.WithContext(ctx).Omit("id").Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ts_code"}, {Name: "trade_date"}, {Name: "source"}},
		DoUpdates: clause.Assignments(stockDailyQuoteUpsertAssignments()),
	}).CreateInBatches(models, batchSize).Error
}

func stockDailyQuoteUpsertAssignments() map[string]any {
	return map[string]any{
		"security_master_id": gorm.Expr("VALUES(security_master_id)"),
		"symbol":             gorm.Expr("VALUES(symbol)"),
		"security_name":      gorm.Expr("VALUES(security_name)"),
		"exchange":           gorm.Expr("VALUES(exchange)"),
		"market":             gorm.Expr("VALUES(market)"),
		"asset_type":         gorm.Expr("VALUES(asset_type)"),
		"industry":           gorm.Expr("VALUES(industry)"),
		"sector_type":        gorm.Expr("VALUES(sector_type)"),
		"list_status":        gorm.Expr("VALUES(list_status)"),
		"open_price":         gorm.Expr("VALUES(open_price)"),
		"high_price":         gorm.Expr("VALUES(high_price)"),
		"low_price":          gorm.Expr("VALUES(low_price)"),
		"close_price":        gorm.Expr("VALUES(close_price)"),
		"pre_close_price":    gorm.Expr("VALUES(pre_close_price)"),
		"change_amount":      gorm.Expr("VALUES(change_amount)"),
		"pct_chg":            gorm.Expr("VALUES(pct_chg)"),
		"volume":             gorm.Expr("VALUES(volume)"),
		"amount":             gorm.Expr("VALUES(amount)"),
		"tushare_content":    gorm.Expr("VALUES(tushare_content)"),
		"config_version":     gorm.Expr("VALUES(config_version)"),
		"updated_at":         gorm.Expr("CURRENT_TIMESTAMP"),
	}
}

func (*StockDailyQuoteDML) QueryByTSCodeRange(ctx context.Context, db *gorm.DB, tsCode string, source string, dateFrom time.Time, dateTo time.Time) ([]db_model.StockDailyQuote, error) {
	var models []db_model.StockDailyQuote
	tx := db.WithContext(ctx).
		Where("ts_code = ?", tsCode).
		Where("source = ?", source).
		Where("trade_date >= ?", dateFrom).
		Order("trade_date ASC")
	if !dateTo.IsZero() {
		tx = tx.Where("trade_date <= ?", dateTo)
	}
	if err := tx.Find(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}

// QuoteDateBounds is the first and last stored session of one code.
type QuoteDateBounds struct {
	TSCode    string    `gorm:"column:ts_code"`
	FirstDate time.Time `gorm:"column:first_date"`
	LastDate  time.Time `gorm:"column:last_date"`
}

// QueryDateBounds returns the stored session range of each code that has
// quotes from the source.
func (*StockDailyQuoteDML) QueryDateBounds(ctx context.Context, db *gorm.DB, tsCodes []string, source string) (map[string]QuoteDateBounds, error) {
	const queryBatchSize = 500
	result := make(map[string]QuoteDateBounds, len(tsCodes))
	for start := 0; start < len(tsCodes); start += queryBatchSize {
		var rows []QuoteDateBounds
		err := db.WithContext(ctx).
			Model(&db_model.StockDailyQuote{}).
			Select("ts_code, MIN(trade_date) AS first_date, MAX(trade_date) AS last_date").
			Where("source = ? AND ts_code IN ?", source, tsCodes[start:min(start+queryBatchSize, len(tsCodes))]).
			Group("ts_code").
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			result[row.TSCode] = row
		}
	}
	return result, nil
}

// DailyChange is one session's close, its ex-rights reference close, its high
// and its turnover: enough to chain returns across corporate actions and to
// tell whether the session reached its up limit.
type DailyChange struct {
	TSCode        string    `gorm:"column:ts_code"`
	TradeDate     time.Time `gorm:"column:trade_date"`
	ClosePrice    float64   `gorm:"column:close_price"`
	PreClosePrice float64   `gorm:"column:pre_close_price"`
	HighPrice     float64   `gorm:"column:high_price"`
	Amount        float64   `gorm:"column:amount"`
}

// QueryDailyChangesByTSCodesRange returns the sessions of many codes in
// trade-date order per code, queried in batches.
func (*StockDailyQuoteDML) QueryDailyChangesByTSCodesRange(ctx context.Context, db *gorm.DB, tsCodes []string, source string, dateFrom time.Time, dateTo time.Time) ([]DailyChange, error) {
	const queryBatchSize = 500
	var result []DailyChange
	for start := 0; start < len(tsCodes); start += queryBatchSize {
		var rows []DailyChange
		err := db.WithContext(ctx).
			Model(&db_model.StockDailyQuote{}).
			Select("ts_code", "trade_date", "close_price", "pre_close_price", "high_price", "amount").
			Where("source = ? AND ts_code IN ? AND trade_date >= ? AND trade_date <= ?", source, tsCodes[start:min(start+queryBatchSize, len(tsCodes))], dateFrom, dateTo).
			Order("ts_code ASC, trade_date ASC").
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		result = append(result, rows...)
	}
	return result, nil
}

// QueryPriceBarsByTSCodeRange returns only the daily OHLC and ex-rights
// reference close in trade-date order. Evaluation loads whole histories, so it
// must not carry the raw Tushare payload of every row.
func (*StockDailyQuoteDML) QueryPriceBarsByTSCodeRange(ctx context.Context, db *gorm.DB, tsCode string, source string, dateFrom time.Time, dateTo time.Time) ([]db_model.StockDailyQuote, error) {
	var models []db_model.StockDailyQuote
	tx := db.WithContext(ctx).
		Select("ts_code", "trade_date", "open_price", "high_price", "low_price", "close_price", "pre_close_price").
		Where("ts_code = ?", tsCode).
		Where("source = ?", source).
		Where("trade_date >= ?", dateFrom).
		Order("trade_date ASC")
	if !dateTo.IsZero() {
		tx = tx.Where("trade_date <= ?", dateTo)
	}
	if err := tx.Find(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}

func (*StockDailyQuoteDML) QueryTradingDates(ctx context.Context, db *gorm.DB, source string, dateFrom time.Time, dateTo time.Time) ([]time.Time, error) {
	var dates []time.Time
	tx := db.WithContext(ctx).
		Model(&db_model.StockDailyQuote{}).
		Distinct("trade_date").
		Where("source = ?", source).
		Where("trade_date >= ?", dateFrom).
		Order("trade_date ASC")
	if !dateTo.IsZero() {
		tx = tx.Where("trade_date <= ?", dateTo)
	}
	if err := tx.Pluck("trade_date", &dates).Error; err != nil {
		return nil, err
	}
	return dates, nil
}

// QueryPriceBarsByTSCodesRange is QueryPriceBarsByTSCodeRange for many codes,
// in trade-date order per code, queried in batches.
func (*StockDailyQuoteDML) QueryPriceBarsByTSCodesRange(ctx context.Context, db *gorm.DB, tsCodes []string, source string, dateFrom time.Time, dateTo time.Time) ([]db_model.StockDailyQuote, error) {
	const queryBatchSize = 500
	models := make([]db_model.StockDailyQuote, 0, len(tsCodes))
	for start := 0; start < len(tsCodes); start += queryBatchSize {
		end := min(start+queryBatchSize, len(tsCodes))
		var batch []db_model.StockDailyQuote
		err := db.WithContext(ctx).
			Select("ts_code", "trade_date", "open_price", "high_price", "low_price", "close_price", "pre_close_price").
			Where("ts_code IN ?", tsCodes[start:end]).
			Where("source = ?", source).
			Where("trade_date >= ? AND trade_date <= ?", dateFrom, dateTo).
			Order("ts_code ASC, trade_date ASC").
			Find(&batch).Error
		if err != nil {
			return nil, err
		}
		models = append(models, batch...)
	}
	return models, nil
}

// QueryAmountsOnDate returns each code's turnover (amount) on one session;
// codes without a quote that day are absent.
func (*StockDailyQuoteDML) QueryAmountsOnDate(ctx context.Context, db *gorm.DB, tsCodes []string, source string, tradeDate time.Time) (map[string]float64, error) {
	amounts := make(map[string]float64, len(tsCodes))
	const queryBatchSize = 500
	for start := 0; start < len(tsCodes); start += queryBatchSize {
		end := min(start+queryBatchSize, len(tsCodes))
		var rows []struct {
			TSCode string
			Amount float64
		}
		err := db.WithContext(ctx).
			Model(&db_model.StockDailyQuote{}).
			Select("ts_code", "amount").
			Where("ts_code IN ?", tsCodes[start:end]).
			Where("source = ? AND trade_date = ?", source, tradeDate).
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			amounts[row.TSCode] = row.Amount
		}
	}
	return amounts, nil
}

func (*StockDailyQuoteDML) QueryLatestTradeDate(ctx context.Context, db *gorm.DB, source string) (time.Time, error) {
	var result struct {
		TradeDate *time.Time
	}
	err := db.WithContext(ctx).
		Model(&db_model.StockDailyQuote{}).
		Select("trade_date").
		Where("source = ?", source).
		Order("trade_date DESC").
		Limit(1).
		Scan(&result).Error
	if err != nil {
		return time.Time{}, err
	}
	if result.TradeDate == nil {
		return time.Time{}, ErrNotFound
	}
	return *result.TradeDate, nil
}

func (*StockDailyQuoteDML) QueryLatestBySymbolAt(ctx context.Context, db *gorm.DB, symbol string, asOf time.Time) (*db_model.StockDailyQuote, error) {
	var model db_model.StockDailyQuote
	err := db.WithContext(ctx).
		Where("symbol = ?", symbol).
		Where("trade_date <= ?", asOf).
		Order("trade_date DESC, id DESC").
		First(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &model, nil
}

func (*StockDailyQuoteDML) QueryLatestByTSCodesAt(ctx context.Context, db *gorm.DB, tsCodes []string, source string, asOf time.Time) ([]db_model.StockDailyQuote, error) {
	if len(tsCodes) == 0 {
		return []db_model.StockDailyQuote{}, nil
	}
	latestDates := db.WithContext(ctx).
		Model(&db_model.StockDailyQuote{}).
		Select("ts_code, MAX(trade_date) AS trade_date").
		Where("ts_code IN ?", tsCodes).
		Where("source = ?", source).
		Where("trade_date <= ?", asOf).
		Group("ts_code")
	var models []db_model.StockDailyQuote
	err := db.WithContext(ctx).
		Table("stock_daily_quotes AS q").
		Select("q.*").
		Joins("JOIN (?) AS latest ON latest.ts_code = q.ts_code AND latest.trade_date = q.trade_date", latestDates).
		Where("q.source = ?", source).
		Order("q.ts_code ASC").
		Scan(&models).Error
	return models, err
}
