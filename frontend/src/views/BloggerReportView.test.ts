import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import BloggerReportView from './BloggerReportView.vue'
import type { BloggerReportRow } from '../api/types'

const mocks = vi.hoisted(() => ({ bloggerReport: vi.fn(), blacklistBloggers: vi.fn(), bloggerPool: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))

function row(source: BloggerReportRow['source'], user_id: string, name: string, extra: Partial<BloggerReportRow> = {}): BloggerReportRow {
  return {
    source, user_id, name, docs: 4, analyzed_docs: 4, recommended_docs: 0, plan_count: 0, event_count: 0, untrackable_docs: 1,
    first_article_date: '2026-11-21', last_article_date: '2026-12-10', category: 'NEVER_RECOMMENDED', subscribed: source !== 'openlist', enabled: true,
    followers_count: source === 'openlist' ? null : 300, pending_count: 2, blacklisted: false, blacklistable: source !== 'openlist', ...extra,
  }
}

describe('blogger report', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.bloggerReport.mockResolvedValue({
      generated_at: '2026-12-13T03:00:00+08:00',
      desks: [{ source: 'ths', label: '同花顺', reachable: true, subscriptions: 586, blacklisted: 31 }, { source: 'eastmoney', label: '东方财富', reachable: false, error: 'refused', subscriptions: 0, blacklisted: 0 }],
      rows: [
        row('eastmoney', '9923206485682514', '东财号'),
        row('ths', '222', '空谈'),
        row('ths', '111', '高手', { category: 'RECOMMENDED', recommended_docs: 3, event_count: 9 }),
        row('ths', '333', '旧账号', { blacklisted: true, blacklistable: false, blacklist_reason: '旧原因' }),
        row('openlist', '九财花', '九财花'),
      ],
      operations: [],
    })
    mocks.blacklistBloggers.mockResolvedValue({ batch_id: 'b1', results: [{ source: 'ths', label: '同花顺', requested: 1, added: 1, already_listed: 0, disabled_subscriptions: 1, acked_pending: 2 }] })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })
  function render() {
    const wrapper = mount(BloggerReportView)
    wrappers.push(wrapper)
    return wrapper
  }

  it('greys out OpenList authors and blacklisted accounts and skips them when selecting all', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('东方财富 · 订阅台读取失败')
    const boxes = wrapper.findAll('tbody input[type="checkbox"]')
    expect(boxes).toHaveLength(5)
    const disabled = boxes.filter((box) => (box.element as HTMLInputElement).disabled)
    expect(disabled).toHaveLength(2)
    expect(wrapper.text()).toContain('9923206485682514')

    await wrapper.get('[data-testid="category-filter"]').setValue('NEVER_RECOMMENDED')
    expect(wrapper.get('[data-testid="select-filtered"]').text()).toBe('全选当前筛选的 2 位')
    expect(wrapper.text()).toContain('已跳过 2 位 OpenList 作者或已拉黑博主')
    await wrapper.get('[data-testid="select-filtered"]').trigger('click')
    expect(wrapper.get('[data-testid="batch-bar"]').text()).toContain('已选 2 位')
  })

  it('opens the pool tab without reading the desks for the report', async () => {
    mocks.bloggerPool.mockRejectedValue(new Error('pool offline'))
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="tab-pool"]').trigger('click')
    await flushPromises()
    expect(window.location.search).toBe('?tab=pool')
    expect(mocks.bloggerPool).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('pool offline')
    await wrapper.get('[data-testid="tab-report"]').trigger('click')
    expect(window.location.search).toBe('')
    expect(mocks.bloggerReport).toHaveBeenCalledTimes(1)
  })

  it('blacklists the selection after confirmation and reloads', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="report-search"]').setValue('空谈')
    await wrapper.get('tbody tr').trigger('click')
    await wrapper.get('[data-testid="blacklist"]').trigger('click')
    await flushPromises()
    expect(window.confirm).toHaveBeenCalled()
    expect(mocks.blacklistBloggers).toHaveBeenCalledWith({ reason: 'FinanceSys 博主报表：从未产生推荐', items: [{ source: 'ths', user_id: '222', screen_name: '空谈' }] })
    expect(mocks.bloggerReport).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="blacklist-outcome"]').text()).toContain('同花顺：新增 1，已在名单 0，停用订阅 1，ACK 待处理帖子 2')
    expect(wrapper.get('[data-testid="batch-bar"]').text()).toContain('已选 0 位')
  })
})
