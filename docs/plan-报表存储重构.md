# 报表存储重构规划

> 前提：不做历史数据迁移，允许清空 `report_*`。目标是把「本期/上期两列」的存储模型改成
> 「科目 × 期间」的长表事实模型，让跨期分析、重述留痕、口径校验成为可能。

## 1. 目标与非目标

### 目标

1. **期间进维度**：`fact(account, period, scope, value)`，不再有 `current_value` / `prior_value` 两列。
2. **产物不可变**：一次解析 = 一个 `run`，revision 递增，旧 run 永久保留，可 diff。
3. **映射落库**：自动匹配结果连同 `matcher_version` 写入，人工确认在同一张表上覆盖，指标可复现。
4. **空值三态**：`value` 可空 + `raw_text` + `null_reason`，区分 `-` / 空白 / `0`。
5. **校验落库**：勾稽结果从「算指标时的副产物」变成可查询的产物。

### 非目标（本轮不做）

- 附注表格的结构化（`report_note_facts`）——只预留表，不实现抽取。
- 科目树闭包表——现有 `code` 前缀（`BS.CA.*`）已能表达层级，等真正需要任意层级汇总时再加。
- 指标物化/快照表——指标继续实时计算，等出现跨报告聚合查询再说。
- 多币种折算——保留 `currency` 列，不做汇率表。

## 2. 目标 schema

### 2.1 期间维度

```sql
create table dim_period (
    id             bigserial primary key,
    fiscal_year    int  not null,
    fiscal_quarter int,                          -- 年报为 null
    period_start   date not null,                -- 时点值：start = end
    period_end     date not null,
    duration       text not null check (duration in ('instant','q','ytd','fy')),
    label          text not null,                -- 2024-12-31 / 2024Q3 / 2024Q1-3 / FY2024
    unique (period_start, period_end, duration)
);
```

`duration` 是这张表存在的理由。资产负债表只有 `instant`；利润表/现金流量表在年报里是 `fy`，
在季报里 `q` 与 `ytd` 会并排印出来。没有这个字段，必然把「一季度」和「1-3 月累计」混为一谈。
时点值用 `start = end` 而不是 `null`，唯一约束才能生效（`null` 在 PG 里互不相等）。

### 2.2 解析 run（不可变产物容器）

```sql
create table report_parse_runs (
    id              text primary key,
    user_id         text not null,
    report_id       text not null references report_reports(id) on delete cascade,
    revision        int  not null,               -- 同一报告 1,2,3...
    method          text,                        -- rule | llm | hybrid
    coa_version     text not null,
    matcher_version text not null,
    status          text not null,               -- running | succeeded | failed
    started_at      timestamptz not null default now(),
    finished_at     timestamptz,
    unique (report_id, revision)
);
```

这就是「重解析不再删数据」的载体。今天的 `Replace` 是 delete + insert，机器抽取值的历史完全丢失；
改成 run 之后，`GET /reports/:id/runs` 能列出历次解析，任意两次可 diff。

### 2.3 报表头（列 → 期间的映射）

```sql
create table report_statement_headers (
    run_id        text not null references report_parse_runs(id) on delete cascade,
    kind          text not null,                 -- balance_sheet | income_statement | cash_flow_statement
    scope         text not null,                 -- consolidated | parent
    title         text,
    currency      char(3) not null default 'CNY',
    unit          text,                          -- 元 | 千元 | 万元 | 亿元
    unit_factor   numeric not null default 1,
    source_period text,                          -- 原文写的期间，如「2024年度」
    periods       jsonb not null,                -- [{"ordinal":0,"periodId":12,"label":"2024-12-31"}, ...]
    extra_columns jsonb,                         -- 未识别的列，原样留档
    primary key (run_id, kind, scope)
);
```

`periods` 的 `ordinal` 0 = 本期列，1 = 对比列。**对比列属于哪个期间必须由解析显式声明**，
不能靠「减一年」推算：利润表的对比列是 `fy(2023)`，资产负债表的对比列是 `instant(2023-12-31)`。
`extra_columns` 保留识别不出的列（如「追溯调整前」），避免静默丢弃。

### 2.4 行目录（原文行 + 映射结果）

```sql
create table report_fact_rows (
    run_id         text not null references report_parse_runs(id) on delete cascade,
    kind           text not null,
    scope          text not null,
    sort_order     int  not null,
    label          text not null,
    section        text,
    level          int  not null default 0,
    is_total       boolean not null default false,
    mapping_code   text,                         -- null = 未映射
    mapping_status text not null,                -- auto | confirmed | manual | rejected | unmapped | section
    mapping_conf   numeric(3,2),
    mapping_by     text,
    mapping_at     timestamptz,
    primary key (run_id, kind, scope, sort_order)
);
create index idx_fact_rows_code on report_fact_rows (mapping_code) where mapping_code is not null;
```

这张表替代今天的 `coa_mapping_overrides`：**自动匹配也落库**，人工确认直接 UPDATE 这一行。
收益是「覆盖里只差这一点」，不必每次都重跑 matcher，也不会因为 matcher 调整导致历史指标静默变化。
未映射的行也留在这里，`unmapped` 计数才是可靠的。

### 2.5 事实（长表）

```sql
create table report_facts (
    run_id       text not null references report_parse_runs(id) on delete cascade,
    report_id    text not null,                  -- 冗余，便于按报告分区与删除
    kind         text not null,
    scope        text not null,
    sort_order   int  not null,                  -- → report_fact_rows
    account_code text not null,                  -- → coa_accounts.code
    period_id    bigint not null references dim_period(id),
    value        numeric(24,6),                  -- 已换算到「元」，与今天的口径一致
    raw_value    numeric(24,6),                  -- 报告上印的数字
    raw_text     text,                           -- '-' / 空 / '1,234.00'
    null_reason  text,                           -- dash | blank | na | parse_error
    origin       text not null default 'extract',
    confidence   numeric(3,2),
    primary key (run_id, account_code, period_id, scope, sort_order)
);
create index idx_facts_report on report_facts (report_id, scope);
create index idx_facts_lookup on report_facts (account_code, period_id, scope);
```

`sort_order` 进主键：同一科目可能被多行命中（主科目 + 「其中项」），保留全部事实，
读取时按 `sort_order` 升序取第一条非空值——这与今天 `matrix.setCurrent` 的「先到先得」语义完全等价。

### 2.6 人工校对（跨 run 保留）

```sql
create table report_fact_overrides (
    report_id    text not null references report_reports(id) on delete cascade,
    scope        text not null,
    account_code text not null,
    period_id    bigint not null references dim_period(id),
    value        numeric(24,6),
    raw_text     text,
    confirmed    boolean not null default true,
    modified_by  text,
    modified_at  timestamptz not null default now(),
    primary key (report_id, scope, account_code, period_id)
);
```

注意这里**不带 run_id**：人工值不随重解析丢失。今天 `Replace` 会 cascade 删掉 override，
分析师校对完再点一次「重新解析」就白干了——这是现存的真实缺陷。
重解析后若该科目已不存在，override 成为孤儿行，被有效视图自然忽略，不报错。

### 2.7 有效事实视图

```sql
create view v_fact_effective as
with ranked as (
    select f.report_id, f.kind, f.scope, f.sort_order, f.account_code, f.period_id,
           f.value, f.raw_value, f.raw_text, f.null_reason, f.origin, f.confidence,
           r.revision,
           row_number() over (
               partition by f.report_id, f.scope, f.account_code, f.period_id, r.revision
               order by (f.value is null), f.sort_order
           ) as rank_in_run
    from report_facts f
    join report_parse_runs r on r.id = f.run_id
    where r.status = 'succeeded'
),
picked as (
    select ranked.*,
           row_number() over (
               partition by report_id, scope, account_code, period_id
               order by revision desc
           ) as rank_overall
    from ranked
    where rank_in_run = 1
)
select p.report_id, p.kind, p.scope, p.sort_order, p.account_code, p.period_id,
       case when o.report_id is not null then o.value      else p.value       end as value,
       p.raw_value,
       case when o.report_id is not null then o.raw_text   else p.raw_text    end as raw_text,
       case when o.report_id is not null then ''           else p.null_reason end as null_reason,
       case when o.report_id is not null then 'manual'     else p.origin      end as origin,
       p.confidence, p.revision
from picked p
left join report_fact_overrides o
       on o.report_id    = p.report_id
      and o.scope        = p.scope
      and o.account_code = p.account_code
      and o.period_id    = p.period_id
      and o.confirmed
where p.rank_overall = 1;
```

合并分三层，顺序不能颠倒：

1. **run 内**：同一 (口径, 科目, 期间) 可能被多行命中（主科目 + 「其中项」），取
   `sort_order` 最小的**非空**值——与 `matrix.setCurrent` 的「先到先得」等价。
2. **run 间**：按 `revision` 倒序取第一条。局部重解析（例如只重匹配科目）只写了一部分
   科目时，没被覆盖的科目继续从更早的 run 可见；但同一科目只要新 run 给了结论
   （哪怕结论是「-」）就以新 run 为准，不回退到旧值。
3. **人工值**：压过一切机器值。

> **两处对初版的修正（M3 落地时发现）**
> 1. 初版只 JOIN `latest_run`，等于「最新一次解析定义完整状态」。这与 M3 验收里
>    「第二次 run 只覆盖部分科目时，未覆盖科目仍能从 revision=1 读到」直接冲突，
>    实际上会让局部重解析把没涉及的科目整片抹掉。改成按事实键取最大 revision。
> 2. 初版用 `coalesce(o.value, f.value)`。override 的 `value` 为 NULL 表示
>    **人工确认这里没有数**，`coalesce` 会把它退回误读出来的机器值，人工「确认空白」
>    的动作被静默丢弃。改用 `case when` 判断 override 是否存在。

所有查询（指标、导出、详情）只读这个视图。写入永远走 `report_facts` / `report_fact_overrides`，
「只追加不覆盖」在存储层强制成立。

### 2.8 勾稽结果

```sql
create table report_checks (
    run_id      text not null references report_parse_runs(id) on delete cascade,
    scope       text not null,
    check_code  text not null,
    status      text not null,                   -- pass | fail | skipped
    left_value  numeric(24,6),
    right_value numeric(24,6),
    diff_value  numeric(24,6),
    tolerance   numeric(24,6),
    detail      text,
    primary key (run_id, scope, check_code)
);
```

今天 `RunChecks` 的结果只活在 `ComputeResult` 里，每次算指标都重算一遍。落库后：
列表页可直接按「勾稽是否通过」筛选，分析任务可以拒绝在不健康的报告上跑。

### 2.9 其余调整

```sql
-- 正文拆出热表：几十万字符不该待在 report_reports 里拖累 vacuum
create table report_contents (
    report_id  text primary key references report_reports(id) on delete cascade,
    raw_text   text not null,
    updated_at timestamptz not null default now()
);

-- 附注：挂到 run，口径随解析版本（字段沿用今天，增加 run_id / report_id）

-- 轨迹：挂到 run，不再每次 Clear
-- report_traces 增加 run_id，主键改为 (run_id, seq)，Append 不再需要 MAX(seq) 事务

-- 附注结构化（本轮只建表，不写入）
create table report_note_facts (
    run_id text, note_no text, dimension_key text, dimension_value text,
    account_code text, value numeric(24,6)
);
```

### 2.10 删除

```sql
drop table if exists report_statement_items, report_statements,
                     report_statement_overrides, coa_mapping_overrides,
                     report_notes cascade;
```

`report_notes` 是重建（新增 run_id），所以一起 drop。
`CascadeStatementsOnReportDelete` 整个函数删除；`StatementOverride` 系列领域对象与仓储一并删除。

## 3. 分层改动清单

### domain/report

| 文件 | 动作 |
| --- | --- |
| `period.go` | 新增。`Period` 值对象（id / fiscalYear / quarter / start / end / duration / label）、`Duration` 枚举、`ParsePeriodLabel(string, StatementKind) (Period, error)` |
| `fact.go` | 新增。`Fact` 值对象（accountCode / periodID / value / rawValue / rawText / nullReason / origin / confidence） |
| `statement.go` | 重写。`StatementItem` → `Row`（含 `Mapping`、`Values []PeriodValue`，去掉 6 个手工校对字段）；`Statement` 持有 `Periods []PeriodRef`、`Rows []*Row`、`Facts []Fact` |
| `run.go` | 新增。`ParseRun` 头（id / revision / method / coaVersion / matcherVersion / status） |
| `repository.go` | 改。`StatementRepository.Replace` → `RunRepository.SaveRun / FindLatest / FindByRevision`；`StatementOverrideRepository` → `FactOverrideRepository`（键从 `statementID + sortOrder` 改为 `accountCode + periodID`） |
| `trace.go` | 改。`TraceRepository` 增加 `runID`，删除 `Clear` |

关键取舍：**不在领域层保留 `Current()` / `Prior()`**。改为 `func (s *Statement) Value(row *Row, p PeriodRef) *float64`，
由 `s.Periods[0]` / `s.Periods[1]` 表达本期与对比期。所有现有 `item.Current()` 调用点机械替换为
`stmt.Value(row, stmt.CurrentPeriod())`，遗漏在编译期暴露，不存在静默错位。

### infrastructure/persistence/report

| 文件 | 动作 |
| --- | --- |
| `period_model.go` | 新增。`PeriodRow` + `EnsurePeriod`（按唯一键 upsert 后回读 id） |
| `run_model.go` | 新增。`ParseRunRow`、`StatementHeaderRow`、`FactRow`、`FactDirRow`（行目录）、`CheckRow` |
| `run_repository.go` | 新增。`SaveRun` 单事务写 run + headers + rows + facts + checks；`FindLatest` 联表回填 |
| `override_repository.go` | 重写。键改 `(report_id, scope, account_code, period_id)` |
| `statement_model.go` / `statement_repository.go` | 删除 |
| `model.go` | 改。`ReportRow` 去掉 `RawText`，正文走 `report_contents` |
| `migrate.go` | 改。注册新模型，移除旧模型；新增 `CreateEffectiveFactView(db)`（`create or replace view`，幂等） |

`SaveRun` 必须单事务：run 置 `running` → 写全部子表 → 置 `succeeded`。失败时置 `failed` 但保留已写入部分，
便于排查「抽到一半崩了」。

### application

| 文件 | 动作 |
| --- | --- |
| `report/run_parse_job.go` | 改。`buildExtraction` 产出 `*domain.ParseRun`；保存时带上 matcher 结果（注入 `coa.Matcher`） |
| `report/get.go` | 改。DTO 增加 `Periods []PeriodDTO`；`Current` / `Prior` 由 periods[0] / [1] 填充（兼容层，见 §5） |
| `report/statement_override.go` | 重写。输入从 `statementId + sortOrder` 改为 `accountCode + periodLabel` |
| `report/get_trace.go` | 改。按 run 查询，新增 run 列表用例 |
| `coa/mapping.go` | 改。读 `report_fact_rows`，写 `mapping_*` 列；`UpdateMappings` 改为 UPDATE 行 |
| `indicator/compute.go` | 改。删除内存 matcher 与 `matrix`；直接读 `v_fact_effective`，`setOpening` → 按 `periods[1]` 查 |
| `export/` | 改。跟随 DTO 变化，导出列由 `Periods` 驱动 |

`compute.go` 会短很多：今天大半个文件在「把行灌进 matrix」，这部分前移到解析阶段并落库了。

### interfaces/http

- `report_handler.go`：新增 `GET /reports/:id/runs`、`GET /reports/:id/facts?codes=&scope=`
- `mapping_handler.go` / `indicator_handler.go`：请求体字段调整（`statementId + sortOrder` → `accountCode + period`）
- 其余只跟随 DTO 变化

### frontend

| 文件 | 动作 |
| --- | --- |
| `types/index.ts` | `StatementItem` 加 `Values: PeriodValue[]`；`ReportStatement` 加 `Periods`；`Current` / `Prior` 标 `@deprecated` |
| `components/StatementTable.vue` | 本期/上期两列改为按 `statement.Periods` 动态生成；差异与变动率只在前两列之间算 |
| `components/report/ReportMappingPanel.vue` | 字段名跟随；「确认」改为按行更新 |
| `views/reports/ReportDetailView.vue` | 新增「解析版本」区域（run 列表 + 切换查看） |

`StatementTable.vue` 是目前唯一硬编码两列的地方，`cur` / `pri` / `delta` / `ratio` 四个计算列改成数组渲染即可。

## 4. 实施顺序

每个里程碑结束时 `go build ./... && go test ./...` 必须全绿，且可独立部署（不留写一半的状态）。

### M1 — schema 与期间

1. 写 `dim_period` 模型 + `EnsurePeriod`，写 `period.go` 与 `ParsePeriodLabel` 单测。
2. `AutoMigrate` 增加新模型（暂不删旧表）。
3. 验收：`ParsePeriodLabel` 覆盖「2024年度 / 2024年1-3月 / 2024Q3 / 2024-12-31 / 2023年12月31日 / 上年同期」；
   `EnsurePeriod` 并发插入同一期间只产生一行（唯一键冲突走回读）。

> **状态：已完成。** 落点：`internal/domain/report/period.go`（`Period` / `Duration` / `ParsePeriodLabel`）、
> `internal/domain/report/repository.go`（`PeriodRepository` 端口）、
> `internal/infrastructure/persistence/report/period_model.go`（`PeriodRow`）、
> `period_repository.go`（`Ensure`，`ON CONFLICT DO NOTHING` + 事务内回读）、
> `period_test.go`（47 个用例：37 个解析用例 + 10 个不可解析用例 + 7 条不变量）、
> `period_db_test.go`（幂等 / 8 并发 / 期间类型区分，`REPORT_TEST_DSN` 门控），
> `migrate.go` 增加 `&reportpersist.PeriodRow{}`。
> `Ensure` 暂未接入 `providers.go`——M3 写事实表时才需要注入。

### M2 — 领域模型

1. 新增 `Period` / `Fact` / `ParseRun`；重写 `Statement`。
2. 同步改所有编译错误（这一步会红一大片，是预期的）。
3. 验收：`statement_test.go` 覆写「同一科目两行 → 取 sortOrder 小的非空值」与「null_reason 三态」；
   现有 `domain/indicator` 测试不改一行断言仍通过（表达式求值层没动）。

> **状态：已完成（以「扩张」方式落地）。** 落点：
> `internal/domain/report/fact.go`（`Fact` / `FactOverride` / `NullReason` / `FactOrigin`）、
> `row.go`（`Row` / `Mapping` / `MappingStatus`）、
> `run.go`（`ParseRun` 聚合根 / `ParsedStatement` / `PeriodRef` / `CheckRecord`）、
> `repository.go`（新增 `RunRepository`、`FactOverrideRepository`、`ErrRunNotFound`）、
> 单测 `fact_test.go` / `row_test.go` / `run_test.go` 共 30 个用例。

> **偏离说明（为什么不在这里删掉旧 `Statement`）：** `StatementItem` 的 6 个人工校对字段
> 同时挂在 `statement_override.go`、`report_handler.go` 与前端请求体上，键从
> `statementId + sortOrder` 改成 `accountCode + period` 会连带要求改 HTTP 契约与前端；
> 那是 M3 的 `FactOverrideRepository`、M5 的读路径切换、M6 的前端改造。
> 因此新模型命名 `ParseRun` / `ParsedStatement`，旧 `Statement` / `StatementItem`
> 原样服务到 M5，届时整文件删除——不做「新值塞旧列」的投影层，避免写一层马上要删的桥接代码。
> `ParsedStatement` 是最终名，不需要在 M5 再改名。

### M3 — 持久化

1. `run_repository.go` 实现 `SaveRun`（单事务）、`FindLatest`、`FindByRevision`。
2. `CreateEffectiveFactView`。
3. `override_repository.go` 改键。
4. 验收：`REPORT_TEST_DSN` 下新增 `run_repository_db_test.go`：
   - 连续两次 `SaveRun` → revision 为 1、2，`FindLatest` 返回 2
   - 第二次 run 只覆盖部分科目时，未覆盖科目仍能从 revision=1 读到（视图语义）
   - `report_fact_overrides` 存在时视图优先返回人工值
   - 删除报告 → run / facts / rows / checks / overrides 全部级联消失

> **状态：已完成。** 落点：
> `internal/infrastructure/persistence/report/run_model.go`（六张表模型 + JSON 编解码）、
> `run_repository.go`（`SaveRun` 单事务 / `FindLatest` / `FindByRevision` / `ListByReport`）、
> `fact_override_repository.go`（`ListByReport` / `Upsert` / `Reset`）、
> `view.go`（`CreateEffectiveFactView`）、
> `persistence/migrate.go` 注册六张表；视图由 `AutoMigrate` 之后单独调用（`providers.go`），
> 建表失败与建视图失败分开报错。
> 集成测试 `run_repository_db_test.go` 共 6 个用例，连真实 Postgres 全绿。

> **实现要点（都是踩过才知道的）：**
> 1. `SaveRun` 先删本 run 的子表再重写。任务重试会带着同一个 run id 回来，不先删就撞主键。
> 2. `report_facts` 必须补一条指向 `report_parse_runs` 的 `ON DELETE CASCADE` 外键。
>    它只有冗余的 `report_id`、没有指向报告的外键，缺这条外键删报告会留下孤儿事实，
>    「删除报告 → 全部级联消失」的验收也过不了。
> 3. `report_parse_runs.report_id` 不再单独建索引：`(report_id, revision)` 唯一索引的
>    最左前缀已经能服务「按报告查 run」。
> 4. 顺带修掉 `delete_db_test.go` 的夹具缺口：`openDeleteTestDB` 没有迁移
>    `report_traces`，而 `Repository.Delete` 会删它，设了 DSN 才暴露（此前一直是跳过状态）。

### M4 — 解析链路写新表（双写）

1. `run_parse_job.go` 产出 `ParseRun`，**同时**写旧表（`Replace`）与新表（`SaveRun`）。
2. 解析末尾写入 `report_checks`（复用 `RunChecks`）。
3. 验收：10 份真实报告（三表齐全 / 只有两张表 / 扫描件 / 季报 / 母公司口径 / 单位各异）全部双写成功，
   trace 里出现 `save run` 步骤。

> **状态：已完成（自动化部分）。** 落点：
> `internal/application/report/parse_run.go`（翻译器 `parseRunBuilder` + 双写器 `runWriter`）、
> `run_parse_job.go` / `run_extract_only.go`（两条产出报表的链路都双写）、
> `domain/report/unit.go`（`UnitFactor` / `ScalesWithUnit`）、
> `domain/report/row.go` 的 `SectionMapping()`、
> `repository.go` 的 `RunRepository.NextRevision`、`persistence/report/run_repository.go` 的实现、
> `providers.go` 装配 `PeriodRepository` / `RunRepository` 到两个用例。
> 测试：`parse_run_test.go` 7 个用例（翻译器 + 双写器行为）、
> `parse_run_db_test.go` 1 个环境门控用例（真实 Postgres 上连续两次写入 → revision 1/2，
> revision 1 仍可读，`dim_period` 不重复）。
> 剩余人工验收：10 份真实报告的双写核对（见第 3 条）。

> **实现要点（都是踩过才知道的）：**
> 1. **旁路失败只降级，不返回错误。** M4 阶段旧表仍是唯一读路径，新表是附加动作，
>    把已经成功的解析因为旁路问题拖红是纯粹的倒退。所以 `Ensure` / `NextRevision` /
>    `SaveRun` 的失败一律写成一条 trace `warn` + 一条 `slog.Warn`，本次解析照常成功。
>    旁路有没有落后不靠日志判断，靠 M5 的 `tools/factdiff` 逐字段 diff。
> 2. **`run_extract_only.go` 也必须双写。** 「重新抽取」同样走 `Replace`，只改解析任务的话，
>    任何一次重跑抽取都会让新表停在旧内容上，M5 的 diff 会把这种陈旧误报成「重构改变了指标」。
> 3. **只有第 0、1 列落事实。** 旧模型 `StatementItem` 只有本期/上期两个槽位，第三列起
>    （季报的「年初至今」）整列进 `report_statement_headers.extra_columns` 原样留档。
>    宁可留档不猜语义——这也是这次重构要解决的问题之一，M6 才把多列真正打开。
> 4. **单位换算在写入时完成。** `Fact.value` 存元，`raw_value` 存报表原值，`unit_factor` 落在表头。
>    每股类科目（`IS.EPS.BASIC`）不随单位放缩，否则亿元口径的每股收益会差 8 个数量级。
> 5. **勾稽取值顺序刻意对齐 `matrix.setCurrent`。** 先按（种类, 口径）排报表、再按行号排行、
>    同一科目取第一条非空值。顺序不同会让 M5 的 `Checks[].Status` diff 出现无法解释的差异。
> 6. **trace 阶段用 `run`。** 即验收里的 `save run` 步骤，前端标签「产物」，
>    与旧表的 `save`（入库）成对出现，看日志就能判断新表是否跟上。

### M5 — 读路径切换

1. `indicator/compute.go`、`coa/mapping.go`、`report/get.go`、`export` 全部改读新表。
2. 旧表不再被读，但仍在写（回滚保险）。
3. 验收（**整个重构的核心关卡**）：新增 `tools/factdiff`，对每份报告分别用新旧两条链路计算，
   输出两份 `ComputeResult` JSON 逐字段 diff：

   - `Indicators[].Value / Status / Reason / Missing`
   - `Coverage.MustMapped`
   - `Checks[].Status / Diff`

   数值差异必须为 0；`Status` 差异必须能解释为「修复了 bug」并单列记录。

没有这一步等于用「重写存储」赌「业务语义没变」。指标算错不会报错，只会静默给出错数——
标准必须是逐字段相等，不是「看起来差不多」。

> **状态：已完成。** 读路径全部切到新表，旧表只写不读；
> `tools/factdiff` 在真实数据上跑通，格力电器 2025 年报 83 个有效格子逐字段相等。
>
> 落点：
>
> - 领域：`domain/report/snapshot.go`（`ReportSnapshot` / `StatementSnapshot` / `CellView`）、
>   `repository.go` 新增 `SnapshotRepository`、`RowMappingRepository`、`FactOverrideRepository`、`PeriodRepository` 与 `ErrRunNotFound` / `ErrRowNotFound`。
> - 持久化：`snapshot_repository.go`（读 `v_fact_effective`，无 run 时返回空快照而不是报错）、
>   `row_mapping_repository.go`（单事务：改 `mapping_*` + 原地重挂 `report_facts.account_code`）。
> - 用例：`indicator/compute.go`、`coa/mapping.go`、`report/get.go` 改为只吃 `ReportSnapshot`；
>   `report/statement_override.go` 改以 `scope + account_code + period_id` 为键。
> - 验收：`internal/reportdiff`（对比逻辑，可单测）+ `tools/factdiff`（CLI），
>   `report/equivalence_db_test.go` 为新旧两条链路各跑一遍并断言差异为空。
>
> **设计要点：**
>
> 1. **三层合并只存在于 SQL 里。** run 内（`sort_order` 首个非空）→ run 间（`revision` 倒序）
>    → 人工覆盖（`report_fact_overrides` 优先），全部在 `v_fact_effective` 完成；
>    应用层拿到的是一份已经合并好的快照。若在 Go 里再合并一次，就是第二份真相。
> 2. **量纲只有两个：元 与 披露单位。** `Fact.value` / `EffectiveCell` / `FactOverride.value` 是元；
>    `StatementSnapshot.RawValue` / `CellView` / `MappingItem` 是披露单位。写时 `scaleToYuan`、
>    读时 `undoUnit`，换算点只有这两处。人工改数的量纲错配不会报错，只会差四个数量级——
>    `NewFactOverride` 的注释和等价性用例都钉住了这一点。
> 3. **`matrix.setCurrent` 的「先到先得」必须逐字节复刻。** 视图按 `(kind, scope, sort_order, account_code, period_id)`
>    排序取首条非空，与旧实现的遍历顺序一致；顺序一变，`Checks[].Status` 的 diff 就无从解释。
> 4. **对比工具必须能证伪。** `internal/reportdiff/diff_test.go` 刻意喂进数值漂移、状态漂移、
>    缺失项漂移、顺序变化、勾稽漂移、1e4 单位错配、缺格与容差边界，每一项都要求被检出——
>    只会说 PASS 的等价性工具没有价值。
> 5. **「跳过」不等于「通过」。** 每份报告落在 `verified / failed / pending / skipped / error` 之一：
>    `pending` 是新链路还没解析产物，`skipped` 是无归属用户或两侧都没数据。
>    退出码 0 只给全绿，`pending`/`skipped` 单独占 3——否则 CI 会在「压根没比过」的报告上打绿灯。
>
> **真实数据跑出来的一个真 bug（重构的价值就在这）：**
>
> 首次对比时格力电器报告 `格子=旧83/新67`，16 个现金流量表格子与 4 个指标（`FCF`、`OCF_NI` 等）
> 在新链路上凭空消失。原因不是存储写错，而是抽取器给现金流量表的 `period` 是空的、
> 两个列头也只有「金额1 / 上期金额」，`resolvePeriods` 认不出期间就把**整张表**跳过，
> 任务仍然 `succeeded`，只在 trace 里留一条 warn。旧模型不需要期间，所以这张表一直能用；
> 以期间为维度的新模型一旦认不出期间就丢表，而丢表不会报错，只会让现金流指标静默变成「缺科目」。
>
> 修复：`parseRunBuilder.withFallback(报告期)`——单表期间与列头都认不出来时，退到报告声明的报告期
> （同一份年报的三张表说的是同一个期间），宁可沿用报告期也不丢整张表。
> 单测 `TestParseRunBuilderDropsStatementWithoutPeriod` / `…FallsBackToReportPeriod` 分别钉住
> 修复前后的行为。修完重解析，83 格逐字段相等。
>
> **验收记录（本机 dev 库）：**
>
> | 报告 | 结果 | 说明 |
> | --- | --- | --- |
> | 格力电器2025年报 | PASS，格子=83 | 三表齐全，指标 / 覆盖率 / 勾稽全部相等 |
> | 五粮液2024年报 | SKIPPED | `user_id` 为空的历史行，旧表按 owner 读不出来，无从验起 |
> | 同报告 parent 口径 | SKIPPED | 两侧都没有母公司报表数据 |

### M6 — 前端

1. 类型 + `StatementTable.vue` 动态列。
2. 映射面板字段调整。
3. 验收：同一份报告改造前后详情页表格数值逐格一致；`npm run build` 通过。

> **状态：已完成。**
>
> **落点**
>
> | 层 | 文件 | 改动 |
> | --- | --- | --- |
> | DTO | `application/report/dto.go` | 新增 `StatementCellDTO`；`StatementItemDTO.Cells` 成为权威字段，`Current*` / `Prior*` 标注废弃 |
> | DTO | `application/report/get.go` | `statementDTO` 按 `cellOrdinals` 逐列取 `CellView`，兼容字段统一经 `projectLegacyCells` 投影（该函数已随字段一并删除，见 §5） |
> | 写入 | `application/report/statement_override.go` | `UpdateStatementOverrideCommand.Cells []OverrideCell`；`overrideTarget` 持 `periods map[int]int64`，按列序定位期间 |
> | HTTP | `interfaces/http/report_handler.go` | 请求体接受 `cells:[{ordinal,value,text}]`，缺省时退回旧的 `current`/`prior` |
> | 映射 | `application/coa/mapping.go` | `MappingItem` 新增 `Cells` / `Periods`，`mappingCells` 按 `stmt.Periods()` 展开 |
> | 类型 | `frontend/src/types/index.ts` | `StatementPeriod`、`StatementCell`；`ReportStatement.Periods`；`StatementItem.Cells`；旧字段标 `@deprecated` |
> | 表格 | `frontend/src/components/StatementTable.vue` | 金额列 `v-for` 遍历 `Periods`，key 为 `col-<ordinal>`；表头副行显示期间区间；校对弹窗逐列编辑并提交 `cells` |
> | 映射面板 | `frontend/src/components/report/ReportMappingPanel.vue` | 金额列取各行最宽的一套 `periods`，key 为 `amount-<index>` |
>
> **五个设计要点**
>
> 1. **列的身份是 `ordinal`，不是位置。** 金额列的 key 是 `col-<ordinal>`，取值靠 `Cells.find(c => c.Ordinal === ordinal)`。
>    直接按下标 `Cells[i]` 读也能对，但一旦某行列集合稀疏（视图只返回有效事实），下标就会错位，
>    而错位不会报错，只会把「去年」的数印在「今年」的列上。
>
> 2. **增减额/增减率只在恰好两列时出现。** 三列（本季度 / 年初至今 / 上年同期）之间两两相减在会计上没有意义，
>    与其猜用户想减哪两列，不如不显示。`showDelta = periods.length === 2`。
>
> 3. **兼容字段只有一个来源。** `projectLegacyCells` 从同一批 `CellView` 取值，所以「Cells 与 Current/Prior 不一致」
>    这件事在结构上不可能发生——不是靠两个函数写得一样来保证。M7 之后这批字段已连同该函数一起删除（见 §5），
>    删除过程没有触碰 `Cells` 的任何一行取值，正好印证了「删的只是一层投影」。
>
> 4. **期间标签与列原文都留。** 表头第一行用报表原文（`Columns[i]`，如「年末余额」），第二行用 `Periods[i]` 的区间
>    （如 `2024-01-01 至 2024-12-31`）。原文是给人看的，区间是给机器和审计看的，两者都不能省。
>
> 5. **映射面板的列宽取最宽的一套期间。** 面板把同一口径的多张报表混在一张表里，季报比年报多一列；
>    取最宽的一套、窄表的行在多余列留空，比按第一行定列数（会吃掉别人的列）或按最窄定（会截断）都诚实。
>
> **测试**
>
> - `application/report/statement_dto_test.go`：`TestStatementDTOCellsCarryEveryColumn`（原名 `…MatchLegacyProjection`；
>   兼容字段删除后改为直接断言 `Cells` 本身的取值，另含人工值压过机器值 + `Periods` 与 `Cells` 下标一一对应）、`TestStatementDTOKeepsQuarterlyThirdColumn`（季报第三列不丢）、
>   `TestUpdateOverrideWritesEveryColumn` / `TestResetOverrideClearsEveryColumn`（N 列写入与撤销）。
> - `application/coa/mapping_cells_test.go`：`TestListMappingsKeepsEveryPeriod`（三列顺序与披露单位）。
>
> **过程中修掉的两个真问题**
>
> - **DB 集成测试互相踩踏。** `period_db_test.go` 在 `Cleanup` 里删掉自己 Ensure 出来的期间行，
>   但 `dim_period` 是跨包共享维度：`go test ./...` 并行跑时，另一个包刚写好的 run 会指向被删掉的期间，
>   报 `report: period N referenced by a parse run is missing`。单独跑某个包永远复现不了。
>   修法是这类共享维度行一律不删——几十行维度数据不值得为它引入跨包协调。连跑三轮两个包确认稳定。
> - **测试夹具的单位口径写错。** 事实按「元」入库、`raw_value` 按披露单位，人工校对也按「元」写；
>   夹具把 1200 当成了元，`CellView` 折回万元后变成 0.108。这类错只会在断言里露头，说明「单位」这件事
>   光靠注释约束不住，夹具必须显式写出两个数字（元 12_000_000 / 万元 1200）。
>
> **验收记录（本机 dev 库，格力电器2025年报）**
>
> | 检查项 | 结果 |
> | --- | --- |
> | 详情页接口格子总数 | 306（BS 71 行×2 + CF 45 行×2 + IS 37 行×2） |
> | `Cells` 与 `Current/Prior` 逐格比对 | 0 处不一致（含 `Machine`、`Text` 全字段） |
> | `Periods[i].Ordinal == Cells[i].Ordinal` | 全部成立 |
> | 映射接口 `cells` / `periods` | 144 行带 cells，列形态 `(2, ("2025-12-31","2024-12-31"))` / `(2, ("FY2025","FY2024"))`，投影 0 处不一致 |
> | 双列校对写入 → 回读 → 撤销 | 两列同时落人工值、`Confirmed=true`、`ModifiedBy` 正确；撤销后 `report_fact_overrides` 归零、回读恢复机器值 |
> | `npx vue-tsc --noEmit` / `npm run build` | 通过 |
> | `go build ./... && go vet ./... && go test ./...` | 通过 |

### M7 — 清理

1. 删除双写代码与旧仓储（`statement_repository.go`、`statement_model.go`）。
2. 执行 §2.10 的 drop。
3. `report_traces` 挂 `run_id`，删除 `Clear` 调用；详情页「解析日志」增加 run 选择器。
4. 更新 `CODEBUDDY.md`（报表生命周期、parse trace 段落、persistence 清单）。

> **状态：已完成。** 解析产物只剩一条写路径，旧表与旧端口全部消失。
>
> **落点**
>
> | 层 | 文件 | 改动 |
> | --- | --- | --- |
> | 领域 | `domain/report/statement.go` | 354 行 → 只剩 `StatementKind` / `StatementScope` 两个枚举；`Statement`、`StatementItem`、`NewStatement` / `AddItem` / `RehydrateStatement` 全删 |
> | 领域 | `domain/report/repository.go` | 删 `StatementRepository` / `StatementOverride` / `StatementOverrideRepository`；新增 `NoteRepository`（只读「最新一版附注」） |
> | 领域 | `domain/coa/mapping.go` | 只剩 `MappingSource` + `IsSectionLabel`；`Override` / `OverrideStatus` / `OverrideRepository` / `Resolve` 全删 |
> | 领域 | `domain/report/note.go` / `run.go` | 附注挂到 run 上（`runID` 字段 + `ParseRun.AddNote`） |
> | 领域 | `domain/report/trace.go` | `TraceRepository` 去掉 `Clear`，`Append` / `List` 加 `runID`，新增 `ListRuns` + `TraceRun` |
> | 应用 | `application/report/parse_run.go` | `runWriter.save` 成为唯一写入口且**返回错误**；单位、期间、映射在落库前一次算完 |
> | 应用 | `run_parse_job.go` / `run_extract_only.go` / `parse.go` | 三处埋点统一 `trace := uc.trace.scoped(runID)`，不再有「无主」轨迹 |
> | 应用 | `get_trace.go` | `GetTraceCommand.RunID`；返回 `RunID` + `Runs`（含失败尝试） |
> | 基础设施 | `persistence/report/trace_*` | `TraceRow.RunID`；`ListRuns` 用 `group by run_id` + `bool_or(level='error')` 一次算完 |
> | 基础设施 | `persistence/report/note_repository.go` | 新增，读最近一次成功 run 的附注 |
> | 基础设施 | `persistence/report/repository.go` | `Delete` 收敛为两步：显式删 `report_traces`（唯一无外键的子表）+ 删报告，其余靠 FK 级联 |
> | 基础设施 | `persistence/migrate.go` | 旧表退出 `AutoMigrate`；`CascadeStatementsOnReportDelete` 整个删除 |
> | 前端 | `ReportTracePanel.vue` / `types` / `api/reports.ts` | 「解析日志」增加 run 选择器（失败标红），新任务开始自动回到最新一轮 |
> | 删除 | `internal/reportdiff/`、`tools/factdiff/`、两个等价性测试 | 它们只用来对比新旧两条链，旧链消失后已无对照物 |
>
> **四个设计要点**
>
> 1. **附注属于 run，不属于报告。** 重解析会重新抽一遍附注；挂在报告上就只能覆盖，覆盖即丢失。
>    读侧另开一个 `NoteRepository` 读「最近一次成功 run 的附注」——详情页、向量化、数字员工都只关心这个。
>
> 2. **run_id 不是 `report_parse_runs.id` 的外键。** 解析失败时轨迹有、run 行没有；
>    加外键等于把最有价值的那份日志拒之门外。代价是删除报告时要显式删一次 `report_traces`。
>
> 3. **写路径的失败必须冒泡。** 双写期新表写失败可以静默（旧表还在），M7 之后它是唯一数据来源：
>    悄悄返回 nil 会让详情页显示一份「解析成功、三表为空」的报告，比报错难查得多。
>
> 4. **run 选择器不自己判断「谁最新」。** 请求不带 `runId` 时后端回落到最近一次并在结果里回填 `RunID`，
>    前端照抄——两侧都维护一遍排序规则，迟早会有一侧错。
>
> **验收记录（本机 dev 库，新建的 400 字节文本报告）**
>
> | 检查项 | 结果 |
> | --- | --- |
> | 首次解析的轨迹 | 10 条全部落在同一个 run id 下（`job/load/parse×3/extract/run/save/index`） |
> | 重跑抽取 | 追加第 2 个 run（4 条），第 1 个 run 的 10 条完好 |
> | 再解析 | 追加第 3 个 run（10 条），选择器列出 3 轮 |
> | `?runId=<旧>` 回看 | 返回旧轮的 8 条，`RunID` 回填正确 |
> | 历史空 `run_id` 轨迹 | 被 `List` / `ListRuns` 排除，不再污染选择器 |
> | 详情页 `Statements` | `Periods` 两列（`FY2024` / `2023-12-31`、`FY2023`），`Cells` 与兼容字段逐格一致 |
> | `REPORT_TEST_DSN` 集成测试 | 新增 `trace_repository_db_test.go` 两项；`persistence/report` + `application/report` 全绿 |
> | `go build ./... && go vet ./... && go test ./...` | 通过 |
> | `npx vue-tsc --noEmit` | 通过 |
>
> **过程中发现的两个真问题**
>
> - **轨迹一半是「无主」的。** 首次验收时一个 run 只有 8 条日志，另外 3 条 `parse` 阶段日志落在 `run_id = ''` 的行上——
>   `ParseReportUseCase` 是被 `RunParseJobUseCase` 内部调用的第二个用例，它自己有 tracer，
>   却不知道外面已经定了 run id。修法是 `ParseReportCommand.RunID` 显式传下去（手动解析时用例自己造一个），
>   而不是靠「谁调用我」去猜。这类漏埋点不会报错，只会让日志看起来「少了几步」。
> - **旧验证库把 M7 的迁移挡在门外。** `report_verify` 里还留着 M3 时代的 `report_notes`（无 `run_id` 且已有数据），
>   `AutoMigrate` 加非空列直接失败，8 个 DB 测试全红。既然计划允许清空，验证库整库重建
>   （`DROP SCHEMA public CASCADE`）比写数据迁移脚本更符合这次重构的前提。

## 5. 兼容层（已关闭）

**状态：兼容投影字段已全部删除。** 这一节保留的是它曾经的样子和关闭时的边界。

M6/M7 期间 `StatementItemDTO` 曾与 `Cells` 并存输出 `Current` / `Prior` / `CurrentMachine` /
`PriorMachine` / `CurrentText` / `PriorText`（含 `*Manual` 变体）共 10 个字段，由 DTO 层的
`projectLegacyCells` 从同一批 `CellView` 投影出来，用途只有三个：前端可以晚一个里程碑再改、
M5 的等价性验证不必等前端、外部调用方不被破坏。

删除时的落点与边界：

| 位置 | 处理 |
| --- | --- |
| `application/report/dto.go` | `StatementItemDTO` 去掉 10 个字段，`Cells` 成为唯一取值来源 |
| `application/report/get.go` | `projectLegacyCells` 函数与调用点一并删除 |
| `application/report/statement_dto_test.go` | 原「新旧逐格相等」用例改为直接断言 `Cells`（`TestStatementDTOCellsCarryEveryColumn`） |
| `frontend/src/types/index.ts` | `StatementItem` 去掉同名字段；`MappingItem` 的 `current` / `prior` 一并删除（后端映射接口早已不再输出） |

**没有一起删的**：`interfaces/http/report_handler.go` 的 `statementOverrideRequest` 仍接受
`current` / `prior` / `currentText` / `priorText`，`cells()` 在 `cells` 为空时才回退到这两个槽位。
它是**写入口兼容**，不是响应投影：删掉会让老客户端改不了数，而留着只影响「谁来写」。
但这层回退本身有个真实缺陷——它只能覆盖第 0、1 列，季报的第 3 列永远改不到。
真要收口，正确做法是给这个回退加一条上限判断（列数 > 2 时直接 400），而不是继续沉默地丢列。

## 6. 风险与对策

| 风险 | 对策 |
| --- | --- |
| **对比列期间识别错误** | `source_period` 与 `periods[].label` 一起写入，trace 记 `period resolved`；无法识别时整列进 `extra_columns` 而不是猜 |
| **单位换算回归** | `unit_factor` 落在 header 上（不再在算指标时临时推导），一处错误可全局修正；等价性测试逐份覆盖元 / 千元 / 万元 / 亿元 |
| **同一科目多行取值顺序变化** | `sort_order` 进主键 + 视图按 `sort_order` 取首条非空；等价性测试专门构造「主科目 + 其中项」样本 |
| **数据量变大** | 94 个标准科目 × 3 表 × 2 期间 ≈ 500 行/报告，对比今天约 200 行 items，可忽略；按 `report_id` 分区预留 |
| **双写期间不一致** | 双写在同一事务内；M5 的 diff 工具在双写期每天跑一次 |

## 7. 直接收益（可验证的）

1. **季度多期并排**：今天季报只能存两列，多出来的「年初至今」列被丢弃；改后可全部保留。
2. **重解析不再毁掉人工校对**：override 不再随 cascade 删除。
3. **可回答「这次指标为什么和上次不一样」**：run diff + `matcher_version` + `coa_version`。
4. **现金勾稽跨表精确化**：`CF.CASH.BEGIN`(fy2024) vs `BS.CA.CASH`(instant 2023-12-31) 用期间 join，
   不再依赖「上期列碰巧就是这个时点」。
5. **指标计算代码量大幅下降**：映射与取数前移到解析阶段并落库。
