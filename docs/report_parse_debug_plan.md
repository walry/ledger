# 文档解析调试规划

## 目标

把「解析失败」从黑盒变成可观测、可分级定位的流程：能在不改业务逻辑的前提下，看到 Parser 产出的 `ParsedDocument`、Extractor 产出的 `ExtractionResult`、以及每一步的决策日志，从而判断失败发生在哪一步、是否需要重写 PDF 表格抽取。

## 设计原则

- **不破坏分层**：调试能力走 application use case + http handler，不绕过端口；domain 层只加只读访问器，不加调试专用方法。
- **调试产物不持久化**（第一阶段）：中间结果按需计算返回，不引入新表，避免污染聚合根。是否落库放第二阶段再决策。
- **日志结构化**：用 `slog` 的 key-value，便于 grep 和后续接日志平台；调试接口与日志互补，接口看「结果」，日志看「过程」。
- **数据隔离**：调试接口同样走 `ddd.RequireOwner`，不绕过 user 过滤。

---

## 阶段一：可观测性（P0，不改业务逻辑）

### 1.1 结构化日志注入

**目标**：每个关键决策点都有 slog 输出，失败时一眼定位卡在哪。

| 文件 | 注入点 | 日志内容 |
|---|---|---|
| `application/report/parse.go` `ParseReportUseCase.Execute` | 成功/失败 | `reportId`, `parser` (content-type 判定结果), `sectionCount`, `rawTextLen`, `tableCount`, `duration`, `error` |
| `application/report/run_parse_job.go` `RunParseJobUseCase.Execute` | 抽取前后 | `reportId`, `extractorMethod` (rule/llm), `statementCount`, `noteCount`, `company` (识别到没), `error` |
| `infrastructure/extractor/rule.go` `RuleExtractor.Extract` | 入口+出口 | `sectionCount`, `tablesFound`, `kindsDetected` (balance/income/cash 是否命中), `textFallbackUsed`, `itemsPerStatement` |
| `infrastructure/extractor/llm.go` `LLMExtractor.Extract` | 入口+出口 | `available`, `model`, `inputRunes`, `truncated`, `responseLen`, `parseError` |
| `infrastructure/parser/composite.go` `CompositeParser.Parse` | 选定解析器 | `contentType`, `filename`, `selectedParser` |

**实现要点**：
- 给 `ParseReportUseCase`、`RunParseJobUseCase`、`RuleExtractor`、`LLMExtractor`、`CompositeParser` 加 `logger *slog.Logger` 字段（构造函数已有 logger 的沿用，没有的加可选参数，`nil` 时 fallback 到 `slog.Default()`，保持向后兼容）。
- `RuleExtractor` 目前是无依赖的 `struct{}`，需要改造构造函数接受 logger。`providers.go` 对应 provider 同步调整。
- 日志级别：过程信息用 `Info`，异常但可恢复的（如 LLM 不可用降级到 rule）用 `Warn`，错误用 `Error`。**不要在正常路径打 Error**。

**验收**：上传一份 PDF 财报，`./scripts/dev.sh` 终端能看到完整链路的 slog 行，每行带 `reportId` 串联。

### 1.2 调试只读接口：`GET /reports/:id/parsed`

**目标**：返回 Parser 中间产物 + Extractor 中间结果，一次请求看全。

**路由**：`GET /api/reports/:id/parsed`，注册在现有 `report_handler.go` 同一 group。

**响应结构**（PascalCase 查询响应约定）：
```json
{
  "ReportID": "...",
  "Status": "parsed",
  "Source": { "Filename": "...", "ContentType": "..." },
  "RawTextLen": 123456,
  "RawTextPreview": "前 2000 字符",
  "Sections": [
    { "ID":"...", "Type":"heading", "Title":"...", "Level":2, "Order":3,
      "ContentLen": 456, "ContentPreview":"前 500 字符",
      "TableCount": 1, "Tables":[ {"Caption":"...","HeaderRow":[...],"RowCount":20,"RowsPreview":[前3行]} ] }
  ],
  "Extraction": {
    "Method": "rule",
    "Company": { "StockCode":"...", "CompanyName":"...", "Period":"..." },
    "Statements": [
      { "Kind":"balance_sheet", "Scope":"consolidated", "ItemCount":80, "Columns":[...] }
    ],
    "NoteCount": 42
  }
}
```

**实现路径**：
1. 新建 `application/report/get_parsed.go`：`GetParsedReportUseCase`，依赖 `reportdomain.Repository` + `reportservice.Extractor`。
   - 从 repo 加载聚合根，取 `RawText()` + `Sections()`。
   - **重新跑一次 `Extractor.Extract`**（不落库，只返回中间结果）。理由：调试要看到「当前 extractor 当前会抽成什么样」，而不是上次跑的历史结果；且 extract 是纯计算无副作用。为避免大报告每次重算卡住，加 `?extract=false` 参数跳过抽取部分。
   - 对 RawText/Content 做长度截断（preview），避免响应过大。
2. `report_handler.go` 加 `GetParsed(c *gin.Context)` handler，调 use case。
3. `cmd/api/providers.go` 注册新 use case + handler。
4. 路由注册在现有 `reports` group。

**安全/性能**：
- 走 `ddd.RequireOwner`，跨用户 404。
- `RawTextPreview` 截断到 2000 字符，`ContentPreview` 500 字符，`RowsPreview` 前 3 行。
- `?extract=false` 跳过抽取重算，只看 parser 产物。

**验收**：curl 一份已解析的报告，能看到 RawText、Sections、Tables、Extraction 四层信息。

### 1.3 调试接口：`GET /reports/:id/raw`

**目标**：直接拿完整 `RawText`（不截断），用于离线分析或喂给其他工具。

- `GET /api/reports/:id/raw` 返回 `text/plain` 的完整 `RawText()`。
- 复用 `GetParsedReportUseCase` 的 repo 依赖，单独 handler 方法。
- 大文本注意 `Content-Type: text/plain; charset=utf-8`，Gin 默认会 chunked。

**验收**：curl 输出可重定向到文件，文件大小 = `RawTextLen`。

---

## 阶段二：细粒度控制（P1）

### 2.1 只重跑抽取的接口：`POST /reports/:id/extract`

**目标**：调试 extractor 时不用重跑 parser 和 index。

- 新建 `application/report/run_extract_only.go`：`RunExtractOnlyUseCase`。
- 流程：加载聚合根 → `Extractor.Extract` → `statements.Replace` → **不入队 index**。
- 与 `RunParseJobUseCase` 的区别：跳过 `ParseReportUseCase` 调用（聚合根已是 parsed 状态），跳过 `enqueueIndex`。
- handler `POST /api/reports/:id/extract`，返回新的 statements 概要。
- 前置状态检查：`r.Status()` 必须是 `parsed`，否则 409。

**验收**：修改 extractor 规则后，`POST /reports/:id/extract` 能看到三表变化，且不触发向量化。

### 2.2 强制指定 extractor 的查询参数

**目标**：同一份报告对比 rule vs llm 的抽取结果。

- `GET /api/reports/:id/parsed?extractor=rule|llm` 临时覆盖 extractor 选择。
- 需要在 `GetParsedReportUseCase` 同时持有 `RuleExtractor` 和 `LLMExtractor` 两个实例（而不是统一的 `Extractor` 端口），按参数选择。
- 不指定时走默认（与生产一致，通常是 rule 优先 + llm 兜底的组合，需要确认 `providers.go` 里到底怎么装配的——这是规划执行时第一步要查的）。

**验收**：同一份 PDF，`?extractor=rule` 和 `?extractor=llm` 返回的 `Statements` 差异可见。

---

## 阶段三：PDF 表格抽取能力（P1，依赖阶段一验证后决策）

**前置判断**：阶段一上线后，用 3-5 份真实 PDF 财报跑 `GET /reports/:id/parsed`，观察：
- `Sections[].TableCount` 是否为 0（PDF parser 是否提取到表格）
- `Extraction.Method` 是否总是 `llm`（rule 路径是否完全失效）
- LLM 抽取的 `Statements[].ItemCount` 是否合理（200+ 科目算正常）

如果 PDF parser 的 `TableCount` 普遍为 0，则确认 PDF 表格抽取是硬伤，进入本阶段。

### 3.1 方案选型

| 方案 | 优点 | 缺点 |
|---|---|---|
| A. 换 `unidoc/unipdf` | 商业级表格识别 | 商业授权，社区版受限 |
| B. `pdfcpu` + 手写表格推理 | 纯 Go，无授权 | 表格推理复杂，财报表格不规则 |
| C. OCR + 表格识别（`tesseract` + 表格检测） | 能处理扫描件 | 依赖外部进程，部署复杂 |
| D. 让 PDF parser 把每页文本按「表格候选区」识别（连续行都有「数字+空格」模式） | 纯 Go，无新依赖 | 规则脆弱，但对财报这种格式固定的场景可能够用 |

**建议**：先做 D（成本低、可验证），用阶段一的调试接口观察 D 的产出质量，不行再上 C。

### 3.2 落地

- 新建 `infrastructure/parser/pdf_table.go`，在 `PDFParser` 内部：解析每页时，用「行内多列数字 + 连续 N 行同结构」启发式识别表格区域，产出 `[]Table`。
- `splitSections` 识别到表格区域时，产出 `ParsedSection{Type: SectionTable, Tables: [...]}`。
- 验证：`RuleExtractor.statementFromTable` 能消费这些 Table，三表 `ItemCount` 显著提升。
- 兼容：保留纯文本路径作为 fallback。

---

## 阶段四：抽取结果可追溯（P2，可选）

### 4.1 抽取调试快照表

- 新增 `report_extraction_snapshots` 表：`report_id`, `method`, `statements_json`, `notes_json`, `company_json`, `created_at`。
- `RunParseJobUseCase` 成功后写一份快照（每次重跑覆盖或追加，决策时定）。
- `GET /reports/:id/parsed` 优先读快照（不再实时重算 extract），`?live=true` 才实时重算。
- 价值：历史可追溯，且调试接口不再每次重算 extractor，性能更好。

**放最后做**的原因：阶段一的实时重算对调试更准确，快照是为了性能和历史对比，不是必需。

---

## 执行顺序与依赖

```
1.1 结构化日志  ─┐
1.2 GET /parsed   ├─ 阶段一（P0，先做）─→ 用真实 PDF 验证缺口判断
1.3 GET /raw    ─┘
        │
        ▼
   2.1 POST /extract ─┐
   2.2 ?extractor=    ├─ 阶段二（P1）─→ 对比 rule/llm
                       ┘
        │
        ▼
   3.1/3.2 PDF 表格抽取 ─ 阶段三（P1，条件触发）
        │
        ▼
   4.1 快照表 ─ 阶段四（P2，可选）
```

## 风险与回避

- **调试接口暴露敏感数据**：RawText 是财报全文，含公司财务。`RequireOwner` 必须严格；生产环境考虑加环境变量开关 `DEBUG_ENDPOINTS_ENABLED` 默认开，可关闭。
- **实时重算 extractor 卡住大报告**：`?extract=false` 兜底；LLM 路径有 30k rune 截断，rule 路径纯计算，风险低。
- **logger 注入破坏现有构造签名**：`RuleExtractor` 当前无参构造 `NewRuleExtractor()`，改签名会影响 `providers.go`。用 `Option` 模式或新增 `NewRuleExtractorWithLogger` 保持兼容。
- **阶段三误判**：必须用阶段一接口验证「PDF 确实抽不到表格」后再投入阶段三，避免无谓重写。

## 现状参考（制定本规划时的代码事实）

- `Report` 聚合根已持久化 `rawText` 和 `sections`，`RawText()` / `Sections()` 只读访问器已存在。
- `GetReportUseCase`（`get.go`）已返回 `SectionDTO`，但**不含 RawText、不含 Section 内 Tables**。
- `RuleExtractor` 是无依赖 `struct{}`，`NewRuleExtractor()` 无参构造。
- `LLMExtractor` 已有 `logger` 字段和 `Available()` 方法，支持 `ModelResolver` 动态解析。
- `ParseReportUseCase`、`RunParseJobUseCase`、`CompositeParser`、`RuleExtractor` 均无 logger 注入。
- `report_handler.go` 现有路由：Upload/Parse/Get/List/Delete/UpdateStatementOverride/ResetStatementOverride/Events，无任何调试入口。
- PDF parser 用 `github.com/ledongthuc/pdf` 的 `GetPlainText()`，只取纯文本，**不保留表格结构**。

---

## 阶段三实施记录（已完成）

### 实际方案：坐标还原（方案 D 的加强版）

原计划的 D 方案假设「纯文本里还留有表格痕迹（数字+空格成列）」，实测不成立：
GetPlainText() 把每个单元格输出成独立的一行，列关系完全丢失，靠文本模式无法还原。
真正可用的是 pdf.Page.Content() 给出的逐片段坐标 Text{X, Y, W, S, FontSize}，
于是改为几何还原，全部落在 infrastructure/parser/pdf_table.go：

1. **聚行**：全部片段按 Y 降序，Y 差 ≤ 2pt 归为同一行（extractPDFRows）。
2. **切格**：行内按「前一片段估算右边界 + 3pt」判断是否同一单元格，超过则新起一格。
   估算宽度用 pdfTextWidth（CJK 取字号，其余取 0.5×字号）。
3. **认列**：把所有数值单元格的 X 区间投影到 X 轴，间隙 > 12pt 就切一列（buildColumns）。
   数值右对齐 → 同列区间必重叠、异列必有空白，比按表头对齐稳。
4. **命名列**：表头单元格按「与数据列横向重叠面积最大」归属（columnByOverlap），
   表头一行一格时按顺序直配。表头被拆成「2024」「年度」也能量成 2024年度。
5. **挂章节**：表格按标题合并进 SectionTable 章节，跨页续页追加。无标题的表格
   单列一个无标题章节，避免污染正文。

### 实测数据（五粮液 2024 年报，147 页 / 7.9MB）

| 指标 | 结果 |
|---|---|
| 章节数 | 10,781 |
| 表格数 | 167 → 154（跨行标签合并后，原本被碎片行切断的块重新连成整表） |
| 识别到的报表 | 6 张：合并/母公司 × 资产负债表、利润表、现金流量表 |
| 抽取方法 | rule，textFallbackUsed=false（说明规则抽取确实消费了 Table） |
| 科目数 | 资产负债表 51+40、利润表 32+17、现金流量表 34+28 |
| 校验值 | 货币资金 127,398,915,484.11 / 115,456,300,910.64；营业总收入 89,175,178,322.70 / 83,272,067,317.19 |

### 踩过的坑（均有回归测试覆盖）

| 现象 | 根因 | 处理 |
|---|---|---|
| 全局 tableCount=0，单页探针却有表 | attachTable 按值接收切片，内部 append 被丢弃 | 改为返回切片 |
| 同一句「资产负债表」把 146 张表都归到一张报表 | 只要行内含报表名就算标题 | 要求「几乎整行就是报表名」，否则返回空 |
| 表头出现「项目 年度 2023年度」，金额错列 | 该 PDF 每个字形都报同一个文本矩阵位置（W==0） | 右边界改为按整段文字宽度估算 |
| 「2024 年度」被吞进标签列 | 两段文字首尾相接但左边界差 20pt | 按前一片段右边界判断是否同格 |
| 上一张表的续页吞掉下一张表的标题 | 单标签行被当作表格内的分组行 | 报表标题行强制断块 |
| 报表首页（只有标题+表头+2 行）被丢弃后，续页继承了上一张报表的标题 | 丢弃块时不回传布局 | 丢弃表但保留标题与列布局 |
| Unit 抽成公司名 | 「单位[：:]」命中「编制单位：<公司名>」 | 优先取像金额单位的匹配（元/万元/亿元） |
| 长标签被截成「投资收益（损失以“」，金额单独成一行 | 单元格内换行（行距 ≈1.3 倍字号）被切成三行；同一单元格的文字被字距拆成多段后只保留了首段 | 聚行后按行距中位数标定阈值合并换行碎片；装配数据行时按列右边界接回同格碎片 |

### 跨行标签合并（补充）

单元格内的换行间距（约 1.3 倍字号）与正常行距（约 1.9 倍字号）差别明显，因此用页内
「相邻两个含数值行间距」的中位数标定阈值（×0.8）：间距小于该值的行视为换行碎片，
并入上一行。碎片分两类——只有文字的（标签后半）、只有数值的（金额基线比标签低几 pt，
常夹在两段标签之间），分别接到上一行的末段文字、并入上一行。分组标题（「一、」「（二）」
「…：」）即使间距很小也不合并。

真实样本上三表条目从 29/13/30 变为 32/17/34，恢复被吞掉的「其中：对联营企业和合营企业的
投资收益」「四、利润总额」「五、净利润」等行，并消掉把金额当标签的伪行。

### 已知限制

- 跨页换行的标签仍未合并：一页的最后一行是「…（亏损以“－”号填」，续页第一行是
  「号填列）」，续页这段会被丢弃（金额留在上一页，不影响数值）。
- 无标题表格 149 张（多为附注表格）目前各自成节，不参与三表抽取，也不影响
  附注抽取，但会让章节数偏多。
- 附注条目数（5,516）远超实际，属 extractNotes 的既有限制，与表格抽取无关。
