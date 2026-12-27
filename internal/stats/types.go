package stats

import (
	"time"

	"finance-sys/internal/domain/db_model"
)

type Filter struct {
	WindowDays     int
	DateFrom       *time.Time
	DateTo         *time.Time
	Market         string
	AssetType      string
	Direction      string
	Status         string
	BloggerID      int64
	BloggerName    string
	TSCode         string
	Symbol         string
	MinSampleCount int
	// MinArticleCount keeps bloggers with at least this many evaluated
	// articles; blogger rankings only.
	MinArticleCount int
	Sort            string
	// Benchmark reprices excess returns on one of the configured benchmark
	// options; empty means the configured default stored with the metrics.
	Benchmark string
	// Source keeps recommendations whose source document came from one
	// ingestion source (see metricSources); empty keeps all.
	Source string
	// PushEligibleOnly leaves out posts of blogger pool accounts that the
	// digests do not count yet (candidates, trials); the top-blogger digest
	// ranks with it.
	PushEligibleOnly bool
	Limit            int
	Offset           int
}

type DocumentReportListFilter struct {
	Query         string
	Status        string
	CreatedFrom   *time.Time
	CreatedBefore *time.Time
	Limit         int
	Offset        int
}

type DocumentReportListItem struct {
	DocumentID            int64      `json:"document_id"`
	Author                string     `json:"author"`
	Institution           string     `json:"institution"`
	Title                 string     `json:"title"`
	FileName              string     `json:"file_name"`
	Status                string     `json:"status"`
	ConfigVersion         int64      `json:"config_version"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
	RecommendDateFrom     *time.Time `json:"recommend_date_from"`
	RecommendDateTo       *time.Time `json:"recommend_date_to"`
	RecommendationCount   int        `json:"recommendation_count"`
	BloggerCount          int        `json:"blogger_count"`
	UntrackableCount      int        `json:"untrackable_count"`
	ExpectedMetricCount   int        `json:"expected_metric_count"`
	ReadyMetricCount      int        `json:"ready_metric_count"`
	PendingMetricCount    int        `json:"pending_metric_count"`
	IncompleteMetricCount int        `json:"incomplete_metric_count"`
	MissingMetricCount    int        `json:"missing_metric_count"`
	ReportStatus          string     `json:"report_status"`
}

type DocumentReportList struct {
	Total      int64                    `json:"total"`
	Page       int                      `json:"page"`
	PageSize   int                      `json:"page_size"`
	TotalPages int                      `json:"total_pages"`
	DataAsOf   *time.Time               `json:"data_as_of"`
	Items      []DocumentReportListItem `json:"items"`
}

type DocumentReportDocument struct {
	DocumentID    int64     `json:"document_id"`
	Author        string    `json:"author"`
	Institution   string    `json:"institution"`
	Title         string    `json:"title"`
	FileName      string    `json:"file_name"`
	Status        string    `json:"status"`
	ConfigVersion int64     `json:"config_version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type DocumentReportWindowMetric struct {
	WindowDays              int        `json:"window_days"`
	Status                  string     `json:"status"`
	ReasonCode              string     `json:"reason_code"`
	ReasonMessage           string     `json:"reason_message"`
	EntryDate               *time.Time `json:"entry_date"`
	EntryPrice              *float64   `json:"entry_price"`
	ExitDate                *time.Time `json:"exit_date"`
	ExitClosePrice          *float64   `json:"exit_close_price"`
	AdjustmentFactor        *float64   `json:"adjustment_factor"`
	DirectionReturnRatio    *float64   `json:"direction_return_ratio"`
	BenchmarkReturnRatio    *float64   `json:"benchmark_return_ratio"`
	ExcessReturnRatio       *float64   `json:"excess_return_ratio"`
	MaxFavorableReturnRatio *float64   `json:"max_favorable_return_ratio"`
	MaxAdverseReturnRatio   *float64   `json:"max_adverse_return_ratio"`
	MaxDrawdownRatio        *float64   `json:"max_drawdown_ratio"`
	WinFlag                 *bool      `json:"win_flag"`
	ExpectedQuoteCount      int        `json:"expected_quote_count"`
	ActualQuoteCount        int        `json:"actual_quote_count"`
	MissingQuoteCount       int        `json:"missing_quote_count"`
	CalcVersion             string     `json:"calc_version"`
	CalculatedAt            *time.Time `json:"calculated_at"`
	Outdated                bool       `json:"outdated"`
}

type DocumentReportCurrentMetric struct {
	Status           string     `json:"status"`
	ReasonCode       string     `json:"reason_code"`
	ReasonMessage    string     `json:"reason_message"`
	EntryDate        *time.Time `json:"entry_date"`
	EntryPrice       *float64   `json:"entry_price"`
	LatestTradeDate  *time.Time `json:"latest_trade_date"`
	LatestClosePrice *float64   `json:"latest_close_price"`
	// AdjustmentFactor is the ex-rights factor from entry to the latest close;
	// the return uses LatestClosePrice multiplied by it.
	AdjustmentFactor     *float64 `json:"adjustment_factor"`
	DirectionReturnRatio *float64 `json:"direction_return_ratio"`
	WinFlag              *bool    `json:"win_flag"`
}

type DocumentReportRecommendation struct {
	RecommendationEventID int64                        `json:"recommendation_event_id"`
	BloggerID             int64                        `json:"blogger_id"`
	BloggerName           string                       `json:"blogger_name"`
	Institution           string                       `json:"institution"`
	TSCode                string                       `json:"ts_code"`
	Symbol                string                       `json:"symbol"`
	SecurityName          string                       `json:"security_name"`
	AssetType             string                       `json:"asset_type"`
	Market                string                       `json:"market"`
	SectorType            string                       `json:"sector_type"`
	Direction             string                       `json:"direction"`
	RecommendDate         time.Time                    `json:"recommend_date"`
	ReferencePrice        float64                      `json:"reference_price"`
	Confidence            float64                      `json:"confidence"`
	RecommendationStatus  string                       `json:"recommendation_status"`
	ParticipationType     string                       `json:"participation_type"`
	Thesis                string                       `json:"thesis"`
	Evidence              []Evidence                   `json:"evidence"`
	Windows               []DocumentReportWindowMetric `json:"windows"`
	Current               DocumentReportCurrentMetric  `json:"current"`
}

type DocumentReportCurrentSummary struct {
	SampleCount       int     `json:"sample_count"`
	EvaluatedCount    int     `json:"evaluated_count"`
	PendingCount      int     `json:"pending_count"`
	IncompleteCount   int     `json:"incomplete_count"`
	WinCount          int     `json:"win_count"`
	WinRate           float64 `json:"win_rate"`
	AvgReturnRatio    float64 `json:"avg_return_ratio"`
	MedianReturnRatio float64 `json:"median_return_ratio"`
	BestReturnRatio   float64 `json:"best_return_ratio"`
	WorstReturnRatio  float64 `json:"worst_return_ratio"`
}

type DocumentReportBloggerGroup struct {
	BloggerID              int64                        `json:"blogger_id"`
	BloggerName            string                       `json:"blogger_name"`
	Institution            string                       `json:"institution"`
	RecommendationCount    int                          `json:"recommendation_count"`
	RecommendationEventIDs []int64                      `json:"recommendation_event_ids"`
	Windows                []WindowSummary              `json:"windows"`
	Current                DocumentReportCurrentSummary `json:"current"`
}

type DocumentReportUntrackableTarget struct {
	ID               int64  `json:"id"`
	RawTarget        string `json:"raw_target"`
	NormalizedTarget string `json:"normalized_target"`
	TargetKind       string `json:"target_kind"`
	ReasonCode       string `json:"reason_code"`
	ReasonMessage    string `json:"reason_message"`
	Source           string `json:"source"`
}

type DocumentReportSummary struct {
	RecommendationCount int                          `json:"recommendation_count"`
	BloggerCount        int                          `json:"blogger_count"`
	UntrackableCount    int                          `json:"untrackable_count"`
	Windows             []WindowSummary              `json:"windows"`
	Current             DocumentReportCurrentSummary `json:"current"`
}

type DocumentReportMethodology struct {
	EntryPriceRule        string  `json:"entry_price_rule"`
	BasePriceRule         string  `json:"base_price_rule"`
	WinThresholdRatio     float64 `json:"win_threshold_ratio"`
	MinQuoteCoverageRatio float64 `json:"min_quote_coverage_ratio"`
}

type DocumentReport struct {
	GeneratedAt        time.Time                         `json:"generated_at"`
	DataAsOf           *time.Time                        `json:"data_as_of"`
	QuoteSource        string                            `json:"quote_source"`
	CalcVersion        string                            `json:"calc_version"`
	Windows            []int                             `json:"windows"`
	Document           DocumentReportDocument            `json:"document"`
	Summary            DocumentReportSummary             `json:"summary"`
	Bloggers           []DocumentReportBloggerGroup      `json:"bloggers"`
	Recommendations    []DocumentReportRecommendation    `json:"recommendations"`
	UntrackableTargets []DocumentReportUntrackableTarget `json:"untrackable_targets"`
	Methodology        DocumentReportMethodology         `json:"methodology"`
}

type Overview struct {
	TotalBloggers             int     `json:"total_bloggers"`
	EvaluatedRecommendations  int     `json:"evaluated_recommendations"`
	PendingRecommendations    int     `json:"pending_recommendations"`
	IncompleteRecommendations int     `json:"incomplete_recommendations"`
	AverageWinRate            float64 `json:"average_win_rate"`
	ArticleWinStats
	AverageReturnRatio float64 `json:"average_return_ratio"`
	BenchmarkStats
}

// BenchmarkStats compares READY samples with the configured benchmark over
// the same entry-to-exit window. Samples whose benchmark window was incomplete
// are left out, so ExcessSampleCount can be below the evaluated count.
type BenchmarkStats struct {
	ExcessSampleCount       int      `json:"excess_sample_count"`
	BeatCount               int      `json:"beat_count"`
	BeatRate                float64  `json:"beat_rate"`
	BeatRateLower           *float64 `json:"beat_rate_lower"`
	BeatRateUpper           *float64 `json:"beat_rate_upper"`
	AvgExcessReturnRatio    float64  `json:"avg_excess_return_ratio"`
	MedianExcessReturnRatio float64  `json:"median_excess_return_ratio"`
	AvgExcessReturnLower    *float64 `json:"avg_excess_return_lower"`
	AvgExcessReturnUpper    *float64 `json:"avg_excess_return_upper"`
	AvgBenchmarkReturnRatio float64  `json:"avg_benchmark_return_ratio"`
}

// WinRateInterval is the 95% Wilson interval of the recommendation win rate;
// both bounds are nil without evaluated samples.
type WinRateInterval struct {
	WinRateLower *float64 `json:"win_rate_lower"`
	WinRateUpper *float64 `json:"win_rate_upper"`
}

// ArticleWinRateInterval is the 95% Wilson interval of the article win rate.
// Ranking by its lower bound puts many winning articles ahead of a few: 18
// of 19 outranks 3 of 3.
type ArticleWinRateInterval struct {
	ArticleWinRateLower *float64 `json:"article_win_rate_lower"`
	ArticleWinRateUpper *float64 `json:"article_win_rate_upper"`
}

// ArticleWinStats is the article-level win rate. Each article is one blogger's
// recommendations inside one source document; see articleWinStats.
type ArticleWinStats struct {
	ArticleCount          int     `json:"article_count"`
	EvaluatedArticleCount int     `json:"evaluated_article_count"`
	ArticleWinCount       int     `json:"article_win_count"`
	ArticleWinRate        float64 `json:"article_win_rate"`
}

type BloggerRankingItem struct {
	Rank            int     `json:"rank"`
	BloggerID       int64   `json:"blogger_id"`
	BloggerName     string  `json:"blogger_name"`
	Institution     string  `json:"institution"`
	SampleCount     int     `json:"sample_count"`
	EvaluatedCount  int     `json:"evaluated_count"`
	PendingCount    int     `json:"pending_count"`
	IncompleteCount int     `json:"incomplete_count"`
	WinCount        int     `json:"win_count"`
	WinRate         float64 `json:"win_rate"`
	WinRateInterval
	ArticleWinStats
	ArticleWinRateInterval
	AvgReturnRatio             float64 `json:"avg_return_ratio"`
	MedianReturnRatio          float64 `json:"median_return_ratio"`
	BestReturnRatio            float64 `json:"best_return_ratio"`
	WorstReturnRatio           float64 `json:"worst_return_ratio"`
	AvgMaxFavorableReturnRatio float64 `json:"avg_max_favorable_return_ratio"`
	AvgMaxAdverseReturnRatio   float64 `json:"avg_max_adverse_return_ratio"`
	AvgMaxDrawdownRatio        float64 `json:"avg_max_drawdown_ratio"`
	PerformanceScore           float64 `json:"performance_score"`
	BenchmarkStats
	// WinRateShrunk and AvgExcessReturnShrunk are empirical Bayes estimates
	// pulled toward the overall level of the filtered bloggers (see
	// BloggerRankingResponse.Shrinkage); the excess one is nil without samples.
	WinRateShrunk         float64  `json:"win_rate_shrunk"`
	AvgExcessReturnShrunk *float64 `json:"avg_excess_return_shrunk"`
}

type BloggerRankingResponse struct {
	WindowDays int                  `json:"window_days"`
	DateFrom   string               `json:"date_from,omitempty"`
	DateTo     string               `json:"date_to,omitempty"`
	Overview   Overview             `json:"overview"`
	Shrinkage  ShrinkageSummary     `json:"shrinkage"`
	Items      []BloggerRankingItem `json:"items"`
}

// ShrinkageSummary describes the priors behind the shrunk estimates. A
// blogger's own record gets half the weight at the *HalfWeightSamples count;
// nil fields mean too few bloggers to estimate.
type ShrinkageSummary struct {
	WinRatePriorMean         *float64 `json:"win_rate_prior_mean"`
	WinRateHalfWeightSamples *float64 `json:"win_rate_half_weight_samples"`
	ExcessPriorMean          *float64 `json:"excess_prior_mean"`
	ExcessBetweenSD          *float64 `json:"excess_between_sd"`
	ExcessWithinSD           *float64 `json:"excess_within_sd"`
	ExcessHalfWeightSamples  *float64 `json:"excess_half_weight_samples"`
}

type WindowSummary struct {
	WindowDays      int     `json:"window_days"`
	SampleCount     int     `json:"sample_count"`
	EvaluatedCount  int     `json:"evaluated_count"`
	PendingCount    int     `json:"pending_count"`
	IncompleteCount int     `json:"incomplete_count"`
	WinCount        int     `json:"win_count"`
	WinRate         float64 `json:"win_rate"`
	WinRateInterval
	AvgReturnRatio             float64 `json:"avg_return_ratio"`
	MedianReturnRatio          float64 `json:"median_return_ratio"`
	BestReturnRatio            float64 `json:"best_return_ratio"`
	WorstReturnRatio           float64 `json:"worst_return_ratio"`
	AvgMaxFavorableReturnRatio float64 `json:"avg_max_favorable_return_ratio"`
	AvgMaxAdverseReturnRatio   float64 `json:"avg_max_adverse_return_ratio"`
	AvgMaxDrawdownRatio        float64 `json:"avg_max_drawdown_ratio"`
	BenchmarkStats
}

// BloggerWindowSummary adds article-level statistics to a blogger's window
// summary. Document reports keep using WindowSummary because one document is a
// single article for each blogger there.
type BloggerWindowSummary struct {
	WindowSummary
	ArticleWinStats
}

type BloggerSummaryResponse struct {
	BloggerID   int64                  `json:"blogger_id"`
	BloggerName string                 `json:"blogger_name"`
	Institution string                 `json:"institution"`
	Windows     []BloggerWindowSummary `json:"windows"`
}

type TimeseriesPoint struct {
	Period         string  `json:"period"`
	WindowDays     int     `json:"window_days"`
	SampleCount    int     `json:"sample_count"`
	EvaluatedCount int     `json:"evaluated_count"`
	PendingCount   int     `json:"pending_count"`
	WinCount       int     `json:"win_count"`
	WinRate        float64 `json:"win_rate"`
	ArticleWinStats
	AvgReturnRatio float64 `json:"avg_return_ratio"`
	BenchmarkStats
}

type BloggerTimeseriesResponse struct {
	BloggerID  int64             `json:"blogger_id"`
	WindowDays int               `json:"window_days"`
	Items      []TimeseriesPoint `json:"items"`
}

type RecommendationPerformanceItem struct {
	RecommendationEventID   int64      `json:"recommendation_event_id"`
	BloggerID               int64      `json:"blogger_id"`
	BloggerName             string     `json:"blogger_name"`
	Institution             string     `json:"institution"`
	SourceDocumentID        int64      `json:"source_document_id"`
	TSCode                  string     `json:"ts_code"`
	Symbol                  string     `json:"symbol"`
	SecurityName            string     `json:"security_name"`
	AssetType               string     `json:"asset_type"`
	Market                  string     `json:"market"`
	Industry                string     `json:"industry"`
	SectorType              string     `json:"sector_type"`
	Direction               string     `json:"direction"`
	RecommendDate           time.Time  `json:"recommend_date"`
	ParticipationType       string     `json:"participation_type"`
	Thesis                  string     `json:"thesis"`
	WindowDays              int        `json:"window_days"`
	Status                  string     `json:"status"`
	ReasonCode              string     `json:"reason_code"`
	ReasonMessage           string     `json:"reason_message"`
	EntryDate               *time.Time `json:"entry_date"`
	EntryPrice              *float64   `json:"entry_price"`
	ExitDate                *time.Time `json:"exit_date"`
	ExitClosePrice          *float64   `json:"exit_close_price"`
	AdjustmentFactor        *float64   `json:"adjustment_factor"`
	DirectionReturnRatio    *float64   `json:"direction_return_ratio"`
	BenchmarkReturnRatio    *float64   `json:"benchmark_return_ratio"`
	ExcessReturnRatio       *float64   `json:"excess_return_ratio"`
	MaxFavorableReturnRatio *float64   `json:"max_favorable_return_ratio"`
	MaxAdverseReturnRatio   *float64   `json:"max_adverse_return_ratio"`
	MaxDrawdownRatio        *float64   `json:"max_drawdown_ratio"`
	WinFlag                 *bool      `json:"win_flag"`
}

type RecommendationPerformanceList struct {
	Total      int64                           `json:"total"`
	WindowDays int                             `json:"window_days"`
	Items      []RecommendationPerformanceItem `json:"items"`
}

type RecommendationWindowReturn struct {
	WindowDays    int      `json:"window_days"`
	Status        string   `json:"status"`
	ReasonCode    string   `json:"reason_code"`
	ReasonMessage string   `json:"reason_message"`
	ReturnRatio   *float64 `json:"return_ratio"`
}

type RecommendationLedgerItem struct {
	RecommendationEventID int64                        `json:"recommendation_event_id"`
	BloggerID             int64                        `json:"blogger_id"`
	BloggerName           string                       `json:"blogger_name"`
	Institution           string                       `json:"institution"`
	TSCode                string                       `json:"ts_code"`
	Symbol                string                       `json:"symbol"`
	SecurityName          string                       `json:"security_name"`
	AssetType             string                       `json:"asset_type"`
	Market                string                       `json:"market"`
	SectorType            string                       `json:"sector_type"`
	Direction             string                       `json:"direction"`
	RecommendDate         time.Time                    `json:"recommend_date"`
	ParticipationType     string                       `json:"participation_type"`
	Thesis                string                       `json:"thesis"`
	Windows               []RecommendationWindowReturn `gorm:"-" json:"windows"`
}

type RecommendationLedgerList struct {
	Total      int64                      `json:"total"`
	Page       int                        `json:"page"`
	PageSize   int                        `json:"page_size"`
	TotalPages int                        `json:"total_pages"`
	Items      []RecommendationLedgerItem `json:"items"`
}

type Evidence struct {
	ChunkIndex int    `json:"chunk_index"`
	Text       string `json:"text"`
}

type RecommendationContext struct {
	RecommendationEventID int64      `json:"recommendation_event_id"`
	BloggerID             int64      `json:"blogger_id"`
	BloggerName           string     `json:"blogger_name"`
	Institution           string     `json:"institution"`
	SourceDocumentID      int64      `json:"source_document_id"`
	DocumentTitle         string     `json:"document_title"`
	DocumentFileName      string     `json:"document_file_name"`
	Symbol                string     `json:"symbol"`
	AssetType             string     `json:"asset_type"`
	Market                string     `json:"market"`
	SectorType            string     `json:"sector_type"`
	Direction             string     `json:"direction"`
	RecommendDate         time.Time  `json:"recommend_date"`
	ReferencePrice        float64    `json:"reference_price"`
	Confidence            float64    `json:"confidence"`
	RecommendationStatus  string     `json:"recommendation_status"`
	ParticipationType     string     `json:"participation_type"`
	Thesis                string     `json:"thesis"`
	Evidence              []Evidence `gorm:"-" json:"evidence"`
}

type RecommendationDetail struct {
	Recommendation RecommendationContext                      `json:"recommendation"`
	Metrics        []db_model.RecommendationEventWindowMetric `json:"metrics"`
}

type PricePoint struct {
	TradeDate  time.Time `json:"trade_date"`
	OpenPrice  float64   `json:"open_price"`
	HighPrice  float64   `json:"high_price"`
	LowPrice   float64   `json:"low_price"`
	ClosePrice float64   `json:"close_price"`
	Volume     float64   `json:"volume"`
	PctChg     float64   `json:"pct_chg"`
}

type PriceMarker struct {
	Type       string     `json:"type"`
	Label      string     `json:"label"`
	TradeDate  *time.Time `json:"trade_date"`
	WindowDays int        `json:"window_days,omitempty"`
}

type PriceSeriesResponse struct {
	RecommendationEventID int64     `json:"recommendation_event_id"`
	TSCode                string    `json:"ts_code"`
	SecurityName          string    `json:"security_name"`
	RecommendDate         time.Time `json:"recommend_date"`
	// Prices are ex-rights adjusted and anchored at AdjustmentAnchorDate (the
	// entry session), so they line up with the evaluation windows.
	PriceAdjustment      string        `json:"price_adjustment"`
	AdjustmentAnchorDate *time.Time    `json:"adjustment_anchor_date"`
	Items                []PricePoint  `json:"items"`
	Markers              []PriceMarker `json:"markers"`
}

type SecurityRankingItem struct {
	Rank                int     `json:"rank"`
	SecurityMasterID    int64   `json:"security_master_id"`
	TSCode              string  `json:"ts_code"`
	Symbol              string  `json:"symbol"`
	SecurityName        string  `json:"security_name"`
	AssetType           string  `json:"asset_type"`
	Market              string  `json:"market"`
	Industry            string  `json:"industry"`
	SectorType          string  `json:"sector_type"`
	RecommendationCount int     `json:"recommendation_count"`
	BloggerCount        int     `json:"blogger_count"`
	EvaluatedCount      int     `json:"evaluated_count"`
	PendingCount        int     `json:"pending_count"`
	WinCount            int     `json:"win_count"`
	WinRate             float64 `json:"win_rate"`
	WinRateInterval
	AvgReturnRatio    float64 `json:"avg_return_ratio"`
	MedianReturnRatio float64 `json:"median_return_ratio"`
	BestReturnRatio   float64 `json:"best_return_ratio"`
	WorstReturnRatio  float64 `json:"worst_return_ratio"`
	BenchmarkStats
}

type SecurityRankingResponse struct {
	WindowDays int                   `json:"window_days"`
	Items      []SecurityRankingItem `json:"items"`
}

// PerformanceMeta tells the console which evaluation windows, ranking
// defaults and benchmark are configured, so no page hard-codes them.
type PerformanceMeta struct {
	Windows               []int    `json:"windows"`
	DefaultWindowDays     int      `json:"default_window_days"`
	DefaultMinSampleCount int      `json:"default_min_sample_count"`
	DefaultSort           string   `json:"default_sort"`
	Sorts                 []string `json:"sorts"`
	BenchmarkTSCode       string   `json:"benchmark_ts_code"`
	BenchmarkName         string   `json:"benchmark_name"`
	// Benchmarks lists the default benchmark first, then the switchable options.
	Benchmarks  []BenchmarkOption `json:"benchmarks"`
	Sources     []SourceOption    `json:"sources"`
	QuoteSource string            `json:"quote_source"`
	CalcVersion string            `json:"calc_version"`
	// EntryPriceRule is how windows buy a recommendation (config
	// NEXT_TRADE_OPEN or FIRST_OPEN_AFTER_PUBLISH), for the console's notes.
	EntryPriceRule string `json:"entry_price_rule"`
}

type BenchmarkOption struct {
	TSCode  string `json:"ts_code"`
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type SourceOption struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

// RankingPersistenceParams sets the rolling predictive test in market trading
// days: rank on outcomes that closed during RankDays sessions, test on
// recommendations entering in the next TestDays sessions, move by StepDays.
type RankingPersistenceParams struct {
	RankDays int
	TestDays int
	StepDays int
}

// RankingPersistenceMetric asks, within one fold, whether ranking bloggers by
// Metric over the ranking period predicts their results in the test period.
type RankingPersistenceMetric struct {
	Metric          string   `json:"metric"`
	BloggerCount    int      `json:"blogger_count"`
	RankCorrelation *float64 `json:"rank_correlation"`
	// SignificanceThreshold is the |correlation| a 5% two-sided test needs.
	SignificanceThreshold *float64 `json:"significance_threshold"`
	TopThirdAfter         *float64 `json:"top_third_after"`
	BottomThirdAfter      *float64 `json:"bottom_third_after"`
	// AllAfter is the test-period mean over every qualifying blogger.
	AllAfter *float64 `json:"all_after"`
}

// RankingPersistenceFold is one ranking period followed by its test period.
// Ranking uses outcomes whose window closed between RankFrom and RankTo, all
// known before TestFrom; the test uses recommendations entering between
// TestFrom and TestTo.
type RankingPersistenceFold struct {
	RankFrom string                     `json:"rank_from"`
	RankTo   string                     `json:"rank_to"`
	TestFrom string                     `json:"test_from"`
	TestTo   string                     `json:"test_to"`
	Metrics  []RankingPersistenceMetric `json:"metrics"`
}

// RankingPersistenceSummary pools one metric over every fold that had enough
// bloggers. CorrelationT and SpreadT are one-sample t statistics across folds,
// compared with TThreshold; overlapping ranking periods make them optimistic.
type RankingPersistenceSummary struct {
	Metric               string   `json:"metric"`
	FoldCount            int      `json:"fold_count"`
	MeanBloggerCount     float64  `json:"mean_blogger_count"`
	MeanCorrelation      *float64 `json:"mean_correlation"`
	CorrelationT         *float64 `json:"correlation_t"`
	TThreshold           *float64 `json:"t_threshold"`
	PositiveShare        *float64 `json:"positive_share"`
	SignificantPositive  int      `json:"significant_positive"`
	SignificantNegative  int      `json:"significant_negative"`
	MeanTopThirdAfter    *float64 `json:"mean_top_third_after"`
	MeanBottomThirdAfter *float64 `json:"mean_bottom_third_after"`
	MeanAllAfter         *float64 `json:"mean_all_after"`
	SpreadT              *float64 `json:"spread_t"`
}

type RankingPersistenceResponse struct {
	WindowDays      int                         `json:"window_days"`
	RankDays        int                         `json:"rank_days"`
	TestDays        int                         `json:"test_days"`
	StepDays        int                         `json:"step_days"`
	MinSampleCount  int                         `json:"min_sample_count"`
	Source          string                      `json:"source"`
	BenchmarkTSCode string                      `json:"benchmark_ts_code"`
	Summaries       []RankingPersistenceSummary `json:"summaries"`
	Folds           []RankingPersistenceFold    `json:"folds"`
}
