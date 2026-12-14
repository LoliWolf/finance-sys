<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { FlaskConical } from 'lucide-vue-next'
import { api } from '../api/client'
import type { SignalFeature, SignalFeatureAssetType, SignalFeatureBucket, SignalFeatureReport, SignalRule, SignalSourceKey } from '../api/types'
import StatePanel from './StatePanel.vue'
import { formatInterval, formatPercent, participationOptions, returnTone } from '../utils/format'

const emit = defineEmits<{ applyRule: [rule: SignalRule] }>()

const windowOptions = [1, 3, 5, 10]
const assetOptions: { value: SignalFeatureAssetType; label: string }[] = [
  { value: 'A_SHARE', label: 'A 股' },
  { value: 'ETF', label: 'ETF' },
  { value: 'SECTOR', label: '板块' },
  { value: 'HK_STOCK', label: '港股' },
]
const sourceKeys: SignalSourceKey[] = ['ths', 'eastmoney', 'xueqiu', 'openlist', 'manual']

const dateFrom = ref('')
const dateTo = ref('')
const windowDays = ref(5)
const assetType = ref<SignalFeatureAssetType>('A_SHARE')
const report = ref<SignalFeatureReport | null>(null)
const error = ref('')
const loading = ref(false)
let version = 0

async function load() {
  const current = ++version
  loading.value = true
  error.value = ''
  try {
    const response = await api.signalFeatures({ date_from: dateFrom.value, date_to: dateTo.value, window_days: windowDays.value, asset_type: assetType.value })
    if (current !== version) return
    report.value = response
    dateFrom.value = response.date_from
    dateTo.value = response.date_to
  } catch (cause) {
    if (current !== version) return
    error.value = cause instanceof Error ? cause.message : '特征分桶加载失败'
  } finally {
    if (current === version) loading.value = false
  }
}

onMounted(load)

function pickWindow(value: number) {
  windowDays.value = value
  void load()
}

function pickAsset(value: SignalFeatureAssetType) {
  assetType.value = value
  void load()
}

const signed = (value: number | null | undefined) => (value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${formatPercent(value, 2)}`)

// Every bar shares one scale: the widest interval bound in the report,
// capped so a single noisy bucket does not flatten the others.
const scale = computed(() => {
  let widest = 0.005
  for (const feature of report.value?.features || []) {
    for (const bucket of feature.buckets) {
      for (const value of [bucket.same_day_diff, bucket.same_day_diff_lower, bucket.same_day_diff_upper]) {
        if (value !== null) widest = Math.max(widest, Math.abs(value))
      }
    }
  }
  return Math.min(widest, 0.05)
})
const position = (value: number) => 50 + Math.max(-50, Math.min(50, (value / scale.value) * 50))
function span(from: number, to: number) {
  const left = Math.min(position(from), position(to))
  return { left: `${left}%`, width: `${Math.max(position(from), position(to)) - left}%` }
}

// The rule a bucket can seed in the backtest: a cap at its upper bound, or
// keeping only that kind of signal.
function seedFor(feature: SignalFeature, bucket: SignalFeatureBucket): { label: string; rule: SignalRule } | null {
  switch (feature.key) {
    case 'pre_return_5d':
      return bucket.upper === undefined ? null : { label: `涨幅低于 ${formatPercent(bucket.upper, 0)}`, rule: { max_pre_return_5d: bucket.upper } }
    case 'volume_ratio':
      return bucket.upper === undefined ? null : { label: `放量低于 ${bucket.upper} 倍`, rule: { max_volume_ratio: bucket.upper } }
    case 'consensus':
      return bucket.upper === undefined ? null : { label: `不超过 ${bucket.upper - 1} 位`, rule: { max_bloggers: bucket.upper - 1 } }
    case 'first_mention':
      return bucket.key === 'first' ? { label: '只要首次提及', rule: { first_mention_only: true } } : null
    case 'source': {
      const key = sourceKeys.find((item) => item === bucket.key)
      return key ? { label: `只要${bucket.label}`, rule: { sources: [key] } } : null
    }
    case 'participation': {
      const key = participationOptions.find((option) => option.key === bucket.key)?.key
      return key ? { label: `只要${bucket.label}`, rule: { participation: [key] } } : null
    }
  }
  return null
}

const cards = computed(() => (report.value?.features || []).map((feature) => ({
  feature,
  rows: feature.buckets.map((bucket) => ({
    bucket,
    seed: seedFor(feature, bucket),
    fill: bucket.same_day_diff === null ? null : span(0, bucket.same_day_diff),
    whisker: bucket.same_day_diff_lower === null || bucket.same_day_diff_upper === null ? null : span(bucket.same_day_diff_lower, bucket.same_day_diff_upper),
  })),
})))
const stableCount = computed(() => cards.value.reduce((count, card) => count + card.rows.filter((row) => row.bucket.stable).length, 0))
const assetLabel = computed(() => assetOptions.find((option) => option.value === report.value?.asset_type)?.label || '')
</script>

<template>
  <section class="feature-lab" data-testid="signal-features">
    <header class="feature-lab-heading">
      <FlaskConical :size="22" />
      <div>
        <h2>哪类推荐跑赢同期全部新推荐</h2>
        <p>每只股票在每个买入日算一个信号（多位博主推荐同一只只算一次），按买入前已经知道的特征分桶。「同日对比」只跟同一天买入的全部信号比，扣掉了大盘涨跌和碰上好日子的运气；95% 区间不含 0、前后两半同号、且至少 30 个信号才标「稳定」。分桶很多，偶尔冒出假信号是常态：稳定的也要再用回测里的候选规则、并等新数据验证后，才值得改推送。</p>
      </div>
    </header>

    <section class="filter-bar">
      <div class="field"><label>推荐开始</label><input v-model="dateFrom" type="date" /></div>
      <div class="field"><label>推荐结束</label><input v-model="dateTo" type="date" /></div>
      <div class="field">
        <label>持有交易日</label>
        <div class="segmented"><button v-for="value in windowOptions" :key="value" type="button" :class="{ active: windowDays === value }" @click="pickWindow(value)">{{ value }} 日</button></div>
      </div>
      <div class="field">
        <label>市场</label>
        <div class="segmented"><button v-for="option in assetOptions" :key="option.value" type="button" :class="{ active: assetType === option.value }" @click="pickAsset(option.value)">{{ option.label }}</button></div>
      </div>
      <button class="button" type="button" :disabled="loading" data-testid="run-features" @click="load"><FlaskConical :size="16" :class="{ spin: loading }" />重新分桶</button>
    </section>

    <p v-if="error" class="error-banner">{{ error }}</p>
    <template v-if="report">
      <p class="muted signal-rules" data-testid="feature-overview">
        {{ assetLabel }} {{ report.date_from }} 至 {{ report.date_to }} 推荐的 {{ report.overall.signal_count }} 个信号、{{ report.overall.day_count }} 个买入日，持有 {{ report.window_days }} 日：平均收益
        <span class="return-value" :class="returnTone(report.overall.avg_return_ratio)">{{ formatPercent(report.overall.avg_return_ratio, 2) }}</span>，平均超额
        <span class="return-value" :class="returnTone(report.overall.avg_excess_return_ratio)">{{ formatPercent(report.overall.avg_excess_return_ratio, 2) }}</span>（对比 {{ report.benchmark_ts_code }}），胜率 {{ formatPercent(report.overall.win_rate) }}。前后两半以 {{ report.split_date }} 买入日分界；本次 {{ stableCount }} 个分桶稳定。
      </p>
      <StatePanel v-if="!report.overall.signal_count" title="这段时间没有已出结果的推荐" description="换个日期范围或更短的持有天数试试。" />
      <div v-else class="feature-grid">
        <article v-for="card in cards" :key="card.feature.key" class="panel feature-card" :data-testid="`feature-${card.feature.key}`">
          <header class="panel-header">
            <div>
              <h3>{{ card.feature.label }}<span v-if="card.feature.multi" class="multi-chip">可重叠</span></h3>
              <p>{{ card.feature.description }}</p>
            </div>
          </header>
          <div class="table-wrap">
            <table class="data-table feature-table">
              <thead><tr><th>分桶</th><th>信号 / 天</th><th>胜率</th><th>平均收益</th><th>同日对比 · 95% 区间</th><th>前半 / 后半</th><th /></tr></thead>
              <tbody>
                <tr v-for="row in card.rows" :key="row.bucket.key" :class="{ 'is-stable': row.bucket.stable }">
                  <td><strong>{{ row.bucket.label }}</strong><span v-if="row.bucket.stable" class="stable-chip" :class="returnTone(row.bucket.same_day_diff)">稳定</span></td>
                  <td>{{ row.bucket.signal_count }} <small class="muted">/ {{ row.bucket.day_count }}</small></td>
                  <td>{{ formatPercent(row.bucket.win_rate, 0) }}<br /><small class="muted">{{ formatInterval(row.bucket.win_rate_lower, row.bucket.win_rate_upper) }}</small></td>
                  <td><span class="return-value" :class="returnTone(row.bucket.avg_return_ratio)">{{ formatPercent(row.bucket.avg_return_ratio, 2) }}</span></td>
                  <td class="diff-cell">
                    <div class="diff-bar" aria-hidden="true">
                      <span class="diff-axis" />
                      <span v-if="row.whisker" class="diff-whisker" :style="row.whisker" />
                      <span v-if="row.fill" class="diff-fill" :class="returnTone(row.bucket.same_day_diff)" :style="row.fill" />
                    </div>
                    <small><span class="return-value" :class="returnTone(row.bucket.same_day_diff)">{{ signed(row.bucket.same_day_diff) }}</span> <span class="muted">{{ row.bucket.same_day_diff_lower === null ? '天数太少' : `${signed(row.bucket.same_day_diff_lower)} ~ ${signed(row.bucket.same_day_diff_upper)}` }}</span></small>
                  </td>
                  <td><span class="return-value" :class="returnTone(row.bucket.first_half_diff)">{{ signed(row.bucket.first_half_diff) }}</span> <small class="muted">/</small> <span class="return-value" :class="returnTone(row.bucket.second_half_diff)">{{ signed(row.bucket.second_half_diff) }}</span></td>
                  <td><button v-if="row.seed" class="link-button rule-seed" type="button" :title="`在上方回测里加上「${row.seed.label}」的候选规则`" @click="emit('applyRule', row.seed.rule)">{{ row.seed.label }}</button></td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>
      </div>
    </template>
    <StatePanel v-else-if="!error" loading />
  </section>
</template>
