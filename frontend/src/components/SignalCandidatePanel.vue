<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Flag } from 'lucide-vue-next'
import { api } from '../api/client'
import type { SignalCandidate, SignalCandidateReport, SignalWindowStats } from '../api/types'
import { formatPercent, returnTone } from '../utils/format'
import { signalRuleText } from '../utils/signalRule'

const props = defineProps<{ benchmark: string }>()
const emit = defineEmits<{ inspect: [candidate: SignalCandidate] }>()

const report = ref<SignalCandidateReport | null>(null)
const error = ref('')
const loading = ref(false)
let version = 0

async function load() {
  const current = ++version
  loading.value = true
  error.value = ''
  try {
    const response = await api.signalCandidates({ benchmark: props.benchmark })
    if (current === version) report.value = response
  } catch (cause) {
    if (current === version) error.value = cause instanceof Error ? cause.message : '候选规则跟踪加载失败'
  } finally {
    if (current === version) loading.value = false
  }
}

onMounted(load)
watch(() => props.benchmark, load)

const signed = (value: number | null | undefined, digits = 2) => (value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${formatPercent(value, digits)}`)

function statusText(candidate: SignalCandidate) {
  const min = report.value?.min_signal_days ?? 0
  switch (candidate.status) {
    case 'NOT_STARTED':
      return `${candidate.frozen_from.slice(5)} 起记录`
    case 'COLLECTING':
      return `样本不足 ${candidate.signal_days}/${min} 天`
    case 'AHEAD':
      return '领先'
    case 'BEHIND':
      return '落后'
    default:
      return '暂无明显差异'
  }
}

const statusTone = (candidate: SignalCandidate) => ({ AHEAD: 'up', BEHIND: 'down', EVEN: 'even', NOT_STARTED: 'idle' } as Record<string, string>)[candidate.status] || 'collecting'

function windowOf(windows: SignalWindowStats[] | undefined, days: number) {
  return windows?.find((item) => item.window_days === days)
}

const cards = computed(() => (report.value?.candidates || []).map((candidate) => {
  const window = report.value?.window_days ?? 0
  const min = report.value?.min_signal_days ?? 1
  return {
    candidate,
    rule: signalRuleText(candidate.rule, report.value?.first_mention_days ?? 30),
    progress: Math.min(100, Math.round((candidate.signal_days / Math.max(min, 1)) * 100)),
    own: windowOf(candidate.candidate?.windows, window),
    base: windowOf(candidate.base_group?.windows, window),
  }
}))
</script>

<template>
  <section v-if="error || (report && report.candidates.length)" class="candidate-lab" data-testid="signal-candidates">
    <header class="candidate-lab-heading">
      <Flag :size="20" />
      <div>
        <h2>候选规则 · 样本外跟踪</h2>
        <p v-if="report">阈值是用冻结日之前的数据挑的，冻结日起的推送信号才算新数据；规则和推送都不改。持有 {{ report.window_days }} 日、攒够 {{ report.min_signal_days }} 个已出结果的信号日后看「同日比基础组多赚」：95% 区间整体高于 0 才算领先，领先了也先确认再改推送。</p>
      </div>
    </header>
    <p v-if="error" class="error-banner">{{ error }}</p>
    <div v-if="report" class="candidate-grid">
      <article v-for="card in cards" :key="card.candidate.key" class="panel candidate-card" :class="`tone-${statusTone(card.candidate)}`" :data-testid="`candidate-${card.candidate.key}`">
        <header class="candidate-card-header">
          <h3>{{ card.candidate.label }}</h3>
          <span class="candidate-status">{{ statusText(card.candidate) }}</span>
        </header>
        <p class="candidate-rule">规则：{{ card.rule }}<br />基础组：{{ card.candidate.base_label }} · {{ card.candidate.frozen_from }} 冻结</p>
        <div class="candidate-progress" :title="`${card.candidate.signal_days} / ${report.min_signal_days} 个信号日`"><span :style="{ width: `${card.progress}%` }" /></div>
        <dl class="candidate-metrics">
          <div>
            <dt>同日比基础多赚 · {{ report.window_days }} 日</dt>
            <dd>
              <span class="return-value" :class="returnTone(card.candidate.versus?.avg_diff)">{{ signed(card.candidate.versus?.avg_diff) }}</span>
              <small v-if="card.candidate.versus?.diff_lower !== null && card.candidate.versus?.diff_lower !== undefined" class="muted">{{ signed(card.candidate.versus.diff_lower) }} ~ {{ signed(card.candidate.versus.diff_upper) }}</small>
            </dd>
          </div>
          <div>
            <dt>候选 · 平均收益 / 胜率</dt>
            <dd><span class="return-value" :class="returnTone(card.own?.avg_return_ratio)">{{ formatPercent(card.own?.avg_return_ratio, 2) }}</span> <small class="muted">{{ formatPercent(card.own?.win_rate, 0) }} · {{ card.own?.sample_count ?? 0 }} 只</small></dd>
          </div>
          <div>
            <dt>基础 · 平均收益 / 胜率</dt>
            <dd><span class="return-value" :class="returnTone(card.base?.avg_return_ratio)">{{ formatPercent(card.base?.avg_return_ratio, 2) }}</span> <small class="muted">{{ formatPercent(card.base?.win_rate, 0) }} · {{ card.base?.sample_count ?? 0 }} 只</small></dd>
          </div>
        </dl>
        <button class="link-button candidate-inspect" type="button" :disabled="card.candidate.status === 'NOT_STARTED'" @click="emit('inspect', card.candidate)">在回测里看</button>
      </article>
    </div>
  </section>
</template>
