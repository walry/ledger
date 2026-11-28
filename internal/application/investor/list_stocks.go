package investor

import (
	"context"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ListStocksUseCase 查询标的列表。
type ListStocksUseCase struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	reports    reportdomain.StockRepository
}

// NewListStocksUseCase 创建标的列表用例。
func NewListStocksUseCase(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	reports reportdomain.StockRepository,
) *ListStocksUseCase {
	return &ListStocksUseCase{stocks: stocks, industries: industries, reports: reports}
}

// Execute 执行查询。
//
// 报告数一次聚合查询取回，而不是逐个标点查报告：列表页一屏几十行，
// N 次往返会让翻页明显变慢。
func (uc *ListStocksUseCase) Execute(ctx context.Context, cmd ListStocksCommand) (ListStocksResult, error) {
	items, total, err := uc.stocks.List(ctx, domain.StockQuery{
		IndustryCode: cmd.IndustryCode,
		Keyword:      cmd.Keyword,
		Offset:       cmd.Offset,
		Limit:        cmd.Limit,
	})
	if err != nil {
		return ListStocksResult{}, fmt.Errorf("investor: list stocks: %w", err)
	}
	result := ListStocksResult{Stocks: make([]StockDTO, 0, len(items)), Total: total}
	if len(items) == 0 {
		return result, nil
	}

	refs, err := uc.reports.ListStocks(ctx)
	if err != nil {
		return ListStocksResult{}, fmt.Errorf("investor: list report stocks: %w", err)
	}
	stats := make(map[ddd.StockCode]reportdomain.StockRef, len(refs))
	for _, ref := range refs {
		stats[ref.Code] = ref
	}
	names, err := uc.industryNames(ctx)
	if err != nil {
		return ListStocksResult{}, err
	}

	for _, s := range items {
		stat := stats[s.Code()]
		result.Stocks = append(result.Stocks, StockDTO{
			StockCode:    s.Code().String(),
			CompanyName:  s.Name(),
			IndustryCode: s.IndustryCode(),
			IndustryName: names[s.IndustryCode()],
			Currency:     s.Currency(),
			Tags:         s.Tags(),
			ReportCount:  stat.ReportCount,
			LatestPeriod: stat.LatestPeriod,
			CreatedAt:    s.CreatedAt(),
			UpdatedAt:    s.UpdatedAt(),
		})
	}
	return result, nil
}

// industryNames 取行业代码到名称的映射。
//
// 行业字典只有一级 31 行，每次列表都取一遍比维护缓存简单；
// 等它涨到需要缓存时再引入，而不是现在猜。
func (uc *ListStocksUseCase) industryNames(ctx context.Context) (map[string]string, error) {
	list, err := uc.industries.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("investor: list industries: %w", err)
	}
	out := make(map[string]string, len(list))
	for _, ind := range list {
		out[ind.Code] = ind.Name
	}
	return out, nil
}
