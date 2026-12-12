import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import TargetGovernanceView from './TargetGovernanceView.vue'
import type { TargetCandidate, TargetGroup } from '../api/types'

const mocks = vi.hoisted(() => ({ targetGovernance: vi.fn(), searchTargetSecurities: vi.fn(), decideTargets: vi.fn() }))
vi.mock('../api/client', () => ({ api: mocks }))

const candidate = (id: number, name: string, code: string, basis: TargetCandidate['basis'] = 'NAME_CONTAINS'): TargetCandidate => ({ security_master_id: id, ts_code: code, name, asset_type: 'STOCK', basis })
const group = (raw: string, suggestion: TargetGroup['suggestion'], candidates: TargetCandidate[], extra: Partial<TargetGroup> = {}): TargetGroup => ({
  normalized_target: raw.toLowerCase(), raw_target: raw, mentions: 10, documents: 8, target_kind: 'UNKNOWN', reason_code: 'SECURITY_NOT_FOUND', suggestion, candidates, ...extra,
})

describe('target governance', () => {
  const wrappers: VueWrapper[] = []
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.targetGovernance.mockResolvedValue({
      days: 14, since: '2026-11-30', supplements: [],
      groups: [
        group('华胜', 'UNIQUE', [candidate(1, '华胜天成', '600410.SH')]),
        group('华东', 'CANDIDATES', [candidate(2, '华东医药', '000963.SZ'), candidate(3, '华东数控', '002248.SZ')]),
        group('芯片50ETF（516920）', 'RESOLVABLE', [candidate(4, '汇添富中证芯片产业ETF', '516920.SH', 'CODE')]),
        group('消费', 'NONE', []),
        group('茅台', 'UNIQUE', [candidate(5, '贵州茅台', '600519.SH')], { decision: { id: 1, normalized_target: '茅台', raw_target: '茅台', decision: 'ALIAS', security_master_id: 5, ts_code: '600519.SH', security_name: '贵州茅台', supplement_task_run_id: 9, created_at: '', updated_at: '' } }),
      ],
    })
    mocks.decideTargets.mockResolvedValue({ applied: 2, skipped: [], documents: 16, supplement_run_id: 77 })
    vi.spyOn(window, 'confirm').mockReturnValue(true)
  })
  afterEach(() => {
    for (const wrapper of wrappers.splice(0)) wrapper.unmount()
  })
  function render() {
    const wrapper = mount(TargetGovernanceView)
    wrappers.push(wrapper)
    return wrapper
  }

  it('hides decided names and applies the reviewed unique suggestions', async () => {
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).not.toContain('茅台')
    expect(wrapper.get('[data-testid="apply-unique"]').text()).toContain('批量处理 2 个唯一项')
    await wrapper.get('[data-testid="apply-unique"]').trigger('click')
    expect(mocks.decideTargets).not.toHaveBeenCalled()
    const review = wrapper.get('[data-testid="unique-review"]')
    expect(review.text()).toContain('华胜 → 华胜天成')
    await review.findAll('input[type="checkbox"]')[0].trigger('change')
    await wrapper.get('[data-testid="confirm-review"]').trigger('click')
    await flushPromises()
    expect(mocks.decideTargets).toHaveBeenCalledWith({ items: [{ normalized_target: '芯片50etf（516920）', action: 'SUPPLEMENTED' }] })
    expect(wrapper.get('[data-testid="decision-outcome"]').text()).toContain('16 篇文章已排队补分析（任务 #77）')
  })

  it('maps an ambiguous name to the picked candidate', async () => {
    const wrapper = render()
    await flushPromises()
    const row = wrapper.findAll('tbody tr').find((tr) => tr.text().includes('华东医药'))!
    await row.findAll('.candidate-chip')[1].trigger('click')
    await row.get('.governance-actions .button.primary').trigger('click')
    await flushPromises()
    expect(mocks.decideTargets).toHaveBeenCalledWith({ items: [{ normalized_target: '华东', action: 'ALIAS', security_master_id: 3 }] })
  })
})
