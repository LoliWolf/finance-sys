import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SignalsView from './SignalsView.vue'

const mocks = vi.hoisted(() => ({ signalsToday: vi.fn(), signalBacktest: vi.fn(), signalFeatures: vi.fn(), signalCandidates: vi.fn(), performanceMeta: vi.fn(), push: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: mocks.push }) }))

const windows = (avg: number) => [1, 3, 5, 10].map((window_days) => ({ window_days, sample_count: 4, pending_count: 1, missing_count: 0, win_count: 2, win_rate: 0.5, avg_return_ratio: avg, median_return_ratio: avg, excess_sample_count: 4, avg_excess_return_ratio: avg / 2, beat_rate: 0.5 }))
const item = (ts_code: string, status: 'READY' | 'PENDING' = 'READY') => ({ ts_code, name: `名${ts_code}`, entry_date: '2026-12-02', return_ratio: status === 'READY' ? 0.021 : null, excess_return_ratio: status === 'READY' ? 0.01 : null, benchmark_return_ratio: 0.011, status })
const group = (key: string, label: string, items: ReturnType<typeof item>[]) => ({
  key, label, signal_days: 1, item_count: items.length, windows: windows(0.02),
  curve: [{ date: '2026-12-02', equity: 1.01, positions: 1 }], days: [{ date: '2026-12-02', item_count: items.length, sample_count: 1, avg_return_ratio: 0.02, avg_excess_return_ratio: 0.01, items: key === 'pool' ? undefined : items }],
})
const bucket = (key: string, label: string, diff: number | null, extra: Record<string, unknown> = {}) => ({
  key, label, signal_count: 40, day_count: 12, win_count: 22, win_rate: 0.55, win_rate_lower: 0.4, win_rate_upper: 0.69,
  avg_return_ratio: 0.012, avg_excess_return_ratio: 0.008, same_day_diff: diff, same_day_diff_lower: diff === null ? null : diff - 0.005,
  same_day_diff_upper: diff === null ? null : diff + 0.005, first_half_diff: diff, second_half_diff: diff, stable: diff !== null && Math.abs(diff) > 0.005, ...extra,
})
const featureReport = {
  date_from: '2026-10-15', date_to: '2026-12-13', window_days: 5, asset_type: 'A_SHARE', benchmark_ts_code: '510300.SH', consensus_lookback_days: 3,
  first_mention_days: 30, ranking_window_days: 5, ranking_lookback_days: 30, split_date: '2026-11-26',
  overall: { ...bucket('all', '全部信号', null), signal_count: 8518, day_count: 16 },
  features: [
    { key: 'volume_ratio', label: '放量倍数', description: '买入前最后一个交易日的成交额 ÷ 再之前 20 个交易日的平均成交额', multi: false,
      buckets: [bucket('b0', '低于 0.8 倍', 0.011, { upper: 0.8 }), bucket('b1', '0.8~1.2 倍', -0.001, { lower: 0.8, upper: 1.2 }), bucket('unknown', '数据不足', null)] },
    { key: 'source', label: '来源', description: '推荐来自哪个订阅台', multi: true, buckets: [bucket('xueqiu', '雪球', -0.007)] },
    { key: 'participation', label: '参与类型', description: '抽取模型按作者的参与方式标注', multi: true,
      buckets: [bucket('BUY', '本人买入', 0.004), bucket('unlabelled', '未标注', 0)] },
  ],
}

const versus = (avg: number | null, days: number) => [1, 3, 5, 10].map((window_days) => ({ window_days, day_count: days, avg_diff: avg, diff_lower: avg === null ? null : avg - 0.004, diff_upper: avg === null ? null : avg + 0.004 }))
const candidateReport = {
  date: '2026-12-29', window_days: 5, min_signal_days: 10, first_mention_days: 30, benchmark_ts_code: '510300.SH', latest_session: '2026-12-26',
  candidates: [
    { key: 'pool_quiet', label: '全部新推荐 · 只买缩量', base: 'pool', base_label: '同期全部新推荐', frozen_from: '2026-12-14', date_from: '2026-12-14', date_to: '2026-12-29',
      rule: { max_volume_ratio: 0.8 }, status: 'AHEAD', signal_days: 11, versus: versus(0.012, 11)[2],
      candidate: { ...group('candidate:pool_quiet', '全部新推荐 · 只买缩量', []), base_key: 'base:pool_quiet', versus: versus(0.012, 11) },
      base_group: group('base:pool_quiet', '同期全部新推荐', []) },
    { key: 'consensus_cool', label: '多人共识 · 去掉放量', base: 'consensus', base_label: '规则回放 · 多人共识', frozen_from: '2027-01-05',
      rule: { max_volume_ratio: 2 }, status: 'NOT_STARTED', signal_days: 0 },
  ],
}

describe('signal lab', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.performanceMeta.mockResolvedValue({ windows: [1, 5], default_window_days: 5, default_min_sample_count: 5, default_sort: 'win_rate', sorts: [], benchmark_ts_code: '510300.SH', benchmark_name: '沪深300ETF', quote_source: 'TUSHARE', calc_version: 'v4', benchmarks: [{ ts_code: '510300.SH', name: '沪深300ETF', default: true }], sources: [] })
    mocks.signalsToday.mockResolvedValue({
      date: '2026-12-13', generated_at: '2026-12-13T07:00:00+08:00', ingestion_deadline: '09:15',
      entries: [
        { kind: 'CONSENSUS', label: '多人共识', status: 'PREVIEW', scheduled_time: '08:30', result: { kind: 'CONSENSUS', dry_run: true, sent: false, items: [{ symbol: '600001.SH', security_name: '一号', blogger_count: 7, recommend_date: '2026-12-12' }], truncated_count: 3 } },
        { kind: 'TOP_BLOGGER', label: '高胜率博主', status: 'SENT', scheduled_time: '08:30', finished_at: '2026-12-13T00:30:05Z', result: { kind: 'TOP_BLOGGER', dry_run: false, sent: true, items: [{ symbol: '600003.SH', security_name: '三号', blogger_id: 7, recommend_date: '2026-12-12' }], truncated_count: 0, bloggers: [{ rank: 1, blogger_id: 7, blogger_name: '高手', evaluated_count: 9, win_count: 6, win_rate: 0.67, evaluated_article_count: 4, article_win_count: 3, article_win_rate: 0.75, article_win_rate_lower: 0.3, beat_rate: null, new_count: 1 }] } },
      ],
    })
    mocks.signalBacktest.mockResolvedValue({
      params: { date_from: '2026-11-14', date_to: '2026-12-13', hold_days: 5, top_n: 3, ranking_lookback_days: 30, ranking_window_days: 5, min_article_count: 3, recommendation_lookback_days: 3, min_bloggers: 5, consensus_lookback_days: 3, cooldown_days: 7, consensus_time: '08:30', top_blogger_time: '08:30' },
      benchmark_ts_code: '510300.SH', latest_session: '2026-12-11', hold_days: 5, windows: [1, 3, 5, 10],
      groups: [group('actual_consensus', '实际推送 · 多人共识', [item('600001.SH')]), group('replay_consensus', '规则回放 · 多人共识', [item('600002.SH', 'PENDING')]), group('pool', '同期全部新推荐', [])],
      benchmark_curve: [{ date: '2026-12-02', equity: 1.0, positions: 1 }],
    })
    mocks.signalFeatures.mockResolvedValue(featureReport)
    mocks.signalCandidates.mockResolvedValue(candidateReport)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })
  function render() {
    const wrapper = mount(SignalsView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    return wrapper
  }

  it('shows the preview before the push and the pushed digest after it', async () => {
    const wrapper = render()
    await flushPromises()
    const consensus = wrapper.get('[data-testid="today-CONSENSUS"]').text()
    expect(consensus).toContain('预览 · 08:30 推送')
    expect(consensus).toContain('一号 600001.SH')
    expect(consensus).toContain('7 位博主')
    expect(consensus).toContain('另有 3 只')
    const top = wrapper.get('[data-testid="today-TOP_BLOGGER"]')
    expect(top.text()).toContain('已推送 08:30')
    expect(top.text()).toContain('三号 600003.SH')
    await top.get('.link-button').trigger('click')
    expect(mocks.push).toHaveBeenCalledWith('/bloggers/7')
  })

  it('compares the groups and lists the selected day', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenCalledWith(expect.objectContaining({ hold_days: 5, date_from: '', benchmark: '' }))
    const summary = wrapper.get('[data-testid="signal-summary"]').text()
    expect(summary).toContain('实际推送 · 多人共识')
    expect(summary).toContain('同期全部新推荐')
    const detail = wrapper.get('[data-testid="signal-day-detail"]').text()
    expect(detail).toContain('名600001.SH')
    expect(detail).toContain('未到期')
    expect(detail).not.toContain('同期全部新推荐')

    await wrapper.findAll('.segmented button').find((button) => button.text() === '前 5')?.trigger('click')
    await wrapper.findAll('.segmented button').find((button) => button.text() === '10 日')?.trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ hold_days: 10, top_n: 5, date_from: '2026-11-14', date_to: '2026-12-13' }))
  })

  it('leaves chased limit-ups out of the replay unless kept, and lists what today left out', async () => {
    mocks.signalsToday.mockResolvedValue({
      date: '2026-12-13', generated_at: '2026-12-13T07:00:00+08:00',
      entries: [{ kind: 'CONSENSUS', label: '多人共识', status: 'PREVIEW', scheduled_time: '08:30', result: { kind: 'CONSENSUS', dry_run: true, sent: false, skip_reason: 'NOTHING_NEW', items: [], truncated_count: 0,
        limit_up_items: [{ symbol: '600010.SH', security_name: '十号', blogger_count: 6, limit_up: 'CLOSED' }, { symbol: '300011.SZ', security_name: '十一号', blogger_count: 5, limit_up: 'TOUCHED' }] } }],
    })
    const base = await mocks.signalBacktest()
    mocks.signalBacktest.mockResolvedValue({ ...base, params: { ...base.params, include_limit_up: false, limit_up_excluded: { replay_consensus: 2, replay_top_blogger: 0, pool: 41 } } })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-testid="limit-up-items"]').text()).toContain('追涨未列入：十号 600010.SH（涨停）、十一号 300011.SZ（炸板）')
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ include_limit_up: '' }))
    expect(wrapper.text()).toContain('回放和全部新推荐不追涨：买入前一交易日收盘涨停或炸板的 A 股不买（回放共识去掉 2 只、回放高胜率 0 只、全部新推荐 41 只）')

    mocks.signalBacktest.mockResolvedValue({ ...base, params: { ...base.params, include_limit_up: true } })
    await wrapper.get('[data-testid="limit-up-toggle"]').findAll('button').find((button) => button.text() === '保留')?.trigger('click')
    await wrapper.get('[data-testid="run-backtest"]').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ include_limit_up: true }))
    expect(wrapper.text()).toContain('回放和全部新推荐含追涨。')
  })

  it('replays a candidate rule set in the rule bar', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenCalledWith(expect.objectContaining({ rule_max_volume_ratio: '', rule_first_mention: '', rule_sources: '' }))
    const bar = wrapper.get('[data-testid="rule-bar"]')
    expect(bar.find('[data-testid="clear-rule"]').exists()).toBe(false)
    await bar.findAll('.segmented button').find((button) => button.text() === '0.8 倍')?.trigger('click')
    await bar.findAll('.segmented button').find((button) => button.text() === '雪球')?.trigger('click')
    await bar.get('input[type="checkbox"]').setValue(true)
    mocks.signalBacktest.mockResolvedValueOnce({
      ...(await mocks.signalBacktest.mock.results[0].value),
      params: { ...(await mocks.signalBacktest.mock.results[0].value).params, first_mention_days: 30, rule: { max_volume_ratio: 0.8, first_mention_only: true, sources: ['xueqiu'] } },
    })
    await wrapper.get('[data-testid="run-backtest"]').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ rule_max_volume_ratio: 0.8, rule_first_mention: true, rule_sources: 'xueqiu', rule_max_pre_return_5d: '' }))
    expect(wrapper.text()).toContain('候选规则：放量低于 0.8 倍，首次提及（此前 30 天无人推荐），来源为雪球')

    await wrapper.get('[data-testid="clear-rule"]').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ rule_max_volume_ratio: '', rule_first_mention: '', rule_sources: '', rule_participation: '' }))
  })

  it('filters the replay by participation type', async () => {
    const wrapper = render()
    await flushPromises()
    const participation = wrapper.get('[data-testid="rule-participation"]')
    await participation.findAll('button').find((button) => button.text() === '买入')?.trigger('click')
    await participation.findAll('button').find((button) => button.text() === '持有')?.trigger('click')
    mocks.signalBacktest.mockResolvedValueOnce({
      ...(await mocks.signalBacktest.mock.results[0].value),
      params: { ...(await mocks.signalBacktest.mock.results[0].value).params, first_mention_days: 30, rule: { participation: ['BUY', 'HOLD'] } },
    })
    await wrapper.get('[data-testid="run-backtest"]').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ rule_participation: 'BUY,HOLD', rule_sources: '' }))
    expect(wrapper.text()).toContain('候选规则：参与类型为买入或持有')
  })

  it('buckets the signals by feature and seeds the rule from a bucket', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.signalFeatures).toHaveBeenCalledWith(expect.objectContaining({ window_days: 5, asset_type: 'A_SHARE', date_from: '' }))
    const panel = wrapper.get('[data-testid="signal-features"]')
    expect(panel.get('[data-testid="feature-overview"]').text()).toContain('8518 个信号')
    const volume = panel.get('[data-testid="feature-volume_ratio"]')
    expect(volume.text()).toContain('低于 0.8 倍')
    expect(volume.text()).toContain('+1.10%')
    expect(volume.text()).toContain('稳定')
    expect(volume.text()).toContain('天数太少')
    expect(panel.get('[data-testid="feature-source"]').text()).toContain('可重叠')

    await volume.findAll('.rule-seed').find((button) => button.text() === '放量低于 0.8 倍')?.trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ rule_max_volume_ratio: 0.8 }))

    const participation = panel.get('[data-testid="feature-participation"]')
    expect(participation.findAll('.rule-seed').map((button) => button.text())).toEqual(['只要本人买入'])
    await participation.get('.rule-seed').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ rule_max_volume_ratio: 0.8, rule_participation: 'BUY' }))

    await panel.findAll('.segmented button').find((button) => button.text() === '港股')?.trigger('click')
    await flushPromises()
    expect(mocks.signalFeatures).toHaveBeenLastCalledWith(expect.objectContaining({ asset_type: 'HK_STOCK', date_from: '2026-10-15', date_to: '2026-12-13' }))
  })
})

describe('candidate tracking', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.performanceMeta.mockResolvedValue({ windows: [1, 5], default_window_days: 5, default_min_sample_count: 5, default_sort: 'win_rate', sorts: [], benchmark_ts_code: '510300.SH', benchmark_name: '沪深300ETF', quote_source: 'TUSHARE', calc_version: 'v4', benchmarks: [{ ts_code: '510300.SH', name: '沪深300ETF', default: true }], sources: [] })
    mocks.signalsToday.mockResolvedValue({ date: '2026-12-29', generated_at: '2026-12-29T07:00:00+08:00', entries: [] })
    mocks.signalBacktest.mockResolvedValue({
      params: { date_from: '2026-11-30', date_to: '2026-12-29', hold_days: 5, top_n: 3, ranking_lookback_days: 30, ranking_window_days: 5, min_article_count: 3, recommendation_lookback_days: 3, min_bloggers: 5, consensus_lookback_days: 3, cooldown_days: 7, consensus_time: '08:30', top_blogger_time: '08:30', first_mention_days: 30 },
      benchmark_ts_code: '510300.SH', latest_session: '2026-12-26', hold_days: 5, windows: [1, 3, 5, 10],
      groups: [group('pool', '同期全部新推荐', []), { ...group('rule_pool', '候选规则 · 全部新推荐', []), base_key: 'pool', versus: versus(0.0123, 9) }],
      benchmark_curve: [{ date: '2026-12-02', equity: 1.0, positions: 1 }],
    })
    mocks.signalFeatures.mockResolvedValue(featureReport)
    mocks.signalCandidates.mockResolvedValue(candidateReport)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })

  it('shows each frozen rule against its base and replays it on demand', async () => {
    const wrapper = mount(SignalsView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    await flushPromises()
    expect(mocks.signalCandidates).toHaveBeenCalledWith({ benchmark: '' })
    const quiet = wrapper.get('[data-testid="candidate-pool_quiet"]')
    expect(quiet.text()).toContain('领先')
    expect(quiet.text()).toContain('放量低于 0.8 倍')
    expect(quiet.text()).toContain('+1.20%')
    expect(quiet.text()).toContain('+0.80% ~ +1.60%')
    const later = wrapper.get('[data-testid="candidate-consensus_cool"]')
    expect(later.text()).toContain('01-05 起记录')
    expect(later.get('.candidate-inspect').attributes('disabled')).toBeDefined()

    const summary = wrapper.get('[data-testid="signal-summary"]').text()
    expect(summary).toContain('同日比基础组')
    expect(summary).toContain('+1.23%')
    expect(summary).toContain('9 天')

    await quiet.get('.candidate-inspect').trigger('click')
    await flushPromises()
    expect(mocks.signalBacktest).toHaveBeenLastCalledWith(expect.objectContaining({ date_from: '2026-12-14', date_to: '', rule_max_volume_ratio: 0.8, rule_first_mention: '', rule_sources: '', include_limit_up: true }))
  })

  it('stays out of the way when no rule is tracked', async () => {
    mocks.signalCandidates.mockResolvedValue({ ...candidateReport, candidates: [] })
    const wrapper = mount(SignalsView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.find('[data-testid="signal-candidates"]').exists()).toBe(false)
  })
})
