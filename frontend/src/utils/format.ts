import type { LabelledParticipationType } from '../api/types'

export function formatPercent(value: number | null | undefined, digits = 1) {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  return `${(value * 100).toFixed(digits)}%`
}

// A 95% interval such as "48%–75%"; "—" when it cannot be computed.
export function formatInterval(lower: number | null | undefined, upper: number | null | undefined, digits = 0) {
  if (lower === null || lower === undefined || upper === null || upper === undefined) return '—'
  return `${formatPercent(lower, digits)}–${formatPercent(upper, digits)}`
}

// An ex-rights factor worth mentioning next to a raw price; 1 means none.
export function adjustmentNote(factor: number | null | undefined) {
  if (factor === null || factor === undefined || Math.abs(factor - 1) < 1e-6) return ''
  return `含除权调整 ×${factor.toFixed(4)}`
}

export function formatNumber(value: number | null | undefined, digits = 2) {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  return new Intl.NumberFormat('zh-CN', { maximumFractionDigits: digits }).format(value)
}

export function formatCurrency(value: string | number | null | undefined, digits = 2) {
  const numeric = typeof value === 'string' ? Number(value) : value
  if (numeric === null || numeric === undefined || Number.isNaN(numeric)) return '—'
  return new Intl.NumberFormat('zh-CN', {
    style: 'currency',
    currency: 'CNY',
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  }).format(numeric)
}

export function formatDate(value: string | null | undefined) {
  if (!value) return '—'
  return value.slice(0, 10)
}

export function formatDateTime(value: string | null | undefined) {
  if (!value) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(value))
}

export function returnTone(value: number | null | undefined) {
  if (value === null || value === undefined) return 'muted'
  if (value > 0) return 'positive'
  if (value < 0) return 'negative'
  return 'neutral'
}

export function truncate(value: string, length = 48) {
  if (!value) return '—'
  return value.length > length ? `${value.slice(0, length)}…` : value
}

export function assetTypeLabel(value: string | null | undefined) {
  const labels: Record<string, string> = { STOCK: 'A 股', A_SHARE: 'A 股', ETF: 'ETF', SECTOR: '板块指数', HK_STOCK: '港股' }
  return labels[(value || '').toUpperCase()] || value || '未分类'
}

// The labelled participation types, strongest commitment first.
export const participationOptions: { key: LabelledParticipationType; label: string }[] = [
  { key: 'BUY', label: '买入' },
  { key: 'HOLD', label: '持有' },
  { key: 'RECOMMEND', label: '推荐' },
  { key: 'WATCH', label: '观察' },
  { key: 'REPORT', label: '研报' },
]

// '' for an unlabelled recommendation, which views leave blank.
export function participationLabel(value: string | null | undefined) {
  return participationOptions.find((option) => option.key === value)?.label || ''
}

export function marketLabel(value: string | null | undefined) {
  const labels: Record<string, string> = { SH: '沪市', SZ: '深市', BJ: '北交所', DC: '东方财富板块', HK: '港股' }
  return labels[(value || '').toUpperCase()] || value || '未知市场'
}

export function sectorTypeLabel(value: string | null | undefined) {
  const labels: Record<string, string> = { CONCEPT: '概念板块', INDUSTRY: '行业板块', REGION: '地域板块' }
  return labels[(value || '').toUpperCase()] || value || '板块指数'
}

export const rankingSortLabels: Record<string, string> = {
  win_rate: '推荐胜率',
  win_rate_lower: '胜率下限（95%）',
  article_win_rate: '文章胜率',
  article_win_rate_lower: '文章胜率下限（95%）',
  avg_return: '平均收益',
  excess_return: '平均超额',
  beat_rate: '跑赢基准比例',
  beat_rate_lower: '跑赢比例下限（95%）',
  sample_count: '样本数',
  performance_score: '综合分',
  win_rate_shrunk: '推荐胜率（收缩估计）',
  excess_return_shrunk: '平均超额（收缩估计）',
}
