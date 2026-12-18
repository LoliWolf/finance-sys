<script setup lang="ts">
import type { PoolSample } from '../api/types'
import { participationLabel } from '../utils/format'

defineProps<{ samples: PoolSample[] }>()

const outcomeLabels: Record<PoolSample['outcome'], string> = { RECOMMENDED: '出推荐', NONE: '没出推荐', FAILED: '分析失败' }
</script>

<!-- The admission samples of one account and what the extraction made of each. -->
<template>
  <ul class="pool-sample-list">
    <li v-for="sample in samples" :key="sample.id">
      <span class="category-chip" :class="{ recommended: sample.outcome === 'RECOMMENDED', never_recommended: sample.outcome === 'FAILED' }">{{ outcomeLabels[sample.outcome] }}</span>
      <a v-if="sample.url" :href="sample.url" target="_blank" rel="noreferrer">{{ sample.title || `帖子 ${sample.status_id}` }}</a>
      <span v-else>{{ sample.title || `帖子 ${sample.status_id}` }}</span>
      <small class="muted"> · {{ sample.published_at?.slice(0, 10) }} · {{ sample.text_chars }} 字</small>
      <div v-if="sample.targets.length" class="pool-sample-targets">
        <span v-for="target in sample.targets" :key="target.ts_code">
          {{ target.name || target.ts_code }}<template v-if="target.participation_type">（{{ participationLabel(target.participation_type) }}）</template><template v-if="target.evidence">：{{ target.evidence }}</template>
        </span>
      </div>
      <small v-if="sample.error" class="return-value negative"> {{ sample.error }}</small>
    </li>
  </ul>
</template>
