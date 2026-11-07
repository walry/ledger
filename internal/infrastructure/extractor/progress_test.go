package extractor

import (
	"context"
	"strings"
	"testing"

	"github.com/walry/ledger/internal/domain/modelconfig"
	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// recorder 收集抽取器上报的进度，供断言使用。
type recorder struct {
	entries []reportservice.Progress
}

func (r *recorder) reporter() reportservice.ProgressReporter {
	return func(p reportservice.Progress) { r.entries = append(r.entries, p) }
}

func (r *recorder) messages() []string {
	out := make([]string, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e.Message)
	}
	return out
}

func (r *recorder) find(substr string) (reportservice.Progress, bool) {
	for _, e := range r.entries {
		if strings.Contains(e.Message, substr) {
			return e, true
		}
	}
	return reportservice.Progress{}, false
}

func tableSection(t *testing.T, id, title string, header []string, rows [][]string) *report.Section {
	t.Helper()
	s := report.NewSection(report.NewSectionId(id), report.SectionTable, title, 1, 0)
	s.AddTable(report.NewTable(title, header, rows))
	return s
}

// 纯规则路径：每张报表一行「识别到 …」，未命中的章节在末尾汇总一条。
func TestRuleExtractorReportsProgress(t *testing.T) {
	balance := tableSection(t, "s1", "资产负债表",
		[]string{"项目", "期末余额", "期初余额"},
		[][]string{{"货币资金", "1,234.56", "1,000.00"}})
	income := tableSection(t, "s2", "利润表",
		[]string{"项目", "本期金额", "上期金额"},
		[][]string{{"营业收入", "10,000", "8,000"}})
	other := tableSection(t, "s3", "董事会报告",
		[]string{"项目", "内容"},
		[][]string{{"会议次数", "12"}})

	rec := &recorder{}
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		Sections: []*report.Section{balance, income, other},
		Progress: rec.reporter(),
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 2 {
		t.Fatalf("expected 2 statements, got %d", len(result.Statements))
	}

	// 两张表各一行，且必须是两条独立记录（同毫秒也不会被当成重复）。
	for _, want := range []string{"识别到报表 · 资产负债表", "识别到报表 · 利润表"} {
		entry, ok := rec.find(want)
		if !ok {
			t.Fatalf("missing progress %q in %v", want, rec.messages())
		}
		if entry.Key == "" {
			t.Errorf("%q 缺少节流区分用的 Key", want)
		}
	}
	// 未命中章节只汇总一条，且带上计数。
	summary, ok := rec.find("未匹配章节")
	if !ok {
		t.Fatalf("missing unmatched summary in %v", rec.messages())
	}
	if summary.Level != report.TraceInfo {
		t.Errorf("summary level = %v, want info", summary.Level)
	}
	if got := fieldValue(summary, "sections"); got != "3" {
		t.Errorf("sections field = %q, want 3", got)
	}
	if strings.Count(strings.Join(rec.messages(), "\n"), "董事会报告") != 0 {
		t.Errorf("unmatched section should not be reported one by one: %v", rec.messages())
	}
}

// 一张报表都没抽到：未匹配汇总升级为 warn，作为排查入口。
func TestRuleExtractorUnmatchedSummaryIsWarnWhenNothingFound(t *testing.T) {
	other := tableSection(t, "s1", "董事会报告",
		[]string{"项目", "内容"},
		[][]string{{"会议次数", "12"}})

	rec := &recorder{}
	if _, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		Sections: []*report.Section{other},
		Progress: rec.reporter(),
	}); err != nil {
		t.Fatalf("extract: %v", err)
	}
	summary, ok := rec.find("未匹配章节")
	if !ok {
		t.Fatalf("missing unmatched summary in %v", rec.messages())
	}
	if summary.Level != report.TraceWarn {
		t.Errorf("summary level = %v, want warn", summary.Level)
	}
}

// fakeModelClient 返回固定的抽取 JSON，用于覆盖模型兜底的进度链路。
type fakeModelClient struct {
	content string
}

func (f *fakeModelClient) Invoke(context.Context, modelconfig.Request) (modelconfig.Response, error) {
	return modelconfig.Response{Content: f.content}, nil
}

func (f *fakeModelClient) Stream(context.Context, modelconfig.Request) (<-chan modelconfig.Chunk, error) {
	return nil, nil
}

const fakeLLMJSON = `{
  "company": {"stockCode": "600519", "companyName": "贵州茅台酒股份有限公司", "period": "2024-12-31"},
  "statements": [
    {"kind": "balance_sheet", "scope": "consolidated", "title": "资产负债表", "columns": ["期末余额", "期初余额"], "items": [{"label": "货币资金", "current": 100, "prior": 90}]},
    {"kind": "income_statement", "scope": "consolidated", "title": "利润表", "columns": ["本期金额", "上期金额"], "items": [{"label": "营业收入", "current": 200, "prior": 180}]},
    {"kind": "cash_flow_statement", "scope": "consolidated", "title": "现金流量表", "columns": ["本期金额", "上期金额"], "items": [{"label": "经营活动产生的现金流量净额", "current": 30, "prior": 20}]}
  ],
  "notes": [{"noteNo": "一、", "noteType": "other", "title": "公司基本情况", "content": "公司成立于 2000 年。"}]
}`

// 模型兜底：转 LLM 的决策、调用发起、调用返回、合并结果，四步都要留痕。
func TestCompositeExtractorReportsLLMFallback(t *testing.T) {
	llm := NewLLMExtractor(&fakeModelClient{content: fakeLLMJSON}, "test-model", nil)
	composite := NewCompositeExtractor(NewRuleExtractor(), llm, nil)

	rec := &recorder{}
	result, err := composite.Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "资产负债表\n利润表\n现金流量表\n财务报表附注",
		Sections: nil,
		Progress: rec.reporter(),
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 3 {
		t.Fatalf("expected 3 statements, got %d", len(result.Statements))
	}

	order := []string{"转模型兜底", "发起模型调用", "模型返回", "模型抽取完成", "合并规则与模型结果"}
	joined := strings.Join(rec.messages(), "\n")
	prev := -1
	for _, want := range order {
		idx := strings.Index(joined, want)
		if idx < 0 {
			t.Fatalf("missing progress %q in %v", want, rec.messages())
		}
		if idx < prev {
			t.Fatalf("progress %q out of order: %v", want, rec.messages())
		}
		prev = idx
	}

	decision, _ := rec.find("转模型兜底")
	if got := fieldValue(decision, "missingKinds"); !strings.Contains(got, "balance_sheet") {
		t.Errorf("missingKinds = %q, want all three kinds", got)
	}
	invoke, _ := rec.find("发起模型调用")
	if got := fieldValue(invoke, "model"); got != "test-model" {
		t.Errorf("model field = %q", got)
	}
	returned, _ := rec.find("模型返回")
	if returned.Duration <= 0 {
		t.Errorf("模型返回应带上调用耗时，got %v", returned.Duration)
	}
}

// 规则不完整又没配模型：必须留一条 warn，否则「为什么 method=rule」无从查起。
func TestCompositeExtractorWarnsWhenModelUnavailable(t *testing.T) {
	composite := NewCompositeExtractor(NewRuleExtractor(), NewLLMExtractor(nil, "", nil), nil)

	rec := &recorder{}
	if _, err := composite.Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "无表格的报告正文",
		Progress: rec.reporter(),
	}); err != nil {
		t.Fatalf("extract: %v", err)
	}
	entry, ok := rec.find("模型兜底不可用")
	if !ok {
		t.Fatalf("missing unavailable warn in %v", rec.messages())
	}
	if entry.Level != report.TraceWarn {
		t.Errorf("level = %v, want warn", entry.Level)
	}
}

func fieldValue(p reportservice.Progress, key string) string {
	for _, f := range p.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return ""
}
