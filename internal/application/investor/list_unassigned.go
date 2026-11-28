package investor

import (
	"context"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ListUnassignedUseCase 列出报告库里出现过、但用户还没登记成标的的公司。
//
// 这是归类引导的入口：用户上传了报告却看不到它出现在标的列表里时，
// 问题通常是「没登记」而不是「报告丢了」。
type ListUnassignedUseCase struct {
	reports reportdomain.StockRepository
	stocks  domain.StockRepository
}

// NewListUnassignedUseCase 创建未归类清单用例。
func NewListUnassignedUseCase(
	reports reportdomain.StockRepository,
	stocks domain.StockRepository,
) *ListUnassignedUseCase {
	return &ListUnassignedUseCase{reports: reports, stocks: stocks}
}

// Execute 执行查询。
func (uc *ListUnassignedUseCase) Execute(ctx context.Context) (ListUnassignedResult, error) {
	refs, err := uc.reports.ListStocks(ctx)
	if err != nil {
		return ListUnassignedResult{}, fmt.Errorf("investor: list report stocks: %w", err)
	}
	registered, err := uc.stocks.ListCodes(ctx)
	if err != nil {
		return ListUnassignedResult{}, fmt.Errorf("investor: list registered codes: %w", err)
	}
	known := make(map[ddd.StockCode]struct{}, len(registered))
	for _, code := range registered {
		known[code] = struct{}{}
	}

	items := make([]UnassignedDTO, 0, len(refs))
	for _, ref := range refs {
		if _, ok := known[ref.Code]; ok {
			continue
		}
		items = append(items, UnassignedDTO{
			StockCode:    ref.Code.String(),
			CompanyName:  ref.CompanyName,
			ReportCount:  ref.ReportCount,
			LatestPeriod: ref.LatestPeriod,
		})
	}
	return ListUnassignedResult{Items: items, Total: len(items)}, nil
}
