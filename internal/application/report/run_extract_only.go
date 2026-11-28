package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// ErrExtractRequiresParsed 表示报告尚未解析完成，不能单独重跑抽取。
var ErrExtractRequiresParsed = errors.New("report: extract requires parsed status")

// RunExtractOnlyUseCase 只重跑报表抽取与落库，不重新解析、不触发向量化。
type RunExtractOnlyUseCase struct {
	reports   reportdomain.Repository
	extractor reportservice.Extractor
	ids       idgen.Generator
	clk       clock.Clock
	logger    *slog.Logger
	trace     *tracer
	writer    *runWriter
}

// NewRunExtractOnlyUseCase 创建只重跑抽取的用例。
func NewRunExtractOnlyUseCase(
	reports reportdomain.Repository,
	periods reportdomain.PeriodRepository,
	runs reportdomain.RunRepository,
	catalog coadomain.Catalog,
	extractor reportservice.Extractor,
	traces reportdomain.TraceRepository,
	ids idgen.Generator,
	clk clock.Clock,
	logger *slog.Logger,
) *RunExtractOnlyUseCase {
	if logger == nil {
		logger = slog.Default()
	}
	uc := &RunExtractOnlyUseCase{
		reports: reports, extractor: extractor,
		ids: ids, clk: clk, logger: logger,
		trace: newTracer(traces, clk, logger),
	}
	uc.writer = newRunWriter(periods, runs, catalog, ids, clk, uc.trace, logger)
	return uc
}

// RunExtractOnlyCommand 是重跑抽取的输入。
type RunExtractOnlyCommand struct {
	ReportID string
}

// RunExtractOnlyResult 是重跑抽取的结果概要。
type RunExtractOnlyResult struct {
	ReportID   string
	Method     string
	Statements []ParsedStatementSummaryDTO
	NoteCount  int
}

// Execute 执行抽取并用结果替换该报告的全部报表与附注。
func (uc *RunExtractOnlyUseCase) Execute(ctx context.Context, cmd RunExtractOnlyCommand) (RunExtractOnlyResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return RunExtractOnlyResult{}, err
	}
	id := reportdomain.NewReportId(cmd.ReportID)
	// 重跑抽取是一轮新的处理：给它自己的 run id，日志按轮次分开留档。
	runID := reportdomain.RunId(uc.ids.New())
	trace := uc.trace.scoped(runID)
	r, err := uc.reports.FindByID(ctx, id)
	if err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageExtract, "加载报告失败", err)
		if errors.Is(err, reportdomain.ErrNotFound) {
			return RunExtractOnlyResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		return RunExtractOnlyResult{}, fmt.Errorf("report: load report: %w", err)
	}
	if r.Status() != reportdomain.StatusParsed {
		err := fmt.Errorf("%w: current status is %s", ErrExtractRequiresParsed, r.Status())
		trace.fail(ctx, id, reportdomain.TraceStageExtract, "当前状态不能重跑抽取", err, fld("status", r.Status()))
		return RunExtractOnlyResult{}, err
	}

	source := r.Source()
	trace.info(ctx, id, reportdomain.TraceStageExtract, "开始重跑抽取",
		fld("sections", len(r.Sections())),
		fld("tables", countTables(r.Sections())),
		fld("rawTextLen", len([]rune(r.RawText()))),
	)
	extractStart := time.Now()
	sink := newProgressSink(trace, ctx, id)
	stopBeat := sink.startHeartbeat(reportdomain.TraceStageExtract, "抽取进行中", stageHeartbeatInterval)
	result, err := uc.extractor.Extract(ctx, reportservice.ExtractionInput{
		RawText:     r.RawText(),
		Sections:    r.Sections(),
		Filename:    source.Filename,
		ContentType: source.ContentType,
		Progress:    sink.Reporter(),
	})
	stopBeat()
	if err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageExtract, "抽取失败", err)
		return RunExtractOnlyResult{}, fmt.Errorf("report: extract statements: %w", err)
	}
	fields := []reportdomain.TraceField{
		fld("method", result.Method),
		fld("statements", len(result.Statements)),
		fld("notes", len(result.Notes)),
	}
	for _, s := range result.Statements {
		fields = append(fields, fld(string(s.Kind), len(s.Items)))
	}
	trace.done(ctx, id, reportdomain.TraceStageExtract, "抽取完成", time.Since(extractStart), fields...)
	if len(result.Statements) == 0 {
		trace.warn(ctx, id, reportdomain.TraceStageExtract, "抽取完成但没有识别出任何报表，请检查表格结构与规则/模型配置")
	}

	if r.ApplyExtractedCompanyInfo(result.Company) {
		if err := uc.reports.Save(ctx, r); err != nil {
			trace.fail(ctx, id, reportdomain.TraceStageSave, "保存公司信息失败", err)
			return RunExtractOnlyResult{}, fmt.Errorf("report: save extracted company info: %w", err)
		}
	}

	// 重跑抽取也算一次新的解析：追加一版 run，旧版本原样留着。
	saveStart := time.Now()
	if err := uc.writer.save(ctx, id, owner, result.Method, result, r.Company().Period, runID); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageSave, "写入解析产物失败", err)
		return RunExtractOnlyResult{}, err
	}
	trace.done(ctx, id, reportdomain.TraceStageSave, "写入解析产物完成", time.Since(saveStart),
		fld("statements", len(result.Statements)),
		fld("notes", len(result.Notes)),
	)

	summaries := make([]ParsedStatementSummaryDTO, 0, len(result.Statements))
	for _, s := range result.Statements {
		summaries = append(summaries, statementSummaryDTO(s))
	}
	uc.logger.Info("re-extract done",
		"reportId", r.ID().String(),
		"method", result.Method,
		"statements", len(result.Statements),
		"notes", len(result.Notes),
	)
	return RunExtractOnlyResult{
		ReportID:   r.ID().String(),
		Method:     result.Method,
		Statements: summaries,
		NoteCount:  len(result.Notes),
	}, nil
}
