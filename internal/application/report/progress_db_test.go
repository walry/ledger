package report

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	persistencereport "github.com/walry/ledger/internal/infrastructure/persistence/report"
	"github.com/walry/ledger/pkg/clock"
)

// 本文件验证进度轨迹真的按 run 隔离、上限按 run 计数、取消后「任务被中断」仍能落库，
// 仅在设置 REPORT_TEST_DSN 时运行。
//
//	REPORT_TEST_DSN='postgres://ledger:change-me@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/application/report/ -run TestProgress -v
//
// 单测里的 recordingTraceRepo 只把行塞进切片，看不出 run 分区；
// 而 sink 的节流状态与条数上限是**每个 run 一份**，跨 run 串味只有在真库上才查得出来。
func openProgressTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("REPORT_TEST_DSN")
	if dsn == "" {
		t.Skip("set REPORT_TEST_DSN to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&persistencereport.TraceRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// progressFixture 是一份独立的报告：每次测试用自己的 report_id，互不干扰。
type progressFixture struct {
	t        *testing.T
	repo     *persistencereport.TraceRepository
	reportID reportdomain.ReportId
	readCtx  context.Context
}

func newProgressFixture(t *testing.T) progressFixture {
	t.Helper()
	db := openProgressTestDB(t)
	owner := ddd.NewOwnerID("usr-progress")
	reportID := reportdomain.NewReportId(fmt.Sprintf("rpt-progress-%d", time.Now().UnixNano()))
	t.Cleanup(func() {
		db.Where("report_id = ?", reportID.String()).Delete(&persistencereport.TraceRow{})
	})
	return progressFixture{
		t:        t,
		repo:     persistencereport.NewTraceRepository(db),
		reportID: reportID,
		readCtx:  ddd.WithOwner(context.Background(), owner),
	}
}

// sink 为指定 run 建一个进度收集器；读用 readCtx，写用返回的 ctx（可取消）。
func (f progressFixture) sink(ctx context.Context, runID reportdomain.RunId, clk clock.Clock) *progressSink {
	f.t.Helper()
	return newProgressSink(newTracer(f.repo, clk, nil).scoped(runID), ctx, f.reportID)
}

func (f progressFixture) list(runID reportdomain.RunId) []reportdomain.TraceEntry {
	f.t.Helper()
	entries, err := f.repo.List(f.readCtx, f.reportID, runID, 0)
	if err != nil {
		f.t.Fatalf("list run %s: %v", runID, err)
	}
	return entries
}

func (f progressFixture) messages(runID reportdomain.RunId) []string {
	out := []string{}
	for _, e := range f.list(runID) {
		out = append(out, e.Message)
	}
	return out
}

// TestProgressScopedPerRun 证明重解析不会看到上一轮的进度行。
func TestProgressScopedPerRun(t *testing.T) {
	f := newProgressFixture(t)
	ctx := f.readCtx
	// 用可推进时钟而不是 Fixed：ListRuns 按 min(created_at) 倒序，两轮落在同一毫秒
	// 就等于放弃排序，测不出「最近的在前」。真实场景里两轮本来也隔着几分钟。
	clk := &steppingClock{t: time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)}

	first, second := reportdomain.RunId("run-a"), reportdomain.RunId("run-b")
	f.sink(ctx, first, clk).Reporter().Info(reportdomain.TraceStageParse, "读取 PDF 第 1/3 页",
		reportservice.Field("pagesDone", 1), reportservice.Field("pagesTotal", 3))
	f.sink(ctx, first, clk).Reporter().Info(reportdomain.TraceStageExtract, "识别到报表 · 资产负债表",
		reportservice.Field("kind", "balance_sheet"))

	clk.advance(5 * time.Minute)
	f.sink(ctx, second, clk).Reporter().Info(reportdomain.TraceStageParse, "读取 PDF 第 1/2 页",
		reportservice.Field("pagesDone", 1), reportservice.Field("pagesTotal", 2))

	if got := f.messages(first); len(got) != 2 || got[0] != "读取 PDF 第 1/3 页" || got[1] != "识别到报表 · 资产负债表" {
		t.Fatalf("run-a entries = %v, want 2 own lines", got)
	}
	if got := f.messages(second); len(got) != 1 || got[0] != "读取 PDF 第 1/2 页" {
		t.Fatalf("run-b entries = %v, want 1 own line", got)
	}
	// 不指定 run 时读到的是最近写入的那一轮，而不是两轮混在一起。
	latest, err := f.repo.List(f.readCtx, f.reportID, "", 0)
	if err != nil {
		t.Fatalf("list latest: %v", err)
	}
	if len(latest) != 1 || latest[0].Message != "读取 PDF 第 1/2 页" {
		t.Fatalf("latest entries = %+v, want run-b", latest)
	}
	// seq 在报告内连续递增：run-b 的第一行排在 run-a 之后，主键不冲突。
	runs, err := f.repo.ListRuns(f.readCtx, f.reportID)
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(runs) != 2 || runs[0].RunID != second || runs[1].RunID != first {
		t.Fatalf("runs = %+v, want run-b then run-a", runs)
	}
}

// TestProgressCapIsPerRun 证明 120 条上限是「每个 run 一份」：
// 上一轮把额度用光了，下一轮的进度不能跟着一起失声。
func TestProgressCapIsPerRun(t *testing.T) {
	f := newProgressFixture(t)
	ctx := f.readCtx
	clk := &steppingClock{t: time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)}

	first, second := reportdomain.RunId("run-full"), reportdomain.RunId("run-fresh")
	full := f.sink(ctx, first, clk).Reporter()
	// 每条 Key 都不同，绕开 2s 节流（固定时钟下同键必被压制），专测上限。
	for i := 0; i < progressMaxEntries+10; i++ {
		full.Report(reportservice.Progress{
			Stage:   reportdomain.TraceStageParse,
			Level:   reportdomain.TraceInfo,
			Message: "读取工作表",
			Key:     fmt.Sprintf("sheet/%d", i),
		})
		clk.advance(time.Second)
	}

	entries := f.list(first)
	infos, caps := 0, 0
	for _, e := range entries {
		switch {
		case e.Level == reportdomain.TraceInfo:
			infos++
		case e.Message == "进度日志已达上限，后续仅保留阶段里程碑":
			caps++
		}
	}
	if infos != progressMaxEntries {
		t.Fatalf("run-full info = %d, want %d", infos, progressMaxEntries)
	}
	if caps != 1 {
		t.Fatalf("run-full 封顶提示 = %d, want 1", caps)
	}

	clk.advance(time.Minute)
	fresh := f.sink(ctx, second, clk).Reporter()
	for i := 0; i < 5; i++ {
		// 同样用不同 Key（固定 Message）绕开节流：这里要证的是上限不跨 run，
		// 不是节流窗口。节流本身在 progress_sink_test.go 里覆盖。
		fresh.Report(reportservice.Progress{
			Stage:   reportdomain.TraceStageExtract,
			Level:   reportdomain.TraceInfo,
			Message: "识别到报表",
			Key:     fmt.Sprintf("k/%d", i),
		})
		clk.advance(time.Second)
	}
	if got := f.list(second); len(got) != 5 {
		t.Fatalf("run-fresh entries = %d, want 5（上限不该跨 run 生效）", len(got))
	}
}

// TestHeartbeatSurvivesContextCancel 证明任务被取消时「任务被中断」仍能落库。
//
// 心跳与落库都走 WithoutCancel：ctx 一取消，普通写入会被驱动拒绝，
// 而「为什么没跑完」恰恰是取消之后唯一想查的东西。
func TestHeartbeatSurvivesContextCancel(t *testing.T) {
	f := newProgressFixture(t)
	cancelCtx, cancel := context.WithCancel(f.readCtx)
	sink := f.sink(cancelCtx, reportdomain.RunId("run-cancel"), clock.System())

	stop := sink.startHeartbeat(reportdomain.TraceStageExtract, "抽取仍在进行", 50*time.Millisecond)
	cancel()

	// 心跳协程在 select 里看到 Done 后补一条 warn；等它落库，再收尾。
	var entries []reportdomain.TraceEntry
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		entries = f.list(reportdomain.RunId("run-cancel"))
		if len(entries) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()

	if len(entries) == 0 {
		t.Fatal("ctx 取消后未写入任何轨迹行：WithoutCancel 没生效")
	}
	last := entries[len(entries)-1]
	if last.Level != reportdomain.TraceWarn || last.Message != "任务被中断，抽取未完成" {
		t.Fatalf("last entry = %+v, want 中断 warn", last)
	}
	if len(last.Fields) != 1 || last.Fields[0].Key != "elapsed" {
		t.Fatalf("中断行应带 elapsed，实际 %+v", last.Fields)
	}
}

// TestProgressSinkConcurrentWithHeartbeat 证明心跳协程与主流程同时上报不会互相拆台。
//
// 生产上这两个 goroutine 是并行跑的：心跳在后台 tick，解析器 / 抽取器在另一条
// goroutine 里逐页上报。sink 的状态（上次写入时间、info 条数）没有锁时既会数据竞争，
// 又会让两条 Append 拿到同一个 MAX(seq) 撞主键——而 trace 写失败是静默的，
// 表现出来只是「少了几行」。
func TestProgressSinkConcurrentWithHeartbeat(t *testing.T) {
	f := newProgressFixture(t)
	runID := reportdomain.RunId("run-concurrent")
	sink := f.sink(f.readCtx, runID, clock.System())

	stop := sink.startHeartbeat(reportdomain.TraceStageExtract, "抽取仍在进行", 5*time.Millisecond)
	report := sink.Reporter()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < progressMaxEntries; i++ {
			report.Report(reportservice.Progress{
				Stage:   reportdomain.TraceStageExtract,
				Level:   reportdomain.TraceInfo,
				Message: "识别到报表",
				Key:     fmt.Sprintf("k/%d", i),
			})
			time.Sleep(time.Millisecond)
		}
	}()
	<-done
	stop()

	progressLines := 0
	for _, e := range f.list(runID) {
		if e.Message == "识别到报表" {
			progressLines++
		}
	}
	// 上限内一条都不能丢：丢一条就说明有 Append 撞了主键被静默吞掉。
	if progressLines != progressMaxEntries {
		t.Fatalf("进度行 = %d, want %d（并发写入丢了行）", progressLines, progressMaxEntries)
	}
}
