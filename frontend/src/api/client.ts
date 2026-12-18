import type {
  BloggerBlacklistRequest,
  BloggerBlacklistResponse,
  BloggerRankingResponse,
  BloggerReport,
  BloggerSummaryResponse,
  BloggerTimeseriesResponse,
  DocumentEvaluationRunResponse,
  DocumentRecord,
  DocumentReport,
  DocumentReportList,
  EvaluationRun,
  OperationsOverview,
  PerformanceMeta,
  PoolAction,
  PoolActionResponse,
  PoolCandidateResponse,
  PoolOverview,
  PoolRunKind,
  PoolSource,
  PoolSyncResponse,
  PriceSeriesResponse,
  RankingPersistenceResponse,
  RecommendationDetail,
  RecommendationLedgerList,
  RecommendationExportReport,
  RecommendationPerformanceList,
  SentimentCrowdingReport,
  SentimentReport,
  SecurityRankingItem,
  SecurityRankingResponse,
  SignalBacktestResponse,
  SignalCandidateReport,
  SignalFeatureReport,
  SignalToday,
  TargetCandidate,
  TargetDecisionRequest,
  TargetDecisionResponse,
  TargetGovernanceOverview,
  TradingDashboard,
} from './types'
import type { PageExportSnapshot, PageReportKind } from '../reports/types'

const API_BASE = import.meta.env.VITE_API_BASE || '/api/v1'

export type Query = Record<string, string | number | boolean | null | undefined>

function queryString(query: Query = {}) {
  const params = new URLSearchParams()
  Object.entries(query).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') params.set(key, String(value))
  })
  const value = params.toString()
  return value ? `?${value}` : ''
}

async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const response = await fetch(`${API_BASE}${path}`, options)
  if (!response.ok) {
    const payload = await response.json().catch(() => ({ error: response.statusText }))
    throw Object.assign(new Error(payload.error || payload.message || `请求失败 (${response.status})`), { status: response.status, code: payload.code })
  }
  return response.json() as Promise<T>
}

export const api = {
  pageExport: (kind: PageReportKind, query: Query = {}, signal?: AbortSignal) => request<PageExportSnapshot>(`${kind === 'trading' ? '/trading/dashboard/report' : `/page-reports/${kind}`}${queryString(query)}`, { signal, cache: 'no-store' }),
  health: async () => {
    const response = await fetch('/healthz')
    if (!response.ok) throw new Error('服务不可用')
    return response.json() as Promise<{ status: string }>
  },
  bloggerRankings: (query: Query) => request<BloggerRankingResponse>(`/bloggers/rankings${queryString(query)}`),
  rankingPersistence: (query: Query) => request<RankingPersistenceResponse>(`/bloggers/ranking-persistence${queryString(query)}`),
  performanceMeta: () => request<PerformanceMeta>('/performance/meta'),
  bloggerSummary: (id: number, query: Query = {}) => request<BloggerSummaryResponse>(`/bloggers/${id}/performance/summary${queryString(query)}`),
  bloggerTimeseries: (id: number, query: Query = {}) => request<BloggerTimeseriesResponse>(`/bloggers/${id}/performance/timeseries${queryString(query)}`),
  bloggerRecommendations: (id: number, query: Query = {}) => request<RecommendationPerformanceList>(`/bloggers/${id}/recommendations/performance${queryString(query)}`),
  recommendations: (query: Query = {}) => request<RecommendationLedgerList>(`/recommendation-performance${queryString(query)}`),
  recommendationExport: (query: Query = {}, signal?: AbortSignal) => request<RecommendationExportReport>(`/recommendation-performance/report${queryString(query)}`, { signal, cache: 'no-store' }),
  recommendationDetail: (id: number) => request<RecommendationDetail>(`/recommendations/${id}/performance`),
  priceSeries: (id: number, query: Query = {}) => request<PriceSeriesResponse>(`/recommendations/${id}/price-series${queryString(query)}`),
  securityRankings: (query: Query = {}) => request<SecurityRankingResponse>(`/securities/rankings${queryString(query)}`),
  securitySummary: (tsCode: string, query: Query = {}) => request<SecurityRankingItem>(`/securities/${encodeURIComponent(tsCode)}/performance/summary${queryString(query)}`),
  securityRecommendations: (tsCode: string, query: Query = {}) => request<RecommendationPerformanceList>(`/securities/${encodeURIComponent(tsCode)}/recommendations/performance${queryString(query)}`),
  tradingDashboard: (query: Query = {}) => request<TradingDashboard>(`/trading/dashboard${queryString(query)}`),
  refreshTradingDashboard: (query: Query = {}) => request<TradingDashboard>(`/trading/dashboard/refresh${queryString(query)}`, { method: 'POST' }),
  evaluationRuns: (query: Query = {}) => request<{ items: EvaluationRun[] }>(`/admin/evaluations/recommendations/runs${queryString(query)}`),
  createEvaluationRun: (payload: Record<string, unknown>) => request<{ run_id: number; status: string; message: string }>('/admin/evaluations/recommendations/runs', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  }),
  documents: () => request<DocumentRecord[]>('/documents'),
  documentReports: (query: Query = {}) => request<DocumentReportList>(`/document-reports${queryString(query)}`),
  documentReport: (id: number) => request<DocumentReport>(`/documents/${id}/report`),
  retryDocumentAnalysis: (id: number, tradeDate = '') => request<{ document_id: number; status: string; plan_count: number; trade_date: string; warning?: string }>(`/documents/${id}/retry-analysis`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(tradeDate ? { trade_date: tradeDate } : {}),
  }),
  createDocumentEvaluationRun: (documentIds: number[], forceRebuild = false) => request<DocumentEvaluationRunResponse>('/documents/evaluation-runs', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ document_ids: documentIds, force_rebuild: forceRebuild }),
  }),
  evaluationRun: (id: number) => request<EvaluationRun>(`/admin/evaluations/recommendations/runs/${id}`),
  uploadDocument: (form: FormData) => request<Record<string, unknown>>('/documents/upload', { method: 'POST', body: form }),
  operationsOverview: (query: Query = {}) => request<OperationsOverview>(`/admin/operations/overview${queryString(query)}`, { cache: 'no-store' }),
  targetGovernance: (query: Query = {}) => request<TargetGovernanceOverview>(`/admin/target-governance${queryString(query)}`, { cache: 'no-store' }),
  searchTargetSecurities: (q: string) => request<{ items: TargetCandidate[] }>(`/admin/target-governance/securities${queryString({ q })}`),
  decideTargets: (payload: TargetDecisionRequest) => request<TargetDecisionResponse>('/admin/target-governance/decisions', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload),
  }),
  bloggerReport: () => request<BloggerReport>('/admin/blogger-report', { cache: 'no-store' }),
  blacklistBloggers: (payload: BloggerBlacklistRequest) => request<BloggerBlacklistResponse>('/admin/blogger-report/blacklist', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload),
  }),
  bloggerPool: () => request<PoolOverview>('/admin/blogger-pool', { cache: 'no-store' }),
  syncBloggerPool: () => request<PoolSyncResponse>('/admin/blogger-pool/sync', { method: 'POST' }),
  poolAction: (action: PoolAction, accountIds: number[], reason = '') => request<PoolActionResponse>('/admin/blogger-pool/actions', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action, account_ids: accountIds, reason }),
  }),
  addPoolCandidates: (items: Array<{ source: PoolSource; user_id: string; screen_name: string }>, note: string) => request<PoolCandidateResponse>('/admin/blogger-pool/candidates', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ items, note }),
  }),
  runBloggerPool: (kind: PoolRunKind) => request<{ task_run_id: number; task_type: number; task_key: string; status: string }>(`/admin/blogger-pool/runs/${kind}`, { method: 'POST' }),
  signalsToday: () => request<SignalToday>('/signals/today', { cache: 'no-store' }),
  signalBacktest: (query: Query = {}) => request<SignalBacktestResponse>(`/signals/backtest${queryString(query)}`),
  signalFeatures: (query: Query = {}) => request<SignalFeatureReport>(`/signals/features${queryString(query)}`),
  signalCandidates: (query: Query = {}) => request<SignalCandidateReport>(`/signals/candidates${queryString(query)}`),
  sentiment: (query: Query = {}) => request<SentimentReport>(`/sentiment${queryString(query)}`),
  sentimentCrowding: (query: Query = {}) => request<SentimentCrowdingReport>(`/sentiment/crowding${queryString(query)}`),
  rerunTaskRun: (id: number) => request<{ task_run_id: number; task_type: number; task_key: string; status: string }>(`/admin/operations/runs/${id}/rerun`, { method: 'POST' }),
}
