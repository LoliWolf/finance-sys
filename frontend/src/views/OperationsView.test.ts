import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import OperationsView from './OperationsView.vue'
import type { OperationsOverview } from '../api/types'

const mocks = vi.hoisted(() => ({ operationsOverview: vi.fn(), rerunTaskRun: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))

// 23:30 in Shanghai is still the same calendar day in UTC, so the test does
// not depend on the machine's timezone.
function overview(): OperationsOverview {
  return {
    generated_at: '2026-12-14T23:30:00+08:00',
    timezone: 'Asia/Shanghai',
    days: 2,
    llm_pool: { capacity: 10, in_use: 3, waiting: 2 },
    llm_max_qps: 4,
    schedule: [
      { task_type: 12, key: 'ths_document_ingestion', label: '同花顺入库', group: 'ingestion', enabled: true, time: '01:00', rerunnable: true },
      { task_type: 14, key: 'consensus_notification', label: '多人共识推送', group: 'notification', enabled: true, time: '08:30', rerunnable: true },
    ],
    digest_deadline: '09:15',
    runs: [
      { id: 31, task_type: 12, label: '同花顺入库', task_key: '2026-12-14', manual: false, status: 'FAILED', scheduled_at: '2026-12-13T17:00:00Z', started_at: '2026-12-13T17:00:01Z', finished_at: '2026-12-13T17:40:00Z', duration_seconds: 2399, error: 'agent returned FAILED status: llm http 429', summary: {} },
      { id: 21, task_type: 12, label: '同花顺入库', task_key: '2026-12-13', manual: false, status: 'SUCCEEDED', scheduled_at: '2026-12-12T17:00:00Z', started_at: '2026-12-12T17:00:01Z', finished_at: '2026-12-12T19:00:00Z', duration_seconds: 7199, summary: { fetched: 2622, succeeded: 2600, failed: 22, not_stored: 0, acked: 2622 } },
    ],
    sources: [
      { source_type: 3, source: 'ths', label: '同花顺', days: [{ date: '2026-12-14', discovered: 0, planned: 0, invalid: 0, failed: 0, in_progress: 0 }, { date: '2026-12-13', discovered: 2622, planned: 857, invalid: 1765, failed: 22, in_progress: 0 }] },
    ],
    desks: [
      { source: 'ths', label: '同花顺', enabled: true, reachable: true, stats: { subscriptions: 586, enabled: 556, articles: 39000, pending: 12, acked: 38988, next_poll_at: null, last_run_at: '2026-12-14T15:20:00Z' }, checked_at: '2026-12-14T15:30:00Z' },
      { source: 'xueqiu', label: '雪球', enabled: true, reachable: false, error: 'connection refused', checked_at: '2026-12-14T15:30:00Z' },
    ],
    openlist: { enabled: true, latest_date: '2026-12-10', latest_file_count: 18, expected_date: '2026-12-11', behind: true, checked_at: '2026-12-14T15:30:00Z' },
    market_syncs: [{ id: 1474, trade_date: '2026-12-11', trading_day: true, status: 'PARTIAL_FAILED', missing_count: 523, upserted_count: 8100, finished_at: '2026-12-11T18:00:04Z' }],
    evaluation_runs: [],
    alerts_enabled: true,
    alert_topic: 'financesys-alerts',
    alerts: [{ id: 1, rule: 'task_failed', title: '同花顺入库失败', body: 'agent returned FAILED status', status: 'SENT', detected_at: '2026-12-13T17:41:00Z', sent_at: '2026-12-13T17:41:01Z' }],
  }
}

describe('OperationsView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.operationsOverview.mockResolvedValue(overview())
    mocks.rerunTaskRun.mockResolvedValue({ task_run_id: 77, task_type: 12, task_key: 'manual-x', status: 'QUEUED' })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('shows tonight, the live desks and the upstream gap', async () => {
    const wrapper = mount(OperationsView)
    await flushPromises()

    const timeline = wrapper.get('[data-testid="ops-timeline"]').text()
    expect(timeline).toContain('同花顺入库')
    expect(timeline).toContain('llm http 429')
    expect(timeline).toContain('今天没有启动')
    expect(wrapper.text()).toContain('3 / 10')
    expect(wrapper.text()).toContain('1 / 2 个订阅台在线')
    expect(wrapper.text()).toContain('缺 2026-12-11 的目录')
    expect(wrapper.text()).toContain('financesys-alerts')
    expect(mocks.operationsOverview).toHaveBeenCalledWith({ days: 7 })
    wrapper.unmount()
  })

  it('reruns the latest run after confirmation and refreshes', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const wrapper = mount(OperationsView)
    await flushPromises()

    await wrapper.get('[data-testid="rerun-ths_document_ingestion"]').trigger('click')
    await flushPromises()

    expect(confirm).toHaveBeenCalled()
    expect(mocks.rerunTaskRun).toHaveBeenCalledWith(31)
    expect(mocks.operationsOverview).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('任务 #77')
    wrapper.unmount()
  })

  it('does nothing when the rerun is not confirmed', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(false)
    const wrapper = mount(OperationsView)
    await flushPromises()
    await wrapper.get('[data-testid="rerun-ths_document_ingestion"]').trigger('click')
    expect(mocks.rerunTaskRun).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
