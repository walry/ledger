package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// ParseReportUseCase 解析报告：加载聚合、标记解析中、调用解析端口、写回解析结果。
type ParseReportUseCase struct {
	repo   reportdomain.Repository
	parser reportservice.Parser
	ids    idgen.Generator
	clk    clock.Clock
	bus    ddd.EventBus
	logger *slog.Logger
	trace  *tracer
}

// NewParseReportUseCase 创建解析报告用例。
func NewParseReportUseCase(repo reportdomain.Repository, parser reportservice.Parser, traces reportdomain.TraceRepository, ids idgen.Generator, clk clock.Clock, bus ddd.EventBus) *ParseReportUseCase {
	return NewParseReportUseCaseWithLogger(repo, parser, traces, ids, clk, bus, slog.Default())
}

// NewParseReportUseCaseWithLogger 创建带指定 logger 的解析报告用例。
func NewParseReportUseCaseWithLogger(repo reportdomain.Repository, parser reportservice.Parser, traces reportdomain.TraceRepository, ids idgen.Generator, clk clock.Clock, bus ddd.EventBus, logger *slog.Logger) *ParseReportUseCase {
	if logger == nil {
		logger = slog.Default()
	}
	return &ParseReportUseCase{
		repo: repo, parser: parser, ids: ids, clk: clk, bus: bus, logger: logger,
		trace: newTracer(traces, clk, logger),
	}
}

// Execute 执行解析。
func (uc *ParseReportUseCase) Execute(ctx context.Context, cmd ParseReportCommand) (ParseReportResult, error) {
	id := reportdomain.NewReportId(cmd.ReportID)
	// 解析这一步的日志也要归到某一次尝试上：调用方给了 run id 就跟着它，
	// 没给（手动解析）就自己造一个，绝不写进「无主」那一组。
	runID := cmd.RunID
	if runID == "" {
		runID = reportdomain.RunId(uc.ids.New())
	}
	trace := uc.trace.scoped(runID)
	r, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			trace.fail(ctx, id, reportdomain.TraceStageParse, "加载报告失败", err)
			return ParseReportResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		trace.fail(ctx, id, reportdomain.TraceStageParse, "加载报告失败", err)
		return ParseReportResult{}, fmt.Errorf("report: load report: %w", err)
	}
	if err := r.MarkParsing(); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageParse, "标记解析中失败", err)
		return ParseReportResult{}, fmt.Errorf("report: mark parsing: %w", err)
	}
	start := time.Now()
	trace.info(ctx, id, reportdomain.TraceStageParse, "开始解析文档",
		fld("filename", cmd.Filename),
		fld("contentType", cmd.ContentType),
		fld("bytes", len(cmd.Data)),
	)

	// 解析一层层往下（PDF 逐页、Excel 逐表），内部进度经 sink 落成轨迹；
	// 心跳覆盖「整页提取很久没有输出」这类静默。
	sink := newProgressSink(trace, ctx, id)
	stopBeat := sink.startHeartbeat(reportdomain.TraceStageParse, "解析进行中", stageHeartbeatInterval)
	doc, parseErr := uc.parser.Parse(ctx, reportservice.ParseInput{
		Data:        cmd.Data,
		Filename:    cmd.Filename,
		ContentType: cmd.ContentType,
		Progress:    sink.Reporter(),
	})
	stopBeat()
	if parseErr != nil {
		r.MarkFailed(parseErr.Error(), uc.clk.Now())
		if err := uc.repo.Save(ctx, r); err != nil {
			trace.fail(ctx, id, reportdomain.TraceStageParse, "解析失败且回写状态失败", parseErr)
			return ParseReportResult{}, fmt.Errorf("report: save failed report: %w", err)
		}
		if err := publishEvents(ctx, uc.bus, r.PullEvents()); err != nil {
			trace.fail(ctx, id, reportdomain.TraceStageParse, "解析失败且事件发布失败", parseErr)
			return ParseReportResult{}, fmt.Errorf("report: publish events: %w", err)
		}
		trace.fail(ctx, id, reportdomain.TraceStageParse, "解析文档失败", parseErr, fld("filename", cmd.Filename))
		uc.logger.Error("parse report failed",
			"reportId", cmd.ReportID,
			"filename", cmd.Filename,
			"contentType", cmd.ContentType,
			"error", parseErr,
		)
		return ParseReportResult{}, fmt.Errorf("report: parse: %w", parseErr)
	}

	if err := r.MarkParsed(doc, uc.ids, uc.clk.Now()); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageParse, "写回解析结果失败", err)
		return ParseReportResult{}, fmt.Errorf("report: mark parsed: %w", err)
	}
	if err := uc.repo.Save(ctx, r); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageParse, "保存解析结果失败", err)
		return ParseReportResult{}, fmt.Errorf("report: save report: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, r.PullEvents()); err != nil {
		trace.fail(ctx, id, reportdomain.TraceStageParse, "发布解析事件失败", err)
		return ParseReportResult{}, fmt.Errorf("report: publish events: %w", err)
	}
	tableCount := countTables(r.Sections())
	sectionCount := len(r.Sections())
	rawTextLen := len([]rune(r.RawText()))
	trace.done(ctx, id, reportdomain.TraceStageParse, "解析文档完成", time.Since(start),
		fld("sections", sectionCount),
		fld("tables", tableCount),
		fld("rawTextLen", rawTextLen),
	)
	// 空产物是最常见的「解析成功但抽不出数」根因，直接给出提示。
	if sectionCount == 0 {
		trace.warn(ctx, id, reportdomain.TraceStageParse, "解析完成但没有得到任何章节，后续抽取必然为空")
	} else if tableCount == 0 {
		trace.warn(ctx, id, reportdomain.TraceStageParse, "解析完成但没有识别到任何表格，数值抽取可能为空")
	}
	uc.logger.Info("parse report done",
		"reportId", r.ID().String(),
		"filename", cmd.Filename,
		"contentType", cmd.ContentType,
		"sectionCount", sectionCount,
		"tableCount", tableCount,
		"rawTextLen", len(r.RawText()),
		"duration", time.Since(start),
	)
	return ParseReportResult{ReportID: r.ID().String(), SectionCount: sectionCount}, nil
}
