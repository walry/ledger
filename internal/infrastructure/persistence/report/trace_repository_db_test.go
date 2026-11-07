package report

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// 本文件是轨迹按 run 归档的数据库集成测试，仅在设置 REPORT_TEST_DSN 时运行。
// 它验证三件事：同一报告的多次处理互相不覆盖、不指定 run 时读到最近一次、
// 失败的那一轮也会出现在 run 列表里（失败尝试只有轨迹、没有解析产物）。
//
//	REPORT_TEST_DSN='postgres://ledger:change-me@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/infrastructure/persistence/report/ -run TestTraceRepository -v
func openTraceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("REPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("set REPORT_TEST_DSN to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&TraceRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func traceEntries(stage domain.TraceStage, level, message string) []domain.TraceEntry {
	return []domain.TraceEntry{{Stage: stage, Level: domain.TraceLevel(level), Message: message}}
}

// TestTraceRepositoryScopesByRun 证明重解析不会冲掉上一轮的日志。
func TestTraceRepositoryScopesByRun(t *testing.T) {
	db := openTraceTestDB(t)
	repo := NewTraceRepository(db)
	reportID := domain.NewReportId("trace-" + time.Now().Format("150405.000000"))
	owner := ddd.NewOwnerID("u-trace")
	ctx := ddd.WithOwner(context.Background(), owner)
	t.Cleanup(func() {
		db.Where("report_id = ?", reportID.String()).Delete(&TraceRow{})
	})

	first, second := domain.RunId("run-a"), domain.RunId("run-b")
	if err := repo.Append(ctx, reportID, first,
		traceEntries("job", string(domain.TraceInfo), "第一轮开始")...,
	); err != nil {
		t.Fatalf("append first: %v", err)
	}
	if err := repo.Append(ctx, reportID, second,
		traceEntries("job", string(domain.TraceInfo), "第二轮开始")...,
	); err != nil {
		t.Fatalf("append second: %v", err)
	}

	got, err := repo.List(ctx, reportID, first, 0)
	if err != nil {
		t.Fatalf("list first: %v", err)
	}
	// 按 run 过滤后只剩自己那一行：两轮日志共用一个 report_id，靠 run_id 分开。
	if len(got) != 1 || got[0].Message != "第一轮开始" {
		t.Fatalf("unexpected first-run entries: %+v", got)
	}

	latest, err := repo.List(ctx, reportID, "", 0)
	if err != nil {
		t.Fatalf("list latest: %v", err)
	}
	if len(latest) != 1 || latest[0].Message != "第二轮开始" {
		t.Fatalf("unexpected latest entries: %+v", latest)
	}
}

// TestTraceRepositoryListRuns 证明 run 列表按时间倒序、条数与失败标记都算得出来。
func TestTraceRepositoryListRuns(t *testing.T) {
	db := openTraceTestDB(t)
	repo := NewTraceRepository(db)
	reportID := domain.NewReportId("runs-" + time.Now().Format("150405.000000"))
	owner := ddd.NewOwnerID("u-trace")
	ctx := ddd.WithOwner(context.Background(), owner)
	t.Cleanup(func() {
		db.Where("report_id = ?", reportID.String()).Delete(&TraceRow{})
	})

	older, newer := domain.RunId("run-old"), domain.RunId("run-new")
	if err := repo.Append(ctx, reportID, older,
		traceEntries("extract", string(domain.TraceError), "抽取失败")...,
	); err != nil {
		t.Fatalf("append older: %v", err)
	}
	if err := repo.Append(ctx, reportID, newer,
		traceEntries("job", string(domain.TraceInfo), "解析任务开始")...,
	); err != nil {
		t.Fatalf("append newer: %v", err)
	}
	if err := repo.Append(ctx, reportID, newer,
		traceEntries("save", string(domain.TraceInfo), "写入解析产物完成")...,
	); err != nil {
		t.Fatalf("append newer: %v", err)
	}

	runs, err := repo.ListRuns(ctx, reportID)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2: %+v", len(runs), runs)
	}
	if runs[0].RunID != newer || runs[0].Entries != 2 || runs[0].Failed {
		t.Fatalf("unexpected newest run: %+v", runs[0])
	}
	// 失败那一轮没有解析产物，但它的日志必须留在列表里——这正是要回看的那次。
	if runs[1].RunID != older || !runs[1].Failed {
		t.Fatalf("unexpected older run: %+v", runs[1])
	}
	if runs[1].FinishedAt.Before(runs[1].StartedAt) {
		t.Fatalf("finished before started: %+v", runs[1])
	}
}

// TestTraceRepositoryKeepsHeadAndTailWhenTruncated 证明超限时砍的是中间而不是结尾。
//
// 一次处理尝试的日志条数已经随进度埋点涨到上百条，而失败永远写在最后一行：
// 原来是 seq asc + limit，一超限就正好把「为什么失败」删掉。
func TestTraceRepositoryKeepsHeadAndTailWhenTruncated(t *testing.T) {
	db := openTraceTestDB(t)
	repo := NewTraceRepository(db)
	reportID := domain.NewReportId("cut-" + time.Now().Format("150405.000000"))
	ctx := ddd.WithOwner(context.Background(), ddd.NewOwnerID("u-trace"))
	t.Cleanup(func() {
		db.Where("report_id = ?", reportID.String()).Delete(&TraceRow{})
	})

	const total = 250
	entries := make([]domain.TraceEntry, 0, total)
	for i := 1; i <= total; i++ {
		level := domain.TraceInfo
		if i == total {
			level = domain.TraceError
		}
		entries = append(entries, domain.TraceEntry{
			Stage:   domain.TraceStageExtract,
			Level:   level,
			Message: fmt.Sprintf("第 %d 条", i),
		})
	}
	if err := repo.Append(ctx, reportID, domain.RunId("run-cut"), entries...); err != nil {
		t.Fatalf("append: %v", err)
	}

	// 默认额度 200：保留开头 20 条 + 结尾 180 条，中间 50 条被跳过。
	got, err := repo.List(ctx, reportID, "run-cut", 200)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 200 {
		t.Fatalf("entries = %d, want 200", len(got))
	}
	if got[0].Message != "第 1 条" || got[19].Message != "第 20 条" {
		t.Fatalf("head wrong: first=%q nineteenth=%q", got[0].Message, got[19].Message)
	}
	if got[20].Message != "第 71 条" {
		t.Fatalf("gap start = %q, want 第 71 条", got[20].Message)
	}
	// 最该看的那一行必须在：它就是这一轮失败的证据。
	last := got[len(got)-1]
	if last.Message != "第 250 条" || last.Level != domain.TraceError {
		t.Fatalf("tail wrong: %+v", last)
	}

	// 额度小于头部长度的期望值时对半分（10 + 10），头尾都留一点。
	small, err := repo.List(ctx, reportID, "run-cut", 20)
	if err != nil {
		t.Fatalf("list small: %v", err)
	}
	if len(small) != 20 {
		t.Fatalf("entries = %d, want 20", len(small))
	}
	if small[0].Message != "第 1 条" || small[9].Message != "第 10 条" {
		t.Fatalf("small head wrong: first=%q tenth=%q", small[0].Message, small[9].Message)
	}
	if small[10].Message != "第 241 条" || small[19].Message != "第 250 条" {
		t.Fatalf("small tail wrong: eleventh=%q last=%q", small[10].Message, small[19].Message)
	}
}
