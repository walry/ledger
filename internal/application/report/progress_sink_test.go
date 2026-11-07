package report

import (
	"context"
	"errors"
	"testing"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// recordingTraceRepo 记录写入的轨迹行，供 sink 的节流 / 上限断言使用。
type recordingTraceRepo struct {
	entries []reportdomain.TraceEntry
}

func (r *recordingTraceRepo) Append(_ context.Context, _ reportdomain.ReportId, _ reportdomain.RunId, entries ...reportdomain.TraceEntry) error {
	r.entries = append(r.entries, entries...)
	return nil
}

func (r *recordingTraceRepo) List(context.Context, reportdomain.ReportId, reportdomain.RunId, int) ([]reportdomain.TraceEntry, error) {
	return r.entries, nil
}

func (r *recordingTraceRepo) ListRuns(context.Context, reportdomain.ReportId) ([]reportdomain.TraceRun, error) {
	return nil, nil
}

// steppingClock 让测试能手动推进时间，从而验证 2s 节流窗口。
type steppingClock struct{ t time.Time }

func (c *steppingClock) Now() time.Time          { return c.t }
func (c *steppingClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newSinkFixture(t *testing.T) (*recordingTraceRepo, *steppingClock, *progressSink) {
	t.Helper()
	repo := &recordingTraceRepo{}
	clk := &steppingClock{t: time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)}
	sink := newProgressSink(newTracer(repo, clk, nil), context.Background(), reportdomain.NewReportId("r1"))
	return repo, clk, sink
}

// TestProgressSinkThrottlesRepeatedMessages 证明同一条进度在窗口内只留一行：
// 逐页上报因此不会把 300 页写成 300 行。
func TestProgressSinkThrottlesRepeatedMessages(t *testing.T) {
	repo, clk, sink := newSinkFixture(t)
	report := sink.Reporter()

	for i := 1; i <= 5; i++ {
		report.Info(reportdomain.TraceStageParse, "读取第 N 页", reportservice.Field("pagesDone", i))
	}
	if len(repo.entries) != 1 {
		t.Fatalf("窗口内应只留一行，实际 %d 行", len(repo.entries))
	}

	clk.advance(progressMinInterval)
	report.Info(reportdomain.TraceStageParse, "读取第 N 页", reportservice.Field("pagesDone", 99))
	if len(repo.entries) != 2 {
		t.Fatalf("越过窗口后应再留一行，实际 %d 行", len(repo.entries))
	}
	if got := repo.entries[1].Fields[0].Value; got != "99" {
		t.Fatalf("第二行应携带最新进度，实际 pagesDone=%s", got)
	}
}

// TestProgressSinkKeySeparatesEvents 证明同一毫秒内发生的同文案事件不会互相吞掉：
// 三张报表接连识别到时，Message 相同但 Key 不同。
func TestProgressSinkKeySeparatesEvents(t *testing.T) {
	repo, _, sink := newSinkFixture(t)

	for _, kind := range []string{"balance_sheet", "income_statement", "cash_flow_statement"} {
		sink.report(reportservice.Progress{
			Stage:   reportdomain.TraceStageExtract,
			Level:   reportdomain.TraceInfo,
			Message: "识别到报表",
			Key:     kind,
		})
	}
	// 同 Key 的第二条仍被节流。
	sink.report(reportservice.Progress{
		Stage:   reportdomain.TraceStageExtract,
		Level:   reportdomain.TraceInfo,
		Message: "识别到报表",
		Key:     "balance_sheet",
	})
	if len(repo.entries) != 3 {
		t.Fatalf("三张报表应各留一行，实际 %d 行", len(repo.entries))
	}
}

// TestProgressSinkKeepsDistinctStages 证明节流按 (stage, key) 分键，
// 解析与抽取的进度互不压制。
func TestProgressSinkKeepsDistinctStages(t *testing.T) {
	repo, _, sink := newSinkFixture(t)
	report := sink.Reporter()

	report.Info(reportdomain.TraceStageParse, "读取第 1/10 页")
	report.Info(reportdomain.TraceStageExtract, "读取第 1/10 页")
	if len(repo.entries) != 2 {
		t.Fatalf("不同 stage 应各留一行，实际 %d 行", len(repo.entries))
	}
}

// TestProgressSinkNeverThrottlesProblems 证明异常行不受节流与上限约束。
func TestProgressSinkNeverThrottlesProblems(t *testing.T) {
	repo, _, sink := newSinkFixture(t)
	report := sink.Reporter()

	for i := 0; i < 3; i++ {
		report.Warn(reportdomain.TraceStageExtract, "未匹配章节")
	}
	report.Fail(reportdomain.TraceStageExtract, "抽取失败", errors.New("boom"))
	if len(repo.entries) != 4 {
		t.Fatalf("异常行应全部写入，实际 %d 行", len(repo.entries))
	}
	last := repo.entries[3]
	if last.Level != reportdomain.TraceError || last.Fields[0].Key != "error" {
		t.Fatalf("失败行应带 error 字段，实际 %+v", last)
	}
}

// TestProgressSinkCapsInfoEntries 证明 info 行数封顶，且封顶提示只写一次。
func TestProgressSinkCapsInfoEntries(t *testing.T) {
	repo, clk, sink := newSinkFixture(t)

	for i := 0; i < progressMaxEntries+10; i++ {
		// 每条 Key 都不同，绕开节流，专测上限。
		sink.report(reportservice.Progress{
			Stage:   reportdomain.TraceStageParse,
			Level:   reportdomain.TraceInfo,
			Message: "读取页",
			Key:     string(rune('a'+i%26)) + time.Duration(i).String(),
		})
		clk.advance(time.Second)
	}
	infos, caps := 0, 0
	for _, e := range repo.entries {
		switch {
		case e.Level == reportdomain.TraceInfo:
			infos++
		case e.Message == "进度日志已达上限，后续仅保留阶段里程碑":
			caps++
		}
	}
	if infos != progressMaxEntries {
		t.Fatalf("info 行应封顶 %d，实际 %d", progressMaxEntries, infos)
	}
	if caps != 1 {
		t.Fatalf("封顶提示应只写一次，实际 %d", caps)
	}
}

// TestProgressHeartbeatOnlyWhenQuiet 证明心跳只在「真的没动静」时开口：
// 有真实进度时不重复刷「仍在进行」。
func TestProgressHeartbeatOnlyWhenQuiet(t *testing.T) {
	repo, clk, sink := newSinkFixture(t)

	// 距创建只过了 3s，不到一个心跳间隔：不写。
	clk.advance(3 * time.Second)
	sink.beat(reportdomain.TraceStageExtract, "抽取仍在进行", stageHeartbeatInterval)
	if len(repo.entries) != 0 {
		t.Fatalf("未到间隔不应写心跳，实际 %d 行", len(repo.entries))
	}

	// 期间有真实进度：心跳继续闭嘴。
	clk.advance(6 * time.Second)
	sink.Reporter().Info(reportdomain.TraceStageExtract, "识别到报表", reportservice.Field("kind", "balance_sheet"))
	clk.advance(6 * time.Second)
	sink.beat(reportdomain.TraceStageExtract, "抽取仍在进行", stageHeartbeatInterval)
	if len(repo.entries) != 1 {
		t.Fatalf("有真实进度时不应写心跳，实际 %d 行", len(repo.entries))
	}

	// 安静超过一个间隔：写一条，并带 elapsed。
	clk.advance(6 * time.Second)
	sink.beat(reportdomain.TraceStageExtract, "抽取仍在进行", stageHeartbeatInterval)
	if len(repo.entries) != 2 {
		t.Fatalf("安静超时后应写心跳，实际 %d 行", len(repo.entries))
	}
	if got := repo.entries[1].Fields[0]; got.Key != "elapsed" || got.Value == "" {
		t.Fatalf("心跳应带 elapsed，实际 %+v", got)
	}
}

// TestProgressReporterNilIsSilent 证明未配置轨迹存储时上报不 panic。
func TestProgressReporterNilIsSilent(t *testing.T) {
	var report reportservice.ProgressReporter
	report.Info(reportdomain.TraceStageParse, "读取第 1 页")
	report.Warn(reportdomain.TraceStageExtract, "未匹配章节")
	report.Fail(reportdomain.TraceStageExtract, "失败", errors.New("boom"))

	sink := newProgressSink(nil, context.Background(), reportdomain.NewReportId("r1"))
	if sink != nil {
		t.Fatal("trace 为 nil 时应返回 nil sink")
	}
	if got := sink.Reporter(); got != nil {
		t.Fatal("nil sink 应返回 nil 上报器")
	}
	if stop := sink.startHeartbeat(reportdomain.TraceStageExtract, "抽取仍在进行", time.Second); stop == nil {
		t.Fatal("nil sink 的 startHeartbeat 应返回可调用的空停止函数")
	}
}
