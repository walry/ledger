package report

import (
	"context"
	"errors"
	"fmt"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// GetReportUseCase 查询单个报告详情。
//
// 报表与附注都读「当前有效」的那一版解析产物：报表来自有效事实视图，
// 附注来自最新一次成功 run。两者口径一致，不会出现「表是新的、附注是旧的」。
type GetReportUseCase struct {
	repo      reportdomain.Repository
	snapshots reportdomain.SnapshotRepository
	notes     reportdomain.NoteRepository
	jobs      reportdomain.JobRepository
}

// NewGetReportUseCase 创建查询报告用例。
func NewGetReportUseCase(
	repo reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	notes reportdomain.NoteRepository,
	jobs reportdomain.JobRepository,
) *GetReportUseCase {
	return &GetReportUseCase{repo: repo, snapshots: snapshots, notes: notes, jobs: jobs}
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
	if uc.snapshots != nil {
		snapshot, err := uc.snapshots.Load(ctx, id)
		if err != nil {
			return GetReportResult{}, fmt.Errorf("report: load snapshot: %w", err)
		}
		for _, stmt := range snapshot.Statements() {
			statements = append(statements, statementDTO(snapshot, stmt))
		}
	}
	if uc.notes != nil {
		noteRows, err := uc.notes.ListByReport(ctx, id)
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
	company := r.Company()
	return GetReportResult{
		ReportID:      r.ID().String(),
		Name:          r.Name(),
		Status:        r.Status().String(),
		ContentType:   r.Source().ContentType,
		Filename:      r.Source().Filename,
		StoragePath:   r.Source().StoragePath,
		FailureReason: r.FailureReason(),
		SectionCount:  len(sections),
		StockCode:     company.StockCode,
		CompanyName:   company.CompanyName,
		ReportPeriod:  company.Period,
		Currency:      company.Currency,
		CompanySource: company.Source,
		Sections:      sections,
		Statements:    statements,
		Notes:         notes,
		Jobs:          jobs,
	}, nil
}

// statementDTO 把一张报表快照翻译成对外的 DTO。
//
// 每个行项目按列序展开成 Cells，前端据此动态生成金额列。取值一律是
// 报表披露单位（不是元），前端按 Unit 自行换算展示。
func statementDTO(snapshot *reportdomain.ReportSnapshot, stmt *reportdomain.StatementSnapshot) StatementDTO {
	columns := make([]string, 0, len(stmt.Periods())+len(stmt.ExtraColumns()))
	periods := make([]PeriodDTO, 0, len(stmt.Periods()))
	for _, ref := range stmt.Periods() {
		columns = append(columns, ref.Label())
		p := ref.Period()
		periods = append(periods, PeriodDTO{
			Ordinal:  ref.Ordinal(),
			Label:    p.Label(),
			Start:    p.Start().Format("2006-01-02"),
			End:      p.End().Format("2006-01-02"),
			Duration: p.Duration().String(),
		})
	}
	// 第三列起（季报的「年初至今」）无法归约成期间的，原样附在后面，不猜语义。
	columns = append(columns, stmt.ExtraColumns()...)

	statementID := reportdomain.StatementKey(stmt.Kind(), stmt.Scope())
	ordinals := cellOrdinals(stmt)
	items := make([]StatementItemDTO, 0, len(stmt.Rows()))
	for _, row := range stmt.Rows() {
		cells := make([]StatementCellDTO, 0, len(ordinals))
		views := make([]reportdomain.CellView, 0, len(ordinals))
		for _, ordinal := range ordinals {
			view := snapshot.CellView(stmt, row, ordinal)
			views = append(views, view)
			cells = append(cells, StatementCellDTO{
				Ordinal:    ordinal,
				Machine:    view.Machine(),
				Manual:     view.Manual(),
				Value:      view.Value(),
				Text:       view.Text(),
				TextManual: view.TextManual(),
				Confirmed:  view.Confirmed(),
			})
		}
		// 一行上只要有一列被校对过，行尾就标「人工」，弹窗里记得住最近一次的校对人。
		var mark reportdomain.CellView
		for _, view := range views {
			if view.Confirmed() {
				mark = view
				break
			}
		}
		var modifiedAt *time.Time
		if mark.Confirmed() {
			t := mark.ModifiedAt()
			modifiedAt = &t
		}
		item := StatementItemDTO{
			StatementID: statementID,
			Label:       row.Label(),
			Section:     row.Section(),
			Level:       row.Level(),
			SortOrder:   row.SortOrder(),
			Cells:       cells,
			Confirmed:   mark.Confirmed(),
			ModifiedBy:  mark.ModifiedBy(),
			ModifiedAt:  modifiedAt,
			IsTotal:     row.IsTotal(),
			Source:      rowSourceDTO(row.Source()),
		}
		items = append(items, item)
	}
	return StatementDTO{
		StatementID: statementID,
		Kind:        stmt.Kind().String(),
		Scope:       stmt.Scope().String(),
		Title:       stmt.Title(),
		Period:      stmt.SourcePeriod(),
		Currency:    stmt.Currency(),
		Unit:        stmt.Unit(),
		Columns:     columns,
		Periods:     periods,
		Method:      snapshot.Method(),
		Items:       items,
	}
}

// rowSourceDTO 把行来源转成 DTO；来源缺失时返回 nil，前端据此不显示「来源」。
func rowSourceDTO(src reportdomain.RowSource) *RowSourceDTO {
	if src.IsZero() {
		return nil
	}
	return &RowSourceDTO{
		Page:  src.Page(),
		Table: src.Table(),
		Row:   src.RowIndex(),
		Text:  src.Text(),
	}
}

// cellOrdinals 返回一张报表实际有取值的列序。
//
// 取自期间绑定而不是固定写 0、1：季报可能只声明了本季度与年初至今，
// 硬取第 1 列会拿到一个不存在的期间，前端就会多画一列空表头。
func cellOrdinals(stmt *reportdomain.StatementSnapshot) []int {
	refs := stmt.Periods()
	ordinals := make([]int, 0, len(refs))
	for _, ref := range refs {
		ordinals = append(ordinals, ref.Ordinal())
	}
	return ordinals
}
