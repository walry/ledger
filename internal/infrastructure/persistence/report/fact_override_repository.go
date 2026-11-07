package report

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// FactOverrideRepository 是 domain.FactOverrideRepository 的 GORM 实现。
//
// 键是（报告, 口径, 科目, 期间），不含 run_id：人工值必须跨重解析存活。
// 旧模型的校对结果挂在 report_statements 的行上，Replace 的 delete + insert
// 会把它一并级联删除——分析师校完再点一次「重新解析」就白干了。
type FactOverrideRepository struct {
	db *gorm.DB
}

// NewFactOverrideRepository constructs the repository.
func NewFactOverrideRepository(db *gorm.DB) *FactOverrideRepository {
	return &FactOverrideRepository{db: db}
}

var _ domain.FactOverrideRepository = (*FactOverrideRepository)(nil)

// ListByReport 返回报告下全部人工校对结果。
func (r *FactOverrideRepository) ListByReport(ctx context.Context, reportID domain.ReportId) ([]domain.FactOverride, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []FactOverrideRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
		Order("scope asc, account_code asc, period_id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.FactOverride, 0, len(rows))
	for i := range rows {
		out = append(out, overrideRowToDomain(&rows[i]))
	}
	return out, nil
}

// Upsert 写入或更新一条校对结果。
//
// value 传 nil 是合法操作：表示「人工确认这里确实没有数」，用来压掉抽取误读。
// 有效视图按「override 行是否存在」判断是否采用人工值，而不是按 value 是否为空，
// 所以这条记录不会退化成「回落到机器值」。
func (r *FactOverrideRepository) Upsert(ctx context.Context, o domain.FactOverride) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if o.ReportID().IsZero() {
		return domain.ErrNotFound
	}
	row := &FactOverrideRow{
		ReportID:    o.ReportID().String(),
		Scope:       o.Scope().String(),
		AccountCode: o.AccountCode(),
		PeriodID:    o.PeriodID(),
		UserID:      owner.String(),
		Value:       o.Value(),
		RawText:     o.RawText(),
		Confirmed:   o.Confirmed(),
		ModifiedBy:  o.ModifiedBy(),
		ModifiedAt:  o.ModifiedAt(),
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var report int64
		if err := tx.Model(&ReportRow{}).
			Where("id = ? AND user_id = ?", row.ReportID, owner.String()).
			Count(&report).Error; err != nil {
			return err
		}
		if report == 0 {
			return domain.ErrNotFound
		}
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "report_id"}, {Name: "scope"}, {Name: "account_code"}, {Name: "period_id"},
			},
			DoUpdates: clause.AssignmentColumns([]string{
				"value", "raw_text", "confirmed", "modified_by", "modified_at", "user_id",
			}),
		}).Create(row).Error
	})
}

// Reset 删除一条校对结果，回落到机器抽取值。
func (r *FactOverrideRepository) Reset(ctx context.Context, reportID domain.ReportId, scope domain.StatementScope, accountCode string, periodID int64) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Where("report_id = ? AND scope = ? AND account_code = ? AND period_id = ? AND user_id = ?",
			reportID.String(), scope.String(), accountCode, periodID, owner.String()).
		Delete(&FactOverrideRow{}).Error
}
