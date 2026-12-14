import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import SentimentView from './SentimentView.vue'

const mocks = vi.hoisted(() => ({ sentiment: vi.fn(), sentimentCrowding: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))

const industry = (rank: number, name: string, bloggers: number, extra: Record<string, unknown> = {}) => ({
  industry: name, rank, bloggers, share: bloggers / 900, baseline_share: 0.2, heat_ratio: 1, stock_count: 12,
  top_stocks: [{ ts_code: `60000${rank}.SH`, name: `${name}龙头`, bloggers: Math.ceil(bloggers / 3) }], pre_return_5d: 0.031, ...extra,
})
const report = {
  date: '2026-12-11', lookback_days: 3, baseline_days: 14, window_from: '2026-12-09', baseline_from: '2026-11-25', baseline_to: '2026-12-08',
  active_bloggers: 900, baseline_bloggers: 680, pairs: 7500, concentration: 0.37, baseline_concentration: 0.42,
  industries: [
    industry(1, '软件服务', 410, { heat_ratio: 1.19 }),
    industry(2, '旅游景点', 108, { heat_ratio: 23.9, share: 0.12 }),
    industry(3, '林业', 22, { heat_ratio: null, baseline_share: 0 }),
    industry(4, '化工原料', 86, { heat_ratio: 0.57 }),
    ...Array.from({ length: 26 }, (_, index) => industry(index + 5, `行业${index + 5}`, 5)),
  ],
  stocks: [{ ts_code: '600410.SH', name: '华胜天成', industry: '软件服务', bloggers: 124, baseline_bloggers: 305, sources: ['ths', 'xueqiu'],
    participation: { BUY: 3, WATCH: 2, unlabelled: 119 }, pre_return_5d: -0.078, volume_ratio: 1.9 }],
  sectors: [{ ts_code: 'BK0854.DC', name: '华为概念', sector_type: 'CONCEPT', bloggers: 10, baseline_bloggers: 12 }],
  timeline: [{ date: '2026-12-10', bloggers: 692, pairs: 3573, concentration: 0.4 }, { date: '2026-12-11', bloggers: 633, pairs: 2949, concentration: null }],
}
const bucket = (key: string, label: string, diff: number) => ({
  key, label, signal_count: 160, day_count: 32, win_count: 90, win_rate: 0.56, win_rate_lower: 0.48, win_rate_upper: 0.64, avg_return_ratio: 0.01,
  avg_excess_return_ratio: null, same_day_diff: diff, same_day_diff_lower: diff - 0.01, same_day_diff_upper: diff + 0.01, first_half_diff: diff, second_half_diff: diff, stable: false,
})
const crowding = {
  date_from: '2026-10-15', date_to: '2026-12-14', window_days: 5, lookback_days: 3, baseline_days: 14, split_date: '2026-11-16',
  overall: { ...bucket('all', '全部行业', 0), signal_count: 3360, day_count: 32, same_day_diff: null },
  features: [
    { key: 'rank', label: '行业热度排名', description: '名次', multi: false, buckets: [bucket('top5', '最热前 5', 0.0052), bucket('none', '无人推荐', 0.0007)] },
    { key: 'heat', label: '相对基线升温', description: '升温', multi: false, buckets: [bucket('surge', '升温 2 倍以上', 0.0022)] },
  ],
}

describe('sentiment board', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.sentiment.mockResolvedValue(report)
    mocks.sentimentCrowding.mockResolvedValue(crowding)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })
  function render() {
    const wrapper = mount(SentimentView, { global: { stubs: { ChartPanel: true } } })
    wrappers.push(wrapper)
    return wrapper
  }

  it('lets the server pick the day, then shows the crowd and its warming', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.sentiment).toHaveBeenCalledWith({ date: '', lookback_days: '', baseline_days: '' })
    expect(mocks.sentimentCrowding).toHaveBeenCalledWith(expect.objectContaining({ window_days: 5, lookback_days: 3, baseline_days: 14, date_from: '', date_to: '' }))
    expect(wrapper.text()).toContain('旅游景点')
    expect(wrapper.text()).toContain('升温最快')
    const rows = wrapper.get('[data-testid="sentiment-industries"]').findAll('tbody tr')
    expect(rows).toHaveLength(25)
    expect(rows[1].get('.heat-chip').text()).toBe('升温 ×23.9')
    expect(rows[1].get('.heat-chip').classes()).toContain('surge')
    expect(rows[2].get('.heat-chip').text()).toBe('新出现')
    expect(rows[3].get('.heat-chip').classes()).toContain('cool')
    await wrapper.get('.sentiment-more').trigger('click')
    expect(wrapper.get('[data-testid="sentiment-industries"]').findAll('tbody tr')).toHaveLength(30)

    const stock = wrapper.get('[data-testid="sentiment-stocks"]')
    expect(stock.findAll('.participation-chip').map((chip) => chip.text())).toEqual(['买入 3', '观察 2'])
    expect(stock.text()).toContain('未标注 119')
    expect(stock.text()).toContain('同花顺')
    expect(wrapper.get('[data-testid="sentiment-sectors"]').text()).toContain('华为概念')
  })

  it('reloads both reports for a new look-back and only the test for a new window', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.findAll('.segmented button').find((button) => button.text() === '5 天')?.trigger('click')
    await flushPromises()
    expect(mocks.sentiment).toHaveBeenLastCalledWith({ date: '2026-12-11', lookback_days: 5, baseline_days: 14 })
    expect(mocks.sentimentCrowding).toHaveBeenCalledTimes(2)

    await wrapper.findAll('.segmented button').find((button) => button.text() === '10 日')?.trigger('click')
    await flushPromises()
    expect(mocks.sentiment).toHaveBeenCalledTimes(2)
    expect(mocks.sentimentCrowding).toHaveBeenLastCalledWith(expect.objectContaining({ window_days: 10, date_from: '2026-10-15', date_to: '2026-12-14' }))
    const card = wrapper.get('[data-testid="crowding-rank"]')
    expect(card.text()).toContain('最热前 5')
    expect(card.text()).toContain('上涨比例')
    expect(wrapper.get('[data-testid="crowding-overview"]').text()).toContain('32 个买入日')
  })

  it('keeps the board when the test fails', async () => {
    mocks.sentimentCrowding.mockRejectedValue(new Error('crowding exploded'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('crowding exploded')
    expect(wrapper.text()).toContain('软件服务')
  })
})
