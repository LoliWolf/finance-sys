package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"finance-sys/internal/config"
	"finance-sys/internal/dal"
	"finance-sys/internal/domain"
	"finance-sys/internal/domain/db_model"
	"finance-sys/internal/service"
	"finance-sys/internal/stats"
	tradingservice "finance-sys/internal/trading/service"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"gorm.io/gorm"
)

type ConfigReloader interface {
	Reload(context.Context) error
}

// wireDeskRunEnqueuer queues manual wire desk (Xueqiu, THS) ingestion runs
// (AutomaticScheduler).
type wireDeskRunEnqueuer interface {
	EnqueueManualXueqiuRun(context.Context, service.WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error)
	EnqueueManualTHSRun(context.Context, service.WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error)
	EnqueueManualEastmoneyRun(context.Context, service.WireDeskIngestionRequest) (*db_model.ScheduledTaskRun, error)
}

// notificationRunner previews or queues the ntfy digests (AutomaticScheduler).
type notificationRunner interface {
	PreviewNotification(context.Context, string) (*service.NotificationResult, error)
	EnqueueManualNotificationRun(context.Context, string) (*db_model.ScheduledTaskRun, error)
}

type Server struct {
	wireDeskRuns       wireDeskRunEnqueuer
	notifications      notificationRunner
	operations         operationsService
	signals            signalService
	bloggerReports     bloggerReportService
	bloggerPool        bloggerPoolService
	targetGovernance   targetGovernanceService
	db                 *gorm.DB
	runtime            *config.Runtime
	documents          *service.DocumentService
	documentRetry      failedDocumentRetrier
	documentSupplement documentSupplementer
	security           *service.SecurityService
	marketData         marketDataService
	evaluation         recommendationEvaluationService
	stats              performanceStatsService
	trading            *tradingservice.Service
	reloader           ConfigReloader
	logger             *slog.Logger
	bridgeNonceMu      sync.Mutex
	bridgeNonces       map[string]time.Time
}

type marketDataService interface {
	CreateStockDailySyncRun(context.Context, service.StockDailySyncRequest) (*service.StockDailySyncResponse, error)
	RefreshSecurityMaster(context.Context, service.SecurityMasterRefreshRequest) (*service.SecurityMasterRefreshResponse, error)
	ListSyncRuns(context.Context, service.MarketDataSyncRunQuery) ([]db_model.MarketDataSyncRun, error)
}

type failedDocumentRetrier interface {
	RetryFailedDocument(context.Context, int64, *time.Time) (*service.DocumentRetryResult, error)
}

type documentSupplementer interface {
	SupplementParsedDocument(context.Context, int64, *time.Time) (*service.DocumentSupplementResult, error)
}

type recommendationEvaluationService interface {
	CreateRun(context.Context, service.RecommendationEvaluationRequest) (*service.RecommendationEvaluationRunResponse, error)
	GetRun(context.Context, int64) (*service.RecommendationEvaluationRunView, error)
	ListRuns(context.Context, service.RecommendationEvaluationRunQuery) ([]service.RecommendationEvaluationRunView, error)
}

type performanceStatsService interface {
	BloggerRankings(context.Context, stats.Filter) (*stats.BloggerRankingResponse, error)
	BloggerSummary(context.Context, int64, stats.Filter) (*stats.BloggerSummaryResponse, error)
	BloggerTimeseries(context.Context, int64, stats.Filter) (*stats.BloggerTimeseriesResponse, error)
	RecommendationPerformanceList(context.Context, stats.Filter) (*stats.RecommendationPerformanceList, error)
	RecommendationLedger(context.Context, stats.Filter) (*stats.RecommendationLedgerList, error)
	RecommendationExport(context.Context, stats.Filter) (*stats.RecommendationExportReport, error)
	PageExport(context.Context, stats.PageExportRequest) (*stats.PageExportReport, error)
	RecommendationDetail(context.Context, int64) (*stats.RecommendationDetail, error)
	PriceSeries(context.Context, int64, int, int) (*stats.PriceSeriesResponse, error)
	SecurityRankings(context.Context, stats.Filter) (*stats.SecurityRankingResponse, error)
	SecuritySummary(context.Context, string, stats.Filter) (*stats.SecurityRankingItem, error)
	DocumentReports(context.Context, stats.DocumentReportListFilter) (*stats.DocumentReportList, error)
	DocumentReport(context.Context, int64) (*stats.DocumentReport, error)
	PerformanceMeta(context.Context) (*stats.PerformanceMeta, error)
	RankingPersistence(context.Context, stats.Filter, stats.RankingPersistenceParams) (*stats.RankingPersistenceResponse, error)
}

func NewServer(
	db *gorm.DB,
	runtime *config.Runtime,
	documents *service.DocumentService,
	security *service.SecurityService,
	marketData marketDataService,
	evaluation recommendationEvaluationService,
	performanceStats performanceStatsService,
	trading *tradingservice.Service,
	wireDeskRuns wireDeskRunEnqueuer,
	notifications notificationRunner,
	operations operationsService,
	signals signalService,
	bloggerReports bloggerReportService,
	targetGovernance targetGovernanceService,
	bloggerPool bloggerPoolService,
	reloader ConfigReloader,
	logger *slog.Logger,
) *Server {
	var retry failedDocumentRetrier
	var supplement documentSupplementer
	if documents != nil {
		retry = documents
		supplement = documents
	}
	return &Server{
		db:                 db,
		runtime:            runtime,
		documents:          documents,
		documentRetry:      retry,
		documentSupplement: supplement,
		security:           security,
		marketData:         marketData,
		evaluation:         evaluation,
		stats:              performanceStats,
		trading:            trading,
		wireDeskRuns:       wireDeskRuns,
		notifications:      notifications,
		operations:         operations,
		signals:            signals,
		bloggerReports:     bloggerReports,
		bloggerPool:        bloggerPool,
		targetGovernance:   targetGovernance,
		reloader:           reloader,
		logger:             logger,
		bridgeNonces:       make(map[string]time.Time),
	}
}

func (s *Server) Router() http.Handler {
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(s.requestDeadlineMiddleware)
	router.Use(middleware.Recoverer)
	router.Use(s.requestLogMiddleware)
	router.Use(s.authMiddleware)
	router.Use(s.corsMiddleware)

	cfg := s.runtime.Config()
	apiPrefix := "/api/v1"
	if cfg != nil && cfg.Service.HTTP.APIPrefix != "" {
		apiPrefix = cfg.Service.HTTP.APIPrefix
	}

	router.Get("/healthz", s.handleHealth)
	router.Post("/internal/v1/trading/bridge-events", s.handleTradingBridgeEvent)
	router.Route(apiPrefix, func(r chi.Router) {
		r.Get("/documents", s.handleListDocuments)
		r.Post("/documents/upload", s.handleUploadDocument)
		r.Post("/documents/evaluation-runs", s.handleCreateDocumentEvaluationRun)
		r.Post("/documents/{id}/analyze", s.handleAnalyzeDocument)
		r.Post("/documents/{id}/retry-analysis", s.handleRetryDocumentAnalysis)
		r.Post("/documents/{id}/supplement-analysis", s.handleSupplementDocumentAnalysis)
		r.Post("/admin/documents/{id}/untrackable-targets/{targetID}/recover", s.handleRecoverUntrackableTarget)
		r.Get("/documents/{id}/report", s.handleGetDocumentReport)
		r.Get("/documents/{id}/plans", s.handleListDocumentPlans)
		r.Get("/documents/{id}/recommendations", s.handleListDocumentRecommendations)
		r.Get("/documents/{id}/resolution-runs", s.handleListDocumentResolutionRuns)
		r.Get("/documents/{id}/untrackable-targets", s.handleListDocumentUntrackableTargets)
		r.Get("/resolution-runs/{id}", s.handleGetResolutionRun)
		r.Get("/plans", s.handleListPlans)
		r.Get("/recommendations", s.handleListRecommendations)
		r.Get("/recommendations/{id}", s.handleGetRecommendation)
		r.Get("/recommendations/{id}/performance", s.handleGetRecommendationPerformance)
		r.Get("/recommendations/{id}/price-series", s.handleGetRecommendationPriceSeries)
		r.Get("/recommendation-performance", s.handleListRecommendationPerformance)
		r.Get("/recommendation-performance/report", s.handleRecommendationExport)
		r.Get("/page-reports/{kind}", s.handlePageExport)
		r.Get("/document-reports", s.handleListDocumentReports)
		r.Get("/bloggers/rankings", s.handleBloggerRankings)
		r.Get("/bloggers/ranking-persistence", s.handleRankingPersistence)
		r.Get("/signals/today", s.handleSignalsToday)
		r.Get("/signals/backtest", s.handleSignalBacktest)
		r.Get("/signals/features", s.handleSignalFeatures)
		r.Get("/signals/candidates", s.handleSignalCandidates)
		r.Get("/sentiment", s.handleSentiment)
		r.Get("/sentiment/crowding", s.handleSentimentCrowding)
		r.Get("/admin/blogger-report", s.handleBloggerReport)
		r.Post("/admin/blogger-report/blacklist", s.handleBloggerBlacklist)
		r.Get("/admin/blogger-pool", s.handleBloggerPool)
		r.Get("/admin/blogger-pool/accounts/{id}", s.handleBloggerPoolAccount)
		r.Post("/admin/blogger-pool/sync", s.handleBloggerPoolSync)
		r.Post("/admin/blogger-pool/candidates", s.handleBloggerPoolCandidates)
		r.Post("/admin/blogger-pool/actions", s.handleBloggerPoolActions)
		r.Post("/admin/blogger-pool/runs/{kind}", s.handleBloggerPoolRun)
		r.Get("/admin/target-governance", s.handleTargetGovernance)
		r.Get("/admin/target-governance/securities", s.handleTargetGovernanceSearch)
		r.Post("/admin/target-governance/decisions", s.handleTargetGovernanceDecisions)
		r.Get("/performance/meta", s.handlePerformanceMeta)
		r.Get("/bloggers/{id}/performance/summary", s.handleBloggerPerformanceSummary)
		r.Get("/bloggers/{id}/performance/timeseries", s.handleBloggerPerformanceTimeseries)
		r.Get("/bloggers/{id}/recommendations/performance", s.handleBloggerRecommendationPerformance)
		r.Get("/securities/rankings", s.handleSecurityRankings)
		r.Get("/securities/{tsCode}/performance/summary", s.handleSecurityPerformanceSummary)
		r.Get("/securities/{tsCode}/recommendations/performance", s.handleSecurityRecommendationPerformance)
		r.Get("/admin/security/lookup", s.handleLookupSecurity)
		r.Post("/admin/market/stock-daily/sync", s.handleCreateStockDailySyncRun)
		r.Post("/admin/market/security-master/refresh", s.handleRefreshSecurityMaster)
		r.Post("/admin/market/hk-daily/sync", s.handleEnqueueHKDailySync)
		r.Get("/admin/market/sync-runs", s.handleListMarketDataSyncRuns)
		r.Post("/admin/evaluations/recommendations/runs", s.handleCreateRecommendationEvaluationRun)
		r.Get("/admin/evaluations/recommendations/runs", s.handleListRecommendationEvaluationRuns)
		r.Get("/admin/evaluations/recommendations/runs/{id}", s.handleGetRecommendationEvaluationRun)
		r.Post("/internal/security/resolve", s.handleResolveSecurity)
		r.Post("/internal/security/verify", s.handleVerifySecurity)
		r.Post("/admin/config/reload", s.handleReloadConfig)
		r.Post("/admin/external-documents/xueqiu/runs", s.handleEnqueueXueqiuRun)
		r.Post("/admin/external-documents/ths/runs", s.handleEnqueueTHSRun)
		r.Post("/admin/external-documents/eastmoney/runs", s.handleEnqueueEastmoneyRun)
		r.Post("/admin/notifications/{kind}/runs", s.handleNotificationRun)
		r.Get("/admin/scheduled-task-runs/{id}", s.handleGetScheduledTaskRun)
		r.Get("/admin/operations/overview", s.handleOperationsOverview)
		r.Post("/admin/operations/runs/{id}/rerun", s.handleRerunScheduledTask)
		r.Post("/trading/agent-runs", s.handleCreateTradingAgentRun)
		r.Get("/trading/agent-runs/{id}", s.handleGetTradingAgentRun)
		r.Get("/trading/agent-runs/{id}/skill-decisions", s.handleListTradingSkillDecisions)
		r.Get("/trading/intents", s.handleListTradingIntents)
		r.Get("/trading/orders", s.handleListTradingOrders)
		r.Get("/trading/position-cycles", s.handleListTradingPositionCycles)
		r.Get("/trading/daily-sessions", s.handleListTradingDailySessions)
		r.Post("/trading/preflight", s.handleTradingPreflight)
		r.Post("/trading/orders/{clientOrderID}/cancel", s.handleCancelTradingOrder)
		r.Get("/trading/account", s.handleGetTradingAccount)
		r.Get("/trading/positions", s.handleGetTradingPositions)
		r.Get("/trading/dashboard", s.handleGetTradingDashboard)
		r.Get("/trading/dashboard/report", s.handleTradingReport)
		r.Post("/trading/dashboard/refresh", s.handleRefreshTradingDashboard)
		r.Post("/trading/reconciliation-runs", s.handleCreateTradingReconciliationRun)
		r.Get("/trading/reconciliation-runs/{id}", s.handleGetTradingReconciliation)
		r.Post("/trading/kill-switch", s.handleSetTradingKillSwitch)
		r.Get("/internal/trading-tools/recommendation-candidates", s.handleTradingToolRecommendationCandidates)
		r.Get("/internal/trading-tools/blogger-performance/{bloggerID}", s.handleTradingToolBloggerPerformance)
		r.Get("/internal/trading-tools/market-snapshot", s.handleTradingToolMarketSnapshot)
		r.Get("/internal/trading-tools/daily-history", s.handleTradingToolDailyHistory)
		r.Get("/internal/trading-tools/portfolio", s.handleTradingToolPortfolio)
		r.Get("/internal/trading-tools/risk-budget", s.handleTradingToolRiskBudget)
	})
	frontend := newFrontendHandler()
	router.Get("/", frontend.ServeHTTP)
	router.Get("/*", frontend.ServeHTTP)
	return router
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.logRequest(r, slog.LevelDebug, "handle health")
	err := dal.Ping(r.Context(), s.db)
	status := http.StatusOK
	payload := map[string]any{"status": "ok"}
	if err != nil {
		status = http.StatusServiceUnavailable
		payload = map[string]any{"status": "degraded", "error": err.Error()}
	}
	writeJSON(w, status, payload)
}

func (s *Server) handleListDocuments(w http.ResponseWriter, r *http.Request) {
	s.logRequest(r, slog.LevelInfo, "handle list documents start")
	items, err := s.documents.ListDocuments(r.Context(), 100)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle list documents failed", "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list documents success", "count", len(items))
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleUploadDocument(w http.ResponseWriter, r *http.Request) {
	s.logRequest(r, slog.LevelInfo, "handle upload document start")
	cfg := s.runtime.Config()
	if cfg == nil {
		s.logRequest(r, slog.LevelError, "handle upload document missing config")
		writeError(w, http.StatusInternalServerError, errors.New("config runtime unavailable"))
		return
	}
	if !cfg.Document.APIUploadEnabled {
		s.logRequest(r, slog.LevelWarn, "handle upload document forbidden")
		writeError(w, http.StatusForbidden, errors.New("api upload disabled"))
		return
	}

	limit := int64(cfg.Document.MaxFileSizeMB) * 1024 * 1024
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := r.ParseMultipartForm(limit); err != nil {
		s.logRequest(r, slog.LevelWarn, "handle upload document parse multipart failed", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle upload document missing file", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defer file.Close()

	content, err := io.ReadAll(file)
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle upload document read file failed", "error", err.Error(), "file_name", header.Filename)
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle upload document file loaded", "file_name", header.Filename, "size_bytes", len(content))
	tradeDate, hasTradeDate, err := parseOptionalTradeDate(r.FormValue("trade_date"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle upload document invalid trade_date", "file_name", header.Filename, "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}

	document, duplicate, err := s.documents.IngestDocument(r.Context(), domain.DocumentIngestRequest{
		Author:      r.FormValue("author"),
		Institution: r.FormValue("institution"),
		Title:       r.FormValue("title"),
		FileName:    header.Filename,
		Content:     content,
		PDFUseOCR:   parseBoolForm(r.FormValue("pdf_use_ocr")),
	})
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle upload document ingest failed", "file_name", header.Filename, "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle upload document ingest success", "document_id", document.ID, "duplicate", duplicate, "file_name", header.Filename)

	response := map[string]any{
		"duplicate": duplicate,
		"document":  document,
	}
	forceAnalyze := parseBoolForm(r.FormValue("force_analyze"))
	shouldAutoAnalyze := cfg.Document.AutoAnalyzeUpload && (!duplicate || forceAnalyze || document.Status == domain.DocumentStatusFailed || document.Status == domain.DocumentStatusInvalid)
	if shouldAutoAnalyze {
		reason := "new_document"
		if duplicate && forceAnalyze {
			reason = "duplicate_forced_retry"
		} else if duplicate {
			reason = "duplicate_retry"
		}
		logAttrs := []any{"document_id", document.ID, "reason", reason, "document_status", document.Status}
		if hasTradeDate {
			logAttrs = append(logAttrs, "trade_date", tradeDate.Format(time.DateOnly))
			response["analysis_trade_date"] = tradeDate.Format(time.DateOnly)
		}
		s.logRequest(r, slog.LevelInfo, "handle upload document auto analyze start", logAttrs...)
		var plans []domain.CandidatePlan
		if hasTradeDate {
			plans, err = s.documents.AnalyzeDocumentForTradeDate(r.Context(), document.ID, tradeDate)
		} else {
			plans, err = s.documents.AnalyzeDocument(r.Context(), document.ID)
		}
		if err != nil {
			s.logRequest(r, slog.LevelError, "handle upload document auto analyze failed", "document_id", document.ID, "reason", reason, "error", err.Error())
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if refreshed, reloadErr := s.documents.GetDocumentByID(r.Context(), document.ID); reloadErr == nil {
			document = refreshed
			response["document"] = document
		}
		s.logRequest(r, slog.LevelInfo, "handle upload document auto analyze success", "document_id", document.ID, "reason", reason, "plan_count", len(plans))
		response["plans"] = plans
	}
	if duplicate && !shouldAutoAnalyze {
		if plans, err := s.documents.ListPlansByDocumentID(r.Context(), document.ID); err == nil {
			s.logRequest(r, slog.LevelInfo, "handle upload document duplicate reused plans", "document_id", document.ID, "plan_count", len(plans))
			response["plans"] = plans
		}
	}

	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	writeJSON(w, status, response)
}

func (s *Server) handleAnalyzeDocument(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle analyze document invalid id", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	tradeDate, hasTradeDate, err := parseOptionalTradeDate(r.URL.Query().Get("trade_date"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle analyze document invalid trade_date", "document_id", id, "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	logAttrs := []any{"document_id", id}
	if hasTradeDate {
		logAttrs = append(logAttrs, "trade_date", tradeDate.Format(time.DateOnly))
	}
	s.logRequest(r, slog.LevelInfo, "handle analyze document start", logAttrs...)
	var plans []domain.CandidatePlan
	if r.URL.Query().Get("reuse_parsed_text") == "true" {
		if !hasTradeDate {
			writeError(w, http.StatusBadRequest, service.ErrDocumentRetryDateRequired)
			return
		}
		plans, err = s.documents.ReanalyzeParsedDocumentForTradeDate(r.Context(), id, tradeDate)
	} else if hasTradeDate {
		plans, err = s.documents.AnalyzeDocumentForTradeDate(r.Context(), id, tradeDate)
	} else {
		plans, err = s.documents.AnalyzeDocument(r.Context(), id)
	}
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle analyze document failed", "document_id", id, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle analyze document success", "document_id", id, "plan_count", len(plans))
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "planned",
		"plans":  plans,
	})
}

func (s *Server) handleListDocumentPlans(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle list document plans invalid id", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document plans start", "document_id", id)
	items, err := s.documents.ListPlansByDocumentID(r.Context(), id)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle list document plans failed", "document_id", id, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document plans success", "document_id", id, "count", len(items))
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleListDocumentResolutionRuns(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle list document resolution runs invalid id", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document resolution runs start", "document_id", id)
	items, err := s.documents.ListResolutionRunsByDocumentID(r.Context(), id)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle list document resolution runs failed", "document_id", id, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document resolution runs success", "document_id", id, "count", len(items))
	writeJSON(w, http.StatusOK, map[string]any{
		"document_id": id,
		"items":       items,
	})
}

func (s *Server) handleGetResolutionRun(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle get resolution run invalid id", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle get resolution run start", "resolution_run_id", id)
	item, err := s.documents.GetResolutionRunByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, dal.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		s.logRequest(r, slog.LevelError, "handle get resolution run failed", "resolution_run_id", id, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle get resolution run success", "resolution_run_id", id)
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListDocumentUntrackableTargets(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(chi.URLParam(r, "id"))
	if err != nil {
		s.logRequest(r, slog.LevelWarn, "handle list document untrackable targets invalid id", "error", err.Error())
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document untrackable targets start", "document_id", id)
	items, err := s.documents.ListActiveUntrackableTargetsByDocumentID(r.Context(), id)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle list document untrackable targets failed", "document_id", id, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list document untrackable targets success", "document_id", id, "count", len(items))
	writeJSON(w, http.StatusOK, map[string]any{
		"document_id": id,
		"items":       items,
	})
}

func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	s.logRequest(r, slog.LevelInfo, "handle list plans start")
	items, err := s.documents.ListPlans(r.Context(), 100)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle list plans failed", "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle list plans success", "count", len(items))
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleReloadConfig(w http.ResponseWriter, r *http.Request) {
	if s.reloader == nil {
		s.logRequest(r, slog.LevelWarn, "handle reload config not enabled")
		writeError(w, http.StatusNotImplemented, errors.New("config reload not enabled"))
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle reload config start")
	if err := s.reloader.Reload(r.Context()); err != nil {
		s.logRequest(r, slog.LevelError, "handle reload config failed", "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle reload config success")
	writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
}

func (s *Server) handleLookupSecurity(w http.ResponseWriter, r *http.Request) {
	if s.security == nil {
		s.logRequest(r, slog.LevelWarn, "handle lookup security not enabled")
		writeError(w, http.StatusNotImplemented, errors.New("security service not enabled"))
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("query"))
	if query == "" {
		s.logRequest(r, slog.LevelWarn, "handle lookup security missing query")
		writeError(w, http.StatusBadRequest, errors.New("query is required"))
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle lookup security start", "query", query)
	result, err := s.security.Lookup(r.Context(), query)
	if err != nil {
		s.logRequest(r, slog.LevelError, "handle lookup security failed", "query", query, "error", err.Error())
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if result.Empty() {
		s.logRequest(r, slog.LevelInfo, "handle lookup security not found", "query", query)
		writeError(w, http.StatusNotFound, fmt.Errorf("security not found for query %q", query))
		return
	}
	s.logRequest(r, slog.LevelInfo, "handle lookup security success", "query", query, "direct_count", len(result.DirectMatches), "alias_count", len(result.AliasMatches))
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.runtime.Config()
		apiPrefix := "/api/v1"
		if cfg != nil && cfg.Service.HTTP.APIPrefix != "" {
			apiPrefix = cfg.Service.HTTP.APIPrefix
		}
		if r.URL.Path == "/internal/v1/trading/bridge-events" || strings.HasPrefix(r.URL.Path, strings.TrimRight(apiPrefix, "/")+"/internal/trading-tools") {
			next.ServeHTTP(w, r)
			return
		}
		if cfg == nil || !cfg.Security.Auth.Enabled {
			next.ServeHTTP(w, r)
			return
		}
		token := r.Header.Get(cfg.Security.Auth.HeaderName)
		for _, candidate := range cfg.Security.Auth.StaticTokens {
			expected := cfg.Security.Auth.TokenPrefix + candidate
			if token == expected {
				next.ServeHTTP(w, r)
				return
			}
		}
		s.logRequest(r, slog.LevelWarn, "auth middleware rejected request")
		writeError(w, http.StatusUnauthorized, errors.New("unauthorized"))
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.runtime.Config()
		if cfg != nil && cfg.Service.HTTP.CORS.Enabled {
			origin := r.Header.Get("Origin")
			for _, allowed := range cfg.Service.HTTP.CORS.AllowOrigins {
				if allowed == origin || allowed == "*" {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
					break
				}
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (s *Server) requestLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		s.logRequest(r, slog.LevelInfo, "http request start")
		next.ServeHTTP(recorder, r)
		s.logRequest(r, slog.LevelInfo, "http request completed", "status", recorder.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) logRequest(r *http.Request, level slog.Level, msg string, args ...any) {
	if s.logger == nil {
		return
	}
	base := []any{
		"method", r.Method,
		"path", r.URL.Path,
		"query", r.URL.RawQuery,
		"request_id", middleware.GetReqID(r.Context()),
	}
	s.logger.Log(r.Context(), level, msg, append(base, args...)...)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func parseID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid id %q", raw)
	}
	return id, nil
}

func parseOptionalTradeDate(raw string) (time.Time, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false, nil
	}
	value, err := time.Parse(time.DateOnly, raw)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("invalid trade_date %q, expected YYYY-MM-DD", raw)
	}
	return value, true, nil
}

func parseBoolForm(raw string) bool {
	switch raw {
	case "1", "true", "TRUE", "on", "yes", "YES":
		return true
	default:
		return false
	}
}
