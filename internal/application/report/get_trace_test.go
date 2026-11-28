package report

import (
	"context"
	"testing"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// fakeTraceRepo 只实现读侧：轨迹用例不该改写轨迹。
type fakeTraceRepo struct {
	runs    []reportdomain.TraceRun
	entries map[reportdomain.RunId][]reportdomain.TraceEntry
	listed  reportdomain.RunId
}

func (f *fakeTraceRepo) Append(context.Context, reportdomain.ReportId, reportdomain.RunId, ...reportdomain.TraceEntry) error {
	return nil
}

func (f *fakeTraceRepo) List(_ context.Context, _ reportdomain.ReportId, runID reportdomain.RunId, _ int) ([]reportdomain.TraceEntry, error) {
	f.listed = runID
	return f.entries[runID], nil
}

func (f *fakeTraceRepo) ListRuns(context.Context, reportdomain.ReportId) ([]reportdomain.TraceRun, error) {
	return f.runs, nil
}

func traceFixture() *fakeTraceRepo {
	newer := reportdomain.RunId("run-new")
	older := reportdomain.RunId("run-old")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return &fakeTraceRepo{
		// 仓储按时间倒序返回：第一条永远是最近一次处理。
		runs: []reportdomain.TraceRun{
			{RunID: newer, Entries: 2, StartedAt: at, FinishedAt: at},
			{RunID: older, Entries: 1, StartedAt: at.Add(-time.Hour), FinishedAt: at.Add(-time.Hour), Failed: true},
		},
		entries: map[reportdomain.RunId][]reportdomain.TraceEntry{
			newer: {{Stage: reportdomain.TraceStageJob, Level: reportdomain.TraceInfo, Message: "解析任务开始"}},
			older: {{Stage: reportdomain.TraceStageExtract, Level: reportdomain.TraceError, Message: "抽取失败"}},
		},
	}
}

func TestGetTraceDefaultsToLatestRun(t *testing.T) {
	traces := traceFixture()
	uc := NewGetTraceUseCase(&fakeReportRepo{r: newParsedReport(t)}, traces)

	res, err := uc.Execute(context.Background(), GetTraceCommand{ReportID: "r1"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	// 不指定 run 时看到的是最近一次，前端据此选中下拉项，不必自己猜顺序。
	if res.RunID != "run-new" || traces.listed != "run-new" {
		t.Fatalf("run id = %s (listed %s), want run-new", res.RunID, traces.listed)
	}
	if len(res.Runs) != 2 || res.Runs[1].RunID != "run-old" || !res.Runs[1].Failed {
		t.Fatalf("unexpected runs: %+v", res.Runs)
	}
	if len(res.Entries) != 1 || res.Entries[0].Stage != string(reportdomain.TraceStageJob) {
		t.Fatalf("unexpected entries: %+v", res.Entries)
	}
}

func TestGetTraceReadsRequestedRun(t *testing.T) {
	traces := traceFixture()
	uc := NewGetTraceUseCase(&fakeReportRepo{r: newParsedReport(t)}, traces)

	res, err := uc.Execute(context.Background(), GetTraceCommand{ReportID: "r1", RunID: "run-old"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	// 失败的一轮恰好最有价值：选它时要给回那一轮的日志，而不是最近一次。
	if res.RunID != "run-old" || traces.listed != "run-old" {
		t.Fatalf("run id = %s (listed %s), want run-old", res.RunID, traces.listed)
	}
	if len(res.Entries) != 1 || res.Entries[0].Level != string(reportdomain.TraceError) {
		t.Fatalf("unexpected entries: %+v", res.Entries)
	}
}

func TestGetTraceWithoutStorage(t *testing.T) {
	// 未配置轨迹存储时返回空列表而不是报错：报告本身能打开，只是没有日志。
	uc := NewGetTraceUseCase(&fakeReportRepo{r: newParsedReport(t)}, nil)
	res, err := uc.Execute(context.Background(), GetTraceCommand{ReportID: "r1"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.ReportID != "r1" || len(res.Runs) != 0 || len(res.Entries) != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
}
