package report

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// SnapshotRepository 是 domain.SnapshotRepository 的 GORM 实现。
//
// 它把三类数据拼成一份快照：
//
//  1. 最新一次成功的解析产物（表头、行目录、事实）——详情页要画的那张表；
//  2. v_fact_effective——跨版本合并、人工值优先之后「算指标该用的数」；
//  3. report_fact_overrides——详情页要区分「机器读的」和「人改的」。
//
// 合并规则全部留在 SQL 里（视图），Go 只做搬运。规则一旦在应用层再写一遍，
// 就有了第二个真相：页面上看到的数和指标里用的数会悄悄分家。
type SnapshotRepository struct {
	db   *gorm.DB
	runs *RunRepository
}

// NewSnapshotRepository constructs the repository.
func NewSnapshotRepository(db *gorm.DB, runs *RunRepository) *SnapshotRepository {
	return &SnapshotRepository{db: db, runs: runs}
}

var _ domain.SnapshotRepository = (*SnapshotRepository)(nil)

// Load 读取一份报告当前有效的快照。
//
// 没有成功的解析产物时返回空快照而不是错误：还没解析的报告也要能打开详情页，
// 指标要能给出「无法计算」，而不是 404 或 500。
func (r *SnapshotRepository) Load(ctx context.Context, reportID domain.ReportId) (*domain.ReportSnapshot, error) {
	if reportID.IsZero() {
		return nil, errors.New("report: snapshot report id is required")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	run, err := r.runs.FindLatest(ctx, reportID)
	if errors.Is(err, domain.ErrRunNotFound) {
		return domain.NewReportSnapshot(reportID, "", 0, "", time.Time{}, nil, nil, nil), nil
	}
	if err != nil {
		return nil, fmt.Errorf("report: load latest run: %w", err)
	}
	effective, err := r.loadEffective(ctx, reportID)
	if err != nil {
		return nil, err
	}
	overrides, err := r.loadOverrides(ctx, reportID, owner.String())
	if err != nil {
		return nil, err
	}
	parsedAt := run.StartedAt()
	if finished := run.FinishedAt(); finished != nil {
		parsedAt = *finished
	}
	return domain.NewReportSnapshot(
		reportID, run.ID(), run.Revision(), run.Method(), parsedAt,
		snapshotStatements(run), effective, overrides,
	), nil
}

// effectiveFactRow 是 v_fact_effective 的一行。
//
// 视图没有主键，也没法用 AutoMigrate 建模，只能用裸 SQL 扫进扁平结构。
type effectiveFactRow struct {
	Kind        string   `gorm:"column:kind"`
	Scope       string   `gorm:"column:scope"`
	SortOrder   int      `gorm:"column:sort_order"`
	AccountCode string   `gorm:"column:account_code"`
	PeriodID    int64    `gorm:"column:period_id"`
	Value       *float64 `gorm:"column:value"`
	RawValue    *float64 `gorm:"column:raw_value"`
	RawText     string   `gorm:"column:raw_text"`
	NullReason  string   `gorm:"column:null_reason"`
	Origin      string   `gorm:"column:origin"`
	Confidence  *float64 `gorm:"column:confidence"`
	Revision    int      `gorm:"column:revision"`
}

// loadEffective 读有效事实视图。
//
// 排序不是为了好看：同一科目多行命中时「先到先得」，行的先后决定谁的值胜出，
// 顺序随数据库心情变化，指标就会在不同请求之间跳。
func (r *SnapshotRepository) loadEffective(ctx context.Context, reportID domain.ReportId) ([]domain.EffectiveCell, error) {
	var rows []effectiveFactRow
	query := "select kind, scope, sort_order, account_code, period_id, value, raw_value, raw_text, " +
		"null_reason, origin, confidence, revision from " + EffectiveFactViewName +
		" where report_id = ? order by kind asc, scope asc, sort_order asc, account_code asc, period_id asc"
	if err := r.db.WithContext(ctx).Raw(query, reportID.String()).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("report: load effective facts: %w", err)
	}
	out := make([]domain.EffectiveCell, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		out = append(out, domain.NewEffectiveCell(
			domain.StatementKind(row.Kind), domain.StatementScope(row.Scope),
			domain.RehydrateFact(
				row.AccountCode, row.PeriodID, row.SortOrder,
				row.Value, row.RawValue, row.RawText,
				domain.NullReason(row.NullReason), domain.FactOrigin(row.Origin), row.Confidence,
			),
		))
	}
	return out, nil
}

// loadOverrides 读人工校对记录。
func (r *SnapshotRepository) loadOverrides(ctx context.Context, reportID domain.ReportId, owner string) ([]domain.FactOverride, error) {
	var rows []FactOverrideRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner).
		Order("scope asc, account_code asc, period_id asc").
		Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("report: load fact overrides: %w", err)
	}
	out := make([]domain.FactOverride, 0, len(rows))
	for i := range rows {
		out = append(out, overrideRowToDomain(&rows[i]))
	}
	return out, nil
}

// snapshotStatements 把解析产物摊平成快照里的报表。
func snapshotStatements(run *domain.ParseRun) []*domain.StatementSnapshot {
	statements := run.Statements()
	out := make([]*domain.StatementSnapshot, 0, len(statements))
	for _, stmt := range statements {
		out = append(out, domain.NewStatementSnapshot(
			stmt.Kind(), stmt.Scope(), stmt.Title(), stmt.Currency(), stmt.Unit(),
			stmt.UnitFactor(), stmt.SourcePeriod(), stmt.ExtraColumns(),
			stmt.Periods(), stmt.Rows(), stmt.Facts(),
		))
	}
	return out
}
