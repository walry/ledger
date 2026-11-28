package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// RunParseJobUseCase 执行一份报告的解析、三大报表/附注抽取与结果落库。
type RunParseJobUseCase struct {
	reports   reportdomain.Repository
	files     FileLoader
	parse     *ParseReportUseCase
	extractor reportservice.Extractor
	enqueue   *EnqueueJobUseCase
	ids       idgen.Generator
	clk       clock.Clock
	logger    *slog.Logger
	trace     *tracer
	writer    *runWriter
}

// NewRunParseJobUseCase 创建解析任务用例。
func NewRunParseJobUseCase(
	reports reportdomain.Repository,
	periods reportdomain.PeriodRepository,
	runs reportdomain.RunRepository,
	catalog coadomain.Catalog,
	files FileLoader,
	parse *ParseReportUseCase,
	extractor reportservice.Extractor,
	enqueue *EnqueueJobUseCase,
	traces reportdomain.TraceRepository,
	ids idgen.Generator,
	clk clock.Clock,
) *RunParseJobUseCase {
	return NewRunParseJobUseCaseWithLogger(reports, periods, runs, catalog, files, parse, extractor, enqueue, traces, ids, clk, slog.Default())
}

// NewRunParseJobUseCaseWithLogger 创建带指定 logger 的解析任务用例。
func NewRunParseJobUseCaseWithLogger(
	reports reportdomain.Repository,
	periods reportdomain.PeriodRepository,
	runs reportdomain.RunRepository,
	catalog coadomain.Catalog,
	files FileLoader,
	parse *ParseReportUseCase,
	extractor reportservice.Extractor,
	enqueue *EnqueueJobUseCase,
	traces reportdomain.TraceRepository,
	ids idgen.Generator,
	clk clock.Clock,
	logger *slog.Logger,
) *RunParseJobUseCase {
	if logger == nil {
		logger = slog.Default()
	}
	uc := &RunParseJobUseCase{
		reports: reports, files: files, parse: parse,
		extractor: extractor, enqueue: enqueue, ids: ids, clk: clk, logger: logger,
		trace: newTracer(traces, clk, logger),
	}
	uc.writer = newRunWriter(periods, runs, catalog, ids, clk, uc.trace, logger)
	return uc
}

// Execute 执行解析任务。
func (uc *RunParseJobUseCase) Execute(ctx context.Context, reportID string) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	id := reportdomain.NewReportId(reportID)
	// 每次处理都是一次独立尝试：先定 run id，再把这一轮的全部轨迹挂上去。
	// 重解析不再清空旧日志——上一次为什么失败，往往正是这一次要看的东西。
	runID := reportdomain.RunId(uc.ids.New())
	trace := uc.trace.scoped(runID)
	r, err := uc.reports.FindByID(ctx, id)
	if err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageJob, "加载报告失败", err)
		if errors.Is(err, reportdomain.ErrNotFound) {
			return fmt.Errorf("report: %s not found: %w", reportID, err)
		}
		return fmt.Errorf("report: load report: %w", err)
	}
	source := r.Source()
	if strings.TrimSpace(source.StoragePath) == "" {
		err := errors.New("report: source file path is missing")
		trace.fail(ctx, id, reportdomain.TraceStageLoad, "源文件路径为空", err)
		return err
	}
	trace.info(ctx, id, reportdomain.TraceStageJob, "解析任务开始",
		fld("filename", source.Filename),
		fld("contentType", source.ContentType),
	)

	loadStart := time.Now()
	data, err := uc.files.Load(ctx, source.StoragePath)
	if err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageLoad, "读取源文件失败", err, fld("storagePath", source.StoragePath))
		return fmt.Errorf("report: load source file: %w", err)
	}
	trace.done(ctx, id, reportdomain.TraceStageLoad, "读取源文件完成", time.Since(loadStart),
		fld("filename", source.Filename),
		fld("bytes", len(data)),
	)

	if _, err := uc.parse.Execute(ctx, ParseReportCommand{
		ReportID:    reportID,
		Data:        data,
		Filename:    source.Filename,
		ContentType: source.ContentType,
		RunID:       runID,
	}); err != nil {
		return err
	}

	parsed, err := uc.reports.FindByID(ctx, id)
	if err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageJob, "重新加载解析结果失败", err)
		return fmt.Errorf("report: reload parsed report: %w", err)
	}

	sectionCount := len(parsed.Sections())
	tableCount := countTables(parsed.Sections())
	trace.info(ctx, id, reportdomain.TraceStageExtract, "开始抽取三大报表与附注",
		fld("sections", sectionCount),
		fld("tables", tableCount),
		fld("rawTextLen", len([]rune(parsed.RawText()))),
	)
	extractStart := time.Now()
	// 抽取内部的进度（识别到哪张表、模型有没有被调用）通过 sink 落成轨迹；
	// 心跳负责在模型调用这类长时间静默里证明任务还活着。
	sink := newProgressSink(trace, ctx, id)
	stopBeat := sink.startHeartbeat(reportdomain.TraceStageExtract, "抽取进行中", stageHeartbeatInterval)
	result, extractErr := uc.extractor.Extract(ctx, reportservice.ExtractionInput{
		RawText:     parsed.RawText(),
		Sections:    parsed.Sections(),
		Filename:    source.Filename,
		ContentType: source.ContentType,
		Progress:    sink.Reporter(),
	})
	stopBeat()
	if extractErr != nil {
		trace.fail(ctx, id, reportdomain.TraceStageExtract, "抽取失败", extractErr)
		uc.logger.Error("extract statements failed",
			"reportId", reportID,
			"error", extractErr,
		)
		_ = uc.enqueueIndex(ctx, id)
		return fmt.Errorf("report: extract statements: %w", extractErr)
	}
	fields := []reportdomain.TraceField{
		fld("method", result.Method),
		fld("statements", len(result.Statements)),
		fld("notes", len(result.Notes)),
	}
	if !result.Company.IsEmpty() {
		fields = append(fields, fld("company", result.Company.CompanyName))
	}
	for _, s := range result.Statements {
		fields = append(fields, fld(string(s.Kind), len(s.Items)))
	}
	trace.done(ctx, id, reportdomain.TraceStageExtract, "抽取完成", time.Since(extractStart), fields...)
	if len(result.Statements) == 0 {
		trace.warn(ctx, id, reportdomain.TraceStageExtract, "抽取完成但没有识别出任何报表，请检查表格结构与规则/模型配置")
	}
	uc.logger.Info("extract statements done",
		"reportId", reportID,
		"method", result.Method,
		"statementCount", len(result.Statements),
		"noteCount", len(result.Notes),
		"companyDetected", !result.Company.IsEmpty(),
	)

	// 用户未填写的公司信息用抽取结果补齐（用户值优先），并单独持久化。
	if parsed.ApplyExtractedCompanyInfo(result.Company) {
		if err := uc.reports.Save(ctx, parsed); err != nil {
			trace.fail(ctx, id, reportdomain.TraceStageSave, "保存公司信息失败", err)
			return fmt.Errorf("report: save extracted company info: %w", err)
		}
		trace.info(ctx, id, reportdomain.TraceStageSave, "补齐公司信息",
			fld("companyName", result.Company.CompanyName),
			fld("stockCode", result.Company.StockCode),
			fld("period", result.Company.Period),
		)
	}

	saveStart := time.Now()
	if err := uc.writer.save(ctx, id, owner, result.Method, result, parsed.Company().Period, runID); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageSave, "写入解析产物失败", err)
		_ = uc.enqueueIndex(ctx, id)
		return err
	}
	trace.done(ctx, id, reportdomain.TraceStageSave, "写入解析产物完成", time.Since(saveStart),
		fld("statements", len(result.Statements)),
		fld("notes", len(result.Notes)),
	)

	if err := uc.enqueueIndex(ctx, id); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageIndex, "提交向量化任务失败", err)
		return fmt.Errorf("report: enqueue index job: %w", err)
	}
	trace.info(ctx, id, reportdomain.TraceStageIndex, "已提交向量化任务")
	return nil
}

func (uc *RunParseJobUseCase) enqueueIndex(ctx context.Context, reportID reportdomain.ReportId) error {
	if uc.enqueue == nil {
		return nil
	}
	_, err := uc.enqueue.Index(ctx, reportID.String())
	return err
}

// extractionMethod 归一化抽取方式：空白时按规则抽取记，避免同一次结果
// 在新旧两张表里写法不同。
func extractionMethod(raw string) string {
	method := strings.TrimSpace(raw)
	if method == "" {
		return "rule"
	}
	return method
}
