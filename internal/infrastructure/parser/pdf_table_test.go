package parser

import (
	"testing"

	"github.com/ledongthuc/pdf"

	"github.com/walry/ledger/internal/domain/report"
)

type testCell struct {
	x    float64
	text string
}

type testRow struct {
	y     float64
	cells []testCell
}

// fakePage 用坐标构造页面内容；同一单元格只给一个片段（解析库对中文年报常这样给）。
func fakePage(rows ...testRow) pdf.Content {
	out := pdf.Content{}
	for _, row := range rows {
		for _, c := range row.cells {
			out.Text = append(out.Text, pdf.Text{
				Font: "SimSun", FontSize: 9, X: c.x, Y: row.y, S: c.text,
			})
		}
	}
	return out
}

func balanceSheetPage() pdf.Content {
	return fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并资产负债表"}}},
		testRow{y: 680, cells: []testCell{{60, "编制单位：宜宾五粮液股份有限公司"}, {300, "2024 年 12 月 31 日"}, {470, "单位：元"}}},
		testRow{y: 650, cells: []testCell{{60, "项目"}, {320, "期末余额"}, {480, "期初余额"}}},
		testRow{y: 630, cells: []testCell{{60, "货币资金"}, {300, "127,398,915,484.11"}, {460, "115,456,300,910.64"}}},
		testRow{y: 610, cells: []testCell{{60, "应收账款"}, {310, "37,346,561.95"}, {470, "42,647,461.48"}}},
		testRow{y: 590, cells: []testCell{{60, "存货"}, {300, "8,000,000,000.00"}, {460, "7,000,000,000.00"}}},
		testRow{y: 570, cells: []testCell{{60, "资产总计"}, {290, "100,000,000,000.00"}, {450, "90,000,000,000.00"}}},
	)
}

func TestExtractPDFRowsClustersAndSplitsCells(t *testing.T) {
	rows := extractPDFRows(balanceSheetPage())
	if len(rows) != 7 {
		t.Fatalf("rows = %d, want 7", len(rows))
	}
	if got := rows[3].cells[0].text; got != "货币资金" {
		t.Fatalf("first cell = %q, want 货币资金", got)
	}
	if len(rows[3].cells) != 3 {
		t.Fatalf("cells = %d, want 3", len(rows[3].cells))
	}
}

func TestExtractPageTablesBuildsStatementTable(t *testing.T) {
	tables, layout := extractPageTables(balanceSheetPage(), 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	tb := tables[0]
	if tb.Caption() != "合并资产负债表" {
		t.Fatalf("caption = %q", tb.Caption())
	}
	if got := tb.Headers(); len(got) != 3 || got[1] != "期末余额" || got[2] != "期初余额" {
		t.Fatalf("headers = %v", got)
	}
	rows := tb.Rows()
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4", len(rows))
	}
	if rows[0][0] != "货币资金" || rows[0][1] != "127,398,915,484.11" || rows[0][2] != "115,456,300,910.64" {
		t.Fatalf("first row = %v", rows[0])
	}
	if layout == nil || layout.caption != "合并资产负债表" {
		t.Fatalf("layout = %+v", layout)
	}
	// 页码必须跟着表格走：抽取出的每一行都要能回溯到源文件的第几页。
	if tb.Page() != 1 {
		t.Fatalf("page = %d, want 1", tb.Page())
	}
}

// 页码是「源文件里的页码」，不是页切片的下标：空页会被跳过，两者会错位。
// 这里直接用第 7 页构造，确认参数一路传到了 Table 上。
func TestExtractPageTablesKeepsPageNumber(t *testing.T) {
	tables, _ := extractPageTables(balanceSheetPage(), 7, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	if got := tables[0].Page(); got != 7 {
		t.Fatalf("page = %d, want 7", got)
	}
}

// 表头单元格被拆开（「2024 年度」→「2024」「年度」）时，列必须按数据位置还原，
// 不能按表头边界切分，否则金额会落到空列上。
func TestExtractPageTablesHandlesSplitHeaderCells(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并利润表"}}},
		testRow{y: 650, cells: []testCell{{60, "项目"}, {300, "2024"}, {330, "年度"}, {470, "2023"}, {500, "年度"}}},
		testRow{y: 630, cells: []testCell{{60, "营业总收入"}, {290, "89,175,178,322.70"}, {460, "83,272,067,317.19"}}},
		testRow{y: 610, cells: []testCell{{60, "营业成本"}, {300, "20,461,423,083.74"}, {470, "20,157,143,952.21"}}},
		testRow{y: 590, cells: []testCell{{60, "净利润"}, {300, "33,193,460,484.32"}, {470, "30,000,000,000.00"}}},
	)
	tables, _ := extractPageTables(page, 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	tb := tables[0]
	if len(tb.Headers()) != 3 {
		t.Fatalf("headers = %v, want 3 columns", tb.Headers())
	}
	for _, row := range tb.Rows() {
		if row[1] == "" || row[2] == "" {
			t.Fatalf("row lost an amount: %v", row)
		}
	}
}

func TestExtractPageTablesSkipsTextOnlyPages(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "第一节 重要提示"}}},
		testRow{y: 680, cells: []testCell{{60, "本公司董事会保证本报告所载资料不存在任何虚假记载。"}}},
		testRow{y: 660, cells: []testCell{{60, "公司负责人、主管会计工作负责人声明。"}}},
	)
	if tables, _ := extractPageTables(page, 1, nil); len(tables) != 0 {
		t.Fatalf("tables = %d, want 0", len(tables))
	}
}

func TestPDFStatementTitle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"合并资产负债表", "合并资产负债表"},
		{"母公司利润表", "母公司利润表"},
		{"合并 现金流量表", "合并现金流量表"},
		{"1、合并资产负债表", "合并资产负债表"},
		{"合并资产负债表（续）", "合并资产负债表"},
		{"（ 5 ）期末公司已背书或贴现且在资产负债表日尚未到期的应收款项融资", ""},
		{"本公司不存在需要披露的其他资产负债表日后事项。", ""},
		{"第十节 财务报告", ""},
	}
	for _, c := range cases {
		if got := pdfStatementTitle(c.in); got != c.want {
			t.Errorf("pdfStatementTitle(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 续页没有标题、也没有表头时，应并入同一张报表的章节。
func TestBuildSectionsMergesContinuationPages(t *testing.T) {
	first := balanceSheetPage()
	firstTables, layout := extractPageTables(first, 1, nil)
	second := fakePage(
		testRow{y: 700, cells: []testCell{{60, "其他流动资产"}, {300, "1,000,000.00"}, {460, "2,000,000.00"}}},
		testRow{y: 680, cells: []testCell{{60, "流动资产合计"}, {300, "3,000,000.00"}, {460, "4,000,000.00"}}},
		testRow{y: 660, cells: []testCell{{60, "非流动资产合计"}, {300, "5,000,000.00"}, {460, "6,000,000.00"}}},
	)
	secondTables, _ := extractPageTables(second, 2, layout)

	sections := buildSections([]pdfPage{
		{text: "合并资产负债表\n", tables: firstTables},
		{text: "", tables: secondTables},
	})

	var withTables []report.ParsedSection
	for _, s := range sections {
		if len(s.Tables) > 0 {
			withTables = append(withTables, s)
		}
	}
	if len(withTables) != 1 {
		t.Fatalf("table sections = %d, want 1", len(withTables))
	}
	if withTables[0].Title != "合并资产负债表" {
		t.Fatalf("title = %q", withTables[0].Title)
	}
	if len(withTables[0].Tables) != 2 {
		t.Fatalf("tables in section = %d, want 2", len(withTables[0].Tables))
	}
}

// 无法识别报表名的表格单独成节，不能混进三大报表。
func TestBuildSectionsIsolatesUncaptionedTables(t *testing.T) {
	sections := []report.ParsedSection{
		{Type: report.SectionTable, Title: "合并资产负债表", Tables: []report.Table{
			report.NewTable("合并资产负债表", []string{"项目", "期末余额"}, [][]string{{"货币资金", "1"}}),
		}},
	}
	other := report.NewTable("", []string{"项目", "金额1"}, [][]string{{"甲方", "1"}, {"乙方", "2"}})
	sections = attachTable(sections, other, "")
	sections = attachTable(sections, other, "")

	if len(sections[0].Tables) != 1 {
		t.Fatalf("statement tables = %d, want 1", len(sections[0].Tables))
	}
	if len(sections) != 2 || len(sections[1].Tables) != 2 {
		t.Fatalf("uncaptioned section not isolated: %+v", sections)
	}
}

// 「2024 年度」在真实年报里常是两段首尾相接的文字（间隙 2.4pt），且数值列右对齐，
// 表头中心会落在数据列左边界之外。两处都要处理，否则「2024」会被吞进标签列。
func TestExtractPageTablesMergesAdjacentHeaderFragments(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "3、合并利润表"}}},
		testRow{y: 690, cells: []testCell{{502, "单位：元"}}},
		testRow{y: 650, cells: []testCell{{133, "项目"}, {284, "2024"}, {304.6, "年度"}, {444.8, "2023"}, {465.2, "年度"}}},
		testRow{y: 630, cells: []testCell{{67, "一、营业总收入"}, {301.8, "89,175,178,322.70"}, {462.3, "83,272,067,317.19"}}},
		testRow{y: 610, cells: []testCell{{67, "其中：营业收入"}, {301.8, "89,175,178,322.70"}, {462.3, "83,272,067,317.19"}}},
		testRow{y: 590, cells: []testCell{{67, "营业成本"}, {301.8, "20,461,423,083.74"}, {462.3, "20,157,143,952.21"}}},
	)
	tables, _ := extractPageTables(page, 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	tb := tables[0]
	want := []string{"项目", "2024年度", "2023年度"}
	got := tb.Headers()
	if len(got) != len(want) {
		t.Fatalf("headers = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("headers = %v, want %v", got, want)
		}
	}
	rows := tb.Rows()
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if rows[0][0] != "一、营业总收入" || rows[0][1] != "89,175,178,322.70" || rows[0][2] != "83,272,067,317.19" {
		t.Fatalf("first row = %v", rows[0])
	}
}

// 报表标题行必须断开表格块：否则上一张表的续页会把下一张表的标题吞进块里，
// 后面整张报表都归不到标题上（真实年报里「资产负债表」尾部紧跟「利润表」很常见）。
func TestExtractPageTablesSplitsBlocksAtStatementTitle(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并资产负债表"}}},
		testRow{y: 680, cells: []testCell{{60, "项目"}, {320, "期末余额"}, {480, "期初余额"}}},
		testRow{y: 660, cells: []testCell{{60, "货币资金"}, {300, "1,234.00"}, {460, "1,000.00"}}},
		testRow{y: 640, cells: []testCell{{60, "应收账款"}, {300, "2,234.00"}, {460, "2,000.00"}}},
		testRow{y: 620, cells: []testCell{{60, "存货"}, {300, "3,234.00"}, {460, "3,000.00"}}},
		testRow{y: 600, cells: []testCell{{56.7, "3、合并利润表"}}},
		testRow{y: 580, cells: []testCell{{60, "项目"}, {300, "2024年度"}, {460, "2023年度"}}},
		testRow{y: 560, cells: []testCell{{60, "营业总收入"}, {300, "89,175,178,322.70"}, {460, "83,272,067,317.19"}}},
		testRow{y: 540, cells: []testCell{{60, "营业成本"}, {300, "20,461,423,083.74"}, {460, "20,157,143,952.21"}}},
		testRow{y: 520, cells: []testCell{{60, "净利润"}, {300, "33,193,460,484.32"}, {460, "31,520,777,582.15"}}},
	)
	tables, _ := extractPageTables(page, 1, nil)
	if len(tables) != 2 {
		t.Fatalf("tables = %d, want 2", len(tables))
	}
	if got := tables[0].Caption(); got != "合并资产负债表" {
		t.Fatalf("first caption = %q", got)
	}
	if got := tables[1].Caption(); got != "合并利润表" {
		t.Fatalf("second caption = %q", got)
	}
}

// 块太小被丢弃时，它识别到的标题与列布局仍要留给下一页：
// 报表首页常常只有表头和一两行数据，续页必须继承这张报表的标题而不是上一张的。
func TestExtractPageTablesKeepsLayoutOfDroppedBlock(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并资产负债表"}}},
		testRow{y: 680, cells: []testCell{{60, "项目"}, {320, "期末余额"}, {480, "期初余额"}}},
		testRow{y: 660, cells: []testCell{{60, "货币资金"}, {300, "1,234.00"}, {460, "1,000.00"}}},
		testRow{y: 640, cells: []testCell{{60, "应收账款"}, {300, "2,234.00"}, {460, "2,000.00"}}},
		testRow{y: 620, cells: []testCell{{60, "存货"}, {300, "3,234.00"}, {460, "3,000.00"}}},
		testRow{y: 400, cells: []testCell{{56.7, "母公司资产负债表"}}},
		testRow{y: 380, cells: []testCell{{60, "项目"}, {320, "期末余额"}, {480, "期初余额"}}},
		testRow{y: 360, cells: []testCell{{60, "货币资金"}, {300, "1,234.00"}, {460, "1,000.00"}}},
	)
	tables, layout := extractPageTables(page, 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	if tables[0].Caption() != "合并资产负债表" {
		t.Fatalf("caption = %q", tables[0].Caption())
	}
	if layout == nil || layout.caption != "母公司资产负债表" {
		t.Fatalf("layout = %+v, want caption 母公司资产负债表", layout)
	}
}

// 中文长标签放不进标签列时会换到下一行，而金额行的基线又比标签低几 pt，
// 于是同一个单元格被拆成「标签前半 / 金额 / 标签后半」三行。
// 不还原的话，标签会被截成「投资收益（损失以“」，金额还会单独成一行。
func TestExtractPDFRowsMergesWrappedLabel(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并利润表"}}},
		testRow{y: 650, cells: []testCell{{60, "项目"}, {300, "2024年度"}, {460, "2023年度"}}},
		testRow{y: 630, cells: []testCell{{60, "营业总收入"}, {300, "89,175,178,322.70"}, {460, "83,272,067,317.19"}}},
		testRow{y: 612.7, cells: []testCell{{60, "1.持续经营净利润（净亏损以“－”"}}},
		testRow{y: 606.6, cells: []testCell{{300, "33,193,460,484.32"}, {460, "31,520,777,582.15"}}},
		testRow{y: 600.7, cells: []testCell{{60, "号填列）"}}},
		testRow{y: 583.4, cells: []testCell{{60, "2.少数股东损益"}, {300, "1,340,287,950.34"}, {460, "1,283,348,207.21"}}},
		testRow{y: 566.1, cells: []testCell{{60, "五、净利润"}, {300, "33,193,460,484.32"}, {460, "31,520,777,582.15"}}},
	)
	rows := extractPDFRows(page)
	if len(rows) != 6 {
		dump := make([]string, len(rows))
		for i, r := range rows {
			dump[i] = r.text()
		}
		t.Fatalf("rows = %d, want 6: %q", len(rows), dump)
	}
	const want = "1.持续经营净利润（净亏损以“－”号填列） 33,193,460,484.32 31,520,777,582.15"
	if got := rows[3].text(); got != want {
		t.Fatalf("merged row = %q, want %q", got, want)
	}
}

// 正常行距下的独立标签行（如「其他」）不能被当成换行碎片并进上一行。
func TestExtractPDFRowsKeepsStandaloneLabelRow(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并现金流量表"}}},
		testRow{y: 650, cells: []testCell{{60, "项目"}, {300, "本期发生额"}, {460, "上期发生额"}}},
		testRow{y: 630, cells: []testCell{{60, "收到的税费返还"}, {300, "1,000.00"}, {460, "2,000.00"}}},
		testRow{y: 612.7, cells: []testCell{{60, "经营活动现金流入小计"}, {300, "3,000.00"}, {460, "4,000.00"}}},
		testRow{y: 595.4, cells: []testCell{{60, "其他"}}},
		testRow{y: 578.1, cells: []testCell{{60, "经营活动产生的现金流量净额"}, {300, "5,000.00"}, {460, "6,000.00"}}},
	)
	rows := extractPDFRows(page)
	if len(rows) != 6 {
		t.Fatalf("rows = %d, want 6", len(rows))
	}
	if got := rows[4].text(); got != "其他" {
		t.Fatalf("row = %q, want 其他", got)
	}
}

// 同一单元格的文字被字距拆成几段时（引号、括号处），要按顺序接回去。
func TestExtractPageTablesJoinsSplitLabelCells(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{60, "合并利润表"}}},
		testRow{y: 650, cells: []testCell{{60, "项目"}, {300, "本期发生额"}, {460, "上期发生额"}}},
		testRow{y: 630, cells: []testCell{{60, "营业总收入"}, {300, "89,175,178,322.70"}, {460, "83,272,067,317.19"}}},
		testRow{y: 612.7, cells: []testCell{{60, "信用减值损失（损失以“"}, {100, "-”"}, {110, "号填列）"}, {300, "-1,309,307.48"}, {460, "-772,191.29"}}},
		testRow{y: 595.4, cells: []testCell{{60, "资产减值损失（损失以“"}, {100, "-”"}, {110, "号填列）"}, {300, "1,665,749.10"}, {460, "-3,932,827.97"}}},
		testRow{y: 578.1, cells: []testCell{{60, "资产处置收益（损失以“"}, {100, "-”"}, {110, "号填列）"}, {300, "-3,356,759.80"}, {460, "1,272,004.07"}}},
	)
	tables, _ := extractPageTables(page, 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	rows := tables[0].Rows()
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4: %v", len(rows), rows)
	}
	if rows[1][0] != "信用减值损失（损失以“-”号填列）" {
		t.Fatalf("label = %q", rows[1][0])
	}
	if rows[1][1] != "-1,309,307.48" || rows[1][2] != "-772,191.29" {
		t.Fatalf("row = %v", rows[1])
	}
}

// 含附注列的资产负债表：附注编号（「五、」「32」）落在标签列，而字符流顺序又不等于
// 版面顺序（编号常排在标签之前）。标签必须还原成科目名，附注编号不能被当成标签。
func TestExtractPageTablesDropsNoteColumnFromLabels(t *testing.T) {
	page := fakePage(
		testRow{y: 700, cells: []testCell{{248.4, "合并资产负债表"}}},
		testRow{y: 680, cells: []testCell{
			{117.6, "项"}, {131.0, "目"}, {251.2, "附注"},
			{330.2, "2025"}, {350.2, "年"}, {361.4, "12"}, {372.4, "月"}, {383.6, "31"}, {394.6, "日"},
			{458.6, "2025"}, {478.6, "年"}, {489.8, "1"}, {496.2, "月"}, {507.6, "1"}, {514.0, "日"},
		}},
		// 编号排在标签之前：不按 X 排序就会拼成「1货币资金」。
		testRow{y: 660, cells: []testCell{{266.9, "1"}, {56.9, "货币资金"}, {248.9, "五、"}, {351.8, "110,553,006,650.89"}, {475.8, "113,900,461,797.94"}}},
		// 两位编号：整块落在标签列，不能被当成标签。
		testRow{y: 645, cells: []testCell{{264.6, "10"}, {56.9, "存货"}, {246.6, "五、"}, {355.9, "28,183,464,259.53"}, {479.9, "27,910,910,515.55"}}},
		// 编号与标签中的数字拆成两格，且数字是 2 位数值：不能顶掉标签。
		testRow{y: 630, cells: []testCell{{57.0, "应付票据"}, {254.0, "五、"}, {272.0, "32"}, {356.5, "15,544,348,535.69"}, {479.9, "14,479,000,765.12"}}},
	)
	tables, _ := extractPageTables(page, 1, nil)
	if len(tables) != 1 {
		t.Fatalf("tables = %d, want 1", len(tables))
	}
	tb := tables[0]
	wantHeaders := []string{"项目", "2025年12月31日", "2025年1月1日"}
	if got := tb.Headers(); len(got) != len(wantHeaders) {
		t.Fatalf("headers = %v, want %v", got, wantHeaders)
	} else {
		for i := range wantHeaders {
			if got[i] != wantHeaders[i] {
				t.Fatalf("headers = %v, want %v", got, wantHeaders)
			}
		}
	}
	wantLabels := []string{"货币资金", "存货", "应付票据"}
	rows := tb.Rows()
	if len(rows) != len(wantLabels) {
		t.Fatalf("rows = %d, want %d: %v", len(rows), len(wantLabels), rows)
	}
	for i, want := range wantLabels {
		if rows[i][0] != want {
			t.Fatalf("row %d label = %q, want %q", i, rows[i][0], want)
		}
	}
	if rows[0][1] != "110,553,006,650.89" || rows[0][2] != "113,900,461,797.94" {
		t.Fatalf("row 0 amounts = %v", rows[0])
	}
}

