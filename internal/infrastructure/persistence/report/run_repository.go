package report

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// RunRepository 是 domain.RunRepository 的 GORM 实现。
//
// 与 StatementRepository.Replace 的根本区别：Replace 是「删了再写」，
// 同一份报告的机器抽取值只留最后一版；SaveRun 是「只追加」，
// 每次解析都是新的一行 revision，任意两次可以逐科目 diff。
type RunRepository struct {
	db *gorm.DB
}

// NewRunRepository constructs the repository.
func NewRunRepository(db *gorm.DB) *RunRepository { return &RunRepository{db: db} }

var _ domain.RunRepository = (*RunRepository)(nil)

// SaveRun 单事务写入 run 头与全部子表（表头、行目录、事实、勾稽结果）。
//
// 事务边界覆盖整个 run：库里不允许出现「表头写了、事实没写」的半截产物。
// 解析过程中的失败（抽不到表、LLM 超时）发生在调用 SaveRun 之前，由
// report_jobs 与 trace 记录；SaveRun 自身的失败只会是约束冲突或连接中断，
// 这时留下半截行没有任何排查价值，只会污染后续查询。
//
// 同一 run id 重复保存视为重试：先覆盖 run 头，再清空子表重写，
// 避免任务重试时撞主键。revision 冲突（并发解析同一报告）会由
// ux_report_parse_runs_report_revision 拒绝，调用方需要取下一个版本号。
func (r *RunRepository) SaveRun(ctx context.Context, run *domain.ParseRun) error {
	if run == nil {
		return errors.New("report: parse run is required")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if run.OwnerID() != owner {
		return errors.New("report: parse run owner mismatch")
	}
	reportID := run.ReportID()
	if reportID.IsZero() {
		return errors.New("report: parse run report id is required")
	}
	runID := run.ID().String()

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var root ReportRow
		err := tx.Where("id = ? AND user_id = ?", reportID.String(), owner.String()).First(&root).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}

		// 先清子表再写：同一 run 的重试会走到这里，不先删就会撞主键。
		for _, model := range []any{&FactRow{}, &FactDirRow{}, &StatementHeaderRow{}, &CheckRow{}, &NoteRow{}} {
			if err := tx.Where("run_id = ?", runID).Delete(model).Error; err != nil {
				return err
			}
		}
		if err := tx.Save(runToRow(run)).Error; err != nil {
			return wrapRevisionConflict(err)
		}

		headerRows := make([]StatementHeaderRow, 0, len(run.Statements()))
		dirRows := make([]FactDirRow, 0, 64)
		factRows := make([]FactRow, 0, 128)
		for _, stmt := range run.Statements() {
			header, err := headerToRow(runID, stmt)
			if err != nil {
				return err
			}
			headerRows = append(headerRows, *header)
			for _, row := range stmt.Rows() {
				dirRows = append(dirRows, *factDirToRow(runID, stmt.Kind(), stmt.Scope(), row))
			}
			for _, f := range stmt.Facts() {
				factRows = append(factRows, *factToRow(runID, reportID.String(), stmt.Kind(), stmt.Scope(), f))
			}
		}
		checkRows := make([]CheckRow, 0, len(run.Checks()))
		for _, c := range run.Checks() {
			checkRows = append(checkRows, *checkToRow(runID, c))
		}
		noteRows := make([]NoteRow, 0, len(run.Notes()))
		for _, n := range run.Notes() {
			noteRows = append(noteRows, *noteToRow(n))
		}

		if len(headerRows) > 0 {
			if err := tx.Create(&headerRows).Error; err != nil {
				return fmt.Errorf("report: save statement headers: %w", err)
			}
		}
		if len(dirRows) > 0 {
			if err := tx.CreateInBatches(&dirRows, insertBatchSize).Error; err != nil {
				return fmt.Errorf("report: save fact rows: %w", err)
			}
		}
		if len(factRows) > 0 {
			if err := tx.CreateInBatches(&factRows, insertBatchSize).Error; err != nil {
				return fmt.Errorf("report: save facts: %w", err)
			}
		}
		if len(checkRows) > 0 {
			if err := tx.Create(&checkRows).Error; err != nil {
				return fmt.Errorf("report: save checks: %w", err)
			}
		}
		if len(noteRows) > 0 {
			if err := tx.CreateInBatches(&noteRows, insertBatchSize).Error; err != nil {
				return fmt.Errorf("report: save notes: %w", err)
			}
		}
		return nil
	})
}

// FindLatest 返回该报告最新一次成功解析（子表一并加载）。
func (r *RunRepository) FindLatest(ctx context.Context, reportID domain.ReportId) (*domain.ParseRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var row ParseRunRow
	err = r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ? AND status = ?", reportID.String(), owner.String(), domain.RunSucceeded.String()).
		Order("revision desc").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrRunNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.loadRun(ctx, &row)
}

// FindByRevision 返回指定版本（子表一并加载）。
func (r *RunRepository) FindByRevision(ctx context.Context, reportID domain.ReportId, revision int) (*domain.ParseRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var row ParseRunRow
	err = r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ? AND revision = ?", reportID.String(), owner.String(), revision).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrRunNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.loadRun(ctx, &row)
}

// ListByReport 按版本倒序返回解析头（不含子表）。
//
// 列表页只需要「第几次、什么时候、成功还是失败」，把上千条事实一起读出来
// 纯属浪费；要看内容再按 revision 取明细。
func (r *RunRepository) ListByReport(ctx context.Context, reportID domain.ReportId) ([]*domain.ParseRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []ParseRunRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
		Order("revision desc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.ParseRun, 0, len(rows))
	for i := range rows {
		run, err := runFromRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, nil
}

// NextRevision 返回该报告下一个可用的版本号。
//
// 用 max + 1 而不是 count + 1：失败的 run 同样占号，删掉中间某次解析后
// count 会撞上已有的号，而 max 不会。
func (r *RunRepository) NextRevision(ctx context.Context, reportID domain.ReportId) (int, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return 0, err
	}
	var next int64
	if err := r.db.WithContext(ctx).Model(&ParseRunRow{}).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
		Select("coalesce(max(revision), 0) + 1").
		Scan(&next).Error; err != nil {
		return 0, err
	}
	return int(next), nil
}

// loadRun 把一个 run 头连同全部子表装配成领域对象。
func (r *RunRepository) loadRun(ctx context.Context, header *ParseRunRow) (*domain.ParseRun, error) {
	run, err := runFromRow(header)
	if err != nil {
		return nil, err
	}
	db := r.db.WithContext(ctx)
	runID := header.ID

	var headers []StatementHeaderRow
	if err := db.Where("run_id = ?", runID).Order("kind asc, scope asc").Find(&headers).Error; err != nil {
		return nil, err
	}
	var dirs []FactDirRow
	if err := db.Where("run_id = ?", runID).Order("kind asc, scope asc, sort_order asc").Find(&dirs).Error; err != nil {
		return nil, err
	}
	var facts []FactRow
	if err := db.Where("run_id = ?", runID).
		Order("kind asc, scope asc, sort_order asc, account_code asc, period_id asc").
		Find(&facts).Error; err != nil {
		return nil, err
	}
	var checks []CheckRow
	if err := db.Where("run_id = ?", runID).Order("scope asc, check_code asc").Find(&checks).Error; err != nil {
		return nil, err
	}
	var notes []NoteRow
	if err := db.Where("run_id = ?", runID).Order("sort_order asc, id asc").Find(&notes).Error; err != nil {
		return nil, err
	}

	periods, err := r.loadPeriods(db, headers)
	if err != nil {
		return nil, err
	}

	for i := range checks {
		if rec, ok := checkFromRow(&checks[i]); ok {
			if err := run.AddCheck(rec); err != nil {
				return nil, err
			}
		}
	}
	for i := range notes {
		if err := run.AddNote(noteFromRow(&notes[i])); err != nil {
			return nil, err
		}
	}

	dirsByKey := make(map[string][]*domain.Row, len(headers))
	for i := range dirs {
		key := statementKey(dirs[i].Kind, dirs[i].Scope)
		dirsByKey[key] = append(dirsByKey[key], factDirFromRow(&dirs[i]))
	}
	factsByKey := make(map[string][]domain.Fact, len(headers))
	for i := range facts {
		key := statementKey(facts[i].Kind, facts[i].Scope)
		factsByKey[key] = append(factsByKey[key], factFromRow(&facts[i]))
	}

	for i := range headers {
		stmt, err := statementFromHeader(&headers[i], periods)
		if err != nil {
			return nil, err
		}
		key := statementKey(headers[i].Kind, headers[i].Scope)
		for _, row := range dirsByKey[key] {
			if err := stmt.AddRow(row); err != nil {
				return nil, fmt.Errorf("report: load rows of run %s: %w", runID, err)
			}
		}
		for _, f := range factsByKey[key] {
			if err := stmt.AddFact(f); err != nil {
				return nil, fmt.Errorf("report: load facts of run %s: %w", runID, err)
			}
		}
		if err := run.AddStatement(stmt); err != nil {
			return nil, err
		}
	}
	return run, nil
}

// loadPeriods 批量读回表头引用的期间维度。
//
// 缺行说明 dim_period 被绕过外键删过；此时直接报错而不是跳过——
// 少一列期间意味着整列金额没有归属，静默降级只会让指标悄悄算错。
func (r *RunRepository) loadPeriods(db *gorm.DB, headers []StatementHeaderRow) (map[int64]domain.Period, error) {
	ids := make([]int64, 0, len(headers)*2)
	seen := make(map[int64]struct{}, len(headers)*2)
	for i := range headers {
		refs, err := periodsFromJSON(headers[i].Periods)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			if _, ok := seen[ref.PeriodID]; ok {
				continue
			}
			seen[ref.PeriodID] = struct{}{}
			ids = append(ids, ref.PeriodID)
		}
	}
	out := make(map[int64]domain.Period, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []PeriodRow
	if err := db.Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		p := rowToPeriod(&rows[i])
		out[p.ID()] = p
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, fmt.Errorf("report: period %d referenced by a parse run is missing", id)
		}
	}
	return out, nil
}

// statementFromHeader 由表头行重建报表（行与事实由调用方补）。
func statementFromHeader(header *StatementHeaderRow, periods map[int64]domain.Period) (*domain.ParsedStatement, error) {
	refs, err := periodsFromJSON(header.Periods)
	if err != nil {
		return nil, err
	}
	resolved := make([]domain.PeriodRef, 0, len(refs))
	for _, ref := range refs {
		p, ok := periods[ref.PeriodID]
		if !ok {
			return nil, fmt.Errorf("report: period %d is not loaded", ref.PeriodID)
		}
		resolved = append(resolved, domain.RehydratePeriodRef(ref.Ordinal, p))
	}
	stmt, err := domain.NewParsedStatement(
		domain.StatementKind(header.Kind), domain.StatementScope(header.Scope),
		header.Title, header.Currency, header.Unit, header.UnitFactor, header.SourcePeriod, resolved,
	)
	if err != nil {
		return nil, err
	}
	for _, extra := range stringsFromJSON(header.ExtraColumns) {
		stmt.AddExtraColumn(extra)
	}
	return stmt, nil
}

// statementKey 是 (<种类>, <口径>) 的复合键，用于把子表行归到对应的报表。
func statementKey(kind, scope string) string { return kind + "|" + scope }

// wrapRevisionConflict 把唯一键冲突翻译成可读的错误。
//
// 并发解析同一份报告时两个 run 会算出同一个 revision，数据库只放行一个。
// 保留原始错误以便 errors.Is/日志排查，同时补一句人能看懂的说明。
func wrapRevisionConflict(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "ux_report_parse_runs_report_revision") {
		return fmt.Errorf("report: parse run revision already taken for this report: %w", err)
	}
	return err
}
