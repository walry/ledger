package report

import (
	"testing"
	"time"
)

func TestCompanyInfoMergeFillsOnlyEmpty(t *testing.T) {
	base := CompanyInfo{StockCode: "600519", Source: CompanySourceUser}
	extracted := CompanyInfo{
		StockCode:   "000001",
		CompanyName: "贵州茅台酒股份有限公司",
		Period:      "2024年",
		Currency:    "CNY",
	}
	merged, filled := base.Merge(extracted)
	if !filled {
		t.Fatal("expected fields to be filled")
	}
	if merged.StockCode != "600519" {
		t.Errorf("stock code = %q, user value should win", merged.StockCode)
	}
	if merged.CompanyName != "贵州茅台酒股份有限公司" {
		t.Errorf("company name = %q", merged.CompanyName)
	}
	if merged.Period != "2024年" {
		t.Errorf("period = %q", merged.Period)
	}
}

func TestApplyExtractedCompanyInfoSource(t *testing.T) {
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	userInfo := CompanyInfo{StockCode: "600519", Source: CompanySourceUser}
	r, err := NewReport(NewReportId("r-1"), "user-1", "年报", Source{}, userInfo, now)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	if r.Company().Source != CompanySourceUser {
		t.Errorf("source = %q, want user", r.Company().Source)
	}

	// 用户只填了股票代码，公司名/期间由抽取补齐 → mixed
	if !r.ApplyExtractedCompanyInfo(CompanyInfo{CompanyName: "贵州茅台酒股份有限公司", Period: "2024年"}) {
		t.Fatal("expected extracted info to fill blanks")
	}
	if r.Company().CompanyName != "贵州茅台酒股份有限公司" || r.Company().Period != "2024年" {
		t.Errorf("company = %+v", r.Company())
	}
	if r.Company().Source != CompanySourceMixed {
		t.Errorf("source = %q, want mixed", r.Company().Source)
	}

	// 再次抽取无新增字段时不产生变化
	if r.ApplyExtractedCompanyInfo(CompanyInfo{CompanyName: "别的公司"}) {
		t.Error("should not overwrite existing values")
	}
}

func TestApplyExtractedCompanyInfoAllExtracted(t *testing.T) {
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	r, err := NewReport(NewReportId("r-2"), "user-1", "年报", Source{}, CompanyInfo{}, now)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	if !r.ApplyExtractedCompanyInfo(CompanyInfo{StockCode: "600519", CompanyName: "贵州茅台酒股份有限公司"}) {
		t.Fatal("expected extracted info applied")
	}
	if r.Company().Source != CompanySourceExtracted {
		t.Errorf("source = %q, want extracted", r.Company().Source)
	}
	if r.Company().Currency != "CNY" {
		t.Errorf("currency = %q, want CNY", r.Company().Currency)
	}
}
