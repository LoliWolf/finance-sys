<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Activity, ArrowRight, CircleGauge, Clock3, FileText, RefreshCw, Search, UsersRound } from 'lucide-vue-next'
import { api, type Query } from '../api/client'
import { loadPerformanceMeta, useBenchmarkChoice } from '../api/performanceMeta'
import { entryRuleText } from '../utils/entryRule'
import type { BloggerRankingResponse, PerformanceMeta, RankingPersistenceMetricName, RankingPersistenceResponse, RankingPersistenceSummary } from '../api/types'
import ChartPanel from '../components/ChartPanel.vue'
import MetricCard from '../components/MetricCard.vue'
import PageHeader from '../components/PageHeader.vue'
import PageExportButton from '../components/PageExportButton.vue'
import { useReportScope } from '../reports/useReportScope'
import StatePanel from '../components/StatePanel.vue'
import { formatInterval, formatNumber, formatPercent, rankingSortLabels, returnTone } from '../utils/format'

const router = useRouter()
const loading = ref(true)
const error = ref('')
const data = ref<BloggerRankingResponse | null>(null)
const meta = ref<PerformanceMeta | null>(null)
const persistence = ref<RankingPersistenceResponse | null>(null)
const persistenceError = ref('')
const windowDays = ref(30)
const dateFrom = ref('')
const dateTo = ref('')
const market = ref('')
const assetType = ref('')
const direction = ref('LONG')
const minSampleCount = ref(5)
const sort = ref('win_rate')
const windowOptions = computed(() => meta.value?.windows || [])
const sortOptions = computed(() => meta.value?.sorts || [])
const { benchmark, options: benchmarkOptions, label: benchmarkName } = useBenchmarkChoice(meta)
const reportQuery = computed(() => ({ window_days: windowDays.value, date_from: dateFrom.value, date_to: dateTo.value, market: market.value, asset_type: assetType.value, direction: direction.value, min_sample_count: minSampleCount.value, sort: sort.value, benchmark: benchmark.value }))
const { applied: reportFilters, dirty: reportDirty, accept: acceptReportFilters } = useReportScope(reportQuery)
let loadVersion = 0
const bloggerSearch = ref('')
const searchKeyword = computed(() => bloggerSearch.value.trim())
const searchResult = ref<{ keyword: string; response: BloggerRankingResponse } | null>(null)
const searchLoading = ref(false)
const searchError = ref('')
let searchVersion = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined

// Ranking defaults come from Nacos through the meta endpoint before the first load.
async function initialize() {
  try {
    const value = await loadPerformanceMeta()
    meta.value = value
    windowDays.value = value.default_window_days
    minSampleCount.value = value.default_min_sample_count
    sort.value = value.default_sort
    persistenceWindow.value = value.windows.includes(5) ? 5 : value.default_window_days
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '评价配置加载失败'
    loading.value = false
    return
  }
  await load()
}

async function load() {
  const version = ++loadVersion
  const query = { ...reportQuery.value }
  loading.value = true
  error.value = ''
  void loadPersistence(query)
  try {
    const response = await api.bloggerRankings({ ...query, limit: 100 })
    if (version !== loadVersion) return
    data.value = response
    acceptReportFilters(query)
    if (searchKeyword.value) void runSearch()
  } catch (cause) {
    if (version !== loadVersion) return
    error.value = cause instanceof Error ? cause.message : '排行榜加载失败'
  } finally {
    if (version === loadVersion) loading.value = false
  }
}

// The rolling test shares the market, asset, direction, date and benchmark filters of
// the ranking but has its own window, periods, per-period minimum and source.
const persistenceWindowOptions = computed(() => windowOptions.value.filter((value) => value <= 10))
const persistenceWindow = ref(5)
const persistenceRankDays = ref(10)
const persistenceTestDays = ref(5)
const persistenceStepDays = ref(5)
const persistenceMinSamples = ref(3)
const persistenceSource = ref('')
const persistenceLoading = ref(false)
let persistenceVersion = 0

async function loadPersistence(query: Query = { ...(reportFilters.value || reportQuery.value) }) {
  const version = ++persistenceVersion
  persistenceError.value = ''
  persistenceLoading.value = true
  try {
    const response = await api.rankingPersistence({
      date_from: query.date_from, date_to: query.date_to, market: query.market, asset_type: query.asset_type, direction: query.direction, benchmark: query.benchmark,
      window_days: persistenceWindow.value, rank_days: persistenceRankDays.value, test_days: persistenceTestDays.value, step_days: persistenceStepDays.value,
      min_sample_count: persistenceMinSamples.value, source: persistenceSource.value,
    })
    if (version === persistenceVersion) persistence.value = response
  } catch (cause) {
    if (version !== persistenceVersion) return
    persistence.value = null
    persistenceError.value = cause instanceof Error ? cause.message : '榜单预测力检验加载失败'
  } finally {
    if (version === persistenceVersion) persistenceLoading.value = false
  }
}

const persistenceLabels: Record<RankingPersistenceMetricName, string> = { win_rate: '推荐胜率', win_rate_shrunk: '推荐胜率（收缩）', excess_return: '平均超额', excess_return_shrunk: '平均超额（收缩）' }
const persistenceMetric = ref<RankingPersistenceMetricName>('win_rate')
function isExcessMetric(metric: RankingPersistenceMetricName) {
  return metric === 'excess_return' || metric === 'excess_return_shrunk'
}
function persistenceVerdict(summary: RankingPersistenceSummary) {
  if (summary.fold_count < 2 || summary.t_threshold === null) return '可检验的折数不足 2 折'
  if (summary.correlation_t === null) return '各折相关系数完全一致，无法计算 t 值'
  if (Math.abs(summary.correlation_t) < summary.t_threshold) return '没有显著预测力'
  return summary.correlation_t > 0 ? '排名有显著延续性' : '排名显著反转'
}
const persistenceOverlap = computed(() => !!persistence.value && persistence.value.rank_days > persistence.value.step_days)
const persistenceFoldPoints = computed(() => {
  const index = persistence.value?.summaries.findIndex((item) => item.metric === persistenceMetric.value) ?? -1
  return (persistence.value?.folds || []).map((fold) => ({ fold, metric: index >= 0 ? fold.metrics[index] : undefined }))
})
const foldTooltip = (params: Array<{ dataIndex: number; seriesName: string; value: number | null }>) => {
  const point = persistenceFoldPoints.value[params[0]?.dataIndex ?? 0]
  if (!point) return ''
  const lines = params.map((item) => `${item.seriesName} ${item.value === null || item.value === undefined ? '—' : formatNumber(item.value, 3)}`)
  return [`检验期 ${point.fold.test_from} 至 ${point.fold.test_to}`, `排名期 ${point.fold.rank_from} 至 ${point.fold.rank_to}`, `参与博主 ${point.metric?.blogger_count ?? 0}`, ...lines].join('<br/>')
}
const correlationOption = computed(() => {
  const points = persistenceFoldPoints.value
  return {
    tooltip: { ...tooltip, formatter: foldTooltip },
    legend: { bottom: 2, textStyle: { color: '#766e64', fontSize: 10 } },
    grid: { left: 48, right: 24, top: 20, bottom: 52 },
    xAxis: { type: 'category', data: points.map((item) => item.fold.test_from.slice(5)), ...axisStyle },
    yAxis: { type: 'value', min: -1, max: 1, ...axisStyle },
    series: [
      { name: '排名相关系数 ρ', type: 'line', data: points.map((item) => item.metric?.rank_correlation ?? null), symbolSize: 6, lineStyle: { width: 2, color: '#b95e43' }, itemStyle: { color: '#b95e43' }, connectNulls: false },
      { name: '显著性门槛 +', type: 'line', data: points.map((item) => item.metric?.significance_threshold ?? null), symbol: 'none', lineStyle: { type: 'dashed', color: '#8a8278' }, itemStyle: { color: '#8a8278' } },
      { name: '显著性门槛 −', type: 'line', data: points.map((item) => (item.metric?.significance_threshold === null || item.metric?.significance_threshold === undefined ? null : -item.metric.significance_threshold)), symbol: 'none', lineStyle: { type: 'dashed', color: '#8a8278' }, itemStyle: { color: '#8a8278' } },
    ],
  }
})
const thirdsOption = computed(() => {
  const points = persistenceFoldPoints.value
  const percent = (value: number) => `${(value * 100).toFixed(isExcessMetric(persistenceMetric.value) ? 1 : 0)}%`
  return {
    tooltip: { ...tooltip, formatter: foldTooltip },
    legend: { bottom: 2, textStyle: { color: '#766e64', fontSize: 10 } },
    grid: { left: 52, right: 24, top: 20, bottom: 52 },
    xAxis: { type: 'category', data: points.map((item) => item.fold.test_from.slice(5)), ...axisStyle },
    yAxis: { type: 'value', scale: true, ...axisStyle, axisLabel: { ...axisStyle.axisLabel, formatter: percent } },
    series: [
      { name: '排名前 1/3', type: 'line', data: points.map((item) => item.metric?.top_third_after ?? null), symbolSize: 6, lineStyle: { width: 2, color: '#52725f' }, itemStyle: { color: '#52725f' } },
      { name: '排名后 1/3', type: 'line', data: points.map((item) => item.metric?.bottom_third_after ?? null), symbolSize: 6, lineStyle: { width: 2, color: '#bd674f' }, itemStyle: { color: '#bd674f' } },
      { name: '全部参与博主', type: 'line', data: points.map((item) => item.metric?.all_after ?? null), symbol: 'none', lineStyle: { type: 'dashed', color: '#8a8278' }, itemStyle: { color: '#8a8278' } },
    ],
  }
})

// Searches the full ranking under the applied filters; ranks stay the overall positions.
async function runSearch() {
  clearTimeout(searchTimer)
  const keyword = searchKeyword.value
  const version = ++searchVersion
  searchError.value = ''
  if (!keyword || !reportFilters.value) {
    searchResult.value = null
    searchLoading.value = false
    return
  }
  searchLoading.value = true
  try {
    const response = await api.bloggerRankings({ ...reportFilters.value, blogger_name: keyword, limit: 200 })
    if (version !== searchVersion) return
    searchResult.value = { keyword, response }
  } catch (cause) {
    if (version !== searchVersion) return
    searchResult.value = null
    searchError.value = cause instanceof Error ? cause.message : '博主搜索失败'
  } finally {
    if (version === searchVersion) searchLoading.value = false
  }
}

watch(searchKeyword, (keyword) => {
  clearTimeout(searchTimer)
  if (!keyword) {
    void runSearch()
    return
  }
  searchLoading.value = true
  searchTimer = setTimeout(() => void runSearch(), 250)
})
onBeforeUnmount(() => clearTimeout(searchTimer))

const rankingItems = computed(() => {
  if (!searchKeyword.value) return data.value?.items || []
  return searchResult.value?.keyword === searchKeyword.value ? searchResult.value.response.items : []
})
const exportQuery = computed(() => ({ ...(reportFilters.value || {}), blogger_name: searchKeyword.value }))

const topItems = computed(() => data.value?.items.slice(0, 10) || [])
const axisStyle = { axisLine: { lineStyle: { color: '#d9d0c3' } }, axisLabel: { color: '#756d63', fontSize: 10 }, splitLine: { lineStyle: { color: 'rgba(68,55,43,.08)' } } }
const tooltip = { trigger: 'axis', backgroundColor: '#2e2b26', borderWidth: 0, textStyle: { color: '#fff8ef', fontSize: 11 } }

const winRateOption = computed(() => ({
  tooltip,
  legend: { bottom: 2, textStyle: { color: '#766e64', fontSize: 10 } },
  grid: { left: 92, right: 30, top: 18, bottom: 50 },
  xAxis: { type: 'value', max: 1, axisLabel: { formatter: (value: number) => `${Math.round(value * 100)}%`, color: '#756d63' }, splitLine: axisStyle.splitLine },
  yAxis: { type: 'category', inverse: true, data: topItems.value.map((item) => item.blogger_name), axisTick: { show: false }, axisLine: { show: false }, axisLabel: { color: '#514b43', width: 78, overflow: 'truncate' } },
  series: [
    { name: '推荐胜率', type: 'bar', data: topItems.value.map((item) => item.win_rate), barWidth: 8, itemStyle: { color: '#b95e43', borderRadius: [0, 5, 5, 0] } },
    { name: '文章胜率', type: 'bar', data: topItems.value.map((item) => (item.evaluated_article_count ? item.article_win_rate : null)), barWidth: 8, itemStyle: { color: '#4f6f8f', borderRadius: [0, 5, 5, 0] } },
  ],
}))

const returnOption = computed(() => ({
  tooltip,
  grid: { left: 92, right: 28, top: 18, bottom: 28 },
  xAxis: { type: 'value', axisLabel: { formatter: (value: number) => `${(value * 100).toFixed(0)}%`, color: '#756d63' }, splitLine: axisStyle.splitLine },
  yAxis: { type: 'category', inverse: true, data: topItems.value.map((item) => item.blogger_name), axisTick: { show: false }, axisLine: { show: false }, axisLabel: { color: '#514b43', width: 78, overflow: 'truncate' } },
  series: [{
    type: 'bar',
    data: topItems.value.map((item) => ({ value: item.avg_return_ratio, itemStyle: { color: item.avg_return_ratio >= 0 ? '#587765' : '#b45d52' } })),
    barWidth: 13,
    itemStyle: { borderRadius: 4 },
  }],
}))

const scatterOption = computed(() => ({
  tooltip: {
    trigger: 'item',
    backgroundColor: '#2e2b26',
    borderWidth: 0,
    textStyle: { color: '#fff8ef', fontSize: 11 },
    formatter: (params: { data: { value: [number, number, number]; name: string; articleWinRate: number | null } }) => `${params.data.name}<br/>样本 ${params.data.value[0]} · 收益 ${formatPercent(params.data.value[1])}<br/>推荐胜率 ${formatPercent(params.data.value[2])} · 文章胜率 ${formatPercent(params.data.articleWinRate)}`,
  },
  grid: { left: 48, right: 24, top: 20, bottom: 38 },
  xAxis: { type: 'value', name: '可评估样本', nameTextStyle: { color: '#8a8278' }, ...axisStyle },
  yAxis: { type: 'value', name: '平均收益', axisLabel: { formatter: (value: number) => `${(value * 100).toFixed(0)}%`, color: '#756d63' }, splitLine: axisStyle.splitLine },
  series: [{
    type: 'scatter',
    symbolSize: (value: [number, number, number]) => Math.max(10, Math.min(28, 9 + value[2] * 18)),
    data: (data.value?.items || []).map((item) => ({ name: item.blogger_name, value: [item.evaluated_count, item.avg_return_ratio, item.win_rate], articleWinRate: item.evaluated_article_count ? item.article_win_rate : null, itemStyle: { color: item.avg_return_ratio >= 0 ? '#52725f' : '#bd674f', opacity: .75 } })),
  }],
}))

onMounted(initialize)
</script>

<template>
  <div>
    <PageHeader
      eyebrow="Recommendation intelligence"
      title="谁的判断，经得起时间检验？"
      :description="`以真实推荐事件为起点，按${entryRuleText(meta?.entry_price_rule)}，用固定交易日窗口回看表现。推荐胜率按单条推荐计，文章胜率按博主的每篇文章计；未到期、缺行情与未识别标的不进入胜率分母。`"
    >
      <template #actions>
        <PageExportButton kind="dashboard" :query="exportQuery" :dirty="reportDirty" :disabled="loading || !data || !!error" label="导出筛选榜单" />
        <button class="button" type="button" :disabled="loading" @click="load">
          <RefreshCw :size="16" :class="{ spin: loading }" />刷新数据
        </button>
      </template>
    </PageHeader>

    <section class="filter-bar">
      <div class="field">
        <label>评价窗口</label>
        <div class="segmented">
          <button v-for="value in windowOptions" :key="value" type="button" :class="{ active: windowDays === value }" @click="windowDays = value; load()">{{ value }} 日</button>
        </div>
      </div>
      <div class="field"><label>推荐开始</label><input v-model="dateFrom" type="date" /></div>
      <div class="field"><label>推荐结束</label><input v-model="dateTo" type="date" /></div>
		<div class="field"><label>市场</label><select v-model="market"><option value="">全部</option><option value="SH">沪市</option><option value="SZ">深市</option><option value="BJ">北交所</option><option value="DC">东方财富板块</option><option value="HK">港股</option></select></div>
		<div class="field"><label>资产</label><select v-model="assetType"><option value="">全部</option><option value="A_SHARE">A 股</option><option value="ETF">ETF</option><option value="SECTOR">板块指数</option><option value="HK_STOCK">港股</option></select></div>
      <div class="field"><label>方向</label><select v-model="direction"><option value="">全部</option><option value="LONG">做多</option><option value="SHORT">做空</option></select></div>
      <div class="field"><label>最少样本</label><input v-model.number="minSampleCount" type="number" min="0" max="1000" /></div>
      <div class="field"><label>排序</label><select v-model="sort"><option v-for="value in sortOptions" :key="value" :value="value">{{ rankingSortLabels[value] || value }}</option></select></div>
      <div v-if="benchmarkOptions.length > 1" class="field"><label title="港股始终对比恒生指数">超额基准</label><select v-model="benchmark" data-testid="benchmark-select"><option v-for="item in benchmarkOptions" :key="item.ts_code" :value="item.default ? '' : item.ts_code">{{ item.name || item.ts_code }}{{ item.default ? '（默认）' : '' }}</option></select></div>
      <button class="button primary" type="button" @click="load">应用筛选</button>
    </section>

    <div v-if="error" class="error-banner">{{ error }}</div>

    <template v-if="data">
      <section class="metric-grid" style="--metric-columns: 4">
        <MetricCard label="覆盖博主" :value="formatNumber(data.overview.total_bloggers, 0)" note="当前筛选范围" :icon="UsersRound" tone="accent" />
        <MetricCard label="可评估推荐" :value="formatNumber(data.overview.evaluated_recommendations, 0)" note="只计 READY 窗口" :icon="Activity" />
        <MetricCard label="推荐胜率" :value="formatPercent(data.overview.evaluated_recommendations ? data.overview.average_win_rate : null)" note="按单条可评估推荐计" :icon="CircleGauge" :tone="data.overview.average_win_rate >= .5 ? 'positive' : 'negative'" />
        <MetricCard label="跑赢基准" :value="formatPercent(data.overview.excess_sample_count ? data.overview.beat_rate : null)" :note="`同期 ${benchmarkName} 平均 ${formatPercent(data.overview.excess_sample_count ? data.overview.avg_benchmark_return_ratio : null)}`" :icon="CircleGauge" :tone="data.overview.beat_rate >= .5 ? 'positive' : 'negative'" />
        <MetricCard label="文章胜率" :value="formatPercent(data.overview.evaluated_article_count ? data.overview.article_win_rate : null)" :note="`${data.overview.article_win_count} / ${data.overview.evaluated_article_count} 篇胜出 · 共 ${data.overview.article_count} 篇`" :icon="FileText" :tone="data.overview.article_win_rate >= .5 ? 'positive' : 'negative'" />
        <MetricCard label="平均方向收益" :value="formatPercent(data.overview.average_return_ratio)" note="LONG / SHORT 统一口径" :icon="ArrowRight" :tone="data.overview.average_return_ratio >= 0 ? 'positive' : 'negative'" />
        <MetricCard label="平均超额收益" :value="formatPercent(data.overview.excess_sample_count ? data.overview.avg_excess_return_ratio : null)" :note="`相对 ${benchmarkName} · ${data.overview.excess_sample_count} 条样本`" :icon="ArrowRight" :tone="data.overview.avg_excess_return_ratio >= 0 ? 'positive' : 'negative'" />
        <MetricCard label="等待与缺口" :value="formatNumber(data.overview.pending_recommendations + data.overview.incomplete_recommendations, 0)" :note="`${data.overview.pending_recommendations} 未到期 · ${data.overview.incomplete_recommendations} 不完整`" :icon="Clock3" />
      </section>

      <section v-if="data.items.length" class="content-grid">
        <ChartPanel class="span-6" title="胜率领先者" description="按当前排序取 Top 10，对照推荐胜率与文章胜率；样本数仍需结合表格判断。" :option="winRateOption" />
        <ChartPanel class="span-6" title="平均方向收益" description="正负收益分色，避免只看胜率忽略盈亏幅度。" :option="returnOption" />
        <ChartPanel class="span-12" title="样本可靠性地图" description="横轴为可评估样本，纵轴为平均收益，点面积映射胜率。" :option="scatterOption" :height="350" />

        <article class="panel span-12 ranking-panel">
          <header class="panel-header">
            <div><h2>博主表现榜</h2><p>胜率下方是 95% 置信区间，样本越少区间越宽；“跑赢基准”和“超额”对比同一入场至退出区间的 {{ benchmarkName }}。文章胜率：一篇文章里盈利票多于亏损票记为胜；收益为 0 不计盈亏，盈亏持平不算胜但计入分母。按“文章胜率下限”排序时，篇数多且胜率高的博主优先。“收缩”是经验贝叶斯估计：样本少的博主向当前筛选的整体水平靠拢<template v-if="data.shrinkage.win_rate_half_weight_samples !== null">，胜率约 {{ formatNumber(data.shrinkage.win_rate_half_weight_samples, 0) }} 条<template v-if="data.shrinkage.excess_half_weight_samples !== null">、超额约 {{ formatNumber(data.shrinkage.excess_half_weight_samples, 0) }} 条</template>样本时博主自己的记录才占一半权重</template>。</p></div>
            <div class="ranking-search">
              <div class="field"><div class="search-input"><Search :size="15" /><input v-model="bloggerSearch" type="search" placeholder="搜索博主名字" aria-label="搜索博主名字" data-testid="blogger-search" /></div></div>
              <span class="muted">{{ windowDays }} 个交易日</span>
            </div>
          </header>
          <p v-if="searchKeyword" class="muted ranking-search-hint">在当前筛选的完整榜单中匹配，名次仍是总排名；导出只包含匹配的博主。</p>
          <p v-if="searchError" class="error-banner ranking-search-error">{{ searchError }}</p>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>排名</th><th>博主</th><th>综合分</th><th>样本</th><th>推荐胜率</th><th>跑赢基准</th><th>平均超额</th><th>文章</th><th>文章胜率</th><th>平均收益</th><th>中位收益</th><th>最佳 / 最差</th><th>平均回撤</th><th>待评估</th></tr></thead>
              <tbody>
                <tr v-for="item in rankingItems" :key="item.blogger_id" class="clickable" @click="router.push(`/bloggers/${item.blogger_id}`)">
                  <td><span class="rank-number" :class="{ top: item.rank <= 3 }">{{ item.rank }}</span></td>
                  <td><div class="identity-cell"><span class="avatar">{{ item.blogger_name.slice(0, 1) }}</span><span><strong>{{ item.blogger_name }}</strong><small>{{ item.institution || '独立研究者' }}</small></span></div></td>
                  <td><strong>{{ formatNumber(item.performance_score, 1) }}</strong></td>
                  <td>{{ item.evaluated_count }} <small class="muted">/ {{ item.sample_count }}</small></td>
                  <td><span class="return-value" :class="item.win_rate >= .5 ? 'positive' : 'negative'">{{ formatPercent(item.win_rate) }}</span><br /><small class="muted">{{ formatInterval(item.win_rate_lower, item.win_rate_upper) }}</small><br /><small class="muted">收缩 {{ formatPercent(item.win_rate_shrunk) }}</small></td>
                  <td><span class="return-value" :class="item.beat_rate >= .5 ? 'positive' : 'negative'">{{ formatPercent(item.excess_sample_count ? item.beat_rate : null) }}</span><br /><small class="muted">{{ formatInterval(item.beat_rate_lower, item.beat_rate_upper) }}</small></td>
                  <td><span class="return-value" :class="returnTone(item.excess_sample_count ? item.avg_excess_return_ratio : null)">{{ formatPercent(item.excess_sample_count ? item.avg_excess_return_ratio : null) }}</span><br /><small class="muted">收缩 {{ formatPercent(item.avg_excess_return_shrunk) }}</small></td>
                  <td>{{ item.evaluated_article_count }} <small class="muted">/ {{ item.article_count }}</small></td>
                  <td><span class="return-value" :class="item.article_win_rate >= .5 ? 'positive' : 'negative'">{{ formatPercent(item.evaluated_article_count ? item.article_win_rate : null) }}</span><br /><small class="muted">{{ formatInterval(item.article_win_rate_lower, item.article_win_rate_upper) }}</small></td>
                  <td><span class="return-value" :class="returnTone(item.avg_return_ratio)">{{ formatPercent(item.avg_return_ratio) }}</span></td>
                  <td><span class="return-value" :class="returnTone(item.median_return_ratio)">{{ formatPercent(item.median_return_ratio) }}</span></td>
                  <td><span class="return-value positive">{{ formatPercent(item.best_return_ratio) }}</span> <span class="muted">/</span> <span class="return-value negative">{{ formatPercent(item.worst_return_ratio) }}</span></td>
                  <td><span class="return-value negative">{{ formatPercent(item.avg_max_drawdown_ratio) }}</span></td>
                  <td>{{ item.pending_count + item.incomplete_count }}</td>
                </tr>
                <tr v-if="searchKeyword && !rankingItems.length && !searchError" data-testid="blogger-search-state">
                  <td colspan="14" class="muted">{{ searchLoading ? '正在搜索…' : `当前榜单没有名字包含「${searchKeyword}」的博主；可评估样本少于“最少样本”的博主不上榜。` }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <article class="panel span-12" data-testid="ranking-persistence">
          <header class="panel-header">
            <div><h2>榜单预测力检验（滚动）</h2><p>每一折先用“排名期”内已经出结果的推荐给博主排名（只用当时已知的结果），再看紧接着的“检验期”里他们新推荐的表现；每隔“步长”个交易日滚动一次。两段都至少有 {{ persistence?.min_sample_count ?? persistenceMinSamples }} 条样本的博主才参与。沿用上方的市场、资产、方向、推荐日期和超额基准筛选。t 值把各折的相关系数合起来看，超过门槛才算显著<template v-if="persistenceOverlap">；排名期比步长长时相邻折会共用数据，t 值偏乐观</template>。</p></div>
            <span v-if="persistence?.folds.length" class="muted">{{ persistence.folds.length }} 折 · {{ persistence.folds[0].test_from }} 至 {{ persistence.folds[persistence.folds.length - 1].test_to }}</span>
          </header>
          <div class="filter-bar persistence-controls">
            <div class="field">
              <label>评价窗口</label>
              <div class="segmented">
                <button v-for="value in persistenceWindowOptions" :key="value" type="button" :class="{ active: persistenceWindow === value }" @click="persistenceWindow = value; loadPersistence()">{{ value }} 日</button>
              </div>
            </div>
            <div class="field"><label>排名期（交易日）</label><input v-model.number="persistenceRankDays" type="number" min="1" max="120" /></div>
            <div class="field"><label>检验期（交易日）</label><input v-model.number="persistenceTestDays" type="number" min="1" max="120" /></div>
            <div class="field"><label>步长（交易日）</label><input v-model.number="persistenceStepDays" type="number" min="1" max="120" /></div>
            <div class="field"><label>每段最少样本</label><input v-model.number="persistenceMinSamples" type="number" min="1" max="1000" /></div>
            <div class="field"><label>来源</label><select v-model="persistenceSource" data-testid="persistence-source"><option value="">全部来源</option><option v-for="item in meta?.sources || []" :key="item.key" :value="item.key">{{ item.label }}</option></select></div>
            <button class="button" type="button" :disabled="persistenceLoading" @click="loadPersistence()"><RefreshCw :size="16" :class="{ spin: persistenceLoading }" />重新检验</button>
          </div>
          <p v-if="persistenceError" class="error-banner">{{ persistenceError }}</p>
          <p v-else-if="persistence && !persistence.folds.length" class="muted persistence-empty" data-testid="persistence-empty">当前条件下还没有完整的一折：至少要有 {{ persistence.rank_days + persistence.test_days + persistence.window_days - 1 }} 个交易日已出结果的数据（排名期 + 检验期 + 评价窗口 − 1）。来源刚接入时可以先缩短排名期，或改用 1 日窗口。</p>
          <div v-else-if="persistence" class="table-wrap">
            <table class="data-table">
              <thead><tr><th>排名依据</th><th>可检验折数</th><th>平均参与博主</th><th>平均相关系数</th><th>相关为正的折</th><th>单折显著 正 / 负</th><th>t 值 / 门槛</th><th>排名前 1/3 检验期</th><th>排名后 1/3 检验期</th><th>全部参与博主</th><th>结论</th></tr></thead>
              <tbody>
                <tr v-for="summary in persistence.summaries" :key="summary.metric" class="clickable" :class="{ selected: summary.metric === persistenceMetric }" @click="persistenceMetric = summary.metric">
                  <td><strong>{{ persistenceLabels[summary.metric] }}</strong><br /><small class="muted">检验{{ isExcessMetric(summary.metric) ? '平均超额' : '推荐胜率' }}</small></td>
                  <td>{{ summary.fold_count }}</td>
                  <td>{{ formatNumber(summary.mean_blogger_count, 1) }}</td>
                  <td>{{ formatNumber(summary.mean_correlation, 3) }}</td>
                  <td>{{ formatPercent(summary.positive_share) }}</td>
                  <td>{{ summary.significant_positive }} / {{ summary.significant_negative }}</td>
                  <td>{{ formatNumber(summary.correlation_t, 2) }} <small class="muted">/ ±{{ formatNumber(summary.t_threshold, 2) }}</small></td>
                  <td><span class="return-value" :class="isExcessMetric(summary.metric) ? returnTone(summary.mean_top_third_after) : ''">{{ formatPercent(summary.mean_top_third_after) }}</span></td>
                  <td><span class="return-value" :class="isExcessMetric(summary.metric) ? returnTone(summary.mean_bottom_third_after) : ''">{{ formatPercent(summary.mean_bottom_third_after) }}</span></td>
                  <td>{{ formatPercent(summary.mean_all_after) }}</td>
                  <td>{{ persistenceVerdict(summary) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <StatePanel v-else loading />
        </article>
        <ChartPanel class="span-6" :title="`各折排名相关系数 · ${persistenceLabels[persistenceMetric]}`" description="每个点是一折；落在两条虚线之间说明这一折的排名对检验期没有显著预测力。点击上表切换排名依据。" :option="correlationOption" />
        <ChartPanel class="span-6" :title="`前 1/3 与后 1/3 的检验期表现 · ${persistenceLabels[persistenceMetric]}`" description="榜单有用时，前 1/3（绿）应持续高于后 1/3（红）。" :option="thirdsOption" />
      </section>
      <StatePanel v-else :loading="loading" />
    </template>
    <StatePanel v-else :loading="loading" />
  </div>
</template>
