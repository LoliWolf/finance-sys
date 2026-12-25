<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ChartLine, Funnel, Radar, RefreshCw, Trophy, UsersRound } from 'lucide-vue-next'
import { api, type Query } from '../api/client'
import { loadPerformanceMeta, useBenchmarkChoice } from '../api/performanceMeta'
import type { LabelledParticipationType, NotificationItem, PerformanceMeta, SignalBacktestResponse, SignalCandidate, SignalGroupReport, SignalRule, SignalSourceKey, SignalToday, SignalTodayEntry, SignalWindowStats } from '../api/types'
import ChartPanel from '../components/ChartPanel.vue'
import PageHeader from '../components/PageHeader.vue'
import SignalCandidatePanel from '../components/SignalCandidatePanel.vue'
import SignalFeaturePanel from '../components/SignalFeaturePanel.vue'
import StatePanel from '../components/StatePanel.vue'
import { formatNumber, formatPercent, participationOptions, returnTone } from '../utils/format'
import { signalRuleText, signalSourceOptions } from '../utils/signalRule'

const router = useRouter()
const meta = ref<PerformanceMeta | null>(null)
const { benchmark, options: benchmarkOptions, label: benchmarkName } = useBenchmarkChoice(meta)

const today = ref<SignalToday | null>(null)
const todayError = ref('')
const todayLoading = ref(true)

const holdOptions = [1, 3, 5, 10]
const topPresets = [3, 5, 10]
const lookbackPresets = [30, 60]
const dateFrom = ref('')
const dateTo = ref('')
const holdDays = ref(5)
// 0 keeps the configured rule.
const topN = ref(0)
const rankingLookback = ref(0)
const minBloggers = ref<number | ''>('')
// The replay and the pool leave out chased limit-ups unless kept.
const includeLimitUp = ref(false)
// The candidate rule; null and empty values leave a condition off.
const preReturnPresets = [0.1, 0.2, 0.35]
const volumePresets = [0.8, 1.2, 2]
const sourceOptions = signalSourceOptions
const rulePreReturn = ref<number | null>(null)
const ruleVolume = ref<number | null>(null)
const ruleMaxBloggers = ref<number | ''>('')
const ruleFirstMention = ref(false)
const ruleSources = ref<SignalSourceKey[]>([])
const ruleParticipation = ref<LabelledParticipationType[]>([])
const backtest = ref<SignalBacktestResponse | null>(null)
const backtestError = ref('')
const backtestLoading = ref(false)
const selectedDate = ref('')
let backtestVersion = 0

const clockFormat = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZone: 'Asia/Shanghai' })

async function loadToday() {
  todayLoading.value = true
  todayError.value = ''
  try {
    today.value = await api.signalsToday()
  } catch (cause) {
    todayError.value = cause instanceof Error ? cause.message : '今日信号加载失败'
  } finally {
    todayLoading.value = false
  }
}

async function loadBacktest() {
  const version = ++backtestVersion
  backtestLoading.value = true
  backtestError.value = ''
  const query: Query = {
    date_from: dateFrom.value, date_to: dateTo.value, hold_days: holdDays.value, benchmark: benchmark.value,
    top_n: topN.value || '', ranking_lookback_days: rankingLookback.value || '', min_bloggers: minBloggers.value,
    include_limit_up: includeLimitUp.value || '',
    rule_max_pre_return_5d: rulePreReturn.value ?? '', rule_max_volume_ratio: ruleVolume.value ?? '', rule_max_bloggers: ruleMaxBloggers.value || '',
    rule_first_mention: ruleFirstMention.value || '', rule_sources: ruleSources.value.join(','), rule_participation: ruleParticipation.value.join(','),
  }
  try {
    const response = await api.signalBacktest(query)
    if (version !== backtestVersion) return
    backtest.value = response
    dateFrom.value = response.params.date_from
    dateTo.value = response.params.date_to
    if (!selectedDate.value || !dates.value.includes(selectedDate.value)) selectedDate.value = dates.value[0] || ''
  } catch (cause) {
    if (version !== backtestVersion) return
    backtestError.value = cause instanceof Error ? cause.message : '回测加载失败'
  } finally {
    if (version === backtestVersion) backtestLoading.value = false
  }
}

const ruleActive = computed(() => rulePreReturn.value !== null || ruleVolume.value !== null || Boolean(ruleMaxBloggers.value) || ruleFirstMention.value || ruleSources.value.length > 0 || ruleParticipation.value.length > 0)

function clearRule() {
  rulePreReturn.value = null
  ruleVolume.value = null
  ruleMaxBloggers.value = ''
  ruleFirstMention.value = false
  ruleSources.value = []
  ruleParticipation.value = []
}

function toggleSource(key: SignalSourceKey) {
  ruleSources.value = ruleSources.value.includes(key) ? ruleSources.value.filter((item) => item !== key) : [...ruleSources.value, key]
}

function toggleParticipation(key: LabelledParticipationType) {
  ruleParticipation.value = ruleParticipation.value.includes(key) ? ruleParticipation.value.filter((item) => item !== key) : [...ruleParticipation.value, key]
}

async function showSummary() {
  await loadBacktest()
  await nextTick()
  document.querySelector('[data-testid="signal-summary"]')?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
}

// A feature bucket seeds one condition of the rule; the others stay.
async function applyRule(rule: SignalRule) {
  if (rule.max_pre_return_5d !== undefined) rulePreReturn.value = rule.max_pre_return_5d
  if (rule.max_volume_ratio !== undefined) ruleVolume.value = rule.max_volume_ratio
  if (rule.max_bloggers !== undefined) ruleMaxBloggers.value = rule.max_bloggers
  if (rule.first_mention_only) ruleFirstMention.value = true
  if (rule.sources) ruleSources.value = [...rule.sources]
  if (rule.participation) ruleParticipation.value = [...rule.participation]
  await showSummary()
}

// A tracked candidate replaces the rule and replays its record since the
// freeze, on bases that keep chased limit-ups as the frozen ones do.
async function inspectCandidate(candidate: SignalCandidate) {
  clearRule()
  applyRuleFields(candidate.rule)
  includeLimitUp.value = true
  dateFrom.value = candidate.date_from || candidate.frozen_from
  dateTo.value = ''
  await showSummary()
}

function applyRuleFields(rule: SignalRule) {
  rulePreReturn.value = rule.max_pre_return_5d ?? null
  ruleVolume.value = rule.max_volume_ratio ?? null
  ruleMaxBloggers.value = rule.max_bloggers || ''
  ruleFirstMention.value = Boolean(rule.first_mention_only)
  ruleSources.value = [...(rule.sources || [])]
  ruleParticipation.value = [...(rule.participation || [])]
}


onMounted(async () => {
  void loadToday()
  try {
    meta.value = await loadPerformanceMeta()
  } catch (cause) {
    backtestError.value = cause instanceof Error ? cause.message : '评价配置加载失败'
    return
  }
  await loadBacktest()
})

function statusText(entry: SignalTodayEntry) {
  switch (entry.status) {
    case 'SENT':
      return `已推送 ${entry.finished_at ? clockFormat.format(new Date(entry.finished_at)) : entry.scheduled_time}`
    case 'NOTHING_NEW':
      return '今天没有新信号'
    case 'SKIPPED':
      return `已跳过 ${entry.result?.skip_reason || ''}`.trim()
    case 'WAITING':
      return `等待入库完成，最晚 ${today.value?.ingestion_deadline || entry.scheduled_time} 推送 · 当前预览`
    case 'FAILED':
      return '推送失败 · 当前预览'
    case 'DISABLED':
      return '推送已停用'
    default:
      return `预览 · ${entry.scheduled_time} 推送`
  }
}
const statusTone = (entry: SignalTodayEntry) => ({ SENT: 'sent', NOTHING_NEW: 'quiet', SKIPPED: 'quiet', FAILED: 'alert', DISABLED: 'quiet' } as Record<string, string>)[entry.status] || 'preview'
const securityText = (item: NotificationItem) => (item.security_name ? `${item.security_name} ${item.symbol}` : item.symbol)
const limitUpText = (items: NotificationItem[]) =>
  items.map((item) => `${securityText(item)}（${item.limit_up === 'TOUCHED' ? '炸板' : '涨停'}${item.blogger_name ? ` · ${item.blogger_name}` : ''}）`).join('、')
function bloggerItems(entry: SignalTodayEntry, bloggerID: number) {
  return (entry.result?.items || []).filter((item) => item.blogger_id === bloggerID)
}

const groupStyles: Record<SignalGroupReport['key'], { color: string; dashed: boolean }> = {
  actual_consensus: { color: '#b95e43', dashed: false },
  actual_top_blogger: { color: '#4f6f8f', dashed: false },
  replay_consensus: { color: '#d99a7f', dashed: true },
  replay_top_blogger: { color: '#8fa7bf', dashed: true },
  pool: { color: '#8a8278', dashed: false },
  rule_consensus: { color: '#5c8a3c', dashed: false },
  rule_top_blogger: { color: '#2f8586', dashed: false },
  rule_pool: { color: '#c0962a', dashed: false },
}
const windowStats = (group: SignalGroupReport, window: number): SignalWindowStats | undefined => group.windows.find((item) => item.window_days === window)
const versusOf = (group: SignalGroupReport, window: number) => group.versus?.find((item) => item.window_days === window)
const signedPercent = (value: number | null | undefined) => (value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${formatPercent(value, 2)}`)
// The pools are summarized, not listed one by one.
const detailGroups = computed(() => (backtest.value?.groups || []).filter((group) => group.key !== 'pool' && group.key !== 'rule_pool'))
const dates = computed(() => {
  const set = new Set<string>()
  for (const group of backtest.value?.groups || []) for (const day of group.days) set.add(day.date)
  return [...set].sort().reverse()
})
const dayOf = (group: SignalGroupReport, date: string) => group.days.find((day) => day.date === date)
const selectedDetails = computed(() => detailGroups.value.map((group) => ({ group, day: dayOf(group, selectedDate.value) })).filter((entry) => entry.day?.items?.length))
const rules = computed(() => {
  const params = backtest.value?.params
  if (!params) return ''
  const digests = `多人共识：近 ${params.consensus_lookback_days} 天至少 ${params.min_bloggers} 位博主看多、冷却 ${params.cooldown_days} 天，${params.consensus_time} 推送；高胜率博主：近 ${params.ranking_lookback_days} 天文章的 ${params.ranking_window_days} 日文章胜率前 ${params.top_n} 位（至少 ${params.min_article_count} 篇），推送其近 ${params.recommendation_lookback_days} 天新推荐，${params.top_blogger_time} 推送。`
  const excluded = params.limit_up_excluded || {}
  const limitUp = params.include_limit_up
    ? '回放和全部新推荐含追涨。'
    : `回放和全部新推荐不追涨：买入前一交易日收盘涨停或炸板的 A 股不买（回放共识去掉 ${excluded.replay_consensus ?? 0} 只、回放高胜率 ${excluded.replay_top_blogger ?? 0} 只、全部新推荐 ${excluded.pool ?? 0} 只），实际推送按当时发出的计。`
  const rule = signalRuleText(params.rule, params.first_mention_days)
  return rule ? `${digests}${limitUp}候选规则：${rule}，只用推送当时已知的数据判断。` : `${digests}${limitUp}`
})

const axisStyle = { axisLine: { lineStyle: { color: '#d9d0c3' } }, axisLabel: { color: '#756d63', fontSize: 10 }, splitLine: { lineStyle: { color: 'rgba(68,55,43,.08)' } } }
const equityOption = computed(() => {
  const response = backtest.value
  const axis = response?.benchmark_curve.map((point) => point.date) || []
  const series = (response?.groups || []).map((group) => ({
    name: group.label, type: 'line', symbol: 'none', data: group.curve.map((point) => point.equity),
    lineStyle: { width: group.key === 'pool' ? 1.5 : 2.4, color: groupStyles[group.key].color, type: groupStyles[group.key].dashed ? 'dashed' : 'solid' },
    itemStyle: { color: groupStyles[group.key].color },
  }))
  series.push({ name: benchmarkName.value, type: 'line', symbol: 'none', data: response?.benchmark_curve.map((point) => point.equity) || [], lineStyle: { width: 1.5, color: '#2e2b26', type: 'dotted' }, itemStyle: { color: '#2e2b26' } })
  return {
    tooltip: { trigger: 'axis', backgroundColor: '#2e2b26', borderWidth: 0, textStyle: { color: '#fff8ef', fontSize: 11 }, valueFormatter: (value: number) => formatNumber(value, 4) },
    legend: { bottom: 2, textStyle: { color: '#766e64', fontSize: 10 } },
    grid: { left: 52, right: 24, top: 20, bottom: 62 },
    xAxis: { type: 'category', data: axis.map((date) => date.slice(5)), ...axisStyle },
    yAxis: { type: 'value', scale: true, ...axisStyle, axisLabel: { ...axisStyle.axisLabel, formatter: (value: number) => value.toFixed(3) } },
    series,
  }
})
</script>

<template>
  <div class="signals-page">
    <PageHeader
      eyebrow="Signal lab"
      title="推送信号，事后看值不值"
      description="今天的两条推送放在最上面：推送前是按当前数据的预览，推送后是实际发出的内容。下方回测把实际推送、按现行规则逐日回放（只用当时系统已经分析出的推荐和已出结果的行情，当时分析失败、后来补跑的也按补跑时间算），以及同期全部新推荐放在一起比较；收益一律按推送后第一个开盘价买入、持有固定交易日计算。"
    >
      <template #actions>
        <button class="button" type="button" :disabled="todayLoading" @click="loadToday"><RefreshCw :size="16" :class="{ spin: todayLoading }" />刷新今日信号</button>
      </template>
    </PageHeader>

    <section class="content-grid">
      <p v-if="todayError" class="error-banner span-12">{{ todayError }}</p>
      <template v-else-if="today">
        <article v-for="entry in today.entries" :key="entry.kind" class="panel span-6 signal-card" :class="`tone-${statusTone(entry)}`" :data-testid="`today-${entry.kind}`">
          <header class="panel-header">
            <div>
              <h2><component :is="entry.kind === 'CONSENSUS' ? UsersRound : Trophy" :size="17" /> {{ entry.label }} · {{ today.date.slice(5) }}</h2>
              <p class="signal-status">{{ statusText(entry) }}</p>
            </div>
            <span v-if="entry.result?.items.length" class="signal-count">{{ entry.result.items.length }} 只</span>
          </header>
          <p v-if="entry.error" class="error-banner signal-error">{{ entry.error }}</p>
          <template v-if="entry.result">
            <ol v-if="entry.kind === 'CONSENSUS' && entry.result.items.length" class="signal-list">
              <li v-for="item in entry.result.items" :key="item.symbol">
                <strong>{{ securityText(item) }}</strong>
                <span class="muted">{{ item.blogger_count }} 位博主 · 最近 {{ item.recommend_date?.slice(5) }}</span>
              </li>
            </ol>
            <div v-else-if="entry.kind === 'TOP_BLOGGER' && entry.result.bloggers?.length" class="signal-bloggers">
              <section v-for="blogger in entry.result.bloggers" :key="blogger.blogger_id">
                <button class="link-button" type="button" @click="router.push(`/bloggers/${blogger.blogger_id}`)">{{ blogger.rank }}. {{ blogger.blogger_name }}</button>
                <span class="muted">文章胜率 {{ formatPercent(blogger.article_win_rate) }}（{{ blogger.article_win_count }}/{{ blogger.evaluated_article_count }} 篇）· 推荐胜率 {{ formatPercent(blogger.win_rate) }}</span>
                <ul class="signal-list compact">
                  <li v-for="item in bloggerItems(entry, blogger.blogger_id)" :key="`${item.symbol}-${item.recommend_date}`"><strong>{{ securityText(item) }}</strong><span class="muted">{{ item.recommend_date?.slice(5) }}</span></li>
                  <li v-if="!bloggerItems(entry, blogger.blogger_id).length" class="muted">暂无新推荐</li>
                </ul>
              </section>
            </div>
            <p v-else class="muted signal-empty">没有新信号。</p>
            <p v-if="entry.result.truncated_count" class="muted signal-empty">另有 {{ entry.result.truncated_count }} 只放不进这条消息，下次推送。</p>
            <p v-if="entry.result.limit_up_items?.length" class="muted signal-empty" data-testid="limit-up-items">追涨未列入：{{ limitUpText(entry.result.limit_up_items) }}。前一交易日涨停或炸板，之后不再追涨时还能推。</p>
          </template>
        </article>
      </template>
      <StatePanel v-else class="span-12" loading />
    </section>

    <SignalCandidatePanel :benchmark="benchmark" @inspect="inspectCandidate" />

    <section class="filter-bar">
      <div class="field"><label>信号开始</label><input v-model="dateFrom" type="date" /></div>
      <div class="field"><label>信号结束</label><input v-model="dateTo" type="date" /></div>
      <div class="field">
        <label>持有交易日</label>
        <div class="segmented"><button v-for="value in holdOptions" :key="value" type="button" :class="{ active: holdDays === value }" @click="holdDays = value; loadBacktest()">{{ value }} 日</button></div>
      </div>
      <div class="field">
        <label>回放 · 高胜率前几位</label>
        <div class="segmented"><button type="button" :class="{ active: !topN }" @click="topN = 0">现行</button><button v-for="value in topPresets" :key="value" type="button" :class="{ active: topN === value }" @click="topN = value">前 {{ value }}</button></div>
      </div>
      <div class="field">
        <label>回放 · 排名回看</label>
        <div class="segmented"><button type="button" :class="{ active: !rankingLookback }" @click="rankingLookback = 0">现行</button><button v-for="value in lookbackPresets" :key="value" type="button" :class="{ active: rankingLookback === value }" @click="rankingLookback = value">{{ value }} 天</button></div>
      </div>
      <div class="field"><label>回放 · 共识最少博主</label><input v-model.number="minBloggers" type="number" min="2" max="100" :placeholder="String(backtest?.params.min_bloggers ?? '')" /></div>
      <div class="field" title="买入前一交易日收盘涨停、或盘中摸到涨停但没封住（炸板）的 A 股；只影响回放和全部新推荐">
        <label>回放 · 追涨</label>
        <div class="segmented" data-testid="limit-up-toggle"><button type="button" :class="{ active: !includeLimitUp }" @click="includeLimitUp = false">不追</button><button type="button" :class="{ active: includeLimitUp }" @click="includeLimitUp = true">保留</button></div>
      </div>
      <div v-if="benchmarkOptions.length > 1" class="field"><label>超额基准</label><select v-model="benchmark"><option v-for="item in benchmarkOptions" :key="item.ts_code" :value="item.default ? '' : item.ts_code">{{ item.name || item.ts_code }}{{ item.default ? '（默认）' : '' }}</option></select></div>
      <button class="button primary" type="button" :disabled="backtestLoading" data-testid="run-backtest" @click="loadBacktest"><Radar :size="16" :class="{ spin: backtestLoading }" />运行回测</button>
    </section>

    <section class="filter-bar rule-bar" :class="{ active: ruleActive }" data-testid="rule-bar">
      <div class="rule-bar-title"><Funnel :size="16" /><strong>候选规则</strong><small class="muted">只用推送当时已知的数据，筛回放推送和全部新推荐；设了才多出三组对比。</small></div>
      <div class="field">
        <label>买入前 5 日涨幅低于</label>
        <div class="segmented"><button type="button" :class="{ active: rulePreReturn === null }" @click="rulePreReturn = null">不限</button><button v-for="value in preReturnPresets" :key="value" type="button" :class="{ active: rulePreReturn === value }" @click="rulePreReturn = value">{{ formatPercent(value, 0) }}</button></div>
      </div>
      <div class="field">
        <label>放量倍数低于</label>
        <div class="segmented"><button type="button" :class="{ active: ruleVolume === null }" @click="ruleVolume = null">不限</button><button v-for="value in volumePresets" :key="value" type="button" :class="{ active: ruleVolume === value }" @click="ruleVolume = value">{{ value }} 倍</button></div>
      </div>
      <div class="field"><label>推荐人数不超过</label><input v-model.number="ruleMaxBloggers" type="number" min="1" max="1000" placeholder="不限" /></div>
      <label class="check-field"><input v-model="ruleFirstMention" type="checkbox" />只要首次提及</label>
      <div class="field">
        <label>来源（任一）</label>
        <div class="segmented"><button v-for="option in sourceOptions" :key="option.key" type="button" :class="{ active: ruleSources.includes(option.key) }" @click="toggleSource(option.key)">{{ option.label }}</button></div>
      </div>
      <div class="field" title="抽取模型标注的作者参与方式；字段上线前的推荐未标注，设了这个条件就不会通过">
        <label>参与类型（任一）</label>
        <div class="segmented" data-testid="rule-participation"><button v-for="option in participationOptions" :key="option.key" type="button" :class="{ active: ruleParticipation.includes(option.key) }" @click="toggleParticipation(option.key)">{{ option.label }}</button></div>
      </div>
      <button v-if="ruleActive" class="button" type="button" data-testid="clear-rule" @click="clearRule(); loadBacktest()">清除规则</button>
    </section>

    <p v-if="backtestError" class="error-banner">{{ backtestError }}</p>
    <template v-if="backtest">
      <p class="muted signal-rules">{{ rules }} 行情截至 {{ backtest.latest_session }}，超额对比 {{ benchmarkName }}；窗口未走完的计为“未到期”，停牌或缺行情的计为“缺行情”，都不进胜率和收益。</p>
      <section class="content-grid">
        <article class="panel span-12" data-testid="signal-summary">
          <header class="panel-header"><div><h2>{{ backtest.hold_days }} 日表现对比</h2><p>每组按信号逐只等权统计；最后四列是不同持有天数的平均收益。</p></div><ChartLine :size="18" /></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>组别</th><th>信号天 / 只</th><th>已出结果 / 未到期 / 缺行情</th><th>胜率</th><th>平均收益</th><th>中位收益</th><th>平均超额</th><th>跑赢基准</th><th title="候选规则组与被筛的组，按同一信号日配对比较">同日比基础组</th><th v-for="window in backtest.windows" :key="window">{{ window }} 日均收益</th></tr></thead>
              <tbody>
                <tr v-for="group in backtest.groups" :key="group.key">
                  <td><span class="group-swatch" :style="{ background: groupStyles[group.key].color }" /><strong>{{ group.label }}</strong></td>
                  <td>{{ group.signal_days }} <small class="muted">/ {{ group.item_count }}</small></td>
                  <td>{{ windowStats(group, backtest.hold_days)?.sample_count ?? 0 }} <small class="muted">/ {{ windowStats(group, backtest.hold_days)?.pending_count ?? 0 }} / {{ windowStats(group, backtest.hold_days)?.missing_count ?? 0 }}</small></td>
                  <td>{{ formatPercent(windowStats(group, backtest.hold_days)?.win_rate) }}</td>
                  <td><span class="return-value" :class="returnTone(windowStats(group, backtest.hold_days)?.avg_return_ratio)">{{ formatPercent(windowStats(group, backtest.hold_days)?.avg_return_ratio, 2) }}</span></td>
                  <td><span class="return-value" :class="returnTone(windowStats(group, backtest.hold_days)?.median_return_ratio)">{{ formatPercent(windowStats(group, backtest.hold_days)?.median_return_ratio, 2) }}</span></td>
                  <td><span class="return-value" :class="returnTone(windowStats(group, backtest.hold_days)?.avg_excess_return_ratio)">{{ formatPercent(windowStats(group, backtest.hold_days)?.avg_excess_return_ratio, 2) }}</span></td>
                  <td>{{ formatPercent(windowStats(group, backtest.hold_days)?.beat_rate) }}</td>
                  <td>
                    <template v-if="versusOf(group, backtest.hold_days)"><span class="return-value" :class="returnTone(versusOf(group, backtest.hold_days)?.avg_diff)">{{ signedPercent(versusOf(group, backtest.hold_days)?.avg_diff) }}</span><br /><small class="muted">{{ versusOf(group, backtest.hold_days)?.day_count }} 天<template v-if="versusOf(group, backtest.hold_days)?.diff_lower !== null"> · {{ signedPercent(versusOf(group, backtest.hold_days)?.diff_lower) }} ~ {{ signedPercent(versusOf(group, backtest.hold_days)?.diff_upper) }}</template></small></template>
                    <span v-else class="muted">—</span>
                  </td>
                  <td v-for="window in backtest.windows" :key="window"><span class="return-value" :class="returnTone(windowStats(group, window)?.avg_return_ratio)">{{ formatPercent(windowStats(group, window)?.avg_return_ratio, 2) }}</span><br /><small class="muted">{{ windowStats(group, window)?.sample_count ?? 0 }} 只</small></td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <ChartPanel class="span-12" :title="`等权持有 ${backtest.hold_days} 日的净值`" :description="`每个交易日等权持有当时所有持仓，推送后第一个开盘买入、持有满 ${backtest.hold_days} 个交易日卖出；没有持仓的日子净值不动。虚线是规则回放，点线是 ${benchmarkName}。`" :option="equityOption" :height="360" />

        <article class="panel span-5">
          <header class="panel-header"><div><h2>逐日信号</h2><p>每格是当天信号数与持有 {{ backtest.hold_days }} 日的平均收益；点一行看明细。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>日期</th><th v-for="group in backtest.groups" :key="group.key">{{ group.label.replace(' · ', ' ') }}</th></tr></thead>
              <tbody>
                <tr v-for="date in dates" :key="date" class="clickable" :class="{ selected: date === selectedDate }" @click="selectedDate = date">
                  <td><strong>{{ date.slice(5) }}</strong></td>
                  <td v-for="group in backtest.groups" :key="group.key">
                    <template v-if="dayOf(group, date)">{{ dayOf(group, date)?.item_count }} <small class="return-value" :class="returnTone(dayOf(group, date)?.avg_return_ratio)">{{ formatPercent(dayOf(group, date)?.avg_return_ratio) }}</small></template>
                    <span v-else class="muted">—</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <article class="panel span-7" data-testid="signal-day-detail">
          <header class="panel-header"><div><h2>{{ selectedDate ? `${selectedDate.slice(5)} 的信号` : '信号明细' }}</h2><p>持有 {{ backtest.hold_days }} 日：推送后第一个开盘买入，第 {{ backtest.hold_days }} 个交易日收盘卖出。</p></div></header>
          <div v-if="selectedDetails.length" class="signal-detail">
            <section v-for="entry in selectedDetails" :key="entry.group.key">
              <h3><span class="group-swatch" :style="{ background: groupStyles[entry.group.key].color }" />{{ entry.group.label }}</h3>
              <table class="data-table">
                <thead><tr><th>标的</th><th>买入日</th><th>收益</th><th>超额</th></tr></thead>
                <tbody>
                  <tr v-for="item in entry.day?.items" :key="item.ts_code">
                    <td><strong>{{ item.name || item.ts_code }}</strong> <small class="muted">{{ item.ts_code }}</small></td>
                    <td>{{ item.entry_date ? item.entry_date.slice(5) : '—' }}</td>
                    <td><span v-if="item.status === 'READY'" class="return-value" :class="returnTone(item.return_ratio)">{{ formatPercent(item.return_ratio, 2) }}</span><span v-else class="muted">{{ item.status === 'PENDING' ? '未到期' : '缺行情' }}</span></td>
                    <td><span class="return-value" :class="returnTone(item.excess_return_ratio)">{{ formatPercent(item.excess_return_ratio, 2) }}</span></td>
                  </tr>
                </tbody>
              </table>
            </section>
          </div>
          <p v-else class="muted signal-empty">这一天没有实际推送或回放信号。</p>
        </article>
      </section>
    </template>
    <StatePanel v-else-if="!backtestError" :loading="true" />

    <SignalFeaturePanel @apply-rule="applyRule" />
  </div>
</template>
