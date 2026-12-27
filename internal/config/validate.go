package config

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"finance-sys/internal/domain"
)

func Validate(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}

	var errs []string

	require := func(ok bool, message string) {
		if !ok {
			errs = append(errs, message)
		}
	}

	require(cfg.Meta.ConfigVersion > 0, "meta.config_version must be positive")
	require(cfg.Meta.Timezone != "", "meta.timezone is required")
	_, timezoneErr := time.LoadLocation(cfg.Meta.Timezone)
	require(timezoneErr == nil, "meta.timezone must be a valid IANA timezone")
	require(cfg.Service.HTTP.PortProduction > 0 && cfg.Service.HTTP.PortProduction <= 65535, "service.http.port must be in (0,65535]")
	require(cfg.Service.HTTP.PortTest > 0 && cfg.Service.HTTP.PortTest <= 65535, "service.http.port_test must be in (0,65535]")
	require(cfg.Service.HTTP.PortProduction != cfg.Service.HTTP.PortTest, "service.http.port and service.http.port_test must be different")
	require(strings.HasPrefix(cfg.Service.HTTP.APIPrefix, "/"), "service.http.api_prefix must start with /")
	validateDatabase("database", cfg.DatabaseProduction, require)
	validateDatabase("database_test", cfg.DatabaseTest, require)
	require(cfg.Processing.OCRMaxConcurrency > 0, "processing.ocr_max_concurrency must be positive")
	require(cfg.Processing.LLMMaxConcurrency > 0, "processing.llm_max_concurrency must be positive")
	require(cfg.Processing.LLMMaxConcurrency <= 1024, "processing.llm_max_concurrency must not exceed 1024")
	require(cfg.Processing.LLMMaxQPS > 0 && cfg.Processing.LLMMaxQPS <= 1000, "processing.llm_max_qps must be in (0,1000]")
	require(cfg.Processing.SupplementConcurrency >= 0 && cfg.Processing.SupplementConcurrency <= cfg.Processing.LLMMaxConcurrency,
		"processing.supplement_concurrency must be between 0 (default 2) and processing.llm_max_concurrency")
	require(cfg.NacosClient.PollIntervalSeconds > 0, "nacos_client.poll_interval_seconds must be positive")
	require(cfg.Document.MaxFileSizeMB > 0, "document.max_file_size_mb must be positive")
	require(len(cfg.Document.AllowedExtensions) > 0, "document.allowed_extensions must not be empty")
	require(cfg.Document.Chunking.TargetChars > 0, "document.chunking.target_chars must be positive")
	require(strings.TrimSpace(cfg.Document.PDFOCR.Command) != "", "document.pdf_ocr.command is required")
	require(len(cfg.Document.PDFOCR.Args) > 0, "document.pdf_ocr.args must not be empty")
	require(cfg.Document.PDFOCR.MinTextChars >= 0, "document.pdf_ocr.min_text_chars must be zero or positive")
	require(cfg.Document.PDFOCR.TimeoutMS > 0, "document.pdf_ocr.timeout_ms must be positive")
	require(cfg.LLM.TimeoutMS > 0, "llm.timeout_ms must be positive")
	require(cfg.LLM.MaxRetries >= 0, "llm.max_retries must be zero or positive")
	require(cfg.LLM.Temperature >= 0 && cfg.LLM.Temperature <= 1, "llm.temperature must be in [0,1]")
	require(cfg.LLM.ReasoningEffort.Valid(), "llm.reasoning_effort must be empty or one of none, minimal, low, medium, high, xhigh")
	require(utf8.RuneCountInString(cfg.LLM.ExtractionPrompt) <= 16000, "llm.extraction_prompt must not exceed 16000 characters")
	for headerName := range cfg.LLM.ExtraHeaders {
		trimmedHeaderName := strings.TrimSpace(headerName)
		require(trimmedHeaderName != "", "llm.extra_headers must not contain empty header names")
		switch strings.ToLower(trimmedHeaderName) {
		case "authorization":
			require(false, "llm.extra_headers must not override Authorization")
		case "content-type":
			require(false, "llm.extra_headers must not override Content-Type")
		}
	}
	require(cfg.Rules.Version != "", "rules.version is required")
	require(cfg.Rules.Strategy != "", "rules.strategy is required")
	require(cfg.Rules.Strategy == RuleStrategyTextReferencePrice, "rules.strategy must be TEXT_REFERENCE_PRICE")
	require(cfg.Rules.TradeDateOffsetDays > 0, "rules.trade_date_offset_days must be positive")
	require(cfg.Rules.MaxPositionPct > 0 && cfg.Rules.MaxPositionPct <= 1, "rules.max_position_pct must be in (0,1]")
	require(cfg.Rules.DefaultStopLossPct > 0, "rules.default_stop_loss_pct must be positive")
	require(cfg.Rules.DefaultTakeProfitPct > 0, "rules.default_take_profit_pct must be positive")
	require(cfg.Rules.MinConfidence > 0 && cfg.Rules.MinConfidence <= 1, "rules.min_confidence must be in (0,1]")
	require(filepath.Clean(cfg.NacosClient.CacheDir) != ".", "nacos_client.cache_dir is required")
	if cfg.LLM.Enabled {
		require(cfg.LLM.Provider != "", "llm.provider is required when llm.enabled is true")
		require(cfg.LLM.Provider == LLMProviderOpenAICompatible, "llm.provider must be openai_compatible")
		require(cfg.LLM.Endpoint != "", "llm.endpoint is required when llm.enabled is true")
		require(cfg.LLM.Model != "", "llm.model is required when llm.enabled is true")
	}
	if cfg.Agent.Enabled {
		require(cfg.Agent.Mode == AgentModePrimary || cfg.Agent.Mode == AgentModeShadow, "agent.mode must be primary or shadow when agent.enabled is true")
		require(strings.TrimSpace(cfg.Agent.Endpoint) != "", "agent.endpoint is required when agent.enabled is true")
		if strings.TrimSpace(cfg.Agent.InternalAPIBaseURL) != "" {
			require(strings.HasPrefix(cfg.Agent.InternalAPIBaseURL, "http://") || strings.HasPrefix(cfg.Agent.InternalAPIBaseURL, "https://"), "agent.internal_api_base_url must start with http:// or https:// when set")
		}
		if cfg.Agent.Tushare.Enabled {
			require(strings.TrimSpace(cfg.Agent.Tushare.Token) != "", "agent.tushare.token is required when agent.tushare.enabled is true")
			require(strings.HasPrefix(cfg.Agent.Tushare.Endpoint, "http://") || strings.HasPrefix(cfg.Agent.Tushare.Endpoint, "https://"), "agent.tushare.endpoint must start with http:// or https:// when agent.tushare.enabled is true")
			require(cfg.Agent.Tushare.TimeoutMS > 0 && cfg.Agent.Tushare.TimeoutMS <= 60000, "agent.tushare.timeout_ms must be in (0,60000] when agent.tushare.enabled is true")
		}
		require(cfg.Agent.TimeoutMS > 0, "agent.timeout_ms must be positive when agent.enabled is true")
		require(!cfg.LLM.Enabled || cfg.Agent.TimeoutMS >= cfg.LLM.TimeoutMS, "agent.timeout_ms must be at least llm.timeout_ms when both agent and llm are enabled")
		require(cfg.Agent.MaxRetries >= 0, "agent.max_retries must be zero or positive")
		require(strings.TrimSpace(cfg.Agent.SchemaVersion) != "", "agent.schema_version is required when agent.enabled is true")
		if cfg.Agent.Auth.Enabled {
			require(strings.TrimSpace(cfg.Agent.Auth.HeaderName) != "", "agent.auth.header_name is required when agent.auth.enabled is true")
			require(strings.TrimSpace(cfg.Agent.Auth.StaticToken) != "", "agent.auth.static_token is required when agent.auth.enabled is true")
		}
	}
	if cfg.Agent.Observation.Enabled {
		require(cfg.Agent.Observation.ShadowSampleRate >= 0 && cfg.Agent.Observation.ShadowSampleRate <= 1, "agent.observation.shadow_sample_rate must be in [0,1]")
		require(cfg.Agent.Observation.MaxTargetsPerRun > 0, "agent.observation.max_targets_per_run must be positive when agent.observation.enabled is true")
		require(cfg.Agent.Observation.MaxJSONBytes > 0, "agent.observation.max_json_bytes must be positive when agent.observation.enabled is true")
		require(cfg.Agent.Observation.RetentionDays > 0, "agent.observation.retention_days must be positive when agent.observation.enabled is true")
	}
	if cfg.ExternalDocuments.OpenList.Enabled {
		validateOpenListDocumentSource(cfg.ExternalDocuments.OpenList, require)
	}
	if cfg.ExternalDocuments.Xueqiu.Enabled {
		validateWireDeskDocumentSource("external_documents.xueqiu", cfg.ExternalDocuments.Xueqiu, require)
	}
	if cfg.ExternalDocuments.THS.Enabled {
		validateWireDeskDocumentSource("external_documents.ths", cfg.ExternalDocuments.THS, require)
	}
	if cfg.ExternalDocuments.Eastmoney.Enabled {
		validateWireDeskDocumentSource("external_documents.eastmoney", cfg.ExternalDocuments.Eastmoney, require)
	}
	if cfg.MarketData.Enabled {
		require(cfg.MarketData.Provider == "tushare", "market_data.provider must be tushare when market_data.enabled is true")
		require(cfg.MarketData.Tushare.Enabled, "market_data.tushare.enabled must be true when market_data.enabled is true")
		if cfg.MarketData.Tushare.Enabled {
			validateMarketDataTushare(cfg.MarketData.Tushare, require)
		}
		if cfg.MarketData.AsyncWorker.Enabled {
			require(cfg.MarketData.AsyncWorker.PollIntervalMS > 0, "market_data.async_worker.poll_interval_ms must be positive when enabled")
			require(cfg.MarketData.AsyncWorker.ClaimTimeoutMS > 0, "market_data.async_worker.claim_timeout_ms must be positive when enabled")
			require(cfg.MarketData.AsyncWorker.MaxConcurrentRuns > 0, "market_data.async_worker.max_concurrent_runs must be positive when enabled")
			require(cfg.MarketData.AsyncWorker.BatchSize > 0, "market_data.async_worker.batch_size must be positive when enabled")
		}
		if cfg.MarketData.StockDaily.Enabled {
			validateStockDailySync(cfg.MarketData.StockDaily, require)
		}
		if cfg.MarketData.SecurityMaster.Enabled {
			validateSecurityMasterRefresh(cfg.MarketData.SecurityMaster, require)
		}
		if cfg.MarketData.HK.Enabled {
			validateHKMarketData(cfg.MarketData.HK, cfg.Evaluation.RecommendationPerformance.QuoteSource, require)
		}
	}
	if cfg.Evaluation.Enabled {
		require(cfg.Evaluation.RecommendationPerformance.Enabled, "evaluation.recommendation_performance.enabled must be true when evaluation.enabled is true")
		if cfg.Evaluation.RecommendationPerformance.Enabled {
			validateRecommendationPerformance(cfg.Evaluation.RecommendationPerformance, require)
		}
	}
	if cfg.Scheduler.Enabled {
		require(cfg.Scheduler.PollIntervalMS > 0, "scheduler.poll_interval_ms must be positive when enabled")
		require(cfg.Scheduler.ClaimTimeoutMS > 0, "scheduler.claim_timeout_ms must be positive when enabled")
		if cfg.Scheduler.StockDailyPreviousDay.Enabled {
			validateDailySchedule("scheduler.stock_daily_previous_day", cfg.Scheduler.StockDailyPreviousDay, require)
			require(cfg.MarketData.Enabled && cfg.MarketData.StockDaily.Enabled, "market_data.stock_daily must be enabled when scheduler.stock_daily_previous_day is enabled")
			require(cfg.MarketData.AsyncWorker.Enabled, "market_data.async_worker must be enabled when scheduler.stock_daily_previous_day is enabled")
		}
		if cfg.Scheduler.HKDailySync.Enabled {
			validateDailySchedule("scheduler.hk_daily_sync", cfg.Scheduler.HKDailySync, require)
			require(cfg.MarketData.Enabled && cfg.MarketData.HK.Enabled, "market_data.hk must be enabled when scheduler.hk_daily_sync is enabled")
		}
		if cfg.Scheduler.SecurityMasterRefresh.Enabled {
			validateDailySchedule("scheduler.security_master_refresh", cfg.Scheduler.SecurityMasterRefresh, require)
			require(cfg.MarketData.Enabled && cfg.MarketData.SecurityMaster.Enabled, "market_data.security_master must be enabled when scheduler.security_master_refresh is enabled")
		}
		if cfg.Scheduler.RecommendationEvaluationRecent.Enabled {
			validateDailySchedule("scheduler.recommendation_evaluation_recent", cfg.Scheduler.RecommendationEvaluationRecent, require)
			require(cfg.Evaluation.Enabled && cfg.Evaluation.RecommendationPerformance.Enabled, "evaluation.recommendation_performance must be enabled when scheduler.recommendation_evaluation_recent is enabled")
			require(cfg.Evaluation.RecommendationPerformance.AsyncWorker.Enabled, "evaluation.recommendation_performance.async_worker must be enabled when scheduler.recommendation_evaluation_recent is enabled")
		}
		if cfg.Scheduler.OpenListDocumentIngestion.Enabled {
			validateDailySchedule("scheduler.openlist_document_ingestion", cfg.Scheduler.OpenListDocumentIngestion, require)
			require(cfg.ExternalDocuments.OpenList.Enabled, "external_documents.openlist must be enabled when scheduler.openlist_document_ingestion is enabled")
		}
		if cfg.Scheduler.XueqiuDocumentIngestion.Enabled {
			validateDailySchedule("scheduler.xueqiu_document_ingestion", cfg.Scheduler.XueqiuDocumentIngestion, require)
			require(cfg.ExternalDocuments.Xueqiu.Enabled, "external_documents.xueqiu must be enabled when scheduler.xueqiu_document_ingestion is enabled")
		}
		if cfg.Scheduler.EastmoneyDocumentIngestion.Enabled {
			validateDailySchedule("scheduler.eastmoney_document_ingestion", cfg.Scheduler.EastmoneyDocumentIngestion, require)
			require(cfg.ExternalDocuments.Eastmoney.Enabled, "external_documents.eastmoney must be enabled when scheduler.eastmoney_document_ingestion is enabled")
		}
		if cfg.Scheduler.THSDocumentIngestion.Enabled {
			validateDailySchedule("scheduler.ths_document_ingestion", cfg.Scheduler.THSDocumentIngestion, require)
			require(cfg.ExternalDocuments.THS.Enabled, "external_documents.ths must be enabled when scheduler.ths_document_ingestion is enabled")
		}
		if cfg.Scheduler.ConsensusNotification.Enabled {
			validateDailySchedule("scheduler.consensus_notification", cfg.Scheduler.ConsensusNotification, require)
			require(cfg.Notifications.Consensus.Enabled, "notifications.consensus must be enabled when scheduler.consensus_notification is enabled")
		}
		if cfg.Scheduler.TopBloggerNotification.Enabled {
			validateDailySchedule("scheduler.top_blogger_notification", cfg.Scheduler.TopBloggerNotification, require)
			require(cfg.Notifications.TopBloggers.Enabled, "notifications.top_bloggers must be enabled when scheduler.top_blogger_notification is enabled")
		}
		if cfg.Scheduler.NotificationIngestionDeadline.Enabled {
			validateDailySchedule("scheduler.notification_ingestion_deadline", cfg.Scheduler.NotificationIngestionDeadline, require)
		}
		for name, weekly := range map[string]WeeklyTaskScheduleConfig{
			"scheduler.blogger_pool_discovery": cfg.Scheduler.BloggerPoolDiscovery,
			"scheduler.blogger_pool_review":    cfg.Scheduler.BloggerPoolReview,
		} {
			if weekly.Enabled {
				validateWeeklySchedule(name, weekly, require)
				require(cfg.BloggerPool.Enabled, "blogger_pool must be enabled when "+name+" is enabled")
			}
		}
		for name, daily := range map[string]DailyTaskScheduleConfig{
			"scheduler.blogger_pool_admission": cfg.Scheduler.BloggerPoolAdmission,
			"scheduler.blogger_pool_trial":     cfg.Scheduler.BloggerPoolTrial,
			"scheduler.blogger_pool_polling":   cfg.Scheduler.BloggerPoolPolling,
		} {
			if daily.Enabled {
				validateDailySchedule(name, daily, require)
				require(cfg.BloggerPool.Enabled, "blogger_pool must be enabled when "+name+" is enabled")
			}
		}
		if cfg.Scheduler.BloggerPoolDiscovery.Enabled {
			require(len(cfg.BloggerPool.Discovery.Sources) > 0, "blogger_pool.discovery.sources must list a desk when scheduler.blogger_pool_discovery is enabled")
			require(cfg.BloggerPool.Discovery.MaxRequests > 0, "blogger_pool.discovery.max_requests must be positive when scheduler.blogger_pool_discovery is enabled")
		}
		if cfg.Scheduler.BloggerPoolPolling.Enabled {
			require(len(cfg.BloggerPool.Polling.Sources) > 0, "blogger_pool.polling.sources must list a desk when scheduler.blogger_pool_polling is enabled")
		}
	}
	validateNotifications(cfg, require)
	if cfg.BloggerPool.Enabled {
		validateBloggerPool(cfg, require)
	}
	if cfg.Trading.Enabled || strings.TrimSpace(cfg.Trading.Provider) != "" {
		validateTrading(cfg.Trading, require)
		if cfg.Trading.Scheduler.Enabled {
			require(cfg.Scheduler.Enabled, "scheduler.enabled must be true when trading.scheduler.enabled is true")
		}
	}

	allowed := map[string]struct{}{
		".pdf":  {},
		".doc":  {},
		".docx": {},
		".txt":  {},
		".md":   {},
		".csv":  {},
	}
	for _, ext := range cfg.Document.AllowedExtensions {
		_, ok := allowed[strings.ToLower(ext)]
		require(ok, fmt.Sprintf("unsupported document extension %q", ext))
	}

	if len(errs) > 0 {
		return fmt.Errorf("config validation failed: %s", strings.Join(errs, "; "))
	}
	return nil
}

func validateTrading(cfg TradingConfig, require func(bool, string)) {
	if cfg.Scheduler.Enabled || cfg.UAT.Enabled || (cfg.Enabled && !cfg.KillSwitch) {
		require(cfg.Calendar.Validate() == nil, "a valid trading.calendar with provenance and coverage is required to arm trading")
	}
	if cfg.UAT.Enabled {
		require(!cfg.Scheduler.Enabled, "trading UAT requires automatic scheduler disabled")
		require(cfg.UAT.Key != "" && len(cfg.UAT.Symbols) > 0 && len(cfg.UAT.Symbols) <= 6, "UAT requires a key and at most six exact symbols")
		require(cfg.UAT.MaxOrders > 0 && cfg.UAT.MaxOrders <= 12, "UAT max_orders must be in [1,12]")
		_, expiryErr := time.Parse(time.RFC3339, cfg.UAT.ExpiresAt)
		require(expiryErr == nil, "UAT expires_at must use RFC3339")
	}
	require(cfg.Environment == "SIMULATION", "trading.environment must be SIMULATION")
	require(cfg.Provider == "EASTMONEY_GM", "trading.provider must be EASTMONEY_GM")
	require(!cfg.AllowLive, "trading.allow_live must be false")
	require(cfg.Bridge.SimulationOnly, "trading.bridge.simulation_only must be true")
	require(cfg.Eastmoney.Mode == "MODE_LIVE", "trading.eastmoney.mode must be MODE_LIVE")
	require(cfg.Eastmoney.MaxSubscribedSymbols > 0 && cfg.Eastmoney.MaxSubscribedSymbols <= 50, "trading.eastmoney.max_subscribed_symbols must be in (0,50]")
	require(strings.TrimSpace(cfg.Eastmoney.SQLitePath) != "", "trading.eastmoney.sqlite_path is required")
	require(cfg.Eastmoney.TokenHealth.ProbeIntervalSeconds > 0, "trading.eastmoney.token_health.probe_interval_seconds must be positive")
	require(cfg.Eastmoney.TokenHealth.TransientFailureThreshold > 0, "trading.eastmoney.token_health.transient_failure_threshold must be positive")
	require(len(cfg.Eastmoney.TokenHealth.InvalidTokenErrorCodes) > 0, "trading.eastmoney.token_health.invalid_token_error_codes must not be empty")
	require(cfg.Eastmoney.HistoricalData.MaxRecordsPerRequest > 0 && cfg.Eastmoney.HistoricalData.MaxRecordsPerRequest <= 33000, "trading.eastmoney.historical_data.max_records_per_request must be in (0,33000]")
	require(!cfg.Eastmoney.HistoricalData.BulkBackfillEnabled || cfg.Eastmoney.HistoricalData.ProviderDailyQuotaVerified, "trading bulk backfill requires a verified provider daily quota")
	require(cfg.Eastmoney.AccountPolicy.MaxActiveAccounts == 1, "trading.eastmoney.account_policy.max_active_accounts must be 1")
	require(cfg.Eastmoney.AccountPolicy.MaxSimulationStrategiesPerAccount > 0 && cfg.Eastmoney.AccountPolicy.MaxSimulationStrategiesPerAccount <= 10, "trading.eastmoney.account_policy.max_simulation_strategies_per_account must be in (0,10]")

	require(cfg.Decision.Provider == "DETERMINISTIC" || cfg.Decision.Provider == "SHADOW", "trading.decision.provider must be DETERMINISTIC or SHADOW")
	require(strings.TrimSpace(cfg.Decision.StrategyName) != "", "trading.decision.strategy_name is required")
	require(strings.TrimSpace(cfg.Decision.StrategyVersion) != "", "trading.decision.strategy_version is required")
	require(strings.TrimSpace(cfg.Decision.ToolContractVersion) != "", "trading.decision.tool_contract_version is required")
	require(cfg.Decision.MinRecommendationConfidence >= 0 && cfg.Decision.MinRecommendationConfidence <= 1, "trading.decision.min_recommendation_confidence must be in [0,1]")
	require(cfg.Decision.RecommendationDateMode == "" || cfg.Decision.RecommendationDateMode == "WEEK_NATURAL_DAYS" || cfg.Decision.RecommendationDateMode == "PREVIOUS_TRADING_DAY_TO_NOW" || cfg.Decision.RecommendationDateMode == "ROLLING_NATURAL_DAYS", "trading.decision.recommendation_date_mode must be WEEK_NATURAL_DAYS (default), PREVIOUS_TRADING_DAY_TO_NOW or ROLLING_NATURAL_DAYS")
	require(cfg.Decision.MaxCandidateScan == 0 || (cfg.Decision.MaxCandidateScan >= cfg.Decision.MaxCandidatesPerRun && cfg.Decision.MaxCandidateScan <= 10000), "trading.decision.max_candidate_scan must be 0 or between page size and 10000")
	require(cfg.Decision.SelectionStrategy == "" || cfg.Decision.SelectionStrategy == "TREND_PULLBACK_V1", "trading.decision.selection_strategy must be TREND_PULLBACK_V1")
	require(cfg.Decision.BenchmarkSymbol == "" || regexp.MustCompile(`^[0-9]{6}\.(SH|SZ)$`).MatchString(cfg.Decision.BenchmarkSymbol), "trading.decision.benchmark_symbol must be a canonical SH/SZ symbol")
	require(cfg.Decision.MaxEntryExtensionRatio >= 0 && cfg.Decision.MaxEntryExtensionRatio <= .2, "trading.decision.max_entry_extension_ratio must be in [0,.2]")
	require(cfg.Decision.MaxATRRatio >= 0 && cfg.Decision.MaxATRRatio <= .3, "trading.decision.max_atr_ratio must be in [0,.3]")
	require(cfg.Decision.RecommendationLookbackDays >= 0 && cfg.Decision.RecommendationLookbackDays <= 365, "trading.decision.recommendation_lookback_days must be 0 (default 5) or 1..365 natural days including today")
	require(cfg.Decision.MinBloggerWinRate >= 0 && cfg.Decision.MinBloggerWinRate <= 1, "trading.decision.min_blogger_win_rate must be in [0,1]")
	require(cfg.Decision.MaxCandidatesPerRun > 0, "trading.decision.max_candidates_per_run must be positive")
	require(cfg.Decision.MaxIntentsPerRun > 0 && cfg.Decision.MaxIntentsPerRun <= cfg.Decision.MaxCandidatesPerRun, "trading.decision.max_intents_per_run must be positive and not exceed max_candidates_per_run")

	require(strings.TrimSpace(cfg.Risk.Version) != "", "trading.risk.version is required")
	require(sameStringSet(cfg.Risk.AllowedAssetTypes, []string{"STOCK", "ETF"}), "trading.risk.allowed_asset_types must contain exactly STOCK and ETF")
	require(sameStringSet(cfg.Risk.AllowedMarkets, []string{"SH", "SZ"}), "trading.risk.allowed_markets must contain exactly SH and SZ")
	require(sameStringSet(cfg.Risk.AllowedSides, []string{"BUY", "SELL"}), "trading.risk.allowed_sides must contain exactly BUY and SELL")
	validBoards := map[string]bool{"SH_MAIN": true, "SZ_MAIN": true, "CHINEXT": true, "STAR": true, "ETF": true}
	for _, board := range cfg.Risk.AllowedBoards {
		require(validBoards[strings.ToUpper(strings.TrimSpace(board))], fmt.Sprintf("unsupported trading.risk.allowed_boards value %q", board))
	}
	for _, board := range cfg.Eastmoney.AccountPolicy.VerifiedBoards {
		require(validBoards[strings.ToUpper(strings.TrimSpace(board))], fmt.Sprintf("unsupported trading.eastmoney.account_policy.verified_boards value %q", board))
	}
	if cfg.Scheduler.Enabled {
		validateDailySchedule("trading.scheduler.preflight", cfg.Scheduler.Preflight, require)
		validateDailySchedule("trading.scheduler.morning_cancel", cfg.Scheduler.MorningCancel, require)
		validateDailySchedule("trading.scheduler.afternoon_cancel", cfg.Scheduler.AfternoonCancel, require)
		require(len(cfg.Risk.AllowedBoards) > 0, "trading.risk.allowed_boards must not be empty when trading scheduler is enabled")
		require(len(cfg.Eastmoney.AccountPolicy.VerifiedBoards) > 0, "trading.eastmoney.account_policy.verified_boards must not be empty when trading scheduler is enabled")
		require(strings.TrimSpace(cfg.Risk.TradingRuleVersion) != "", "trading.risk.trading_rule_version is required when trading scheduler is enabled")
		require(cfg.Agent.Enabled, "trading.agent.enabled must be true when trading scheduler is enabled")
	}
	for name, value := range map[string]float64{
		"max_total_position_ratio":  cfg.Risk.MaxTotalPositionRatio,
		"max_symbol_position_ratio": cfg.Risk.MaxSymbolPositionRatio,
		"max_single_order_ratio":    cfg.Risk.MaxSingleOrderRatio,
		"max_daily_turnover_ratio":  cfg.Risk.MaxDailyTurnoverRatio,
		"daily_loss_kill_ratio":     cfg.Risk.DailyLossKillRatio,
		"max_price_deviation_ratio": cfg.Risk.MaxPriceDeviationRatio,
		"min_cash_reserve_ratio":    cfg.Risk.MinCashReserveRatio,
	} {
		require(value > 0 && value <= 1, "trading.risk."+name+" must be in (0,1]")
	}
	require(cfg.Risk.MaxSingleOrderRatio <= cfg.Risk.MaxSymbolPositionRatio, "trading.risk.max_single_order_ratio must not exceed max_symbol_position_ratio")
	require(cfg.Risk.MaxSymbolPositionRatio <= cfg.Risk.MaxTotalPositionRatio, "trading.risk.max_symbol_position_ratio must not exceed max_total_position_ratio")
	require(cfg.Risk.MaxTotalPositionRatio+cfg.Risk.MinCashReserveRatio <= 1, "trading.risk total position and cash reserve ratios conflict")
	require(cfg.Risk.MaxPositionCount > 0, "trading.risk.max_position_count must be positive")
	require(cfg.Risk.MaxNewOrdersPerDay > 0, "trading.risk.max_new_orders_per_day must be positive")
	require(cfg.Risk.IntentCooldownTradeDays > 0, "trading.risk.intent_cooldown_trade_days must be positive")
	require(cfg.Risk.MaxSnapshotAgeSeconds > 0, "trading.risk.max_snapshot_age_seconds must be positive")

	require(cfg.Execution.DefaultOrderType == "LIMIT", "trading.execution.default_order_type must be LIMIT")
	require(!cfg.Execution.AllowMarketOrder, "trading.execution.allow_market_order must be false")
	require(cfg.Execution.CommandPollIntervalMS > 0, "trading.execution.command_poll_interval_ms must be positive")
	require(cfg.Execution.CommandClaimTimeoutMS > 0, "trading.execution.command_claim_timeout_ms must be positive")
	require(cfg.Execution.DispatchTimeoutMS > 0, "trading.execution.dispatch_timeout_ms must be positive")
	require(cfg.Execution.DispatchMaxRetries >= 0, "trading.execution.dispatch_max_retries must be zero or positive")
	require(cfg.Exit.StopLossRatio > 0 && cfg.Exit.StopLossRatio < 1, "trading.exit.stop_loss_ratio must be in (0,1)")
	require(cfg.Exit.TakeProfitRatio > 0 && cfg.Exit.TakeProfitRatio < 1, "trading.exit.take_profit_ratio must be in (0,1)")
	require(cfg.Exit.MaxHoldingTradeDays > 0, "trading.exit.max_holding_trade_days must be positive")
	require(cfg.Exit.MonitorIntervalSeconds > 0, "trading.exit.monitor_interval_seconds must be positive")
	require(cfg.Exit.SellLimitDiscountRatio >= 0 && cfg.Exit.SellLimitDiscountRatio <= cfg.Risk.MaxPriceDeviationRatio, "trading.exit.sell_limit_discount_ratio must be non-negative and not exceed max_price_deviation_ratio")
	require(strings.HasPrefix(cfg.Bridge.CallbackURL, "http://") || strings.HasPrefix(cfg.Bridge.CallbackURL, "https://"), "trading.bridge.callback_url must start with http:// or https://")
	require(cfg.Bridge.RequestTimeoutMS > 0, "trading.bridge.request_timeout_ms must be positive")
	require(cfg.Bridge.HMAC.MaxClockSkewSeconds > 0, "trading.bridge.hmac.max_clock_skew_seconds must be positive")
	require(cfg.Bridge.HMAC.NonceTTLSeconds > 0, "trading.bridge.hmac.nonce_ttl_seconds must be positive")
	if cfg.Bridge.TLS.Verify {
		require(strings.TrimSpace(cfg.Bridge.TLS.CAFile) != "", "trading.bridge.tls.ca_file is required when verification is enabled")
		require(strings.TrimSpace(cfg.Bridge.TLS.CertFile) != "", "trading.bridge.tls.cert_file is required when verification is enabled")
		require(strings.TrimSpace(cfg.Bridge.TLS.KeyFile) != "", "trading.bridge.tls.key_file is required when verification is enabled")
	}

	if cfg.Agent.Enabled {
		require(strings.HasPrefix(cfg.Agent.Endpoint, "http://") || strings.HasPrefix(cfg.Agent.Endpoint, "https://"), "trading.agent.endpoint must start with http:// or https:// when enabled")
		require(strings.HasPrefix(cfg.Agent.HealthEndpoint, "http://") || strings.HasPrefix(cfg.Agent.HealthEndpoint, "https://"), "trading.agent.health_endpoint must start with http:// or https:// when enabled")
		require(cfg.Agent.TimeoutMS > 0, "trading.agent.timeout_ms must be positive when enabled")
		require(cfg.Agent.MaxRetries >= 0, "trading.agent.max_retries must be zero or positive")
		require(strings.TrimSpace(cfg.Agent.SchemaVersion) != "", "trading.agent.schema_version is required when enabled")
		require(strings.TrimSpace(cfg.Agent.InternalToken) != "", "trading.agent.internal_token is required when enabled")
	}

	if cfg.TradingReadyForExecution() {
		require(strings.TrimSpace(cfg.Bridge.BaseURL) != "", "trading.bridge.base_url is required when trading.enabled is true")
		require(strings.TrimSpace(cfg.Bridge.ExpectedAccountID) != "", "trading.bridge.expected_account_id is required when trading.enabled is true")
		require(strings.TrimSpace(cfg.Bridge.StrategyID) != "", "trading.bridge.strategy_id is required when trading.enabled is true")
		require(strings.TrimSpace(cfg.Bridge.HMAC.KeyID) != "", "trading.bridge.hmac.key_id is required when trading.enabled is true")
		require(strings.TrimSpace(cfg.Bridge.HMAC.Secret) != "", "trading.bridge.hmac.secret is required when trading.enabled is true")
		require(strings.TrimSpace(cfg.Eastmoney.Token) != "", "trading.eastmoney.token is required when trading.enabled is true")
		require(cfg.Bridge.ExpectedAccountID == cfg.Eastmoney.ExpectedAccountID, "trading Bridge and Eastmoney expected_account_id must match")
		require(cfg.Bridge.StrategyID == cfg.Eastmoney.StrategyID, "trading Bridge and Eastmoney strategy_id must match")
		require(len(cfg.Eastmoney.AccountPolicy.AllowedAccountIDs) == 1 && cfg.Eastmoney.AccountPolicy.AllowedAccountIDs[0] == cfg.Eastmoney.ExpectedAccountID, "trading allowed_account_ids must contain only expected_account_id")
	}

	require(cfg.Reconciliation.ValuationMaxAttempts >= 0 && cfg.Reconciliation.ValuationMaxAttempts <= 5, "trading.reconciliation.valuation_max_attempts must be 0 (default 3) or 1..5")
	require(cfg.Reconciliation.ValuationRetryIntervalMS == 0 || (cfg.Reconciliation.ValuationRetryIntervalMS >= 100 && cfg.Reconciliation.ValuationRetryIntervalMS <= 5000), "trading.reconciliation.valuation_retry_interval_ms must be 0 (default 1000) or 100..5000")
	require(cfg.Reconciliation.RefreshTimeoutSeconds >= 0 && cfg.Reconciliation.RefreshTimeoutSeconds <= 40, "trading.reconciliation.refresh_timeout_seconds must be 0 (default 10) or 1..40; total snapshot confirmation budget")
	if cfg.Reconciliation.Enabled {
		require(cfg.Reconciliation.IntervalSeconds > 0, "trading.reconciliation.interval_seconds must be positive when enabled")
		require(cfg.Reconciliation.RefreshTimeoutSeconds > 0, "trading.reconciliation.refresh_timeout_seconds must be positive when enabled")
	}
	if cfg.Scheduler.Enabled {
		if cfg.Scheduler.PreOpenDecision.Enabled {
			validateDailySchedule("trading.scheduler.pre_open_decision", cfg.Scheduler.PreOpenDecision, require)
		}
		if cfg.Scheduler.EndOfDayReconcile.Enabled {
			validateDailySchedule("trading.scheduler.end_of_day_reconcile", cfg.Scheduler.EndOfDayReconcile, require)
		}
		validateTradingSession("trading.scheduler.morning_window", cfg.Scheduler.MorningWindow, require)
		validateTradingSession("trading.scheduler.afternoon_window", cfg.Scheduler.AfternoonWindow, require)
	}
}

func (cfg TradingConfig) TradingReadyForExecution() bool {
	return cfg.Enabled
}

func validateTradingSession(name string, cfg TradingSessionWindow, require func(bool, string)) {
	start, startErr := time.Parse("15:04:05", cfg.Start)
	end, endErr := time.Parse("15:04:05", cfg.End)
	require(startErr == nil, name+".start must use HH:MM:SS")
	require(endErr == nil, name+".end must use HH:MM:SS")
	if startErr == nil && endErr == nil {
		require(start.Before(end), name+" start must be before end")
	}
}

func sameStringSet(actual, expected []string) bool {
	if len(actual) != len(expected) {
		return false
	}
	values := make(map[string]struct{}, len(actual))
	for _, item := range actual {
		values[strings.ToUpper(strings.TrimSpace(item))] = struct{}{}
	}
	for _, item := range expected {
		if _, ok := values[item]; !ok {
			return false
		}
	}
	return true
}

func validateDailySchedule(name string, cfg DailyTaskScheduleConfig, require func(bool, string)) {
	require(cfg.Hour >= 0 && cfg.Hour <= 23, name+".hour must be in [0,23]")
	require(cfg.Minute >= 0 && cfg.Minute <= 59, name+".minute must be in [0,59]")
}

func validateWeeklySchedule(name string, cfg WeeklyTaskScheduleConfig, require func(bool, string)) {
	require(cfg.Weekday >= 1 && cfg.Weekday <= 7, name+".weekday must be in [1,7] (1 = Monday)")
	require(cfg.Hour >= 0 && cfg.Hour <= 23, name+".hour must be in [0,23]")
	require(cfg.Minute >= 0 && cfg.Minute <= 59, name+".minute must be in [0,59]")
}

// bloggerPoolDesks are the desk keys the pool manages, with their sources.
var bloggerPoolDesks = map[string]func(*Config) WireDeskDocumentSourceConfig{
	"ths":       func(c *Config) WireDeskDocumentSourceConfig { return c.ExternalDocuments.THS },
	"eastmoney": func(c *Config) WireDeskDocumentSourceConfig { return c.ExternalDocuments.Eastmoney },
	"xueqiu":    func(c *Config) WireDeskDocumentSourceConfig { return c.ExternalDocuments.Xueqiu },
}

func validateBloggerPool(cfg *Config, require func(bool, string)) {
	pool := cfg.BloggerPool
	require(pool.WindowDays > 0, "blogger_pool.window_days must be positive")
	for key, target := range pool.TargetEnabled {
		_, known := bloggerPoolDesks[key]
		require(known, fmt.Sprintf("blogger_pool.target_enabled has unknown desk %q (expected ths, eastmoney or xueqiu)", key))
		require(target >= 0, fmt.Sprintf("blogger_pool.target_enabled.%s must not be negative", key))
	}
	require(pool.TargetTolerance >= 0 && pool.TargetTolerance < 1, "blogger_pool.target_tolerance must be in [0,1)")
	require(pool.ReportShareMinLabelled >= 1, "blogger_pool.report_share_min_labelled must be at least 1")

	admission := pool.Admission
	require(admission.MinFollowers >= 0, "blogger_pool.admission.min_followers must not be negative")
	require(admission.SampleLookbackDays >= 1, "blogger_pool.admission.sample_lookback_days must be at least 1")
	require(admission.SampleArticles >= 1 && admission.SampleArticles <= 10, "blogger_pool.admission.sample_articles must be in [1,10]")
	require(admission.DailyLimitPerSource >= 1, "blogger_pool.admission.daily_limit_per_source must be at least 1")
	require(admission.WeeklyLimitPerSource >= admission.DailyLimitPerSource, "blogger_pool.admission.weekly_limit_per_source must not be below daily_limit_per_source")
	require(admission.Concurrency >= 1 && admission.Concurrency <= 10, "blogger_pool.admission.concurrency must be in [1,10]")
	require(admission.BaselineWaitSeconds >= 0 && admission.BaselineWaitSeconds <= 3600, "blogger_pool.admission.baseline_wait_seconds must be in [0,3600]")
	require(admission.RejectCooldownDays >= 0, "blogger_pool.admission.reject_cooldown_days must not be negative")

	trial := pool.Trial
	require(trial.Days >= 1, "blogger_pool.trial.days must be at least 1")
	require(trial.MinRecommendedDocs >= 0, "blogger_pool.trial.min_recommended_docs must not be negative")
	require(trial.MaxReportShare > 0 && trial.MaxReportShare <= 1, "blogger_pool.trial.max_report_share must be in (0,1]")
	require(trial.MinEvaluatedArticles >= 1, "blogger_pool.trial.min_evaluated_articles must be at least 1")

	review := pool.Review
	require(review.LookbackDays >= 1, "blogger_pool.review.lookback_days must be at least 1")
	require(review.InactiveDays >= 1, "blogger_pool.review.inactive_days must be at least 1")
	require(review.NeverRecommendedMinAnalyzed >= 1, "blogger_pool.review.never_recommended_min_analyzed must be at least 1")
	require(review.PoorMinEvaluatedArticles >= 1, "blogger_pool.review.poor_min_evaluated_articles must be at least 1")
	require(review.ReportShareNote > 0 && review.ReportShareNote <= 1, "blogger_pool.review.report_share_note must be in (0,1]")
	require(review.SnoozeDays >= 0, "blogger_pool.review.snooze_days must not be negative")

	discovery := pool.Discovery
	seen := map[string]struct{}{}
	for _, key := range discovery.Sources {
		desk, known := bloggerPoolDesks[key]
		require(known, fmt.Sprintf("blogger_pool.discovery.sources has unknown desk %q (expected ths, eastmoney or xueqiu)", key))
		_, repeated := seen[key]
		require(!repeated, fmt.Sprintf("blogger_pool.discovery.sources lists %q twice", key))
		seen[key] = struct{}{}
		if known {
			require(desk(cfg).Enabled, fmt.Sprintf("external_documents.%s must be enabled when blogger_pool.discovery.sources lists it", key))
		}
	}
	require(discovery.MaxRequests >= 0, "blogger_pool.discovery.max_requests must not be negative")
	require(discovery.MaxCandidatesPerSource >= 0, "blogger_pool.discovery.max_candidates_per_source must not be negative")
	if len(discovery.Sources) > 0 {
		require(discovery.RunTimeoutMinutes >= 1 && discovery.RunTimeoutMinutes <= 600, "blogger_pool.discovery.run_timeout_minutes must be in [1,600]")
	}

	polling := pool.Polling
	listed := map[string]struct{}{}
	for _, key := range polling.Sources {
		desk, known := bloggerPoolDesks[key]
		require(known, fmt.Sprintf("blogger_pool.polling.sources has unknown desk %q (expected ths, eastmoney or xueqiu)", key))
		_, repeated := listed[key]
		require(!repeated, fmt.Sprintf("blogger_pool.polling.sources lists %q twice", key))
		listed[key] = struct{}{}
		if known {
			require(desk(cfg).Enabled, fmt.Sprintf("external_documents.%s must be enabled when blogger_pool.polling.sources lists it", key))
		}
	}
	if len(polling.Sources) > 0 {
		require(polling.LookbackDays >= 1 && polling.LookbackDays <= 90, "blogger_pool.polling.lookback_days must be in [1,90]")
		require(polling.HighMinRecommendedDocs >= 1, "blogger_pool.polling.high_min_recommended_docs must be at least 1")
		require(polling.LowMinSubscribedDays >= 0 && polling.LowMinSubscribedDays <= 365, "blogger_pool.polling.low_min_subscribed_days must be in [0,365]")
	}
}

var (
	ntfyTopicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	tsCodePattern    = regexp.MustCompile(`^[0-9A-Z]{2,10}\.[A-Z]{2}$`)
	candidateKey     = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)
	// candidateBases are the replayed signal groups a candidate can filter.
	candidateBases = map[string]struct{}{"pool": {}, "consensus": {}, "top_blogger": {}}
	// candidateSources mirror the stats performance source keys.
	candidateSources = map[string]struct{}{"ths": {}, "eastmoney": {}, "xueqiu": {}, "openlist": {}, "manual": {}}
)

func validateNotifications(cfg *Config, require func(bool, string)) {
	ntfy := cfg.Notifications.Ntfy
	if ntfy.Enabled {
		baseURL := strings.TrimSpace(ntfy.BaseURL)
		require(strings.HasPrefix(baseURL, "http://") || strings.HasPrefix(baseURL, "https://"), "notifications.ntfy.base_url must start with http:// or https:// when enabled")
		require(ntfyTopicPattern.MatchString(ntfy.Topic), "notifications.ntfy.topic must be 1-64 letters, digits, - or _ when enabled")
		if link := strings.TrimSpace(ntfy.LinkBaseURL); link != "" {
			require(strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://"), "notifications.ntfy.link_base_url must start with http:// or https:// when set")
		}
		require(ntfy.RequestTimeoutMS > 0 && ntfy.RequestTimeoutMS <= 60000, "notifications.ntfy.request_timeout_ms must be in (0,60000] when enabled")
		require(ntfy.Priority >= 1 && ntfy.Priority <= 5, "notifications.ntfy.priority must be in [1,5] when enabled")
	}
	consensus := cfg.Notifications.Consensus
	if consensus.Enabled {
		require(ntfy.Enabled, "notifications.ntfy must be enabled when notifications.consensus is enabled")
		require(consensus.LookbackDays >= 1 && consensus.LookbackDays <= 30, "notifications.consensus.lookback_days must be in [1,30] when enabled")
		require(consensus.MinBloggers >= 2, "notifications.consensus.min_bloggers must be at least 2 when enabled")
		require(consensus.CooldownDays >= 1, "notifications.consensus.cooldown_days must be positive when enabled")
		require(consensus.MaxItems >= 1 && consensus.MaxItems <= 50, "notifications.consensus.max_items must be in [1,50] when enabled")
		require(!consensus.ExcludeLimitUp || strings.TrimSpace(cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode) != "", "notifications.consensus.exclude_limit_up needs evaluation.recommendation_performance.benchmark_ts_code for the market sessions")
	}
	top := cfg.Notifications.TopBloggers
	if top.Enabled {
		require(ntfy.Enabled, "notifications.ntfy must be enabled when notifications.top_bloggers is enabled")
		performance := cfg.Evaluation.RecommendationPerformance
		require(cfg.Evaluation.Enabled && performance.Enabled, "evaluation.recommendation_performance must be enabled when notifications.top_bloggers is enabled")
		windowConfigured := false
		for _, window := range performance.Windows {
			windowConfigured = windowConfigured || window == top.WindowDays
		}
		require(windowConfigured, "notifications.top_bloggers.window_days must be one of evaluation.recommendation_performance.windows")
		require(top.RankingLookbackDays >= 1 && top.RankingLookbackDays <= 365, "notifications.top_bloggers.ranking_lookback_days must be in [1,365] when enabled")
		require(top.TopN >= 1 && top.TopN <= 10, "notifications.top_bloggers.top_n must be in [1,10] when enabled")
		require(top.MinSampleCount >= 1, "notifications.top_bloggers.min_sample_count must be positive when enabled")
		require(top.MinArticleCount >= 1, "notifications.top_bloggers.min_article_count must be positive when enabled")
		require(top.RecommendationLookbackDays >= 1 && top.RecommendationLookbackDays <= 30, "notifications.top_bloggers.recommendation_lookback_days must be in [1,30] when enabled")
		require(top.MaxItems >= 1 && top.MaxItems <= 100, "notifications.top_bloggers.max_items must be in [1,100] when enabled")
		require(!top.ExcludeLimitUp || strings.TrimSpace(performance.BenchmarkTSCode) != "", "notifications.top_bloggers.exclude_limit_up needs evaluation.recommendation_performance.benchmark_ts_code for the market sessions")
	}
	alerts := cfg.Notifications.Alerts
	if alerts.Enabled {
		baseURL := strings.TrimSpace(ntfy.BaseURL)
		require(strings.HasPrefix(baseURL, "http://") || strings.HasPrefix(baseURL, "https://"), "notifications.ntfy.base_url must start with http:// or https:// when notifications.alerts is enabled")
		require(ntfy.RequestTimeoutMS > 0 && ntfy.RequestTimeoutMS <= 60000, "notifications.ntfy.request_timeout_ms must be in (0,60000] when notifications.alerts is enabled")
		require(ntfyTopicPattern.MatchString(alerts.Topic), "notifications.alerts.topic must be 1-64 letters, digits, - or _ when enabled")
		require(alerts.Topic != ntfy.Topic, "notifications.alerts.topic must differ from notifications.ntfy.topic")
		require(alerts.Priority >= 1 && alerts.Priority <= 5, "notifications.alerts.priority must be in [1,5] when enabled")
		require(alerts.CheckIntervalSeconds >= 30 && alerts.CheckIntervalSeconds <= 3600, "notifications.alerts.check_interval_seconds must be in [30,3600] when enabled")
		if alerts.OpenListCheck.Enabled {
			validateDailySchedule("notifications.alerts.openlist_check", alerts.OpenListCheck, require)
		}
		require(alerts.MarketMissingSpikeRatio >= 1, "notifications.alerts.market_missing_spike_ratio must be at least 1 when enabled")
	}
	validateCandidateRules(cfg.Notifications.CandidateRules, require)
}

func validateCandidateRules(candidates CandidateRulesConfig, require func(bool, string)) {
	if len(candidates.Rules) == 0 {
		return
	}
	// The signal backtest prices the 1, 3, 5 and 10 session windows.
	window := candidates.WindowDays
	require(window == 1 || window == 3 || window == 5 || window == 10, "notifications.candidate_rules.window_days must be 1, 3, 5 or 10")
	require(candidates.MinSignalDays >= 2 && candidates.MinSignalDays <= 60, "notifications.candidate_rules.min_signal_days must be in [2,60]")
	seen := map[string]struct{}{}
	for index, rule := range candidates.Rules {
		name := fmt.Sprintf("notifications.candidate_rules.rules[%d]", index)
		require(candidateKey.MatchString(rule.Key), name+".key must be 1-40 lower-case letters, digits or _")
		_, duplicated := seen[rule.Key]
		require(!duplicated, name+".key must be unique")
		seen[rule.Key] = struct{}{}
		label := strings.TrimSpace(rule.Label)
		require(label != "" && utf8.RuneCountInString(label) <= 40, name+".label must be 1-40 characters")
		_, knownBase := candidateBases[rule.Base]
		require(knownBase, name+".base must be pool, consensus or top_blogger")
		_, err := time.Parse(time.DateOnly, rule.FrozenFrom)
		require(err == nil, name+".frozen_from must be YYYY-MM-DD")
		require(rule.MaxPreReturn5D != nil || rule.MaxVolumeRatio != nil || rule.MaxBloggers > 0 || rule.FirstMentionOnly || len(rule.Sources) > 0 || len(rule.Participation) > 0, name+" must set at least one condition")
		require(rule.MaxPreReturn5D == nil || (*rule.MaxPreReturn5D > -1 && *rule.MaxPreReturn5D <= 10), name+".max_pre_return_5d must be in (-1,10]")
		require(rule.MaxVolumeRatio == nil || (*rule.MaxVolumeRatio > 0 && *rule.MaxVolumeRatio <= 100), name+".max_volume_ratio must be in (0,100]")
		require(rule.MaxBloggers >= 0, name+".max_bloggers must not be negative")
		for _, source := range rule.Sources {
			_, known := candidateSources[source]
			require(known, name+".sources must be ths, eastmoney, xueqiu, openlist or manual")
		}
		for _, participation := range rule.Participation {
			require(domain.ParticipationType(participation).Labelled(), name+".participation must be BUY, HOLD, RECOMMEND, WATCH or REPORT")
		}
	}
}

func validateOpenListDocumentSource(cfg OpenListDocumentSourceConfig, require func(bool, string)) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	require(strings.HasPrefix(baseURL, "http://") || strings.HasPrefix(baseURL, "https://"), "external_documents.openlist.base_url must start with http:// or https:// when enabled")
	require(strings.TrimSpace(cfg.Username) != "", "external_documents.openlist.username is required when enabled")
	require(strings.TrimSpace(cfg.Password) != "", "external_documents.openlist.password is required when enabled")
	require(strings.HasPrefix(strings.TrimSpace(cfg.RootPath), "/"), "external_documents.openlist.root_path must start with / when enabled")
	require(strings.TrimSpace(cfg.Institution) != "", "external_documents.openlist.institution is required when enabled")
	require(cfg.RequestTimeoutMS > 0, "external_documents.openlist.request_timeout_ms must be positive when enabled")
	require(cfg.ScanLookbackDays > 0, "external_documents.openlist.scan_lookback_days must be positive when enabled")
}

func validateWireDeskDocumentSource(name string, cfg WireDeskDocumentSourceConfig, require func(bool, string)) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	require(strings.HasPrefix(baseURL, "http://") || strings.HasPrefix(baseURL, "https://"), name+".base_url must start with http:// or https:// when enabled")
	require(strings.TrimSpace(cfg.Institution) != "", name+".institution is required when enabled")
	require(cfg.RequestTimeoutMS > 0, name+".request_timeout_ms must be positive when enabled")
	require(cfg.PageSize >= 1 && cfg.PageSize <= 200, name+".page_size must be in [1,200] when enabled")
	require(cfg.MaxArticlesPerRun >= 0, name+".max_articles_per_run must be zero (all pending) or positive when enabled")
	require(cfg.AnalysisConcurrency >= 1 && cfg.AnalysisConcurrency <= 32, name+".analysis_concurrency must be in [1,32] when enabled")
	require(cfg.AnalysisIntervalMS >= 0, name+".analysis_interval_ms must be zero or positive")
	require(strings.TrimSpace(cfg.AckBy) != "", name+".ack_by is required when enabled")
}

func validateDatabase(name string, cfg DatabaseConfig, require func(bool, string)) {
	require(cfg.DSN != "", name+".dsn is required")
	require(cfg.Driver == DatabaseDriverMySQL, name+".driver must be mysql")
	require(cfg.MaxOpenConns > 0, name+".max_open_conns must be positive")
	require(cfg.MaxIdleConns >= 0, name+".max_idle_conns must be zero or positive")
	require(cfg.MaxIdleConns <= cfg.MaxOpenConns, name+".max_idle_conns must not exceed max_open_conns")
	require(cfg.ConnMaxLifetimeMinutes > 0, name+".conn_max_lifetime_minutes must be positive")
	require(cfg.ConnMaxIdleTimeMinutes > 0, name+".conn_max_idle_time_minutes must be positive")
}

func validateMarketDataTushare(cfg MarketDataTushareConfig, require func(bool, string)) {
	require(strings.TrimSpace(cfg.SDKPackage) != "", "market_data.tushare.sdk_package is required when enabled")
	require(cfg.TimeoutMS > 0 && cfg.TimeoutMS <= 120000, "market_data.tushare.timeout_ms must be in (0,120000] when enabled")
	require(cfg.MaxRetries >= 0, "market_data.tushare.max_retries must be zero or positive")
	require(cfg.TokenCooldownMS >= 0, "market_data.tushare.token_cooldown_ms must be zero or positive")
	require(len(cfg.Tokens) > 0, "market_data.tushare.tokens must not be empty when enabled")

	enabledTokens := 0
	for _, token := range cfg.Tokens {
		require(token.Weight > 0, "market_data.tushare.tokens weight must be positive")
		if token.Enabled {
			enabledTokens++
			require(strings.TrimSpace(token.Token) != "", "market_data.tushare.tokens token is required when token is enabled")
		}
	}
	require(enabledTokens > 0, "market_data.tushare.tokens must contain at least one enabled token when enabled")
}

func validateStockDailySync(cfg StockDailySyncConfig, require func(bool, string)) {
	require(len(cfg.SyncAssetTypes) > 0, "market_data.stock_daily.sync_asset_types must not be empty when enabled")
	allowedAssetTypes := map[string]struct{}{
		"STOCK":  {},
		"ETF":    {},
		"SECTOR": {},
	}
	for _, assetType := range cfg.SyncAssetTypes {
		_, ok := allowedAssetTypes[strings.ToUpper(strings.TrimSpace(assetType))]
		require(ok, fmt.Sprintf("unsupported market_data.stock_daily.sync_asset_types value %q", assetType))
	}
	require(len(cfg.Fields) > 0, "market_data.stock_daily.fields must not be empty when enabled")
	if _, enabled := configuredAssetTypes(cfg.SyncAssetTypes)["SECTOR"]; enabled {
		require(len(cfg.SectorFields) > 0, "market_data.stock_daily.sector_fields must not be empty when SECTOR sync is enabled")
	}
}

func validateSecurityMasterRefresh(cfg SecurityMasterRefreshConfig, require func(bool, string)) {
	require(len(cfg.StockFields) > 0, "market_data.security_master.stock_fields must not be empty when enabled")
	require(len(cfg.ETFFields) > 0, "market_data.security_master.etf_fields must not be empty when enabled")
	require(len(cfg.SectorFields) > 0, "market_data.security_master.sector_fields must not be empty when enabled")
	sectorFields := configuredFields(cfg.SectorFields)
	for _, field := range []string{"ts_code", "trade_date", "name", "idx_type"} {
		_, ok := sectorFields[field]
		require(ok, fmt.Sprintf("market_data.security_master.sector_fields must contain %q when enabled", field))
	}
}

func validateHKMarketData(cfg HKMarketDataConfig, domesticSource string, require func(bool, string)) {
	source := strings.ToUpper(strings.TrimSpace(cfg.QuoteSource))
	require(source != "", "market_data.hk.quote_source is required when enabled")
	// Sharing a source would merge the two markets' sessions into one calendar.
	require(source != "TUSHARE" && source != strings.ToUpper(strings.TrimSpace(domesticSource)), "market_data.hk.quote_source must differ from the A-share quote source")
	require(strings.TrimSpace(cfg.BenchmarkTSCode) != "", "market_data.hk.benchmark_ts_code is required when enabled")
	fields := configuredFields(cfg.BasicFields)
	for _, field := range []string{"ts_code", "name", "list_status"} {
		_, ok := fields[field]
		require(ok, fmt.Sprintf("market_data.hk.basic_fields must contain %q when enabled", field))
	}
	require(cfg.TrackDays >= 150, "market_data.hk.track_days must be at least 150 to outlast a 90-session window")
	require(cfg.BackfillDays >= 0 && cfg.BackfillDays <= 60, "market_data.hk.backfill_days must be between 0 and 60")
}

func configuredFields(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[strings.ToLower(strings.TrimSpace(value))] = struct{}{}
	}
	return result
}

func configuredAssetTypes(values []string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[strings.ToUpper(strings.TrimSpace(value))] = struct{}{}
	}
	return result
}

func validateRecommendationPerformance(cfg RecommendationPerformanceConfig, require func(bool, string)) {
	require(len(cfg.Windows) > 0, "evaluation.recommendation_performance.windows must not be empty when enabled")
	seenWindows := make(map[int]struct{}, len(cfg.Windows))
	for _, window := range cfg.Windows {
		require(window > 0, "evaluation.recommendation_performance.windows must contain only positive values")
		_, duplicated := seenWindows[window]
		require(!duplicated, "evaluation.recommendation_performance.windows must not contain duplicates")
		seenWindows[window] = struct{}{}
	}
	require(strings.TrimSpace(cfg.QuoteSource) != "", "evaluation.recommendation_performance.quote_source is required when enabled")
	require(cfg.EntryPriceRule == EntryPriceRuleNextTradeOpen || cfg.EntryPriceRule == EntryPriceRuleFirstOpenAfterPublish,
		"evaluation.recommendation_performance.entry_price_rule must be NEXT_TRADE_OPEN or FIRST_OPEN_AFTER_PUBLISH")
	require(cfg.BasePriceRule == "RECOMMEND_DATE_CLOSE_OR_NEXT_CLOSE", "evaluation.recommendation_performance.base_price_rule must be RECOMMEND_DATE_CLOSE_OR_NEXT_CLOSE")
	require(cfg.WinThresholdRatio > -1 && cfg.WinThresholdRatio < 1, "evaluation.recommendation_performance.win_threshold_ratio must be in (-1,1)")
	require(cfg.MinQuoteCoverageRatio > 0 && cfg.MinQuoteCoverageRatio <= 1, "evaluation.recommendation_performance.min_quote_coverage_ratio must be in (0,1]")
	require(strings.TrimSpace(cfg.CalcVersion) != "", "evaluation.recommendation_performance.calc_version is required when enabled")
	if cfg.BenchmarkTSCode != "" {
		require(tsCodePattern.MatchString(cfg.BenchmarkTSCode), "evaluation.recommendation_performance.benchmark_ts_code must be an upper-case ts_code such as 510300.SH")
	}
	if len(cfg.BenchmarkOptions) > 0 {
		require(cfg.BenchmarkTSCode != "", "evaluation.recommendation_performance.benchmark_options needs benchmark_ts_code")
	}
	seenBenchmarks := map[string]struct{}{cfg.BenchmarkTSCode: {}}
	for _, option := range cfg.BenchmarkOptions {
		require(tsCodePattern.MatchString(option), "evaluation.recommendation_performance.benchmark_options must contain upper-case ts_codes such as 510500.SH")
		_, duplicated := seenBenchmarks[option]
		require(!duplicated, "evaluation.recommendation_performance.benchmark_options must not repeat benchmark_ts_code or each other")
		seenBenchmarks[option] = struct{}{}
	}
	if cfg.AsyncWorker.Enabled {
		require(cfg.AsyncWorker.PollIntervalMS > 0, "evaluation.recommendation_performance.async_worker.poll_interval_ms must be positive when enabled")
		require(cfg.AsyncWorker.ClaimTimeoutMS > 0, "evaluation.recommendation_performance.async_worker.claim_timeout_ms must be positive when enabled")
		require(cfg.AsyncWorker.MaxConcurrentRuns > 0, "evaluation.recommendation_performance.async_worker.max_concurrent_runs must be positive when enabled")
		require(cfg.AsyncWorker.BatchSize > 0, "evaluation.recommendation_performance.async_worker.batch_size must be positive when enabled")
	}
	_, defaultWindowExists := seenWindows[cfg.Ranking.DefaultWindowDays]
	require(defaultWindowExists, "evaluation.recommendation_performance.ranking.default_window_days must be present in windows")
	require(cfg.Ranking.DefaultMinSampleCount >= 0, "evaluation.recommendation_performance.ranking.default_min_sample_count must be zero or positive")
	require(IsRankingSort(cfg.Ranking.DefaultSort), "evaluation.recommendation_performance.ranking.default_sort is unsupported")
}
