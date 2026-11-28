<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Activity, ArrowRight, CircleGauge, Clock3, FileText, RefreshCw, Search, UsersRound } from 'lucide-vue-next'
import { api } from '../api/client'
import type { BloggerRankingResponse } from '../api/types'
import ChartPanel from '../components/ChartPanel.vue'
import MetricCard from '../components/MetricCard.vue'
import PageHeader from '../components/PageHeader.vue'
import PageExportButton from '../components/PageExportButton.vue'
import { useReportScope } from '../reports/useReportScope'
import StatePanel from '../components/StatePanel.vue'
import { formatNumber, formatPercent, returnTone } from '../utils/format'

const router = useRouter()
const loading = ref(true)
const error = ref('')
const data = ref<BloggerRankingResponse | null>(null)
const windowDays = ref(30)
const dateFrom = ref('')
const dateTo = ref('')
const market = ref('')
const assetType = ref('')
const direction = ref('LONG')
const minSampleCount = ref(5)
const sort = ref('win_rate')
const reportQuery = computed(() => ({ window_days: windowDays.value, date_from: dateFrom.value, date_to: dateTo.value, market: market.value, asset_type: assetType.value, direction: direction.value, min_sample_count: minSampleCount.value, sort: sort.value }))
const { applied: reportFilters, dirty: reportDirty, accept: acceptReportFilters } = useReportScope(reportQuery)
let loadVersion = 0
const bloggerSearch = ref('')
const searchKeyword = computed(() => bloggerSearch.value.trim())
const searchResult = ref<{ keyword: string; response: BloggerRankingResponse } | null>(null)
const searchLoading = ref(false)
const searchError = ref('')
let searchVersion = 0
let searchTimer: ReturnType<typeof setTimeout> | undefined

async function load() {
  const version = ++loadVersion
  const query = { ...reportQuery.value }
  loading.value = true
  error.value = ''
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

onMounted(load)
</script>

<template>
  <div>
    <PageHeader
      eyebrow="Recommendation intelligence"
      title="谁的判断，经得起时间检验？"
      description="以真实推荐事件为起点，用 T+1 开盘入场和固定交易日窗口回看表现。推荐胜率按单条推荐计，文章胜率按博主的每篇文章计；未到期、缺行情与未识别标的不进入胜率分母。"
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
          <button v-for="value in [5, 10, 30, 90]" :key="value" type="button" :class="{ active: windowDays === value }" @click="windowDays = value; load()">{{ value }} 日</button>
        </div>
      </div>
      <div class="field"><label>推荐开始</label><input v-model="dateFrom" type="date" /></div>
      <div class="field"><label>推荐结束</label><input v-model="dateTo" type="date" /></div>
		<div class="field"><label>市场</label><select v-model="market"><option value="">全部</option><option value="SH">沪市</option><option value="SZ">深市</option><option value="BJ">北交所</option><option value="DC">东方财富板块</option></select></div>
		<div class="field"><label>资产</label><select v-model="assetType"><option value="">全部</option><option value="A_SHARE">A 股</option><option value="ETF">ETF</option><option value="SECTOR">板块指数</option></select></div>
      <div class="field"><label>方向</label><select v-model="direction"><option value="">全部</option><option value="LONG">做多</option><option value="SHORT">做空</option></select></div>
      <div class="field"><label>最少样本</label><input v-model.number="minSampleCount" type="number" min="0" max="1000" /></div>
      <div class="field"><label>排序</label><select v-model="sort"><option value="win_rate">推荐胜率</option><option value="article_win_rate">文章胜率</option><option value="avg_return">平均收益</option><option value="performance_score">综合分</option><option value="sample_count">样本数</option></select></div>
      <button class="button primary" type="button" @click="load">应用筛选</button>
    </section>

    <div v-if="error" class="error-banner">{{ error }}</div>

    <template v-if="data">
      <section class="metric-grid" style="--metric-columns: 6">
        <MetricCard label="覆盖博主" :value="formatNumber(data.overview.total_bloggers, 0)" note="当前筛选范围" :icon="UsersRound" tone="accent" />
        <MetricCard label="可评估推荐" :value="formatNumber(data.overview.evaluated_recommendations, 0)" note="只计 READY 窗口" :icon="Activity" />
        <MetricCard label="推荐胜率" :value="formatPercent(data.overview.evaluated_recommendations ? data.overview.average_win_rate : null)" note="按单条可评估推荐计" :icon="CircleGauge" :tone="data.overview.average_win_rate >= .5 ? 'positive' : 'negative'" />
        <MetricCard label="文章胜率" :value="formatPercent(data.overview.evaluated_article_count ? data.overview.article_win_rate : null)" :note="`${data.overview.article_win_count} / ${data.overview.evaluated_article_count} 篇胜出 · 共 ${data.overview.article_count} 篇`" :icon="FileText" :tone="data.overview.article_win_rate >= .5 ? 'positive' : 'negative'" />
        <MetricCard label="平均方向收益" :value="formatPercent(data.overview.average_return_ratio)" note="LONG / SHORT 统一口径" :icon="ArrowRight" :tone="data.overview.average_return_ratio >= 0 ? 'positive' : 'negative'" />
        <MetricCard label="等待与缺口" :value="formatNumber(data.overview.pending_recommendations + data.overview.incomplete_recommendations, 0)" :note="`${data.overview.pending_recommendations} 未到期 · ${data.overview.incomplete_recommendations} 不完整`" :icon="Clock3" />
      </section>

      <section v-if="data.items.length" class="content-grid">
        <ChartPanel class="span-6" title="胜率领先者" description="按当前排序取 Top 10，对照推荐胜率与文章胜率；样本数仍需结合表格判断。" :option="winRateOption" />
        <ChartPanel class="span-6" title="平均方向收益" description="正负收益分色，避免只看胜率忽略盈亏幅度。" :option="returnOption" />
        <ChartPanel class="span-12" title="样本可靠性地图" description="横轴为可评估样本，纵轴为平均收益，点面积映射胜率。" :option="scatterOption" :height="350" />

        <article class="panel span-12 ranking-panel">
          <header class="panel-header">
            <div><h2>博主表现榜</h2><p>文章胜率：一篇文章里盈利票多于亏损票记为胜；收益为 0 不计盈亏，盈亏持平不算胜但计入分母。</p></div>
            <div class="ranking-search">
              <div class="field"><div class="search-input"><Search :size="15" /><input v-model="bloggerSearch" type="search" placeholder="搜索博主名字" aria-label="搜索博主名字" data-testid="blogger-search" /></div></div>
              <span class="muted">{{ windowDays }} 个交易日</span>
            </div>
          </header>
          <p v-if="searchKeyword" class="muted ranking-search-hint">在当前筛选的完整榜单中匹配，名次仍是总排名；导出只包含匹配的博主。</p>
          <p v-if="searchError" class="error-banner ranking-search-error">{{ searchError }}</p>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>排名</th><th>博主</th><th>综合分</th><th>样本</th><th>推荐胜率</th><th>文章</th><th>文章胜率</th><th>平均收益</th><th>中位收益</th><th>最佳 / 最差</th><th>平均回撤</th><th>待评估</th></tr></thead>
              <tbody>
                <tr v-for="item in rankingItems" :key="item.blogger_id" class="clickable" @click="router.push(`/bloggers/${item.blogger_id}`)">
                  <td><span class="rank-number" :class="{ top: item.rank <= 3 }">{{ item.rank }}</span></td>
                  <td><div class="identity-cell"><span class="avatar">{{ item.blogger_name.slice(0, 1) }}</span><span><strong>{{ item.blogger_name }}</strong><small>{{ item.institution || '独立研究者' }}</small></span></div></td>
                  <td><strong>{{ formatNumber(item.performance_score, 1) }}</strong></td>
                  <td>{{ item.evaluated_count }} <small class="muted">/ {{ item.sample_count }}</small></td>
                  <td><span class="return-value" :class="item.win_rate >= .5 ? 'positive' : 'negative'">{{ formatPercent(item.win_rate) }}</span></td>
                  <td>{{ item.evaluated_article_count }} <small class="muted">/ {{ item.article_count }}</small></td>
                  <td><span class="return-value" :class="item.article_win_rate >= .5 ? 'positive' : 'negative'">{{ formatPercent(item.evaluated_article_count ? item.article_win_rate : null) }}</span></td>
                  <td><span class="return-value" :class="returnTone(item.avg_return_ratio)">{{ formatPercent(item.avg_return_ratio) }}</span></td>
                  <td><span class="return-value" :class="returnTone(item.median_return_ratio)">{{ formatPercent(item.median_return_ratio) }}</span></td>
                  <td><span class="return-value positive">{{ formatPercent(item.best_return_ratio) }}</span> <span class="muted">/</span> <span class="return-value negative">{{ formatPercent(item.worst_return_ratio) }}</span></td>
                  <td><span class="return-value negative">{{ formatPercent(item.avg_max_drawdown_ratio) }}</span></td>
                  <td>{{ item.pending_count + item.incomplete_count }}</td>
                </tr>
                <tr v-if="searchKeyword && !rankingItems.length && !searchError" data-testid="blogger-search-state">
                  <td colspan="12" class="muted">{{ searchLoading ? '正在搜索…' : `当前榜单没有名字包含「${searchKeyword}」的博主；可评估样本少于“最少样本”的博主不上榜。` }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>
      </section>
      <StatePanel v-else :loading="loading" />
    </template>
    <StatePanel v-else :loading="loading" />
  </div>
</template>
