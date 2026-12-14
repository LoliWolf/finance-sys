<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { FlaskConical, Flame, Layers3, RefreshCw, Thermometer, UsersRound } from 'lucide-vue-next'
import { api } from '../api/client'
import type { SentimentCrowdingReport, SentimentIndustry, SentimentReport, SentimentStock } from '../api/types'
import ChartPanel from '../components/ChartPanel.vue'
import MetricCard from '../components/MetricCard.vue'
import PageHeader from '../components/PageHeader.vue'
import SignalBucketTable from '../components/SignalBucketTable.vue'
import StatePanel from '../components/StatePanel.vue'
import { formatNumber, formatPercent, participationOptions, returnTone } from '../utils/format'
import { signalSourceOptions } from '../utils/signalRule'

const lookbackOptions = [1, 3, 5, 7]
const baselineOptions = [7, 14, 30]
const windowOptions = [1, 3, 5, 10]
const industryPreview = 25

// Empty or zero values leave the day and spans to the server's defaults:
// yesterday, the consensus look-back and two weeks.
const date = ref('')
const lookback = ref(0)
const baseline = ref(0)
const report = ref<SentimentReport | null>(null)
const loading = ref(false)
const error = ref('')
const showAllIndustries = ref(false)
let version = 0

const windowDays = ref(5)
const crowdingFrom = ref('')
const crowdingTo = ref('')
const crowding = ref<SentimentCrowdingReport | null>(null)
const crowdingLoading = ref(false)
const crowdingError = ref('')
let crowdingVersion = 0

async function load() {
  const current = ++version
  loading.value = true
  error.value = ''
  try {
    const response = await api.sentiment({ date: date.value, lookback_days: lookback.value || '', baseline_days: baseline.value || '' })
    if (current !== version) return
    report.value = response
    date.value = response.date
    lookback.value = response.lookback_days
    baseline.value = response.baseline_days
    showAllIndustries.value = false
  } catch (cause) {
    if (current === version) error.value = cause instanceof Error ? cause.message : '市场情绪加载失败'
  } finally {
    if (current === version) loading.value = false
  }
}

async function loadCrowding() {
  const current = ++crowdingVersion
  crowdingLoading.value = true
  crowdingError.value = ''
  try {
    const response = await api.sentimentCrowding({ date_from: crowdingFrom.value, date_to: crowdingTo.value, window_days: windowDays.value, lookback_days: lookback.value || '', baseline_days: baseline.value || '' })
    if (current !== crowdingVersion) return
    crowding.value = response
    crowdingFrom.value = response.date_from
    crowdingTo.value = response.date_to
  } catch (cause) {
    if (current === crowdingVersion) crowdingError.value = cause instanceof Error ? cause.message : '拥挤度检验加载失败'
  } finally {
    if (current === crowdingVersion) crowdingLoading.value = false
  }
}

async function refresh() {
  await load()
  if (!error.value) await loadCrowding()
}

onMounted(refresh)

function pickLookback(value: number) {
  lookback.value = value
  void refresh()
}

function pickBaseline(value: number) {
  baseline.value = value
  void refresh()
}

function pickWindow(value: number) {
  windowDays.value = value
  void loadCrowding()
}

type HeatTone = 'surge' | 'warm' | 'flat' | 'cool' | 'new' | 'unknown'
function heat(item: SentimentIndustry): { text: string; tone: HeatTone } {
  if (item.baseline_share === null) return { text: '基线不足', tone: 'unknown' }
  if (item.heat_ratio === null) return { text: '新出现', tone: 'new' }
  const ratio = item.heat_ratio
  if (ratio >= 2) return { text: `升温 ×${ratio.toFixed(1)}`, tone: 'surge' }
  if (ratio >= 1.3) return { text: `升温 ×${ratio.toFixed(1)}`, tone: 'warm' }
  if (ratio >= 0.7) return { text: `持平 ×${ratio.toFixed(2)}`, tone: 'flat' }
  return { text: `降温 ×${ratio.toFixed(2)}`, tone: 'cool' }
}

// A warming industry only counts once a visible crowd is behind it.
const notableBloggers = computed(() => Math.max(10, Math.ceil((report.value?.active_bloggers || 0) * 0.02)))
const warmest = computed(() => (report.value?.industries || [])
  .filter((item) => item.bloggers >= notableBloggers.value && item.heat_ratio !== null)
  .sort((left, right) => (right.heat_ratio || 0) - (left.heat_ratio || 0))[0])
const newcomers = computed(() => (report.value?.industries || []).filter((item) => item.bloggers >= notableBloggers.value && heat(item).tone === 'new'))
const industries = computed(() => {
  const all = report.value?.industries || []
  return showAllIndustries.value ? all : all.slice(0, industryPreview)
})
const topShare = computed(() => report.value?.industries[0]?.share || 0)
const barWidth = (share: number) => `${topShare.value ? Math.max(2, (share / topShare.value) * 100) : 0}%`

const sourceLabel = (key: string) => signalSourceOptions.find((option) => option.key === key)?.label || key
function participationMix(stock: SentimentStock) {
  return participationOptions
    .map((option) => ({ key: option.key, label: option.label, count: stock.participation[option.key] || 0 }))
    .filter((item) => item.count > 0)
}
const signed = (value: number | null | undefined, digits = 1) => (value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${formatPercent(value, digits)}`)

const timelineOption = computed(() => {
  const days = report.value?.timeline || []
  return {
    tooltip: { trigger: 'axis', backgroundColor: '#2e2b26', borderWidth: 0, textStyle: { color: '#fff8ef' } },
    legend: { top: 0, right: 8, itemWidth: 12, itemHeight: 8, textStyle: { color: '#756d63', fontSize: 11 }, data: ['看多博主', '前 5 行业占比'] },
    grid: { left: 42, right: 46, top: 32, bottom: 26 },
    xAxis: { type: 'category', data: days.map((item) => item.date.slice(5)), axisLabel: { color: '#756d63' }, axisTick: { show: false } },
    yAxis: [
      { type: 'value', axisLabel: { color: '#756d63' }, splitLine: { lineStyle: { color: 'rgba(65,52,39,.08)' } } },
      { type: 'value', min: 0, max: 1, axisLabel: { color: '#756d63', formatter: (value: number) => `${Math.round(value * 100)}%` }, splitLine: { show: false } },
    ],
    series: [
      { name: '看多博主', type: 'bar', barWidth: 9, data: days.map((item) => item.bloggers), itemStyle: { color: 'rgba(185,94,67,.58)', borderRadius: [4, 4, 0, 0] } },
      { name: '前 5 行业占比', type: 'line', yAxisIndex: 1, smooth: true, symbol: 'none', connectNulls: true, data: days.map((item) => item.concentration), lineStyle: { color: '#4f7160', width: 2 } },
    ],
  }
})

// Every bar shares one scale across both cards.
const scale = computed(() => {
  let widest = 0.005
  for (const feature of crowding.value?.features || []) {
    for (const bucket of feature.buckets) {
      for (const value of [bucket.same_day_diff, bucket.same_day_diff_lower, bucket.same_day_diff_upper]) {
        if (value !== null) widest = Math.max(widest, Math.abs(value))
      }
    }
  }
  return Math.min(widest, 0.05)
})
const stableCount = computed(() => (crowding.value?.features || []).reduce((count, feature) => count + feature.buckets.filter((bucket) => bucket.stable).length, 0))
</script>

<template>
  <div class="sentiment-page">
    <PageHeader
      eyebrow="Crowd sentiment"
      title="人群挤向哪里，之后怎么走。"
      description="把所有博主近几天的看多推荐当成一个人群：看他们集中在哪些行业、比之前是升温还是降温，再按买入当天早上已知的热度，检验最拥挤的行业之后是继续跑赢还是掉头。行业按股票的证券主数据归类，板块点名单列。"
    />

    <section class="filter-bar">
      <div class="field"><label>截至推荐日</label><input v-model="date" type="date" @change="refresh" /></div>
      <div class="field">
        <label>回看</label>
        <div class="segmented"><button v-for="value in lookbackOptions" :key="value" type="button" :class="{ active: lookback === value }" @click="pickLookback(value)">{{ value }} 天</button></div>
      </div>
      <div class="field">
        <label>对比此前</label>
        <div class="segmented"><button v-for="value in baselineOptions" :key="value" type="button" :class="{ active: baseline === value }" @click="pickBaseline(value)">{{ value }} 天</button></div>
      </div>
      <button class="button" type="button" :disabled="loading" data-testid="refresh-sentiment" @click="refresh"><RefreshCw :size="16" :class="{ spin: loading }" />刷新</button>
    </section>

    <p v-if="error" class="error-banner">{{ error }}</p>
    <StatePanel v-if="!report && loading" loading />
    <template v-if="report">
      <StatePanel v-if="!report.active_bloggers" title="这段时间没有看多 A 股的推荐" description="换一个截至日期，或者把回看天数调长一些。" />
      <template v-else>
        <section class="metric-grid" style="--metric-columns: 4">
          <MetricCard label="看多博主" :value="formatNumber(report.active_bloggers, 0)" :note="`${report.window_from} 起 ${report.lookback_days} 天 · 此前平均 ${formatNumber(report.baseline_bloggers, 0)} 位`" :icon="UsersRound" tone="accent" />
          <MetricCard label="前 5 行业占比" :value="formatPercent(report.concentration)" :note="`此前 ${formatPercent(report.baseline_concentration)}，越高越扎堆`" :icon="Layers3" />
          <MetricCard label="最热行业" :value="report.industries[0]?.industry || '—'" :note="report.industries[0] ? `${formatPercent(report.industries[0].share, 0)} 的看多博主提到` : ''" :icon="Flame" />
          <MetricCard label="升温最快" :value="warmest?.industry || '—'" :note="warmest ? `占比是此前的 ${warmest.heat_ratio?.toFixed(1)} 倍${newcomers.length ? ` · 另有 ${newcomers.length} 个新出现` : ''}` : `至少 ${notableBloggers} 位博主才算`" :icon="Thermometer" />
        </section>

        <section class="content-grid">
          <article class="panel span-7 sentiment-industries" data-testid="sentiment-industries">
            <header class="panel-header">
              <div><h2>行业热度榜</h2><p>看多该行业股票的不同博主数；相对此前按同样 {{ report.lookback_days }} 天窗口的平均占比算，5 日涨幅是行业等权。</p></div>
              <span class="muted">{{ report.industries.length }} 个行业</span>
            </header>
            <div class="table-wrap">
              <table class="data-table sentiment-table">
                <thead><tr><th>#</th><th>行业</th><th>看多博主</th><th>相对此前</th><th>推荐最多</th><th>前 5 日</th></tr></thead>
                <tbody>
                  <tr v-for="item in industries" :key="item.industry">
                    <td class="mono muted">{{ item.rank }}</td>
                    <td><strong>{{ item.industry }}</strong><br /><small class="muted">{{ item.stock_count }} 只股票</small></td>
                    <td class="share-cell">
                      <div class="share-bar"><span :style="{ width: barWidth(item.share) }" /></div>
                      <small><strong>{{ item.bloggers }}</strong> 位 · {{ formatPercent(item.share, 1) }}</small>
                    </td>
                    <td><span class="heat-chip" :class="heat(item).tone">{{ heat(item).text }}</span></td>
                    <td class="stock-refs"><span v-for="stock in item.top_stocks" :key="stock.ts_code" :title="stock.ts_code">{{ stock.name }}<small>{{ stock.bloggers }}</small></span></td>
                    <td><span class="return-value" :class="returnTone(item.pre_return_5d)">{{ signed(item.pre_return_5d) }}</span></td>
                  </tr>
                </tbody>
              </table>
            </div>
            <button v-if="report.industries.length > industryPreview" class="link-button sentiment-more" type="button" @click="showAllIndustries = !showAllIndustries">{{ showAllIndustries ? '收起' : `显示全部 ${report.industries.length} 个行业` }}</button>
          </article>

          <div class="span-5 sentiment-side">
            <ChartPanel title="人群与集中度" :description="`近 30 天每天看多 A 股的博主数，和前 5 个行业占当天全部推荐的比例。`" :option="timelineOption" :height="260" />
            <article class="panel" data-testid="sentiment-sectors">
              <header class="panel-header"><div><h2>被直接点名的板块</h2><p>博主直接推荐板块本身（不展开成分股），按不同博主数。</p></div></header>
              <ul v-if="report.sectors.length" class="sector-list">
                <li v-for="sector in report.sectors" :key="sector.ts_code">
                  <span><strong>{{ sector.name }}</strong><small class="muted">{{ sector.sector_type === 'CONCEPT' ? '概念' : sector.sector_type === 'INDUSTRY' ? '行业' : sector.sector_type === 'REGION' ? '地域' : '板块' }}</small></span>
                  <span class="mono">{{ sector.bloggers }} <small class="muted">/ 此前 {{ sector.baseline_bloggers }}</small></span>
                </li>
              </ul>
              <p v-else class="muted sentiment-empty">这几天没有直接点名的板块。</p>
            </article>
          </div>

          <article class="panel span-12" data-testid="sentiment-stocks">
            <header class="panel-header"><div><h2>最拥挤的个股</h2><p>回看期内看多的不同博主最多的 30 只；“此前”是基线期 {{ report.baseline_days }} 天里推荐过它的博主数。价格只用截至日期当天及以前的行情。</p></div></header>
            <div class="table-wrap">
              <table class="data-table sentiment-table">
                <thead><tr><th>股票</th><th>博主</th><th>来源</th><th>参与类型</th><th>前 5 日涨幅</th><th>放量倍数</th></tr></thead>
                <tbody>
                  <tr v-for="stock in report.stocks" :key="stock.ts_code">
                    <td><strong>{{ stock.name }}</strong><br /><small class="mono muted">{{ stock.ts_code }} · {{ stock.industry }}</small></td>
                    <td><strong>{{ stock.bloggers }}</strong> <small class="muted">/ 此前 {{ stock.baseline_bloggers }}</small></td>
                    <td><span v-for="source in stock.sources" :key="source" class="source-tag">{{ sourceLabel(source) }}</span></td>
                    <td>
                      <span v-for="item in participationMix(stock)" :key="item.key" class="participation-chip" :class="item.key.toLowerCase()">{{ item.label }} {{ item.count }}</span>
                      <small v-if="stock.participation.unlabelled" class="muted">未标注 {{ stock.participation.unlabelled }}</small>
                    </td>
                    <td><span class="return-value" :class="returnTone(stock.pre_return_5d)">{{ signed(stock.pre_return_5d) }}</span></td>
                    <td><span :class="{ 'volume-hot': (stock.volume_ratio || 0) >= 2 }">{{ stock.volume_ratio === null ? '—' : `${stock.volume_ratio.toFixed(1)} 倍` }}</span></td>
                  </tr>
                </tbody>
              </table>
            </div>
          </article>
        </section>
      </template>
    </template>

    <section class="feature-lab" data-testid="sentiment-crowding">
      <header class="feature-lab-heading">
        <FlaskConical :size="22" />
        <div>
          <h2>最拥挤的行业，之后是继续跑还是掉头</h2>
          <p>每个买入日早上，按前一天为止的回看期给全部行业排热度名次，再看各行业从当天开盘起等权持有若干交易日的收益。「同日对比」只跟同一天的全部行业比，扣掉了大盘涨跌；95% 区间不含 0、前后两半同号、且至少 30 个样本才标「稳定」。订阅台 11 月下旬才全量接入，更早的日子人群很小，样本少时区间会很宽——这里只是观察，改推送要先有稳定结论。</p>
        </div>
      </header>
      <section class="filter-bar">
        <div class="field"><label>买入日从</label><input v-model="crowdingFrom" type="date" /></div>
        <div class="field"><label>到</label><input v-model="crowdingTo" type="date" /></div>
        <div class="field">
          <label>持有交易日</label>
          <div class="segmented"><button v-for="value in windowOptions" :key="value" type="button" :class="{ active: windowDays === value }" @click="pickWindow(value)">{{ value }} 日</button></div>
        </div>
        <button class="button" type="button" :disabled="crowdingLoading" data-testid="run-crowding" @click="loadCrowding"><FlaskConical :size="16" :class="{ spin: crowdingLoading }" />重新检验</button>
      </section>
      <p v-if="crowdingError" class="error-banner">{{ crowdingError }}</p>
      <template v-if="crowding">
        <p class="muted signal-rules" data-testid="crowding-overview">
          {{ crowding.date_from }} 至 {{ crowding.date_to }} 共 {{ crowding.overall.day_count }} 个买入日、{{ crowding.overall.signal_count }} 个行业样本，持有 {{ crowding.window_days }} 日：行业平均收益
          <span class="return-value" :class="returnTone(crowding.overall.avg_return_ratio)">{{ formatPercent(crowding.overall.avg_return_ratio, 2) }}</span>，上涨比例 {{ formatPercent(crowding.overall.win_rate) }}。<template v-if="crowding.split_date">前后两半以 {{ crowding.split_date }} 分界；</template>本次 {{ stableCount }} 个分桶稳定。
        </p>
        <StatePanel v-if="!crowding.overall.signal_count" title="还没有走完的持有期" description="换个更早的日期范围，或者缩短持有天数。" />
        <div v-else class="feature-grid">
          <article v-for="feature in crowding.features" :key="feature.key" class="panel feature-card" :data-testid="`crowding-${feature.key}`">
            <header class="panel-header"><div><h3>{{ feature.label }}</h3><p>{{ feature.description }}</p></div></header>
            <SignalBucketTable :buckets="feature.buckets" :scale="scale" count-label="样本 / 天" win-label="上涨比例" />
          </article>
        </div>
      </template>
      <StatePanel v-else-if="crowdingLoading" loading />
    </section>
  </div>
</template>
