package extractor

import (
	"context"
	"testing"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

func TestRuleExtractorFromTablesAndNotes(t *testing.T) {
	balance := report.NewSection(report.NewSectionId("s1"), report.SectionTable, "资产负债表", 1, 0)
	balance.AddTable(report.NewTable("资产负债表",
		[]string{"项目", "期末余额", "期初余额"},
		[][]string{
			{"货币资金", "1,234.56", "1,000.00"},
			{"流动资产合计", "2,000.00", "1,500.00"},
		},
	))
	income := report.NewSection(report.NewSectionId("s2"), report.SectionTable, "利润表", 1, 1)
	income.AddTable(report.NewTable("利润表",
		[]string{"项目", "本期金额", "上期金额"},
		[][]string{{"营业收入", "10,000", "8,000"}},
	))
	cash := report.NewSection(report.NewSectionId("s3"), report.SectionTable, "现金流量表", 1, 2)
	cash.AddTable(report.NewTable("现金流量表",
		[]string{"项目", "本期金额", "上期金额"},
		[][]string{{"经营活动产生的现金流量净额", "(100.00)", "200.00"}},
	))
	notes := report.NewSection(report.NewSectionId("s4"), report.SectionNote, "财务报表附注", 1, 3)
	notes.SetContent("一、公司基本情况\n公司成立于 2000 年。\n二、重要会计政策\n执行企业会计准则。")

	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "资产负债表\n利润表\n现金流量表\n财务报表附注",
		Sections: []*report.Section{balance, income, cash, notes},
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 3 {
		t.Fatalf("expected 3 statements, got %d: %+v", len(result.Statements), result.Statements)
	}

	bs := result.Statements[0]
	if bs.Kind != report.StatementBalanceSheet || bs.Columns[0] != "期末余额" {
		t.Fatalf("unexpected balance sheet: %+v", bs)
	}
	if len(bs.Items) != 2 || bs.Items[0].Current == nil || *bs.Items[0].Current != 1234.56 {
		t.Fatalf("unexpected balance items: %+v", bs.Items)
	}
	if !bs.Items[1].IsTotal {
		t.Fatalf("expected total row: %+v", bs.Items[1])
	}

	cf := result.Statements[2]
	if cf.Items[0].Current == nil || *cf.Items[0].Current != -100 {
		t.Fatalf("expected parenthesized negative amount, got %+v", cf.Items[0])
	}
	if len(result.Notes) != 2 {
		t.Fatalf("expected 2 notes, got %d: %+v", len(result.Notes), result.Notes)
	}
}

func TestRuleExtractorFromText(t *testing.T) {
	text := "合并利润表\n项目 本期金额 上期金额\n营业收入 10,000.00 8,000.00\n营业成本 6,000.00 5,000.00\n净利润 2,000.00 1,500.00\n"
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{RawText: text})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %+v", result.Statements)
	}
	stmt := result.Statements[0]
	if stmt.Kind != report.StatementIncome || len(stmt.Items) != 3 {
		t.Fatalf("unexpected statement: %+v", stmt)
	}
	if stmt.Items[0].Current == nil || *stmt.Items[0].Current != 10000 {
		t.Fatalf("unexpected amount: %+v", stmt.Items[0])
	}
}

func TestRuleExtractorDetectsCompanyMeta(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantCode    string
		wantCompany string
		wantPeriod  bool
	}{
		{
			name:        "labeled stock code and company name",
			raw:         "贵州茅台酒股份有限公司\n2024年年度报告\n股票代码：600519\n股票简称：贵州茅台\n公司名称：贵州茅台酒股份有限公司",
			wantCode:    "600519",
			wantCompany: "贵州茅台酒股份有限公司",
			wantPeriod:  true,
		},
		{
			name:        "securities code",
			raw:         "招商银行股份有限公司\n2023年年度报告\n证券代码：600036\n公司名称：招商银行股份有限公司",
			wantCode:    "600036",
			wantCompany: "招商银行股份有限公司",
			wantPeriod:  true,
		},
		{
			name:        "company name without label",
			raw:         "中国平安保险（集团）股份有限公司\n2023年年度报告",
			wantCompany: "中国平安保险（集团）股份有限公司",
			wantPeriod:  true,
		},
		{
			name: "no company metadata",
			raw:  "利润表\n营业收入 100.00",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{RawText: tc.raw})
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if result.Company.StockCode != tc.wantCode {
				t.Errorf("stock code = %q, want %q", result.Company.StockCode, tc.wantCode)
			}
			if result.Company.CompanyName != tc.wantCompany {
				t.Errorf("company name = %q, want %q", result.Company.CompanyName, tc.wantCompany)
			}
			if tc.wantPeriod && result.Company.Period == "" {
				t.Error("expected a detected period")
			}
			if tc.wantCompany != "" && result.Company.Currency != "CNY" {
				t.Errorf("currency = %q, want CNY", result.Company.Currency)
			}
		})
	}
}

func TestDetectUnitIgnoresPreparer(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "preparer shown before the real unit",
			text: "编制单位：宜宾五粮液股份有限公司    2024 年 12 月 31 日    单位：元",
			want: "元",
		},
		{
			name: "ten thousand yuan",
			text: "单位：万元",
			want: "万元",
		},
		{
			name: "only preparer",
			text: "编制单位：宜宾五粮液股份有限公司",
			want: "元",
		},
		{
			name: "unit without colon",
			text: "金额单位万元",
			want: "万元",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectUnit(tc.text); got != tc.want {
				t.Fatalf("detectUnit(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

// 解析器把附注列并进标签列时，标签会变成「10」「2025」这种纯数字。
// 这类行没有科目名，必须丢掉；粘在科目名前的附注号（「1货币资金」）要剥掉。
func TestRuleExtractorDropsNumericLabels(t *testing.T) {
	balance := report.NewSection(report.NewSectionId("s1"), report.SectionTable, "资产负债表", 1, 0)
	balance.AddTable(report.NewTable("资产负债表",
		[]string{"项目", "2025年12月31日", "2025年1月1日"},
		[][]string{
			{"2025", "12", "2025"},
			{"10", "28,183,464,259.53", "27,910,910,515.55"},
			{"1货币资金", "110,553,006,650.89", "113,900,461,797.94"},
			{"流动资产合计", "250,943,551,897.43", "224,802,908,651.88"},
		},
	))
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "资产负债表",
		Sections: []*report.Section{balance},
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("statements = %d, want 1", len(result.Statements))
	}
	items := result.Statements[0].Items
	labels := make([]string, 0, len(items))
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	want := []string{"货币资金", "流动资产合计"}
	if len(labels) != len(want) {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Fatalf("labels = %v, want %v", labels, want)
		}
	}
	if items[0].Current == nil || *items[0].Current != 110553006650.89 {
		t.Fatalf("货币资金 value = %+v", items[0])
	}
}

// 每一行都要带着「从哪读出来的」：页码、表名、源表行号、原始行文本。
// 详情页上一个数字若没有这四样，校对的人只能拿科目名去 PDF 里翻。
func TestRuleExtractorRecordsRowSource(t *testing.T) {
	balance := report.NewSection(report.NewSectionId("s1"), report.SectionTable, "合并资产负债表", 1, 0)
	balance.AddTable(report.NewTableAt(86, "合并资产负债表",
		[]string{"项目", "期末余额", "期初余额"},
		[][]string{
			{"货币资金", "1,234.56", "1,000.00"},
			{"其中：库存现金", "12.00", ""},
		},
	))
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "合并资产负债表",
		Sections: []*report.Section{balance},
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("statements = %d, want 1", len(result.Statements))
	}
	items := result.Statements[0].Items
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0]
	if first.SourcePage != 86 || first.SourceTable != "合并资产负债表" {
		t.Fatalf("source page/table = %d / %q", first.SourcePage, first.SourceTable)
	}
	if first.SourceRow != 1 {
		t.Fatalf("source row = %d, want 1", first.SourceRow)
	}
	if first.SourceText != "货币资金 | 1,234.56 | 1,000.00" {
		t.Fatalf("source text = %q", first.SourceText)
	}
	// 行号是源表里的位置，不是抽取后的下标：中间丢行也不能错位。
	if items[1].SourceRow != 2 || items[1].SourceText != "其中：库存现金 | 12.00" {
		t.Fatalf("second source = row %d %q", items[1].SourceRow, items[1].SourceText)
	}
}

// 纯文本抽取没有页码和表格，但原文那一行仍要留下：至少能让人在原文里搜到。
func TestRuleExtractorRecordsSourceTextForPlainText(t *testing.T) {
	text := "合并资产负债表\n货币资金 1,234.56 1,000.00\n资产总计 2,000.00 1,500.00\n"
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{RawText: text})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("statements = %d, want 1", len(result.Statements))
	}
	first := result.Statements[0].Items[0]
	if first.SourcePage != 0 || first.SourceTable != "" || first.SourceRow != 0 {
		t.Fatalf("plain text must not invent a locator: %d / %q / %d", first.SourcePage, first.SourceTable, first.SourceRow)
	}
	if first.SourceText == "" {
		t.Fatal("plain text should keep the original line")
	}
}
