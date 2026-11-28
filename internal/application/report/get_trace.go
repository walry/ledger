package report

import (
	"context"
	"errors"
	"fmt"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// GetTraceUseCase 读取报告处理轨迹，供详情页「解析日志」展示。
type GetTraceUseCase struct {
	reports reportdomain.Repository
	traces  reportdomain.TraceRepository
}

// NewGetTraceUseCase 创建读取处理轨迹的用例。
func NewGetTraceUseCase(reports reportdomain.Repository, traces reportdomain.TraceRepository) *GetTraceUseCase {
	return &GetTraceUseCase{reports: reports, traces: traces}
}

// GetTraceCommand 是查询输入。
type GetTraceCommand struct {
	ReportID string
	// RunID 为空表示读最近一次处理；填了就回看那一轮。
	RunID string
	Limit int
}

// TraceFieldDTO 是轨迹行上的键值对。
type TraceFieldDTO struct {
	Key   string
	Value string
}

// TraceEntryDTO 是一条处理轨迹。
type TraceEntryDTO struct {
	Stage      string // 阶段标识的字符串形态，前端按原样匹配
	Level      string
	Message    string
	Fields     []TraceFieldDTO
	DurationMS int64
	OccurredAt time.Time
}

// TraceRunDTO 是一次处理尝试的概况，供详情页的 run 选择器使用。
//
// 失败尝试也会出现在这里：它有轨迹但没有解析产物，而恰恰是这一轮最值得看。
type TraceRunDTO struct {
	RunID      string
	Entries    int
	StartedAt  time.Time
	FinishedAt time.Time
	Failed     bool
}

// GetTraceResult 是轨迹查询结果，Entries 按时间顺序排列。
//
// RunID 是 Entries 实际所属的那一轮：请求没指定时由后端回落到最近一次，
// 前端据此把选择器选中项对齐，不必自己猜。
type GetTraceResult struct {
	ReportID string
	RunID    string
	Runs     []TraceRunDTO
	Entries  []TraceEntryDTO
}

// Execute 返回轨迹。先按当前用户加载报告，跨用户访问统一返回 404。
func (uc *GetTraceUseCase) Execute(ctx context.Context, cmd GetTraceCommand) (GetTraceResult, error) {
	r, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(cmd.ReportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return GetTraceResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		return GetTraceResult{}, fmt.Errorf("report: load report: %w", err)
	}
	empty := GetTraceResult{
		ReportID: r.ID().String(),
		Runs:     []TraceRunDTO{},
		Entries:  []TraceEntryDTO{},
	}
	if uc.traces == nil {
		return empty, nil
	}
	runs, err := uc.traces.ListRuns(ctx, r.ID())
	if err != nil {
		return GetTraceResult{}, fmt.Errorf("report: list trace runs: %w", err)
	}
	// 不指定 run 时回落到最近一次：详情页默认看到的就是刚刚发生的事。
	runID := reportdomain.RunId(cmd.RunID)
	if runID == "" && len(runs) > 0 {
		runID = runs[0].RunID
	}
	// limit <= 0 时由仓储套用默认上限（见 domain.TraceRepository）。
	entries, err := uc.traces.List(ctx, r.ID(), runID, cmd.Limit)
	if err != nil {
		return GetTraceResult{}, fmt.Errorf("report: list trace: %w", err)
	}
	out := make([]TraceEntryDTO, 0, len(entries))
	for _, e := range entries {
		fields := make([]TraceFieldDTO, 0, len(e.Fields))
		for _, f := range e.Fields {
			fields = append(fields, TraceFieldDTO{Key: f.Key, Value: f.Value})
		}
		out = append(out, TraceEntryDTO{
			Stage:      string(e.Stage),
			Level:      string(e.Level),
			Message:    e.Message,
			Fields:     fields,
			DurationMS: e.DurationMS,
			OccurredAt: e.OccurredAt,
		})
	}
	return GetTraceResult{
		ReportID: r.ID().String(),
		RunID:    runID.String(),
		Runs:     traceRunDTOs(runs),
		Entries:  out,
	}, nil
}

// traceRunDTOs 把 run 概要转成传输结构，顺序沿用仓储给的（最近的在前）。
func traceRunDTOs(runs []reportdomain.TraceRun) []TraceRunDTO {
	out := make([]TraceRunDTO, 0, len(runs))
	for _, run := range runs {
		out = append(out, TraceRunDTO{
			RunID:      run.RunID.String(),
			Entries:    run.Entries,
			StartedAt:  run.StartedAt,
			FinishedAt: run.FinishedAt,
			Failed:     run.Failed,
		})
	}
	return out
}
