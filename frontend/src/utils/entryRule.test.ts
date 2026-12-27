import { describe, expect, it } from 'vitest'
import { entryRuleLabel, entryRuleText } from './entryRule'

describe('entry rule wording', () => {
  it('describes buying at the first open after the post', () => {
    expect(entryRuleLabel('FIRST_OPEN_AFTER_PUBLISH')).toBe('发帖后首个开盘买入')
    expect(entryRuleText('FIRST_OPEN_AFTER_PUBLISH')).toContain('A 股 09:25、港股 09:15')
  })

  it('keeps the next-session wording for the legacy rule and unknown values', () => {
    expect(entryRuleLabel('NEXT_TRADE_OPEN')).toBe('T+1 开盘买入')
    expect(entryRuleText(undefined)).toBe('推荐日后第一个交易日开盘价买入')
  })
})
