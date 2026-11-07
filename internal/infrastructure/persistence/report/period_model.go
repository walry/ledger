package report

import (
	"time"

	domain "github.com/walry/ledger/internal/domain/report"
)

// PeriodRow 是期间维度 dim_period 的持久化模型。
//
// 期间是分析口径的坐标系：同一张利润表在不同报告里会带「本季度 / 年初至今 /
// 上年同期」等多个列头，把这些列头归一成唯一一行期间，事实表才能按
// 「指标 × 期间」直接做同比、环比，而不必在查询时猜列语义。
//
// 唯一键落在 (period_start, period_end, duration) 而不是 label 上：
// 同一段日历只有一种长度类型，label 只是给人看的展示文案，写法可能变
// （2024年度 / FY2024 / 2024年1-12月 指同一行）。
//
// 时点值（instant）用 start == end 表示而不是 NULL——PostgreSQL 里 NULL 彼此
// 不相等，空值会让唯一键形同虚设。
type PeriodRow struct {
	ID            int64     `gorm:"column:id;primaryKey;autoIncrement"`
	FiscalYear    int       `gorm:"column:fiscal_year;not null"`
	FiscalQuarter *int      `gorm:"column:fiscal_quarter"`
	PeriodStart   time.Time `gorm:"column:period_start;type:date;not null;uniqueIndex:ux_dim_period_span,priority:1"`
	PeriodEnd     time.Time `gorm:"column:period_end;type:date;not null;uniqueIndex:ux_dim_period_span,priority:2"`
	Duration      string    `gorm:"column:duration;type:text;not null;uniqueIndex:ux_dim_period_span,priority:3"`
	Label         string    `gorm:"column:label;type:text;not null"`
	CreatedAt     time.Time `gorm:"column:created_at;not null"`
}

// TableName 固定物理表名。
func (PeriodRow) TableName() string { return "dim_period" }

// periodToRow 把领域期间映射为待插入的行。
func periodToRow(p domain.Period) *PeriodRow {
	row := &PeriodRow{
		FiscalYear:  p.Year(),
		PeriodStart: p.Start(),
		PeriodEnd:   p.End(),
		Duration:    p.Duration().String(),
		Label:       p.Label(),
		CreatedAt:   time.Now().UTC(),
	}
	if q := p.Quarter(); q > 0 {
		quarter := q
		row.FiscalQuarter = &quarter
	}
	return row
}

// rowToPeriod 把持久化行还原为领域期间。
func rowToPeriod(row *PeriodRow) domain.Period {
	quarter := 0
	if row.FiscalQuarter != nil {
		quarter = *row.FiscalQuarter
	}
	return domain.RehydratePeriod(row.ID, row.FiscalYear, quarter, row.PeriodStart, row.PeriodEnd, domain.Duration(row.Duration), row.Label)
}
