# 投资者分析模块设计与实施规划

> 前提：不做历史数据迁移以外的改造；个股/行业分析**只读**已有报告库与指标引擎，
> 不引入行情、估值、外部财务数据源。本模块的产物是「可复核的分析快照」，
> 不是「荐股结论」。

## 1. 现状（制定方案时的代码事实）

| 事实 | 位置 | 对方案的影响 |
| --- | --- | --- |
| 报告已带 `StockCode` / `CompanyName` / `Period` / `Currency` | `domain/report/company.go` | 个股维度已有锚点，**没有行业字段** |
| 报告按 `user_id` 隔离，跨用户访问返回 404 | `domain/report/repository.go` 与各持久化实现 | 行业分析样本 = 当前用户可见报告，这是硬约束 |
| 报告列表只支持 `Keyword` 模糊匹配（名称/公司名/代码） | `report.ListQuery` | 跨报告聚合需要**精确**的按股票代码查询，必须新增 |
| 指标实时计算，输入是单份 `ReportSnapshot`，只取第 0、1 列 | `application/indicator/compute.go` | 多年序列要靠「每份报告贡献 1~2 个期间点」拼出来 |
| 指标定义 30 个、分类固定、空值带 `Reason` | `domain/indicator/definition.go` | 直接复用，不新增公式语言 |
| 勾稽校验 C1~C6，`Healthy` 是布尔结论 | `domain/indicator/checks.go` | 不健康的报告不得进入同业分位 |
| `analysis` 上下文是「提问 → LLM 问答」，产物是一段文本 | `domain/analysis/analysis_task.go` | 与本模块「可查询数值产物」的生命周期不同，**不应塞进去** |
| 期间维度 `dim_period` 全局共享、无 `user_id` | `PeriodRepository` | 行业字典可以照此办理：全局只读字典 |
| 全仓 `grep -i industry` 无命中 | — | 行业体系从零开始 |

## 2. 目标与非目标

### 目标

1. **个股分析**：给定股票代码，把它名下多份报告拼成按期间排列的指标序列，
   给出同比/复合增速/连续性判断、同业分位、风险提示，并附可下钻的报告来源。
2. **行业分析**：给定行业，对用户的同业样本做横截面统计（中位数、P25/P75、排名），
   识别龙头与落后者，并给出行业层面的规模与盈利趋势。
3. **可复核**：每个结论都能追到 `reportId + revision + 期间`；数值产物不可变、可版本化。
4. **不编数**：所有数字来自 `ReportSnapshot` 与指标引擎，LLM 只写解读。

### 非目标（本轮不做）

- 实时行情、PE/PB/市值等估值指标（需要外部行情源，与现有数据模型无关）。
- 自动行业分类（没有权威映射就靠猜；只做人工归类 + 未归类清单）。
- 跨用户共享报告库（会推翻现有数据隔离模型，见 §12 决策点 1）。
- 评级、目标价、买卖建议。
- 附注中的股东结构、分红、股权质押等另类数据（后续从 `report_notes` 扩展）。

## 3. 领域模型

新增限界上下文 `investor`（`internal/domain/investor`）。它不复制报告数据，
只持有「标的 → 行业」的归属关系与「分析产物」。

```text
investor:  Stock（聚合根） · Industry（全局字典） · AnalysisRun（聚合根，不可变产物）
```

### 3.1 Stock｜个股标的

```go
type Stock struct {
    id           StockId
    ownerID      ddd.OwnerID
    code         ddd.StockCode // 归一化后的代码，如 600519.SH
    name         string
    industryCode string        // 指向 Industry.code，空表示未归类
    currency     string        // 默认 CNY
    tags         []string      // 自选分组，如「白酒」「重仓」
    createdAt, updatedAt time.Time
}
```

不变量：

- `(ownerID, code)` 唯一；同一用户重复登记视为更新名称/行业，不新建。
- `industryCode` 为空合法（未归类），但不得指向不存在的行业。
- 删除标的只删归属关系，不删报告；报告仍可独立访问。

**为什么需要 Stock 而不是直接读报告上的 stockCode**：行业归属属于「公司」而不是
「某一年报告」；同一公司多份报告若各存一份行业，必然出现同一家公司两个行业的分裂。
Stock 是这家公司在系统里的唯一登记处，也承载「尚未上传报告的自选股」。

### 3.2 Industry｜行业字典

全局只读字典，无 `user_id`（与 `dim_period` 同一性质）：

```go
type Industry struct {
    Code       string // SW.801120
    Name       string // 食品饮料
    ParentCode string // 一级为空
    Level      int    // 1 / 2
    Standard   string // sw / csrc / custom
    SortOrder  int
}
```

内置申万一级 31 个作为种子；`standard` 字段保证换分类标准时不用改表结构。
科目表规范 §2.7 已为「行业扩展科目」留了结构，本模块不碰科目表，只在行业维度上归类。

### 3.3 AnalysisRun｜分析产物

```go
type Kind string // stock | industry

type AnalysisRun struct {
    id          AnalysisRunId
    ownerID     ddd.OwnerID
    kind        Kind
    subjectKey  string // 个股=StockCode，行业=Industry.Code
    revision    int    // 同一标的第 N 次分析
    fromLabel, toLabel string
    status      Status // running | succeeded | failed
    fingerprint string // 输入指纹，见 §4
    payload     Payload // 数值产物（JSONB）
    narrative   string  // LLM 解读
    narrativeErr string
    modelConfigID, promptVersion string
    createdAt time.Time
    startedAt, finishedAt *time.Time
}
```

不变量：

- `(ownerID, kind, subjectKey, revision)` 唯一，`revision` 只增不覆盖（对齐 `ParseRun`）。
- `succeeded` 的产物永不修改；重新分析 = 新 revision。
- 数值失败 → `failed`；仅解读失败 → `succeeded` + `narrativeErr`（数字才是主体）。

### 3.4 StockCode 值对象

放 `internal/domain/ddd`（report 与 investor 共用，避免两套归一化规则）：

```go
type StockCode struct{ code, market string } // 600519 / SH
func ParseStockCode(raw string) (StockCode, error)
// 600519 / 600519.SH / sh600519 / 600519.XSHG → 600519.SH
```

规则：取 6 位数字 + 市场后缀；6/9 开头 → SH，0/3 开头 → SZ，4/8 开头 → BJ；
无法识别直接报错，**不做模糊猜测**（猜错的代码会把两家公司拼成一条序列）。

## 4. 数据模型

```sql
-- 全局字典（无 user_id）
create table investor_industries (
    code        text primary key,
    name        text not null,
    parent_code text references investor_industries(code),
    level       int  not null,
    standard    text not null,          -- sw | csrc | custom
    sort_order  int  not null default 0
);

-- 标的登记（user 隔离）
create table investor_stocks (
    id            text primary key,
    user_id       text not null,
    stock_code    text not null,        -- 600519.SH
    company_name  text not null default '',
    industry_code text references investor_industries(code),
    currency      text not null default 'CNY',
    tags          jsonb not null default '[]',
    created_at    timestamptz not null,
    updated_at    timestamptz not null,
    unique (user_id, stock_code)
);
create index idx_investor_stocks_industry on investor_stocks (user_id, industry_code);

-- 分析产物（user 隔离，只追加）
create table investor_analysis_runs (
    id              text primary key,
    user_id         text not null,
    kind            text not null check (kind in ('stock','industry')),
    subject_key     text not null,
    revision        int  not null,
    from_label      text not null default '',
    to_label        text not null default '',
    status          text not null,
    fingerprint     text not null,
    payload         jsonb not null default '{}',
    narrative       text not null default '',
    narrative_err   text not null default '',
    model_config_id text not null default '',
    prompt_version  text not null default '',
    created_at      timestamptz not null,
    started_at      timestamptz,
    finished_at     timestamptz,
    unique (user_id, kind, subject_key, revision)
);
create index idx_investor_runs_subject on investor_analysis_runs (user_id, kind, subject_key, revision desc);
create index idx_investor_runs_fingerprint on investor_analysis_runs (user_id, fingerprint);
```

**为什么 payload 用 JSONB 而不是事实长表**：与 `report_facts` 相反——那边的数据是原始
事实、要被公式逐字段查询；这里的产物是派生结果，只按「标的 + 版本」整取整存，
永远不会 `where roe > 0.2`。拆成 20 张表只会增加迁移负担，不增加能力。

**fingerprint**：`sha256(sorted(reportId:runRevision:overrideMaxModifiedAt) + from/to + formulaVersion)`。
用途有两个：同一输入重复提交直接返回已成功的 run；输入变了则在响应里提示
「数据已更新，建议重新分析」。override 的版本用 `max(modified_at)` 近似即可。

### 4.1 report 侧最小改动

`report_reports` 增加归一化列 `stock_key text not null default ''` 与索引
`(user_id, stock_key)`，在 `Save` 时由 `ddd.ParseStockCode` 写入（解析不出的保持空）。

`domain/report.Repository` 增加一个方法：

```go
// ListByStock 返回该用户 stock_key 命中的报告，按报告期倒序。
ListByStock(ctx context.Context, code ddd.StockCode) ([]*Report, error)
```

不扩 `ListQuery.Keyword` 的模糊匹配：`600519` 会命中代码为 600519 的报告与任何
名称含该串的报告，用它拼序列迟早把两家公司混在一起。

## 5. 计算设计

### 5.1 复用单报告指标求值（先做一次小重构）

`application/indicator.ComputeUseCase.compute` 目前是私有方法，investor 无法复用。
它内部有三条**不能复制**的语义：报表遍历顺序（先到先得）、矩阵取值规则、覆盖率口径。

重构方式：把 `compute` 主体下沉为领域层纯函数

```go
// domain/indicator/evaluate_snapshot.go
func EvaluateSnapshot(reg *Registry, catalog coa.Catalog,
    snap *report.ReportSnapshot, scope report.StatementScope) SnapshotResult
```

`application/indicator.ComputeUseCase` 改为「加载 → 调纯函数 → 组装 DTO」，
输出与今天逐字段一致。必须先补等价性测试（现有 `compute_test.go` 的夹具同时跑
新旧两条路径），再让 investor 依赖新函数。

### 5.2 个股序列组装

`application/investor/collect.go` 是**唯一**取数入口（概览与分析产物共用）：

1. `reports.ListByStock(code)` → 只取 `parsed` 状态。
2. 逐份 `snapshots.Load`，`EvaluateSnapshot(scope=consolidated)`。
3. 期间提取：每张报表取 `PeriodAt(0)`（本期）为**主点**，`PeriodAt(1)`（对比期）为
   **次点**，两点都进候选池；但序列的年份区间由主点决定，次点只补区间内的空洞、
   不向前后外推（只有一年主点时例外，见 §10 M2 偏离 1）。
4. 去重键 `(year, duration, quarter)`：
   - 年报优先于季报（同一年同时有 `fy` 与 `q` 时，`fy` 是完整口径）；
   - 同键多条：主点优先于次点；同为次点时取 `parsedAt` 更晚的一份；
   - 被淘汰但存在的更早报告记为 `restated=true`，并在 `warnings` 写明
     「2023 年报存在重述，采用 2023-06 上传的版本」。
5. 币种不是 CNY 的报告整份排除（不做汇率折算），记 `currency_mismatch` 警告。
6. 累计不足 2 个期间 → 不生成趋势段，只返回单期快照与 `insufficient_history`。

序列点结构（产物 DTO，独立于 `indicator.Result`，避免上游字段改动破坏历史产物）：

```json
{
  "label": "2024-12-31", "year": 2024, "duration": "fy",
  "reportId": "...", "revision": 3, "parsedAt": "...",
  "healthy": true, "restated": false,
  "indicators": { "ROE": {"value": 0.31, "status": "ok"},
                  "REV_YOY": {"status": "missing", "reason": "missing_account"} },
  "amounts": { "IS.REV.OPERATING": 120000000000 }
}
```

### 5.3 个股派生结论

纯函数 `domain/investor/analysis.go`，输入是上面的点集，输出：

- **趋势**：首末期间 CAGR（区间不足 3 年不给，沿用 `insufficient_history` 语义）、
  连续两期/三期同向变化（营收、净利、经营现金流）、ROE 三年中位数与方向。
- **质量**：净现比 `OCF_NI`、收现比、毛利率变动、资产负债率变动（阈值写常量，可配置）。
- **资本回报**：ROE 与 ROIC 是否同时过线、以及有息负债/所有者权益（`INTEREST_DEBT_EQ`，
  指标目录里的可见指标）是否够低。三个数全部读 `Point.Indicators`，杠杆口径只存在于
  `INTEREST_DEBT` 表达式里，分析层不再自己拼科目清单
  （`ROE_QUALITY_BAR` / `ROIC_QUALITY_BAR` = 15%，`INTEREST_DEBT_TO_EQUITY_BAR` = 50%，
  连续 `QualityYears` = 3 年为「好生意」的强度门槛）。三项全中给 `GOOD_BUSINESS`（info），
  ROE 过线但资本效率或杠杆不达标给 `LEVERAGED_ROE`（warn）。用有息负债而不是资产负债率：
  应付账款、合同负债是供应商给的浮存金，算进杠杆会把好生意误判成高杠杆。ROE 不达标的点
  在这里不发言——「赚得少」由趋势与 `ROE_MEDIAN` 表达，不重复下结论。
- **风险信号**：任一年 `!healthy`、覆盖率低于阈值、连续两期经营现金流为负、
  商誉/净资产超阈值、应收天数连续上升。每条信号必须带 `evidence`（科目 + 期间 + 值）。
- **同业分位**：见 §5.4。

所有结论输出 `{code, level(info|warn|risk), message, evidence[]}`，
不允许返回「建议买入/卖出」。

### 5.4 行业横截面

`application/investor/collect.go` 的行业分支：

1. 按 `industry_code` 取该用户全部标的（含子行业时按 `parent_code` 递归）。
2. 对每个标的执行 §5.2，只保留**同一期间**（默认取样本中出现次数最多的最新 `fy`，
   也可由请求 `period` 指定）。
3. 样本过滤（顺序固定，结果可复现）：
   - 报告不健康 → 排除，写 `excluded[i].reason = "unhealthy"`；
   - 关键指标缺失 → 该指标不计入其分布，但标的仍参与其他指标；
   - 币种不符 → 整只排除。
4. 每个指标的分布：`count / min / p25 / median / p75 / max / mean`。
   用中位数而不是均值做主口径：行业里一家巨亏公司能把均值拉到毫无意义。
5. 排名：按指标值降序；同值同名次，下一个名次跳号；`percentile = (n - rank) / (n - 1)`，
   `n = 1` 时 `percentile = null`。
6. **样本门槛 `MinPeerSamples = 5`**：不足时不输出分位与排名，只输出样本清单 +
   `insufficient_samples` 警告。少样本分位是精确的错误，比不给更糟。

行业规模与集中度（只对 `fy` 计算）：

- 规模：`sum(IS.REV.OPERATING)`、`sum(IS.PROFIT.NET)`、`sum(BS.ASSET.TOTAL)`
  （科目原值，不是指标；单位统一为元）。
- 集中度：`CR4 = 前 4 名营收 / 行业营收`、`HHI = Σ(份额²)`，样本 < 5 时不计算。
- 行业趋势：逐年 `median` 而非 `sum`（成员变化会让 sum 的同比失真），
  成员数变化写入 `membersByPeriod`。

### 5.5 口径与不可算

- 口径固定 `consolidated`，接口允许 `scope=parent` 但不默认（母公司报表不可与同业合并比较）。
- 指标算不出来就保留 `status/reason/missing`，**不做任何补数**；同业分位只统计
  `status=ok` 的样本，并把覆盖数写进 `participants`。
- 单位：`ReportSnapshot` 已统一到元；产物里的比率是小数，展示时按指标 `Scale` 处理，
  换算只在 DTO 层做一次（与现有 `indicator` 一致）。

## 6. 用例与编排

| 用例 | 文件 | 同步/异步 | 说明 |
| --- | --- | --- | --- |
| 登记/更新标的 | `application/investor/upsert_stock.go` | 同步 | 校验行业存在、代码可归一化 |
| 标的列表 | `list_stocks.go` | 同步 | 支持行业、关键词、是否有报告 |
| 删除标的 | `delete_stock.go` | 同步 | 只删登记 |
| 行业字典 | `list_industries.go` | 同步 | 含各行业标的数 |
| 个股概览 | `stock_overview.go` | 同步 | 只算数值，不调模型；页面首屏 |
| 提交分析 | `submit_analysis.go` | 同步入队 | 校验样本、算 fingerprint、查复用 |
| 执行分析 | `run_analysis.go` | 异步 worker | collect → 纯函数 → 落库 → 解读 |
| 产物查询/列表 | `get_analysis.go` / `list_analyses.go` | 同步 | 历史版本 |

**为什么概览同步、分析异步**：概览只加载该股票的几份快照，毫秒级，且必须实时；
完整分析要扫描整个行业的报告并调用 LLM，必须入队，否则接口会超时。
两者共用 `collect.go`，避免「页面上看到的 ROE」和「分析里用的 ROE」算两遍。

worker 复用现有模式（`interfaces/job/investor_worker.go`，轮询 `status=running` 的租约
任务或直接复用 `analysis` 的 claim 语义）。进度推送**不复用** `eventhub.Event`（字段全是
`reportId/jobId`），本轮用 2s 轮询 `GET /analyses/:id` 即可；真需要 SSE 时再抽通用事件。

## 7. LLM 解读层

端口定义在 `domain/investor/service/narrative.go`：

```go
type NarrativeInput struct {
    Kind    Kind
    Subject SubjectBrief // 名称、行业、区间
    Series  []Point      // 数值序列
    Peer    *PeerSummary // 分位与排名（可为空）
    Signals []Signal     // 风险信号
    Sources []SourceRef  // 报告 + revision
}
type NarrativeGenerator interface {
    Generate(ctx context.Context, in NarrativeInput) (text, modelConfigID, promptVersion string, err error)
}
```

实现放 `infrastructure/narrative/generator.go`，依赖 `llm.ClientFactory` + 当前生效的
chat 模型配置（`modelconfig` 的 usage=chat），**不依赖 Agent 配置**：

- 为什么不走 `AgentExecutor`：Agent 带工具与 ReAct 循环，会引入「模型自己去查数」的路径，
  与「数字只能来自 payload」冲突；这里只需要一次确定性补全。
- prompt 明确：只能引用输入中的数字，不得计算、不得补充外部事实、不得给评级；
  输出固定四段（经营质量 / 成长与盈利 / 同业位置 / 风险提示），空段落写「数据不足」。
- 模型未配置或调用失败：`narrativeErr` 记原因，产物照常 `succeeded`。
- 记录 `modelConfigID` 与 `promptVersion`，便于复现「这段解读是哪版提示词写的」。

## 8. HTTP API

沿用 `{data}/{error}` 封装与现有大小写约定（查询 PascalCase、动作 camelCase）。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/investor/stocks` | 标的列表（`industry`、`keyword`、`hasReport`、分页） |
| `POST` | `/api/investor/stocks` | 登记 `{stockCode, companyName, industryCode?, tags?}`，已存在则更新 |
| `PUT` | `/api/investor/stocks/:code` | 改行业/名称/标签 |
| `DELETE` | `/api/investor/stocks/:code` | 删除登记（不删报告） |
| `GET` | `/api/investor/stocks/:code/overview` | 同步概览：期间序列 + 最新指标 + 来源报告 |
| `GET` | `/api/investor/stocks/unassigned` | 有报告但未归类的公司清单（引导归类） |
| `GET` | `/api/investor/industries` | 行业字典树 + 标的数 |
| `GET` | `/api/investor/industries/:code/overview` | 同步行业概览：成分、覆盖率、最新横截面 |
| `POST` | `/api/investor/analyses` | `{kind, subject, from?, to?, scope?, includeNarrative}` → `202 {analysisId}` |
| `GET` | `/api/investor/analyses` | 产物列表（`kind`、`subject`） |
| `GET` | `/api/investor/analyses/:id` | 状态 + payload + narrative |
| `GET` | `/api/investor/analyses/:id/export.xlsx` | 导出（复用 `export` 上下文的 workbook） |

个股概览响应必须包含 `Sources`（`reportId`、`revision`、`period`、`parsedAt`）与
`Excluded`（被排除的报告及原因），否则结论无法复核。

## 9. 前端

- `views/investor/StockListView.vue`：标的表（复用 `DataTable.vue`），行业筛选、
  未归类提示条、批量归类；
- `views/investor/StockAnalysisView.vue`：指标趋势（折线/柱状）、风险信号卡片、
  同业分位条、来源报告列表、「生成解读」按钮与轮询；
- `views/investor/IndustryAnalysisView.vue`：行业选择、成分股排名表、分布箱线、
  行业趋势、样本不足横幅；
- 路由加在 `frontend/src/router/index.ts`（`/investor/stocks`、`/investor/stocks/:code`、
  `/investor/industries`），侧边栏入口「投资者分析」；
- 数字格式复用 `utils/number.ts`，空值展示复用现有「为什么算不出来」的交互。

## 10. 里程碑

### M1 标的与行业底座

落点：`domain/ddd/stockcode.go`、`report_reports.stock_key`、`report.Repository.ListByStock`、
`domain/investor/stock.go`、`persistence/investor/*`、`migrate.go`、行业种子、
providers 装配、标的 CRUD 接口。

验收：

1. 同一用户上传 2023/2024 两份同代码报告 → 标的列表显示 2 份报告，行业筛选命中；
2. 另一用户看不到该标的与报告；
3. `600519` / `600519.SH` / `sh600519` 归一化为同一代码，重复登记不新建；
4. 无报告公司也能登记，删除登记后报告仍在。

状态：**已完成（2026-11-07）**

实际落点：

- `domain/ddd/stockcode.go`（值对象 + 单测）：`ParseStockCode` 认 6 位数字、
  `600519.SH` / `XSHG` / `sh600519` 三种写法，显式后缀与号段冲突直接报错，不猜。
- `report_reports.stock_key` + `idx_report_reports_user_stock`：归一化在写入时完成，
  解析失败留空——标的聚合按这一列精确匹配，不用 `ILIKE`，避免 600519 命中名称里含这串数字的报告。
- `domain/report.StockRepository`（独立端口，不挂在 `Repository` 上）+ `persistence/report/stock_repository.go`。
- `domain/investor/{stock,industry,repository}.go`、`persistence/investor/{model,repository,industry_repository,seed}.go`
  与内置 31 条申万一级种子（`go:embed industries.yaml`，启动时按 `code` 幂等 upsert，不删除用户自建节点）。
- `application/investor/` 六个用例 + `interfaces/http/investor_handler.go` 六条路由 + providers 装配。
- `internal/application/investor/acceptance_db_test.go`：把上面四条验收写成可重复执行的
  `TestM1Acceptance`，由 `INVESTOR_TEST_DSN` 门控。

实现中偏离原设计的两个决定：

1. **`industry_code` 用 `NULL` 表示未归类**，不用空串。行业表是真实外键父表，空串找不到父行，
   整行写入会被 23503 拒绝；`List` 用 `IS NULL` 过滤，`CountByIndustry` 用 `IS NOT NULL`。
2. **未归类清单复用 `report.StockRepository.ListStocks()`**，不再单独维护 `CountByStocks`：
   同一句聚合查询同时给出报告数与最近报告期，列表页因此能显示「最近报告期」，
   也就不用为翻页再发 N 次查询。

验收（`INVESTOR_TEST_DSN=... go test ./internal/application/investor -run TestM1Acceptance -v`）：
四条全部通过；另在 HTTP 层实测——`POST /api/investor/stocks` 首次 201、重复登记 200
（`created:false`）、无报告公司可登记、`DELETE` 后报告仍在、跨用户 404、行业代码写错 400。

### M2 个股数值分析（同步）

落点：`indicator.EvaluateSnapshot` 抽取 + 等价性测试、`application/investor/collect.go`、
`stock_overview.go`、`GET /stocks/:code/overview`。

验收：

1. 三年报告 → 三个 `fy` 点，顺序与年份正确；
2. 同年年报 + 季报并存 → 取年报，季报进 `Excluded`；
3. 同一期间两份报告 → 取 `parsedAt` 更晚者，旧者标 `restated`；
4. 勾稽失败的报告不参与趋势，出现在 `Excluded`；
5. 缺科目时指标保留 `reason`，不出现 0 或推测值。

状态：**已完成（2026-11-07）**

实际落点：

- `domain/indicator/evaluate_snapshot.go`：`EvaluateSnapshot` 是从应用层抽出来的纯函数，
  只保留三件不可复制的事——报表遍历顺序（先到先得）、矩阵取值（`PeriodAt(0)` / `PeriodAt(1)`）、
  覆盖率口径（只数 `must`）。`application/indicator/compute.go` 退化成薄壳，只补
  `ReportID`/`Scope` 这类调用上下文与指标裁剪。
- `application/indicator/equivalence_test.go`：把抽取前的 `compute` 逐行冻结成测试内 oracle
  （`legacy*` 自带矩阵类型，不引用新实现任何符号），8 组夹具同时跑新旧两条路径、比对序列化后的
  JSON；另有三条语义专测（口径隔离、跨表先到先得、覆盖率只数 must）。
- `domain/investor/series.go`：序列产物类型。刻意不复用 `indicator.Result`——指标定义会演进，
  已生成的产物要能原样读回。
- `application/investor/collect.go`：`SeriesCollector` 是模块唯一取数入口（概览与 M3 产物共用）。
- `domain/investor/analysis.go`：§5.3 的派生结论，纯函数，输出 `{code, level, message, evidence[]}`。
- `application/investor/stock_overview.go` + `GET /api/investor/stocks/:code/overview`：
  同步返回序列点、被排除报告、警告与结论。

实现中偏离原设计的五个决定：

1. **对比列只补区间内的洞**（对 §5.2 第 3 步的收紧）。区间由**主点**决定：用户传了 2022/2023/2024
   三年报告，序列就该是三年，把 2022 年报的 2021 对比列算进来等于凭空多出一年没上传过的数据。
   例外是「只有一年主点」——此时区间退化成一点，不给对比列开口子，只传一份年报的用户永远拿不到
   第二个点。两侧分别由 `TestCollectThreeAnnualReports`（3 点）与
   `TestCollectUsesComparativeColumn`（单份报告 2 点）钉住。
2. **主点没有任何已映射数值 → 整份排除**（新增 `ExcludeEmptyPeriod`）。否则趋势线上会出现一个
   「有期间、没有数」的点，看起来像公司没报表，其实是解析没出数。
3. **期间锚点优先取流量表**（利润表 → 现金流量表 → 资产负债表）。资产负债表只有 `instant`，
   2024 年报与 2024 三季报的资产负债表长得一样；只有流量表的 `duration` 能区分两者。
4. **金额按 `(年份, 粒度)` 匹配，不按期间 ID**：`fy(2024)` 与 `instant(2024-12-31)` 是两条
   `dim_period` 记录，用单一 ID 取数会让资产负债表的金额全部漏掉。
5. **结论放进概览同步返回**（§5.3），不等 M3：它们只依赖序列、不需要模型。为此给 `Point` 加了
   `Coverage`，让「必填科目覆盖率不足」这条风险信号有数据可用。

双跑测试抓到的一个真实偏差：`filterCodes` 原先用 `make(..., 0, n)`，一个指标都不命中时序列化成
`[]`，而抽取前的实现（先过滤后求值）返回 `null`。改成 nil 起始切片后恢复逐字节一致——这类偏差
`go build` 与既有的 `compute_test.go` 都发现不了，正是双跑门禁存在的理由。

验收（`go test ./internal/application/investor -v`、`go test ./internal/domain/investor -v`、
`go test ./internal/application/indicator -run TestEvaluateSnapshot -v`）：
五条序列验收（`collect_test.go` 共 8 条）、18 条结论用例（`analysis_test.go`）、
2 条概览用例（`stock_overview_test.go`）与 8 组双跑夹具全部通过；`TestProvidersResolve`
确认新增的 `SeriesCollector` 与 `StockOverviewUseCase` 依赖都能解析。

### M3 分析产物与解读（异步）

落点：`domain/investor/run.go`、`repository.go`、`submit_analysis.go`、`run_analysis.go`、
`interfaces/job/investor_worker.go`、`infrastructure/narrative/generator.go`、产物接口。

验收：

1. 相同 fingerprint 重复提交返回已有 `succeeded` 产物，不新建 revision；
2. 报告重解析后 fingerprint 变化 → 新建 revision，旧产物可查；
3. 未配置模型 → 产物 `succeeded` 且 `narrativeErr` 非空；
4. 解读文本中出现的每个数字都能在 payload 中找到（抽样人工核对 10 条）。

状态：**已完成（2026-11-07）**

实际落点：

- `domain/investor/run.go`：`AnalysisRun` 聚合 + `AnalysisRepository` 端口。`queued → running →
  succeeded | failed`，`MarkRunning` 只在 queued 生效；`RehydrateAnalysisRun` 不纠正 revision
  （库里读出的 0 是坏数据，要原样暴露）。
- `domain/investor/payload.go`：`Payload` 与 `Fingerprint()`（sha256 of 确定性 JSON）。
  `NewStockPayload` 把 `Analyze(series)` 的结论一起固化，年份区间由点集推导而不是由调用方传入。
- `domain/investor/service/narrative.go`：`NarrativeGenerator` 端口，`Narrative` 带
  `ModelConfigID` / `PromptVersion`——日志里查不到几个月后翻出来的产物。
- `persistence/investor/{model,analysis_repository}.go` + `migrate.go`：`investor_analysis_runs`，
  `(user_id, kind, subject_key, revision)` 唯一；`Update` 的列白名单只含状态与解读字段，
  payload / fingerprint / revision 写库后不可变；`ClaimNextQueued` 用 `FOR UPDATE SKIP LOCKED`。
- `infrastructure/narrative/generator.go`：单次确定性补全（`Temperature=0.2`），固定四节
  （经营质量 / 成长与盈利 / 同业位置 / 风险提示）+ 七条硬规则；`promptVersion = "narrative-v1"`。
  刻意不走 `AgentExecutor`：带工具与 ReAct 循环的模型会自己去取数，payload 就不再是唯一数字来源。
- `application/investor/{submit,run,get,list}_analysis*.go`；
  `interfaces/job/investor_worker.go`（2s 轮询、`ddd.WithOwner`）；三条路由
  `POST|GET /api/investor/analyses`、`GET /api/investor/analyses/:id`；
  `cmd/api/providers.go` 装配 + `INVESTOR_WORKERS`（默认 2）。
- DTO 复用：`pointDTO` / `excludedDTO` / `conclusionDTO` 同时供概览与产物查询使用，
  「概览的 ROE」与「产物的 ROE」不可能有两种字段名。

实现中偏离原设计的四个决定：

1. **数值在提交时算完，worker 只补解读。** 复用判定的前提是内容指纹，而指纹只有算完 payload
   才知道；把数值推迟到 worker 会让每次提交都先建一个版本再说，与验收第 1 条冲突。
   代价是提交请求要扫一遍本地报告快照，与模型调用不在一个量级。
2. **指纹覆盖结论，不只覆盖数字。** 否则「同一份数字配两份不同结论」会落在复用判定之外。
   代价是改 `analysis.go` 的阈值会让所有产物重算——这正是希望的行为（口径变了就该新版本）。
3. **`includeNarrative` 是提交时的意图，落库后不变。** 不这样做的话，一个在模型配好之后才被
   worker 取到的旧产物会突然多出一段解读，同一 revision 的内容就取决于执行时机。
   DB 默认值必须是 `false`：GORM 在 `Create` 时省略零值 bool，默认值写 `true` 会让用户
   明确关掉的解读被存成开启。
4. **`from` / `to` 入参不做（§8 原表有）。** 期间区间由主点决定（M2 偏离 1），
   再接受一个用户指定的窗口就会出现「要求 2020-2024、产物里只有三年」的第二种真相；
   实际覆盖范围由 payload 的 `FromYear` / `ToYear` 唯一记录。

验收（`go test ./internal/domain/investor ./internal/application/investor ./internal/infrastructure/narrative`、
`INVESTOR_TEST_DSN=... go test ./internal/infrastructure/persistence/investor`）：

1. 复用：`TestSubmitAnalysisReusesSucceededArtifact`——同指纹第二次提交返回同一 id / revision，
   库里仍只有一行。
2. 新版本：`TestSubmitAnalysisNewRevisionWhenNumbersChange`——收入 2000 → 2100 指纹变化，
   revision 2，旧版本按 id 仍可读；`TestSubmitAnalysisRetriesRevisionConflict` 覆盖并发撞号重试。
3. 未配模型：`TestRunAnalysisNarrativeFailureStillSucceeded`——状态 `succeeded`、`narrativeErr`
   非空、payload 完整。
4. 「每个数字都能在 payload 找到」：可自动化的一半由 `TestRenderUserPromptCoversPayload`
   （提示词含全部点/指标/金额，缺失指标写 `无法计算（原因：…）`）与
   `TestSystemPromptPinsSectionsAndNoArithmetic`（禁止运算与外部事实）覆盖；
   真实模型的抽样核对需要先在「模型配置」激活对话模型，当前环境未配置，留给页面联调时完成。

另：`TestAnalysisRepository` 六条在本地 pgvector 容器上实跑通过（唯一索引 → `ErrRevisionConflict`、
payload 往返、`Update` 不改 payload、只有 succeeded 参与复用、claim 只取一次、列表默认只回最新版）。

### M4 行业分析

落点：`domain/investor/analysis.go` 的横截面函数、`industry_overview.go`、
行业分析产物分支。

验收：

1. 样本 ≥ 5 → 输出 median/P25/P75/排名/percentile；
2. 样本 < 5 → 无分位字段，`warnings` 含 `insufficient_samples`；
3. 同值并列名次正确（3,3,5 而非 3,3,4）；
4. 排除不健康报告后 `sampleSize` 与 `excluded` 之和等于登记数；
5. CR4/HHI 只对 `fy` 且成员 ≥ 5 计算。

状态：**已完成（2026-11-07）**

实际落点：

- `domain/investor/cross_section.go`：横截面的全部纯函数。`MinPeerSamples = 5`；
  `SelectCrossSectionPeriod`（各标的最新 `fy` 取众数，并列取较晚）；`BuildCrossSection`
  （同期间对齐 → 标的级排除 → 逐指标分布 → 规模/集中度 → 年度趋势）；
  `CrossSection.Registered() = SampleSize + len(Excluded)`。
- `domain/investor/payload.go`：`Payload.CrossSection *CrossSection`（指针区分「不是行业」与
  「行业但没样本」）、`NewIndustryPayload`、按 kind 判定的 `IsEmpty`（行业看 `SampleSize`，
  不能再看 `len(Points)`）；`run.go` 的 `Payload()` 对横截面做深拷贝，产物读出来不能被调用方改。
- `domain/investor/repository.go` + `persistence/investor/repository.go`：
  `StockQuery.IndustryCodes`（非空时优先于 `IndustryCode`，走 `IN ?`），
  一次查出「本行业 + 全部子行业」。
- `application/investor/industry.go`：`IndustryCollector`——行业分析的唯一取数入口，
  个股部分仍由 `SeriesCollector` 提供，行业层没有第二套算法。
- `application/investor/industry_overview.go`：同步概览用例 + 与个股共用的 DTO 家族
  （`CrossSectionDTO` / `DistributionDTO` / `PeerRankDTO` / `IndustryScaleDTO` /
  `ConcentrationDTO` / `IndustryTrendPointDTO`）。
- `application/investor/submit_analysis.go`：行业分支（`industryPayload`），
  与个股共用 `persist` 的指纹→复用→撞号重试；`SubmitAnalysisCommand.Period` 仅行业生效。
- `interfaces/http/investor_handler.go` + `router.go`：`GET /api/investor/industries/:code/overview`；
  `POST /api/investor/analyses` 接受 `kind=industry` 与 `period`；`cmd/api/providers.go` 装配。
- `infrastructure/narrative/generator.go`：`industrySystemPrompt` + `renderIndustryPrompt`，
  版本号 `narrative-v2-industry`（个股仍是 `narrative-v1`），用 `promptFor(kind)` 成对返回
  提示词与版本号。

实现中定下的八个决定：

1. **横截面期间按 `Label` 精确匹配，不按年份。** `fy(2024)` 与 `instant(2024-12-31)` 是两条
   不同的 `dim_period` 记录；按年份对齐会把资产负债表当成利润表比。默认期间取各标的最新 `fy`
   的众数（并列取较晚），请求可用 `period` 覆盖。
2. **排除是标的级，不是报告级。** 验收要求 `sampleSize + excluded == 登记数`，报告级排除会让
   一只标的多条原因重复计数；一条标的有多条原因时按 `exclusionPriority` 取最严重的一条
   （unhealthy → currency → not_parsed → … → superseded）。
3. **指标缺失不排除标的。** 缺 ROE 的标的退出 ROE 的分布与排名，但仍参与毛利率等其它指标，
   `Participants` 记录该指标的参与家数。
4. **规模也只对 `fy` 计算**（§5.4「只对 fy 计算」的标题覆盖规模与集中度），但规模没有样本
   门槛——求和不需要对手；只有 CR4/HHI 要求成员 ≥ 5 且营收为正。
5. **HHI 用 0..1，不乘 10000。** 与「份额平方和」的定义一致，前端要显示万分制自己乘。
6. **同值并列用竞赛排名**（3,3,5），`percentile = (n-rank)/(n-1)`，`n=1` 时为 `null`。
   分位用线性插值，`n=1` 时等于该值，与中位数口径一致。
7. **行业代码不走 `ParseStockCode`。** `801010` 不是合法股票代码，行业分支只 trim + 判空，
   再用行业字典的 `Find` 判定存在性，未知代码返回 `ErrIndustryNotFound`（404）。
8. **行业产物必须用独立提示词。** 硬套个股的四节会让模型去找不存在的「期间序列」，
   整篇写成「数据不足」；行业版固定「行业规模与集中度 / 盈利与质量分布 / 同业位置 / 风险提示」。

验收（`go test ./internal/domain/investor ./internal/application/investor ./internal/infrastructure/narrative`、
`INVESTOR_TEST_DSN=... go test ./internal/infrastructure/persistence/investor`）：

1. 样本 ≥ 5：`TestBuildCrossSectionQuantilesAndRanking`（领域）、
   `TestIndustryOverviewWithEnoughSamples`（应用，真实快照 → 毛利率 50/45/40/35/30，
   中位数 40、P25 35、P75 45、排名与百分位 1.00/0.00）。
2. 样本 < 5：`TestBuildCrossSectionInsufficientSamples`、
   `TestIndustryOverviewInsufficientSamples`（`Distribution` / `Ranking` 全为 nil，
   `warnings` 含 `insufficient_samples`）。
3. 并列名次：`TestRankingCompetitionTies` 断言 3,3,5。
4. 计数守恒：`TestCrossSectionAccounting`、`TestIndustryOverviewInsufficientSamples`
   （`sampleSize + excluded == candidates`，且 `no_report` / `missing_period` 各自对得上）。
5. CR4/HHI：`TestConcentrationOnlyForFiscalYearWithEnoughMembers`、
   `TestConcentrationSkippedForInterimAndSmallSamples`、`TestConcentrationIgnoresNonPositiveRevenue`。

另：`TestStockRepositoryListByIndustryCodes` / `…IndustryCodesOverrideSingleCode` /
`…UnclassifiedIsNull` 在本地 pgvector 容器上实跑通过（`IN ?` 展开、`NULL` 与空串的区别）；
行业解读的可自动化一半由 `TestRenderIndustryPromptCoversCrossSection`（分位/排名/规模/集中度/
趋势全部出现在提示词里）、`TestRenderIndustryPromptMarksMissingQuantiles` 与
`TestIndustrySystemPromptPinsSections` 覆盖。

### M5 前端与导出

落点：三个 view、路由、侧边栏、`export` 适配器、xlsx 下载。

验收：三个页面在无数据、单期数据、样本不足、模型未配置四种状态下都有明确空态；
导出文件与页面数字一致（逐单元格断言）。

状态：**前端三个页面已完成（2026-11-07）；导出切片未开始**

实际落点：

- `frontend/src/types/index.ts`：投资者分析的 DTO 家族。查询类 PascalCase、动作类 camelCase
  与后端一致；`Distribution` / `Percentile` / `CrossSection` 的 `| null` 照抄后端语义，
  页面据此决定「画箱线」还是「说明样本不足」，而不是拿 0 兜底。
- `frontend/src/api/investor.ts`：12 个接口一一镜像 `investor_handler.go` 的路由，
  返回类型直接指向 `types`，没有第二套 DTO。
- `frontend/src/utils/investor.ts`：全模块唯一的展示口径入口。**指标值已经按
  `Definition.Scale` 缩放**（`indicatordomain.Result.Value` 出来就是百分数/元），
  这里只贴单位、取小数位，绝不再乘一次；排除原因、警告码、结论级别到中文的映射也集中在
  这里，页面里不出现裸码值。
- `frontend/src/components/investor/TrendChart.vue`：不引图表库的 SVG 折线（bundle 未变）。
  点按**原始下标**定位，某期没有值时断线而不是插值——插值会凭空造出一条不存在的趋势；
  `min == max` 时留 10% 边距，否则一条直线会贴在边框上。
- `frontend/src/components/investor/NarrativePanel.vue`：个股与行业共用的「生成解读 + 轮询」。
  2s × 150 次（约 5 分钟）后停止自动刷新并提示手动刷新，任务卡住时页面不会无限请求；
  提交命中 `reused && succeeded` 直接取详情，不空等一个轮询周期；`failed`（数值阶段失败）
  与 `NarrativeErr`（解读没写出来但 payload 完好）分开提示，后者不能让人以为分析白做了。
- `views/investor/StockListView.vue`：行业筛选、未归类提示条（`/stocks/unassigned` 驱动）、
  批量归类（逐个 `PUT` + `allSettled`，部分失败如实报数）、登记/编辑共用表单
  （编辑时代码只读：改代码等于换一只股票）。
- `views/investor/StockAnalysisView.vue`：结论卡片（`info/warn/risk` 三色，证据按
  `indicator/account/report` 解码后拼成可读句子）、指标趋势、指标明细（缺失格显示后端给的
  `Reason` 而不是 0）、同业分位（复用行业横截面接口，只挑本公司上榜的指标）、
  来源报告 + 未纳入序列的报告（原因中文化，不允许静默丢弃）。
- `views/investor/IndustryAnalysisView.vue`：行业规模、集中度（CR4 按百分数、HHI 保留四位
  小数且不乘 10000）、成分股排名 + 纯 CSS 箱线、指标分布表、行业趋势（各期成员数写进提示，
  样本变化会影响中位数的可比性）、未进入横截面的标的。
- `router/index.ts` / `layouts/MainLayout.vue` / `components/AppBreadcrumb.vue`：
  三条路由、侧边栏「投资者分析」、详情页两级面包屑。侧边栏只有一个人口，行业分析从标的列表
  页右上角进入；`menuKeyOf()` 把 `/investor/stocks/:code` 归到父级菜单，否则进个股页
  侧边栏就不高亮了。

四个空态（每页都有可读文案 + 下一步，不是空白表格）：

1. **无数据**：自定义 `#empty` 槽说明「为什么空」并给按钮（登记标的 / 去列表归类）；
   个股页区分「一份报告都没有」与「母公司口径下没有报告」——后者通常是报表只披露了合并口径。
2. **单期数据**：`points.length === 1` / `Trend.length < 2` 的横幅说明「趋势至少要两期」，
   但这一期的数字照常展示，不因为画不出线就整页空着。
3. **样本不足**：`warnings` 里的 `insufficient_samples` 原样展示；`Participants < 5` 时排名卡
   写明「不计算分位数」；`Distribution === null` 时给出替代说明，而不是画一条假的箱线。
4. **模型未配置**：`NarrativePanel` 检测 `Usage=chat && Active`，缺失时提示「数值不受影响，
   需要文字解读请先激活模型」并给 `/model-configs` 链接，禁用按钮同时用 tooltip 说明原因。

未完成（本轮明确不做）：

- `GET /api/investor/analyses/:id/export.xlsx` **尚不存在**（`grep -rn 'export.xlsx' internal/`
  为空），`export` 适配器与前端下载按钮都没做，§8 该行仍是待实现，M5 的「导出文件与页面
  数字逐单元格一致」验收因此未执行。
- 三个页面只过了 `vue-tsc --noEmit` 与 `vite build`，没有浏览器内交互验证（前端无 E2E 框架）。
  上线前建议手工走一遍「登记标的 → 个股概览 → 生成解读 → 行业横截面」。

## 11. 风险与对策

| 风险 | 对策 |
| --- | --- |
| **行业样本太小**，分位无意义 | `MinPeerSamples=5` 硬门槛 + 页面横幅；跨用户样本列为决策点，不在本轮偷偷放开隔离 |
| **期间不可比**（年报 vs 季报、追溯重述） | 去重键 `(year,duration,quarter)`、年报优先、`restated` 标记，全部写进 `warnings` |
| **同一公司被拆成两只股票** | `StockCode` 强归一化 + 解析失败直接报错，不做模糊匹配 |
| **指标算不出来被当成 0** | 沿用 `status/reason/missing`；分位只统计 `ok`，输出 `participants` |
| **LLM 编数** | 提示词禁止计算与外部事实；payload 与 narrative 分离存储；人工抽查纳入验收 |
| **扫描全行业导致接口慢** | 分析走 worker，轮询取结果；概览限定单标的；命中 fingerprint 直接复用 |
| **重构建坏现有指标** | 先做 `EvaluateSnapshot` 抽取 + 新旧双跑等价性测试，再接入 investor |
| **产物无限增长** | 每标的保留全部 revision（体量可控），列表默认只返回最近 10 版 |

## 12. 已确认的决策点（2026-11-07）

1. **行业样本来源**：本轮只基于「当前用户已上传的报告」，UI 需明示这一点。
   真正的行业分析需要「共享研究库」（报告带 `visibility=shared`），会改变数据隔离与权限模型，
   单独立项。
   → 已确认；M1 的未归类清单就是这个约束的补救：用户能看到「有报告但还没登记」的公司。
2. **行业分类标准**：内置申万一级 31 个 + `standard` 字段预留切换；
   自定义行业允许用户新增 `standard=custom` 的节点。
   → 已确认并已落地：种子只 upsert 不删除，正是为了不与用户自建节点冲突。
3. **是否需要估值指标**：PE/PB/股息率需要行情与股本数据，现有库只有 `META.SHARES`，
   无法算市值。明确排除，避免半成品估值。
   → 已确认；M2 的指标集不含任何估值指标。
4. **产物保留策略**：**永久保留，revision 只增**（与 `ParseRun` 同一策略），
   不做 TTL、不做级联删除；列表接口默认只返回最近 10 版，`?all=true` 才给全量历史。
   → 已确认并落地（2026-11-07，M3）。

   为什么「永久保留」在这里不是偷懒：

   - **增长由数据变化驱动，不由点击驱动。** `fingerprint` 是产物数值内容的哈希，
     同一输入重复提交直接复用已有行，一行都不新增。真正产生新 revision 的是
     「报告被重新解析」与「人工校对改了数」，规模与 `report_parse_runs` 同量级。
   - **单条产物很小。** 序列点 + 结论的 JSON 在几十 KB；100 只标的、每只重解析 20 次
     也就几十 MB，和 pgvector 知识库不在一个数量级。
   - **清理成本远低于误删成本。** 产物是审计痕迹：用户回头核对「三个月前那份分析为什么
     说现金流有问题」时，靠的就是旧 revision。为了省几十 MB 去删它并不划算。

   同时留下三个让「将来真要清理」变得便宜的约束：

   1. `payload` / `fingerprint` / `revision` 创建后**不可变**，只有状态与解读字段会更新。
      没有任何外键指向 analysis revision，所以清理旧版本不会让引用悬空。
   2. `(user_id, kind, subject, revision)` 唯一索引：版本号连续且不可能被并发插队。
   3. 列表默认按 `(kind, subject)` 只取最近 10 版。库里留多少版，页面都不会变慢。

   配套约定：删除标的登记**不删产物**（与「删除登记不删报告」一致）；
   M3 不提供产物删除接口。将来若体量成问题，清理单元是
   `(owner, kind, subject)` 下的「除最新 N 版之外」，不需要迁移数据。

## 13. 执行顺序

```text
M1 底座 ──► M2 个股数值 ──► M3 产物与解读 ──► M4 行业横截面 ──► M5 前端/导出
                 │                                   ▲
                 └── EvaluateSnapshot 抽取是 M2 的前置，必须先双跑验证 ┘
```

M2 完成即可交付「个股指标序列」这一核心能力；M3 之后才有可分享的分析报告；
M4 依赖 M1 的行业归类质量，归类率低时应先补 UI 的未归类引导，而不是继续做统计。
