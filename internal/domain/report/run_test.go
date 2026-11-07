package report

import (
	"strings"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// mustPersistedPeriod 构造一个已落库（带主键）的期间。
func mustPersistedPeriod(t *testing.T, id int64, year, quarter int, start, end string, d Duration) Period {
	t.Helper()
	return mustPeriod(t, year, quarter, start, end, d).WithID(id)
}

// mustRefs 把已落库的期间按顺序绑成列（0 = 本期列）。
func mustRefs(t *testing.T, periods ...Period) []PeriodRef {
	t.Helper()
	refs := make([]PeriodRef, 0, len(periods))
	for i, p := range periods {
		ref, err := NewPeriodRef(i, p)
		if err != nil {
			t.Fatalf("NewPeriodRef(%d): %v", i, err)
		}
		refs = append(refs, ref)
	}
	return refs
}

// mustIncomeStatement 构造一张带本期/对比列利润表的骨架。
func mustIncomeStatement(t *testing.T, refs []PeriodRef) *ParsedStatement {
	t.Helper()
	s, err := NewParsedStatement(StatementIncome, ScopeConsolidated, "", "", "元", 1, "2024年度", refs)
	if err != nil {
		t.Fatalf("NewParsedStatement: %v", err)
	}
	return s
}

// mustRow 构造一行并挂到报表上。
func mustRow(t *testing.T, s *ParsedStatement, label string, sortOrder int, code string) *Row {
	t.Helper()
	row, err := NewRow(label, "", 0, sortOrder, false)
	if err != nil {
		t.Fatalf("NewRow(%s): %v", label, err)
	}
	if code != "" {
		if err := row.AutoMatch(code, f64(0.9), mappingAt); err != nil {
			t.Fatalf("AutoMatch(%s): %v", label, err)
		}
	}
	if err := s.AddRow(row); err != nil {
		t.Fatalf("AddRow(%s): %v", label, err)
	}
	return row
}

// mustFact 构造一条事实并挂到报表上。
func mustFact(t *testing.T, s *ParsedStatement, code string, periodID int64, sortOrder int, value *float64, reason NullReason) {
	t.Helper()
	f, err := NewFact(code, periodID, sortOrder, value, nil, "", reason, nil)
	if err != nil {
		t.Fatalf("NewFact(%s,%d): %v", code, periodID, err)
	}
	if err := s.AddFact(f); err != nil {
		t.Fatalf("AddFact(%s,%d): %v", code, periodID, err)
	}
}

func assertValue(t *testing.T, got *float64, want float64, what string) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: expected %v, got nil", what, want)
	}
	if *got != want {
		t.Fatalf("%s: expected %v, got %v", what, want, *got)
	}
}

// TestParsedStatementValueTakesLowestSortOrder 是 M2 的第一条验收：
// 同一科目被多行命中时，取 sortOrder 最小的非空值。
//
// 这条语义必须与旧实现 matrix.setCurrent 的「先到先得」逐字节一致，
// 否则 M5 的等价性验证会在真实报告上出现大量「修 bug 式」差异，
// 掩盖真正需要解释的口径变化。
func TestParsedStatementValueTakesLowestSortOrder(t *testing.T) {
	cur := mustPersistedPeriod(t, 1, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	prior := mustPersistedPeriod(t, 2, 2023, 0, "2023-01-01", "2023-12-31", DurationFiscalYear)
	s := mustIncomeStatement(t, mustRefs(t, cur, prior))

	main := mustRow(t, s, "净利润", 10, "IS.PROFIT.NET")
	breakdown := mustRow(t, s, "其中：归属于母公司股东的净利润", 20, "IS.PROFIT.NET")

	// 主科目行印的是「-」，明细行反而有数：应取明细行的值。
	mustFact(t, s, "IS.PROFIT.NET", 1, 10, nil, NullDash)
	mustFact(t, s, "IS.PROFIT.NET", 1, 20, f64(100), "")
	if cur, _ := s.CurrentPeriod(); true {
		assertValue(t, s.Value(main, cur), 100, "本期主科目行")
		assertValue(t, s.Value(breakdown, cur), 100, "本期明细行")
	}

	// 主科目行补上数值后，它重新成为优先来源。
	mustFact(t, s, "IS.PROFIT.NET", 1, 10, f64(50), "")
	if cur, _ := s.CurrentPeriod(); true {
		assertValue(t, s.Value(main, cur), 50, "本期主科目行补数后")
	}

	// 对比列独立取值，不受本期影响。
	mustFact(t, s, "IS.PROFIT.NET", 2, 10, f64(40), "")
	if prior, ok := s.PriorPeriod(); ok {
		assertValue(t, s.Value(main, prior), 40, "对比列")
	} else {
		t.Fatal("expected a prior period column")
	}
}

// TestParsedStatementValueByDuration 证明「本季度」与「年初至今」是两列而不是一列。
//
// 季报的利润表会同时印这两列，旧模型只有本期/上期两个槽位，
// 其中一列必然被静默丢弃。
func TestParsedStatementValueByDuration(t *testing.T) {
	q1 := mustPersistedPeriod(t, 11, 2024, 1, "2024-01-01", "2024-03-31", DurationQuarter)
	ytd := mustPersistedPeriod(t, 12, 2024, 0, "2024-01-01", "2024-06-30", DurationYTD)
	prior := mustPersistedPeriod(t, 13, 2023, 0, "2023-01-01", "2023-06-30", DurationYTD)
	s := mustIncomeStatement(t, mustRefs(t, q1, ytd, prior))
	row := mustRow(t, s, "营业收入", 0, "IS.REVENUE")

	mustFact(t, s, "IS.REVENUE", 11, 0, f64(100), "")
	mustFact(t, s, "IS.REVENUE", 12, 0, f64(250), "")
	mustFact(t, s, "IS.REVENUE", 13, 0, f64(200), "")

	assertValue(t, s.ValueAt(row, 0), 100, "本季度列")
	assertValue(t, s.ValueAt(row, 1), 250, "年初至今列")
	assertValue(t, s.ValueAt(row, 2), 200, "上年同期列")
	if got := s.ValueAt(row, 3); got != nil {
		t.Fatalf("undeclared column must yield nil, got %v", *got)
	}
}

// TestParsedStatementRejectsUndeclaredPeriod 证明写在未声明列上的事实会被拒绝。
//
// 这类事实没有任何读者能解释来历，落库只会变成「不知道从哪来的一笔数」。
func TestParsedStatementRejectsUndeclaredPeriod(t *testing.T) {
	cur := mustPersistedPeriod(t, 1, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	s := mustIncomeStatement(t, mustRefs(t, cur))
	mustRow(t, s, "营业收入", 0, "IS.REVENUE")

	f, err := NewFact("IS.REVENUE", 99, 0, f64(1), nil, "", "", nil)
	if err != nil {
		t.Fatalf("NewFact: %v", err)
	}
	if err := s.AddFact(f); err == nil {
		t.Fatal("expected an error for an undeclared period")
	} else if !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("unexpected error: %v", err)
	}

	// 指向不存在的行同理。
	orphan, err := NewFact("IS.REVENUE", 1, 77, f64(1), nil, "", "", nil)
	if err != nil {
		t.Fatalf("NewFact: %v", err)
	}
	if err := s.AddFact(orphan); err == nil {
		t.Fatal("expected an error for an unknown row")
	}
}

// TestParsedStatementUnmappedRowHasNoValue 证明未映射的行取不到数。
func TestParsedStatementUnmappedRowHasNoValue(t *testing.T) {
	cur := mustPersistedPeriod(t, 1, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	s := mustIncomeStatement(t, mustRefs(t, cur))
	row := mustRow(t, s, "其他", 0, "")

	if s.ValueAt(row, 0) != nil {
		t.Fatal("an unmapped row cannot resolve a value")
	}
	// 映射之后取到的仍是 Facts 里已有的那一笔（映射与事实解耦）。
	mustFact(t, s, "OTHER.ROW", 1, 0, f64(9), "")
	if err := row.AutoMatch("OTHER.ROW", nil, mappingAt); err != nil {
		t.Fatalf("AutoMatch: %v", err)
	}
	assertValue(t, s.ValueAt(row, 0), 9, "映射后")
}

// TestParsedStatementHeaderDefaults 覆盖表头默认值与单位系数。
func TestParsedStatementHeaderDefaults(t *testing.T) {
	s, err := NewParsedStatement(StatementBalanceSheet, "", "", "cny", "万元", 1e4, "2024-12-31", nil)
	if err != nil {
		t.Fatalf("NewParsedStatement: %v", err)
	}
	if s.Scope() != ScopeConsolidated {
		t.Fatalf("scope must default to consolidated, got %q", s.Scope())
	}
	if s.Title() != "资产负债表" {
		t.Fatalf("title must default to the kind's name, got %q", s.Title())
	}
	if s.Currency() != "CNY" {
		t.Fatalf("currency must be upper-cased, got %q", s.Currency())
	}
	if s.UnitFactor() != 1e4 {
		t.Fatalf("unit factor lost: %v", s.UnitFactor())
	}
	if _, ok := s.CurrentPeriod(); ok {
		t.Fatal("a statement without declared periods has no current column")
	}
	if _, err := NewParsedStatement(StatementIncome, ScopeConsolidated, "", "", "", 0, "", nil); err == nil {
		t.Fatal("expected an error for a non-positive unit factor")
	}
	if _, err := NewParsedStatement("unknown", ScopeConsolidated, "", "", "", 1, "", nil); err == nil {
		t.Fatal("expected an error for an unknown kind")
	}
}

// TestParsedStatementExtraColumns 证明识别不出的列被原样留档而不是猜。
func TestParsedStatementExtraColumns(t *testing.T) {
	s, err := NewParsedStatement(StatementBalanceSheet, ScopeConsolidated, "", "", "元", 1, "", nil)
	if err != nil {
		t.Fatalf("NewParsedStatement: %v", err)
	}
	s.AddExtraColumn("  追溯调整前  ")
	s.AddExtraColumn("   ")
	got := s.ExtraColumns()
	if len(got) != 1 || got[0] != "追溯调整前" {
		t.Fatalf("unexpected extra columns: %v", got)
	}
}

// TestParseRunLifecycle 覆盖解析产物的状态机。
func TestParseRunLifecycle(t *testing.T) {
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	run, err := NewParseRun(NewRunId("run-1"), NewReportId("r1"), ddd.OwnerID("u1"), 1, "rule", "2024.1", "matcher-3", now)
	if err != nil {
		t.Fatalf("NewParseRun: %v", err)
	}
	if run.Status() != RunRunning {
		t.Fatalf("expected running, got %q", run.Status())
	}

	cur := mustPersistedPeriod(t, 1, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	s := mustIncomeStatement(t, mustRefs(t, cur))
	if err := run.AddStatement(s); err != nil {
		t.Fatalf("AddStatement: %v", err)
	}
	if err := run.AddStatement(s); err == nil {
		t.Fatal("expected an error for a duplicate kind/scope")
	}
	if got, ok := run.Statement(StatementIncome, ScopeConsolidated); !ok || got != s {
		t.Fatal("statement lookup failed")
	}

	pass, err := NewCheckRecord(ScopeConsolidated, "C1", CheckPass, f64(100), f64(100), f64(0), f64(1), "容差 1 元")
	if err != nil {
		t.Fatalf("NewCheckRecord: %v", err)
	}
	if err := run.AddCheck(pass); err != nil {
		t.Fatalf("AddCheck: %v", err)
	}
	if err := run.AddCheck(pass); err == nil {
		t.Fatal("expected an error for a duplicate check")
	}
	if !run.Healthy() {
		t.Fatal("a run without failing checks is healthy")
	}
	skipped, err := NewCheckRecord(ScopeConsolidated, "C5", CheckSkipped, nil, nil, nil, nil, "缺少补充资料净利润")
	if err != nil {
		t.Fatalf("NewCheckRecord: %v", err)
	}
	if err := run.AddCheck(skipped); err != nil {
		t.Fatalf("AddCheck: %v", err)
	}
	if !run.Healthy() {
		t.Fatal("skipped must not make a run unhealthy")
	}

	finished := now.Add(2 * time.Minute)
	if err := run.Succeed(finished); err != nil {
		t.Fatalf("Succeed: %v", err)
	}
	if run.Status() != RunSucceeded || run.FinishedAt() == nil || !run.FinishedAt().Equal(finished) {
		t.Fatalf("unexpected terminal state: %q %v", run.Status(), run.FinishedAt())
	}
	if err := run.Succeed(finished); err == nil {
		t.Fatal("a finished run cannot succeed twice")
	}
	if err := run.Fail("boom", finished); err == nil {
		t.Fatal("a succeeded run cannot fail afterwards")
	}
}

// TestParseRunFailKeepsPartialWork 证明失败时已写入的产物不被清空。
//
// 「抽到一半崩了」恰恰是最需要留证据的场景，清掉就只剩一句错误信息。
func TestParseRunFailKeepsPartialWork(t *testing.T) {
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	run, err := NewParseRun(NewRunId("run-2"), NewReportId("r1"), ddd.OwnerID("u1"), 2, "llm", "2024.1", "matcher-3", now)
	if err != nil {
		t.Fatalf("NewParseRun: %v", err)
	}
	cur := mustPersistedPeriod(t, 1, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	if err := run.AddStatement(mustIncomeStatement(t, mustRefs(t, cur))); err != nil {
		t.Fatalf("AddStatement: %v", err)
	}
	fail, err := NewCheckRecord(ScopeConsolidated, "C1", CheckFail, f64(100), f64(90), f64(10), f64(1), "差额 10 元")
	if err != nil {
		t.Fatalf("NewCheckRecord: %v", err)
	}
	if err := run.AddCheck(fail); err != nil {
		t.Fatalf("AddCheck: %v", err)
	}
	if run.Healthy() {
		t.Fatal("a failing check must make the run unhealthy")
	}

	if err := run.Fail("  finance table not found  ", now); err != nil {
		t.Fatalf("Fail: %v", err)
	}
	if run.Status() != RunFailed || run.FailureReason() != "finance table not found" {
		t.Fatalf("unexpected failure state: %q/%q", run.Status(), run.FailureReason())
	}
	if len(run.Statements()) != 1 || len(run.Checks()) != 1 {
		t.Fatalf("partial work must survive failure, got %d statements / %d checks", len(run.Statements()), len(run.Checks()))
	}
}

// TestNewParseRunValidation 覆盖解析头的不变量。
func TestNewParseRunValidation(t *testing.T) {
	now := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		id      RunId
		report  ReportId
		owner   ddd.OwnerID
		rev     int
		coa     string
		matcher string
		wantErr string
	}{
		{"缺 id", "", "r1", "u1", 1, "2024.1", "m", "run id"},
		{"缺报告", "run", "", "u1", 1, "2024.1", "m", "report id"},
		{"缺归属", "run", "r1", "", 1, "2024.1", "m", "owner"},
		{"revision 从 1 开始", "run", "r1", "u1", 0, "2024.1", "m", "revision"},
		{"缺科目表版本", "run", "r1", "u1", 1, " ", "m", "coa version"},
		{"缺匹配器版本", "run", "r1", "u1", 1, "2024.1", " ", "matcher version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewParseRun(tc.id, tc.report, tc.owner, tc.rev, "rule", tc.coa, tc.matcher, now)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

// TestRehydrateParseRunKeepsState 证明从库里读回的解析不被状态机重置。
func TestRehydrateParseRunKeepsState(t *testing.T) {
	started := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	finished := started.Add(3 * time.Minute)
	run, err := RehydrateParseRun(NewRunId("run-3"), NewReportId("r1"), ddd.OwnerID("u1"), 3, "rule", "2024.1", "matcher-3", RunSucceeded, started, &finished, "")
	if err != nil {
		t.Fatalf("RehydrateParseRun: %v", err)
	}
	if run.Status() != RunSucceeded || run.FailureReason() != "" {
		t.Fatalf("state lost: %q", run.Status())
	}
	if _, err := RehydrateParseRun(NewRunId("run-4"), NewReportId("r1"), ddd.OwnerID("u1"), 4, "rule", "2024.1", "m", "weird", started, nil, ""); err == nil {
		t.Fatal("expected an error for an unknown status")
	}
}
