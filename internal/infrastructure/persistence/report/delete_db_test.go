package report

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// 本文件是数据库集成测试，仅在设置 REPORT_TEST_DSN 时运行。它用来证明
// Repository.Delete 的原子性：报告行与全部派生数据在同一个事务内消失，
// 任一步失败都整体回滚，不会留下半删除状态。
//
//	REPORT_TEST_DSN='postgres://ledger:ledger@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/infrastructure/persistence/report/ -run TestDelete -v
const deleteDBEnv = "REPORT_TEST_DSN"

// errInjectedDeleteFailure 是注入到事务最后一步的假故障。
var errInjectedDeleteFailure = errors.New("injected failure on report_reports delete")

// deleteDBTables 是删除报告时必须一并消失的表。
//
// 除了 report_traces（无外键，显式删）之外，其余表都是「报告 → run → 子表」
// 的级联链：这里逐张统计，就是为了证明级联真的生效，而不是碰巧没有数据。
var deleteDBTables = []struct {
	name  string
	model any
}{
	{"report_parse_runs", &ParseRunRow{}},
	{"report_statement_headers", &StatementHeaderRow{}},
	{"report_fact_rows", &FactDirRow{}},
	{"report_facts", &FactRow{}},
	{"report_checks", &CheckRow{}},
	{"report_notes", &NoteRow{}},
	{"report_fact_overrides", &FactOverrideRow{}},
	{"report_sections", &SectionRow{}},
	{"report_jobs", &JobRow{}},
	{"report_traces", &TraceRow{}},
}

type seededRows struct {
	reportID string
	ownerID  string
}

func openDeleteTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(deleteDBEnv)
	if dsn == "" {
		t.Skip("set " + deleteDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(
		&ReportRow{}, &SectionRow{}, &NoteRow{}, &JobRow{}, &TraceRow{},
		&ParseRunRow{}, &StatementHeaderRow{}, &FactDirRow{}, &FactRow{},
		&CheckRow{}, &FactOverrideRow{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// seedReportRows 写入一条报告及其全部派生数据（run、表头、行目录、事实、勾稽、
// 附注、校对值、章节、任务、轨迹），返回用于后续断言的 ID。
func seedReportRows(t *testing.T, db *gorm.DB, tag string) seededRows {
	t.Helper()
	now := time.Now().UTC()
	s := seededRows{
		reportID: "rpt-" + tag,
		ownerID:  "usr-" + tag,
	}
	runID := "run-" + tag
	amount := 100.0
	rows := []struct {
		name string
		row  any
	}{
		{"report", &ReportRow{
			ID: s.reportID, UserID: s.ownerID, Name: "测试报告 " + tag,
			Status: "parsed", UploadedAt: now,
		}},
		{"section", &SectionRow{
			ID: s.reportID + "-sec", ReportID: s.reportID, Type: "text",
			Title: "正文", Tables: []byte("[]"),
		}},
		{"run", &ParseRunRow{
			ID: runID, UserID: s.ownerID, ReportID: s.reportID, Revision: 1,
			Method: "pdf", CoaVersion: "test", MatcherVersion: "test",
			Status: string(domain.RunSucceeded), StartedAt: now,
		}},
		{"header", &StatementHeaderRow{
			RunID: runID, Kind: "balance_sheet", Scope: "consolidated",
			Title: "资产负债表", Currency: "CNY", UnitFactor: 1,
			Periods: []byte("[]"),
		}},
		{"fact_dir", &FactDirRow{
			RunID: runID, Kind: "balance_sheet", Scope: "consolidated",
			SortOrder: 0, Label: "货币资金", MappingStatus: "unmapped",
		}},
		{"fact", &FactRow{
			RunID: runID, ReportID: s.reportID, Kind: "balance_sheet",
			Scope: "consolidated", SortOrder: 0, AccountCode: "BS.CASH",
			PeriodID: 1, Value: &amount, Origin: "extract",
		}},
		{"check", &CheckRow{
			RunID: runID, Scope: "consolidated", CheckCode: "BS.BALANCE",
			Status: "passed",
		}},
		{"note", &NoteRow{
			ID: s.reportID + "-note", RunID: runID, ReportID: s.reportID,
			UserID: s.ownerID, NoteNo: "一", Title: "公司基本情况", CreatedAt: now,
		}},
		{"fact_override", &FactOverrideRow{
			ReportID: s.reportID, Scope: "consolidated", AccountCode: "BS.CASH",
			PeriodID: 1, UserID: s.ownerID, Value: &amount,
			Confirmed: true, ModifiedAt: now,
		}},
		{"job", &JobRow{
			ID: s.reportID + "-job", ReportID: s.reportID, UserID: s.ownerID,
			Kind: "parse", Status: "succeeded", RunAfter: now,
		}},
		{"trace", &TraceRow{
			ReportID: s.reportID, Seq: 1, UserID: s.ownerID, Stage: "extract",
			Level: "info", Message: "seeded", CreatedAt: now,
		}},
	}
	for _, r := range rows {
		if err := db.Create(r.row).Error; err != nil {
			t.Fatalf("seed %s: %v", r.name, err)
		}
	}
	return s
}

// countOwnedRows 统计某张表里属于指定报告的行数。
//
// report_fact_overrides / report_checks 等表的报告归属列不都叫 report_id，
// 因此这里按「有 report_id 用 report_id，否则经 run_id 关联」处理。
func countOwnedRows(t *testing.T, db *gorm.DB, model any, reportID string) int64 {
	t.Helper()
	var n int64
	m := db.Model(model)
	switch model.(type) {
	case *ParseRunRow:
		m = m.Where("report_id = ?", reportID)
	case *StatementHeaderRow, *FactDirRow, *CheckRow:
		m = m.Where("run_id IN (?)", db.Model(&ParseRunRow{}).Select("id").Where("report_id = ?", reportID))
	default:
		m = m.Where("report_id = ?", reportID)
	}
	if err := m.Count(&n).Error; err != nil {
		t.Fatalf("count %T: %v", model, err)
	}
	return n
}

func deleteTestContext(owner string) context.Context {
	return ddd.WithOwner(context.Background(), ddd.OwnerID(owner))
}

// TestDeleteRemovesAllRelatedRows 验证成功路径：报告及其全部派生数据都被删除，
// 且不会波及其他报告。
func TestDeleteRemovesAllRelatedRows(t *testing.T) {
	db := openDeleteTestDB(t)
	target := seedReportRows(t, db, "cascade-"+time.Now().Format("150405.000000000"))
	other := seedReportRows(t, db, "keep-"+time.Now().Format("150405.000000000"))

	repo := NewRepository(db)
	if err := repo.Delete(deleteTestContext(target.ownerID), domain.ReportId(target.reportID)); err != nil {
		t.Fatalf("delete: %v", err)
	}

	for _, tbl := range deleteDBTables {
		if n := countOwnedRows(t, db, tbl.model, target.reportID); n != 0 {
			t.Errorf("%s: %d rows left after delete", tbl.name, n)
		}
		if n := countOwnedRows(t, db, tbl.model, other.reportID); n != 1 {
			t.Errorf("%s: other report rows = %d, want 1", tbl.name, n)
		}
	}

	var reports int64
	if err := db.Model(&ReportRow{}).Where("id = ?", target.reportID).Count(&reports).Error; err != nil {
		t.Fatalf("count reports: %v", err)
	}
	if reports != 0 {
		t.Errorf("report row still exists after delete")
	}

	// 清理另一份报告，保持测试库可重复运行。
	if err := repo.Delete(deleteTestContext(other.ownerID), domain.ReportId(other.reportID)); err != nil {
		t.Fatalf("cleanup delete: %v", err)
	}
}

// TestDeleteRollsBackWhenLaterStepFails 验证失败回滚：在事务的最后一步（删除
// 报告行本身）注入故障后，先前已被删除的轨迹行必须恢复原位，报告与解析产物
// 也保持可读状态。
func TestDeleteRollsBackWhenLaterStepFails(t *testing.T) {
	db := openDeleteTestDB(t)
	seeded := seedReportRows(t, db, "rollback-"+time.Now().Format("150405.000000000"))

	// 独立的连接：回调只注册在这条连接上，避免影响其他用例。
	failing, err := gorm.Open(postgres.Open(os.Getenv(deleteDBEnv)), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open failing connection: %v", err)
	}
	if err := failing.Callback().Delete().Before("gorm:delete").Register("test:fail_report_delete", func(tx *gorm.DB) {
		if tx.Statement.Table == "report_reports" || (tx.Statement.Schema != nil && tx.Statement.Schema.Table == "report_reports") {
			_ = tx.AddError(errInjectedDeleteFailure)
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}

	repo := NewRepository(failing)
	err = repo.Delete(deleteTestContext(seeded.ownerID), domain.ReportId(seeded.reportID))
	if err == nil {
		t.Fatal("delete succeeded, want the injected failure to abort the transaction")
	}
	if !errors.Is(err, errInjectedDeleteFailure) {
		t.Fatalf("delete error = %v, want %v", err, errInjectedDeleteFailure)
	}

	for _, tbl := range deleteDBTables {
		if n := countOwnedRows(t, db, tbl.model, seeded.reportID); n != 1 {
			t.Errorf("%s: rows = %d after rollback, want 1 (partial delete was committed)", tbl.name, n)
		}
	}
	var reports int64
	if err := db.Model(&ReportRow{}).Where("id = ?", seeded.reportID).Count(&reports).Error; err != nil {
		t.Fatalf("count reports: %v", err)
	}
	if reports != 1 {
		t.Errorf("reports rows = %d after rollback, want 1", reports)
	}

	// 故障源消失后，同一个仓库应当能完整删除。
	clean := NewRepository(db)
	if err := clean.Delete(deleteTestContext(seeded.ownerID), domain.ReportId(seeded.reportID)); err != nil {
		t.Fatalf("retry delete: %v", err)
	}
	for _, tbl := range deleteDBTables {
		if n := countOwnedRows(t, db, tbl.model, seeded.reportID); n != 0 {
			t.Errorf("%s: %d rows left after retry", tbl.name, n)
		}
	}
}
