import type { SignalRule, SignalSourceKey } from '../api/types'
import { formatPercent, participationLabel } from './format'

export const signalSourceOptions: { key: SignalSourceKey; label: string }[] = [
  { key: 'ths', label: '同花顺' },
  { key: 'eastmoney', label: '东方财富' },
  { key: 'xueqiu', label: '雪球' },
  { key: 'openlist', label: 'OpenList' },
  { key: 'manual', label: '手动上传' },
]

// The candidate rule in words, condition by condition; '' for no rule.
export function signalRuleText(rule: SignalRule | undefined, firstMentionDays: number) {
  if (!rule) return ''
  const parts: string[] = []
  if (rule.max_pre_return_5d !== undefined) parts.push(`买入前 5 日涨幅低于 ${formatPercent(rule.max_pre_return_5d, 0)}`)
  if (rule.max_volume_ratio !== undefined) parts.push(`放量低于 ${rule.max_volume_ratio} 倍`)
  if (rule.max_bloggers) parts.push(`近期推荐人数不超过 ${rule.max_bloggers} 位`)
  if (rule.first_mention_only) parts.push(`首次提及（此前 ${firstMentionDays} 天无人推荐）`)
  if (rule.sources?.length) parts.push(`来源为${rule.sources.map((key) => signalSourceOptions.find((option) => option.key === key)?.label || key).join('或')}`)
  if (rule.participation?.length) parts.push(`参与类型为${rule.participation.map((key) => participationLabel(key) || key).join('或')}`)
  return parts.join('，')
}
