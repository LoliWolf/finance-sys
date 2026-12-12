import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import DashboardView from './DashboardView.vue'
import PageExportButton from '../components/PageExportButton.vue'

const mocks = vi.hoisted(() => ({ bloggerRankings: vi.fn(), rankingPersistence: vi.fn(), performanceMeta: vi.fn(), pageExport: vi.fn(), push: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: mocks.push }) }))

function ranking(rank: number, id: number, name: string) {
  return { rank, blogger_id: id, blogger_name: name, institution: '', sample_count: 10, evaluated_count: 8, pending_count: 1, incomplete_count: 1, win_count: 5, win_rate: 0.625, article_count: 4, evaluated_article_count: 3, article_win_count: 2, article_win_rate: 0.67, avg_return_ratio: 0.02, median_return_ratio: 0.01, best_return_ratio: 0.1, worst_return_ratio: -0.05, avg_max_drawdown_ratio: -0.03, performance_score: 60, win_rate_shrunk: 0.55, avg_excess_return_shrunk: 0.004 }
}
function response(items: ReturnType<typeof ranking>[]) {
  return { window_days: 30, overview: { total_bloggers: 120, evaluated_recommendations: 900, pending_recommendations: 10, incomplete_recommendations: 2, average_win_rate: 0.52, average_return_ratio: 0.01, article_count: 300, evaluated_article_count: 280, article_win_count: 150, article_win_rate: 0.54 }, shrinkage: { win_rate_prior_mean: 0.45, win_rate_half_weight_samples: 66, excess_prior_mean: -0.002, excess_between_sd: 0.016, excess_within_sd: 0.12, excess_half_weight_samples: 53 }, items }
}
const debounce = () => new Promise((resolve) => setTimeout(resolve, 300))

describe('dashboard blogger search', () => {
  const wrappers: VueWrapper[] = []
  function render() {
    const wrapper = mount(DashboardView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    return wrapper
  }
  const rowNames = (wrapper: VueWrapper) => wrapper.findAll('.ranking-panel tbody tr.clickable').map((row) => [row.find('.rank-number').text(), row.find('strong').text()])

  beforeEach(() => {
    vi.resetAllMocks()
    mocks.performanceMeta.mockResolvedValue({
      windows: [1, 2, 3, 5, 10, 30, 90], default_window_days: 30, default_min_sample_count: 5, default_sort: 'win_rate', sorts: ['win_rate', 'win_rate_lower', 'win_rate_shrunk'],
      benchmark_ts_code: '510300.SH', benchmark_name: '沪深300ETF', quote_source: 'TUSHARE', calc_version: 'v4',
      benchmarks: [{ ts_code: '510300.SH', name: '沪深300ETF', default: true }, { ts_code: '510500.SH', name: '中证500ETF', default: false }],
      sources: [{ key: 'ths', label: '同花顺' }, { key: 'xueqiu', label: '雪球' }],
    })
    const fold = (from: string, correlation: number) => ({ rank_from: '2026-11-02', rank_to: '2026-11-13', test_from: from, test_to: from, metrics: ['win_rate', 'win_rate_shrunk', 'excess_return', 'excess_return_shrunk'].map((metric) => ({ metric, blogger_count: 40, rank_correlation: correlation, significance_threshold: 0.31, top_third_after: 0.4, bottom_third_after: 0.42, all_after: 0.41 })) })
    const summary = (metric: string, t: number) => ({ metric, fold_count: 2, mean_blogger_count: 40, mean_correlation: 0.05, correlation_t: t, t_threshold: 12.71, positive_share: 0.5, significant_positive: 0, significant_negative: 0, mean_top_third_after: 0.4, mean_bottom_third_after: 0.42, mean_all_after: 0.41, spread_t: -1 })
    mocks.rankingPersistence.mockResolvedValue({
      window_days: 5, rank_days: 10, test_days: 5, step_days: 5, min_sample_count: 3, source: '', benchmark_ts_code: '510300.SH',
      summaries: [summary('win_rate', 0.4), summary('win_rate_shrunk', 13), summary('excess_return', -13), summary('excess_return_shrunk', 0.1)],
      folds: [fold('2026-11-16', -0.2), fold('2026-11-23', 0.3)],
    })
    mocks.bloggerRankings.mockImplementation((query: Record<string, unknown>) => Promise.resolve(response(
      query.blogger_name === '小作文' ? [ranking(57, 9, '小作文')] : query.blogger_name ? [] : [ranking(1, 1, '研究员甲'), ranking(2, 2, '研究员乙')],
    )))
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })

  it('searches the full ranking with the applied filters and keeps overall ranks', async () => {
    const wrapper = render()
    await flushPromises()
    expect(rowNames(wrapper)).toEqual([['1', '研究员甲'], ['2', '研究员乙']])

    await wrapper.get('[data-testid="blogger-search"]').setValue(' 小作文 ')
    expect(wrapper.get('[data-testid="blogger-search-state"]').text()).toBe('正在搜索…')
    await debounce()
    await flushPromises()

    expect(mocks.bloggerRankings).toHaveBeenLastCalledWith({ window_days: 30, date_from: '', date_to: '', market: '', asset_type: '', direction: 'LONG', min_sample_count: 5, sort: 'win_rate', benchmark: '', blogger_name: '小作文', limit: 200 })
    expect(rowNames(wrapper)).toEqual([['57', '小作文']])
    expect(wrapper.text()).toContain('名次仍是总排名')
    expect(wrapper.findComponent(PageExportButton).props('query')).toMatchObject({ window_days: 30, blogger_name: '小作文' })
    expect(wrapper.text()).toContain('120')

    await wrapper.get('[data-testid="blogger-search"]').setValue('')
    await flushPromises()
    expect(rowNames(wrapper)).toEqual([['1', '研究员甲'], ['2', '研究员乙']])
    expect(wrapper.findComponent(PageExportButton).props('query')).toMatchObject({ blogger_name: '' })
  })

  it('takes windows and defaults from the meta and runs the rolling persistence test', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.findAll('section.filter-bar .segmented button').map((button) => button.text())).toEqual(['1 日', '2 日', '3 日', '5 日', '10 日', '30 日', '90 日'])
    expect(wrapper.findAll('.persistence-controls .segmented button').map((button) => button.text())).toEqual(['1 日', '2 日', '3 日', '5 日', '10 日'])
    expect(mocks.rankingPersistence).toHaveBeenCalledWith(expect.objectContaining({ window_days: 5, rank_days: 10, test_days: 5, step_days: 5, min_sample_count: 3, source: '', direction: 'LONG', benchmark: '' }))
    const panel = wrapper.get('[data-testid="ranking-persistence"]')
    const verdicts = panel.findAll('tbody tr').map((row) => row.findAll('td').at(-1)?.text())
    expect(verdicts).toEqual(['没有显著预测力', '排名有显著延续性', '排名显著反转', '没有显著预测力'])
    expect(panel.text()).toContain('2 折 · 2026-11-16 至 2026-11-23')
    expect(panel.text()).toContain('t 值偏乐观')

    await panel.findAll('tbody tr')[2].trigger('click')
    expect(wrapper.findAllComponents({ name: 'ChartPanel' }).map((chart) => chart.props('title'))).toContain('各折排名相关系数 · 平均超额')

    await wrapper.get('[data-testid="persistence-source"]').setValue('ths')
    await panel.findAll('.persistence-controls .segmented button')[0].trigger('click')
    await flushPromises()
    expect(mocks.rankingPersistence).toHaveBeenLastCalledWith(expect.objectContaining({ window_days: 1, source: 'ths' }))
  })

  it('switches the excess benchmark for the ranking and the persistence test and remembers it', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('胜率约 66 条、超额约 53 条样本时博主自己的记录才占一半权重')
    await wrapper.get('[data-testid="benchmark-select"]').setValue('510500.SH')
    await wrapper.findAll('section.filter-bar button.primary')[0].trigger('click')
    await flushPromises()
    expect(mocks.bloggerRankings).toHaveBeenLastCalledWith(expect.objectContaining({ benchmark: '510500.SH' }))
    expect(mocks.rankingPersistence).toHaveBeenLastCalledWith(expect.objectContaining({ benchmark: '510500.SH' }))
    expect(localStorage.getItem('financesys.benchmark')).toBe('510500.SH')
    expect(wrapper.text()).toContain('对比同一入场至退出区间的 中证500ETF')

    await wrapper.get('[data-testid="benchmark-select"]').setValue('')
    expect(localStorage.getItem('financesys.benchmark')).toBeNull()
  })

  it('explains an empty search instead of showing the unfiltered ranking', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="blogger-search"]').setValue('不存在')
    await debounce()
    await flushPromises()
    expect(rowNames(wrapper)).toEqual([])
    expect(wrapper.get('[data-testid="blogger-search-state"]').text()).toContain('没有名字包含「不存在」的博主')
  })
})
