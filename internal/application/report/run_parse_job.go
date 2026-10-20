package report

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// RunParseJobUseCase 执行一份报告的解析、三大报表/附注抽取与结果落库。
type RunParseJobUseCase struct {
	reports    reportdomain.Repository
	statements reportdomain.StatementRepository
	files      FileLoader
	parse      *ParseReportUseCase
	extractor  reportservice.Extractor
	enqueue    *EnqueueJobUseCase
	ids        idgen.Generator
	clk        clock.Clock
}

// NewRunParseJobUseCase 创建解析任务用例。
func NewRunParseJobUseCase(
	reports reportdomain.Repository,
	statements reportdomain.StatementRepository,
	files FileLoader,
	parse *ParseReportUseCase,
	extractor reportservice.Extractor,
	enqueue *EnqueueJobUseCase,
	ids idgen.Generator,
	clk clock.Clock,
) *RunParseJobUseCase {
	return &RunParseJobUseCase{
		reports: reports, statements: statements, files: files, parse: parse,
		extractor: extractor, enqueue: enqueue, ids: ids, clk: clk,
	}
}

// Execute 执行解析任务。
func (uc *RunParseJobUseCase) Execute(ctx context.Context, reportID string) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	r, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(reportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return fmt.Errorf("report: %s not found: %w", reportID, err)
		}
		return fmt.Errorf("report: load report: %w", err)
	}
	source := r.Source()
	if strings.TrimSpace(source.StoragePath) == "" {
		return errors.New("report: source file path is missing")
	}
	data, err := uc.files.Load(ctx, source.StoragePath)
	if err != nil {
		return fmt.Errorf("report: load source file: %w", err)
	}

	if _, err := uc.parse.Execute(ctx, ParseReportCommand{
		ReportID:    reportID,
		Data:        data,
		Filename:    source.Filename,
		ContentType: source.ContentType,
	}); err != nil {
		return err
	}

	parsed, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(reportID))
	if err != nil {
		return fmt.Errorf("report: reload parsed report: %w", err)
	}

	result, extractErr := uc.extractor.Extract(ctx, reportservice.ExtractionInput{
		RawText:     parsed.RawText(),
		Sections:    parsed.Sections(),
		Filename:    source.Filename,
		ContentType: source.ContentType,
	})
	if extractErr != nil {
		_ = uc.enqueueIndex(ctx, reportID)
		return fmt.Errorf("report: extract statements: %w", extractErr)
	}

	statements, notes, err := buildExtraction(owner, parsed.ID(), result, uc.ids, uc.clk.Now())
	if err != nil {
		_ = uc.enqueueIndex(ctx, reportID)
		return err
	}
	if err := uc.statements.Replace(ctx, parsed.ID(), statements, notes); err != nil {
		_ = uc.enqueueIndex(ctx, reportID)
		return fmt.Errorf("report: save extracted statements: %w", err)
	}
	if err := uc.enqueueIndex(ctx, reportID); err != nil {
		return fmt.Errorf("report: enqueue index job: %w", err)
	}
	return nil
}

func (uc *RunParseJobUseCase) enqueueIndex(ctx context.Context, reportID string) error {
	if uc.enqueue == nil {
		return nil
	}
	_, err := uc.enqueue.Index(ctx, reportID)
	return err
}

func buildExtraction(
	owner ddd.OwnerID,
	reportID reportdomain.ReportId,
	in reportservice.ExtractionResult,
	ids idgen.Generator,
	now time.Time,
) ([]*reportdomain.Statement, []*reportdomain.Note, error) {
	method := strings.TrimSpace(in.Method)
	if method == "" {
		method = "rule"
	}
	statements := make([]*reportdomain.Statement, 0, len(in.Statements))
	for _, s := range in.Statements {
		stmt, err := reportdomain.NewStatement(
			reportdomain.StatementId(ids.New()),
			reportID,
			owner,
			s.Kind,
			s.Scope,
			s.Title,
			s.Period,
			s.Currency,
			s.Unit,
			s.Columns,
			method,
			now,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("report: build statement: %w", err)
		}
		for _, item := range s.Items {
			built, err := reportdomain.NewStatementItem(
				item.Label,
				item.Section,
				item.Level,
				item.SortOrder,
				item.Current,
				item.Prior,
				item.CurrentText,
				item.PriorText,
				item.IsTotal,
			)
			if err != nil {
				continue
			}
			stmt.AddItem(built)
		}
		statements = append(statements, stmt)
	}

	notes := make([]*reportdomain.Note, 0, len(in.Notes))
	for _, n := range in.Notes {
		note, err := reportdomain.NewNote(
			reportdomain.NoteId(ids.New()),
			reportID,
			owner,
			n.NoteNo,
			n.NoteType,
			n.Title,
			n.Content,
			n.SortOrder,
			method,
			now,
		)
		if err != nil {
			continue
		}
		notes = append(notes, note)
	}
	return statements, notes, nil
}
