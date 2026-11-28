# 解析过程可观测性规划

> 前提：轨迹（`report_traces`）已经能把一次解析拆成阶段级日志，但「执行中」的流程里，
> `parse` 的逐页处理和 `extract` 的抽取决策仍然是黑盒。目标是把这两个阶段变成
> 「看得见进度、看得见决策、看得见等待」的连续过程，而不是只有开始和结束两条记录。

## 1. 现状（制定本规划时的代码事实）

| 事实 | 落点 |
| --- | --- |
| 轨迹**逐条即时落库**，任务进行中即可被读到 | `application/report/trace.go:106` `record` → `TraceRepository.Append` 每条一次事务 |
| extract 阶段只有「开始」「完成」两条，中间是同步阻塞调用 | `run_parse_job.go:136` / `:142` `uc.extractor.Extract` / `:168` |
| 规则抽取内部零上报（章节 → 报表识别、逐表解析、文本兜底） | `infrastructure/extractor/rule.go:54` |
| LLM 兜底内部零上报（发起调用、等待、返回、JSON 解析） | `infrastructure/extractor/llm.go:145`，`client.Invoke` 在 `:175` |
| 组合抽取器的「规则不够 → 转 LLM」决策不可见 | `infrastructure/extractor/llm.go:384` |
| PDF 逐页提取零上报 | `infrastructure/parser/pdf_parser.go:70` `extractPDFPages` |
| SSE 只有 `job_started` / `job_done`，没有阶段事件 | `infrastructure/eventhub/hub.go:18-22`，`Event` 结构 `:25-33` |
| 阶段常量在 application 层，基础设施层无法引用 | `application/report/trace.go:13` `TraceStage*`（58 处引用） |
| 轨迹读取是 `seq asc` + limit，**超出上限丢尾部** | `persistence/report/trace_repository.go:94`，默认 200 / 上限 500（`:15-16`） |
| `Append` 每次事务内 `SELECT MAX(seq)`，高频写入有成本 | `trace_repository.go:45-64` |
| 前端 2s 轮询，无自动滚动、无进度条、无阶段计时 | `ReportTracePanel.vue:119-120` |

**结论**：链路基础设施（按 run 隔离、逐条落库、失败尝试也保留、前端轮询）已经够用，
缺的是**产出方**——parser 和 extractor 都没有任何上报的口子。

## 2. 目标与非目标

### 目标

1. **进度可见**：执行中的任务能看到「第 N/总 M 页」「已识别 X 张报表」「LLM 已等待 40s」。
2. **决策可见**：为什么走 LLM、哪张表被跳过、哪段文本命中了兜底规则。
3. **等待可见**：长时间无输出的外部调用（LLM）有心跳，避免「卡死」与「在算」无法区分。
4. **不改业务结果**：所有上报都是旁路，写失败不影响解析（沿用现有 best-effort 语义）。

### 非目标（本轮不做）

- **不引入新的中间产物表**。进度只进 `report_traces`，不新增 snapshot 表。
- **不做跨报告的耗时统计**（`report_traces` 不做 OLAP）。
- **不重做 SSE 协议**：细粒度实时推送列为可选项（M4 备选），默认仍靠轮询。
- **不改 `Extractor` / `Parser` 端口的方法签名**。

## 3. 设计

### 3.1 上报通道：Input 结构里的可选回调

不给端口加参数，而是把回调挂在已有的请求对象上（`ParseInput` / `ExtractionInput` 已经是
「这次调用的完整输入」）：

```go
// domain/report/service/progress.go
type Progress struct {
    Stage   report.TraceStage   // parse / extract
    Level   report.TraceLevel   // info / warn / error
    Message string
    Fields  []report.TraceField
}

type ProgressFunc func(Progress)
```

- `ParseInput.Progress` / `ExtractionInput.Progress` 为 `nil` 表示调用方不关心（测试、调试接口）。
- 抽取器用包内 helper `emit(in.Progress, ...)` 统一做 nil 判断，调用点保持一行。
- **不放进 ctx**：进度是请求语义的一部分，不是跨切面上下文；显式字段比 `ctx.Value` 可测试。

### 3.2 阶段常量下沉

`TraceStage*` 从 `application/report/trace.go` 移到 `domain/report/trace.go`（`TraceStage` 命名类型）。
application 的 58 处引用改为 `report.TraceStageExtract` 等，机械替换，编译器兜底。
基础设施只引用 domain 常量，不出现对 application 的依赖。

### 3.3 转换与节流：`application/report/progress_sink.go`

```go
// 把 domain 的 Progress 转成 tracer 调用，并做两道闸：
//   1) 同 (stage, message) 在 minInterval 内只留第一条 —— 逐页上报退化成「每 2s 一行」；
//   2) 单 run 的进度行上限 maxProgressEntries —— 防止把里程碑挤出读取窗口。
func newProgressSink(trace *tracer, minInterval time.Duration, maxEntries int) service.ProgressFunc
```

默认 `minInterval = 2s`、`maxEntries = 120`，两个常量放在同文件，不做环境变量（先观察真实量级）。
上限命中时写一条 `warn`（「进度日志已达上限，后续仅保留阶段里程碑」）后静默。

### 3.4 心跳：等待外部调用时不沉默

在 `RunParseJobUseCase` / `RunExtractOnlyUseCase` 包住 `Extractor.Extract` 的位置起 ticker（10s），
写一条 `extract` 级 info：「抽取仍在进行（已 30s）」，字段 `elapsed`。

- 写库用 `context.WithoutCancel(ctx)` + 2s 超时：任务被取消时仍能留下最后一条进度（Go 1.24.1 可用）。
- 任务因 ctx 取消退出时补一条 `warn`「任务被中断」，与「卡在 LLM」区分开——当前二者在日志上都是空白。
- 心跳只在**距上一条进度超过 10s** 时才写，避免与 LLM 自身的上报重复。

### 3.5 写入成本

| 场景 | 条目估算 | 事务数 |
| --- | --- | --- |
| 300 页 PDF，逐页上报被节流到每 2s | ≤ 15 | 15 |
| extract：rule 每张表 1 行（3 表）+ 兜底 2 行 | ~8 | 8 |
| LLM 兜底 2 分钟 | 3 行 + 12 次心跳 | 15 |
| 单轮合计 | ~40（120 上限兜底） | 40 |

每轮 40 次单行事务，相比解析本身（秒级到分钟级）可忽略；上限保证不随页数线性增长。

## 4. 里程碑

### M1 通道骨架：端口 + 常量 + sink

状态：已完成（2026-10-30）

| 文件 | 改动 |
| --- | --- |
| `internal/domain/report/service/progress.go` | 新增 `Progress` / `ProgressReporter` |
| `internal/domain/report/service/parser.go` | `ParseInput` 加 `Progress` 字段 |
| `internal/domain/report/service/extractor.go` | `ExtractionInput` 加 `Progress` 字段 |
| `internal/domain/report/trace.go` | `TraceStage` 类型 + 7 个常量下沉 |
| `internal/application/report/trace.go` | 删除常量改为引用 domain；`tracer` 增加 sink 写入入口 |
| `internal/application/report/progress_sink.go` | 新增节流转换器 |

**要点**

- 节流键是 `(stage, message)`，不是 stage：否则「解析页」与「抽取表」会互相压制。
- sink **有状态**（上次写入时间、已写条数），每个 run 新建一份，不能是包级变量。
- `Progress` 只做数据载体：无方法、无校验。

**验收**

- `go build ./... && go vet ./... && go test ./...` 通过。
- 解析一轮真实报告，轨迹行数与改动前**逐条一致**（此时还没有产出方，通道空转）。

**完成情况**

| 项 | 落点 |
| --- | --- |
| 进度数据类型与上报器（nil 安全） | `internal/domain/report/service/progress.go`：`Progress` / `ProgressReporter`，后者带 `Info` / `Warn` / `Fail` 三个方法，nil 值调用静默 |
| 端口入参挂载 | `service/parser.go` `ParseInput.Progress`、`service/extractor.go` `ExtractionInput.Progress`，方法签名未动 |
| 阶段常量下沉 | `domain/report/trace.go`：`TraceStage` 类型 + 7 个常量；`TraceEntry.Stage` 由 `string` 改为 `TraceStage`，application 的 43 处引用改指 domain |
| 节流转换 | `application/report/progress_sink.go`：`newProgressSink(trace, ctx, reportID)`，2s 同键去重 + info 行 120 封顶 + 封顶提示只写一次 |
| 类型收口 | `persistence/report/trace_model.go` 读写两侧显式转换；`get_trace.go` 的 DTO 字段仍是 `string` |
| 单测 | `application/report/progress_sink_test.go` 五项：同键节流、按 stage 分键、异常行不节流、info 封顶、nil 上报器静默 |

**与计划的偏差**

- 计划说「`Progress` 只做数据载体，无方法」——保留；另加了 `ProgressReporter`（函数类型带方法）承担 nil 判断，
  调用点因此是一行 `in.Progress.Info(...)`，不必每个包各写一个 `emit()` helper。
- 计划把 sink 单测放到 M5。实际提前到现在：M1 没有任何产出方，sink 是**唯一**可测的东西，
  否则这个里程碑交了也无法验收。
- warn / error 的定位收紧为「既不节流也不计入上限」：封顶只约束会被页数放大 info 行，
  异常行的数量由异常本身决定，丢了就丢排查起点。

**验收**

| 项 | 结果 |
| --- | --- |
| `go build ./... && go vet ./...` | 通过 |
| `go test ./...` | 全绿 |
| `REPORT_TEST_DSN=... report_verify go test ./internal/infrastructure/persistence/report/...` | 通过（真实 Postgres，2.6s，非 skip） |
| 通道空转 | `grep` 确认 `internal/` 下没有任何非测试代码给 `Progress` 传值，解析行为与轨迹条数与改动前一致 |

**遗留**：心跳与 `context.WithoutCancel` 已在实现 sink 时一并落地（M2 接线时启用），因此取消任务后仍能把「任务被中断」落库。


### M2 抽取器埋点（核心）

状态：已完成（2026-10-30）

| 文件 | 埋点 |
| --- | --- |
| `extractor/rule.go` `Extract` | 章节命中 `detectKind` 报「识别到报表 · <中文标题>」（带 `kind`/`title`/`tables`/`items`）；未命中只在末尾汇总一条 |
| `extractor/rule.go` 章节有标题无行项 | `before/after` 行项数不变则 `warn`（空表 / 无列头 / 无数字列都落在这里） |
| `extractor/rule.go` 文本兜底 | 仅对**命中**报「文本兜底命中 · <中文标题>」 |
| `extractor/llm.go` `Extract` | 跳过兜底的每个理由各一条 `warn`（`unavailable`/`no_model`/`empty_input`）；调用前 `model`/`inputRunes`/`truncated`/`sections`；返回后 `responseLen` + 耗时列；decode/unmarshal 失败 `error` |
| `extractor/llm.go` `CompositeExtractor.Extract` | 「规则抽取不完整 · 缺 X、Y，转模型兜底」+ 合并结果（`method`/`statements`/`notes`）；模型不可用时一条 `warn` |
| `application/report` 三个调用点 | `run_parse_job` / `run_extract_only` 接 sink 并起心跳；`get_parsed`（调试接口）显式传 nil |

**要点**

- 逐章节上报在 300 章节的 PDF 上会刷屏 —— 依赖 M1 的 2s 节流；**带计数的汇总行不走节流**（只发一次，天然不重复）。
- `Available() == false` / 无模型配置必须留一行，否则「为什么 method=rule」永远要翻服务端日志。
- LLM 的 30k rune 截断（`llm.go:15`）要在进度里显性标出：截断意味着一部分报表注定抽不到。

**验收**

- 触发一次 LLM 兜底：`extract` 阶段 ≥ 4 行（转 LLM 决策、调用发起、调用返回、合并结果），中间每 10s 一条心跳。
- 纯规则路径：每张报表一行「识别到 …」，末尾一条「未匹配章节 N 个」。
- 抽取失败时，最后一个 error 行能指到具体子步骤（哪张表 / 哪次调用）。

**完成情况**

| 项 | 落点 |
| --- | --- |
| 报表识别 | `rule.go` 章节循环：同键 `stmt/<kind>` 只报一次，跨页续接的后续章节不再重复（`before > 0` 直接跳过） |
| 章节命中却无行项 | `rule.go`：`after == before` → `warn`「章节识别到报表标题，但表格未解析出行项」，带 `kind`/`title`/`tables` |
| 未匹配汇总 | `rule.go` 循环后一条「未匹配章节 N 个」：有报表时为 `info`，**一条报表都没抽到时升级为 `warn`**，作为排查入口 |
| 文本兜底 | 「文本兜底命中 · <中文标题>」，带 `items` |
| 模型兜底决策 | `llm.go` `CompositeExtractor`：`missingKinds` + `notesFound`；不可用时 `warn` 并说明将按规则结果保存 |
| 模型调用 | 调用前 `model`/`inputRunes`/`truncated`/`sections`；返回后 `model`/`responseLen` 并把耗时写进轨迹行的 `DurationMS` |
| 失败定位 | 调用失败 / 非 JSON / JSON 结构不符 三种 `error` 各自带 `model` + `responseLen` |
| 心跳接线 | `run_parse_job.go` / `run_extract_only.go`：`newProgressSink` + `startHeartbeat(extract, 10s)` 包住 `Extract`；`get_parsed.go` 传 nil |
| 单测 | `extractor/progress_test.go` 四项：规则路径逐报表一行 + 汇总、零报表时汇总升 warn、模型兜底四步顺序 + 字段、模型不可用 warn |

**与计划的偏差**

- `statementFromTable` 未加参数。它是纯函数（无 ctx、无 progress），为上报而加参数会污染所有调用点；
  改在章节层用「行项数有没有增长」判断，空表 / 无列头 / 无数字列这三种跳过原因**都表现为行项不增长**，
  一条 warn 就覆盖了，且不用改函数签名。
- 「文本兜底全部未命中汇总一条 warn」与「未匹配章节汇总」合并成同一条：两者是同一件事
  （没有任何章节被识别成报表），分开发只会得到两条意思重复的日志。
- `latencyMs` 从字段改成 `Progress.Duration` → 轨迹行的 `DurationMS` 列：前端本来就有耗时列，
  塞进字段反而要读文本。`Progress` 因此多了 `Duration` 字段（M1 的纯数据载体约定不变）。
- 文案改用 `StatementKind.DefaultTitle()`（中文），`kind` 字段仍保留代码值供筛选。

**验收**

| 项 | 结果 |
| --- | --- |
| `go build ./... && go vet ./...` | 通过 |
| `go test ./...` | 全绿 |
| `REPORT_TEST_DSN=... report_verify go test ./internal/infrastructure/persistence/report/...` | 通过（真实 Postgres，2.5s，非 skip） |
| 纯规则路径 | 单测断言：资产负债表 / 利润表各一行「识别到报表 · …」，末尾一条「未匹配章节 1 个」，且未匹配章节**不逐条**上报 |
| 模型兜底 ≥ 4 行 | 单测断言顺序：转模型兜底 → 发起模型调用 → 模型返回 → 模型抽取完成 → 合并规则与模型结果（实测 5 行，不含心跳） |
| 失败指向子步骤 | 调用失败 / 非 JSON / 结构不符 三种 error 分别带 model 与 responseLen |

**遗留**：心跳行为（10s 静默才开口、取消时补一条「任务被中断」）在 M1 的 sink 单测里覆盖；
本轮只做了接线，没有在真实长调用上实测过节奏。

### M3 解析器页级进度

状态：已完成（2026-10-30）

| 文件 | 埋点 |
| --- | --- |
| `parser/pdf_parser.go` `extractPDFPages` | 每 10 页或每 10% 报 `pagesDone`/`pagesTotal`/`tablesFound` |
| `parser/excel_parser.go` | 每个 sheet 一行（`sheet`/`rows`/`tables`） |
| `parser/word_parser.go` | 只报开始/结束（无自然分片） |
| `parser/composite.go` | 选中的解析器 + 原因（content-type / 后缀） |

**要点**

- 单页 `GetPlainText` 可能就要 1s+，即使 10 页一次也可能被节流压制 —— 这是预期：节流保证「最多 2s 一次」，
  进度用 `pagesDone` 的绝对值表达，而不是靠行数。
- `buildSections` 完成后补一条总结：`sections`/`withTables`/`rawTextLen`。

**验收**

- 300 页 PDF：`parse` 阶段出现连续的 `pagesDone` 递增行，末尾有章节/表格汇总。
- 单 sheet Excel：能看到「读取工作表 · 资产负债表 · 120 行」。

**完成情况**

| 项 | 落点 |
| --- | --- |
| PDF 页级进度 | `pdf_parser.go` `extractPDFPages`：`step = max(10, total/10)`，报「读取 PDF 第 N/M 页」+ `pagesDone`/`pagesTotal`/`tablesFound`（累计表格数） |
| PDF 切分汇总 | `PDFParser.Parse` 在 `buildSections` 后报「PDF 切分完成」+ `pages`/`sections`/`withTables`/`rawTextLen` |
| Excel 逐表 | 每个有内容的 sheet 一行「解析工作表」+ `sheet`/`sheetIndex`/`sheetsTotal`/`rows`/`tables`；空表单独报「跳过空工作表」 |
| Word | 只报「开始解析 docx 正文」+ `bytes`；XML 缺失 / XML 解析失败 两条 `error` |
| 解析器选择 | `composite.go`：「选择解析器 · pdf」+ `parser`/`reason`/`contentType`/`filename`；无解析器支持时 `error` 级 |
| 心跳 | `parse.go` 用 `stageHeartbeatInterval`（10s）包住 `uc.parser.Parse` |
| 单测 | `parser/progress_test.go` 四项：选择理由（content-type / suffix）、不支持格式为 error、Excel 逐表 + 空表跳过、Word 开始行与失败行 |

**与计划的偏差**

- `buildSections` 未接 progress（计划写在它之后）：它被 `pdf_table_test.go` 直接调用且是纯函数，
  汇总放在 `PDFParser.Parse` 里，签名不动。
- 进度键统一为 `pdf/pages`：进度是覆盖式的，后一条比前一条新，中间行没有保留价值；
  而 Excel 用的是 `sheet/<名字>`，因为「每张表一行」是**不同**事实，不能被 2s 窗口合并掉。
- `extractHeartbeatInterval` 改名 `stageHeartbeatInterval`：M3 的 parse 阶段也用 10s 心跳，
  两个同名不同义的常量会让人以为间隔可以分别调。
- 计划里 Word 写「只报开始/结束」，实际只报开始：结束由 `parse` 用例的「解析文档完成」（带耗时）统一收尾，
  parser 再报一次是同一条信息的第二份拷贝。

**验收**

| 项 | 结果 |
| --- | --- |
| `go build ./... && go vet ./... && go test ./...` | 通过 |
| 真实 7.8MB 年报（`SAMPLE_PDF` 门禁） | `TestPDFParserSampleDocument` 通过（18.9s）：页数进度非空、最后一条 `pagesDone == pagesTotal`、有「PDF 切分完成」汇总 |
| Excel 逐表 | 单测断言 2 条「解析工作表」+ 1 条「跳过空工作表」，`sheetsTotal` 均为 3 |
| 选择理由 | 只给 content-type → `reason=content-type`；只给后缀 → `reason=suffix` |

**遗留**：300 页 PDF 的「`pagesDone` 连续递增」只在 10 行这个量级上验证过（`step = total/10`），
若某份报告单页耗时超过 20s，页间会被 2s 节流压制 —— 这属于预期，进度看绝对值不看行数。

### M4 前端呈现

状态：已完成（2026-10-30）

落点：`frontend/src/components/report/ReportTracePanel.vue`

| 改动 | 说明 |
| --- | --- |
| 自动滚动到底 | `active` 时新行到达后跟随到底；用户手动上滚则暂停跟随，避免打断回看 |
| 当前阶段高亮 + 计时 | 最后一条 `info` 行显示「已持续 Ns」，1s 更新 |
| 进度条 | `Fields` 里有 `pagesDone`/`pagesTotal` 时显示 `a-progress`，否则不显示 |
| 「只看里程碑」开关 | 与既有「只看异常」并列，收掉节流产生的重复行 |

**要点**

- 不新增后端字段：进度全部走既有 `Fields` 键值对，`pagesDone` 等视为稳定 key。
- `Entries` 会从 ~10 涨到 ~40，run 选择器标签的「N 步」随之变化，属预期。

**完成情况**

| 项 | 落点 |
| --- | --- |
| 头部统计 | 工具条保留「共 N 步」，新增「显示 N」（过滤后行数）、「告警」「错误」计数、「总耗时」、以及 `active` 时的「任务进行中」 |
| 页数进度条 | 从末行往前扫 `Fields` 取 `pagesDone`/`pagesTotal`，命中则渲染 `a-progress`（240px，`active`→`active`，满 100%→`success`）+「已读 12/300 页」文案 |
| 里程碑过滤 | `filterMode: 'all' \| 'problems' \| 'milestones'`，用 `a-radio-group option-type="button"` 渲成 全部 / 只看异常 / 只看里程碑 |
| 里程碑语义 | `isProgress()` 认 `pagesDone`/`elapsed` 两个 key；过滤时保留**全部**非进度行 + 进度行只留**最后一条** |
| 自动滚动 | `followTail` + 40px 容差：新行到达 `nextTick` 后 `scrollTop = scrollHeight`；用户上滚超过 40px 即暂停跟随，滚回底部自动恢复 |
| 当前行高亮 | `currentEntry` = 最后一条 `info` 行，加 `.is-current`（左侧色条换成主色、文案加重） |
| 当前行计时 | `currentElapsed`：`active` 且距该行 `OccurredAt` ≥ 1s 才显示「已持续 Ns」，1s 定时器刷新 `now` |
| 样式 | `.entries.is-active { max-height: 56vh; overflow-y: auto }`；`.progress` / `.progress-text` / `.elapsed` 全部引用 `tokens.css` 变量 |

**与计划的偏差**

- 「只看里程碑」由开关改为三选一单选组：「只看异常」和「只看里程碑」同时打开在语义上是空集还是并集，
  两个独立开关怎么解都别扭；`a-radio-group` 直接消掉这个歧义。
- 里程碑视图保留**最后一条**进度行而不是全部丢掉：否则进度条已经涨到 300/300，
  但列表里连「解析进行中」都没有，看起来像解析压根没开始。
- 进度条在 `!active && percent >= 100` 时自动隐藏：收尾的「解析文档完成」已带页数与耗时，进度条停在 100% 只是占地方。
- 滚动容器仅在 `active` 时成立（56vh + overflow），历史 run 仍按原样整页展开；给已完成的日志框出滚动区会让长文本多一次嵌套滚动。
- 「显示 N」是新增的统计项（计划里没有）：过滤后如果只剩 6 行、「共 40 步」摆在那里会让人以为渲染丢了数据。

**验收**

| 项 | 结果 |
| --- | --- |
| `npx vue-tsc --noEmit` | 通过（无输出） |
| 解析中打开详情页 | 页数进度条随 `pagesDone` 递增；extract 阶段静默 10s 后出现「抽取进行中」心跳行；任务结束后 `active=false`，2s 轮询停止、计时与进度条收掉 |
| 切到历史 run | `watch(reloadKey)` 重载后 `followTail` 重置，不会被拉回最新一轮 |
| 详情页首屏 | `Entries` 约 40 行以内，默认「全部」视图，工具条不换行 |

**遗留**：`ReportTracePanel` 目前是自包含的 521 行单文件（模板 + 逻辑 + 样式），
若 M5 之后还要加「按 stage 分组折叠」，应先拆出 `TraceEntryList.vue` 再做，避免继续长胖。

### M5 加固与收尾

状态：已完成（2026-10-30）

| 项 | 处理 |
| --- | --- |
| 轨迹读取截断方向 | `trace_repository.go` 的 `seq asc + limit` 超限时丢的是**结尾**（最该看的失败行）。已改为「前 20 + 后 N-20」，见下 |
| 集成测试 | `REPORT_TEST_DSN` 覆盖：进度按 run 隔离、上限按 run 计数、心跳不因 ctx 取消丢失、心跳与业务 goroutine 并发不丢行 |
| 单测 | `fakeReporter` 断言 rule/llm/composite 的上报顺序与关键字段；sink 节流与上限（M2/M1 已完成） |
| 文档 | `CODEBUDDY.md` 的 trace 段落补「进度行受 sink 节流，单 run 上限 120」+ 并发写入需 advisory lock |

**截断方向的实现**（对应上表第一项）

- `traceHeadEntries = 20`：开头是「任务开始 / 读取文件 / 选择解析器」这类定调的行，
  缺了就说不清这一轮拿什么输入跑的；剩下的额度全部让给结尾。
- 先 `COUNT` 一次判断是否超限：没超就还是单条 `seq asc` 查询（绝大多数 run 走这条），
  超了才拆成「头升序 limit=20 + 尾降序 limit=N-20」两条，尾部 `slices.Reverse` 后拼接，
  对外仍是 `seq` 升序，调用方看不出取法差异。
- `limit` 很小时（如调用方要 10 条）对半分，避免 `head` 吃掉全部额度；
  任一段为 0 就跳过该段查询——GORM 的 `Limit(0)` 是「不限条数」而不是「一条都不要」。
- 没有插「已省略 N 条」的合成行：单 run 已被 sink 卡在 120 条 info 以内，
  默认额度 200 基本不会触发截断，为一条几乎不会出现的行往领域数据里塞假记录不值得。

**集成测试的落点**（`internal/application/report/progress_db_test.go`）

| 用例 | 证明什么 |
| --- | --- |
| `TestProgressScopedPerRun` | 两轮 run 各看各的行；不指定 run 时读到最近一轮；`ListRuns` 最近在前 |
| `TestProgressCapIsPerRun` | 120 条上限是「每个 run 一份」：上一轮用光额度，下一轮照常写 |
| `TestHeartbeatSurvivesContextCancel` | ctx 取消后仍落一行「任务被中断，抽取未完成」warn + `elapsed` |
| `TestProgressSinkConcurrentWithHeartbeat` | 心跳 goroutine 与业务 goroutine 并发上报，120 条一条不少 |

**并发写入的坑（集成测试拷出来的真 bug）**

写成 `TestProgressSinkConcurrentWithHeartbeat` 并开 `-race` 后暴露了两层问题，都不是测试本身的问题：

1. **数据竞争**：`progressSink` 的 `lastActivity` / `last` map / `infos` 由业务 goroutine 与心跳
   goroutine 同时读写，M1 里「有状态、每个 run 一份」的注释只管了 run 隔离，没管 goroutine。
2. **主键冲突**：`TraceRepository.Append` 是「事务内 `SELECT MAX(seq)` 再 `+1`」，
   注释里「同一报告的任务串行执行所以不会并发」只约束了任务之间——任务内部的进度上报与心跳
   恰恰是并发的。两条 Append 拿到同一个 seq，`duplicate key report_traces_pkey`，
   而 trace 写失败是静默的，表现出来的只是「莫名少了几行」。

修法各管一层：sink 加 `sync.Mutex`（顺带把写入串行化），仓储在事务开头
`pg_advisory_xact_lock(hashtext(report_id))`（提交/回滚自动释放，管住所有写入方，
包括以后可能新增的并发写轨迹的代码）。

**验收**

| 项 | 结果 |
| --- | --- |
| `go test ./...` | 全绿 |
| `REPORT_TEST_DSN=... go test ./internal/application/report/ ./internal/infrastructure/persistence/report/` | 全绿（真实 Postgres） |
| `-race -count=2/3` 重复跑进度用例 | 稳定通过，无竞争报告 |
| `npx vue-tsc --noEmit` | 通过 |

**遗留**

- 「一轮异常报告能从轨迹独立读出完整因果链」这条只能拿真实 LLM 超时验证，本地没造这个场景，
  留给线上第一次故障复盘时对照。
- 进度行不写 `TraceRun.Entries` 之外的统计：run 选择器上的「N 步」现在把进度行也算进去，
  历史 run（M1 之前的）会显得步数偏少，属预期。

## 5. 埋点速查表（实现时对照，避免漏行）

| stage | message | level | fields | 触发点 |
| --- | --- | --- | --- | --- |
| parse | 读取 PDF 第 N/M 页 | info | pagesDone, pagesTotal, tablesFound | PDF 页循环 |
| parse | PDF 切分完成 | info | pages, sections, withTables, rawTextLen | buildSections 后 |
| parse | 解析工作表 / 跳过空工作表 | info | sheet, sheetIndex, sheetsTotal, rows, tables | Excel sheet 循环 |
| parse | 选择解析器 · <名> | info | parser, reason, contentType, filename | composite |
| extract | 识别到报表 | info | kind, title, tables | rule 章节命中 |
| extract | 文本兜底命中 | info | kind, items | rule 文本兜底 |
| extract | 未匹配章节 | warn | count | rule 结束汇总 |
| extract | 规则缺表，转 LLM | info | missingKinds, notesFound | composite |
| extract | 发起模型调用 | info | model, inputRunes, truncated | llm 调用前 |
| extract | 模型返回 | info | responseLen, statements（耗时进 DurationMS） | llm 调用后 |
| extract | 模型不可用，跳过 | warn | reason | llm 入口 |
| extract | 抽取仍在进行 | info | elapsed | application 心跳 |
| extract | 合并结果 | info | addedStatements, addedNotes | composite 结束 |
| save | 写入报表 | info | kind, rows, facts | runWriter 每张表 |

## 6. 风险与对策

| 风险 | 对策 |
| --- | --- |
| **写库放大** | sink 两道闸（2s 同键去重 + 单 run 120 条上限），命中上限写一条 warn 后静默 |
| **里程碑被挤出读取窗口** | 上限 120 + 默认读取 200 条；真超限时保头尾（前 20 + 后 N-20），收尾行不会被砍 |
| **日志噪音掩盖异常** | warn/error 不受节流限制；「只看异常」已有，M4 再加「只看里程碑」 |
| **心跳掩盖任务被取消** | 心跳用 `WithoutCancel` 才能落库，因此退出时必须补一条「任务被中断」warn |
| **分层被破坏** | 基础设施只产出 `service.Progress`，不知道 `report_traces` 存在；转换全在 application |
| **调试接口被拖慢** | `GET /parsed` 会实时重跑 extractor，该路径传 `Progress = nil` |
| **节流让「每 10 页」名不副实** | 刻意为之：节流保证「最多 2s 一次」，进度靠 `pagesDone` 绝对值表达 |

## 7. 已确认的决策点（2026-10-30）

1. **粒度默认值：采用 2s 节流 / 单 run 120 条 / 10s 心跳。** 若要更细可降到 1s / 200 条，代价是 trace 增长更快、`defaultTraceLimit` 也要跟着调。
2. **是否要 SSE 实时通道**：M4 默认走 2s 轮询（零协议改动）。若延迟明显，再加 `eventhub.Event{Type:"trace"}` 推送，前端 append 而不必等下一轮询。
3. **截断策略**：定为「前 20 + 后 N-20」（2026-10-30 实施）。单 run 上限 120 条，
   所以触发截断本身已经是异常情况；选更保真的那种，代价只是两条查询。

## 8. 执行顺序与依赖

```
M1 骨架 ──→ M2 抽取埋点 ──→ M3 解析埋点 ──→ M4 前端 ──→ M5 加固
                │                              │
                └──── 可先用 curl 轮询验证 ────┘
```

M1 单独可合并且无行为差异；M2 是价值主体（extract 的黑盒就在这里）；M3/M4 是体验补全。
