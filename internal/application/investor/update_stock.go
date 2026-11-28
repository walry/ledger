package investor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	"github.com/walry/ledger/pkg/clock"
)

// UpdateStockUseCase 修改已登记标的的行业、名称与标签。
type UpdateStockUseCase struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	clk        clock.Clock
}

// NewUpdateStockUseCase 创建修改标的用例。
func NewUpdateStockUseCase(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	clk clock.Clock,
) *UpdateStockUseCase {
	return &UpdateStockUseCase{stocks: stocks, industries: industries, clk: clk}
}

// Execute 执行修改。未登记的标的返回 ErrNotFound，不会顺手创建。
func (uc *UpdateStockUseCase) Execute(ctx context.Context, cmd UpdateStockCommand) (UpdateStockResult, error) {
	code, err := ddd.ParseStockCode(cmd.StockCode)
	if err != nil {
		return UpdateStockResult{}, err
	}
	stock, err := uc.stocks.FindByCode(ctx, code)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UpdateStockResult{}, err
		}
		return UpdateStockResult{}, fmt.Errorf("investor: load stock: %w", err)
	}

	if cmd.IndustryCode != nil {
		industry := strings.TrimSpace(*cmd.IndustryCode)
		if industry != "" {
			if _, err := uc.industries.Find(ctx, industry); err != nil {
				if errors.Is(err, domain.ErrIndustryNotFound) {
					return UpdateStockResult{}, fmt.Errorf("%w: %s", domain.ErrIndustryNotFound, industry)
				}
				return UpdateStockResult{}, fmt.Errorf("investor: load industry: %w", err)
			}
		}
	}

	now := uc.clk.Now()
	if cmd.CompanyName != nil {
		stock.Rename(*cmd.CompanyName, now)
	}
	if cmd.IndustryCode != nil {
		stock.AssignIndustry(*cmd.IndustryCode, now)
	}
	if cmd.Tags != nil {
		stock.SetTags(*cmd.Tags, now)
	}
	if err := uc.stocks.Save(ctx, stock); err != nil {
		return UpdateStockResult{}, fmt.Errorf("investor: save stock: %w", err)
	}
	return UpdateStockResult{StockCode: stock.Code().String()}, nil
}
