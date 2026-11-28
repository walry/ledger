package investor

import (
	"context"
	"fmt"

	domain "github.com/walry/ledger/internal/domain/investor"
)

// ListIndustriesUseCase 查询行业字典并附带该用户在每个行业下的标的数。
type ListIndustriesUseCase struct {
	industries domain.IndustryRepository
	stocks     domain.StockRepository
}

// NewListIndustriesUseCase 创建行业字典用例。
func NewListIndustriesUseCase(
	industries domain.IndustryRepository,
	stocks domain.StockRepository,
) *ListIndustriesUseCase {
	return &ListIndustriesUseCase{industries: industries, stocks: stocks}
}

// Execute 执行查询。
//
// 返回扁平列表而不是树：本版只有一级行业，树的唯一价值（层级折叠）
// 用不上；前端仍可凭 ParentCode 自行分组，等二级行业落地不用改接口。
func (uc *ListIndustriesUseCase) Execute(ctx context.Context) (ListIndustriesResult, error) {
	list, err := uc.industries.List(ctx)
	if err != nil {
		return ListIndustriesResult{}, fmt.Errorf("investor: list industries: %w", err)
	}
	counts, err := uc.stocks.CountByIndustry(ctx)
	if err != nil {
		return ListIndustriesResult{}, fmt.Errorf("investor: count stocks by industry: %w", err)
	}
	out := make([]IndustryDTO, 0, len(list))
	for _, ind := range list {
		out = append(out, IndustryDTO{
			Code:       ind.Code,
			Name:       ind.Name,
			ParentCode: ind.ParentCode,
			Level:      ind.Level,
			Standard:   ind.Standard,
			SortOrder:  ind.SortOrder,
			StockCount: counts[ind.Code],
		})
	}
	return ListIndustriesResult{Industries: out}, nil
}
