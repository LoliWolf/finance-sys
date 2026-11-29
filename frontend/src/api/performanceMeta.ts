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

export function benchmarkLabel(meta: PerformanceMeta | null | undefined) {
  if (!meta?.benchmark_ts_code) return '基准'
  return meta.benchmark_name || meta.benchmark_ts_code
}
