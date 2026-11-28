package report

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	domain "github.com/walry/ledger/internal/domain/report"
)

// PeriodRepository 是 domain.PeriodRepository 的 GORM 实现（dim_period）。
type PeriodRepository struct {
	db *gorm.DB
}

// NewPeriodRepository constructs the repository.
func NewPeriodRepository(db *gorm.DB) *PeriodRepository { return &PeriodRepository{db: db} }

var _ domain.PeriodRepository = (*PeriodRepository)(nil)

// Ensure 幂等地返回期间维度行。
//
// 写法是「先 ON CONFLICT DO NOTHING 插入，再按唯一键回读」而不是简单的
// 先查后插：解析任务是并发的，两份报告同时解析到 2024Q3 时，先查后插会
// 双双查空、双双插入，最后一条撞唯一键报错。
//
// 插入与回读放在同一个事务里：DO NOTHING 在冲突时会等对方提交，随后同一
// 事务内的 SELECT 必然能看到那一行；若对方回滚，本次插入本身就会成功。
func (r *PeriodRepository) Ensure(ctx context.Context, p domain.Period) (domain.Period, error) {
	if !p.Valid() {
		return domain.Period{}, errors.New("report: cannot persist an invalid period")
	}
	row := periodToRow(p)
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "period_start"},
				{Name: "period_end"},
				{Name: "duration"},
			},
			DoNothing: true,
		}).Create(row).Error; err != nil {
			return err
		}
		var existing PeriodRow
		if err := tx.Where(
			"period_start = ? AND period_end = ? AND duration = ?",
			row.PeriodStart, row.PeriodEnd, row.Duration,
		).Take(&existing).Error; err != nil {
			return err
		}
		row = &existing
		return nil
	})
	if err != nil {
		return domain.Period{}, err
	}
	return rowToPeriod(row), nil
}
