package report

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
)

// UpdateStatementOverrideUseCase 写入/更新报表行的值（人工校对）。
//
// 校对的落库键从「statementId + 行号」改成了「口径 + 科目 + 期间」：
// 人工改的是「这个科目这一期是多少钱」，不是「这张表第 7 行」。
// 按行号存的话，换一次解析行号一变，校对就挂到了别的行上，而且没人会发现。
//
// 对外接口这一版仍按行号定位（前端 M6 才改），进来之后翻译成科目 + 期间。
type UpdateStatementOverrideUseCase struct {
	snapshots reportdomain.SnapshotRepository
	overrides reportdomain.FactOverrideRepository
	clk       clock.Clock
}

// NewUpdateStatementOverrideUseCase 创建校对用例。
func NewUpdateStatementOverrideUseCase(
	snapshots reportdomain.SnapshotRepository,
	overrides reportdomain.FactOverrideRepository,
	clk clock.Clock,
) *UpdateStatementOverrideUseCase {
	return &UpdateStatementOverrideUseCase{snapshots: snapshots, overrides: overrides, clk: clk}
}

// OverrideCell 是一列上的人工值。
//
// Value 是报表披露单位下的数值（和页面上看到的一致），落库前按表头的
// unit_factor 折算成元：库里只存一种量纲。
type OverrideCell struct {
	Ordinal int
	Value   *float64
	Text    string
}

// UpdateStatementOverrideCommand 是写入校对的入参。
//
// 按列序传 Cells：季报有三列时同样能逐列校对，不必假想「只有本期和上期」。
type UpdateStatementOverrideCommand struct {
	ReportID    string
	StatementID string
	SortOrder   int
	Cells       []OverrideCell
	Confirmed   bool
}

// Execute 校验报表归属后写入校对值。
func (uc *UpdateStatementOverrideUseCase) Execute(ctx context.Context, cmd UpdateStatementOverrideCommand) error {
	if strings.TrimSpace(cmd.ReportID) == "" || strings.TrimSpace(cmd.StatementID) == "" {
		return errors.New("report: report id and statement id are required")
	}
	target, err := locateRow(ctx, uc.snapshots, cmd.ReportID, cmd.StatementID, cmd.SortOrder)
	if err != nil {
		return err
	}
	if !cmd.Confirmed {
		return resetOverride(ctx, uc.overrides, cmd.ReportID, target)
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	now := uc.clk.Now()
	reportID := reportdomain.NewReportId(cmd.ReportID)
	for _, cell := range cmd.Cells {
		periodID, ok := target.periodID(cell.Ordinal)
		if !ok {
			return fmt.Errorf("report: statement %s has no column %d", cmd.StatementID, cell.Ordinal)
		}
		if cell.Value == nil && strings.TrimSpace(cell.Text) == "" {
			// 这一列没填就没表态，删掉旧校对比写一条空值更符合直觉。
			if err := uc.overrides.Reset(ctx, reportID, target.scope, target.code, periodID); err != nil {
				return fmt.Errorf("report: reset override: %w", err)
			}
			continue
		}
		o, err := reportdomain.NewFactOverride(
			reportID, target.scope, target.code, periodID,
			scaleToYuan(cell.Value, target.scale), cell.Text, owner.String(), true, now,
		)
		if err != nil {
			return err
		}
		if err := uc.overrides.Upsert(ctx, o); err != nil {
			return fmt.Errorf("report: save override: %w", err)
		}
	}
	return nil
}

// ResetStatementOverrideUseCase 撤销报表行的值校对。
type ResetStatementOverrideUseCase struct {
	snapshots reportdomain.SnapshotRepository
	overrides reportdomain.FactOverrideRepository
}

// NewResetStatementOverrideUseCase 创建撤销校对用例。
func NewResetStatementOverrideUseCase(
	snapshots reportdomain.SnapshotRepository,
	overrides reportdomain.FactOverrideRepository,
) *ResetStatementOverrideUseCase {
	return &ResetStatementOverrideUseCase{snapshots: snapshots, overrides: overrides}
}

// ResetStatementOverrideCommand 是撤销校对的入参。
type ResetStatementOverrideCommand struct {
	ReportID    string
	StatementID string
	SortOrder   int
}

// Execute 撤销一行校对。
func (uc *ResetStatementOverrideUseCase) Execute(ctx context.Context, cmd ResetStatementOverrideCommand) error {
	target, err := locateRow(ctx, uc.snapshots, cmd.ReportID, cmd.StatementID, cmd.SortOrder)
	if err != nil {
		return err
	}
	return resetOverride(ctx, uc.overrides, cmd.ReportID, target)
}

// overrideTarget 是一行被校对的目标：科目 + 期间绑定 + 单位系数。
//
// 期间按列序现查而不是预存两个槽位：一张表有几列由解析结果决定，
// 写死两列等于替解析器假设「不存在第三列」。
type overrideTarget struct {
	scope   reportdomain.StatementScope
	code    string
	scale   float64
	periods map[int]int64
}

// periodID 返回某列对应的期间主键。
func (t overrideTarget) periodID(ordinal int) (int64, bool) {
	id, ok := t.periods[ordinal]
	return id, ok
}

// locateRow 定位一行，并校验它已经映射到科目。
//
// 未映射的行没有科目代码，人工值无处可挂——先映射再校对。
func locateRow(
	ctx context.Context,
	snapshots reportdomain.SnapshotRepository,
	rawReportID, rawStatementID string,
	sortOrder int,
) (overrideTarget, error) {
	if strings.TrimSpace(rawReportID) == "" {
		return overrideTarget{}, errors.New("report: report id is required")
	}
	kind, scope, err := reportdomain.ParseStatementKey(rawStatementID)
	if err != nil {
		return overrideTarget{}, err
	}
	snapshot, err := snapshots.Load(ctx, reportdomain.NewReportId(rawReportID))
	if err != nil {
		return overrideTarget{}, fmt.Errorf("report: load snapshot: %w", err)
	}
	stmt := snapshot.Statement(kind, scope)
	if stmt == nil {
		return overrideTarget{}, fmt.Errorf("report: statement %s not found", rawStatementID)
	}
	row, ok := stmt.RowAt(sortOrder)
	if !ok {
		return overrideTarget{}, fmt.Errorf("report: statement row %d not found", sortOrder)
	}
	code := row.Mapping().Code()
	if code == "" {
		return overrideTarget{}, fmt.Errorf("report: row %d is not mapped to an account", sortOrder)
	}
	target := overrideTarget{
		scope: scope, code: code, scale: stmt.UnitFactor(),
		periods: make(map[int]int64, len(stmt.Periods())),
	}
	if !reportdomain.ScalesWithUnit(code) {
		target.scale = 1
	}
	for _, ref := range stmt.Periods() {
		target.periods[ref.Ordinal()] = ref.ID()
	}
	if len(target.periods) == 0 {
		return overrideTarget{}, fmt.Errorf("report: statement %s has no period columns", rawStatementID)
	}
	return target, nil
}

// resetOverride 删除这一行所有列上的人工值。
func resetOverride(ctx context.Context, overrides reportdomain.FactOverrideRepository, rawReportID string, target overrideTarget) error {
	reportID := reportdomain.NewReportId(rawReportID)
	for _, periodID := range target.periods {
		if err := overrides.Reset(ctx, reportID, target.scope, target.code, periodID); err != nil {
			return fmt.Errorf("report: reset override: %w", err)
		}
	}
	return nil
}

// scaleToYuan 把披露单位下的数值折成元。
func scaleToYuan(v *float64, scale float64) *float64 {
	if v == nil || scale == 0 || scale == 1 {
		return v
	}
	out := *v * scale
	return &out
}
