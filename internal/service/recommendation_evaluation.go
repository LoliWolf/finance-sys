package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/evaluation"

	"gorm.io/gorm"
)

const (
	RecommendationEvaluationRunTypeManual    = "MANUAL"
	RecommendationEvaluationRunTypeScheduled = "SCHEDULED"

	RecommendationEvaluationRunStatusQueued        = "QUEUED"
	RecommendationEvaluationRunStatusRunning       = "RUNNING"
	RecommendationEvaluationRunStatusSucceeded     = "SUCCEEDED"
	RecommendationEvaluationRunStatusPartialFailed = "PARTIAL_FAILED"
	RecommendationEvaluationRunStatusFailed        = "FAILED"
)

type RecommendationEvaluationService struct {
	db      *gorm.DB
	runtime *config.Runtime
	logger  *slog.Logger
}

type RecommendationEvaluationRequest struct {
	DateFrom          string   `json:"date_from"`
	DateTo            string   `json:"date_to"`
	DocumentIDs       []int64  `json:"document_ids"`
	BloggerIDs        []int64  `json:"blogger_ids"`
	Symbols           []string `json:"symbols"`
	EventIDs          []int64  `json:"event_ids"`
	Windows           []int    `json:"windows"`
	ForceRebuild      bool     `json:"force_rebuild"`
	OnlyActive        *bool    `json:"only_active,omitempty"`
	ExcludeSuperseded bool     `json:"exclude_superseded,omitempty"`
	// OnlyUnfinished selects events that still lack a READY metric of the
	// current calc version for one of the windows, whatever their date.
	OnlyUnfinished bool `json:"only_unfinished,omitempty"`
}

type RecommendationEvaluationRunParams struct {
	DateFrom          string   `json:"date_from,omitempty"`
	DateTo            string   `json:"date_to,omitempty"`
	DocumentIDs       []int64  `json:"document_ids,omitempty"`
	BloggerIDs        []int64  `json:"blogger_ids,omitempty"`
	Symbols           []string `json:"symbols,omitempty"`
	EventIDs          []int64  `json:"event_ids,omitempty"`
	Windows           []int    `json:"windows"`
	ForceRebuild      bool     `json:"force_rebuild"`
	OnlyActive        bool     `json:"only_active"`
	ExcludeSuperseded bool     `json:"exclude_superseded,omitempty"`
	OnlyUnfinished    bool     `json:"only_unfinished,omitempty"`
}

type RecommendationEvaluationRunResponse struct {
	RunID   int64  `json:"run_id"`
	Status  string `json:"status"`
	RunType string `json:"run_type"`
	Message string `json:"message"`
}

type RecommendationEvaluationRunQuery struct {
	Status string
	Limit  int
}

type RecommendationEvaluationRunView struct {
	ID                  int64                             `json:"id"`
	RunType             string                            `json:"run_type"`
	Status              string                            `json:"status"`
	RequestParams       RecommendationEvaluationRunParams `json:"request_params"`
	TargetEventCount    int32                             `json:"target_event_count"`
	EvaluatedEventCount int32                             `json:"evaluated_event_count"`
	WindowMetricCount   int32                             `json:"window_metric_count"`
	PendingCount        int32                             `json:"pending_count"`
	IncompleteCount     int32                             `json:"incomplete_count"`
	FailedCount         int32                             `json:"failed_count"`
	WorkerID            string                            `json:"worker_id"`
	QueuedAt            time.Time                         `json:"queued_at"`
	StartedAt           *time.Time                        `json:"started_at"`
	FinishedAt          *time.Time                        `json:"finished_at"`
	ErrorCode           string                            `json:"error_code"`
	ErrorMessage        string                            `json:"error_message"`
	ConfigVersion       int64                             `json:"config_version"`
	CreatedAt           time.Time                         `json:"created_at"`
	UpdatedAt           time.Time                         `json:"updated_at"`
}

type evaluationProgress struct {
	targetEvents    int
	evaluatedEvents int
	windowMetrics   int
	pending         int
	incomplete      int
	failed          int
}

func NewRecommendationEvaluationService(db *gorm.DB, runtime *config.Runtime, logger *slog.Logger) *RecommendationEvaluationService {
	return &RecommendationEvaluationService{db: db, runtime: runtime, logger: logger}
}

func (s *RecommendationEvaluationService) CreateRun(ctx context.Context, request RecommendationEvaluationRequest) (*RecommendationEvaluationRunResponse, error) {
	return s.createRun(ctx, RecommendationEvaluationRunTypeManual, request)
}

func (s *RecommendationEvaluationService) CreateScheduledRun(ctx context.Context, request RecommendationEvaluationRequest) (*RecommendationEvaluationRunResponse, error) {
	return s.createRun(ctx, RecommendationEvaluationRunTypeScheduled, request)
}

func (s *RecommendationEvaluationService) createRun(ctx context.Context, runType string, request RecommendationEvaluationRequest) (*RecommendationEvaluationRunResponse, error) {
	performanceConfig, configVersion, err := s.currentPerformanceConfig()
	if err != nil {
		return nil, err
	}
	params, err := normalizeRecommendationEvaluationRequest(request, performanceConfig)
	if err != nil {
		return nil, err
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	model := &db_model.RecommendationEvaluationRun{
		RunType:           runType,
		Status:            RecommendationEvaluationRunStatusQueued,
		RequestParamsJSON: rawParams,
		QueuedAt:          time.Now().UTC(),
		ConfigVersion:     configVersion,
	}
	if err := dal.RecommendationEvaluationRuns.Create(ctx, s.db, model); err != nil {
		return nil, err
	}
	return &RecommendationEvaluationRunResponse{
		RunID:   model.ID,
		Status:  model.Status,
		RunType: model.RunType,
		Message: "recommendation evaluation task queued",
	}, nil
}

func (s *RecommendationEvaluationService) GetRun(ctx context.Context, id int64) (*RecommendationEvaluationRunView, error) {
	model, err := dal.RecommendationEvaluationRuns.QueryByID(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	return recommendationEvaluationRunView(*model)
}

func (s *RecommendationEvaluationService) ListRuns(ctx context.Context, query RecommendationEvaluationRunQuery) ([]RecommendationEvaluationRunView, error) {
	limit := query.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	param := dal.QueryParam{
		Orders: []dal.OrderParam{dal.OrderBy("created_at", true), dal.OrderBy("id", true)},
		Limit:  limit,
	}
	if status := strings.ToUpper(strings.TrimSpace(query.Status)); status != "" {
		param.Where = append(param.Where, dal.Eq("status", status))
	}
	models, err := dal.RecommendationEvaluationRuns.QueryByParam(ctx, s.db, param)
	if err != nil {
		return nil, err
	}
	views := make([]RecommendationEvaluationRunView, 0, len(models))
	for _, model := range models {
		view, viewErr := recommendationEvaluationRunView(model)
		if viewErr != nil {
			return nil, viewErr
		}
		views = append(views, *view)
	}
	return views, nil
}

func (s *RecommendationEvaluationService) ClaimAndExecuteNext(ctx context.Context, workerID string) (bool, error) {
	performanceConfig, _, err := s.currentPerformanceConfig()
	if err != nil {
		return false, err
	}
	claimTimeout := time.Duration(performanceConfig.AsyncWorker.ClaimTimeoutMS) * time.Millisecond
	run, err := dal.RecommendationEvaluationRuns.ClaimNextQueued(ctx, s.db, workerID, time.Now().UTC(), claimTimeout)
	if errors.Is(err, dal.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.ExecuteRun(ctx, run.ID); err != nil {
		return true, err
	}
	return true, nil
}

func (s *RecommendationEvaluationService) ExecuteRun(ctx context.Context, runID int64) error {
	run, err := dal.RecommendationEvaluationRuns.QueryByID(ctx, s.db, runID)
	if err != nil {
		return err
	}
	var params RecommendationEvaluationRunParams
	if err := json.Unmarshal(run.RequestParamsJSON, &params); err != nil {
		return s.failRun(ctx, runID, "INVALID_REQUEST_PARAMS", err)
	}
	performanceConfig, configVersion, err := s.currentPerformanceConfig()
	if err != nil {
		return s.failRun(ctx, runID, "CONFIG_ERROR", err)
	}
	filter, err := evaluationFilterFromParams(params, performanceConfig)
	if err != nil {
		return s.failRun(ctx, runID, "INVALID_REQUEST_PARAMS", err)
	}
	batchSize := performanceConfig.AsyncWorker.BatchSize
	if batchSize <= 0 {
		batchSize = 500
	}
	events, err := s.loadEvaluationEvents(ctx, filter, batchSize)
	if err != nil {
		return s.failRun(ctx, runID, "EVENT_QUERY_FAILED", err)
	}
	progress := evaluationProgress{targetEvents: len(events)}
	if err := s.persistProgress(ctx, runID, progress); err != nil {
		return s.failRun(ctx, runID, "PROGRESS_UPDATE_FAILED", err)
	}
	if len(events) == 0 {
		return s.finishRun(ctx, runID, progress, RecommendationEvaluationRunStatusSucceeded)
	}

	latestMarketDate, err := dal.StockDailyQuotes.QueryLatestTradeDate(ctx, s.db, performanceConfig.QuoteSource)
	if err != nil {
		return s.failRun(ctx, runID, "QUOTE_QUERY_FAILED", err)
	}
	minRecommendDate := events[0].RecommendDate
	for _, event := range events[1:] {
		if event.RecommendDate.Before(minRecommendDate) {
			minRecommendDate = event.RecommendDate
		}
	}
	tradingDates, err := dal.StockDailyQuotes.QueryTradingDates(ctx, s.db, performanceConfig.QuoteSource, minRecommendDate, latestMarketDate)
	if err != nil {
		return s.failRun(ctx, runID, "TRADING_DATE_QUERY_FAILED", err)
	}
	benchmark, err := s.loadBenchmark(ctx, runID, performanceConfig.BenchmarkTSCode, performanceConfig.QuoteSource, minRecommendDate, latestMarketDate)
	if err != nil {
		return s.failRun(ctx, runID, "BENCHMARK_QUERY_FAILED", err)
	}
	domestic := &evaluationMarket{
		quoteSource:      performanceConfig.QuoteSource,
		latestMarketDate: latestMarketDate,
		tradingDates:     tradingDates,
		benchmark:        benchmark,
		benchmarkTSCode:  performanceConfig.BenchmarkTSCode,
	}
	var hkMarket *evaluationMarket

	securityCache := make(map[string]*db_model.SecurityMaster)
	quoteCache := make(map[string][]evaluation.Quote)
	eventIDs := make([]int64, 0, len(events))
	for _, event := range events {
		eventIDs = append(eventIDs, event.ID)
	}
	existingMetrics, err := dal.RecommendationEventWindowMetrics.QueryByEventIDsAndSource(ctx, s.db, eventIDs, performanceConfig.QuoteSource)
	if err != nil {
		return s.failRun(ctx, runID, "METRIC_QUERY_FAILED", err)
	}
	existingByEvent := make(map[int64]map[int]db_model.RecommendationEventWindowMetric)
	for _, metric := range existingMetrics {
		byWindow := existingByEvent[metric.RecommendationEventID]
		if byWindow == nil {
			byWindow = make(map[int]db_model.RecommendationEventWindowMetric)
			existingByEvent[metric.RecommendationEventID] = byWindow
		}
		byWindow[int(metric.WindowDays)] = metric
	}
	entryRule, err := s.newEvaluationEntryRule(ctx, performanceConfig.EntryPriceRule, events)
	if err != nil {
		return s.failRun(ctx, runID, "PUBLISH_TIME_QUERY_FAILED", err)
	}
	var pendingUpserts []db_model.RecommendationEventWindowMetric
	flush := func() error {
		if len(pendingUpserts) == 0 {
			return nil
		}
		if err := retryIdempotentDBWrite(ctx, 3, s.logger, func() error {
			return dal.RecommendationEventWindowMetrics.UpsertBatch(ctx, s.db, pendingUpserts)
		}); err != nil {
			return err
		}
		pendingUpserts = pendingUpserts[:0]
		return retryIdempotentDBWrite(ctx, 3, s.logger, func() error {
			return s.persistProgress(ctx, runID, progress)
		})
	}

	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return s.failRun(ctx, runID, "CONTEXT_CANCELLED", err)
		}
		security, resolveErr := s.resolveEvaluationSecurity(ctx, event, securityCache)
		if resolveErr != nil {
			return s.failRun(ctx, runID, "SECURITY_QUERY_FAILED", resolveErr)
		}

		existingByWindow := existingByEvent[event.ID]

		market := domestic
		if security != nil && security.AssetType == securityAssetTypeHKStock {
			if hkMarket == nil {
				if hkMarket, err = s.loadHKEvaluationMarket(ctx, runID, minRecommendDate); err != nil {
					return s.failRun(ctx, runID, "HK_MARKET_QUERY_FAILED", err)
				}
			}
			market = hkMarket
		}
		var quotes []evaluation.Quote
		if security != nil && market.unavailable == "" && evaluationSecuritySupported(*security, event.Direction) {
			quotes, err = s.quotesForSecurity(ctx, security.TSCode, market.quoteSource, minRecommendDate, market.latestMarketDate, quoteCache)
			if err != nil {
				return s.failRun(ctx, runID, "QUOTE_QUERY_FAILED", err)
			}
		}

		for _, window := range params.Windows {
			if existing, ok := existingByWindow[window]; ok && !params.ForceRebuild && existing.Status == string(evaluation.StatusReady) && existing.CalcVersion == performanceConfig.CalcVersion {
				progress.windowMetrics++
				continue
			}
			metric := buildEvaluationMetric(event, security, window, runID, performanceConfig, configVersion, quotes, market, entryRule.onRecommendDate(event, security))
			pendingUpserts = append(pendingUpserts, metric)
			progress.windowMetrics++
			switch evaluation.Status(metric.Status) {
			case evaluation.StatusPending:
				progress.pending++
			case evaluation.StatusIncomplete, evaluation.StatusNoSecurity, evaluation.StatusUnsupported:
				progress.incomplete++
			case evaluation.StatusFailed:
				progress.failed++
			}
		}
		progress.evaluatedEvents++
		if len(pendingUpserts) >= batchSize*len(params.Windows) {
			if err := flush(); err != nil {
				return s.failRun(ctx, runID, "METRIC_UPSERT_FAILED", err)
			}
		}
	}
	if err := flush(); err != nil {
		return s.failRun(ctx, runID, "METRIC_UPSERT_FAILED", err)
	}

	status := RecommendationEvaluationRunStatusSucceeded
	if progress.failed > 0 {
		status = RecommendationEvaluationRunStatusPartialFailed
		if progress.failed == progress.windowMetrics {
			status = RecommendationEvaluationRunStatusFailed
		}
	}
	return s.finishRun(ctx, runID, progress, status)
}

func (s *RecommendationEvaluationService) loadEvaluationEvents(ctx context.Context, filter dal.RecommendationEventEvaluationFilter, batchSize int) ([]db_model.RecommendationEvent, error) {
	filter.Limit = batchSize
	var result []db_model.RecommendationEvent
	for {
		batch, err := dal.RecommendationEvents.QueryForEvaluation(ctx, s.db, filter)
		if err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			break
		}
		result = append(result, batch...)
		filter.AfterID = batch[len(batch)-1].ID
		if len(batch) < batchSize {
			break
		}
	}
	return result, nil
}

func (s *RecommendationEvaluationService) resolveEvaluationSecurity(ctx context.Context, event db_model.RecommendationEvent, cache map[string]*db_model.SecurityMaster) (*db_model.SecurityMaster, error) {
	cacheKey := strings.ToUpper(strings.TrimSpace(event.Symbol)) + "|" + strings.ToUpper(strings.TrimSpace(event.Market)) + "|" + strings.ToUpper(strings.TrimSpace(event.AssetType))
	if cached, ok := cache[cacheKey]; ok {
		return cached, nil
	}

	candidates := evaluationTSCodes(event.Symbol, event.Market)
	for _, tsCode := range candidates {
		security, err := dal.SecurityMasters.QueryByTSCode(ctx, s.db, tsCode)
		if err == nil {
			cache[cacheKey] = security
			return security, nil
		}
		if !errors.Is(err, dal.ErrNotFound) {
			return nil, err
		}
	}

	symbol := strings.TrimSpace(event.Symbol)
	if dot := strings.Index(symbol, "."); dot > 0 {
		symbol = symbol[:dot]
	}
	securities, err := dal.SecurityMasters.QueryBySymbol(ctx, s.db, symbol)
	if err != nil {
		return nil, err
	}
	for index := range securities {
		security := &securities[index]
		if securityMatchesEvent(*security, event) {
			copy := *security
			cache[cacheKey] = &copy
			return &copy, nil
		}
	}
	if len(securities) == 1 {
		copy := securities[0]
		cache[cacheKey] = &copy
		return &copy, nil
	}
	cache[cacheKey] = nil
	return nil, nil
}

func (s *RecommendationEvaluationService) quotesForSecurity(ctx context.Context, tsCode string, source string, dateFrom time.Time, dateTo time.Time, cache map[string][]evaluation.Quote) ([]evaluation.Quote, error) {
	if cached, ok := cache[tsCode]; ok {
		return cached, nil
	}
	models, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, s.db, tsCode, source, dateFrom, dateTo)
	if err != nil {
		return nil, err
	}
	quotes := evaluationQuotes(models)
	cache[tsCode] = quotes
	return quotes, nil
}

// evaluationMarket is what one market's recommendations are priced with: its
// quote source, its own session calendar and its benchmark. A-shares, ETFs and
// boards share the configured source; HK stocks have theirs.
type evaluationMarket struct {
	quoteSource      string
	latestMarketDate time.Time
	tradingDates     []time.Time
	benchmark        *evaluation.Series
	benchmarkTSCode  string
	// unavailable explains why the market is not evaluated at all.
	unavailable string
	// calendarFrom, when calendarPartial, is the first stored session of a
	// calendar synced only around tracked recommendations. Earlier
	// recommendations wait: their windows would otherwise open on whichever
	// session happens to be stored first.
	calendarPartial bool
	calendarFrom    time.Time
}

// loadHKEvaluationMarket prices HK stocks on HK sessions against the HK
// benchmark, whose stored sessions are the HK calendar.
func (s *RecommendationEvaluationService) loadHKEvaluationMarket(ctx context.Context, runID int64, dateFrom time.Time) (*evaluationMarket, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return nil, fmt.Errorf("config runtime unavailable")
	}
	if !cfg.MarketData.Enabled || !cfg.MarketData.HK.Enabled {
		return &evaluationMarket{unavailable: "market_data.hk is disabled"}, nil
	}
	market := &evaluationMarket{
		quoteSource:     strings.ToUpper(strings.TrimSpace(cfg.MarketData.HK.QuoteSource)),
		benchmarkTSCode: strings.ToUpper(strings.TrimSpace(cfg.MarketData.HK.BenchmarkTSCode)),
		calendarPartial: true,
	}
	bounds, err := dal.StockDailyQuotes.QueryDateBounds(ctx, s.db, []string{market.benchmarkTSCode}, market.quoteSource)
	if err != nil {
		return nil, err
	}
	stored, ok := bounds[market.benchmarkTSCode]
	if !ok {
		return market, nil
	}
	market.calendarFrom = dateOnlyUTC(stored.FirstDate)
	latest, err := dal.StockDailyQuotes.QueryLatestTradeDate(ctx, s.db, market.quoteSource)
	if err != nil {
		return nil, err
	}
	market.latestMarketDate = latest
	if market.tradingDates, err = dal.StockDailyQuotes.QueryTradingDates(ctx, s.db, market.quoteSource, dateFrom, latest); err != nil {
		return nil, err
	}
	if market.benchmark, err = s.loadBenchmark(ctx, runID, market.benchmarkTSCode, market.quoteSource, dateFrom, latest); err != nil {
		return nil, err
	}
	return market, nil
}

// loadBenchmark prices a benchmark once per run. A configured benchmark
// without quotes is logged and leaves excess returns unavailable rather than
// failing the evaluation of the recommendations themselves.
func (s *RecommendationEvaluationService) loadBenchmark(ctx context.Context, runID int64, tsCode string, source string, dateFrom time.Time, dateTo time.Time) (*evaluation.Series, error) {
	if tsCode == "" {
		return nil, nil
	}
	models, err := dal.StockDailyQuotes.QueryPriceBarsByTSCodeRange(ctx, s.db, tsCode, source, dateFrom, dateTo)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		if s.logger != nil {
			s.logger.WarnContext(ctx, "benchmark has no quotes; excess returns stay unavailable", "run_id", runID, "benchmark_ts_code", tsCode, "quote_source", source)
		}
		return nil, nil
	}
	return evaluation.NewSeries(evaluationQuotes(models)), nil
}

func evaluationQuotes(models []db_model.StockDailyQuote) []evaluation.Quote {
	quotes := make([]evaluation.Quote, 0, len(models))
	for _, quote := range models {
		quotes = append(quotes, evaluation.Quote{
			TradeDate: quote.TradeDate,
			Open:      quote.OpenPrice,
			High:      quote.HighPrice,
			Low:       quote.LowPrice,
			Close:     quote.ClosePrice,
			PreClose:  quote.PreClosePrice,
		})
	}
	return quotes
}

func (s *RecommendationEvaluationService) persistProgress(ctx context.Context, runID int64, progress evaluationProgress) error {
	return dal.RecommendationEvaluationRuns.UpdateByID(ctx, s.db, runID, map[string]any{
		"target_event_count":    progress.targetEvents,
		"evaluated_event_count": progress.evaluatedEvents,
		"window_metric_count":   progress.windowMetrics,
		"pending_count":         progress.pending,
		"incomplete_count":      progress.incomplete,
		"failed_count":          progress.failed,
	})
}

func (s *RecommendationEvaluationService) finishRun(ctx context.Context, runID int64, progress evaluationProgress, status string) error {
	now := time.Now().UTC()
	return dal.RecommendationEvaluationRuns.UpdateByID(ctx, s.db, runID, map[string]any{
		"status":                status,
		"target_event_count":    progress.targetEvents,
		"evaluated_event_count": progress.evaluatedEvents,
		"window_metric_count":   progress.windowMetrics,
		"pending_count":         progress.pending,
		"incomplete_count":      progress.incomplete,
		"failed_count":          progress.failed,
		"finished_at":           now,
		"error_code":            "",
		"error_message":         "",
	})
}

func (s *RecommendationEvaluationService) failRun(ctx context.Context, runID int64, code string, runErr error) error {
	now := time.Now().UTC()
	_ = dal.RecommendationEvaluationRuns.UpdateByID(context.WithoutCancel(ctx), s.db, runID, map[string]any{
		"status":        RecommendationEvaluationRunStatusFailed,
		"error_code":    code,
		"error_message": runErr.Error(),
		"finished_at":   now,
	})
	return runErr
}

func (s *RecommendationEvaluationService) currentPerformanceConfig() (config.RecommendationPerformanceConfig, int64, error) {
	cfg := s.runtime.Config()
	if cfg == nil {
		return config.RecommendationPerformanceConfig{}, 0, fmt.Errorf("config runtime unavailable")
	}
	if !cfg.Evaluation.Enabled || !cfg.Evaluation.RecommendationPerformance.Enabled {
		return config.RecommendationPerformanceConfig{}, cfg.Meta.ConfigVersion, fmt.Errorf("evaluation.recommendation_performance is disabled")
	}
	return cfg.Evaluation.RecommendationPerformance, cfg.Meta.ConfigVersion, nil
}

func normalizeRecommendationEvaluationRequest(request RecommendationEvaluationRequest, cfg config.RecommendationPerformanceConfig) (RecommendationEvaluationRunParams, error) {
	params := RecommendationEvaluationRunParams{
		DateFrom:          strings.TrimSpace(request.DateFrom),
		DateTo:            strings.TrimSpace(request.DateTo),
		DocumentIDs:       uniquePositiveInt64s(request.DocumentIDs),
		BloggerIDs:        uniquePositiveInt64s(request.BloggerIDs),
		Symbols:           normalizeEvaluationSymbols(request.Symbols),
		EventIDs:          uniquePositiveInt64s(request.EventIDs),
		Windows:           append([]int(nil), request.Windows...),
		ForceRebuild:      request.ForceRebuild,
		OnlyActive:        true,
		ExcludeSuperseded: request.ExcludeSuperseded,
		OnlyUnfinished:    request.OnlyUnfinished,
	}
	if request.OnlyActive != nil {
		params.OnlyActive = *request.OnlyActive
	}
	if params.DateFrom != "" {
		if _, err := time.Parse(time.DateOnly, params.DateFrom); err != nil {
			return params, fmt.Errorf("invalid date_from %q, expected YYYY-MM-DD", params.DateFrom)
		}
	}
	if params.DateTo != "" {
		if _, err := time.Parse(time.DateOnly, params.DateTo); err != nil {
			return params, fmt.Errorf("invalid date_to %q, expected YYYY-MM-DD", params.DateTo)
		}
	}
	if params.DateFrom != "" && params.DateTo != "" && params.DateFrom > params.DateTo {
		return params, fmt.Errorf("date_from must not be after date_to")
	}
	configuredWindows := make(map[int]struct{}, len(cfg.Windows))
	for _, window := range cfg.Windows {
		configuredWindows[window] = struct{}{}
	}
	if len(params.Windows) == 0 {
		params.Windows = append([]int(nil), cfg.Windows...)
	}
	seenWindows := make(map[int]struct{}, len(params.Windows))
	normalizedWindows := make([]int, 0, len(params.Windows))
	for _, window := range params.Windows {
		if _, ok := configuredWindows[window]; !ok {
			return params, fmt.Errorf("window %d is not configured", window)
		}
		if _, duplicated := seenWindows[window]; duplicated {
			continue
		}
		seenWindows[window] = struct{}{}
		normalizedWindows = append(normalizedWindows, window)
	}
	sort.Ints(normalizedWindows)
	params.Windows = normalizedWindows
	return params, nil
}

// evaluationFilterFromParams resolves "unfinished" against the calc version
// and quote source in force when the run executes, the same ones the
// per-window READY skip compares with.
func evaluationFilterFromParams(params RecommendationEvaluationRunParams, cfg config.RecommendationPerformanceConfig) (dal.RecommendationEventEvaluationFilter, error) {
	filter := dal.RecommendationEventEvaluationFilter{
		DocumentIDs:       params.DocumentIDs,
		BloggerIDs:        params.BloggerIDs,
		Symbols:           params.Symbols,
		EventIDs:          params.EventIDs,
		OnlyActive:        params.OnlyActive,
		ExcludeSuperseded: params.ExcludeSuperseded,
	}
	if params.OnlyUnfinished {
		filter.Unfinished = &dal.UnfinishedMetricFilter{Windows: params.Windows, CalcVersion: cfg.CalcVersion, QuoteSource: cfg.QuoteSource}
	}
	if params.DateFrom != "" {
		value, err := time.Parse(time.DateOnly, params.DateFrom)
		if err != nil {
			return filter, err
		}
		filter.DateFrom = &value
	}
	if params.DateTo != "" {
		value, err := time.Parse(time.DateOnly, params.DateTo)
		if err != nil {
			return filter, err
		}
		filter.DateTo = &value
	}
	return filter, nil
}

// buildEvaluationMetric evaluates one window. Every metric carries the
// configured quote source, which the statistics select by, whichever market's
// quotes priced it.
// buildEvaluationMetric prices one window. entryOnRecommendDate says the
// recommendation could still be bought at its recommend date's open.
func buildEvaluationMetric(event db_model.RecommendationEvent, security *db_model.SecurityMaster, window int, runID int64, cfg config.RecommendationPerformanceConfig, configVersion int64, quotes []evaluation.Quote, market *evaluationMarket, entryOnRecommendDate bool) db_model.RecommendationEventWindowMetric {
	now := time.Now().UTC()
	metric := db_model.RecommendationEventWindowMetric{
		RecommendationEventID: event.ID,
		BloggerID:             event.BloggerID,
		Symbol:                event.Symbol,
		AssetType:             event.AssetType,
		Market:                event.Market,
		Direction:             strings.ToUpper(strings.TrimSpace(event.Direction)),
		RecommendDate:         event.RecommendDate,
		WindowDays:            int32(window),
		QuoteSource:           cfg.QuoteSource,
		ExpectedQuoteCount:    int32(window),
		EvaluationRunID:       runID,
		CalcVersion:           cfg.CalcVersion,
		ConfigVersion:         configVersion,
		CalculatedAt:          now,
	}
	if security == nil {
		metric.Status = string(evaluation.StatusNoSecurity)
		metric.ReasonCode = "SECURITY_NOT_FOUND"
		metric.ReasonMessage = "recommendation event could not be associated with security_master"
		return metric
	}
	metric.SecurityMasterID = security.ID
	metric.TSCode = security.TSCode
	metric.Symbol = security.Symbol
	metric.SecurityName = security.Name
	metric.AssetType = security.AssetType
	metric.Market = security.Market
	metric.Industry = security.Industry
	metric.SectorType = security.SectorType
	if !evaluationSecuritySupported(*security, event.Direction) {
		metric.Status = string(evaluation.StatusUnsupported)
		metric.ReasonCode = "UNSUPPORTED_SECURITY"
		metric.ReasonMessage = fmt.Sprintf("asset_type %q or direction %q is unsupported", security.AssetType, event.Direction)
		return metric
	}
	if market.unavailable != "" {
		metric.Status = string(evaluation.StatusUnsupported)
		metric.ReasonCode = "MARKET_UNAVAILABLE"
		metric.ReasonMessage = market.unavailable
		return metric
	}
	if market.calendarPartial && (market.calendarFrom.IsZero() || market.calendarFrom.After(dateOnlyUTC(event.RecommendDate))) {
		metric.Status = string(evaluation.StatusPending)
		metric.ReasonCode = "QUOTES_NOT_SYNCED"
		metric.ReasonMessage = "sessions around the recommendation are not synced yet"
		return metric
	}

	result := evaluation.EvaluateWindow(evaluation.Input{
		RecommendDate:         event.RecommendDate,
		EntryOnRecommendDate:  entryOnRecommendDate,
		Direction:             event.Direction,
		WindowDays:            window,
		Quotes:                quotes,
		MarketTradingDates:    market.tradingDates,
		LatestMarketDate:      market.latestMarketDate,
		WinThresholdRatio:     cfg.WinThresholdRatio,
		MinQuoteCoverageRatio: cfg.MinQuoteCoverageRatio,
		Benchmark:             market.benchmark,
	})
	metric.Status = string(result.Status)
	metric.ReasonCode = result.ReasonCode
	metric.ReasonMessage = result.ReasonMessage
	metric.BaseDate = result.BaseDate
	metric.BaseClosePrice = result.BaseClosePrice
	metric.EntryDate = result.EntryDate
	metric.EntryPrice = result.EntryPrice
	metric.ExitDate = result.ExitDate
	metric.ExitClosePrice = result.ExitClosePrice
	metric.ExpectedQuoteCount = int32(result.ExpectedQuoteCount)
	metric.ActualQuoteCount = int32(result.ActualQuoteCount)
	metric.MissingQuoteCount = int32(result.MissingQuoteCount)
	metric.RawReturnRatio = result.RawReturnRatio
	metric.DirectionReturnRatio = result.DirectionReturnRatio
	metric.MaxFavorableReturnRatio = result.MaxFavorableReturnRatio
	metric.MaxAdverseReturnRatio = result.MaxAdverseReturnRatio
	metric.MaxDrawdownRatio = result.MaxDrawdownRatio
	metric.WinFlag = result.WinFlag
	metric.BestTradeDate = result.BestTradeDate
	metric.WorstTradeDate = result.WorstTradeDate
	metric.AdjustmentFactor = result.AdjustmentFactor
	if market.benchmark != nil && result.Status == evaluation.StatusReady {
		// Recorded even when the benchmark missed a session, so an empty excess
		// return reads as "benchmark incomplete" rather than "not configured".
		metric.BenchmarkTSCode = market.benchmarkTSCode
	}
	metric.BenchmarkReturnRatio = result.BenchmarkReturnRatio
	metric.ExcessReturnRatio = result.ExcessReturnRatio
	return metric
}

func recommendationEvaluationRunView(model db_model.RecommendationEvaluationRun) (*RecommendationEvaluationRunView, error) {
	var params RecommendationEvaluationRunParams
	if err := json.Unmarshal(model.RequestParamsJSON, &params); err != nil {
		return nil, fmt.Errorf("decode evaluation run %d request params: %w", model.ID, err)
	}
	return &RecommendationEvaluationRunView{
		ID:                  model.ID,
		RunType:             model.RunType,
		Status:              model.Status,
		RequestParams:       params,
		TargetEventCount:    model.TargetEventCount,
		EvaluatedEventCount: model.EvaluatedEventCount,
		WindowMetricCount:   model.WindowMetricCount,
		PendingCount:        model.PendingCount,
		IncompleteCount:     model.IncompleteCount,
		FailedCount:         model.FailedCount,
		WorkerID:            model.WorkerID,
		QueuedAt:            model.QueuedAt,
		StartedAt:           model.StartedAt,
		FinishedAt:          model.FinishedAt,
		ErrorCode:           model.ErrorCode,
		ErrorMessage:        model.ErrorMessage,
		ConfigVersion:       model.ConfigVersion,
		CreatedAt:           model.CreatedAt,
		UpdatedAt:           model.UpdatedAt,
	}, nil
}

func evaluationTSCodes(symbol string, market string) []string {
	value := strings.ToUpper(strings.TrimSpace(symbol))
	if value == "" {
		return nil
	}
	if strings.Contains(value, ".") {
		return []string{value}
	}
	var suffixes []string
	switch strings.ToUpper(strings.TrimSpace(market)) {
	case "SH", "SSE", "SHSE":
		suffixes = []string{"SH"}
	case "SZ", "SZSE":
		suffixes = []string{"SZ"}
	case "BJ", "BSE":
		suffixes = []string{"BJ"}
	case "DC":
		suffixes = []string{"DC"}
	case "HK":
		suffixes = []string{"HK"}
	default:
		suffixes = []string{"SH", "SZ", "BJ"}
	}
	result := make([]string, 0, len(suffixes))
	for _, suffix := range suffixes {
		result = append(result, value+"."+suffix)
	}
	return result
}

func securityMatchesEvent(security db_model.SecurityMaster, event db_model.RecommendationEvent) bool {
	market := strings.ToUpper(strings.TrimSpace(event.Market))
	if market != "" {
		suffix := ""
		if dot := strings.LastIndex(security.TSCode, "."); dot >= 0 {
			suffix = strings.ToUpper(security.TSCode[dot+1:])
		}
		if suffix != market && !(market == "SSE" && suffix == "SH") && !(market == "SZSE" && suffix == "SZ") {
			return false
		}
	}
	return evaluationAssetTypesMatch(security.AssetType, event.AssetType)
}

func evaluationSecuritySupported(security db_model.SecurityMaster, direction string) bool {
	direction = strings.ToUpper(strings.TrimSpace(direction))
	return evaluationAssetTypeSupported(security.AssetType) && (direction == "LONG" || direction == "SHORT")
}

func evaluationAssetTypeSupported(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "STOCK", "A_SHARE", "ASHARE", "ETF", "SECTOR", "HK_STOCK":
		return true
	default:
		return false
	}
}

func evaluationAssetTypesMatch(left string, right string) bool {
	left = strings.ToUpper(strings.TrimSpace(left))
	right = strings.ToUpper(strings.TrimSpace(right))
	if isMarketDataStockAssetType(left) && isMarketDataStockAssetType(right) {
		return true
	}
	return left == right && evaluationAssetTypeSupported(left)
}

func normalizeEvaluationSymbols(values []string) []string {
	seen := map[string]struct{}{}
	var result []string
	for _, raw := range values {
		value := strings.ToUpper(strings.TrimSpace(raw))
		if value == "" {
			continue
		}
		candidates := []string{value}
		if !strings.Contains(value, ".") {
			switch {
			case strings.HasPrefix(value, "BK"):
				candidates = append(candidates, value+".DC")
			case securitySymbolRe.MatchString(value) && len(value) == 5:
				candidates = append(candidates, value+".HK")
			default:
				candidates = append(candidates, value+".SH", value+".SZ", value+".BJ")
			}
		}
		for _, candidate := range candidates {
			if _, exists := seen[candidate]; exists {
				continue
			}
			seen[candidate] = struct{}{}
			result = append(result, candidate)
		}
	}
	return result
}

func uniquePositiveInt64s(values []int64) []int64 {
	seen := make(map[int64]struct{}, len(values))
	result := make([]int64, 0, len(values))
	for _, value := range values {
		if value <= 0 {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
