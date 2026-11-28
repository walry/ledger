package report

import (
	"context"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

var _ domain.StockRepository = (*Repository)(nil)

// ListByStock 返回该用户 stock_key 命中的报告。
//
// 排序按披露期间倒序，期间缺失的排最后：报告期是抽取出来的文本，
// 空值或格式异常的值不该霸占序列的开头（Postgres 的 DESC 默认 NULLS FIRST）。
func (r *Repository) ListByStock(ctx context.Context, code ddd.StockCode) ([]*domain.Report, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	if code.IsZero() {
		return make([]*domain.Report, 0), nil
	}
	var rows []ReportRow
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND stock_key = ?", owner.String(), code.String()).
		Order("report_period desc nulls last, uploaded_at desc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]*domain.Report, 0, len(rows))
	for i := range rows {
		sections, err := r.loadSections(ctx, rows[i].ID)
		if err != nil {
			return nil, err
		}
		agg, err := reportFromRow(&rows[i], sections)
		if err != nil {
			return nil, err
		}
		items = append(items, agg)
	}
	return items, nil
}

// ListStocks 返回该用户报告库里出现过的全部标的。
//
// 公司名与最新期间取聚合值：同一只股票的多份报告应当共享公司名，
// 个别报告缺名字时 coalesce + max 仍然给出非空的那个。
func (r *Repository) ListStocks(ctx context.Context) ([]domain.StockRef, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		StockKey     string
		CompanyName  string
		ReportCount  int
		LatestPeriod string
	}
	if err := r.db.WithContext(ctx).Model(&ReportRow{}).
		Select("stock_key, coalesce(max(company_name), '') AS company_name, count(*) AS report_count, coalesce(max(report_period), '') AS latest_period").
		Where("user_id = ? AND stock_key <> ''", owner.String()).
		Group("stock_key").
		Order("count(*) desc, stock_key asc").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]domain.StockRef, 0, len(rows))
	for _, row := range rows {
		code, err := ddd.ParseStockCode(row.StockKey)
		if err != nil {
			// stock_key 是我们自己写进去的，解析失败说明数据被外部改过；
			// 跳过而不是让整个列表 500。
			continue
		}
		items = append(items, domain.StockRef{
			Code:         code,
			CompanyName:  row.CompanyName,
			ReportCount:  row.ReportCount,
			LatestPeriod: row.LatestPeriod,
		})
	}
	return items, nil
}
