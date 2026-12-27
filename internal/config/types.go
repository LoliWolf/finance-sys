package config

type Config struct {
	Meta                    MetaConfig              `json:"meta"`
	Service                 ServiceConfig           `json:"service"`
	NacosClient             NacosClientConfig       `json:"nacos_client"`
	Security                SecurityConfig          `json:"security"`
	Logging                 LoggingConfig           `json:"logging"`
	DatabaseProduction      DatabaseConfig          `json:"database"`
	DatabaseTest            DatabaseConfig          `json:"database_test"`
	Database                DatabaseConfig          `json:"-"`
	SelectedDatabaseProfile DatabaseProfile         `json:"-"`
	Processing              ProcessingConfig        `json:"processing"`
	Document                DocumentConfig          `json:"document"`
	ExternalDocuments       ExternalDocumentsConfig `json:"external_documents"`
	LLM                     LLMConfig               `json:"llm"`
	Agent                   AgentConfig             `json:"agent"`
	MarketData              MarketDataConfig        `json:"market_data"`
	Evaluation              EvaluationConfig        `json:"evaluation"`
	Scheduler               SchedulerConfig         `json:"scheduler"`
	Notifications           NotificationsConfig     `json:"notifications"`
	BloggerPool             BloggerPoolConfig       `json:"blogger_pool"`
	Trading                 TradingConfig           `json:"trading"`
	Rules                   RulesConfig             `json:"rules"`
}

type MetaConfig struct {
	AppName       string `json:"app_name"`
	Env           string `json:"env"`
	Timezone      string `json:"timezone"`
	ConfigVersion int64  `json:"config_version"`
}

type ServiceConfig struct {
	HTTP HTTPServerConfig `json:"http"`
}

type HTTPServerConfig struct {
	Host                   string     `json:"host"`
	PortProduction         int        `json:"port"`
	PortTest               int        `json:"port_test"`
	Port                   int        `json:"-"`
	APIPrefix              string     `json:"api_prefix"`
	ReadTimeoutMS          int        `json:"read_timeout_ms"`
	WriteTimeoutMS         int        `json:"write_timeout_ms"`
	IdleTimeoutMS          int        `json:"idle_timeout_ms"`
	ShutdownTimeoutSeconds int        `json:"shutdown_timeout_seconds"`
	MaxHeaderBytes         int        `json:"max_header_bytes"`
	CORS                   CORSConfig `json:"cors"`
}

type CORSConfig struct {
	Enabled      bool     `json:"enabled"`
	AllowOrigins []string `json:"allow_origins"`
}

type NacosClientConfig struct {
	PollIntervalSeconds     int    `json:"poll_interval_seconds"`
	CacheLastGoodConfig     bool   `json:"cache_last_good_config"`
	CacheDir                string `json:"cache_dir"`
	WriteConfigSnapshotToDB bool   `json:"write_config_snapshot_to_db"`
}

type SecurityConfig struct {
	Auth AuthConfig `json:"auth"`
}

type AuthConfig struct {
	Enabled      bool     `json:"enabled"`
	StaticTokens []string `json:"static_tokens"`
	HeaderName   string   `json:"header_name"`
	TokenPrefix  string   `json:"token_prefix"`
}

type LoggingConfig struct {
	Level LogLevel `json:"level"`
}

type DatabaseConfig struct {
	Driver                 DatabaseDriver `json:"driver"`
	DSN                    string         `json:"dsn"`
	MaxOpenConns           int            `json:"max_open_conns"`
	MaxIdleConns           int            `json:"max_idle_conns"`
	ConnMaxLifetimeMinutes int            `json:"conn_max_lifetime_minutes"`
	ConnMaxIdleTimeMinutes int            `json:"conn_max_idle_time_minutes"`
}

// ProcessingConfig controls process-wide resource pools shared by every
// document entry point, including HTTP uploads, historical replay and external
// source ingestion.
type ProcessingConfig struct {
	OCRMaxConcurrency int `json:"ocr_max_concurrency"`
	LLMMaxConcurrency int `json:"llm_max_concurrency"`
	// LLMMaxQPS caps how many document analyses (one model request each, plus
	// the agent's own retries) may start per second across the process. The
	// downstream model gateway rejects sustained rates above 5 QPS.
	LLMMaxQPS float64 `json:"llm_max_qps"`
	// SupplementConcurrency is how many documents a target supplement task
	// analyzes at once (0 means 2). Supplements only start a document while
	// the LLM pool has a free slot and nothing else waits for one, so they
	// fill idle capacity and yield to scheduled ingestion.
	SupplementConcurrency int `json:"supplement_concurrency"`
}

type DocumentConfig struct {
	APIUploadEnabled  bool                 `json:"api_upload_enabled"`
	AutoAnalyzeUpload bool                 `json:"auto_analyze_upload"`
	AllowedExtensions []string             `json:"allowed_extensions"`
	MaxFileSizeMB     int                  `json:"max_file_size_mb"`
	SHA256Dedup       bool                 `json:"sha256_dedup"`
	SourceDefaults    SourceDefaultsConfig `json:"source_defaults"`
	Chunking          ChunkingConfig       `json:"chunking"`
	PDFOCR            PDFOCRConfig         `json:"pdf_ocr"`
	PDFUseOCR         bool                 `json:"-"`
}

type SourceDefaultsConfig struct {
	Author      string `json:"author"`
	Institution string `json:"institution"`
}

type ChunkingConfig struct {
	Enabled      bool `json:"enabled"`
	TargetChars  int  `json:"target_chars"`
	OverlapChars int  `json:"overlap_chars"`
}

type PDFOCRConfig struct {
	Command              string   `json:"command"`
	Args                 []string `json:"args"`
	MinTextChars         int      `json:"min_text_chars"`
	TimeoutMS            int      `json:"timeout_ms"`
	TreatExitCodeOneAsOK bool     `json:"treat_exit_code_one_as_ok"`
}

type ExternalDocumentsConfig struct {
	OpenList OpenListDocumentSourceConfig `json:"openlist"`
	// Xueqiu reads the Xueqiu wire desk (xueqiu-tool).
	Xueqiu WireDeskDocumentSourceConfig `json:"xueqiu"`
	// THS reads the Tonghuashun wire desk (ths-wire-desk).
	THS WireDeskDocumentSourceConfig `json:"ths"`
	// Eastmoney reads the anonymous East Money wire desk.
	Eastmoney WireDeskDocumentSourceConfig `json:"eastmoney"`
}

// WireDeskDocumentSourceConfig reads original posts from a subscription wire
// desk's pending-ACK queue and ACKs them once they are stored. The Xueqiu,
// Tonghuashun and East Money desks share the same API contract.
type WireDeskDocumentSourceConfig struct {
	Enabled bool `json:"enabled"`
	// BaseURL is the wire desk root, e.g. http://127.0.0.1:30010.
	BaseURL string `json:"base_url"`
	// APIToken is sent as a Bearer token when the desk requires one.
	APIToken         string `json:"api_token"`
	Institution      string `json:"institution"`
	RequestTimeoutMS int    `json:"request_timeout_ms"`
	PageSize         int    `json:"page_size"`
	// MaxArticlesPerRun bounds one run; zero drains all pending posts. A
	// positive limit leaves the rest pending for the next run.
	MaxArticlesPerRun int `json:"max_articles_per_run"`
	// AnalysisConcurrency is how many posts are analyzed at once.
	AnalysisConcurrency int `json:"analysis_concurrency"`
	// AnalysisIntervalMS is the minimum gap between two analysis starts of
	// this source.
	AnalysisIntervalMS int    `json:"analysis_interval_ms"`
	AckBy              string `json:"ack_by"`
}

type OpenListDocumentSourceConfig struct {
	Enabled          bool   `json:"enabled"`
	BaseURL          string `json:"base_url"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	RootPath         string `json:"root_path"`
	Institution      string `json:"institution"`
	RequestTimeoutMS int    `json:"request_timeout_ms"`
	ScanLookbackDays int    `json:"scan_lookback_days"`
}

type LLMConfig struct {
	Enabled          bool               `json:"enabled"`
	Provider         LLMProvider        `json:"provider"`
	Endpoint         string             `json:"endpoint"`
	APIKey           string             `json:"api_key"`
	Model            string             `json:"model"`
	Temperature      float64            `json:"temperature"`
	ReasoningEffort  LLMReasoningEffort `json:"reasoning_effort"`
	ExtractionPrompt string             `json:"extraction_prompt"`
	Stream           bool               `json:"stream"`
	TimeoutMS        int                `json:"timeout_ms"`
	MaxRetries       int                `json:"max_retries"`
	ExtraHeaders     map[string]string  `json:"extra_headers"`
}

type AgentConfig struct {
	Enabled                bool              `json:"enabled"`
	Mode                   AgentMode         `json:"mode"`
	Endpoint               string            `json:"endpoint"`
	HealthEndpoint         string            `json:"health_endpoint"`
	InternalAPIBaseURL     string            `json:"internal_api_base_url"`
	Tushare                TushareConfig     `json:"tushare"`
	Observation            ObservationConfig `json:"observation"`
	TimeoutMS              int               `json:"timeout_ms"`
	MaxRetries             int               `json:"max_retries"`
	SchemaVersion          string            `json:"schema_version"`
	Auth                   AgentAuthConfig   `json:"auth"`
	AllowLegacyLLMFallback bool              `json:"allow_legacy_llm_fallback"`
}

type TushareConfig struct {
	Enabled   bool   `json:"enabled"`
	Token     string `json:"token"`
	Endpoint  string `json:"endpoint"`
	TimeoutMS int    `json:"timeout_ms"`
}

type ObservationConfig struct {
	Enabled           bool    `json:"enabled"`
	PersistSuccess    bool    `json:"persist_success"`
	PersistFailure    bool    `json:"persist_failure"`
	PersistToolTraces bool    `json:"persist_tool_traces"`
	ShadowSampleRate  float64 `json:"shadow_sample_rate"`
	MaxTargetsPerRun  int     `json:"max_targets_per_run"`
	MaxJSONBytes      int     `json:"max_json_bytes"`
	RetentionDays     int     `json:"retention_days"`
}

type AgentAuthConfig struct {
	Enabled     bool   `json:"enabled"`
	HeaderName  string `json:"header_name"`
	StaticToken string `json:"static_token"`
}

type MarketDataConfig struct {
	Enabled        bool                        `json:"enabled"`
	Provider       string                      `json:"provider"`
	Tushare        MarketDataTushareConfig     `json:"tushare"`
	AsyncWorker    MarketDataWorkerConfig      `json:"async_worker"`
	SecurityMaster SecurityMasterRefreshConfig `json:"security_master"`
	StockDaily     StockDailySyncConfig        `json:"stock_daily"`
	// HK tracks recommended Hong Kong stocks. Off keeps them out of the
	// security master (the next refresh deactivates them), so they stay
	// untrackable as before.
	HK HKMarketDataConfig `json:"hk"`
}

type HKMarketDataConfig struct {
	Enabled bool `json:"enabled"`
	// QuoteSource labels HK quotes apart from A-share ones, so each market
	// keeps its own trading calendar.
	QuoteSource string `json:"quote_source"`
	// BenchmarkTSCode is a Tushare index_global code (HSI); HK excess returns
	// compare with it, as hk_daily carries no HK ETF.
	BenchmarkTSCode string `json:"benchmark_ts_code"`
	// BasicFields are the hk_basic fields stored in the security master.
	BasicFields []string `json:"basic_fields"`
	// TrackDays keeps syncing a stock this many calendar days after its latest
	// recommendation; it must outlast the longest evaluation window.
	TrackDays int `json:"track_days"`
	// BackfillDays starts a newly tracked stock this many calendar days before
	// its first recommendation.
	BackfillDays int `json:"backfill_days"`
}

type MarketDataTushareConfig struct {
	Enabled         bool                 `json:"enabled"`
	SDKPackage      string               `json:"sdk_package"`
	Tokens          []TushareTokenConfig `json:"tokens"`
	TimeoutMS       int                  `json:"timeout_ms"`
	MaxRetries      int                  `json:"max_retries"`
	TokenCooldownMS int                  `json:"token_cooldown_ms"`
}

type TushareTokenConfig struct {
	Alias   string `json:"alias"`
	Token   string `json:"token"`
	Enabled bool   `json:"enabled"`
	Weight  int    `json:"weight"`
}

type MarketDataWorkerConfig struct {
	Enabled           bool `json:"enabled"`
	PollIntervalMS    int  `json:"poll_interval_ms"`
	ClaimTimeoutMS    int  `json:"claim_timeout_ms"`
	MaxConcurrentRuns int  `json:"max_concurrent_runs"`
	BatchSize         int  `json:"batch_size"`
}

type StockDailySyncConfig struct {
	Enabled                bool     `json:"enabled"`
	SyncAssetTypes         []string `json:"sync_asset_types"`
	Fields                 []string `json:"fields"`
	SectorFields           []string `json:"sector_fields"`
	PreserveRawUnits       bool     `json:"preserve_raw_units"`
	StoreRawContent        bool     `json:"store_raw_content"`
	MissingItemMarkEnabled bool     `json:"missing_item_mark_enabled"`
}

type SecurityMasterRefreshConfig struct {
	Enabled      bool     `json:"enabled"`
	StockFields  []string `json:"stock_fields"`
	ETFFields    []string `json:"etf_fields"`
	SectorFields []string `json:"sector_fields"`
}

type EvaluationConfig struct {
	Enabled                   bool                            `json:"enabled"`
	RecommendationPerformance RecommendationPerformanceConfig `json:"recommendation_performance"`
}

type RecommendationPerformanceConfig struct {
	Enabled     bool   `json:"enabled"`
	Windows     []int  `json:"windows"`
	QuoteSource string `json:"quote_source"`
	// EntryPriceRule is EntryPriceRuleNextTradeOpen or
	// EntryPriceRuleFirstOpenAfterPublish. Changing it changes every window,
	// so CalcVersion must change with it for the evaluation to recompute.
	EntryPriceRule        string  `json:"entry_price_rule"`
	BasePriceRule         string  `json:"base_price_rule"`
	WinThresholdRatio     float64 `json:"win_threshold_ratio"`
	MinQuoteCoverageRatio float64 `json:"min_quote_coverage_ratio"`
	CalcVersion           string  `json:"calc_version"`
	// BenchmarkTSCode prices every window for the excess return; empty
	// disables benchmark comparison.
	BenchmarkTSCode string `json:"benchmark_ts_code"`
	// BenchmarkOptions are extra benchmarks the console may switch to. Stored
	// excess returns stay against BenchmarkTSCode; statistics reprice the same
	// windows on a chosen option at query time.
	BenchmarkOptions []string                `json:"benchmark_options"`
	AsyncWorker      EvaluationWorkerConfig  `json:"async_worker"`
	Ranking          EvaluationRankingConfig `json:"ranking"`
}

type EvaluationWorkerConfig struct {
	Enabled           bool `json:"enabled"`
	PollIntervalMS    int  `json:"poll_interval_ms"`
	ClaimTimeoutMS    int  `json:"claim_timeout_ms"`
	MaxConcurrentRuns int  `json:"max_concurrent_runs"`
	BatchSize         int  `json:"batch_size"`
}

type EvaluationRankingConfig struct {
	DefaultWindowDays     int    `json:"default_window_days"`
	DefaultMinSampleCount int    `json:"default_min_sample_count"`
	DefaultSort           string `json:"default_sort"`
}

// RankingSorts lists the supported blogger ranking sort keys. The *_lower keys
// sort by the lower bound of the 95% Wilson interval so a handful of lucky
// samples cannot outrank a long record; the *_shrunk keys sort by empirical
// Bayes estimates that pull small records toward the overall level.
var RankingSorts = []string{
	"win_rate", "win_rate_lower", "article_win_rate", "article_win_rate_lower", "avg_return",
	"excess_return", "beat_rate", "beat_rate_lower", "sample_count", "performance_score",
	"win_rate_shrunk", "excess_return_shrunk",
}

func IsRankingSort(value string) bool {
	for _, sort := range RankingSorts {
		if value == sort {
			return true
		}
	}
	return false
}

type SchedulerConfig struct {
	Enabled               bool                    `json:"enabled"`
	PollIntervalMS        int                     `json:"poll_interval_ms"`
	ClaimTimeoutMS        int                     `json:"claim_timeout_ms"`
	SecurityMasterRefresh DailyTaskScheduleConfig `json:"security_master_refresh"`
	StockDailyPreviousDay DailyTaskScheduleConfig `json:"stock_daily_previous_day"`
	// RecommendationEvaluationRecent evaluates every recommendation that still
	// has an unfinished window, whatever its recommend date.
	RecommendationEvaluationRecent DailyTaskScheduleConfig `json:"recommendation_evaluation_recent"`
	OpenListDocumentIngestion      DailyTaskScheduleConfig `json:"openlist_document_ingestion"`
	XueqiuDocumentIngestion        DailyTaskScheduleConfig `json:"xueqiu_document_ingestion"`
	THSDocumentIngestion           DailyTaskScheduleConfig `json:"ths_document_ingestion"`
	EastmoneyDocumentIngestion     DailyTaskScheduleConfig `json:"eastmoney_document_ingestion"`
	ConsensusNotification          DailyTaskScheduleConfig `json:"consensus_notification"`
	TopBloggerNotification         DailyTaskScheduleConfig `json:"top_blogger_notification"`
	// HKDailySync fetches the HK sessions since the last one stored for every
	// tracked HK stock, plus the HK benchmark; missed days catch up.
	HKDailySync DailyTaskScheduleConfig `json:"hk_daily_sync"`
	// NotificationIngestionDeadline holds the morning digests back while any
	// of the day's document ingestion runs is still queued or running, but
	// never past this time.
	NotificationIngestionDeadline DailyTaskScheduleConfig `json:"notification_ingestion_deadline"`
	// The blogger pool tasks run in the daytime, clear of the night's
	// ingestion. Discovery and the review run weekly.
	BloggerPoolDiscovery WeeklyTaskScheduleConfig `json:"blogger_pool_discovery"`
	BloggerPoolAdmission DailyTaskScheduleConfig  `json:"blogger_pool_admission"`
	BloggerPoolTrial     DailyTaskScheduleConfig  `json:"blogger_pool_trial"`
	BloggerPoolReview    WeeklyTaskScheduleConfig `json:"blogger_pool_review"`
	BloggerPoolPolling   DailyTaskScheduleConfig  `json:"blogger_pool_polling"`
}

type DailyTaskScheduleConfig struct {
	Enabled bool `json:"enabled"`
	Hour    int  `json:"hour"`
	Minute  int  `json:"minute"`
}

// WeeklyTaskScheduleConfig runs a task once a week; Weekday counts from
// 1 = Monday to 7 = Sunday.
type WeeklyTaskScheduleConfig struct {
	Enabled bool `json:"enabled"`
	Weekday int  `json:"weekday"`
	Hour    int  `json:"hour"`
	Minute  int  `json:"minute"`
}

// BloggerPoolConfig steers the blogger pool of the three desks: admission of
// candidates on sample posts, a trial before an account counts for the
// digests, and a weekly review that only proposes removals.
type BloggerPoolConfig struct {
	Enabled bool `json:"enabled"`
	// WindowDays is the evaluation window whose READY outcomes count (5 for
	// the 5-day article win rate the digests rank by).
	WindowDays int `json:"window_days"`
	// TargetEnabled is the number of enabled subscriptions each desk should
	// keep ("ths", "eastmoney", "xueqiu"); 0 or absent means no target.
	TargetEnabled map[string]int `json:"target_enabled"`
	// TargetTolerance is the share around the target still on target: below
	// it the desk alerts and discovers more, above it discovery pauses.
	TargetTolerance float64 `json:"target_tolerance"`
	// ReportShareMinLabelled is how many labelled recommendations the
	// research-repost (REPORT share) rules need before they apply.
	ReportShareMinLabelled int                        `json:"report_share_min_labelled"`
	Admission              BloggerPoolAdmissionConfig `json:"admission"`
	Trial                  BloggerPoolTrialConfig     `json:"trial"`
	Review                 BloggerPoolReviewConfig    `json:"review"`
	Discovery              BloggerPoolDiscoveryConfig `json:"discovery"`
	Polling                BloggerPoolPollingConfig   `json:"polling"`
}

// BloggerPoolAdmissionConfig: a candidate needs MinFollowers followers and,
// among its SampleArticles newest original posts of the last
// SampleLookbackDays days, one post the extraction resolves to a target.
type BloggerPoolAdmissionConfig struct {
	MinFollowers       int `json:"min_followers"`
	SampleLookbackDays int `json:"sample_lookback_days"`
	SampleArticles     int `json:"sample_articles"`
	// DailyLimitPerSource and WeeklyLimitPerSource bound the candidates
	// verified per desk.
	DailyLimitPerSource  int `json:"daily_limit_per_source"`
	WeeklyLimitPerSource int `json:"weekly_limit_per_source"`
	// Concurrency is how many sample posts are analysed at once, inside the
	// global LLM limit.
	Concurrency int `json:"concurrency"`
	// BaselineWaitSeconds is how long one run waits for a new subscription's
	// first sync before leaving the candidate for the next run.
	BaselineWaitSeconds int `json:"baseline_wait_seconds"`
	// RejectCooldownDays keeps a rejected account from being checked again.
	RejectCooldownDays int `json:"reject_cooldown_days"`
}

// BloggerPoolTrialConfig: after Days, a trial account is promoted when it
// had MinRecommendedDocs articles with recommendations, research reposts
// (participation REPORT) below MaxReportShare of its labelled ones, and - once
// it has MinEvaluatedArticles evaluated articles - an article win rate whose
// upper bound reaches the pool median. Otherwise it is unsubscribed.
type BloggerPoolTrialConfig struct {
	Days                 int     `json:"days"`
	MinRecommendedDocs   int     `json:"min_recommended_docs"`
	MaxReportShare       float64 `json:"max_report_share"`
	MinEvaluatedArticles int     `json:"min_evaluated_articles"`
}

// BloggerPoolReviewConfig drives the weekly review of active accounts over
// the last LookbackDays days. It only proposes: no new article for
// InactiveDays (unsubscribe), NeverRecommendedMinAnalyzed analysed articles
// without a recommendation (blacklist), PoorMinEvaluatedArticles evaluated
// articles whose win-rate upper bound stays below the pool median
// (unsubscribe); a REPORT share from ReportShareNote only tags the account.
// A dismissed proposal stays quiet for SnoozeDays.
type BloggerPoolReviewConfig struct {
	LookbackDays                int     `json:"lookback_days"`
	InactiveDays                int     `json:"inactive_days"`
	NeverRecommendedMinAnalyzed int     `json:"never_recommended_min_analyzed"`
	PoorMinEvaluatedArticles    int     `json:"poor_min_evaluated_articles"`
	ReportShareNote             float64 `json:"report_share_note"`
	SnoozeDays                  int     `json:"snooze_days"`
}

// BloggerPoolDiscoveryConfig asks the listed desks ("ths", "eastmoney",
// "xueqiu") for candidates once a week. A desk discovery run makes at most
// MaxRequests platform requests; at most MaxCandidatesPerSource candidates
// per desk join the admission queue each week, doubled while a desk is
// below its target.
type BloggerPoolDiscoveryConfig struct {
	Sources                []string `json:"sources"`
	MaxRequests            int      `json:"max_requests"`
	MaxCandidatesPerSource int      `json:"max_candidates_per_source"`
	// RunTimeoutMinutes bounds how long the task waits for the desk runs.
	RunTimeoutMinutes int `json:"run_timeout_minutes"`
}

// BloggerPoolPollingConfig sends the listed desks ("ths", "eastmoney",
// "xueqiu") a poll priority for each pool account, so a desk that cannot
// keep up with its schedule polls the valuable accounts more often (high,
// normal and low split the polls 4:2:1). An account with at least
// HighMinRecommendedDocs articles carrying recommendations over the last
// LookbackDays days is high; an active account with none is low once it has
// been subscribed for LowMinSubscribedDays days; the rest, including trials,
// are normal.
type BloggerPoolPollingConfig struct {
	Sources                []string `json:"sources"`
	LookbackDays           int      `json:"lookback_days"`
	HighMinRecommendedDocs int      `json:"high_min_recommended_docs"`
	LowMinSubscribedDays   int      `json:"low_min_subscribed_days"`
}

// NotificationsConfig pushes research digests to the self-hosted ntfy topic.
// Each digest only lists items that were not pushed before.
type NotificationsConfig struct {
	Ntfy        NtfyNotificationConfig       `json:"ntfy"`
	Consensus   ConsensusNotificationConfig  `json:"consensus"`
	TopBloggers TopBloggerNotificationConfig `json:"top_bloggers"`
	Alerts      OperationAlertConfig         `json:"alerts"`
	// CandidateRules are filters proposed for the digests, tracked on the
	// signal page before any push changes. They send nothing.
	CandidateRules CandidateRulesConfig `json:"candidate_rules"`
}

// CandidateRulesConfig pre-registers candidate filters: each is judged only
// on signals from its FrozenFrom day on, which its thresholds were not chosen
// with. A rule whose conditions change needs a new key and a new FrozenFrom,
// or its record mixes two rules.
type CandidateRulesConfig struct {
	// WindowDays is the holding period the verdict reads (1, 3, 5 or 10).
	WindowDays int `json:"window_days"`
	// MinSignalDays is how many signal days with closed windows the verdict
	// waits for.
	MinSignalDays int                   `json:"min_signal_days"`
	Rules         []CandidateRuleConfig `json:"rules"`
}

// CandidateRuleConfig is one candidate: the digest group it filters and the
// conditions a signal must meet, read as of its push.
type CandidateRuleConfig struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Base is the replayed group it filters: pool (every new recommendation),
	// consensus or top_blogger.
	Base string `json:"base"`
	// FrozenFrom is the first signal day of its record, YYYY-MM-DD.
	FrozenFrom string `json:"frozen_from"`
	// MaxPreReturn5D keeps signals whose last 5 sessions before the entry
	// rose less than this ratio.
	MaxPreReturn5D *float64 `json:"max_pre_return_5d,omitempty"`
	// MaxVolumeRatio keeps signals whose last session before the entry
	// traded below this multiple of the 20 sessions before it.
	MaxVolumeRatio *float64 `json:"max_volume_ratio,omitempty"`
	// MaxBloggers keeps symbols at most this many bloggers recommended over
	// the consensus look-back; 0 sets no cap.
	MaxBloggers int `json:"max_bloggers,omitempty"`
	// FirstMentionOnly keeps symbols nobody had recommended in the 30 days
	// before the consensus look-back.
	FirstMentionOnly bool `json:"first_mention_only,omitempty"`
	// Sources keeps symbols recommended through one of these sources: ths,
	// eastmoney, xueqiu, openlist or manual.
	Sources []string `json:"sources,omitempty"`
	// Participation keeps symbols with a recommendation of one of these
	// participation types over the consensus look-back: BUY, HOLD,
	// RECOMMEND, WATCH or REPORT. Recommendations analysed before the label
	// existed are unlabelled, so frozen_from must not predate it.
	Participation []string `json:"participation,omitempty"`
}

type NtfyNotificationConfig struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"base_url"`
	Topic   string `json:"topic"`
	// LinkBaseURL is the web console address used for tap-through links;
	// empty sends messages without links.
	LinkBaseURL      string `json:"link_base_url"`
	RequestTimeoutMS int    `json:"request_timeout_ms"`
	Priority         int    `json:"priority"`
}

// OperationAlertConfig publishes operational problems (failed or missed runs,
// desks that stop answering, a missing upstream OpenList directory) to their
// own topic on the digest ntfy server. Every alert is sent once.
type OperationAlertConfig struct {
	Enabled              bool   `json:"enabled"`
	Topic                string `json:"topic"`
	Priority             int    `json:"priority"`
	CheckIntervalSeconds int    `json:"check_interval_seconds"`
	// OpenListCheck is when the previous trading day's OpenList directory is
	// expected to exist.
	OpenListCheck DailyTaskScheduleConfig `json:"openlist_check"`
	// MarketMissingSpikeRatio flags a stock daily sync whose missing-item count
	// exceeds the median of the previous seven syncs by this factor; suspended
	// stocks and unlisted fund codes make some missing items normal.
	MarketMissingSpikeRatio float64 `json:"market_missing_spike_ratio"`
}

// ConsensusNotificationConfig pushes symbols that at least MinBloggers distinct
// bloggers recommended long within the last LookbackDays natural days. A pushed
// symbol is not pushed again for CooldownDays.
type ConsensusNotificationConfig struct {
	Enabled      bool `json:"enabled"`
	LookbackDays int  `json:"lookback_days"`
	MinBloggers  int  `json:"min_bloggers"`
	CooldownDays int  `json:"cooldown_days"`
	MaxItems     int  `json:"max_items"`
	// ExcludeLimitUp leaves out A shares whose last session before the buy
	// closed at or touched the up limit (chasing, 追涨). They are not
	// recorded as pushed, so a later push can still carry them.
	ExcludeLimitUp bool `json:"exclude_limit_up"`
}

// TopBloggerNotificationConfig ranks bloggers by win rate in the WindowDays
// evaluation window over recommendations from the last RankingLookbackDays
// natural days, then pushes the new long recommendations of the TopN.
type TopBloggerNotificationConfig struct {
	Enabled             bool `json:"enabled"`
	WindowDays          int  `json:"window_days"`
	RankingLookbackDays int  `json:"ranking_lookback_days"`
	TopN                int  `json:"top_n"`
	MinSampleCount      int  `json:"min_sample_count"`
	// MinArticleCount is the number of articles with evaluated results a
	// blogger needs before the article win rate can rank them.
	MinArticleCount            int `json:"min_article_count"`
	RecommendationLookbackDays int `json:"recommendation_lookback_days"`
	MaxItems                   int `json:"max_items"`
	// ExcludeLimitUp leaves out A shares whose last session before the buy
	// closed at or touched the up limit (chasing, 追涨). The recommendation
	// stays undelivered, so a later push can still carry it.
	ExcludeLimitUp bool `json:"exclude_limit_up"`
}

type TradingConfig struct {
	Enabled        bool                        `json:"enabled"`
	Environment    string                      `json:"environment"`
	Provider       string                      `json:"provider"`
	AllowLive      bool                        `json:"allow_live"`
	KillSwitch     bool                        `json:"kill_switch"`
	Agent          TradingAgentConfig          `json:"agent"`
	Decision       TradingDecisionConfig       `json:"decision"`
	Risk           TradingRiskConfig           `json:"risk"`
	Execution      TradingExecutionConfig      `json:"execution"`
	Exit           TradingExitConfig           `json:"exit"`
	Bridge         TradingBridgeConfig         `json:"bridge"`
	Eastmoney      TradingEastmoneyConfig      `json:"eastmoney"`
	Reconciliation TradingReconciliationConfig `json:"reconciliation"`
	Scheduler      TradingSchedulerConfig      `json:"scheduler"`
	Calendar       TradingCalendarConfig       `json:"calendar"`
	UAT            TradingUATConfig            `json:"uat"`
}

// The published calendar is market data with explicit provenance and coverage.
// A date outside coverage is unknown, never an inferred trading day.
type TradingCalendarConfig struct {
	Source       string   `json:"source"`
	Version      string   `json:"version"`
	CoverageFrom string   `json:"coverage_from"`
	CoverageTo   string   `json:"coverage_to"`
	OpenDates    []string `json:"open_dates"`
}

// Temporary, symbol-scoped simulation acceptance; does not confer VERIFIED.
type TradingUATConfig struct {
	Enabled   bool     `json:"enabled"`
	Key       string   `json:"key"`
	Symbols   []string `json:"symbols"`
	ExpiresAt string   `json:"expires_at"`
	MaxOrders int      `json:"max_orders"`
}

type TradingAgentConfig struct {
	Enabled        bool   `json:"enabled"`
	Endpoint       string `json:"endpoint"`
	HealthEndpoint string `json:"health_endpoint"`
	TimeoutMS      int    `json:"timeout_ms"`
	MaxRetries     int    `json:"max_retries"`
	SchemaVersion  string `json:"schema_version"`
	InternalToken  string `json:"internal_token"`
}

type TradingDecisionConfig struct {
	Provider                    string  `json:"provider"`
	StrategyName                string  `json:"strategy_name"`
	StrategyVersion             string  `json:"strategy_version"`
	ToolContractVersion         string  `json:"tool_contract_version"`
	MinRecommendationConfidence float64 `json:"min_recommendation_confidence"`
	RecommendationDateMode      string  `json:"recommendation_date_mode"`     // Empty defaults to WEEK_NATURAL_DAYS: 7 Chinese calendar dates including today.
	RecommendationLookbackDays  int     `json:"recommendation_lookback_days"` // Only used by ROLLING_NATURAL_DAYS; 0 defaults to 5.
	MinBloggerSampleCount       int     `json:"min_blogger_sample_count"`
	MinBloggerWinRate           float64 `json:"min_blogger_win_rate"`
	MaxCandidatesPerRun         int     `json:"max_candidates_per_run"`
	MaxIntentsPerRun            int     `json:"max_intents_per_run"`
	MaxCandidateScan            int     `json:"max_candidate_scan"`        // 0 defaults to 5000; overflow fails the whole decision.
	SelectionStrategy           string  `json:"selection_strategy"`        // Empty defaults to TREND_PULLBACK_V1.
	BenchmarkSymbol             string  `json:"benchmark_symbol"`          // Empty defaults to 510300.SH.
	MaxEntryExtensionRatio      float64 `json:"max_entry_extension_ratio"` // 0 defaults to .05 above MA5.
	MaxATRRatio                 float64 `json:"max_atr_ratio"`             // 0 defaults to .08.
}

type TradingRiskConfig struct {
	Version                 string   `json:"version"`
	AllowedAssetTypes       []string `json:"allowed_asset_types"`
	AllowedMarkets          []string `json:"allowed_markets"`
	AllowedBoards           []string `json:"allowed_boards"`
	AllowedSides            []string `json:"allowed_sides"`
	TradingRuleVersion      string   `json:"trading_rule_version"`
	ExcludeNoPriceLimit     bool     `json:"exclude_no_price_limit_period"`
	MaxTotalPositionRatio   float64  `json:"max_total_position_ratio"`
	MaxSymbolPositionRatio  float64  `json:"max_symbol_position_ratio"`
	MaxSingleOrderRatio     float64  `json:"max_single_order_ratio"`
	MaxPositionCount        int      `json:"max_position_count"`
	MaxNewOrdersPerDay      int      `json:"max_new_orders_per_day"`
	MaxDailyTurnoverRatio   float64  `json:"max_daily_turnover_ratio"`
	DailyLossKillRatio      float64  `json:"daily_loss_kill_ratio"`
	MaxPriceDeviationRatio  float64  `json:"max_price_deviation_ratio"`
	MinCashReserveRatio     float64  `json:"min_cash_reserve_ratio"`
	IntentCooldownTradeDays int      `json:"intent_cooldown_trade_days"`
	MaxSnapshotAgeSeconds   int      `json:"max_snapshot_age_seconds"`
}

type TradingExecutionConfig struct {
	DefaultOrderType             string `json:"default_order_type"`
	AllowMarketOrder             bool   `json:"allow_market_order"`
	CommandPollIntervalMS        int    `json:"command_poll_interval_ms"`
	CommandClaimTimeoutMS        int    `json:"command_claim_timeout_ms"`
	DispatchTimeoutMS            int    `json:"dispatch_timeout_ms"`
	DispatchMaxRetries           int    `json:"dispatch_max_retries"`
	CancelOpenOrdersAtSessionEnd bool   `json:"cancel_open_orders_at_session_end"`
}

type TradingExitConfig struct {
	Enabled                bool    `json:"enabled"`
	StopLossRatio          float64 `json:"stop_loss_ratio"`
	TakeProfitRatio        float64 `json:"take_profit_ratio"`
	MaxHoldingTradeDays    int     `json:"max_holding_trade_days"`
	MonitorIntervalSeconds int     `json:"monitor_interval_seconds"`
	SellLimitDiscountRatio float64 `json:"sell_limit_discount_ratio"`
}

type TradingBridgeConfig struct {
	BaseURL           string                  `json:"base_url"`
	CallbackURL       string                  `json:"callback_url"`
	HealthPath        string                  `json:"health_path"`
	RequestTimeoutMS  int                     `json:"request_timeout_ms"`
	ExpectedAccountID string                  `json:"expected_account_id"`
	StrategyID        string                  `json:"strategy_id"`
	SimulationOnly    bool                    `json:"simulation_only"`
	HMAC              TradingBridgeHMACConfig `json:"hmac"`
	TLS               TradingBridgeTLSConfig  `json:"tls"`
}

type TradingBridgeHMACConfig struct {
	KeyID               string `json:"key_id"`
	Secret              string `json:"secret"`
	MaxClockSkewSeconds int    `json:"max_clock_skew_seconds"`
	NonceTTLSeconds     int    `json:"nonce_ttl_seconds"`
}

type TradingBridgeTLSConfig struct {
	Verify   bool   `json:"verify"`
	CAFile   string `json:"ca_file"`
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

type TradingEastmoneyConfig struct {
	Token                string                      `json:"token"`
	StrategyID           string                      `json:"strategy_id"`
	ExpectedAccountID    string                      `json:"expected_account_id"`
	Mode                 string                      `json:"mode"`
	MaxSubscribedSymbols int                         `json:"max_subscribed_symbols"`
	SQLitePath           string                      `json:"sqlite_path"`
	TokenHealth          TradingTokenHealthConfig    `json:"token_health"`
	HistoricalData       TradingHistoricalDataConfig `json:"historical_data"`
	AccountPolicy        TradingAccountPolicyConfig  `json:"account_policy"`
}

type TradingTokenHealthConfig struct {
	ProbeIntervalSeconds        int   `json:"probe_interval_seconds"`
	TransientFailureThreshold   int   `json:"transient_failure_threshold"`
	InvalidTokenErrorCodes      []int `json:"invalid_token_error_codes"`
	AuthServiceErrorCodes       []int `json:"auth_service_error_codes"`
	KillOnInvalidToken          bool  `json:"kill_on_invalid_token"`
	RequireRestartAfterRotation bool  `json:"require_restart_after_rotation"`
}

type TradingHistoricalDataConfig struct {
	BulkBackfillEnabled        bool `json:"bulk_backfill_enabled"`
	MaxRecordsPerRequest       int  `json:"max_records_per_request"`
	MaxWaitTimeSeconds         int  `json:"max_wait_time_seconds"`
	LocalCacheEnabled          bool `json:"local_cache_enabled"`
	ProviderDailyQuotaVerified bool `json:"provider_daily_quota_verified"`
}

type TradingAccountPolicyConfig struct {
	MaxActiveAccounts                 int      `json:"max_active_accounts"`
	AllowedAccountIDs                 []string `json:"allowed_account_ids"`
	VerifiedBoards                    []string `json:"verified_boards"`
	ProviderAccountLimitVerified      bool     `json:"provider_account_limit_verified"`
	MaxSimulationStrategiesPerAccount int      `json:"max_simulation_strategies_per_account"`
}

type TradingReconciliationConfig struct {
	Enabled                   bool `json:"enabled"`
	IntervalSeconds           int  `json:"interval_seconds"`
	RefreshTimeoutSeconds     int  `json:"refresh_timeout_seconds"`
	ValuationMaxAttempts      int  `json:"valuation_max_attempts"`      // 0 uses 3; includes the initial snapshot.
	ValuationRetryIntervalMS  int  `json:"valuation_retry_interval_ms"` // 0 uses 1000.
	AutoRepairMissingEvents   bool `json:"auto_repair_missing_events"`
	AutoRepairMissingFills    bool `json:"auto_repair_missing_fills"`
	KillOnMoneyOrPositionDiff bool `json:"kill_on_money_or_position_diff"`
}

type TradingSchedulerConfig struct {
	Enabled           bool                    `json:"enabled"`
	Preflight         DailyTaskScheduleConfig `json:"preflight"`
	PreOpenDecision   DailyTaskScheduleConfig `json:"pre_open_decision"`
	MorningWindow     TradingSessionWindow    `json:"morning_window"`
	AfternoonWindow   TradingSessionWindow    `json:"afternoon_window"`
	MorningCancel     DailyTaskScheduleConfig `json:"morning_cancel"`
	AfternoonCancel   DailyTaskScheduleConfig `json:"afternoon_cancel"`
	EndOfDayReconcile DailyTaskScheduleConfig `json:"end_of_day_reconcile"`
}

type TradingSessionWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type RulesConfig struct {
	Version              string       `json:"version"`
	Strategy             RuleStrategy `json:"strategy"`
	TradeDateOffsetDays  int          `json:"trade_date_offset_days"`
	MaxPositionPct       float64      `json:"max_position_pct"`
	DefaultStopLossPct   float64      `json:"default_stop_loss_pct"`
	DefaultTakeProfitPct float64      `json:"default_take_profit_pct"`
	MinConfidence        float64      `json:"min_confidence"`
}
