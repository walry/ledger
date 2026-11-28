# 标准科目表与内置指标定义规范

| 项目 | 内容 |
| --- | --- |
| 文档版本 | v1.0（施工图） |
| 日期 | 2026-10-25 |
| 上游文档 | `docs/PRD-智能财务报告分析平台.md` §3.1 / §3.4 |
| 适用范围 | 公式库 V1、财务数据提取、数字员工、分析模板 |
| 状态 | 待财务专家评审 |

---

## 0. 本文要解决的问题

财报里的"应收账款"可能叫「应收账款」「应收款项」「应收账款净额」；"毛利率"可能有人用（收入-成本）/收入，有人用（收入-成本-税金及附加）/收入。

只要这两件事没被钉死，产品就永远停在"看起来智能"的阶段：

> **同一家公司，两个人问同一个指标，得到两个数。**

本文用两层抽象钉死它：

```text
报表原文行 ──(映射)──► 标准科目（唯一编码）──(公式)──► 指标（唯一口径）
```

- **标准科目**解决"这是什么"：94 个标准科目（其中 12 个强制执行），编码稳定、可加总性显式声明。
- **指标**解决"怎么算"：31 个内置指标，表达式、期间类型、空值策略全部写明。

---

## 1. 基础约定（先定规矩，再谈内容）

### 1.1 存储与展示

| 项 | 规则 |
| --- | --- |
| 金额单位 | **库内一律存「元」**，全精度（`NUMERIC(20,2)`）。展示层按 元/千元/万元/亿元 换算 |
| 百分比 | **存小数**（毛利率 28.4% 存 `0.284`），展示层乘 100 并加 `%` |
| 倍/天数 | 存原始值，展示按指标声明的 `decimals` 四舍五入 |
| 舍入 | 仅在展示层舍入；计算链全程不 intermediate rounding |
| 缺失 | `NULL`，**不是 0**。NULL 参与运算结果为 NULL（见 §5.2 空值语义） |

### 1.2 符号与方向

报表披露值多数为正数（负债、费用也是正的），但存在三类必须规范的情况：

| 情况 | 例子 | 处理 |
| --- | --- | --- |
| 抵减类科目 | 累计折旧、存货跌价准备 | 科目声明 `signFactor = -1`，入库时乘系数，使"累计折旧"恒为负数 |
| 损失类科目 | 信用减值损失、资产减值损失 | 保持披露原样（通常为负），公式不做二次取负 |
| 流出类科目 | 现金流量表中的"支付……" | 保持披露原样（通常为正），由公式决定加减 |

**规则：`signFactor` 只用于统一"同一科目在不同公司披露正负不一致"的场景，绝不用于表达业务方向。** 公式必须显式写好加减法。

### 1.3 期间类型

| 类型 | 含义 | 科目/指标示例 |
| --- | --- | --- |
| `point`（时点） | 某一资产负债表日的余额 | 货币资金、应收账款、总资产 |
| `duration`（区间） | 一段期间内的发生额 | 营业收入、净利润、经营现金流 |

**这是最容易出错的一处。** 时点科目做"平均"才有意义（`avg()` =（期初+期末）/2），区间科目直接取本期数。指标定义中每个依赖都必须标注期间类型，引擎在求值前做量纲校验：**时点 ÷ 时点 = 比率（合法），区间 ÷ 时点 = 无意义（阻断）**。

### 1.4 口径（Scope）

所有科目与指标都必须携带口径：

- `consolidated` 合并报表（默认）
- `parent` 母公司报表

**一个指标的所有依赖科目必须同口径**，跨口径混算直接报错。跨口径比率（如"母公司收入占合并收入比"）必须显式声明为 `cross_scope`，并单独建指标。

### 1.5 版本

- 科目表有 `coa_version`（如 `2024.1`），行业扩展单独版本。
- 指标有 `formula_version`，发布后冻结。
- 任何指标结果必须记录：`formula_version + coa_version + data_version + scope + period`。

---

## 2. 标准科目表（Chart of Accounts, COA）

### 2.1 编码规则

```text
{报表域}.{大类}.{科目}

报表域：BS（资产负债表） IS（利润表） CF（现金流量表）
大类：  CA NCA CL NCL EQ REV COST EXP PROFIT OP INV FIN SUP
```

示例：`BS.CA.AR`（资产负债表-流动资产-应收账款）、`CF.OP.NET`（现金流量表-经营-净额）。

**铁律**

1. 编码一经发布**永不复用、永不重排**（废弃用 `deprecated: true` 标记）。
2. 编码不含公司、行业、年份信息（行业差异用 `industries` 字段表达）。
3. 合计科目（`isTotal = true`）**不参与明细加总**，明细也不得累加替代合计。

### 2.2 科目属性

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `code` | string | 唯一编码 |
| `name` | string | 标准中文名 |
| `aliases` | string[] | 常见披露别名，用于映射 |
| `statement` | enum | BS / IS / CF |
| `category` | string | 大类，决定报表内位置 |
| `periodType` | enum | point / duration |
| `direction` | enum | asset / liability / equity / revenue / expense / cash_in / cash_out |
| `signFactor` | 1 \| -1 | 见 §1.2 |
| `isTotal` | bool | 是否为合计行 |
| `aggregatable` | bool | 是否可被明细加总（合计行 false） |
| `required` | enum | core（必须映射）/ extended（尽力映射） |
| `industries` | string[] | 适用行业，`*` 为通用 |
| `decimals` | int | 展示小数位 |

### 2.3 资产负债表（49 个）

| 编码 | 科目 | 别名（节选） | 期间 | 方向 | 必需 |
| --- | --- | --- | --- | --- | --- |
| `BS.CA.CASH` | 货币资金 | 现金及现金等价物、库存现金 | point | asset | core |
| `BS.CA.TRADING_FIN_ASSET` | 交易性金融资产 | 以公允价值计量且其变动计入当期损益的金融资产 | point | asset | core |
| `BS.CA.NOTE_RECV` | 应收票据 | 应收票据及应收账款（拆分后退回） | point | asset | core |
| `BS.CA.AR` | 应收账款 | 应收账款净额、应收款项 | point | asset | **core** |
| `BS.CA.RECEIVABLE_FIN` | 应收款项融资 | 应收款项融资 | point | asset | extended |
| `BS.CA.PREPAY` | 预付款项 | 预付账款 | point | asset | core |
| `BS.CA.OTHER_RECV` | 其他应收款 | 其他应收款（含利息、股利） | point | asset | core |
| `BS.CA.INVENTORY` | 存货 | 存货净额 | point | asset | **core** |
| `BS.CA.CONTRACT_ASSET` | 合同资产 | 合同资产 | point | asset | core |
| `BS.CA.NCA_DUE_1Y` | 一年内到期的非流动资产 | — | point | asset | extended |
| `BS.CA.OTHER_CURRENT` | 其他流动资产 | — | point | asset | extended |
| `BS.CA.TOTAL` | 流动资产合计 | — | point | asset | **core**（isTotal） |
| `BS.NCA.LT_EQUITY_INV` | 长期股权投资 | — | point | asset | core |
| `BS.NCA.OTHER_EQUITY_INV` | 其他权益工具投资 | 可供出售金融资产（旧准则） | point | asset | extended |
| `BS.NCA.FIXED_ASSET` | 固定资产 | 固定资产净额 | point | asset | **core** |
| `BS.NCA.CIP` | 在建工程 | 在建工程（含工程物资） | point | asset | core |
| `BS.NCA.ROU_ASSET` | 使用权资产 | — | point | asset | core |
| `BS.NCA.INTANGIBLE` | 无形资产 | — | point | asset | core |
| `BS.NCA.GOODWILL` | 商誉 | — | point | asset | core |
| `BS.NCA.LT_PREPAID` | 长期待摊费用 | — | point | asset | extended |
| `BS.NCA.DEFERRED_TAX_ASSET` | 递延所得税资产 | — | point | asset | core |
| `BS.NCA.OTHER_NCA` | 其他非流动资产 | — | point | asset | extended |
| `BS.NCA.TOTAL` | 非流动资产合计 | — | point | asset | core（isTotal） |
| `BS.ASSET.TOTAL` | 资产总计 | — | point | asset | **core**（isTotal） |
| `BS.CL.SHORT_LOAN` | 短期借款 | 短期借款（含质押） | point | liability | **core** |
| `BS.CL.NOTE_PAY` | 应付票据 | — | point | liability | core |
| `BS.CL.AP` | 应付账款 | 应付款项 | point | liability | **core** |
| `BS.CL.CONTRACT_LIAB` | 合同负债 | 预收款项（新准则重分类） | point | liability | **core** |
| `BS.CL.PAYROLL_PAY` | 应付职工薪酬 | — | point | liability | core |
| `BS.CL.TAX_PAY` | 应交税费 | — | point | liability | core |
| `BS.CL.OTHER_PAY` | 其他应付款 | 其他应付款（含利息、股利） | point | liability | core |
| `BS.CL.NCA_DUE_1Y` | 一年内到期的非流动负债 | — | point | liability | core |
| `BS.CL.OTHER_CURRENT_LIAB` | 其他流动负债 | — | point | liability | extended |
| `BS.CL.TOTAL` | 流动负债合计 | — | point | liability | **core**（isTotal） |
| `BS.NCL.LT_LOAN` | 长期借款 | — | point | liability | **core** |
| `BS.NCL.BOND_PAY` | 应付债券 | — | point | liability | core |
| `BS.NCL.LEASE_LIAB` | 租赁负债 | — | point | liability | core |
| `BS.NCL.DEFERRED_TAX_LIAB` | 递延所得税负债 | — | point | liability | core |
| `BS.NCL.OTHER_NCL` | 其他非流动负债 | — | point | liability | extended |
| `BS.NCL.TOTAL` | 非流动负债合计 | — | point | liability | core（isTotal） |
| `BS.LIAB.TOTAL` | 负债合计 | — | point | liability | **core**（isTotal） |
| `BS.EQ.PAID_IN` | 实收资本（或股本） | 股本 | point | equity | core |
| `BS.EQ.CAP_RESERVE` | 资本公积 | — | point | equity | core |
| `BS.EQ.SURPLUS` | 盈余公积 | — | point | equity | core |
| `BS.EQ.RETAINED` | 未分配利润 | — | point | equity | **core** |
| `BS.EQ.MINORITY` | 少数股东权益 | — | point | equity | core |
| `BS.EQ.TOTAL_PARENT` | 归属于母公司所有者权益合计 | 归母净资产 | point | equity | **core** |
| `BS.EQ.TOTAL` | 所有者权益合计 | 股东权益合计 | point | equity | **core** |
| `BS.LIAB_EQ.TOTAL` | 负债和所有者权益总计 | — | point | liability | core（isTotal） |

### 2.4 利润表（25 个）

| 编码 | 科目 | 别名（节选） | 期间 | 必需 |
| --- | --- | --- | --- | --- |
| `IS.REV.OPERATING` | 营业收入 | 营业总收入、主营业务收入 | duration | **core** |
| `IS.COST.OPERATING` | 营业成本 | 营业总成本（不可直接映射，见注） | duration | **core** |
| `IS.TAX.SURCHARGE` | 税金及附加 | 营业税金及附加 | duration | core |
| `IS.EXP.SELLING` | 销售费用 | 营业费用 | duration | core |
| `IS.EXP.ADMIN` | 管理费用 | — | duration | core |
| `IS.EXP.RD` | 研发费用 | 研发支出 | duration | core |
| `IS.EXP.FINANCE` | 财务费用 | — | duration | core |
| `IS.EXP.INTEREST` | 其中：利息费用 | 利息支出 | duration | core |
| `IS.EXP.INTEREST_INC` | 其中：利息收入 | — | duration | extended |
| `IS.OTHER.INCOME` | 其他收益 | 政府补助等 | duration | extended |
| `IS.INV.INCOME` | 投资收益 | 对联营企业的投资收益 | duration | core |
| `IS.FV.CHANGE` | 公允价值变动收益 | — | duration | extended |
| `IS.IMPAIR.CREDIT` | 信用减值损失 | 资产减值损失（旧口径） | duration | core |
| `IS.IMPAIR.ASSET` | 资产减值损失 | — | duration | core |
| `IS.PROFIT.DISPOSAL` | 资产处置收益 | — | duration | extended |
| `IS.OP.PROFIT` | 营业利润 | — | duration | **core**（isTotal） |
| `IS.NONOP.INCOME` | 营业外收入 | — | duration | extended |
| `IS.NONOP.EXP` | 营业外支出 | — | duration | extended |
| `IS.PROFIT.TOTAL` | 利润总额 | 税前利润 | duration | **core**（isTotal） |
| `IS.TAX.EXP` | 所得税费用 | — | duration | core |
| `IS.PROFIT.NET` | 净利润 | 净利润（含少数股东） | duration | **core**（isTotal） |
| `IS.PROFIT.NET_PARENT` | 归属于母公司股东的净利润 | 归母净利润 | duration | **core** |
| `IS.PROFIT.NET_MINORITY` | 少数股东损益 | — | duration | core |
| `IS.PROFIT.NET_DEDUCT` | 扣除非经常性损益后的净利润 | 扣非净利润（常出现在"主要财务指标"附表，需单独抓取） | duration | **core**（来源特殊，见注） |
| `IS.EPS.BASIC` | 基本每股收益 | — | duration | extended |

> **注 1**：`IS.COST.OPERATING` 与"营业总成本"不能混。营业总成本 = 营业成本 + 税金及附加 + 三费 + 减值，直接映射会把期间费用算进毛利率。
> **注 2**：`IS.PROFIT.NET_DEDUCT` 不在标准三表内，通常位于年报"主要会计数据和财务指标"章节。缺失时 `DEDUCT_NP_YOY` 返回 NULL，**不得用净利润替代**。

### 2.5 现金流量表（20 个）

| 编码 | 科目 | 期间 | 必需 |
| --- | --- | --- | --- |
| `CF.OP.SALES_CASH` | 销售商品、提供劳务收到的现金 | duration | **core** |
| `CF.OP.TAX_REFUND` | 收到的税费返还 | duration | extended |
| `CF.OP.OTHER_RECEIPT` | 收到其他与经营活动有关的现金 | duration | extended |
| `CF.OP.GOODS_CASH` | 购买商品、接受劳务支付的现金 | duration | **core** |
| `CF.OP.STAFF_CASH` | 支付给职工以及为职工支付的现金 | duration | core |
| `CF.OP.TAX_PAID` | 支付的各项税费 | duration | core |
| `CF.OP.OTHER_PAID` | 支付其他与经营活动有关的现金 | duration | extended |
| `CF.OP.NET` | 经营活动产生的现金流量净额 | duration | **core**（isTotal） |
| `CF.INV.CAPEX` | 购建固定资产、无形资产和其他长期资产支付的现金 | duration | **core** |
| `CF.INV.DISPOSAL` | 处置固定资产、无形资产和其他长期资产收回的现金净额 | duration | core |
| `CF.INV.INVEST_CASH` | 投资支付的现金 | duration | extended |
| `CF.INV.NET` | 投资活动产生的现金流量净额 | duration | **core**（isTotal） |
| `CF.FIN.BORROW` | 取得借款收到的现金 | duration | core |
| `CF.FIN.REPAY` | 偿还债务支付的现金 | duration | core |
| `CF.FIN.DIV_INT_PAID` | 分配股利、利润或偿付利息支付的现金 | duration | **core** |
| `CF.FIN.NET` | 筹资活动产生的现金流量净额 | duration | **core**（isTotal） |
| `CF.SUP.EXCHANGE` | 汇率变动对现金及现金等价物的影响 | duration | extended |
| `CF.SUP.NET_INCREASE` | 现金及现金等价物净增加额 | duration | core（isTotal） |
| `CF.SUP.DEP_AMORT` | 固定资产折旧、油气资产折耗、生产性生物资产折旧 + 无形资产/长期待摊摊销（补充资料合计） | duration | **core**（EBITDA 依赖） |
| `CF.SUP.NET_PROFIT` | 净利润（补充资料） | duration | core（C5 勾稽依赖） |

### 2.6 元信息（非三表，但指标需要）

| 编码 | 内容 | 来源 |
| --- | --- | --- |
| `META.SHARES` | 期末总股本（股） | 报告封面/股本变动表/附注 |
| `META.INDUSTRY` | 行业分类 | 用户选择或报告披露 |
| `META.STANDARD` | 会计准则 | CAS / IFRS |

> 每股指标离开股本无法计算。`META.SHARES` 缺失时 EPS/BPS 优先取披露值，否则返回 NULL 并提示"缺少股本"。

### 2.7 行业扩展（V2，先留出结构）

| 行业 | 扩展内容 |
| --- | --- |
| 银行 | 无"存货/营业成本"，增加"利息净收入""客户贷款及垫款""吸收存款""不良贷款率" |
| 保险 | 增加"已赚保费""赔付支出""保险合同负债" |
| 券商 | 增加"手续费及佣金净收入""融出资金" |
| 地产 | 增加"合同负债（预收房款）""存货（开发成本）"分层 |

**实现要求**：`industries` 字段决定该科目在哪些行业参与必填校验与覆盖率统计，不改代码。

---

## 3. 映射：从报表行到标准科目

### 3.1 映射优先级（严格按序短路）

```text
1. 编码精确匹配        （极少，仅结构化来源）
2. 标准名精确匹配      （清理空白、全角、括号后）
3. 别名表匹配          （aliases，按长度倒序，避免"应收账款"命中"应收账款融资"）
4. 正则/关键词规则      （如 ^其中[：:] 开头 → 附注子项，默认不映射）
5. 结构位置推断        （所属大类 + 上下相邻合计行）
6. LLM 兜底            （必须给定候选 code 集合，输出 code + 置信度 + 理由）
7. 人工确认
```

**已知陷阱（必须写进规则）**

| 陷阱 | 处理 |
| --- | --- |
| "应收票据及应收账款"是合并披露的一行 | 映射到虚拟科目 `BS.CA.NOTE_AR_COMBINED`，由求解器按规则拆分或整体置空（不猜比例） |
| "其中：……"开头的行 | 是子项，不参与加总，映射为 `qualifier` 类，仅在公式显式引用时使用 |
| "减少以'-'号填列" | 该行数值本身为负，保持原样 |
| 同一科目在两个大类下重复出现 | 以 `category` 为准，冲突时进 `unmapped` 队列 |

### 3.2 置信度与流转

| 置信度 | 处理 |
| --- | --- |
| ≥ 0.90 | 自动确认，进入 `mapped` |
| 0.60 – 0.90 | 进入 `pending_review`，界面上标记"待确认"，不参与自动分析 |
| < 0.60 | `unmapped`，公式求值时返回 NULL 并记录缺失科目 |

### 3.3 映射质量指标

- **核心科目覆盖率** = 已映射 core 科目数 / 该报表适用的 core 科目数，目标 ≥ 95%。
- **误映射率**：人工抽查中映射错误的行占比，目标 ≤ 1%。
- 覆盖不足时，指标结果必须显示"因缺少 XX 科目无法计算"，而不是给一个错的数。

---

## 4. 数据校验（勾稽关系）

解析完成后必跑，任一失败 → 报告状态 `needs_review`，不进入自动分析。

| # | 校验 | 公式 | 参与行数 |
| --- | --- | --- | --- |
| C1 | 资产 = 负债 + 权益 | `BS.ASSET.TOTAL = BS.LIAB_EQ.TOTAL` | 1 |
| C2 | 流动 + 非流动 = 总计 | `BS.CA.TOTAL + BS.NCA.TOTAL = BS.ASSET.TOTAL` | 2 |
| C3 | 归母 + 少数 = 全部 | `IS.PROFIT.NET_PARENT + IS.PROFIT.NET_MINORITY = IS.PROFIT.NET` | 2 |
| C4 | 现金衔接 | `期初现金 + CF.SUP.NET_INCREASE = 期末现金` | 2 |
| C5 | 利润表 vs 现金流量表补充资料净利润 | `IS.PROFIT.NET = CF.SUP.NET_PROFIT` | 1 |
| C6 | 明细之和 ≤ 合计 | 各类别明细加总与合计比较 | 已映射明细数 |

### 容差规则（按披露单位推导）

```
容差 = max(1 元, 披露单位 U × (参与行数 n + 1))
```

**为什么不用相对比例。** 勾稽差额只有一个来源：报表把每个数字四舍五入到了披露单位（万元表就是 ±0.5 万元/行）。误差随**行数**增长，与资产规模无关。原先 `max(1 元, 0.01%)` 在 363 亿的报表上会给出 363 万容差——那是真错误，不是舍入。

**为什么加 1 个单位。** 除了逐行舍入，真实年报还存在披露方自身的取整与尾差（尤其「其他」类科目），留一个单位吸收它。

| 报表单位 U | C1（n=1） | C6（n=6） |
| --- | --- | --- |
| 元 | 2 元 | 7 元 |
| 千元 | 2,000 元 | 7,000 元 |
| 万元 | 20,000 元 | 70,000 元 |
| 亿元 | 200,000,000 元 | 700,000,000 元 |

亿元口径看起来宽松，但披露精度本身就是 0.01 亿元级，这是数据的真实分辨率，不是规则问题。每份报表的容差值都会随结果返回并在导出文件中列出，便于复核。

**跨表口径不一致时取最大单位**（例如资产负债表用万元、现金流量表用元），保守按宽的一侧判定，避免误报失败。

---

## 5. 内置指标定义（31 个）

### 5.1 语法

```text
引用：     BS.CA.AR        （标准科目）
          ROE             （其他指标，可嵌套）
          IS.REV.OPERATING[prior]  （上期值）
函数：     avg(x)   =（期初 + 期末）/ 2；无期初时退化为期末并打标 basis=ending
          yoy(x)   =（本期 - 上年同期）/ |上年同期|
          ttm(x)   = 最近四个单季合计
          safe_div(a, b) = b = 0 ? NULL : a / b
          coalesce(a, b...)  = 取第一个非 NULL
运算符：   + - * / ( )，以及比较符用于判断类指标
```

### 5.2 空值语义（统一规则，避免每个指标各写一套）

1. 任一操作数为 NULL → 结果 NULL（**不静默当 0**）。
2. `safe_div` 分母为 0 → NULL，且记录 `reason=div_zero`。
3. 结果为 NULL 时，前端显示"—"，并可通过"为什么算不出来"提示缺失科目名。
4. 明确需要"缺失即 0"的场景（如累计折旧无披露视为 0），公式内显式写 `coalesce(BS.NCA.ACC_DEP, 0)`，**不允许引擎默认补 0**。

### 5.3 成长性（4）

| 编码 | 指标 | 表达式 | 单位 | 异常策略 |
| --- | --- | --- | --- | --- |
| `REV_YOY` | 营业收入同比 | `yoy(IS.REV.OPERATING)` | % | 上年 ≤ 0 → NULL（负基数同比无意义） |
| `NP_YOY` | 归母净利同比 | `yoy(IS.PROFIT.NET_PARENT)` | % | 上年 ≤ 0 → NULL |
| `DEDUCT_NP_YOY` | 扣非净利同比 | `yoy(IS.PROFIT.NET_DEDUCT)` | % | 无扣非数据 → NULL，**禁止用净利润替代** |
| `REV_CAGR3` | 营收三年复合增速 | `cagr(IS.REV.OPERATING, 3)` = `(本期/三年前)^(1/3) - 1` | % | 基期 ≤ 0 或不足 3 年 → NULL |

### 5.4 盈利能力（5）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `GM` | 毛利率 | `safe_div(IS.REV.OPERATING - IS.COST.OPERATING, IS.REV.OPERATING)` | % | **不减税金及附加**（行业通行口径，与部分研报差异需在产品内说明） |
| `NPM` | 净利率 | `safe_div(IS.PROFIT.NET, IS.REV.OPERATING)` | % | 分子用**全部净利润**（含少数股东），归母口径单列 `NPM_PARENT` |
| `ROE` | 净资产收益率 | `safe_div(IS.PROFIT.NET_PARENT, avg(BS.EQ.TOTAL_PARENT))` | % | 平均净资产；加权 ROE 优先取披露值，另建 `ROE_WA` |
| `ROA` | 总资产收益率 | `safe_div(IS.PROFIT.NET, avg(BS.ASSET.TOTAL))` | % | 全部净利润 / 平均总资产 |
| `ROIC` | 投入资本回报率 | `safe_div(EBIT * (1 - TAX_RATE), avg(INTEREST_DEBT + BS.EQ.TOTAL))` | % | `TAX_RATE` = `clamp(safe_div(IS.TAX.EXP, IS.PROFIT.TOTAL), 0, 0.5)`，缺省 0.25；`INTEREST_DEBT` 见 §5.8 |

### 5.5 营运效率（4）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `AR_DAYS` | 应收账款周转天数 | `safe_div(avg(BS.CA.AR + BS.CA.NOTE_RECV), IS.REV.OPERATING) * 365` | 天 | 用**营业收入**（含税与否需统一：默认不含税）；应收+应收票据合并口径 |
| `INV_DAYS` | 存货周转天数 | `safe_div(avg(BS.CA.INVENTORY), IS.COST.OPERATING) * 365` | 天 | 分母用**营业成本** |
| `AP_DAYS` | 应付账款周转天数 | `safe_div(avg(BS.CL.AP + BS.CL.NOTE_PAY), IS.COST.OPERATING) * 365` | 天 | 分母用营业成本 |
| `CCC` | 现金转换周期 | `AR_DAYS + INV_DAYS - AP_DAYS` | 天 | 任一为 NULL → NULL |

> **365 vs 360**：默认 365。若需与特定数据源对齐，通过 `days_basis` 参数配置，指标结果记录所用基准。

### 5.6 偿债能力（7）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `DEBT_RATIO` | 资产负债率 | `safe_div(BS.LIAB.TOTAL, BS.ASSET.TOTAL)` | % | 期末值，非平均 |
| `INTEREST_DEBT_EQ` | 有息负债/股东权益 | `safe_div(INTEREST_DEBT, BS.EQ.TOTAL)` | % | 债务口径见 §5.10 的 `INTEREST_DEBT`；分母含少数股东权益，与 ROIC 同源；债务科目全部未披露时分子按 0 计（会低估杠杆） |
| `CURRENT_RATIO` | 流动比率 | `safe_div(BS.CA.TOTAL, BS.CL.TOTAL)` | 倍 | 期末值 |
| `QUICK_RATIO` | 速动比率 | `safe_div(BS.CA.TOTAL - BS.CA.INVENTORY, BS.CL.TOTAL)` | 倍 | **不扣预付**（简化口径），严格口径另建 `QUICK_RATIO_STRICT` |
| `EBITDA` | 息税折旧摊销前利润 | `IS.OP.PROFIT + coalesce(IS.EXP.INTEREST, 0) + coalesce(CF.SUP.DEP_AMORT, 0)` | 元 | 以营业利润为起点（已含其他收益/投资收益），与"净利润倒推"口径不同，需在结果页注明 |
| `NET_DEBT_EBITDA` | 净负债/EBITDA | `safe_div(INTEREST_DEBT - BS.CA.CASH, EBITDA)` | 倍 | EBITDA ≤ 0 → NULL |
| `INT_COVER` | 利息保障倍数 | `safe_div(IS.PROFIT.TOTAL + coalesce(IS.EXP.INTEREST, 0), IS.EXP.INTEREST)` | 倍 | 利息费用 = 0 或 NULL → NULL（不是无穷大） |

### 5.7 现金流质量（5）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `OCF_NI` | 净现比 | `safe_div(CF.OP.NET, IS.PROFIT.NET)` | 倍 | 净利润 ≤ 0 → NULL（负利润下比率无解释力） |
| `CASH_TO_REV` | 收现比 | `safe_div(CF.OP.SALES_CASH, IS.REV.OPERATING)` | 倍 | 分子含税、分母不含税 → 合理值略大于 1 |
| `FCF` | 自由现金流 | `CF.OP.NET - CF.INV.CAPEX` | 元 | 简化口径（不含处置收回） |
| `FCF_MARGIN` | 自由现金流利润率 | `safe_div(FCF, IS.REV.OPERATING)` | % | — |
| `OCF_YOY` | 经营现金流同比 | `yoy(CF.OP.NET)` | % | 上年 ≤ 0 → NULL |

### 5.8 结构与费用（4）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `EXP_RATIO` | 期间费用率 | `safe_div(IS.EXP.SELLING + IS.EXP.ADMIN + IS.EXP.RD + IS.EXP.FINANCE, IS.REV.OPERATING)` | % | 含研发费用（新准则单列后必须计入，否则跨年不可比） |
| `RD_RATIO` | 研发费用率 | `safe_div(IS.EXP.RD, IS.REV.OPERATING)` | % | 无披露 → NULL |
| `GW_EQ` | 商誉/归母净资产 | `safe_div(BS.NCA.GOODWILL, BS.EQ.TOTAL_PARENT)` | % | 无商誉 → 0（该项"未披露"与"为零"业务等价，显式 `coalesce(...,0)`） |
| `CIP_FA` | 在建工程/固定资产 | `safe_div(BS.NCA.CIP, BS.NCA.FIXED_ASSET)` | % | 固定资产 0 → NULL |

### 5.9 每股与派生（2）

| 编码 | 指标 | 表达式 | 单位 | 口径要点 |
| --- | --- | --- | --- | --- |
| `EPS` | 每股收益 | `coalesce(IS.EPS.BASIC, safe_div(IS.PROFIT.NET_PARENT, META.SHARES))` | 元/股 | 优先取披露值（已按加权股数计算） |
| `BPS` | 每股净资产 | `safe_div(BS.EQ.TOTAL_PARENT, META.SHARES)` | 元/股 | 期末股本，不加权 |

### 5.10 公共子指标（非独立展示，供引用）

| 编码 | 定义 | 说明 |
| --- | --- | --- |
| `INTEREST_DEBT` | `coalesce(BS.CL.SHORT_LOAN,0) + coalesce(BS.CL.NCA_DUE_1Y,0) + coalesce(BS.NCL.LT_LOAN,0) + coalesce(BS.NCL.BOND_PAY,0) + coalesce(BS.NCL.LEASE_LIAB,0)` | 有息负债的简化定义（含一年内到期） |
| `EBIT` | `IS.PROFIT.TOTAL + coalesce(IS.EXP.INTEREST,0)` | 息税前利润 |
| `TAX_RATE` | `clamp(safe_div(IS.TAX.EXP, IS.PROFIT.TOTAL), 0, 0.5)`，缺省 0.25 | 实际税率，用于 ROIC |
| `NET_ASSET` | `BS.EQ.TOTAL_PARENT` | 归母净资产 |

> `INTEREST_DEBT` 把"一年内到期的非流动负债"整体计入，属于**偏保守口径**（该行可能含非有息项目）。需在结果页以 `definition_note` 显示，避免被质疑。

---

## 6. 口径争议清单（需要被产品显式回答，而不是留给出题人）

这些点若不定，同一个指标在不同人手里就是两个数。建议在结果页对每个指标提供"口径说明"折叠项，逐条写明：

| # | 争议 | 本站口径 | 影响 |
| --- | --- | --- | --- |
| D1 | 毛利率是否扣税金及附加 | 不扣 | 与部分券商研报存在 0.5-2pct 差异 |
| D2 | 净利率用归母还是全部净利润 | 全部净利润 | 与"归母净利率"不同 |
| D3 | ROE 用期末还是平均净资产 | 平均 | 与披露的加权 ROE 不同 |
| D4 | 周转天数用 360 还是 365 | 365（可配） | 差异约 1.4% |
| D5 | 应收账款是否含应收票据/应收款项融资 | 含票据，不含融资 | 影响 AR_DAYS |
| D6 | EBITDA 起点是营业利润还是净利润倒推 | 营业利润 | 是否含投资收益/其他收益不同 |
| D7 | 有息负债是否含租赁负债 | 含 | 新租赁准则后差异明显 |
| D8 | 期间费用是否含研发 | 含 | 2018 年后必须含 |
| D9 | 负利润时净现比是否展示 | 不展示（NULL） | 避免"负负得正"的误读 |
| D10 | 上年为负时的同比 | 不计算（NULL） | 比率无经济含义 |

---

## 7. 质量验收

### 7.1 回归样本集（V1 必须建）

| 项 | 要求 |
| --- | --- |
| 样本量 | ≥ 3 家 × 3 年（含 1 家制造业、1 家地产、1 家负利润公司） |
| 基准 | 人工 Excel 复算，逐指标对比，误差 0（展示层舍入后完全一致） |
| 覆盖 | 30 个指标 × 3 家 × 3 年 = 270 个校验点，通过率 100% |

### 7.2 上线门槛

1. 核心科目覆盖率 ≥ 95%，20 个星级 core 科目 100%。
2. 6 条勾稽校验在三份真实年报上全部通过。
3. 抽取错误率（人工抽查 200 行）≤ 1%。
4. 每个指标的下钻链路可用：指标 → 公式 → 科目 → 报表行 → 原文页码。

---

## 8. 施工顺序（建议 4 个迭代）

| 迭代 | 交付 | 依赖 |
| --- | --- | --- |
| S1 | COA 表（94 科目 + 别名库）+ 映射器 v1（精确/别名/正则）+ 映射确认界面 | 无 |
| S2 | 校验器（C1-C6）+ 报告状态机（`needs_review`）+ 人工校对台最小版 | S1 |
| S3 | 表达式引擎（CEL + 财务函数白名单）+ 试算 + 循环依赖检测 | S1 |
| S4 | 30 指标上线 + 回归样本集 + 下钻链路 + 口径说明文案 | S2、S3 |

**S3 决策（已实施，修正原建议）**：最终没有采用 CEL，而是自研了一个约 250 行的极简解析器（`internal/domain/indicator/expr.go`），原因有三：

1. CEL 的标识符不能带点（`.`) 做属性访问，`IS.REV.OPERATING` 这样写会被解析成字段选择，只能退化成 `acct["IS.REV.OPERATING"]`，公式可读性直接塌掉；
2. CEL 没有 NULL 语义，而「缺科目 → 结果为空而不是 0」是这个产品最核心的正确性要求，用 CEL 需要在每个函数里手工包装 optional；
3. 财务公式只需要四则运算 + 白名单函数，不需要图灵完备；自研解析器可以做到 100% 分支覆盖，且解析期就能拒绝白名单外的调用。

财务语义仍然放在科目与指标元数据里，表达式只负责算术。

---

## 9. 待评审确认

1. **星级 core 科目清单**是否再收窄（当前 12 个必须 100%：AR、INVENTORY、CA.TOTAL、ASSET.TOTAL、SHORT_LOAN、AP、EQ.TOTAL_PARENT、REV、COST、OP.PROFIT、IS.PROFIT.NET、IS.PROFIT.NET_PARENT）。
2. **D1-D10 口径**是否全部认可，尤其 D2（净利率）、D5（应收口径）、D6（EBITDA 起点）。
3. `META.SHARES` 的抓取来源是否可靠到可以支撑 EPS/BPS；不可靠则先将两个指标标为"实验性"。
4. 是否需要同时提供 `parent` 口径的 30 个指标（工作量约 +30%，但审计/尽调场景需要）。
5. 行业扩展的优先级：银行报表科目差异最大，但客户价值也最高，需按首批客户定。

---

## 10. 种子数据（已落地）

标准科目表以 YAML 作为唯一真源，随服务启动写入数据库，代码位置：

| 项 | 位置 |
| --- | --- |
| 种子数据 | `internal/infrastructure/persistence/coa/accounts.yaml` |
| 模型 | `internal/infrastructure/persistence/coa/model.go`（`coa_accounts` / `coa_account_aliases`） |
| 加载器 | `internal/infrastructure/persistence/coa/seed.go`（`LoadSeed` / `SeedStandardAccounts`） |
| 装配 | `persistence.AutoMigrate` 建表 → `persistence.SeedStandardAccounts` 写入（`AUTO_MIGRATE=true` 时） |
| 单测 | `seed_test.go`（数量、不变量、别名冲突、非法数据） |
| 集成测试 | `seed_db_test.go`（需 `COA_TEST_DSN`，验证幂等与落库结果） |

### 10.1 加载语义

- **科目按 `code` upsert**：改 YAML 后重启即生效，无需手工写迁移。
- **别名表每次全量重建**：别名属于代码资产，在数据库里手工加的别名会被覆盖。需要新增别名请改 YAML 并提交。
- **校验失败即启动失败**：重复编码、跨科目别名冲突、合计行可加总、编码格式非法，任何一个都会让服务起不来——宁可不启动，也不带着错别名进库。
- **派生字段不入 YAML**：`statement` / `category` / `period_type` / `direction` 由 `code` 推导，避免两处维护不一致。

### 10.2 编码规范（已执行）

编码固定三段 `{域}.{大类}.{科目}`，第二段必须是大类。首版已把利润表的科目归到 `PROFIT` 大类下（如 `IS.PROFIT.NET`、`IS.PROFIT.NET_PARENT`），把"其中：利息费用"归到 `EXP` 大类下（`IS.EXP.INTEREST`），避免出现两段或四段编码。

### 10.3 验证方式

```bash
# 纯数据校验（不需要数据库）
go test ./internal/infrastructure/persistence/coa/ -v

# 落库验证（需要可写的测试库）
COA_TEST_DSN='postgres://ledger:change-me@127.0.0.1:5432/coa_verify?sslmode=disable' \
  go test ./internal/infrastructure/persistence/coa/ -run TestSeedIntoDatabase -v
```

---

## 11. 实现状态（v1.0 已落地）

| 能力 | 状态 | 位置 |
| --- | --- | --- |
| 94 个标准科目 + 121 条别名 | ✅ 已落库 | `internal/infrastructure/persistence/coa/accounts.yaml` |
| 报表行 → 标准科目匹配（名称/别名，含归一化） | ✅ | `internal/domain/coa/account.go` |
| 表达式解析与求值（四则 + 9 个白名单函数 + NULL 传播） | ✅ | `internal/domain/indicator/expr.go` |
| 31 个内置指标 + 4 个辅助指标 | ✅ | `internal/domain/indicator/definition.go` |
| 指标计算用例（单位换算、口径过滤、覆盖度） | ✅ | `internal/application/indicator/compute.go` |
| HTTP：指标字典 / 单报告指标 | ✅ | `GET /api/indicators`、`GET /api/reports/:id/indicators` |
| 映射确认（自动匹配 + 人工确认同一行） | ✅ | `internal/application/coa/mapping.go`、表 `report_fact_rows` |
| 勾稽校验 C1-C6 | ✅ | `internal/domain/indicator/checks.go` |
| Excel 导出（报告信息 / 指标 / 勾稽 / 映射 四表） | ✅ | `internal/application/export`、`internal/infrastructure/excel` |
| 多期历史（CAGR/TTM） | ⏳ 返回 `insufficient_history` | 需要多期数据源 |
| 指标结果持久化（`IndicatorResult`） | ⏳ 当前按请求实时计算 | 见 §4 数据模型约定 |
| 母公司口径批量指标 | ⏳ 仅支持 `scope=parent` 实时计算 | — |

### 11.1 API 契约

```http
GET /api/indicators
→ {"data":{"indicators":[{"code":"GM","name":"毛利率","unit":"%","scale":100,"expression":"...","note":"..."}]}}

GET /api/reports/{id}/indicators?scope=consolidated&codes=GM,ROE
→ {"data":{
     "reportId":"...","scope":"consolidated","period":"2024-12-31",
     "coverage":{"mustTotal":12,"mustMapped":11,"missingMust":["IS.PROFIT.NET_DEDUCT"]},
     "indicators":[{"code":"GM","value":40.12,"status":"ok","raw":0.4012,"expression":"..."}],
     "unmapped":["其中：应收利息"],
     "warnings":[]
   }}
```

没有值的指标返回 `status=undefined` + `reason` + `missing`，前端据此显示「因为缺少 XX 科目」，而不是一个破折号。

### 11.2 两个实现层的口径决定

1. **百分比在输出层已经乘 100**：`Definition.Scale = 100`，`value` 直接是 28.4 而不是 0.284；`raw` 保留未缩放值供再计算。指标间引用一律使用 `raw`，避免 ROIC 引用 TAX_RATE 时被二次缩放。
2. **单位换算发生在读取时**：抽取器把报表原样的数值（万元/亿元）存库，计算时按报表声明的 `Unit` 统一换算为元。这与 PRD §3.1.3「以元落库」不同——落库换算需要改抽取链路，属于 R-05 的施工内容，当前用读取时换算保证指标正确，代价是每条读路径都要记得换算。

### 11.3 映射确认的两个设计决定

**1. 自动匹配结果不落库，只存人的决定。**

> **注（2026-10 存储重构后修订）**：本节描述的「匹配是纯函数、不落库」已经反转。
> 自动匹配结果现在随解析产物一起写进 `report_fact_rows`（`mapping_status` + `confidence` + `mapping_source`），
> 人工确认直接改这一行（`confirmed`），`DELETE /api/reports/{id}/mappings` 退回自动匹配。
> 原因见 `docs/plan-报表存储重构.md`：不落库就只能在每次查询时重算，而重算意味着「同样的原文、同样的科目表，
> 两次查询可能给出不同答案」，且一次性解析的产物无法与「当时用哪版规则算的」对上号。

**2. 映射定位用 `(run 内的报表, sort_order)`。**

报表行在领域模型里没有独立 ID，而 `(报表种类 + 口径, 行号)` 在一次解析产物内唯一。
重解析会追加一个新 run（旧的连同行映射原样保留），因此人工确认落在哪一版上不再随重解析失效。

### 11.4 勾稽校验

| 编号 | 校验 | 状态 |
| --- | --- | --- |
| C1 | 资产 = 负债和所有者权益 | ✅ |
| C2 | 流动 + 非流动 = 资产总计 | ✅ |
| C3 | 归母净利 + 少数股东损益 = 净利润 | ✅ |
| C4 | 期初现金 + 现金净增加额 = 期末现金 | ✅ |
| C5 | 利润表净利润 = 现金流量表补充资料净利润 | ✅（缺 `CF.SUP.NET_PROFIT` 行时标记 `skipped`） |
| C6 | 流动资产明细之和 ≤ 流动资产合计 | ✅ |

两条语义约定：

- **`skipped` 不等于 `pass`，也不等于 `fail`**：它表示数据不足以判断。`healthy` 只看有没有 `fail`，否则缺失补充资料净利润（`CF.SUP.NET_PROFIT`）的报告会永远不健康。
- **C6 只判「明细之和 > 合计」，不判「明细之和 < 合计」**：未映射的明细行天然会让合计更大，不足是正常现象，超过一定是错配或重复计入。

### 11.5 映射 API

```http
GET /api/reports/{id}/mappings?scope=consolidated
→ {"data":{"items":[{"statementId":"st-1","sortOrder":0,"label":"应收账款",
      "suggestedCode":"BS.CA.AR","confidence":1,"code":"BS.CA.AR","source":"auto"}],
    "summary":{"total":120,"mapped":96,"confirmed":12,"manual":3,"rejected":5,
               "unmapped":19,"mustTotal":12,"mustMapped":11}}}

PUT /api/reports/{id}/mappings
{"items":[{"statementId":"st-1","sortOrder":0,"code":"BS.CA.AR","status":"confirmed"}]}
→ {"data":{"updated":1}}     # 任一校验失败则整体拒绝，不做部分写入

DELETE /api/reports/{id}/mappings                    # 全部恢复自动
DELETE /api/reports/{id}/mappings?statementId=&sortOrder=   # 单行恢复自动
→ {"data":{"reset":true}}

GET /api/accounts
→ {"data":{"accounts":[{"code":"BS.CA.AR","name":"应收账款","required":"must","aliases":[...]}]}}
```

映射来源除人工决定外，还有一类自动判定：

- `section`：**段落标题行**（如「流动资产：」）。这类行没有金额、是报表结构而非科目，
  不进入「未匹配」计数，也不允许映射——否则每份报告都要分析師手动否决三五行。

### 11.6 Excel 导出

```http
GET /api/reports/{id}/export/indicators.xlsx?scope=consolidated
→ 200 application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
   Content-Disposition: attachment; filename*=UTF-8''<URL 编码的中文文件名>
```

**为什么导出四张表而不是一张指标表。** 拿走文件的人往往不在系统里（发给组长、贴进研报、传给客户）。只给一张指标表，他没有任何办法判断这些数字可不可信。所以附录必须自带「这份数据是怎么来的」：

| Sheet | 内容 | 解决的问题 |
| --- | --- | --- |
| 报告信息 | 报告名、期间、口径、强制科目覆盖、校验结论、导出时间 | 这张表属于哪份报告 |
| 指标 | 分类/指标/编码/数值/单位/状态/说明/表达式 | 数字是多少、怎么算的 |
| 勾稽校验 | C1-C6 的左右值、差额、容差 | 数据本身对不对 |
| 科目映射 | 每行原文科目映射到哪个标准科目、来源 | 数字从哪一行来 |

三个实现约定：

1. **数值写成数字类型**，不是字符串——否则分析师在 Excel 里拉不了透视表、写不了公式。
2. **无值写「—」而不是 0**，与界面一致，避免被当成真实数值参与求和。
3. **金额不做亿元换算**：卡片上的「72.70 亿元」只是展示优化，文件里统一是元，口径唯一。
