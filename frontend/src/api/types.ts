// Article win rate: one blogger's recommendations in one source document form
// an article, which wins when profitable recommendations outnumber losing ones.
export interface ArticleWinStats {
  article_count: number
  evaluated_article_count: number
  article_win_count: number
  article_win_rate: number
}

// READY samples compared with the configured benchmark over the same window;
// samples whose benchmark window was incomplete are left out.
export interface BenchmarkStats {
  excess_sample_count: number
  beat_count: number
  beat_rate: number
  beat_rate_lower: number | null
  beat_rate_upper: number | null
  avg_excess_return_ratio: number
  median_excess_return_ratio: number
  avg_excess_return_lower: number | null
  avg_excess_return_upper: number | null
  avg_benchmark_return_ratio: number
}

// 95% Wilson interval of the recommendation win rate.
export interface WinRateInterval {
  win_rate_lower: number | null
  win_rate_upper: number | null
}

export interface ArticleWinRateInterval {
  article_win_rate_lower: number | null
  article_win_rate_upper: number | null
}

export interface Overview extends ArticleWinStats, BenchmarkStats {
  total_bloggers: number
  evaluated_recommendations: number
  pending_recommendations: number
  incomplete_recommendations: number
  average_win_rate: number
  average_return_ratio: number
}

export interface BloggerRankingItem extends ArticleWinStats, BenchmarkStats, WinRateInterval, ArticleWinRateInterval {
  rank: number
  blogger_id: number
  blogger_name: string
  institution: string
  sample_count: number
  evaluated_count: number
  pending_count: number
  incomplete_count: number
  win_count: number
  win_rate: number
  avg_return_ratio: number
  median_return_ratio: number
  best_return_ratio: number
  worst_return_ratio: number
  avg_max_favorable_return_ratio: number
  avg_max_adverse_return_ratio: number
  avg_max_drawdown_ratio: number
  performance_score: number
  // Empirical Bayes estimates pulled toward the overall level; see BloggerRankingResponse.shrinkage.
  win_rate_shrunk: number
  avg_excess_return_shrunk: number | null
}

// Priors behind the shrunk estimates; *_half_weight_samples is the sample count at
// which a blogger's own record gets half the weight. Null means too few bloggers.
export interface ShrinkageSummary {
  win_rate_prior_mean: number | null
  win_rate_half_weight_samples: number | null
  excess_prior_mean: number | null
  excess_between_sd: number | null
  excess_within_sd: number | null
  excess_half_weight_samples: number | null
}

export interface BloggerRankingResponse {
  window_days: number
  date_from?: string
  date_to?: string
  overview: Overview
  shrinkage: ShrinkageSummary
  items: BloggerRankingItem[]
}

export interface WindowSummary extends BenchmarkStats, WinRateInterval {
  window_days: number
  sample_count: number
  evaluated_count: number
  pending_count: number
  incomplete_count: number
  win_count: number
  win_rate: number
  avg_return_ratio: number
  median_return_ratio: number
  best_return_ratio: number
  worst_return_ratio: number
  avg_max_favorable_return_ratio: number
  avg_max_adverse_return_ratio: number
  avg_max_drawdown_ratio: number
}

export interface BloggerWindowSummary extends WindowSummary, ArticleWinStats {}

export interface BloggerSummaryResponse {
  blogger_id: number
  blogger_name: string
  institution: string
  windows: BloggerWindowSummary[]
}

export interface TimeseriesPoint extends ArticleWinStats, BenchmarkStats {
  period: string
  window_days: number
  sample_count: number
  evaluated_count: number
  pending_count: number
  win_count: number
  win_rate: number
  avg_return_ratio: number
}

export interface BloggerTimeseriesResponse {
  blogger_id: number
  window_days: number
  items: TimeseriesPoint[]
}

export interface RecommendationPerformanceItem {
  recommendation_event_id: number
  blogger_id: number
  blogger_name: string
  institution: string
  source_document_id: number
  ts_code: string
  symbol: string
  security_name: string
  asset_type: string
  market: string
  industry: string
  sector_type: string
  direction: string
  recommend_date: string
  participation_type: ParticipationType
  thesis: string
  window_days: number
  status: MetricStatus
  reason_code: string
  reason_message: string
  entry_date: string | null
  entry_price: number | null
  exit_date: string | null
  exit_close_price: number | null
  adjustment_factor: number | null
  direction_return_ratio: number | null
  benchmark_return_ratio: number | null
  excess_return_ratio: number | null
  max_favorable_return_ratio: number | null
  max_adverse_return_ratio: number | null
  max_drawdown_ratio: number | null
  win_flag: boolean | null
}

export interface RecommendationPerformanceList {
  total: number
  window_days: number
  items: RecommendationPerformanceItem[]
}

export interface RecommendationWindowReturn {
  window_days: number
  status: MetricStatus | ''
  reason_code: string
  reason_message: string
  return_ratio: number | null
}

export interface RecommendationLedgerItem {
  recommendation_event_id: number
  blogger_id: number
  blogger_name: string
  institution: string
  ts_code: string
  symbol: string
  security_name: string
  asset_type: string
  market: string
  sector_type: string
  direction: string
  recommend_date: string
  participation_type: ParticipationType
  thesis: string
  windows: RecommendationWindowReturn[]
}

export interface RecommendationLedgerList {
  total: number
  page: number
  page_size: number
  total_pages: number
  items: RecommendationLedgerItem[]
}

export interface RecommendationExportWindow {
  window_days: number
  sample_count: number
  evaluated_count: number
  pending_count: number
  unavailable_count: number
  rise_count: number
  rise_rate: number | null
  avg_return_ratio: number | null
}

export interface RecommendationExportReport {
  generated_at: string
  data_as_of: string | null
  quote_source: string
  calc_version: string
  filters: Record<string, string>
  total: number
  max_items: number
  blogger_count: number
  security_count: number
  windows: number[]
  summary: RecommendationExportWindow[]
  bloggers: Array<{
    blogger_id: number
    blogger_name: string
    institution: string
    recommendation_count: number
    windows: RecommendationExportWindow[]
  }>
  items: RecommendationLedgerItem[]
}

export type MetricStatus = 'READY' | 'PENDING' | 'INCOMPLETE' | 'NO_SECURITY' | 'UNSUPPORTED' | 'FAILED' | 'NOT_EVALUATED' | 'OUTDATED'

export interface WindowMetric {
  id: number
  recommendation_event_id: number
  blogger_id: number
  security_master_id: number
  ts_code: string
  symbol: string
  security_name: string
  asset_type: string
  market: string
  industry: string
  sector_type: string
  direction: string
  recommend_date: string
  window_days: number
  quote_source: string
  status: MetricStatus
  reason_code: string
  reason_message: string
  base_date: string | null
  base_close_price: number | null
  entry_date: string | null
  entry_price: number | null
  exit_date: string | null
  exit_close_price: number | null
  adjustment_factor: number | null
  expected_quote_count: number
  actual_quote_count: number
  missing_quote_count: number
  raw_return_ratio: number | null
  direction_return_ratio: number | null
  max_favorable_return_ratio: number | null
  max_adverse_return_ratio: number | null
  max_drawdown_ratio: number | null
  win_flag: boolean | null
  best_trade_date: string | null
  worst_trade_date: string | null
  benchmark_ts_code: string
  benchmark_return_ratio: number | null
  excess_return_ratio: number | null
}

export interface RecommendationContext {
  recommendation_event_id: number
  blogger_id: number
  blogger_name: string
  institution: string
  source_document_id: number
  document_title: string
  document_file_name: string
  symbol: string
  asset_type: string
  market: string
  sector_type: string
  direction: string
  recommend_date: string
  reference_price: number
  confidence: number
  recommendation_status: string
  participation_type: ParticipationType
  thesis: string
  evidence: Array<{ chunk_index: number; text: string }>
}

export interface RecommendationDetail {
  recommendation: RecommendationContext
  metrics: WindowMetric[]
}

export interface PricePoint {
  trade_date: string
  open_price: number
  high_price: number
  low_price: number
  close_price: number
  volume: number
  pct_chg: number
}

export interface PriceMarker {
  type: 'recommend' | 'entry' | 'exit' | 'best' | 'worst'
  label: string
  trade_date: string | null
  window_days?: number
}

export interface PriceSeriesResponse {
  recommendation_event_id: number
  ts_code: string
  security_name: string
  recommend_date: string
  // Prices are ex-rights adjusted and anchored at the entry session.
  price_adjustment: string
  adjustment_anchor_date: string | null
  items: PricePoint[]
  markers: PriceMarker[]
}

export interface SecurityRankingItem extends BenchmarkStats, WinRateInterval {
  rank: number
  security_master_id: number
  ts_code: string
  symbol: string
  security_name: string
  asset_type: string
  market: string
  industry: string
  sector_type: string
  recommendation_count: number
  blogger_count: number
  evaluated_count: number
  pending_count: number
  win_count: number
  win_rate: number
  avg_return_ratio: number
  median_return_ratio: number
  best_return_ratio: number
  worst_return_ratio: number
}

export interface SecurityRankingResponse {
  window_days: number
  items: SecurityRankingItem[]
}

export interface PerformanceMeta {
  windows: number[]
  default_window_days: number
  default_min_sample_count: number
  default_sort: string
  sorts: string[]
  benchmark_ts_code: string
  benchmark_name: string
  // The default benchmark first, then the switchable options.
  benchmarks: BenchmarkOption[]
  sources: SourceOption[]
  quote_source: string
  calc_version: string
  // How windows buy a recommendation: NEXT_TRADE_OPEN or FIRST_OPEN_AFTER_PUBLISH.
  entry_price_rule: string
}

export interface BenchmarkOption {
  ts_code: string
  name: string
  default: boolean
}

export interface SourceOption {
  key: string
  label: string
}

export type RankingPersistenceMetricName = 'win_rate' | 'win_rate_shrunk' | 'excess_return' | 'excess_return_shrunk'

export interface RankingPersistenceMetric {
  metric: RankingPersistenceMetricName
  blogger_count: number
  rank_correlation: number | null
  significance_threshold: number | null
  top_third_after: number | null
  bottom_third_after: number | null
  all_after: number | null
}

// One ranking period (outcomes closed between rank_from and rank_to) and the
// test period after it (recommendations entering between test_from and test_to).
export interface RankingPersistenceFold {
  rank_from: string
  rank_to: string
  test_from: string
  test_to: string
  metrics: RankingPersistenceMetric[]
}

export interface RankingPersistenceSummary {
  metric: RankingPersistenceMetricName
  fold_count: number
  mean_blogger_count: number
  mean_correlation: number | null
  correlation_t: number | null
  t_threshold: number | null
  positive_share: number | null
  significant_positive: number
  significant_negative: number
  mean_top_third_after: number | null
  mean_bottom_third_after: number | null
  mean_all_after: number | null
  spread_t: number | null
}

export interface RankingPersistenceResponse {
  window_days: number
  rank_days: number
  test_days: number
  step_days: number
  min_sample_count: number
  source: string
  benchmark_ts_code: string
  summaries: RankingPersistenceSummary[]
  folds: RankingPersistenceFold[]
}

export interface EvaluationRun {
  id: number
  run_type: string
  status: string
  request_params: Record<string, unknown>
  target_event_count: number
  evaluated_event_count: number
  window_metric_count: number
  pending_count: number
  incomplete_count: number
  failed_count: number
  worker_id: string
  queued_at: string
  started_at: string | null
  finished_at: string | null
  error_code: string
  error_message: string
}

export interface DocumentRecord {
  id: number
  title: string
  file_name: string
  status: string
  created_at: string
}

export interface DocumentReportListItem {
  document_id: number
  author: string
  institution: string
  title: string
  file_name: string
  status: string
  config_version: number
  created_at: string
  updated_at: string
  recommend_date_from: string | null
  recommend_date_to: string | null
  recommendation_count: number
  blogger_count: number
  untrackable_count: number
  expected_metric_count: number
  ready_metric_count: number
  pending_metric_count: number
  incomplete_metric_count: number
  missing_metric_count: number
  report_status: string
}

export interface DocumentReportList {
  total: number
  page: number
  page_size: number
  total_pages: number
  data_as_of: string | null
  items: DocumentReportListItem[]
}

export interface DocumentReportWindowMetric {
  window_days: number
  status: MetricStatus
  reason_code: string
  reason_message: string
  entry_date: string | null
  entry_price: number | null
  exit_date: string | null
  exit_close_price: number | null
  adjustment_factor: number | null
  direction_return_ratio: number | null
  benchmark_return_ratio: number | null
  excess_return_ratio: number | null
  max_favorable_return_ratio: number | null
  max_adverse_return_ratio: number | null
  max_drawdown_ratio: number | null
  win_flag: boolean | null
  expected_quote_count: number
  actual_quote_count: number
  missing_quote_count: number
  calc_version: string
  calculated_at: string | null
  outdated: boolean
}

export interface DocumentReportCurrentMetric {
  status: MetricStatus
  reason_code: string
  reason_message: string
  entry_date: string | null
  entry_price: number | null
  latest_trade_date: string | null
  latest_close_price: number | null
  adjustment_factor: number | null
  direction_return_ratio: number | null
  win_flag: boolean | null
}

export interface DocumentReportRecommendation {
  recommendation_event_id: number
  blogger_id: number
  blogger_name: string
  institution: string
  ts_code: string
  symbol: string
  security_name: string
  asset_type: string
  market: string
  sector_type: string
  direction: string
  recommend_date: string
  reference_price: number
  confidence: number
  recommendation_status: string
  participation_type: ParticipationType
  thesis: string
  evidence: Array<{ chunk_index: number; text: string }>
  windows: DocumentReportWindowMetric[]
  current: DocumentReportCurrentMetric
}

export interface DocumentReportCurrentSummary {
  sample_count: number
  evaluated_count: number
  pending_count: number
  incomplete_count: number
  win_count: number
  win_rate: number
  avg_return_ratio: number
  median_return_ratio: number
  best_return_ratio: number
  worst_return_ratio: number
}

export interface DocumentReportBloggerGroup {
  blogger_id: number
  blogger_name: string
  institution: string
  recommendation_count: number
  recommendation_event_ids: number[]
  windows: WindowSummary[]
  current: DocumentReportCurrentSummary
}

export interface DocumentReportUntrackableTarget {
  id: number
  raw_target: string
  normalized_target: string
  target_kind: string
  reason_code: string
  reason_message: string
  source: string
}

export interface DocumentReport {
  generated_at: string
  data_as_of: string | null
  quote_source: string
  calc_version: string
  windows: number[]
  document: {
    document_id: number
    author: string
    institution: string
    title: string
    file_name: string
    status: string
    config_version: number
    created_at: string
    updated_at: string
  }
  summary: {
    recommendation_count: number
    blogger_count: number
    untrackable_count: number
    windows: WindowSummary[]
    current: DocumentReportCurrentSummary
  }
  bloggers: DocumentReportBloggerGroup[]
  recommendations: DocumentReportRecommendation[]
  untrackable_targets: DocumentReportUntrackableTarget[]
  methodology: {
    entry_price_rule: string
    base_price_rule: string
    win_threshold_ratio: number
    min_quote_coverage_ratio: number
  }
}

export interface DocumentEvaluationRunResponse {
  run_id: number
  status: string
  run_type: string
  message: string
  document_count: number
}

export interface TradingDashboardRuntime {
  trading_enabled: boolean
  nacos_kill_switch: boolean
  runtime_kill_switch: boolean
  scheduler_enabled: boolean
  exit_enabled: boolean
  reconciliation_enabled: boolean
  environment: string
  provider: string
  config_version: number
}

export interface TradingDashboardAccount {
  account_id: string
  account_name: string
  nav: string
  balance: string
  available_cash: string
  frozen_cash: string
  market_value: string
  position_ratio: string
  floating_pnl: string
  cumulative_pnl: string
  cumulative_commission: string
  commission_data_status: string
  terminal_state: string
  account_state: string
  snapshot_at: string
  snapshot_age_seconds: number
  snapshot_max_age_seconds: number
  snapshot_stale: boolean
}

export interface TradingDashboardPosition {
  id: number
  symbol: string
  ts_code: string
  security_name: string
  market: string
  asset_type: string
  eastmoney_symbol: string
  volume: number
  available_volume: number
  today_volume: number
  vwap: string
  last_price: string
  market_value: string
  floating_pnl: string
  floating_pnl_ratio: string
  cycle_id: number | null
  cycle_status: string
  stop_loss_price: string
  take_profit_price: string
  holding_trade_days: number
  max_holding_trade_days: number
  exit_reason: string
}

export interface TradingDashboardDailySummary {
  fill_count: number
  buy_count: number
  sell_count: number
  buy_volume: number
  sell_volume: number
  buy_amount: string
  sell_amount: string
  commission: string
  net_cash_flow: string
}

export interface TradingDashboardFill {
  id: number
  trading_order_id: number
  client_order_id: string
  symbol: string
  ts_code: string
  security_name: string
  side: string
  price: string
  volume: number
  amount: string
  commission: string
  commission_status: string
  order_status: string
  traded_at: string
}

export interface TradingDashboardOrder {
  id: number
  client_order_id: string
  symbol: string
  ts_code: string
  security_name: string
  side: string
  order_type: string
  limit_price: string | null
  volume: number
  filled_volume: number
  filled_vwap: string | null
  filled_amount: string
  filled_commission: string
  status: string
  provider_status: string
  error_code: string
  error_message: string
  created_at: string
  submitted_at: string | null
  finished_at: string | null
}

export interface TradingDashboardCycle {
  id: number
  source_recommendation_event_id: number | null
  symbol: string
  ts_code: string
  security_name: string
  status: string
  entry_trade_date: string
  sellable_trade_date: string
  entry_price: string
  initial_volume: number
  current_volume: number
  stop_loss_price: string
  take_profit_price: string
  holding_trade_days: number
  max_holding_trade_days: number
  exit_reason: string
  exit_price: string | null
  realized_pnl: string | null
  realized_pnl_ratio: string | null
  opened_at: string
  closed_at: string | null
}

export interface TradingDashboard {
  refresh_run_id?: number
  trade_date: string
  runtime: TradingDashboardRuntime
  account: TradingDashboardAccount | null
  positions: TradingDashboardPosition[]
  daily_summary: TradingDashboardDailySummary
  fills: TradingDashboardFill[]
  orders: TradingDashboardOrder[]
  position_cycles: TradingDashboardCycle[]
}

export interface OperationPoolStats {
  capacity: number
  in_use: number
  waiting: number
}

export interface OperationScheduleEntry {
  task_type: number
  key: string
  label: string
  group: 'market' | 'ingestion' | 'notification' | 'pool'
  enabled: boolean
  time: string
  // Set for weekly tasks: 1 = Monday … 7 = Sunday.
  weekday?: number
  rerunnable: boolean
}

export interface OperationRun {
  id: number
  task_type: number
  label: string
  task_key: string
  manual: boolean
  status: string
  scheduled_at: string
  started_at: string | null
  finished_at: string | null
  duration_seconds: number | null
  error?: string
  summary: Record<string, string | number | boolean>
}

export interface OperationSourceDay {
  date: string
  discovered: number
  planned: number
  invalid: number
  failed: number
  in_progress: number
}

export interface OperationSource {
  source_type: number
  source: string
  label: string
  days: OperationSourceDay[]
}

export interface DeskStatus {
  source: string
  label: string
  enabled: boolean
  reachable: boolean
  stats?: {
    subscriptions: number
    enabled: number
    articles: number
    pending: number
    acked: number
    next_poll_at: string | null
    last_run_at: string | null
  }
  error?: string
  checked_at: string
}

export interface OpenListStatus {
  enabled: boolean
  latest_date?: string
  latest_file_count: number
  latest_modified_at?: string
  expected_date?: string
  behind: boolean
  error?: string
  checked_at: string
}

export interface OperationMarketSync {
  id: number
  trade_date: string
  trading_day: boolean
  status: string
  missing_count: number
  upserted_count: number
  finished_at: string | null
  error?: string
}

export interface OperationEvaluationRun {
  id: number
  run_type: string
  status: string
  target_event_count: number
  evaluated_event_count: number
  pending_count: number
  incomplete_count: number
  failed_count: number
  started_at: string | null
  finished_at: string | null
  error?: string
}

export interface OperationAlert {
  id: number
  rule: string
  title: string
  body: string
  status: string
  detected_at: string
  sent_at: string | null
  error?: string
}

export interface OperationsOverview {
  generated_at: string
  timezone: string
  days: number
  llm_pool: OperationPoolStats
  llm_max_qps: number
  schedule: OperationScheduleEntry[]
  digest_deadline?: string
  runs: OperationRun[]
  sources: OperationSource[]
  desks: DeskStatus[]
  openlist: OpenListStatus
  market_syncs: OperationMarketSync[]
  evaluation_runs: OperationEvaluationRun[]
  alerts_enabled: boolean
  alert_topic?: string
  alerts: OperationAlert[]
}

// One digest item as pushed or previewed; consensus items carry blogger_count,
// top-blogger items the blogger and the recommendation.
export interface NotificationItem {
  symbol: string
  security_name: string
  blogger_id?: number
  blogger_name?: string
  recommendation_event_id?: number
  recommend_date?: string
  blogger_count?: number
  // Set on an item left out for chasing: its last session before the buy
  // closed at (CLOSED) or touched (TOUCHED) the up limit.
  limit_up?: 'CLOSED' | 'TOUCHED'
}

export interface NotificationBlogger {
  rank: number
  blogger_id: number
  blogger_name: string
  evaluated_count: number
  win_count: number
  win_rate: number
  evaluated_article_count: number
  article_win_count: number
  article_win_rate: number
  article_win_rate_lower: number | null
  beat_rate: number | null
  new_count: number
}

export interface NotificationResult {
  kind: string
  dry_run: boolean
  sent: boolean
  message_id?: string
  skip_reason?: string
  title?: string
  body?: string
  items: NotificationItem[]
  truncated_count: number
  bloggers?: NotificationBlogger[]
  // New items the digest left out for chasing a limit-up; they stay pending.
  limit_up_items?: NotificationItem[]
}

export type SignalTodayStatus = 'SENT' | 'NOTHING_NEW' | 'SKIPPED' | 'WAITING' | 'PREVIEW' | 'FAILED' | 'DISABLED'

export interface SignalTodayEntry {
  kind: 'CONSENSUS' | 'TOP_BLOGGER'
  label: string
  status: SignalTodayStatus
  scheduled_time: string
  run_id?: number
  finished_at?: string
  error?: string
  result?: NotificationResult
}

export interface SignalToday {
  date: string
  generated_at: string
  ingestion_deadline?: string
  entries: SignalTodayEntry[]
}

export interface SignalWindowStats {
  window_days: number
  sample_count: number
  pending_count: number
  missing_count: number
  win_count: number
  win_rate: number | null
  avg_return_ratio: number | null
  median_return_ratio: number | null
  excess_sample_count: number
  avg_excess_return_ratio: number | null
  beat_rate: number | null
}

export interface SignalCurvePoint {
  date: string
  equity: number
  positions: number
}

export interface SignalItemOutcome {
  ts_code: string
  name: string
  entry_date: string
  return_ratio: number | null
  excess_return_ratio: number | null
  benchmark_return_ratio: number | null
  status: 'READY' | 'PENDING' | 'MISSING'
}

export interface SignalDayStats {
  date: string
  item_count: number
  sample_count: number
  avg_return_ratio: number | null
  avg_excess_return_ratio: number | null
  items?: SignalItemOutcome[]
}

export interface SignalGroupReport {
  key: 'actual_consensus' | 'actual_top_blogger' | 'replay_consensus' | 'replay_top_blogger' | 'pool' | 'rule_consensus' | 'rule_top_blogger' | 'rule_pool'
  label: string
  signal_days: number
  item_count: number
  windows: SignalWindowStats[]
  curve: SignalCurvePoint[]
  days: SignalDayStats[]
  // A group cut from another (a candidate rule's) names it and compares with
  // it day by day, one entry per window.
  base_key?: string
  versus?: SignalVersusStats[]
}

export interface SignalVersusStats {
  window_days: number
  day_count: number
  avg_diff: number | null
  diff_lower: number | null
  diff_upper: number | null
}

// How the author takes part in a recommendation, as the extraction labels
// it; '' is unlabelled (analysed before the label existed).
export type ParticipationType = '' | 'BUY' | 'HOLD' | 'RECOMMEND' | 'WATCH' | 'REPORT'
export type LabelledParticipationType = Exclude<ParticipationType, ''>

export type SignalSourceKey = 'ths' | 'eastmoney' | 'xueqiu' | 'openlist' | 'manual'

// A candidate rule: a signal passes only when every set condition holds on
// what was known as it went out.
export interface SignalRule {
  max_pre_return_5d?: number
  max_volume_ratio?: number
  max_bloggers?: number
  first_mention_only?: boolean
  sources?: SignalSourceKey[]
  participation?: LabelledParticipationType[]
}

export interface SignalBacktestParams {
  date_from: string
  date_to: string
  hold_days: number
  top_n: number
  ranking_lookback_days: number
  ranking_window_days: number
  min_article_count: number
  recommendation_lookback_days: number
  min_bloggers: number
  consensus_lookback_days: number
  cooldown_days: number
  consensus_time: string
  top_blogger_time: string
  first_mention_days: number
  // False when the replayed digests and the pool left out chased limit-ups;
  // limit_up_excluded counts what each of those groups left out.
  include_limit_up: boolean
  limit_up_excluded?: Partial<Record<'replay_consensus' | 'replay_top_blogger' | 'pool', number>>
  rule?: SignalRule
}

export interface SignalBacktestResponse {
  params: SignalBacktestParams
  benchmark_ts_code: string
  latest_session: string
  hold_days: number
  windows: number[]
  groups: SignalGroupReport[]
  benchmark_curve: SignalCurvePoint[]
}

export type SignalCandidateStatus = 'NOT_STARTED' | 'COLLECTING' | 'AHEAD' | 'BEHIND' | 'EVEN'

// A pre-registered candidate rule's record since its freeze day; the groups
// are absent until that day comes.
export interface SignalCandidate {
  key: string
  label: string
  base: 'pool' | 'consensus' | 'top_blogger'
  base_label: string
  frozen_from: string
  date_from?: string
  date_to?: string
  rule: SignalRule
  status: SignalCandidateStatus
  signal_days: number
  versus?: SignalVersusStats
  candidate?: Omit<SignalGroupReport, 'key'> & { key: string }
  base_group?: Omit<SignalGroupReport, 'key'> & { key: string }
}

export interface SignalCandidateReport {
  date: string
  window_days: number
  min_signal_days: number
  first_mention_days: number
  benchmark_ts_code?: string
  latest_session?: string
  candidates: SignalCandidate[]
}

export type SignalFeatureAssetType = 'A_SHARE' | 'ETF' | 'SECTOR' | 'HK_STOCK'

// One bucket against every signal. same_day_diff pairs the bucket with all
// signals bought the same session; the pooled averages also carry which days
// the bucket happened to fall on.
export interface SignalFeatureBucket {
  key: string
  label: string
  lower?: number
  upper?: number
  signal_count: number
  day_count: number
  win_count: number
  win_rate: number | null
  win_rate_lower: number | null
  win_rate_upper: number | null
  avg_return_ratio: number | null
  avg_excess_return_ratio: number | null
  same_day_diff: number | null
  same_day_diff_lower: number | null
  same_day_diff_upper: number | null
  first_half_diff: number | null
  second_half_diff: number | null
  stable: boolean
}

export interface SignalFeature {
  key: string
  label: string
  description: string
  multi: boolean
  buckets: SignalFeatureBucket[]
}

export interface SignalFeatureReport {
  date_from: string
  date_to: string
  window_days: number
  asset_type: SignalFeatureAssetType
  benchmark_ts_code: string
  consensus_lookback_days: number
  first_mention_days: number
  ranking_window_days: number
  ranking_lookback_days: number
  split_date: string
  overall: SignalFeatureBucket
  features: SignalFeature[]
}

// The sentiment board: every blogger's long A-share recommendations read as
// one crowd over a look-back, against the same crowd over the baseline.
export interface SentimentStockRef {
  ts_code: string
  name: string
  bloggers: number
}

export interface SentimentIndustry {
  industry: string
  rank: number
  bloggers: number
  share: number
  // null: the baseline had too few active bloggers to compare with.
  baseline_share: number | null
  // null with a baseline share of 0: nobody recommended the industry before.
  heat_ratio: number | null
  stock_count: number
  top_stocks: SentimentStockRef[]
  pre_return_5d: number | null
}

export interface SentimentStock {
  ts_code: string
  name: string
  industry: string
  bloggers: number
  baseline_bloggers: number
  sources: SignalSourceKey[]
  // Bloggers per participation type; "unlabelled" counts those without one.
  participation: Partial<Record<LabelledParticipationType | 'unlabelled', number>>
  pre_return_5d: number | null
  volume_ratio: number | null
}

export interface SentimentSector {
  ts_code: string
  name: string
  sector_type: string
  bloggers: number
  baseline_bloggers: number
}

export interface SentimentDay {
  date: string
  bloggers: number
  pairs: number
  concentration: number | null
}

export interface SentimentReport {
  date: string
  lookback_days: number
  baseline_days: number
  window_from: string
  baseline_from: string
  baseline_to: string
  active_bloggers: number
  baseline_bloggers: number
  pairs: number
  concentration: number | null
  baseline_concentration: number | null
  industries: SentimentIndustry[]
  stocks: SentimentStock[]
  sectors: SentimentSector[]
  timeline: SentimentDay[]
}

// Crowded industries against all industries bought the same session.
export interface SentimentCrowdingReport {
  date_from: string
  date_to: string
  window_days: number
  lookback_days: number
  baseline_days: number
  split_date: string
  overall: SignalFeatureBucket
  features: SignalFeature[]
}

export type BloggerReportSource = 'ths' | 'eastmoney' | 'xueqiu' | 'openlist'
export type BloggerCategory = 'RECOMMENDED' | 'NEVER_RECOMMENDED' | 'UNANALYZED' | 'NO_DOCS'

// One desk account (source + platform user id, kept as text: East Money ids exceed
// JavaScript's safe integers) or OpenList author (user_id is the author name).
export interface BloggerReportRow {
  source: BloggerReportSource
  user_id: string
  name: string
  docs: number
  analyzed_docs: number
  recommended_docs: number
  plan_count: number
  event_count: number
  untrackable_docs: number
  first_article_date?: string
  last_article_date?: string
  category: BloggerCategory
  subscribed: boolean
  enabled: boolean
  followers_count: number | null
  pending_count: number
  profile_url?: string
  blacklisted: boolean
  blacklist_reason?: string
  blacklisted_at?: string
  blacklistable: boolean
}

export interface BloggerReportDesk {
  source: BloggerReportSource
  label: string
  reachable: boolean
  error?: string
  subscriptions: number
  blacklisted: number
}

export interface BloggerBlacklistOperation {
  id: number
  batch_id: string
  source: BloggerReportSource
  user_id: string
  screen_name: string
  reason: string
  status: 'SUCCEEDED' | 'FAILED'
  error_message: string
  created_at: string
}

export interface BloggerReport {
  generated_at: string
  desks: BloggerReportDesk[]
  rows: BloggerReportRow[]
  operations: BloggerBlacklistOperation[]
}

export interface BloggerBlacklistRequest {
  reason: string
  items: Array<{ source: BloggerReportSource; user_id: string; screen_name: string }>
}

export interface BloggerBlacklistSourceResult {
  source: BloggerReportSource
  label: string
  requested: number
  added: number
  already_listed: number
  disabled_subscriptions: number
  acked_pending: number
  error?: string
}

export interface BloggerBlacklistResponse {
  batch_id: string
  results: BloggerBlacklistSourceResult[]
}

export type PoolSource = 'ths' | 'eastmoney' | 'xueqiu'
export type PoolStatus = 'CANDIDATE' | 'VERIFYING' | 'TRIAL' | 'ACTIVE' | 'REJECTED' | 'DROPPED' | 'UNSUBSCRIBED' | 'BLACKLISTED'
export type PoolAction = 'confirm' | 'dismiss' | 'promote' | 'retrial' | 'drop' | 'unsubscribe' | 'reject' | 'requeue'
export type PoolRunKind = 'discovery' | 'admission' | 'trial' | 'review' | 'polling'

export interface PoolRuleHit {
  rule: string
  action: string
  reason: string
}

export interface PoolEvaluation {
  id: number
  kind: 'TRIAL' | 'REVIEW'
  window_from: string
  window_to: string
  docs: number
  analyzed_docs: number
  recommended_docs: number
  event_count: number
  labelled_events: number
  report_events: number
  evaluated_articles: number
  article_wins: number
  win_rate: number | null
  win_rate_lower: number | null
  win_rate_upper: number | null
  pool_median: number | null
  avg_excess: number | null
  report_share: number | null
  last_article_date?: string
  outcome: string
  rules: PoolRuleHit[]
  created_at: string
}

export interface PoolSampleTarget {
  ts_code: string
  name: string
  asset_type: string
  direction: string
  participation_type?: string
  evidence?: string
}

export interface PoolSample {
  id: number
  desk_article_id: number
  status_id: number
  title: string
  url?: string
  published_at: string | null
  text_chars: number
  outcome: 'RECOMMENDED' | 'NONE' | 'FAILED'
  intent_count: number
  target_count: number
  targets: PoolSampleTarget[]
  error?: string
  model?: string
  agent_version?: string
  analyzed_at: string
}

// user_id is text: East Money ids exceed JavaScript's safe integers.
export interface PoolAccount {
  id: number
  source: PoolSource
  source_label: string
  user_id: string
  screen_name: string
  followers_count: number | null
  status: PoolStatus
  status_reason?: string
  status_changed_at: string
  origin: 'LEGACY' | 'DISCOVERY' | 'MANUAL'
  discovered_via?: string
  subscribed_at?: string
  candidate_at?: string
  verified_at?: string
  trial_started_at?: string
  trial_ends_at?: string
  promoted_at?: string
  push_eligible: boolean
  reject_until?: string
  snoozed_until?: string
  proposal_action?: 'UNSUBSCRIBE' | 'BLACKLIST'
  proposal_rule?: string
  proposal_reason?: string
  proposed_at?: string
  note_rule?: string
  evaluation?: PoolEvaluation
  samples?: PoolSample[]
}

export interface PoolDecision {
  id: number
  account_id: number
  source: PoolSource
  user_id: string
  screen_name: string
  account_status: PoolStatus
  action: string
  from_status: string
  to_status: string
  rule: string
  reason: string
  decided_by: string
  desk_error?: string
  created_at: string
}

export interface PoolSourceSummary {
  source: PoolSource
  label: string
  counts: Partial<Record<PoolStatus, number>>
  in_pool: number
  target: number
  below_target: boolean
}

export interface PoolRun {
  id: number
  kind: PoolRunKind
  status: string
  manual: boolean
  scheduled_at: string
  started_at?: string
  finished_at?: string
  error?: string
  output?: Record<string, unknown>
}

export interface PoolWeeklySchedule { enabled: boolean; weekday: number; hour: number; minute: number }
export interface PoolDailySchedule { enabled: boolean; hour: number; minute: number }

export interface PoolSettings {
  enabled: boolean
  window_days: number
  target_enabled: Partial<Record<PoolSource, number>>
  target_tolerance: number
  report_share_min_labelled: number
  admission: { min_followers: number; sample_lookback_days: number; sample_articles: number; daily_limit_per_source: number; weekly_limit_per_source: number; reject_cooldown_days: number }
  trial: { days: number; min_recommended_docs: number; max_report_share: number; min_evaluated_articles: number }
  review: { lookback_days: number; inactive_days: number; never_recommended_min_analyzed: number; poor_min_evaluated_articles: number; report_share_note: number; snooze_days: number }
  discovery: { sources: PoolSource[]; max_requests: number; max_candidates_per_source: number; run_timeout_minutes: number }
  polling: { sources: PoolSource[]; lookback_days: number; high_min_recommended_docs: number; low_min_subscribed_days: number }
}

// One desk's part of the latest poll-priority run (output of a "polling" run).
export interface PoolPollingSource {
  source: PoolSource
  label: string
  high: number
  normal: number
  low: number
  changed: number
  unchanged: number
  missing: number
  skipped?: string
}

export interface PoolOverview {
  generated_at: string
  enabled: boolean
  settings: PoolSettings
  schedule: { discovery: PoolWeeklySchedule; admission: PoolDailySchedule; trial: PoolDailySchedule; review: PoolWeeklySchedule; polling: PoolDailySchedule }
  sources: PoolSourceSummary[]
  proposals: PoolAccount[]
  trials: PoolAccount[]
  candidates: PoolAccount[]
  recent: PoolAccount[]
  notes: PoolAccount[]
  decisions: PoolDecision[]
  runs: PoolRun[]
}

export interface PoolActionResponse {
  action: PoolAction
  items: Array<{ account_id: number; source: PoolSource; user_id: string; screen_name: string; ok: boolean; status: PoolStatus; error?: string }>
  blacklist?: BloggerBlacklistResponse
}

export interface PoolCandidateResponse {
  items: Array<{ source: PoolSource; user_id: string; added: boolean; status: PoolStatus; message?: string }>
}

export interface PoolSyncResponse {
  sources: Array<{ source: PoolSource; label: string; reachable: boolean; error?: string; enabled: number; imported: number; added: number; changed: number }>
}

export type TargetSuggestion = 'RESOLVABLE' | 'UNIQUE' | 'CANDIDATES' | 'NONE'
export type TargetDecisionKind = 'ALIAS' | 'SUPPLEMENTED' | 'NON_TARGET'

export interface TargetCandidate {
  security_master_id: number
  ts_code: string
  name: string
  asset_type: string
  basis: 'NAME' | 'ALIAS' | 'CODE' | 'NAME_PREFIX' | 'NAME_SUFFIX' | 'NAME_CONTAINS' | 'ETF_MANAGER' | 'ETF_INDEX' | 'SECTOR' | 'SEARCH'
  amount?: number
}

export interface TargetGovernanceDecision {
  id: number
  normalized_target: string
  raw_target: string
  decision: TargetDecisionKind
  security_master_id: number | null
  ts_code: string
  security_name: string
  supplement_task_run_id: number | null
  created_at: string
  updated_at: string
}

export interface TargetGroup {
  normalized_target: string
  raw_target: string
  mentions: number
  documents: number
  target_kind: string
  reason_code: string
  decision?: TargetGovernanceDecision
  suggestion: TargetSuggestion
  candidates: TargetCandidate[]
}

export interface TargetSupplementRun {
  id: number
  status: string
  queued_at: string
  finished_at?: string
  error?: string
  output?: { documents: number; supplemented: number; added: number; unchanged: number; failed: number; errors?: string[]; evaluation_run_ids: number[] }
}

export interface TargetGovernanceOverview {
  days: number
  since: string
  groups: TargetGroup[]
  supplements: TargetSupplementRun[]
}

export interface TargetDecisionRequest {
  items: Array<{ normalized_target: string; action: TargetDecisionKind | 'RESET'; security_master_id?: number }>
}

export interface TargetDecisionResponse {
  applied: number
  skipped: Array<{ normalized_target: string; reason: string }>
  documents: number
  supplement_run_id?: number
}
