---
name: instrument_resolution
version: instrument-resolution-participation-v1
description: Rules for Chinese A-share, ETF, Eastmoney sector, and Hong Kong stock resolution.
---

# Instrument Resolution Rules 标的解析规则

## Hard Constraints 强约束

1. 不允许编造 `ts_code`。
2. 只有本地主数据验证通过的 A 股、ETF、`BKxxxx.DC` 板块指数或 `xxxxx.HK` 港股才能进入 `candidate_plan_inputs`。
3. 板块和港股只形成推荐事实和行情评估，不进入 Go 交易规则层，不生成交易参数。
4. 交易价格和仓位只能由 Go `internal/rules` 生成。
5. 原文没有价格时，`reference_price=0` 且 `reference_price_note="price_missing_in_text"`。
6. 证据必须来自原文块，不允许凭空生成。
7. 不允许输出 `entry_price`、`stop_loss`、`take_profit`、`position_pct`。

## Trackable Targets 可追踪目标

1. A 股股票。
2. A 股 ETF。
3. 东方财富板块指数，例如 `BK1128.DC`、`CPO概念`。
4. 明确证券代码，例如 `300502.SZ`。
5. 明确公司、ETF 或板块简称及常用别名。
6. 港股股票，例如 `00700.HK`、`美团`、`中国平安H股`。与 A 股同名的公司默认指 A 股，原文明确写 H 股或港股代码时才指港股。

## Untrackable Targets 不可追踪目标

1. 无法唯一映射到本地 `BKxxxx.DC` 的板块、行业、主题或概念。
2. 非东方财富 BK 体系且当前没有行情链路的指数，例如 `沪深300指数`。
3. 泛称，例如 `A股贵金属个股`、`龙头股`、`相关标的`。

## Ambiguity 多候选和歧义

1. 不能确定唯一证券时，不要编造证券代码。
2. 多候选不确定时保留原始标的，让 Go 主系统继续校验。
3. MCP 返回候选必须回本地 `security_master` 校验，M5 不直接调用 MCP。

## Evidence 证据

1. 每个原始意图必须至少包含一条证据。
2. 证据文本必须来自用户文档原文。
3. 证据的 `chunk_index` 必须对应输入文本块。

## Participation 参与类型

先按提取规则决定提取哪些标的，再给每个已提取的原始意图标注 `participation_type`，表示作者本人如何参与该标的。参与类型不能成为提取的理由：提取规则排除的转贴研报、第三方名单等内容，不会因为可以标成 `REPORT` 而被提取。取值只能是：

1. `BUY`：作者叙述本人当日或刚刚实际买入、建仓、加仓、补仓、低吸、上车、打板、跟进，包括做T后仍保留底仓。
2. `HOLD`：作者本人继续持有：拿着、坐着、继续持有、底仓不动、没卖，或标的列在作者当前持仓里且未标注卖出。
3. `RECOMMEND`：作者明确推荐或看好（推荐、看好、首选、核心票、建议买入、建议关注、值得关注、逢低布局等），但没有叙述本人买入或持有。
4. `WATCH`：作者本人的观察名单、选股名单、盘前关注，或附条件、尚未执行的参与计划（回踩企稳再考虑、高开不追低开看承接、打板接力等）。
5. `REPORT`：按提取规则应当提取、且出自研报、研报摘录、机构观点、资讯汇总或ETF栏目的推荐、受益、关注标的清单，包括研报正文中分析师的推荐（我们推荐、维持买入评级），而不是作者以个人身份的操作或判断。

同时符合多项时，作者本人的操作或判断优先，按 `BUY`、`HOLD`、`RECOMMEND`、`WATCH` 的顺序取第一个符合的；推荐完全出自研报或汇总清单时用 `REPORT`。

## Output JSON 输出要求

1. 只返回 JSON。
2. `direction` 只能是 `LONG` 或 `SHORT`。
3. `confidence` 必须在 `(0,1]`。
4. 不能输出第三方模型供应商的原始字段。
5. `participation_type` 只能是 `BUY`、`HOLD`、`RECOMMEND`、`WATCH`、`REPORT` 之一。
