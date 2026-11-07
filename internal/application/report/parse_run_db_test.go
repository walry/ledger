package report

import (
	"context"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	persistencereport "github.com/walry/ledger/internal/infrastructure/persistence/report"
	"github.com/walry/ledger/pkg/clock"
)

// 本文件验证解析产物真的能落到 Postgres，仅在设置 REPORT_TEST_DSN 时运行。
//
//	REPORT_TEST_DSN='postgres://ledger:change-me@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/application/report/ -run TestRunWriterAgainstDatabase -v
//
// 单测里 NextRevision / Ensure / SaveRun 都是假的，这里换成真仓储：
// 三个动作的组合（版本号 → 期间维度 → 追加写入）只有在真库上才成立。
func TestRunWriterAgainstDatabase(t *testing.T) {
	dsn := os.Getenv("REPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("set REPORT_TEST_DSN to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(
		&persistencereport.PeriodRow{}, &persistencereport.ReportRow{},
		&persistencereport.ParseRunRow{}, &persistencereport.StatementHeaderRow{},
		&persistencereport.FactDirRow{}, &persistencereport.FactRow{},
		&persistencereport.CheckRow{}, &persistencereport.NoteRow{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	owner := ddd.NewOwnerID("usr-run-writer")
	reportID := reportdomain.NewReportId("rpt-run-writer")
	if err := db.Create(&persistencereport.ReportRow{
		ID: reportID.String(), UserID: owner.String(), Name: "解析落库测试报告",
		Status: "parsed", UploadedAt: time.Now().UTC(),
	}).Error; err != nil {
		t.Fatalf("seed report: %v", err)
	}
	t.Cleanup(func() {
		// 报告删除级联清掉 run 与全部子表，不用逐个表清。
		_ = db.Where("id = ?", reportID.String()).Delete(&persistencereport.ReportRow{}).Error
	})

	runs := persistencereport.NewRunRepository(db)
	writer := newRunWriter(
		persistencereport.NewPeriodRepository(db), runs, testCatalog(), &seqIDs{},
		clock.Fixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), nil, nil,
	)
	ctx := ddd.WithOwner(context.Background(), owner)

	if err := writer.save(ctx, reportID, owner, "rule", incomeExtraction(t), "", ""); err != nil {
		t.Fatalf("save first run: %v", err)
	}
	if err := writer.save(ctx, reportID, owner, "rule", incomeExtraction(t), "", ""); err != nil {
		t.Fatalf("save second run: %v", err)
	}

	latest, err := runs.FindLatest(ctx, reportID)
	if err != nil {
		t.Fatalf("find latest: %v", err)
	}
	// 第二次解析必须是新的一版，而不是覆盖第一版。
	if latest.Revision() != 2 {
		t.Fatalf("latest revision = %d, want 2", latest.Revision())
	}
	if latest.Status() != reportdomain.RunSucceeded || latest.FinishedAt() == nil {
		t.Fatalf("unexpected run state: %s finishedAt=%v", latest.Status(), latest.FinishedAt())
	}
	first, err := runs.FindByRevision(ctx, reportID, 1)
	if err != nil {
		t.Fatalf("find revision 1: %v", err)
	}
	if _, ok := first.Statement(reportdomain.StatementIncome, reportdomain.ScopeConsolidated); !ok {
		t.Fatal("revision 1 lost its statement")
	}
	// 附注跟着 run 走：两版各自持有自己那一份，互不覆盖。
	if notes := first.Notes(); len(notes) != 1 || notes[0].RunID() != first.ID() {
		t.Fatalf("revision 1 notes = %d, want 1 attached to the run", len(notes))
	}
	if notes := latest.Notes(); len(notes) != 1 || notes[0].RunID() != latest.ID() {
		t.Fatalf("revision 2 notes = %d, want 1 attached to the run", len(notes))
	}
	// 两次解析落到同一批期间维度行：Ensure 走 OnConflict，不会长出重复期间。
	for _, label := range []string{"FY2024", "FY2023"} {
		var rows int64
		if err := db.Model(&persistencereport.PeriodRow{}).
			Where("label = ?", label).Count(&rows).Error; err != nil {
			t.Fatalf("count period %s: %v", label, err)
		}
		if rows != 1 {
			t.Fatalf("dim_period rows for %s = %d, want 1", label, rows)
		}
	}
}
