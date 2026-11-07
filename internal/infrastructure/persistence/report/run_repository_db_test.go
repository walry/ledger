package report

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// 本文件是解析产物（report_parse_runs 及其子表）的数据库集成测试，
// 仅在设置 REPORT_TEST_DSN 时运行。它验证三件事：run 只追加不覆盖、
// 有效事实视图的合并规则、删除报告时全部子表级联消失。
//
//	REPORT_TEST_DSN='postgres://ledger:ledger@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/infrastructure/persistence/report/ -run TestParseRun -v
const runDBEnv = "REPORT_TEST_DSN"

func openRunTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(runDBEnv)
	if dsn == "" {
		t.Skip("set " + runDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	// 父表在前：report_parse_runs 与 report_fact_overrides 都要挂 report_reports 的外键。
	if err := db.AutoMigrate(
		&PeriodRow{}, &ReportRow{}, &ParseRunRow{}, &StatementHeaderRow{},
		&FactDirRow{}, &FactRow{}, &CheckRow{}, &FactOverrideRow{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := CreateEffectiveFactView(db); err != nil {
		t.Fatalf("create view: %v", err)
	}
	return db
}

// runFixture 是一份已经落库的最小上下文：报告、归属人、两个期间。
type runFixture struct {
	ctx     context.Context
	owner   ddd.OwnerID
	report  domain.ReportId
	current domain.Period
	prior   domain.Period
}

func newRunFixture(t *testing.T, db *gorm.DB, tag string) runFixture {
	t.Helper()
	owner := ddd.OwnerID("usr-" + tag)
	reportID := "rpt-" + tag
	if err := db.Create(&ReportRow{
		ID: reportID, UserID: owner.String(), Name: "解析测试报告 " + tag,
		Status: "parsed", UploadedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatalf("seed report: %v", err)
	}
	periods := NewPeriodRepository(db)
	ctx := context.Background()
	current, err := periods.Ensure(ctx, testPeriod(t, 2024, 3, day(2024, 7, 1), day(2024, 9, 30), domain.DurationQuarter))
	if err != nil {
		t.Fatalf("ensure current period: %v", err)
	}
	prior, err := periods.Ensure(ctx, testPeriod(t, 2023, 3, day(2023, 7, 1), day(2023, 9, 30), domain.DurationQuarter))
	if err != nil {
		t.Fatalf("ensure prior period: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Where("id = ?", reportID).Delete(&ReportRow{}).Error; err != nil {
			t.Logf("cleanup report %s: %v", reportID, err)
		}
	})
	return runFixture{
		ctx:     ownerContext(owner.String()),
		owner:   owner,
		report:  domain.ReportId(reportID),
		current: current,
		prior:   prior,
	}
}

func ownerContext(owner string) context.Context {
	return ddd.WithOwner(context.Background(), ddd.OwnerID(owner))
}

// buildRun 造一次成功解析：一张利润表，两列期间，事实只覆盖传入的科目。
//
// values 的 key 是科目代码，value 是本期金额；上期金额固定为 0 存在与否不重要，
// 这里统一按「本期有值、上期无事实」构造，专门用来观察跨 run 的合并行为。
func buildRun(t *testing.T, fx runFixture, tag string, revision int, values map[string]float64) *domain.ParseRun {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	run, err := domain.NewParseRun(domain.RunId("run-"+tag), fx.report, fx.owner, revision, "rule", "coa-v1", "matcher-v1", now)
	if err != nil {
		t.Fatalf("new run: %v", err)
	}
	currentRef, err := domain.NewPeriodRef(0, fx.current)
	if err != nil {
		t.Fatalf("current ref: %v", err)
	}
	priorRef, err := domain.NewPeriodRef(1, fx.prior)
	if err != nil {
		t.Fatalf("prior ref: %v", err)
	}
	stmt, err := domain.NewParsedStatement(
		domain.StatementIncome, domain.ScopeConsolidated, "利润表", "CNY", "元", 1, "2024年三季度",
		[]domain.PeriodRef{currentRef, priorRef},
	)
	if err != nil {
		t.Fatalf("new statement: %v", err)
	}
	codes := make([]string, 0, len(values))
	for code := range values {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for i, code := range codes {
		row, err := domain.NewRow("科目 "+code, "", 0, i, false)
		if err != nil {
			t.Fatalf("new row: %v", err)
		}
		if err := row.AutoMatch(code, nil, now); err != nil {
			t.Fatalf("auto match: %v", err)
		}
		if err := stmt.AddRow(row); err != nil {
			t.Fatalf("add row: %v", err)
		}
		amount := values[code]
		f, err := domain.NewFact(code, fx.current.ID(), i, &amount, &amount, "", "", nil)
		if err != nil {
			t.Fatalf("new fact: %v", err)
		}
		if err := stmt.AddFact(f); err != nil {
			t.Fatalf("add fact: %v", err)
		}
	}
	if err := run.AddStatement(stmt); err != nil {
		t.Fatalf("add statement: %v", err)
	}
	pass, err := domain.NewCheckRecord(
		domain.ScopeConsolidated, "C1", domain.CheckPass, runF64(100), runF64(100), runF64(0), runF64(1), "",
	)
	if err != nil {
		t.Fatalf("new check: %v", err)
	}
	if err := run.AddCheck(pass); err != nil {
		t.Fatalf("add check: %v", err)
	}
	if err := run.Succeed(now); err != nil {
		t.Fatalf("succeed: %v", err)
	}
	return run
}

func runF64(v float64) *float64 { return &v }

// effectiveRow 是 v_fact_effective 的最小投影，够断言合并结果就行。
type effectiveRow struct {
	AccountCode string
	PeriodID    int64
	Value       *float64
	Origin      string
	Revision    int
}

func queryEffective(t *testing.T, db *gorm.DB, reportID domain.ReportId) map[string]effectiveRow {
	t.Helper()
	var rows []effectiveRow
	if err := db.Raw(
		"select account_code, period_id, value, origin, revision from v_fact_effective where report_id = ?",
		reportID.String(),
	).Scan(&rows).Error; err != nil {
		t.Fatalf("query view: %v", err)
	}
	out := make(map[string]effectiveRow, len(rows))
	for _, row := range rows {
		out[fmt.Sprintf("%s|%d", row.AccountCode, row.PeriodID)] = row
	}
	return out
}

func countRunRows(t *testing.T, db *gorm.DB, model any, runID string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Where("run_id = ?", runID).Count(&n).Error; err != nil {
		t.Fatalf("count %T: %v", model, err)
	}
	return n
}

// TestParseRunRevisionsAreAppendOnly 证明同一报告连续解析得到 revision 1、2，
// 且 FindLatest 取到最新的成功版本、FindByRevision 能翻旧账。
func TestParseRunRevisionsAreAppendOnly(t *testing.T) {
	db := openRunTestDB(t)
	repo := NewRunRepository(db)
	tag := "revs-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	first := buildRun(t, fx, tag+"-1", 1, map[string]float64{"INC.REV": 100, "INC.NET": 10})
	if err := repo.SaveRun(fx.ctx, first); err != nil {
		t.Fatalf("save first run: %v", err)
	}
	second := buildRun(t, fx, tag+"-2", 2, map[string]float64{"INC.REV": 120, "INC.NET": 12})
	if err := repo.SaveRun(fx.ctx, second); err != nil {
		t.Fatalf("save second run: %v", err)
	}

	latest, err := repo.FindLatest(fx.ctx, fx.report)
	if err != nil {
		t.Fatalf("find latest: %v", err)
	}
	if latest.Revision() != 2 {
		t.Fatalf("latest revision = %d, want 2", latest.Revision())
	}
	stmt, ok := latest.Statement(domain.StatementIncome, domain.ScopeConsolidated)
	if !ok {
		t.Fatal("latest run lost its income statement")
	}
	if got := latest.ID(); got != second.ID() {
		t.Fatalf("latest id = %s, want %s", got, second.ID())
	}
	if len(stmt.Rows()) != 2 || len(stmt.Facts()) != 2 {
		t.Fatalf("rows=%d facts=%d, want 2/2", len(stmt.Rows()), len(stmt.Facts()))
	}
	if !latest.Healthy() {
		t.Fatal("expected the check to round-trip as passing")
	}

	old, err := repo.FindByRevision(fx.ctx, fx.report, 1)
	if err != nil {
		t.Fatalf("find by revision: %v", err)
	}
	oldStmt, ok := old.Statement(domain.StatementIncome, domain.ScopeConsolidated)
	if !ok {
		t.Fatal("revision 1 lost its income statement")
	}
	var revenue *domain.Row
	for _, row := range oldStmt.Rows() {
		if row.Mapping().Code() == "INC.REV" {
			revenue = row
			break
		}
	}
	if revenue == nil {
		t.Fatal("revision 1 lost the INC.REV row")
	}
	cur, ok := oldStmt.CurrentPeriod()
	if !ok {
		t.Fatal("revision 1 lost its current period column")
	}
	if got := oldStmt.Value(revenue, cur); got == nil || *got != 100 {
		t.Fatalf("revision 1 revenue = %v, want 100", got)
	}

	runs, err := repo.ListByReport(fx.ctx, fx.report)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 || runs[0].Revision() != 2 || runs[1].Revision() != 1 {
		t.Fatalf("list runs = %d entries, want [2 1]", len(runs))
	}
	if len(runs[0].Statements()) != 0 {
		t.Fatal("list runs must not load child tables")
	}

	// 不存在的版本要给出 ErrRunNotFound，而不是 nil, nil。
	if _, err := repo.FindByRevision(fx.ctx, fx.report, 9); err != domain.ErrRunNotFound {
		t.Fatalf("missing revision error = %v, want ErrRunNotFound", err)
	}
}

// TestParseRunRetryOverwritesChildren 证明同一个 run 重试保存不会撞主键、
// 也不会把子表写重。
func TestParseRunRetryOverwritesChildren(t *testing.T) {
	db := openRunTestDB(t)
	repo := NewRunRepository(db)
	tag := "retry-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	run := buildRun(t, fx, tag, 1, map[string]float64{"INC.REV": 100, "INC.NET": 10})
	for i := 0; i < 2; i++ {
		if err := repo.SaveRun(fx.ctx, run); err != nil {
			t.Fatalf("save attempt %d: %v", i+1, err)
		}
	}
	if n := countRunRows(t, db, &FactRow{}, run.ID().String()); n != 2 {
		t.Fatalf("facts = %d after retry, want 2", n)
	}
	if n := countRunRows(t, db, &FactDirRow{}, run.ID().String()); n != 2 {
		t.Fatalf("fact rows = %d after retry, want 2", n)
	}
	if n := countRunRows(t, db, &StatementHeaderRow{}, run.ID().String()); n != 1 {
		t.Fatalf("headers = %d after retry, want 1", n)
	}
	if n := countRunRows(t, db, &CheckRow{}, run.ID().String()); n != 1 {
		t.Fatalf("checks = %d after retry, want 1", n)
	}
}

// TestEffectiveViewCarriesUncoveredFactsForward 证明视图的合并规则：
// 第二次解析只覆盖了一部分科目时，没被覆盖的科目继续从 revision 1 可见，
// 被覆盖的科目以 revision 2 为准。
//
// 这正是「重新解析不应该让数据凭空消失」的存储层保证：局部重解析（例如只重匹配
// 会计科目）不会把没涉及到的科目一起抹掉。
func TestEffectiveViewCarriesUncoveredFactsForward(t *testing.T) {
	db := openRunTestDB(t)
	repo := NewRunRepository(db)
	tag := "view-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	first := buildRun(t, fx, tag+"-1", 1, map[string]float64{"INC.REV": 100, "INC.NET": 10})
	if err := repo.SaveRun(fx.ctx, first); err != nil {
		t.Fatalf("save first run: %v", err)
	}
	// 第二次只重算了营业收入，净利润没被覆盖。
	second := buildRun(t, fx, tag+"-2", 2, map[string]float64{"INC.REV": 120})
	if err := repo.SaveRun(fx.ctx, second); err != nil {
		t.Fatalf("save second run: %v", err)
	}

	got := queryEffective(t, db, fx.report)
	rev := got[fmt.Sprintf("INC.REV|%d", fx.current.ID())]
	if rev.Value == nil || *rev.Value != 120 || rev.Revision != 2 {
		t.Fatalf("INC.REV = %+v, want value 120 from revision 2", rev)
	}
	net := got[fmt.Sprintf("INC.NET|%d", fx.current.ID())]
	if net.Value == nil || *net.Value != 10 || net.Revision != 1 {
		t.Fatalf("INC.NET = %+v, want value 10 carried forward from revision 1", net)
	}
}

// TestEffectiveViewPrefersManualOverride 证明人工校对值优先，
// 并且 value 为 NULL 的校对能压掉误读出来的机器值。
//
// 后一种情况用 coalesce 写视图会失败：NULL 会被当成「没有校对」，
// 退回机器值，人工确认「这里确实没有数」的意图被静默丢弃。
func TestEffectiveViewPrefersManualOverride(t *testing.T) {
	db := openRunTestDB(t)
	runs := NewRunRepository(db)
	overrides := NewFactOverrideRepository(db)
	tag := "ovr-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	run := buildRun(t, fx, tag, 1, map[string]float64{"INC.REV": 100, "INC.NET": 10})
	if err := runs.SaveRun(fx.ctx, run); err != nil {
		t.Fatalf("save run: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	adjusted, err := domain.NewFactOverride(fx.report, domain.ScopeConsolidated, "INC.REV", fx.current.ID(), runF64(99), "99.00", fx.owner.String(), true, now)
	if err != nil {
		t.Fatalf("new override: %v", err)
	}
	if err := overrides.Upsert(fx.ctx, adjusted); err != nil {
		t.Fatalf("upsert override: %v", err)
	}
	// 人工确认「净利润这一格是空的」。
	pressed, err := domain.NewFactOverride(fx.report, domain.ScopeConsolidated, "INC.NET", fx.current.ID(), nil, "", fx.owner.String(), true, now)
	if err != nil {
		t.Fatalf("new null override: %v", err)
	}
	if err := overrides.Upsert(fx.ctx, pressed); err != nil {
		t.Fatalf("upsert null override: %v", err)
	}

	got := queryEffective(t, db, fx.report)
	rev := got[fmt.Sprintf("INC.REV|%d", fx.current.ID())]
	if rev.Value == nil || *rev.Value != 99 {
		t.Fatalf("INC.REV = %+v, want the manual 99", rev)
	}
	if rev.Origin != "manual" {
		t.Fatalf("INC.REV origin = %q, want manual", rev.Origin)
	}
	net := got[fmt.Sprintf("INC.NET|%d", fx.current.ID())]
	if net.Value != nil {
		t.Fatalf("INC.NET = %v, want the null override to win over the extracted 10", *net.Value)
	}

	// Reset 之后人工值消失，机器值回来。
	if err := overrides.Reset(fx.ctx, fx.report, domain.ScopeConsolidated, "INC.REV", fx.current.ID()); err != nil {
		t.Fatalf("reset override: %v", err)
	}
	got = queryEffective(t, db, fx.report)
	rev = got[fmt.Sprintf("INC.REV|%d", fx.current.ID())]
	if rev.Value == nil || *rev.Value != 100 || rev.Origin != "extract" {
		t.Fatalf("INC.REV after reset = %+v, want the extracted 100", rev)
	}
}

// TestDeleteReportCascadesParseRuns 证明删除报告会带走 run、事实、行目录、
// 表头、勾稽结果与人工校对值——没有一条靠应用层逐表删除。
func TestDeleteReportCascadesParseRuns(t *testing.T) {
	db := openRunTestDB(t)
	runs := NewRunRepository(db)
	overrides := NewFactOverrideRepository(db)
	tag := "cascade-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	run := buildRun(t, fx, tag, 1, map[string]float64{"INC.REV": 100, "INC.NET": 10})
	if err := runs.SaveRun(fx.ctx, run); err != nil {
		t.Fatalf("save run: %v", err)
	}
	override, err := domain.NewFactOverride(
		fx.report, domain.ScopeConsolidated, "INC.REV", fx.current.ID(),
		runF64(99), "99.00", fx.owner.String(), true, time.Now().UTC().Truncate(time.Microsecond),
	)
	if err != nil {
		t.Fatalf("new override: %v", err)
	}
	if err := overrides.Upsert(fx.ctx, override); err != nil {
		t.Fatalf("upsert override: %v", err)
	}

	if err := db.Where("id = ?", fx.report.String()).Delete(&ReportRow{}).Error; err != nil {
		t.Fatalf("delete report: %v", err)
	}

	runID := run.ID().String()
	var runRows int64
	if err := db.Model(&ParseRunRow{}).Where("id = ?", runID).Count(&runRows).Error; err != nil {
		t.Fatalf("count report_parse_runs: %v", err)
	}
	if runRows != 0 {
		t.Errorf("report_parse_runs: %d rows left after deleting the report", runRows)
	}
	for _, tbl := range []struct {
		name  string
		model any
	}{
		{"report_statement_headers", &StatementHeaderRow{}},
		{"report_fact_rows", &FactDirRow{}},
		{"report_facts", &FactRow{}},
		{"report_checks", &CheckRow{}},
	} {
		if n := countRunRows(t, db, tbl.model, runID); n != 0 {
			t.Errorf("%s: %d rows left after deleting the report", tbl.name, n)
		}
	}
	var overrideRows int64
	if err := db.Model(&FactOverrideRow{}).Where("report_id = ?", fx.report.String()).Count(&overrideRows).Error; err != nil {
		t.Fatalf("count overrides: %v", err)
	}
	if overrideRows != 0 {
		t.Errorf("report_fact_overrides: %d rows left after deleting the report", overrideRows)
	}
}

// TestParseRunOwnerIsolation 证明别人的报告既写不进也读不到。
func TestParseRunOwnerIsolation(t *testing.T) {
	db := openRunTestDB(t)
	repo := NewRunRepository(db)
	tag := "isolation-" + time.Now().Format("150405.000000000")
	fx := newRunFixture(t, db, tag)

	run := buildRun(t, fx, tag, 1, map[string]float64{"INC.REV": 100})
	stranger := ownerContext("usr-stranger-" + tag)
	if err := repo.SaveRun(stranger, run); err == nil {
		t.Fatal("expected a stranger to be unable to save a run into someone else report")
	}
	if err := repo.SaveRun(fx.ctx, run); err != nil {
		t.Fatalf("save run: %v", err)
	}
	if _, err := repo.FindLatest(stranger, fx.report); err != domain.ErrRunNotFound {
		t.Fatalf("stranger find error = %v, want ErrRunNotFound", err)
	}
}
