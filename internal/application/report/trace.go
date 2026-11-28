package report

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
)

// tracer 把处理轨迹写入仓储，供报告详情页的「解析日志」展示。
//
// 轨迹只是排查辅助信息：写失败只记一条日志，绝不影响解析主流程，
// 因此所有方法都不返回错误。repo 为 nil 时静默跳过（未配置轨迹存储）。
//
// runID 是「本次处理尝试」的标识，和解析产物的 run id 同值：一次处理从第一行
// 日志起就知道自己属于哪一版，重解析不会把上一次的日志冲掉。
type tracer struct {
	repo   reportdomain.TraceRepository
	clk    clock.Clock
	logger *slog.Logger
	runID  reportdomain.RunId
}

func newTracer(repo reportdomain.TraceRepository, clk clock.Clock, logger *slog.Logger) *tracer {
	if clk == nil {
		clk = clock.System()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &tracer{repo: repo, clk: clk, logger: logger}
}

// fld 构造一条轨迹字段；值统一格式化为字符串，HTTP DTO 里只有一种类型。
func fld(key string, value any) reportdomain.TraceField {
	return reportdomain.TraceField{Key: key, Value: fmt.Sprint(value)}
}

// scoped 返回把轨迹挂到指定 run 上的 tracer 副本。
//
// 用副本而不是给每个方法加参数：调用点全部保持「记录一条日志」的形状，
// 而「这份日志属于哪一次尝试」在用例开头就定死，不会写到一半换 run。
func (t *tracer) scoped(runID reportdomain.RunId) *tracer {
	if t == nil {
		return nil
	}
	return &tracer{repo: t.repo, clk: t.clk, logger: t.logger, runID: runID}
}

// info 记录一条常规进展。
func (t *tracer) info(ctx context.Context, id reportdomain.ReportId, stage reportdomain.TraceStage, message string, fields ...reportdomain.TraceField) {
	t.record(ctx, id, reportdomain.TraceEntry{
		Stage: stage, Level: reportdomain.TraceInfo, Message: message, Fields: fields,
	})
}

// warn 记录一条「能继续但结果可疑」的提示。
func (t *tracer) warn(ctx context.Context, id reportdomain.ReportId, stage reportdomain.TraceStage, message string, fields ...reportdomain.TraceField) {
	t.record(ctx, id, reportdomain.TraceEntry{
		Stage: stage, Level: reportdomain.TraceWarn, Message: message, Fields: fields,
	})
}

// fail 记录失败阶段，cause 会作为 error 字段带上。
func (t *tracer) fail(ctx context.Context, id reportdomain.ReportId, stage reportdomain.TraceStage, message string, cause error, fields ...reportdomain.TraceField) {
	if cause != nil {
		fields = append(fields, fld("error", cause.Error()))
	}
	t.record(ctx, id, reportdomain.TraceEntry{
		Stage: stage, Level: reportdomain.TraceError, Message: message, Fields: fields,
	})
}

// done 记录一条带耗时的常规进展。
func (t *tracer) done(ctx context.Context, id reportdomain.ReportId, stage reportdomain.TraceStage, message string, duration time.Duration, fields ...reportdomain.TraceField) {
	t.record(ctx, id, reportdomain.TraceEntry{
		Stage: stage, Level: reportdomain.TraceInfo, Message: message, Fields: fields,
		DurationMS: duration.Milliseconds(),
	})
}

func (t *tracer) record(ctx context.Context, id reportdomain.ReportId, entry reportdomain.TraceEntry) {
	if t == nil || t.repo == nil {
		return
	}
	entry.OccurredAt = t.clk.Now()
	if err := t.repo.Append(ctx, id, t.runID, entry); err != nil {
		t.logger.Warn("record report trace failed",
			"reportId", id.String(), "stage", entry.Stage, "error", err)
	}
}

// countTables 统计章节里的表格数量（PDF 抽不到表格时恒为 0）。
func countTables(sections []*reportdomain.Section) int {
	total := 0
	for _, s := range sections {
		if s != nil {
			total += len(s.Tables())
		}
	}
	return total
}
