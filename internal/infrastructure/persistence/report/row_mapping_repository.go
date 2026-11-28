package report

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// RowMappingRepository 是 domain.RowMappingRepository 的 GORM 实现。
//
// 人工映射决定写进 report_fact_rows（那里是映射唯一的落点），
// 并且必须在同一个事务里改名该行的事实科目。只改映射不改事实，会出现
// 「面板上已经映射到营业总收入，指标里还是没有」——分析师会反复点确认。
type RowMappingRepository struct {
	db *gorm.DB
}

// NewRowMappingRepository constructs the repository.
func NewRowMappingRepository(db *gorm.DB) *RowMappingRepository {
	return &RowMappingRepository{db: db}
}

var _ domain.RowMappingRepository = (*RowMappingRepository)(nil)

// Apply 把一行的人工映射写进最新一次解析，并同步该行事实的科目代码。
func (r *RowMappingRepository) Apply(
	ctx context.Context,
	reportID domain.ReportId,
	kind domain.StatementKind,
	scope domain.StatementScope,
	sortOrder int,
	mapping domain.Mapping,
) error {
	return r.ApplyAll(ctx, reportID, []domain.RowMappingChange{{
		Kind: kind, Scope: scope, SortOrder: sortOrder, Mapping: mapping,
	}})
}

// ApplyAll 在一个事务里应用一批映射改动。
//
// 映射到未映射 / 否决时，事实科目退回占位代码：数值继续留在库里供详情页回显，
// 但有效事实视图会把占位事实排除，指标立刻不再采用它。
func (r *RowMappingRepository) ApplyAll(
	ctx context.Context,
	reportID domain.ReportId,
	changes []domain.RowMappingChange,
) error {
	if reportID.IsZero() {
		return errors.New("report: mapping report id is required")
	}
	if len(changes) == 0 {
		return nil
	}
	for i, change := range changes {
		if !change.Kind.Valid() {
			return fmt.Errorf("report: change %d: invalid statement kind %q", i, change.Kind)
		}
		if !change.Scope.Valid() {
			return fmt.Errorf("report: change %d: invalid statement scope %q", i, change.Scope)
		}
		if !change.Mapping.Status().Valid() {
			return fmt.Errorf("report: change %d: invalid mapping status %q", i, change.Mapping.Status())
		}
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var root ReportRow
		err := tx.Where("id = ? AND user_id = ?", reportID.String(), owner.String()).First(&root).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}

		var run ParseRunRow
		err = tx.Where("report_id = ? AND user_id = ? AND status = ?",
			reportID.String(), owner.String(), domain.RunSucceeded.String()).
			Order("revision desc").
			First(&run).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrRunNotFound
		}
		if err != nil {
			return err
		}

		for _, change := range changes {
			if err := applyRowMapping(tx, run.ID, change); err != nil {
				return err
			}
		}
		return nil
	})
}

// applyRowMapping 在事务里改写一行映射与该行事实的科目代码。
func applyRowMapping(tx *gorm.DB, runID string, change domain.RowMappingChange) error {
	where := "run_id = ? AND kind = ? AND scope = ? AND sort_order = ?"
	args := []any{runID, change.Kind.String(), change.Scope.String(), change.SortOrder}
	var dir FactDirRow
	if err := tx.Where(where, args...).First(&dir).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrRowNotFound
		}
		return err
	}

	code := change.Mapping.Code()
	var storedCode *string
	if code != "" {
		c := code
		storedCode = &c
	}
	if err := tx.Model(&FactDirRow{}).
		Where(where, args...).
		Updates(map[string]any{
			"mapping_code":   storedCode,
			"mapping_status": change.Mapping.Status().String(),
			"mapping_conf":   change.Mapping.Confidence(),
			"mapping_by":     change.Mapping.By(),
			"mapping_at":     change.Mapping.At(),
		}).Error; err != nil {
		return fmt.Errorf("report: update row mapping: %w", err)
	}

	factCode := code
	if factCode == "" {
		factCode = domain.RowPlaceholderCode(change.Kind, change.SortOrder)
	}
	if err := tx.Model(&FactRow{}).
		Where(where, args...).
		Update("account_code", factCode).Error; err != nil {
		return fmt.Errorf("report: re-key row facts: %w", err)
	}
	return nil
}
