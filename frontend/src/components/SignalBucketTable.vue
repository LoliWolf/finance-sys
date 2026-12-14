<script setup lang="ts">
import { computed } from 'vue'
import type { SignalFeatureBucket } from '../api/types'
import { formatInterval, formatPercent, returnTone } from '../utils/format'

// One feature's buckets against everything of the same days. scale is the
// widest same-day bound the bars share across a report, so cards compare.
const props = withDefaults(defineProps<{ buckets: SignalFeatureBucket[]; scale: number; countLabel?: string; winLabel?: string }>(), {
  countLabel: '信号 / 天',
  winLabel: '胜率',
})

const signed = (value: number | null | undefined) => (value === null || value === undefined ? '—' : `${value > 0 ? '+' : ''}${formatPercent(value, 2)}`)
const position = (value: number) => 50 + Math.max(-50, Math.min(50, (value / props.scale) * 50))
function span(from: number, to: number) {
  const left = Math.min(position(from), position(to))
  return { left: `${left}%`, width: `${Math.max(position(from), position(to)) - left}%` }
}

const rows = computed(() => props.buckets.map((bucket) => ({
  bucket,
  fill: bucket.same_day_diff === null ? null : span(0, bucket.same_day_diff),
  whisker: bucket.same_day_diff_lower === null || bucket.same_day_diff_upper === null ? null : span(bucket.same_day_diff_lower, bucket.same_day_diff_upper),
})))
</script>

<template>
  <div class="table-wrap">
    <table class="data-table feature-table">
      <thead><tr><th>分桶</th><th>{{ countLabel }}</th><th>{{ winLabel }}</th><th>平均收益</th><th>同日对比 · 95% 区间</th><th>前半 / 后半</th><th v-if="$slots.action" /></tr></thead>
      <tbody>
        <tr v-for="row in rows" :key="row.bucket.key" :class="{ 'is-stable': row.bucket.stable }">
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
          <td v-if="$slots.action"><slot name="action" :bucket="row.bucket" /></td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
