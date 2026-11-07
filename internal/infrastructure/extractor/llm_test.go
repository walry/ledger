package extractor

import (
	"testing"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

func TestConvertLLMResultMapsCompany(t *testing.T) {
	out := convertLLMResult(llmResult{Company: llmCompany{
		StockCode:   "600519",
		CompanyName: "贵州茅台酒股份有限公司",
		Period:      "2024-12-31",
		Currency:    "CNY",
	}})
	if out.Company.StockCode != "600519" {
		t.Errorf("stock code = %q", out.Company.StockCode)
	}
	if out.Company.CompanyName != "贵州茅台酒股份有限公司" {
		t.Errorf("company name = %q", out.Company.CompanyName)
	}
	if out.Company.Period != "2024-12-31" {
		t.Errorf("period = %q", out.Company.Period)
	}
	if out.Company.Currency != "CNY" {
		t.Errorf("currency = %q", out.Company.Currency)
	}
}

// 组合抽取：规则识别到的公司信息优先，LLM 只补空字段。
func TestMergeResultsFillsCompanyFromLLM(t *testing.T) {
	rule := reportservice.ExtractionResult{
		Method:  "rule",
		Company: report.CompanyInfo{StockCode: "600519", CompanyName: "贵州茅台酒股份有限公司"},
	}
	llm := reportservice.ExtractionResult{
		Method: "llm",
		Company: report.CompanyInfo{
			StockCode: "000001",
			Period:    "2024年",
			Currency:  "CNY",
		},
	}
	merged := mergeResults(rule, llm)
	if merged.Company.StockCode != "600519" {
		t.Errorf("stock code = %q, rule value should win", merged.Company.StockCode)
	}
	if merged.Company.CompanyName != "贵州茅台酒股份有限公司" {
		t.Errorf("company name = %q", merged.Company.CompanyName)
	}
	if merged.Company.Period != "2024年" {
		t.Errorf("period = %q, should be filled by LLM", merged.Company.Period)
	}
}
