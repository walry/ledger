package report

import (
	"context"
	"errors"
	"fmt"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// GetReportUseCase 查询单个报告详情。
type GetReportUseCase struct {
	repo       reportdomain.Repository
	statements reportdomain.StatementRepository
	jobs       reportdomain.JobRepository
}

// NewGetReportUseCase 创建查询报告用例。
func NewGetReportUseCase(repo reportdomain.Repository, statements reportdomain.StatementRepository, jobs reportdomain.JobRepository) *GetReportUseCase {
	return &GetReportUseCase{repo: repo, statements: statements, jobs: jobs}
}

// Execute 执行查询。
func (uc *GetReportUseCase) Execute(ctx context.Context, cmd GetReportCommand) (GetReportResult, error) {
	id := reportdomain.NewReportId(cmd.ReportID)
	r, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return GetReportResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		return GetReportResult{}, fmt.Errorf("report: load report: %w", err)
	}
	sections := make([]SectionDTO, 0, len(r.Sections()))
	for _, s := range r.Sections() {
		sections = append(sections, SectionDTO{
			ID:      s.ID().String(),
			Type:    string(s.Type()),
			Title:   s.Title(),
			Level:   s.Level(),
			Order:   s.Order(),
			Content: s.Content(),
		})
	}
	statements := make([]StatementDTO, 0)
	notes := make([]NoteDTO, 0)
	if uc.statements != nil {
		rows, err := uc.statements.ListByReport(ctx, id)
		if err != nil {
			return GetReportResult{}, fmt.Errorf("report: load statements: %w", err)
		}
		for _, s := range rows {
			statements = append(statements, statementDTO(s))
		}
		noteRows, err := uc.statements.ListNotes(ctx, id)
		if err != nil {
			return GetReportResult{}, fmt.Errorf("report: load notes: %w", err)
		}
		for _, n := range noteRows {
			notes = append(notes, NoteDTO{
				NoteID:    n.ID().String(),
				NoteNo:    n.NoteNo(),
				NoteType:  n.NoteType(),
				Title:     n.Title(),
				Content:   n.Content(),
				SortOrder: n.SortOrder(),
				Method:    n.Method(),
			})
		}
	}
	jobs := make([]ReportJobDTO, 0)
	if uc.jobs != nil {
		rows, err := uc.jobs.ListByReport(ctx, id)
		if err != nil {
			return GetReportResult{}, fmt.Errorf("report: load jobs: %w", err)
		}
		for _, j := range rows {
			jobs = append(jobs, ReportJobDTO{
				JobID:       j.ID().String(),
				Kind:        j.Kind().String(),
				Status:      j.Status().String(),
				Attempts:    j.Attempts(),
				MaxAttempts: j.MaxAttempts(),
				LastError:   j.LastError(),
				RunAfter:    j.RunAfter(),
				StartedAt:   j.StartedAt(),
				FinishedAt:  j.FinishedAt(),
			})
		}
	}
	return GetReportResult{
		ReportID:      r.ID().String(),
		Name:          r.Name(),
		Status:        r.Status().String(),
		ContentType:   r.Source().ContentType,
		Filename:      r.Source().Filename,
		StoragePath:   r.Source().StoragePath,
		FailureReason: r.FailureReason(),
		SectionCount:  len(sections),
		Sections:      sections,
		Statements:    statements,
		Notes:         notes,
		Jobs:          jobs,
	}, nil
}

func statementDTO(s *reportdomain.Statement) StatementDTO {
	items := make([]StatementItemDTO, 0, len(s.Items()))
	for _, item := range s.Items() {
		items = append(items, StatementItemDTO{
			Label:       item.Label(),
			Section:     item.Section(),
			Level:       item.Level(),
			SortOrder:   item.SortOrder(),
			CurrentText: item.CurrentText(),
			PriorText:   item.PriorText(),
			Current:     item.Current(),
			Prior:       item.Prior(),
			IsTotal:     item.IsTotal(),
		})
	}
	return StatementDTO{
		StatementID: s.ID().String(),
		Kind:        s.Kind().String(),
		Scope:       s.Scope().String(),
		Title:       s.Title(),
		Period:      s.Period(),
		Currency:    s.Currency(),
		Unit:        s.Unit(),
		Columns:     s.Columns(),
		Method:      s.Method(),
		Items:       items,
	}
}
