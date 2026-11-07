package extractor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/modelconfig"
	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

const maxLLMInputRunes = 30000

// ModelResolver 在每次抽取时解析可用的模型客户端。
type ModelResolver func(ctx context.Context) (modelconfig.ClientPort, string, error)

// LLMExtractor 使用模型从文本中兜底抽取三大报表与附注。
type LLMExtractor struct {
	client  modelconfig.ClientPort
	model   string
	resolve ModelResolver
	logger  *slog.Logger
}

// NewLLMExtractor 创建固定模型的 LLM 抽取器；client 或 model 为空时不可用。
func NewLLMExtractor(client modelconfig.ClientPort, model string, logger *slog.Logger) *LLMExtractor {
	if logger == nil {
		logger = slog.Default()
	}
	return &LLMExtractor{client: client, model: model, logger: logger}
}

// NewLLMExtractorWithResolver 创建按请求动态解析模型的抽取器。
func NewLLMExtractorWithResolver(resolve ModelResolver, logger *slog.Logger) *LLMExtractor {
	if logger == nil {
		logger = slog.Default()
	}
	return &LLMExtractor{resolve: resolve, logger: logger}
}

// Available 判断 LLM 抽取器是否可用。
func (e *LLMExtractor) Available() bool {
	if e == nil {
		return false
	}
	if e.resolve != nil {
		return true
	}
	return e.client != nil && strings.TrimSpace(e.model) != ""
}

var _ reportservice.Extractor = (*LLMExtractor)(nil)

type llmResult struct {
	Company    llmCompany     `json:"company"`
	Statements []llmStatement `json:"statements"`
	Notes      []llmNote      `json:"notes"`
}

type llmCompany struct {
	StockCode   string `json:"stockCode"`
	CompanyName string `json:"companyName"`
	Period      string `json:"period"`
	Currency    string `json:"currency"`
}

type llmStatement struct {
	Kind     string    `json:"kind"`
	Scope    string    `json:"scope"`
	Title    string    `json:"title"`
	Period   string    `json:"period"`
	Currency string    `json:"currency"`
	Unit     string    `json:"unit"`
	Columns  []string  `json:"columns"`
	Items    []llmItem `json:"items"`
}

type llmItem struct {
	Label       string   `json:"label"`
	Section     string   `json:"section"`
	Level       int      `json:"level"`
	Current     *float64 `json:"current"`
	Prior       *float64 `json:"prior"`
	CurrentText string   `json:"currentText"`
	PriorText   string   `json:"priorText"`
	IsTotal     bool     `json:"isTotal"`
}

type llmNote struct {
	NoteNo   string `json:"noteNo"`
	NoteType string `json:"noteType"`
	Title    string `json:"title"`
	Content  string `json:"content"`
}

const llmSystemPrompt = `你是一个严谨的财务报告结构化抽取器。你只能依据用户提供的报告文本抽取信息，禁止猜测、补全或编造任何科目和金额。

请从文本中抽取报告所属公司信息、资产负债表、利润表、现金流量表和财务报表附注，并只输出一个 JSON 对象，不要输出 Markdown 代码块或任何解释。
JSON 结构如下：
{
  "company": {
    "stockCode": "股票代码，如 600519；未披露则为空串",
    "companyName": "公司全称，如 贵州茅台酒股份有限公司；未披露则为空串",
    "period": "报告期，如 2024-12-31 或 2024年度",
    "currency": "CNY"
  },
  "statements": [
    {
      "kind": "balance_sheet | income_statement | cash_flow_statement",
      "scope": "consolidated | parent",
      "title": "报表标题",
      "period": "报表期间，如 2025-12-31 或 2025年度",
      "currency": "CNY",
      "unit": "元/万元/亿元",
      "columns": ["期末余额", "期初余额"],
      "items": [
        {
          "label": "科目名称",
          "section": "所属分组，如 流动资产",
          "level": 0,
          "current": 123.45,
          "prior": 100.0,
          "currentText": "123.45",
          "priorText": "100.00",
          "isTotal": false
        }
      ]
    }
  ],
  "notes": [
    {"noteNo": "三、1", "noteType": "accounting_policy | account_note | other", "title": "附注标题", "content": "附注正文"}
  ]
}

规则：
1. 金额只保留数字。括号负数按负数处理，千分位逗号去掉，空值或 "--" 用 null。
2. 找不到某张报表或某条附注时不要输出对应项，不要编造。
3. 优先抽取合并报表；如果是母公司报表，scope 填 parent。
4. 只输出合法 JSON。`

// Extract 调用模型并解析 JSON 结果。
func (e *LLMExtractor) Extract(ctx context.Context, in reportservice.ExtractionInput) (reportservice.ExtractionResult, error) {
	// 模型兜底是整条解析链里最慢、最贵的一步，跳过它的每个理由都要在轨迹上留痕：
	// 否则「为什么这份报告 method=rule」只能去翻服务端日志。
	progress := in.Progress
	if !e.Available() {
		e.logger.Warn("llm extractor unavailable; skipping")
		progress.Warn(report.TraceStageExtract, "模型抽取器不可用，跳过兜底",
			reportservice.Field("reason", "unavailable"))
		return reportservice.ExtractionResult{}, nil
	}
	client, model := e.client, e.model
	if e.resolve != nil {
		resolvedClient, resolvedModel, err := e.resolve(ctx)
		if err != nil {
			e.logger.Error("llm extractor resolve model failed", "error", err)
			progress.Fail(report.TraceStageExtract, "解析模型配置失败", err)
			return reportservice.ExtractionResult{}, fmt.Errorf("extractor/llm: resolve model: %w", err)
		}
		client, model = resolvedClient, resolvedModel
	}
	if client == nil || strings.TrimSpace(model) == "" {
		e.logger.Warn("llm extractor no model configured; skipping")
		progress.Warn(report.TraceStageExtract, "未配置可用模型，跳过兜底",
			reportservice.Field("reason", "no_model"))
		return reportservice.ExtractionResult{}, nil
	}
	input := buildLLMInput(in)
	if strings.TrimSpace(input) == "" {
		e.logger.Warn("llm extractor empty input; skipping")
		progress.Warn(report.TraceStageExtract, "喂给模型的文本为空，跳过兜底",
			reportservice.Field("reason", "empty_input"))
		return reportservice.ExtractionResult{}, nil
	}
	inputRunes := len([]rune(input))
	truncated := inputRunes >= maxLLMInputRunes
	progress.Report(reportservice.Progress{
		Stage:   report.TraceStageExtract,
		Level:   report.TraceInfo,
		Message: "发起模型调用",
		Key:     "llm/invoke",
		Fields: []report.TraceField{
			reportservice.Field("model", model),
			reportservice.Field("inputRunes", inputRunes),
			reportservice.Field("truncated", truncated),
			reportservice.Field("sections", len(in.Sections)),
		},
	})
	e.logger.Info("llm extractor start",
		"model", model,
		"inputRunes", inputRunes,
		"truncated", inputRunes >= maxLLMInputRunes,
		"rawTextLen", len(in.RawText),
	)
	startedAt := time.Now()
	resp, err := client.Invoke(ctx, modelconfig.Request{
		Model:  model,
		System: llmSystemPrompt,
		Messages: []modelconfig.Message{{
			Role:    modelconfig.RoleUser,
			Content: "请抽取以下财务报告文本：\n\n" + input,
		}},
	})
	latency := time.Since(startedAt)
	if err != nil {
		progress.Fail(report.TraceStageExtract, "模型调用失败", err,
			reportservice.Field("model", model),
			reportservice.Field("latencyMs", latency.Milliseconds()))
		return reportservice.ExtractionResult{}, fmt.Errorf("extractor/llm: invoke: %w", err)
	}
	progress.Report(reportservice.Progress{
		Stage:    report.TraceStageExtract,
		Level:    report.TraceInfo,
		Message:  "模型返回",
		Key:      "llm/return",
		Duration: latency,
		Fields: []report.TraceField{
			reportservice.Field("model", model),
			reportservice.Field("responseLen", len(resp.Content)),
		},
	})
	raw, err := decodeJSONObject(resp.Content)
	if err != nil {
		e.logger.Error("llm extractor decode json failed",
			"model", model,
			"responseLen", len(resp.Content),
			"error", err,
		)
		progress.Fail(report.TraceStageExtract, "模型返回的不是 JSON", err,
			reportservice.Field("model", model),
			reportservice.Field("responseLen", len(resp.Content)))
		return reportservice.ExtractionResult{}, fmt.Errorf("extractor/llm: decode json: %w", err)
	}
	var parsed llmResult
	if err := json.Unmarshal(raw, &parsed); err != nil {
		e.logger.Error("llm extractor unmarshal failed",
			"model", model,
			"responseLen", len(resp.Content),
			"error", err,
		)
		progress.Fail(report.TraceStageExtract, "模型返回的 JSON 结构不符", err,
			reportservice.Field("model", model),
			reportservice.Field("responseLen", len(resp.Content)))
		return reportservice.ExtractionResult{}, fmt.Errorf("extractor/llm: unmarshal: %w", err)
	}
	result := convertLLMResult(parsed)
	progress.Info(report.TraceStageExtract, "模型抽取完成",
		reportservice.Field("statements", len(result.Statements)),
		reportservice.Field("notes", len(result.Notes)))
	e.logger.Info("llm extractor done",
		"model", model,
		"responseLen", len(resp.Content),
		"statements", len(result.Statements),
		"notes", len(result.Notes),
		"companyDetected", !result.Company.IsEmpty(),
	)
	return result, nil
}

func convertLLMResult(in llmResult) reportservice.ExtractionResult {
	out := reportservice.ExtractionResult{
		Method: "llm",
		Company: report.CompanyInfo{
			StockCode:   strings.TrimSpace(in.Company.StockCode),
			CompanyName: strings.TrimSpace(in.Company.CompanyName),
			Period:      strings.TrimSpace(in.Company.Period),
			Currency:    firstNonEmpty(strings.TrimSpace(in.Company.Currency), "CNY"),
		},
	}
	for _, s := range in.Statements {
		kind := report.StatementKind(strings.TrimSpace(s.Kind))
		if !kind.Valid() {
			continue
		}
		scope := report.StatementScope(strings.TrimSpace(s.Scope))
		if !scope.Valid() {
			scope = report.ScopeConsolidated
		}
		columns := make([]string, 0, len(s.Columns))
		for _, c := range s.Columns {
			if strings.TrimSpace(c) != "" {
				columns = append(columns, strings.TrimSpace(c))
			}
		}
		if len(columns) == 0 {
			columns = defaultColumns(kind)
		}
		stmt := reportservice.ExtractedStatement{
			Kind:     kind,
			Scope:    scope,
			Title:    strings.TrimSpace(s.Title),
			Period:   strings.TrimSpace(s.Period),
			Currency: firstNonEmpty(s.Currency, "CNY"),
			Unit:     firstNonEmpty(s.Unit, "元"),
			Columns:  columns,
		}
		for _, item := range s.Items {
			label := strings.TrimSpace(item.Label)
			if label == "" {
				continue
			}
			stmt.Items = append(stmt.Items, reportservice.ExtractedItem{
				Label:       label,
				Section:     strings.TrimSpace(item.Section),
				Level:       item.Level,
				SortOrder:   len(stmt.Items),
				Current:     item.Current,
				Prior:       item.Prior,
				CurrentText: firstNonEmpty(item.CurrentText, amountText(item.Current)),
				PriorText:   firstNonEmpty(item.PriorText, amountText(item.Prior)),
				IsTotal:     item.IsTotal || isTotalLabel(label),
			})
		}
		if len(stmt.Items) > 0 {
			out.Statements = append(out.Statements, stmt)
		}
	}
	for _, n := range in.Notes {
		title := strings.TrimSpace(n.Title)
		content := strings.TrimSpace(n.Content)
		if title == "" && content == "" {
			continue
		}
		out.Notes = append(out.Notes, reportservice.ExtractedNote{
			NoteNo:    strings.TrimSpace(n.NoteNo),
			NoteType:  firstNonEmpty(strings.TrimSpace(n.NoteType), "other"),
			Title:     title,
			Content:   content,
			SortOrder: len(out.Notes),
		})
	}
	return out
}

func buildLLMInput(in reportservice.ExtractionInput) string {
	var b strings.Builder
	for _, section := range in.Sections {
		if section == nil {
			continue
		}
		add := false
		if _, ok := detectKind(section.Title()); ok {
			add = true
		}
		if !add {
			for _, table := range section.Tables() {
				if _, ok := detectKind(table.Caption()); ok {
					add = true
					break
				}
			}
		}
		if !add && isNoteHeading(section.Title()) {
			add = true
		}
		if !add {
			continue
		}
		b.WriteString("=== ")
		b.WriteString(strings.TrimSpace(section.Title()))
		b.WriteString(" ===\n")
		b.WriteString(strings.TrimSpace(section.Text()))
		b.WriteString("\n\n")
	}
	if strings.TrimSpace(b.String()) == "" {
		b.WriteString(in.RawText)
	} else if raw := strings.TrimSpace(in.RawText); raw != "" {
		// 结构章节优先，但仍补充全文尾部，避免漏掉附注等章节。
		remaining := maxLLMInputRunes - len([]rune(b.String()))
		if remaining > 1000 {
			b.WriteString("\n=== 报告全文节选 ===\n")
			b.WriteString(truncateRunes(raw, remaining-100))
		}
	}
	return truncateRunes(strings.TrimSpace(b.String()), maxLLMInputRunes)
}

func decodeJSONObject(content string) ([]byte, error) {
	s := strings.TrimSpace(content)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```JSON")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end < start {
		return nil, fmt.Errorf("no json object found")
	}
	return []byte(s[start : end+1]), nil
}

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

func amountText(v *float64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", *v)
}

// CompositeExtractor 先执行规则抽取，缺失时再调用 LLM 兜底。
type CompositeExtractor struct {
	rule   *RuleExtractor
	llm    *LLMExtractor
	logger *slog.Logger
}

// NewCompositeExtractor 创建组合抽取器。
func NewCompositeExtractor(rule *RuleExtractor, llm *LLMExtractor, logger *slog.Logger) *CompositeExtractor {
	if rule == nil {
		rule = NewRuleExtractor()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &CompositeExtractor{rule: rule, llm: llm, logger: logger}
}

var _ reportservice.Extractor = (*CompositeExtractor)(nil)

// Extract 执行规则抽取，并按需调用 LLM 补齐。
func (c *CompositeExtractor) Extract(ctx context.Context, in reportservice.ExtractionInput) (reportservice.ExtractionResult, error) {
	progress := in.Progress
	ruleResult, err := c.rule.Extract(ctx, in)
	if err != nil {
		return reportservice.ExtractionResult{}, err
	}
	missing := missingKinds(ruleResult.Statements)
	needLLM := len(missing) > 0 || len(ruleResult.Notes) == 0
	if !needLLM {
		return ruleResult, nil
	}
	if !c.llm.Available() {
		progress.Warn(report.TraceStageExtract, "规则结果不完整 · 缺 "+strings.Join(missingTitles(missing), "、")+"，且模型兜底不可用",
			reportservice.Field("missingKinds", strings.Join(missing, ",")),
			reportservice.Field("notes", len(ruleResult.Notes)))
		return ruleResult, nil
	}
	progress.Report(reportservice.Progress{
		Stage:   report.TraceStageExtract,
		Level:   report.TraceInfo,
		Message: "规则抽取不完整 · 缺 " + strings.Join(missingTitles(missing), "、") + "，转模型兜底",
		Key:     "composite/llm",
		Fields: []report.TraceField{
			reportservice.Field("missingKinds", strings.Join(missing, ",")),
			reportservice.Field("notesFound", len(ruleResult.Notes)),
		},
	})
	llmResult, err := c.llm.Extract(ctx, in)
	if err != nil {
		c.logger.Warn("llm statement extraction failed; using rule result", "error", err)
		return ruleResult, nil
	}
	merged := mergeResults(ruleResult, llmResult)
	progress.Info(report.TraceStageExtract, "合并规则与模型结果",
		reportservice.Field("method", merged.Method),
		reportservice.Field("statements", len(merged.Statements)),
		reportservice.Field("notes", len(merged.Notes)))
	return merged, nil
}

// missingTitles 把报表代码翻成中文，用于轨迹的人类可读文案。
func missingTitles(kinds []string) []string {
	titles := make([]string, 0, len(kinds))
	for _, k := range kinds {
		titles = append(titles, report.StatementKind(k).DefaultTitle())
	}
	return titles
}

// missingKinds 列出规则抽取没覆盖到的报表类型，按固定顺序返回，便于轨迹对比。
func missingKinds(statements []reportservice.ExtractedStatement) []string {
	seen := map[report.StatementKind]bool{}
	for _, s := range statements {
		seen[s.Kind] = true
	}
	missing := make([]string, 0, 3)
	for _, kind := range orderedKinds() {
		if !seen[kind] {
			missing = append(missing, kind.String())
		}
	}
	return missing
}

func mergeResults(rule, llm reportservice.ExtractionResult) reportservice.ExtractionResult {
	out := rule
	byKey := make(map[string]bool, len(rule.Statements))
	for _, s := range rule.Statements {
		byKey[statementKey(s.Kind, s.Scope)] = true
	}
	added := false
	for _, s := range llm.Statements {
		if byKey[statementKey(s.Kind, s.Scope)] {
			continue
		}
		out.Statements = append(out.Statements, s)
		byKey[statementKey(s.Kind, s.Scope)] = true
		added = true
	}
	if len(out.Notes) == 0 && len(llm.Notes) > 0 {
		out.Notes = llm.Notes
		added = true
	}
	// 公司信息：规则识别结果优先，缺失字段由 LLM 补齐（不影响报表的 method 标注）
	if merged, filled := out.Company.Merge(llm.Company); filled {
		out.Company = merged
	}
	switch {
	case added && len(rule.Statements) > 0:
		out.Method = "mixed"
	case added:
		out.Method = "llm"
	default:
		out.Method = rule.Method
	}
	if out.Method == "" {
		out.Method = "rule"
	}
	return out
}
