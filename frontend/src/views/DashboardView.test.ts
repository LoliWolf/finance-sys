import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import DashboardView from './DashboardView.vue'
import PageExportButton from '../components/PageExportButton.vue'

const mocks = vi.hoisted(() => ({ bloggerRankings: vi.fn(), pageExport: vi.fn(), push: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: mocks.push }) }))

function ranking(rank: number, id: number, name: string) {
  return { rank, blogger_id: id, blogger_name: name, institution: '', sample_count: 10, evaluated_count: 8, pending_count: 1, incomplete_count: 1, win_count: 5, win_rate: 0.625, article_count: 4, evaluated_article_count: 3, article_win_count: 2, article_win_rate: 0.67, avg_return_ratio: 0.02, median_return_ratio: 0.01, best_return_ratio: 0.1, worst_return_ratio: -0.05, avg_max_drawdown_ratio: -0.03, performance_score: 60 }
}
function response(items: ReturnType<typeof ranking>[]) {
  return { window_days: 30, overview: { total_bloggers: 120, evaluated_recommendations: 900, pending_recommendations: 10, incomplete_recommendations: 2, average_win_rate: 0.52, average_return_ratio: 0.01, article_count: 300, evaluated_article_count: 280, article_win_count: 150, article_win_rate: 0.54 }, items }
}
const debounce = () => new Promise((resolve) => setTimeout(resolve, 300))

describe('dashboard blogger search', () => {
  const wrappers: VueWrapper[] = []
  function render() {
    const wrapper = mount(DashboardView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    return wrapper
  }
  const rowNames = (wrapper: VueWrapper) => wrapper.findAll('tbody tr.clickable').map((row) => [row.find('.rank-number').text(), row.find('strong').text()])

  beforeEach(() => {
    vi.resetAllMocks()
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

    expect(mocks.bloggerRankings).toHaveBeenLastCalledWith({ window_days: 30, date_from: '', date_to: '', market: '', asset_type: '', direction: 'LONG', min_sample_count: 5, sort: 'win_rate', blogger_name: '小作文', limit: 200 })
    expect(rowNames(wrapper)).toEqual([['57', '小作文']])
    expect(wrapper.text()).toContain('名次仍是总排名')
    expect(wrapper.findComponent(PageExportButton).props('query')).toMatchObject({ window_days: 30, blogger_name: '小作文' })
    expect(wrapper.text()).toContain('120')

    await wrapper.get('[data-testid="blogger-search"]').setValue('')
    await flushPromises()
    expect(rowNames(wrapper)).toEqual([['1', '研究员甲'], ['2', '研究员乙']])
    expect(wrapper.findComponent(PageExportButton).props('query')).toMatchObject({ blogger_name: '' })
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
