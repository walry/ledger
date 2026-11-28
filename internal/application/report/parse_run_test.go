package report

import (
	"context"
	"errors"
	"testing"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
)

// 本文件覆盖「抽取结果 → ParseRun」的翻译，以及这条唯一的落库路径。
// 取舍的验证点不是「写得对」，而是「写错了会怎样」——单位、期间、空值三态
// 一旦错，指标全错且不报错，所以逐条钉住。

type fakePeriodRepo struct {
	next   int64
	labels []string
	err    error
}

func (f *fakePeriodRepo) Ensure(_ context.Context, p reportdomain.Period) (reportdomain.Period, error) {
	if f.err != nil {
		return reportdomain.Period{}, f.err
	}
	f.next++
	f.labels = append(f.labels, p.Label())
	return p.WithID(f.next), nil
}

type fakeRunRepo struct {
	saved    []*reportdomain.ParseRun
	revision int
	saveErr  error
}

func (f *fakeRunRepo) SaveRun(_ context.Context, run *reportdomain.ParseRun) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, run)
	return nil
}

func (f *fakeRunRepo) FindLatest(context.Context, reportdomain.ReportId) (*reportdomain.ParseRun, error) {
	return nil, reportdomain.ErrRunNotFound
}

func (f *fakeRunRepo) FindByRevision(context.Context, reportdomain.ReportId, int) (*reportdomain.ParseRun, error) {
	return nil, reportdomain.ErrRunNotFound
}

func (f *fakeRunRepo) ListByReport(context.Context, reportdomain.ReportId) ([]*reportdomain.ParseRun, error) {
	return nil, nil
}

func (f *fakeRunRepo) NextRevision(context.Context, reportdomain.ReportId) (int, error) {
	if f.revision <= 0 {
		return 1, nil
	}
	return f.revision, nil
}

type fakeCatalog struct{ accounts []coadomain.Account }

func (c fakeCatalog) Accounts() []coadomain.Account { return c.accounts }

func (c fakeCatalog) Lookup(code string) (coadomain.Account, bool) {
	for _, a := range c.accounts {
		if a.Code == code {
			return a, true
		}
	}
	return coadomain.Account{}, false
}

func testCatalog() fakeCatalog {
	return fakeCatalog{accounts: []coadomain.Account{
		{Code: "BS.CA.CASH", Name: "货币资金"},
		{Code: "IS.REV.OPERATING", Name: "营业收入"},
		{Code: "IS.PROFIT.NET", Name: "净利润"},
		{Code: "IS.EPS.BASIC", Name: "基本每股收益"},
	}}
}

func testOwner() ddd.OwnerID { return ddd.NewOwnerID("u1") }

// incomeExtraction 造一张「万元」口径的利润表：两列期间 + 一行每股收益，
// 正好覆盖单位换算、列 → 期间、非金额类科目不随单位放缩三种情形。
func incomeExtraction(t *testing.T) reportservice.ExtractionResult {
	t.Helper()
	return reportservice.ExtractionResult{
		Method: "rule",
		Statements: []reportservice.ExtractedStatement{{
			Kind:     reportdomain.StatementIncome,
			Scope:    reportdomain.ScopeConsolidated,
			Title:    "合并利润表",
			Period:   "2024年度",
			Currency: "CNY",
			Unit:     "万元",
			Columns:  []string{"2024年度", "2023年度"},
			Items: []reportservice.ExtractedItem{
				{Label: "一、营业总收入：", Level: 0, SortOrder: 0},
				{Label: "营业收入", Level: 1, SortOrder: 1, Current: f64(1200), Prior: f64(1000)},
				{Label: "净利润", Level: 1, SortOrder: 2, Current: f64(300), PriorText: "-"},
				{Label: "基本每股收益", Level: 1, SortOrder: 3, Current: f64(1.5), Prior: f64(1.2)},
			},
		}},
		Notes: []reportservice.ExtractedNote{{NoteNo: "一", Title: "公司基本情况", Content: "正文"}},
	}
}

// cashFlowWithoutPeriod 复刻真实年报里常见的一种现金流量表：期间为空、
// 表头只有「金额1 / 上期金额」，两个列头都不是日期。
func cashFlowWithoutPeriod() reportservice.ExtractedStatement {
	return reportservice.ExtractedStatement{
		Kind:     reportdomain.StatementCashFlow,
		Scope:    reportdomain.ScopeConsolidated,
		Title:    "合并现金流量表",
		Currency: "CNY",
		Unit:     "元",
		Columns:  []string{"金额1", "上期金额"},
		Items: []reportservice.ExtractedItem{
			{Label: "经营活动产生的现金流量净额", Level: 1, SortOrder: 0, Current: f64(46383), Prior: f64(40000)},
			{Label: "购建固定资产、无形资产和其他长期资产支付的现金", Level: 1, SortOrder: 1, Current: f64(1717), Prior: f64(1500)},
		},
	}
}

func TestParseRunBuilderTranslatesExtraction(t *testing.T) {
	periods := &fakePeriodRepo{}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	run, skipped, err := newParseRunBuilder(periods, testCatalog(), &seqIDs{}).
		build(context.Background(), reportdomain.NewReportId("r1"), testOwner(), 3, "rule", "",
			incomeExtraction(t), now)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("unexpected skipped statements: %v", skipped)
	}
	if run.Revision() != 3 || run.Status() != reportdomain.RunSucceeded {
		t.Fatalf("unexpected run header: revision=%d status=%s", run.Revision(), run.Status())
	}
	stmt, ok := run.Statement(reportdomain.StatementIncome, reportdomain.ScopeConsolidated)
	if !ok {
		t.Fatal("income statement missing from run")
	}
	if stmt.UnitFactor() != 1e4 {
		t.Fatalf("unit factor = %v, want 1e4", stmt.UnitFactor())
	}
	cur, ok := stmt.CurrentPeriod()
	if !ok || cur.Label() != "FY2024" {
		t.Fatalf("current period = %s ok=%v, want FY2024", cur.Label(), ok)
	}
	prior, ok := stmt.PriorPeriod()
	if !ok || prior.Label() != "FY2023" {
		t.Fatalf("prior period = %s ok=%v, want FY2023", prior.Label(), ok)
	}
	// 金额换算到元，每股收益不换算：两者混用的报告在旧模型里根本无从区分。
	if got := factValue(t, stmt, "IS.REV.OPERATING", cur.ID()); got != 1200*1e4 {
		t.Fatalf("revenue current = %v, want %v", got, 1200*1e4)
	}
	if got := factValue(t, stmt, "IS.REV.OPERATING", prior.ID()); got != 1000*1e4 {
		t.Fatalf("revenue prior = %v, want %v", got, 1000*1e4)
	}
	if got := factValue(t, stmt, "IS.EPS.BASIC", cur.ID()); got != 1.5 {
		t.Fatalf("eps current = %v, want 1.5", got)
	}
	// 「-」是三态里的 dash：报表明确说没有，不是我们没读出来。
	fact := findFact(t, stmt, "IS.PROFIT.NET", prior.ID())
	if fact.HasValue() {
		t.Fatalf("expected null fact for dash cell, got %v", *fact.Value())
	}
	if fact.NullReason() != reportdomain.NullDash {
		t.Fatalf("null reason = %q, want dash", fact.NullReason())
	}
}

func TestParseRunBuilderCarriesNotes(t *testing.T) {
	// 附注挂 run 而不是报告：重解析产生新 run，旧 run 的附注原样留着。
	run, _, err := newParseRunBuilder(&fakePeriodRepo{}, testCatalog(), &seqIDs{}).build(
		context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
		incomeExtraction(t), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	notes := run.Notes()
	if len(notes) != 1 {
		t.Fatalf("notes = %d, want 1", len(notes))
	}
	if notes[0].RunID() != run.ID() || notes[0].ReportID() != run.ReportID() {
		t.Fatalf("note is not attached to the run: run=%s note.run=%s", run.ID(), notes[0].RunID())
	}
}

func TestParseRunBuilderMarksSectionRows(t *testing.T) {
	run, _, err := newParseRunBuilder(&fakePeriodRepo{}, testCatalog(), &seqIDs{}).build(
		context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
		incomeExtraction(t), time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	stmt, _ := run.Statement(reportdomain.StatementIncome, reportdomain.ScopeConsolidated)
	section := findRow(t, stmt, 0)
	if section.Mapping().Status() != reportdomain.MappingSection {
		t.Fatalf("section row status = %q, want section", section.Mapping().Status())
	}
	for _, fact := range stmt.Facts() {
		if fact.SortOrder() == 0 {
			t.Fatal("section row must not produce facts")
		}
	}
	if len(run.Checks()) == 0 {
		t.Fatal("expected checks to be recorded with the run")
	}
}

func TestParseRunBuilderKeepsExtraColumns(t *testing.T) {
	in := incomeExtraction(t)
	in.Statements[0].Unit = "元"
	in.Statements[0].Columns = []string{"2024年度", "2023年度", "2024年1-9月"}

	run, _, err := newParseRunBuilder(&fakePeriodRepo{}, testCatalog(), &seqIDs{}).build(
		context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
		in, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	parsed, _ := run.Statement(reportdomain.StatementIncome, reportdomain.ScopeConsolidated)
	extra := parsed.ExtraColumns()
	if len(extra) != 1 || extra[0] != "2024年1-9月" {
		t.Fatalf("extra columns = %v, want [2024年1-9月]", extra)
	}
}

func TestParseRunBuilderSkipsUnparsableStatement(t *testing.T) {
	in := incomeExtraction(t)
	in.Statements = append([]reportservice.ExtractedStatement{cashFlowWithoutPeriod()}, in.Statements...)

	run, skipped, err := newParseRunBuilder(&fakePeriodRepo{}, testCatalog(), &seqIDs{}).build(
		context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
		in, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	// 一张表期间认不出来不该拖垮整次解析：跳过它，其余照写。
	if len(skipped) != 1 {
		t.Fatalf("skipped = %v, want 1 entry", skipped)
	}
	if _, ok := run.Statement(reportdomain.StatementCashFlow, reportdomain.ScopeConsolidated); ok {
		t.Fatal("unparsable statement should be dropped from the run")
	}
	if _, ok := run.Statement(reportdomain.StatementIncome, reportdomain.ScopeConsolidated); !ok {
		t.Fatal("parsable statement should still be written")
	}
}

func TestRunWriterFailsWhenUnwired(t *testing.T) {
	// 装配缺依赖不是「跳过」而是错误：M7 之后这是解析产物唯一的写路径，
	// 悄悄返回 nil 只会让报告显示「解析成功、三表为空」。
	w := newRunWriter(nil, nil, nil, &seqIDs{}, clock.Fixed(time.Now()), nil, nil)
	if err := w.save(context.Background(), reportdomain.NewReportId("r1"), testOwner(), "rule", incomeExtraction(t), "", ""); err == nil {
		t.Fatal("expected an error when the run storage is not wired")
	}
}

func TestRunWriterReturnsSaveFailure(t *testing.T) {
	runs := &fakeRunRepo{saveErr: errors.New("boom")}
	w := newRunWriter(&fakePeriodRepo{}, runs, testCatalog(), &seqIDs{},
		clock.Fixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), nil, nil)
	err := w.save(context.Background(), reportdomain.NewReportId("r1"), testOwner(), "rule", incomeExtraction(t), "", "")
	if err == nil {
		t.Fatal("expected the save failure to surface")
	}
	if len(runs.saved) != 0 {
		t.Fatalf("expected no saved run, got %d", len(runs.saved))
	}
}

func TestRunWriterPersistsRun(t *testing.T) {
	runs := &fakeRunRepo{revision: 2}
	periods := &fakePeriodRepo{}
	w := newRunWriter(periods, runs, testCatalog(), &seqIDs{},
		clock.Fixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), nil, nil)
	if err := w.save(context.Background(), reportdomain.NewReportId("r1"), testOwner(), "", incomeExtraction(t), "", ""); err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(runs.saved) != 1 {
		t.Fatalf("expected 1 saved run, got %d", len(runs.saved))
	}
	run := runs.saved[0]
	if run.Revision() != 2 {
		t.Fatalf("revision = %d, want 2", run.Revision())
	}
	// 抽取方式为空时按 rule 记，和旧 statement.method 的默认值保持一致。
	if run.Method() != "rule" {
		t.Fatalf("method = %q, want rule", run.Method())
	}
	if len(periods.labels) != 2 {
		t.Fatalf("ensured periods = %v, want 2", periods.labels)
	}
}

func f64(v float64) *float64 { return &v }

func findRow(t *testing.T, stmt *reportdomain.ParsedStatement, order int) *reportdomain.Row {
	t.Helper()
	row, ok := stmt.RowAt(order)
	if !ok {
		t.Fatalf("row %d missing", order)
	}
	return row
}

func findFact(t *testing.T, stmt *reportdomain.ParsedStatement, code string, periodID int64) reportdomain.Fact {
	t.Helper()
	for _, fact := range stmt.Facts() {
		if fact.AccountCode() == code && fact.PeriodID() == periodID {
			return fact
		}
	}
	t.Fatalf("fact %s/%d missing", code, periodID)
	return reportdomain.Fact{}
}

func factValue(t *testing.T, stmt *reportdomain.ParsedStatement, code string, periodID int64) float64 {
	t.Helper()
	fact := findFact(t, stmt, code, periodID)
	if fact.Value() == nil {
		t.Fatalf("fact %s/%d has no value", code, periodID)
	}
	return *fact.Value()
}

func TestParseRunBuilderDropsStatementWithoutPeriod(t *testing.T) {
	// 没有兜底期间时，认不出期间的表只能整张跳过——这是修正前的行为，
	// 也是这次要补的洞：现金流量表消失不会报错，只会让现金流指标静默变成缺科目。
	_, skipped, err := newParseRunBuilder(&fakePeriodRepo{}, testCatalog(), &seqIDs{}).build(
		context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
		reportservice.ExtractionResult{Statements: []reportservice.ExtractedStatement{cashFlowWithoutPeriod()}},
		time.Now(),
	)
	if err == nil {
		t.Fatalf("expected the run to be rejected when no statement has a period, got skipped=%v", skipped)
	}
}

func TestParseRunBuilderFallsBackToReportPeriod(t *testing.T) {
	periods := &fakePeriodRepo{}
	run, skipped, err := newParseRunBuilder(periods, testCatalog(), &seqIDs{}).
		withFallback("2025 年").
		build(context.Background(), reportdomain.NewReportId("r1"), testOwner(), 1, "rule", "",
			reportservice.ExtractionResult{Statements: []reportservice.ExtractedStatement{cashFlowWithoutPeriod()}},
			time.Now())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v, want none: 报告期兜底后这张表不该被丢", skipped)
	}
	if len(run.Statements()) != 1 {
		t.Fatalf("statements = %d, want 1", len(run.Statements()))
	}
	// 兜底用的是报告声明的期间：本期 fy(2025)、上期 fy(2024)。
	if got := periods.labels; len(got) != 2 || got[0] != "FY2025" || got[1] != "FY2024" {
		t.Fatalf("periods = %v, want [FY2025 FY2024]", got)
	}
	cf := run.Statements()[0]
	if cf.Kind() != reportdomain.StatementCashFlow {
		t.Fatalf("kind = %v, want cash flow", cf.Kind())
	}
	// 金额按表单位（元）落库，这一张本来就不需要换算。
	// 测试科目表里没有现金流科目，这一行会挂在占位科目上——占位事实同样保留金额，
	// 只是不进有效事实视图。这里断言的是「钱没丢」，与科目编码无关。
	var got float64
	found := false
	for _, f := range cf.Facts() {
		if f.SortOrder() == 0 && f.HasValue() {
			// 第一行有两个期间的事实，取先入库的那个（本期列）。
			got, found = *f.Value(), true
			break
		}
	}
	if !found || got != 46383 {
		t.Fatalf("first row current value = %v (found=%v), want 46383", got, found)
	}
}
