import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import BloggerPoolPanel from './BloggerPoolPanel.vue'
import type { PoolAccount, PoolOverview } from '../api/types'

const mocks = vi.hoisted(() => ({ bloggerPool: vi.fn(), poolAction: vi.fn(), addPoolCandidates: vi.fn(), syncBloggerPool: vi.fn(), runBloggerPool: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))

function account(id: number, extra: Partial<PoolAccount> = {}): PoolAccount {
  return {
    id, source: 'ths', source_label: '同花顺', user_id: String(1000 + id), screen_name: `博主${id}`, followers_count: 800, status: 'ACTIVE',
    status_changed_at: '2026-12-21T03:00:00Z', origin: 'LEGACY', push_eligible: true, ...extra,
  }
}

function overview(): PoolOverview {
  const evaluation = {
    id: 9, kind: 'REVIEW' as const, window_from: '2026-10-23', window_to: '2026-12-21', docs: 30, analyzed_docs: 30, recommended_docs: 30, event_count: 30,
    labelled_events: 30, report_events: 3, evaluated_articles: 25, article_wins: 3, win_rate: 0.3, win_rate_lower: 0.18, win_rate_upper: 0.45,
    pool_median: 0.55, avg_excess: -0.01, report_share: 0.1, last_article_date: '2026-12-18', outcome: 'PROPOSE_UNSUBSCRIBE',
    rules: [{ rule: 'POOR_WIN_RATE', action: 'UNSUBSCRIBE', reason: '表现差' }], created_at: '2026-12-21T03:30:00Z',
  }
  return {
    generated_at: '2026-12-21T03:40:00Z',
    enabled: true,
    settings: {
      enabled: true, window_days: 5, target_enabled: { ths: 556 }, target_tolerance: 0.1, report_share_min_labelled: 5,
      admission: { min_followers: 100, sample_lookback_days: 30, sample_articles: 3, daily_limit_per_source: 6, weekly_limit_per_source: 30, reject_cooldown_days: 90 },
      trial: { days: 30, min_recommended_docs: 1, max_report_share: 0.8, min_evaluated_articles: 8 },
      review: { lookback_days: 60, inactive_days: 30, never_recommended_min_analyzed: 10, poor_min_evaluated_articles: 20, report_share_note: 0.8, snooze_days: 28 },
      discovery: { sources: ['ths'], max_requests: 200, max_candidates_per_source: 30, run_timeout_minutes: 90 },
      polling: { sources: ['ths'], lookback_days: 30, high_min_recommended_docs: 15, low_min_subscribed_days: 14 },
    },
    schedule: {
      discovery: { enabled: true, weekday: 1, hour: 10, minute: 0 }, admission: { enabled: true, hour: 10, minute: 30 },
      trial: { enabled: true, hour: 11, minute: 0 }, review: { enabled: true, weekday: 1, hour: 11, minute: 30 },
      polling: { enabled: true, hour: 12, minute: 0 },
    },
    sources: [{ source: 'ths', label: '同花顺', counts: { ACTIVE: 500, TRIAL: 2 }, in_pool: 502, target: 556, below_target: true }],
    proposals: [
      account(1, { proposal_action: 'UNSUBSCRIBE', proposal_rule: 'POOR_WIN_RATE', proposal_reason: '表现差：25 篇已评估文章胜 3 篇', evaluation }),
      account(2, { proposal_action: 'BLACKLIST', proposal_rule: 'NEVER_RECOMMENDED', proposal_reason: '近 60 天分析了 12 篇文章，没有一篇出推荐' }),
    ],
    trials: [account(3, { status: 'TRIAL', origin: 'DISCOVERY', push_eligible: false, trial_started_at: '2026-12-01T02:30:00Z', trial_ends_at: '2026-12-31T02:30:00Z' })],
    candidates: [account(4, {
      status: 'REJECTED', origin: 'DISCOVERY', push_eligible: false, status_reason: '3 篇样本都没有分析出推荐',
      samples: [{ id: 1, desk_article_id: 5, status_id: 6, title: '复盘', published_at: '2026-12-20T12:00:00+08:00', text_chars: 800, outcome: 'NONE', intent_count: 0, target_count: 0, targets: [], analyzed_at: '2026-12-21T02:31:00Z' }],
    })],
    recent: [account(5, { status: 'DROPPED', origin: 'DISCOVERY', push_eligible: false, status_reason: '试用 30 天没有新文章进入 FinanceSys' })],
    notes: [],
    decisions: [{ id: 1, account_id: 5, source: 'ths', user_id: '1005', screen_name: '博主5', account_status: 'DROPPED', action: 'DROP', from_status: 'TRIAL', to_status: 'DROPPED', rule: 'TRIAL_NO_ARTICLES', reason: '试用 30 天没有新文章', decided_by: 'system', created_at: '2026-12-21T03:00:00Z' }],
    runs: [
      { id: 78, kind: 'polling', status: 'SUCCEEDED', manual: false, scheduled_at: '2026-12-21T04:00:00Z', finished_at: '2026-12-21T04:00:05Z',
        output: { sources: [{ source: 'ths', label: '同花顺', high: 120, normal: 300, low: 82, changed: 502, unchanged: 0, missing: 0 }] } },
      { id: 77, kind: 'review', status: 'SUCCEEDED', manual: false, scheduled_at: '2026-12-21T03:30:00Z', finished_at: '2026-12-21T03:31:00Z' },
    ],
  }
}

describe('blogger pool panel', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.bloggerPool.mockResolvedValue(overview())
    mocks.poolAction.mockResolvedValue({ action: 'confirm', items: [{ account_id: 1, source: 'ths', user_id: '1001', screen_name: '博主1', ok: true, status: 'UNSUBSCRIBED' }] })
    mocks.addPoolCandidates.mockResolvedValue({ items: [{ source: 'ths', user_id: '42', added: true, status: 'CANDIDATE' }, { source: 'ths', user_id: '1001', added: false, status: 'ACTIVE', message: '已在博主池中' }] })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })
  function render() {
    const wrapper = mount(BloggerPoolPanel)
    wrappers.push(wrapper)
    return wrapper
  }

  it('shows the funnel, the open proposals with their evidence and the schedule', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('在池 502 / 目标 556')
    expect(wrapper.text()).toContain('低于目标')
    expect(wrapper.text()).toContain('周一 11:30 复审')
    expect(wrapper.text()).toContain('每天 12:00 巡检优先级')
    expect(wrapper.get('[data-testid="pool-polling"]').text()).toContain('巡检：高频 120 · 标准 300 · 低频 82')
    const proposals = wrapper.get('[data-testid="pool-proposals"]').text()
    expect(proposals).toContain('退订 · 表现差')
    expect(proposals).toContain('拉黑 · 从未出推荐')
    expect(proposals).toContain('30%（18%–45%）')
    expect(wrapper.get('[data-testid="pool-trials"]').text()).toContain('博主3')
    expect(wrapper.get('[data-testid="pool-recent"]').text()).toContain('恢复为正式')
  })

  it('confirms the selected proposals after asking and reloads', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="pool-proposals"] tbody tr').trigger('click')
    await wrapper.get('[data-testid="pool-confirm"]').trigger('click')
    await flushPromises()
    expect(window.confirm).toHaveBeenCalled()
    expect(mocks.poolAction).toHaveBeenCalledWith('confirm', [1], '')
    expect(mocks.bloggerPool).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="pool-notice"]').text()).toContain('1 个成功')
  })

  it('adds candidates one per line and reports the skipped ones', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-testid="pool-candidate-input"]').setValue('42 新博主\nabc')
    expect((wrapper.get('[data-testid="pool-add-candidates"]').element as HTMLButtonElement).disabled).toBe(true)
    expect(wrapper.text()).toContain('UID 只能是数字：abc')
    await wrapper.get('[data-testid="pool-candidate-input"]').setValue('42 新博主\n1001')
    await wrapper.get('[data-testid="pool-add-candidates"]').trigger('click')
    await flushPromises()
    expect(mocks.addPoolCandidates).toHaveBeenCalledWith([{ source: 'ths', user_id: '42', screen_name: '新博主' }, { source: 'ths', user_id: '1001', screen_name: '' }], '')
    expect(wrapper.get('[data-testid="pool-notice"]').text()).toContain('加入候选 1 个；跳过 1001：已在博主池中')
  })
})
