package config_test

import (
	"encoding/json"
	"os"
	"testing"

	"finance-sys/internal/config"

	"github.com/stretchr/testify/require"
)

func TestValidateExampleConfig(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	require.NoError(t, config.Validate(&cfg))
}

func TestValidateRecommendationDateMode(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	for _, mode := range []string{"", "PREVIOUS_TRADING_DAY_TO_NOW", "ROLLING_NATURAL_DAYS", "PREVIOUS_CALENDAR_DAY", "typo"} {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.Trading.Decision.RecommendationDateMode = mode
		if mode == "PREVIOUS_CALENDAR_DAY" || mode == "typo" {
			require.ErrorContains(t, config.Validate(&cfg), "recommendation_date_mode")
		} else {
			require.NoError(t, config.Validate(&cfg))
		}
	}
}

func TestValidateRecommendationLookbackDays(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	for _, days := range []int{-1, 0, 1, 5, 365, 366} {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.Trading.Decision.RecommendationLookbackDays = days
		if days < 0 || days > 365 {
			require.ErrorContains(t, config.Validate(&cfg), "trading.decision.recommendation_lookback_days")
		} else {
			require.NoError(t, config.Validate(&cfg))
		}
	}
}

func TestValidateReconciliationConfirmationBounds(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	for _, tc := range []struct {
		name    string
		value   config.TradingReconciliationConfig
		invalid bool
	}{
		{"legacy-defaults", config.TradingReconciliationConfig{}, false},
		{"bounded", config.TradingReconciliationConfig{ValuationMaxAttempts: 5, ValuationRetryIntervalMS: 5000, RefreshTimeoutSeconds: 40}, false},
		{"attempts", config.TradingReconciliationConfig{ValuationMaxAttempts: 6}, true},
		{"negative", config.TradingReconciliationConfig{ValuationMaxAttempts: -1}, true},
		{"interval", config.TradingReconciliationConfig{ValuationRetryIntervalMS: 99}, true},
		{"lease-overrun", config.TradingReconciliationConfig{RefreshTimeoutSeconds: 41}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			require.NoError(t, json.Unmarshal(raw, &cfg))
			cfg.Trading.Reconciliation = tc.value
			if tc.invalid {
				require.Error(t, config.Validate(&cfg))
			} else {
				require.NoError(t, config.Validate(&cfg))
			}
		})
	}
}

func TestValidateRequiresCompleteTestDatabaseConfig(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.DatabaseTest = config.DatabaseConfig{}

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "database_test.dsn is required")
	require.ErrorContains(t, err, "database_test.driver must be mysql")
}

func TestValidateRequiresPDFOCRCommand(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Document.PDFOCR.Command = ""

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "document.pdf_ocr.command is required")
}

func TestValidateRequiresPositiveGlobalProcessingPools(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Processing.OCRMaxConcurrency = 0
	cfg.Processing.LLMMaxConcurrency = 0

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "processing.ocr_max_concurrency must be positive")
	require.ErrorContains(t, err, "processing.llm_max_concurrency must be positive")
}

func TestValidateOpenListSchedulerRequiresConfiguredSource(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Scheduler.Enabled = true
	cfg.Scheduler.OpenListDocumentIngestion.Enabled = true

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "external_documents.openlist must be enabled")
}

func TestValidateOpenListDailyScheduleClock(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	for _, test := range []struct {
		hour, minute int
		wantError    string
	}{
		{5, 0, ""},
		{-1, 0, "scheduler.openlist_document_ingestion.hour"},
		{24, 0, "scheduler.openlist_document_ingestion.hour"},
		{5, -1, "scheduler.openlist_document_ingestion.minute"},
		{5, 60, "scheduler.openlist_document_ingestion.minute"},
	} {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.Scheduler.Enabled = true
		cfg.Scheduler.OpenListDocumentIngestion = config.DailyTaskScheduleConfig{Enabled: true, Hour: test.hour, Minute: test.minute}
		cfg.ExternalDocuments.OpenList.Enabled = true
		cfg.ExternalDocuments.OpenList.Username = "test-reader"
		cfg.ExternalDocuments.OpenList.Password = "test-password"
		err := config.Validate(&cfg)
		if test.wantError == "" {
			require.NoError(t, err)
		} else {
			require.ErrorContains(t, err, test.wantError)
		}
	}
}

func TestValidateAllowsConfiguredLongAgentTimeout(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Agent.Enabled = true
	cfg.Agent.TimeoutMS = 12000001

	require.NoError(t, config.Validate(&cfg))
}

func TestValidateRejectsAgentTimeoutShorterThanLLMTimeout(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Agent.Enabled = true
	cfg.Agent.TimeoutMS = cfg.LLM.TimeoutMS - 1

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "agent.timeout_ms must be at least llm.timeout_ms")
}

func TestValidateAcceptsEqualSharedStreamingBudgets(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Agent.Enabled = true
	cfg.LLM.Stream = true
	cfg.LLM.TimeoutMS = 1000000
	cfg.Agent.TimeoutMS = 1000000
	cfg.Service.HTTP.WriteTimeoutMS = 1000000
	require.NoError(t, config.Validate(&cfg))
}

func TestValidateRejectsLLMExtraHeadersOverridingProtectedHeaders(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.LLM.ExtraHeaders = map[string]string{
		"Authorization": "Bearer wrong",
		"Content-Type":  "text/plain",
	}

	err = config.Validate(&cfg)
	require.Error(t, err)
	require.ErrorContains(t, err, "llm.extra_headers must not override Authorization")
	require.ErrorContains(t, err, "llm.extra_headers must not override Content-Type")
}

func TestValidateMarketDataTushareRequiresEnabledToken(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.MarketData.Enabled = true
	cfg.MarketData.Provider = "tushare"
	cfg.MarketData.Tushare.Enabled = true
	cfg.MarketData.Tushare.Tokens = []config.TushareTokenConfig{
		{Alias: "primary", Token: "", Enabled: true, Weight: 1},
	}

	err = config.Validate(&cfg)
	require.Error(t, err)
	require.ErrorContains(t, err, "market_data.tushare.tokens token is required when token is enabled")
}

func TestValidateMarketDataRequiresTushareWhenEnabled(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.MarketData.Enabled = true
	cfg.MarketData.Provider = "tushare"
	cfg.MarketData.Tushare.Enabled = false

	err = config.Validate(&cfg)
	require.Error(t, err)
	require.ErrorContains(t, err, "market_data.tushare.enabled must be true when market_data.enabled is true")
}

func TestValidateSecurityMasterRequiresDCSectorTypeField(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.MarketData.Enabled = true
	cfg.MarketData.Tushare.Enabled = true
	cfg.MarketData.Tushare.Tokens = []config.TushareTokenConfig{
		{Alias: "primary", Token: "test-token", Enabled: true, Weight: 1},
	}
	cfg.MarketData.SecurityMaster.Enabled = true
	cfg.MarketData.SecurityMaster.SectorFields = []string{"ts_code", "trade_date", "name"}

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, `market_data.security_master.sector_fields must contain "idx_type"`)
}

func TestValidateMarketDataTushareAllowsDuplicateTokenAlias(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.MarketData.Enabled = true
	cfg.MarketData.Provider = "tushare"
	cfg.MarketData.Tushare.Enabled = true
	cfg.MarketData.Tushare.Tokens = []config.TushareTokenConfig{
		{Alias: "primary", Token: "token-a", Enabled: true, Weight: 1},
		{Alias: "primary", Token: "token-b", Enabled: true, Weight: 1},
	}

	err = config.Validate(&cfg)
	require.NoError(t, err)
}

func TestValidateRecommendationPerformanceAcceptsConfiguredWindows(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Evaluation.Enabled = true
	cfg.Evaluation.RecommendationPerformance = config.RecommendationPerformanceConfig{
		Enabled:               true,
		Windows:               []int{5, 10, 30, 90},
		QuoteSource:           "TUSHARE",
		EntryPriceRule:        "NEXT_TRADE_OPEN",
		BasePriceRule:         "RECOMMEND_DATE_CLOSE_OR_NEXT_CLOSE",
		WinThresholdRatio:     0,
		MinQuoteCoverageRatio: 0.9,
		CalcVersion:           "v1",
		AsyncWorker: config.EvaluationWorkerConfig{
			Enabled:           true,
			PollIntervalMS:    500,
			ClaimTimeoutMS:    60000,
			MaxConcurrentRuns: 1,
			BatchSize:         500,
		},
		Ranking: config.EvaluationRankingConfig{
			DefaultWindowDays:     30,
			DefaultMinSampleCount: 5,
			DefaultSort:           "performance_score",
		},
	}

	require.NoError(t, config.Validate(&cfg))

	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = "article_win_rate"
	require.NoError(t, config.Validate(&cfg))

	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = "article_rate"
	require.ErrorContains(t, config.Validate(&cfg), "ranking.default_sort is unsupported")
	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = "article_win_rate"

	cfg.Evaluation.RecommendationPerformance.EntryPriceRule = config.EntryPriceRuleFirstOpenAfterPublish
	require.NoError(t, config.Validate(&cfg))
	cfg.Evaluation.RecommendationPerformance.EntryPriceRule = "SAME_DAY_CLOSE"
	require.ErrorContains(t, config.Validate(&cfg), "entry_price_rule must be NEXT_TRADE_OPEN or FIRST_OPEN_AFTER_PUBLISH")
}

func TestValidateRecommendationPerformanceRejectsDuplicateAndUnknownDefaultWindow(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.Evaluation.Enabled = true
	cfg.Evaluation.RecommendationPerformance.Enabled = true
	cfg.Evaluation.RecommendationPerformance.Windows = []int{5, 5, 10}
	cfg.Evaluation.RecommendationPerformance.QuoteSource = "TUSHARE"
	cfg.Evaluation.RecommendationPerformance.EntryPriceRule = "NEXT_TRADE_OPEN"
	cfg.Evaluation.RecommendationPerformance.BasePriceRule = "RECOMMEND_DATE_CLOSE_OR_NEXT_CLOSE"
	cfg.Evaluation.RecommendationPerformance.MinQuoteCoverageRatio = 0.9
	cfg.Evaluation.RecommendationPerformance.CalcVersion = "v1"
	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultWindowDays = 30
	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = "win_rate"

	err = config.Validate(&cfg)
	require.Error(t, err)
	require.ErrorContains(t, err, "windows must not contain duplicates")
	require.ErrorContains(t, err, "ranking.default_window_days must be present in windows")
}

func TestValidateSchedulerRequiresEnabledWorkersAndValidSchedules(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)

	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	cfg.MarketData.Enabled = true
	cfg.MarketData.Tushare.Enabled = true
	cfg.MarketData.Tushare.Tokens = []config.TushareTokenConfig{
		{Alias: "primary", Token: "test-token", Enabled: true, Weight: 1},
	}
	cfg.MarketData.StockDaily.Enabled = true
	cfg.Evaluation.Enabled = true
	cfg.Evaluation.RecommendationPerformance.Enabled = true
	cfg.Scheduler = config.SchedulerConfig{
		Enabled:        true,
		PollIntervalMS: 1000,
		ClaimTimeoutMS: 8 * 60 * 60 * 1000,
		StockDailyPreviousDay: config.DailyTaskScheduleConfig{
			Enabled: true,
			Hour:    2,
			Minute:  0,
		},
		RecommendationEvaluationRecent: config.DailyTaskScheduleConfig{
			Enabled: true,
			Hour:    4,
			Minute:  0,
		},
	}

	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "market_data.async_worker must be enabled")
	require.ErrorContains(t, err, "evaluation.recommendation_performance.async_worker must be enabled")

	cfg.MarketData.AsyncWorker.Enabled = true
	cfg.Evaluation.RecommendationPerformance.AsyncWorker.Enabled = true
	cfg.Scheduler.RecommendationEvaluationRecent.Hour = 24
	err = config.Validate(&cfg)
	require.ErrorContains(t, err, "scheduler.recommendation_evaluation_recent.hour must be in [0,23]")

	cfg.Scheduler.RecommendationEvaluationRecent.Hour = 4
	require.NoError(t, config.Validate(&cfg))
}

func TestValidateLLMMaxQPS(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	for _, qps := range []float64{-1, 0, 0.5, 4, 1000, 1001} {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.Processing.LLMMaxQPS = qps
		if qps <= 0 || qps > 1000 {
			require.ErrorContains(t, config.Validate(&cfg), "processing.llm_max_qps", "qps=%v", qps)
		} else {
			require.NoError(t, config.Validate(&cfg), "qps=%v", qps)
		}
	}
}

func TestValidateXueqiuDocumentSource(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	load := func() config.Config {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.ExternalDocuments.Xueqiu.Enabled = true
		cfg.Scheduler.Enabled = true
		cfg.Scheduler.XueqiuDocumentIngestion.Enabled = true
		return cfg
	}
	cfg := load()
	require.NoError(t, config.Validate(&cfg))

	for name, mutate := range map[string]func(*config.Config){
		"external_documents.xueqiu.base_url":             func(c *config.Config) { c.ExternalDocuments.Xueqiu.BaseURL = "127.0.0.1:30010" },
		"external_documents.xueqiu.page_size":            func(c *config.Config) { c.ExternalDocuments.Xueqiu.PageSize = 201 },
		"external_documents.xueqiu.max_articles_per_run": func(c *config.Config) { c.ExternalDocuments.Xueqiu.MaxArticlesPerRun = -1 },
		"external_documents.xueqiu.analysis_interval_ms": func(c *config.Config) { c.ExternalDocuments.Xueqiu.AnalysisIntervalMS = -1 },
		"external_documents.xueqiu.analysis_concurrency": func(c *config.Config) { c.ExternalDocuments.Xueqiu.AnalysisConcurrency = 0 },
		"external_documents.xueqiu.ack_by":               func(c *config.Config) { c.ExternalDocuments.Xueqiu.AckBy = " " },
		"external_documents.xueqiu.institution":          func(c *config.Config) { c.ExternalDocuments.Xueqiu.Institution = "" },
		"scheduler.xueqiu_document_ingestion.hour":       func(c *config.Config) { c.Scheduler.XueqiuDocumentIngestion.Hour = 24 },
		"external_documents.xueqiu must be enabled":      func(c *config.Config) { c.ExternalDocuments.Xueqiu.Enabled = false },
	} {
		cfg := load()
		mutate(&cfg)
		require.ErrorContains(t, config.Validate(&cfg), name)
	}
}

func TestValidateTHSDocumentSource(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	load := func() config.Config {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.ExternalDocuments.THS.Enabled = true
		cfg.Scheduler.Enabled = true
		cfg.Scheduler.THSDocumentIngestion.Enabled = true
		return cfg
	}
	cfg := load()
	require.NoError(t, config.Validate(&cfg))
	require.Equal(t, 1, cfg.Scheduler.THSDocumentIngestion.Hour, "the example schedules the THS run at 01:00")
	require.Equal(t, "同花顺", cfg.ExternalDocuments.THS.Institution)

	for name, mutate := range map[string]func(*config.Config){
		"external_documents.ths.base_url":             func(c *config.Config) { c.ExternalDocuments.THS.BaseURL = "127.0.0.1:30013" },
		"external_documents.ths.request_timeout_ms":   func(c *config.Config) { c.ExternalDocuments.THS.RequestTimeoutMS = 0 },
		"external_documents.ths.page_size":            func(c *config.Config) { c.ExternalDocuments.THS.PageSize = 0 },
		"external_documents.ths.max_articles_per_run": func(c *config.Config) { c.ExternalDocuments.THS.MaxArticlesPerRun = -1 },
		"external_documents.ths.analysis_interval_ms": func(c *config.Config) { c.ExternalDocuments.THS.AnalysisIntervalMS = -5 },
		"external_documents.ths.analysis_concurrency": func(c *config.Config) { c.ExternalDocuments.THS.AnalysisConcurrency = 33 },
		"external_documents.ths.ack_by":               func(c *config.Config) { c.ExternalDocuments.THS.AckBy = "" },
		"external_documents.ths.institution":          func(c *config.Config) { c.ExternalDocuments.THS.Institution = " " },
		"scheduler.ths_document_ingestion.minute":     func(c *config.Config) { c.Scheduler.THSDocumentIngestion.Minute = 60 },
		"external_documents.ths must be enabled":      func(c *config.Config) { c.ExternalDocuments.THS.Enabled = false },
	} {
		cfg := load()
		mutate(&cfg)
		require.ErrorContains(t, config.Validate(&cfg), name)
	}

	// A disabled source is not validated, so an empty block is fine.
	cfg = load()
	cfg.ExternalDocuments.THS = config.WireDeskDocumentSourceConfig{}
	cfg.Scheduler.THSDocumentIngestion.Enabled = false
	require.NoError(t, config.Validate(&cfg))
}

func TestValidateEastmoneyDocumentSource(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	load := func() config.Config {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.ExternalDocuments.Eastmoney.Enabled = true
		cfg.Scheduler.Enabled = true
		cfg.Scheduler.EastmoneyDocumentIngestion.Enabled = true
		return cfg
	}
	cfg := load()
	require.NoError(t, config.Validate(&cfg))
	require.Equal(t, 3, cfg.Scheduler.EastmoneyDocumentIngestion.Hour, "the example schedules the Eastmoney run at 03:00")
	require.Equal(t, "东方财富", cfg.ExternalDocuments.Eastmoney.Institution)

	for name, mutate := range map[string]func(*config.Config){
		"external_documents.eastmoney.base_url":             func(c *config.Config) { c.ExternalDocuments.Eastmoney.BaseURL = "127.0.0.1:30015" },
		"external_documents.eastmoney.request_timeout_ms":   func(c *config.Config) { c.ExternalDocuments.Eastmoney.RequestTimeoutMS = 0 },
		"external_documents.eastmoney.page_size":            func(c *config.Config) { c.ExternalDocuments.Eastmoney.PageSize = 0 },
		"external_documents.eastmoney.max_articles_per_run": func(c *config.Config) { c.ExternalDocuments.Eastmoney.MaxArticlesPerRun = -1 },
		"external_documents.eastmoney.analysis_interval_ms": func(c *config.Config) { c.ExternalDocuments.Eastmoney.AnalysisIntervalMS = -5 },
		"external_documents.eastmoney.analysis_concurrency": func(c *config.Config) { c.ExternalDocuments.Eastmoney.AnalysisConcurrency = 33 },
		"external_documents.eastmoney.ack_by":               func(c *config.Config) { c.ExternalDocuments.Eastmoney.AckBy = "" },
		"external_documents.eastmoney.institution":          func(c *config.Config) { c.ExternalDocuments.Eastmoney.Institution = " " },
		"scheduler.eastmoney_document_ingestion.minute":     func(c *config.Config) { c.Scheduler.EastmoneyDocumentIngestion.Minute = 60 },
		"external_documents.eastmoney must be enabled":      func(c *config.Config) { c.ExternalDocuments.Eastmoney.Enabled = false },
	} {
		cfg := load()
		mutate(&cfg)
		require.ErrorContains(t, config.Validate(&cfg), name)
	}

	// A disabled source is not validated, so an empty block is fine.
	cfg = load()
	cfg.ExternalDocuments.Eastmoney = config.WireDeskDocumentSourceConfig{}
	cfg.Scheduler.EastmoneyDocumentIngestion.Enabled = false
	require.NoError(t, config.Validate(&cfg))
}

func exampleConfig(t *testing.T) config.Config {
	t.Helper()
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	var cfg config.Config
	require.NoError(t, json.Unmarshal(raw, &cfg))
	return cfg
}

func TestValidateNotificationsRequireNtfyAndSaneDigests(t *testing.T) {
	cfg := exampleConfig(t)
	cfg.Evaluation.Enabled = true
	cfg.Evaluation.RecommendationPerformance.Enabled = true
	cfg.Notifications.Ntfy = config.NtfyNotificationConfig{Enabled: true, BaseURL: "http://192.168.31.234:30012", Topic: "notify", RequestTimeoutMS: 15000, Priority: 3}
	cfg.Notifications.Consensus = config.ConsensusNotificationConfig{Enabled: true, LookbackDays: 3, MinBloggers: 5, CooldownDays: 7, MaxItems: 15}
	cfg.Notifications.TopBloggers = config.TopBloggerNotificationConfig{Enabled: true, WindowDays: 5, RankingLookbackDays: 30, TopN: 3, MinSampleCount: 1, MinArticleCount: 3, RecommendationLookbackDays: 3, MaxItems: 30}
	cfg.Scheduler.Enabled = true
	cfg.Scheduler.ConsensusNotification = config.DailyTaskScheduleConfig{Enabled: true, Hour: 8, Minute: 30}
	require.NoError(t, config.Validate(&cfg))

	broken := cfg
	broken.Notifications.Ntfy.Enabled = false
	require.ErrorContains(t, config.Validate(&broken), "notifications.ntfy must be enabled when notifications.consensus is enabled")

	broken = cfg
	broken.Notifications.Ntfy.Topic = "no spaces"
	require.ErrorContains(t, config.Validate(&broken), "notifications.ntfy.topic")

	broken = cfg
	broken.Notifications.TopBloggers.WindowDays = 4
	require.ErrorContains(t, config.Validate(&broken), "notifications.top_bloggers.window_days must be one of")

	broken = cfg
	broken.Notifications.TopBloggers.MinArticleCount = 0
	require.ErrorContains(t, config.Validate(&broken), "notifications.top_bloggers.min_article_count must be positive")

	broken = cfg
	broken.Notifications.Consensus.Enabled = false
	require.ErrorContains(t, config.Validate(&broken), "notifications.consensus must be enabled when scheduler.consensus_notification is enabled")
}

func TestValidateCandidateRules(t *testing.T) {
	cfg := exampleConfig(t)
	require.Len(t, cfg.Notifications.CandidateRules.Rules, 3, "the example carries the frozen candidates")
	require.NoError(t, config.Validate(&cfg))

	empty := cfg
	empty.Notifications.CandidateRules = config.CandidateRulesConfig{}
	require.NoError(t, config.Validate(&empty), "no candidates, nothing to check")

	breakRule := func(change func(*config.CandidateRuleConfig)) config.Config {
		broken := cfg
		rules := append([]config.CandidateRuleConfig(nil), cfg.Notifications.CandidateRules.Rules...)
		change(&rules[1])
		broken.Notifications.CandidateRules.Rules = rules
		return broken
	}
	for message, change := range map[string]func(*config.CandidateRuleConfig){
		"key must be unique":                  func(rule *config.CandidateRuleConfig) { rule.Key = "pool_quiet" },
		"key must be 1-40":                    func(rule *config.CandidateRuleConfig) { rule.Key = "Pool Quiet" },
		"base must be pool":                   func(rule *config.CandidateRuleConfig) { rule.Base = "actual" },
		"frozen_from must be YYYY-MM-DD":      func(rule *config.CandidateRuleConfig) { rule.FrozenFrom = "12-14" },
		"must set at least one condition":     func(rule *config.CandidateRuleConfig) { rule.MaxVolumeRatio = nil },
		"max_volume_ratio must be in (0,100]": func(rule *config.CandidateRuleConfig) { zero := 0.0; rule.MaxVolumeRatio = &zero },
		"sources must be ths":                 func(rule *config.CandidateRuleConfig) { rule.Sources = []string{"weibo"} },
		"participation must be BUY":           func(rule *config.CandidateRuleConfig) { rule.Participation = []string{"buy"} },
		"label must be 1-40":                  func(rule *config.CandidateRuleConfig) { rule.Label = " " },
	} {
		broken := breakRule(change)
		require.ErrorContains(t, config.Validate(&broken), message)
	}

	participationOnly := breakRule(func(rule *config.CandidateRuleConfig) {
		rule.MaxVolumeRatio = nil
		rule.Participation = []string{"BUY", "HOLD"}
	})
	require.NoError(t, config.Validate(&participationOnly), "a participation filter is a condition")

	broken := cfg
	broken.Notifications.CandidateRules.WindowDays = 4
	require.ErrorContains(t, config.Validate(&broken), "window_days must be 1, 3, 5 or 10")
	broken = cfg
	broken.Notifications.CandidateRules.MinSignalDays = 1
	require.ErrorContains(t, config.Validate(&broken), "min_signal_days must be in [2,60]")
}

func TestValidateBenchmarkAndRankingSorts(t *testing.T) {
	cfg := exampleConfig(t)
	cfg.Evaluation.Enabled = true
	cfg.Evaluation.RecommendationPerformance.Enabled = true
	require.NoError(t, config.Validate(&cfg))

	cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode = "510300"
	require.ErrorContains(t, config.Validate(&cfg), "benchmark_ts_code")

	cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode = ""
	require.ErrorContains(t, config.Validate(&cfg), "benchmark_options needs benchmark_ts_code")

	cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode = "510300.SH"
	cfg.Evaluation.RecommendationPerformance.BenchmarkOptions = []string{"510500.SH", "510300.SH"}
	require.ErrorContains(t, config.Validate(&cfg), "must not repeat benchmark_ts_code")
	cfg.Evaluation.RecommendationPerformance.BenchmarkOptions = []string{"510500"}
	require.ErrorContains(t, config.Validate(&cfg), "benchmark_options must contain upper-case ts_codes")

	cfg.Evaluation.RecommendationPerformance.BenchmarkOptions = nil
	cfg.Evaluation.RecommendationPerformance.BenchmarkTSCode = ""
	require.NoError(t, config.Validate(&cfg), "an empty benchmark disables excess returns")

	for _, sort := range config.RankingSorts {
		cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = sort
		require.NoError(t, config.Validate(&cfg), sort)
	}
	cfg.Evaluation.RecommendationPerformance.Ranking.DefaultSort = "win_rate_upper"
	require.ErrorContains(t, config.Validate(&cfg), "default_sort is unsupported")
}

func TestValidateOperationAlertsAndDigestDeadline(t *testing.T) {
	cfg := exampleConfig(t)
	cfg.Notifications.Ntfy.BaseURL = "http://127.0.0.1:30012"
	cfg.Notifications.Ntfy.RequestTimeoutMS = 15000
	cfg.Notifications.Alerts = config.OperationAlertConfig{
		Enabled: true, Topic: "financesys-alerts", Priority: 4, CheckIntervalSeconds: 60,
		OpenListCheck:           config.DailyTaskScheduleConfig{Enabled: true, Hour: 7, Minute: 30},
		MarketMissingSpikeRatio: 1.5,
	}
	require.NoError(t, config.Validate(&cfg))

	broken := cfg
	broken.Notifications.Alerts.Topic = cfg.Notifications.Ntfy.Topic
	require.ErrorContains(t, config.Validate(&broken), "notifications.alerts.topic must differ")

	broken = cfg
	broken.Notifications.Alerts.CheckIntervalSeconds = 5
	require.ErrorContains(t, config.Validate(&broken), "check_interval_seconds")

	broken = cfg
	broken.Notifications.Alerts.MarketMissingSpikeRatio = 0.5
	require.ErrorContains(t, config.Validate(&broken), "market_missing_spike_ratio")

	broken = cfg
	broken.Notifications.Alerts.OpenListCheck.Hour = 24
	require.ErrorContains(t, config.Validate(&broken), "notifications.alerts.openlist_check.hour")

	broken = cfg
	broken.Scheduler.Enabled = true
	broken.Scheduler.PollIntervalMS = 1000
	broken.Scheduler.ClaimTimeoutMS = 1000
	broken.Scheduler.NotificationIngestionDeadline = config.DailyTaskScheduleConfig{Enabled: true, Hour: 9, Minute: 60}
	require.ErrorContains(t, config.Validate(&broken), "scheduler.notification_ingestion_deadline.minute")
}

func TestValidateBloggerPool(t *testing.T) {
	raw, err := os.ReadFile("../../configs/example_nacos_config.json")
	require.NoError(t, err)
	load := func() config.Config {
		var cfg config.Config
		require.NoError(t, json.Unmarshal(raw, &cfg))
		cfg.BloggerPool.Enabled = true
		cfg.ExternalDocuments.THS.Enabled = true
		return cfg
	}
	cfg := load()
	require.NoError(t, config.Validate(&cfg), "the example pool settings are valid once enabled")

	for name, tc := range map[string]struct {
		edit    func(*config.Config)
		message string
	}{
		"unknown target desk": {func(c *config.Config) { c.BloggerPool.TargetEnabled["openlist"] = 10 }, "blogger_pool.target_enabled has unknown desk"},
		"weekly below daily":  {func(c *config.Config) { c.BloggerPool.Admission.WeeklyLimitPerSource = 2 }, "weekly_limit_per_source"},
		"report share":        {func(c *config.Config) { c.BloggerPool.Trial.MaxReportShare = 0 }, "blogger_pool.trial.max_report_share"},
		"discovery desk off": {func(c *config.Config) {
			c.BloggerPool.Discovery.Sources = []string{"xueqiu"}
			c.ExternalDocuments.Xueqiu.Enabled = false
		}, "external_documents.xueqiu must be enabled"},
		"weekly weekday": {func(c *config.Config) {
			c.Scheduler.Enabled = true
			c.Scheduler.BloggerPoolReview = config.WeeklyTaskScheduleConfig{Enabled: true, Weekday: 0, Hour: 11, Minute: 30}
		}, "scheduler.blogger_pool_review.weekday"},
		"discovery schedule needs desks": {func(c *config.Config) {
			c.Scheduler.Enabled = true
			c.Scheduler.BloggerPoolDiscovery = config.WeeklyTaskScheduleConfig{Enabled: true, Weekday: 1, Hour: 10}
		}, "blogger_pool.discovery.sources must list a desk"},
		"polling schedule needs desks": {func(c *config.Config) {
			c.Scheduler.Enabled = true
			c.Scheduler.BloggerPoolPolling = config.DailyTaskScheduleConfig{Enabled: true, Hour: 12}
		}, "blogger_pool.polling.sources must list a desk"},
		"polling desk off":   {func(c *config.Config) { c.BloggerPool.Polling.Sources = []string{"eastmoney"} }, "external_documents.eastmoney must be enabled when blogger_pool.polling.sources"},
		"polling desk twice": {func(c *config.Config) { c.BloggerPool.Polling.Sources = []string{"ths", "ths"} }, "blogger_pool.polling.sources lists \"ths\" twice"},
		"polling threshold": {func(c *config.Config) {
			c.BloggerPool.Polling.Sources = []string{"ths"}
			c.BloggerPool.Polling.HighMinRecommendedDocs = 0
		}, "blogger_pool.polling.high_min_recommended_docs"},
		"polling look-back": {func(c *config.Config) {
			c.BloggerPool.Polling.Sources = []string{"ths"}
			c.BloggerPool.Polling.LookbackDays = 91
		}, "blogger_pool.polling.lookback_days"},
	} {
		cfg := load()
		tc.edit(&cfg)
		require.ErrorContains(t, config.Validate(&cfg), tc.message, name)
	}

	cfg = load()
	cfg.Scheduler.Enabled = true
	cfg.BloggerPool.Polling.Sources = []string{"ths"}
	cfg.Scheduler.BloggerPoolPolling = config.DailyTaskScheduleConfig{Enabled: true, Hour: 12}
	require.NoError(t, config.Validate(&cfg), "polling the enabled desk daily is valid")

	cfg = load()
	cfg.BloggerPool.Enabled = false
	cfg.Scheduler.Enabled = true
	cfg.Scheduler.BloggerPoolTrial = config.DailyTaskScheduleConfig{Enabled: true, Hour: 11}
	require.ErrorContains(t, config.Validate(&cfg), "blogger_pool must be enabled when scheduler.blogger_pool_trial is enabled")
}
