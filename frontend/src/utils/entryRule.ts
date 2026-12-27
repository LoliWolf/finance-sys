// How the evaluation buys a recommendation, by the configured
// entry_price_rule (performance meta, or a report's methodology).
const firstOpenAfterPublish = 'FIRST_OPEN_AFTER_PUBLISH'

export function entryRuleLabel(rule: string | undefined) {
  return rule === firstOpenAfterPublish ? '发帖后首个开盘买入' : 'T+1 开盘买入'
}

export function entryRuleText(rule: string | undefined) {
  return rule === firstOpenAfterPublish
    ? '发帖后第一个开盘价买入：开盘集合竞价结束前（A 股 09:25、港股 09:15）发的帖按当天开盘，其余和没有发帖时间的（OpenList、手动上传）按推荐日后第一个交易日开盘'
    : '推荐日后第一个交易日开盘价买入'
}
