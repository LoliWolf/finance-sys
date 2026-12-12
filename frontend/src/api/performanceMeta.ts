import { computed, ref, type Ref } from 'vue'
import { api } from './client'
import type { PerformanceMeta } from './types'

let cached: Promise<PerformanceMeta> | null = null

// Windows, ranking defaults and the benchmark live in Nacos; pages read them
// once per session instead of hard-coding them. A failure is retried next call.
export function loadPerformanceMeta(): Promise<PerformanceMeta> {
  if (!cached) {
    cached = api.performanceMeta().catch((cause) => {
      cached = null
      throw cause
    })
  }
  return cached
}

// tsCode names a switchable benchmark; empty means the configured default.
export function benchmarkLabel(meta: PerformanceMeta | null | undefined, tsCode = '') {
  if (tsCode) return meta?.benchmarks?.find((item) => item.ts_code === tsCode)?.name || tsCode
  if (!meta?.benchmark_ts_code) return '基准'
  return meta.benchmark_name || meta.benchmark_ts_code
}

const benchmarkStorageKey = 'financesys.benchmark'
// One choice shared by every page that compares with a benchmark, kept across visits.
const storedBenchmark = ref(localStorage.getItem(benchmarkStorageKey) || '')

// The selected benchmark as a query value: '' keeps the configured default and its
// stored excess returns; a code that is no longer configured falls back to it.
export function useBenchmarkChoice(meta: Ref<PerformanceMeta | null>) {
  const options = computed(() => meta.value?.benchmarks || [])
  const benchmark = computed({
    get: () => (options.value.some((item) => !item.default && item.ts_code === storedBenchmark.value) ? storedBenchmark.value : ''),
    set: (value: string) => {
      storedBenchmark.value = value
      if (value) localStorage.setItem(benchmarkStorageKey, value)
      else localStorage.removeItem(benchmarkStorageKey)
    },
  })
  const label = computed(() => benchmarkLabel(meta.value, benchmark.value))
  return { benchmark, options, label }
}
