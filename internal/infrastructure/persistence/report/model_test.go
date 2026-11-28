package report

import (
	"testing"
	"time"

	domain "github.com/walry/ledger/internal/domain/report"
)

func TestReportRowRoundTripsCompanyInfo(t *testing.T) {
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	r, err := domain.NewReport(
		domain.NewReportId("r-1"), "user-1", "2024年度报告", domain.Source{},
		domain.CompanyInfo{
			StockCode:   "600519",
			CompanyName: "贵州茅台酒股份有限公司",
			Period:      "2024-12-31",
		},
		now,
	)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}

	row := reportToRow(r)
	if row.StockCode != "600519" || row.CompanyName != "贵州茅台酒股份有限公司" || row.ReportPeriod != "2024-12-31" {
		t.Errorf("row company = %q / %q / %q", row.StockCode, row.CompanyName, row.ReportPeriod)
	}
	if row.Currency != "CNY" {
		t.Errorf("currency = %q, want CNY (defaulted for user input)", row.Currency)
	}
	if row.CompanySource != domain.CompanySourceUser {
		t.Errorf("source = %q, want user", row.CompanySource)
	}

	back, err := reportFromRow(row, nil)
	if err != nil {
		t.Fatalf("from row: %v", err)
	}
	company := back.Company()
	if company.StockCode != "600519" || company.CompanyName != "贵州茅台酒股份有限公司" || company.Period != "2024-12-31" {
		t.Errorf("rehydrated company = %+v", company)
	}
	if company.Currency != "CNY" || company.Source != domain.CompanySourceUser {
		t.Errorf("rehydrated meta = currency %q source %q", company.Currency, company.Source)
	}
}

// 表格的页码存在 report_sections.tables 的 JSON 里，不落库就等于没抽到：
// 行来源要靠它回答「第几页」，重跑解析也补不回来。
func TestTablesJSONRoundTripsPage(t *testing.T) {
	in := []domain.Table{
		domain.NewTableAt(86, "合并资产负债表", []string{"项目", "期末余额"},
			[][]string{{"货币资金", "127,398,915,484.11"}}),
		domain.NewTable("利润表", []string{"项目", "本期金额"}, [][]string{{"营业收入", "1"}}),
	}
	out := tablesFromJSON(tablesToJSON(in))
	if len(out) != 2 {
		t.Fatalf("tables = %d, want 2", len(out))
	}
	if out[0].Page() != 86 || out[0].Caption() != "合并资产负债表" {
		t.Errorf("table0 = page %d caption %q", out[0].Page(), out[0].Caption())
	}
	if got := out[0].Rows(); len(got) != 1 || got[0][0] != "货币资金" {
		t.Errorf("table0 rows = %v", got)
	}
	// 没有页码的来源（Excel/Word）不能凭空多出一个页码。
	if out[1].Page() != 0 {
		t.Errorf("table1 page = %d, want 0", out[1].Page())
	}
}

// report_fact_rows 是行来源的唯一落点：写进去读出来必须一模一样，
// 少一列就意味着某一份老报告重新打开详情页时来源凭空消失。
func TestFactDirRowRoundTripsSource(t *testing.T) {
	row := domain.RehydrateRow("货币资金", "流动资产", 0, 3, false,
		domain.RehydrateMapping("BS.CASH", domain.MappingAuto, nil, "", nil))
	row.SetSource(domain.NewRowSource(86, "合并资产负债表", 5, "货币资金 | 127,398,915,484.11"))

	stored := factDirToRow("run-1", domain.StatementBalanceSheet, domain.ScopeConsolidated, row)
	if stored.SourcePage != 86 || stored.SourceTable != "合并资产负债表" || stored.SourceRow != 5 {
		t.Fatalf("stored source = %d / %q / %d", stored.SourcePage, stored.SourceTable, stored.SourceRow)
	}
	if stored.SourceText != "货币资金 | 127,398,915,484.11" {
		t.Fatalf("stored source text = %q", stored.SourceText)
	}

	back := factDirFromRow(stored)
	src := back.Source()
	if src.Page() != 86 || src.Table() != "合并资产负债表" || src.RowIndex() != 5 {
		t.Fatalf("rehydrated source = %+v", src)
	}
	if src.Text() != stored.SourceText {
		t.Fatalf("rehydrated text = %q", src.Text())
	}
	if back.Label() != "货币资金" || back.Mapping().Code() != "BS.CASH" {
		t.Fatalf("rehydrated row = %q / %q", back.Label(), back.Mapping().Code())
	}
}

// 老数据的来源列是零值：读出来只能是「来源未知」，不能伪装成第 0 页第 0 行。
func TestFactDirFromRowWithoutSourceStaysUnknown(t *testing.T) {
	back := factDirFromRow(&FactDirRow{Label: "货币资金", MappingStatus: "unmapped"})
	if !back.Source().IsZero() {
		t.Fatalf("source = %+v, want zero", back.Source())
	}
}

// 指纹要跟着来源信息一起落库：它只在「下次上传时比对」这一个场合用得到，
// 丢了就只能靠文件名猜，而文件名恰恰是最不可靠的线索。
func TestReportRowRoundTripsChecksum(t *testing.T) {
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	r, err := domain.NewReport(
		domain.NewReportId("r-cs"), "user-1", "2024年度报告",
		domain.Source{Filename: "a.pdf", Checksum: domain.Checksum([]byte("bytes"))},
		domain.CompanyInfo{}, now,
	)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	row := reportToRow(r)
	if row.SourceChecksum == "" {
		t.Fatal("checksum must be persisted on the row")
	}
	back, err := reportFromRow(row, nil)
	if err != nil {
		t.Fatalf("from row: %v", err)
	}
	if back.Source().Checksum != row.SourceChecksum {
		t.Fatalf("rehydrated checksum = %q, want %q", back.Source().Checksum, row.SourceChecksum)
	}
	// 老报告没有指纹：读出来就是空串，去重时按「无法比较」处理。
	legacy, err := reportFromRow(&ReportRow{ID: "r-legacy", Status: string(domain.StatusUploaded)}, nil)
	if err != nil {
		t.Fatalf("from legacy row: %v", err)
	}
	if legacy.Source().Checksum != "" {
		t.Fatalf("legacy checksum = %q, want empty", legacy.Source().Checksum)
	}
}
