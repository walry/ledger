package investor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// RegisterStockUseCase 登记标的（已存在则更新）。
type RegisterStockUseCase struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	ids        idgen.Generator
	clk        clock.Clock
}

// NewRegisterStockUseCase 创建登记标的用例。
func NewRegisterStockUseCase(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	ids idgen.Generator,
	clk clock.Clock,
) *RegisterStockUseCase {
	return &RegisterStockUseCase{stocks: stocks, industries: industries, ids: ids, clk: clk}
}

// Execute 执行登记。
//
// 重复登记是更新而不是新建：同一只股票只能有一条登记，
// 否则行业、标签、报告数会分叉到两行上，前端看到的是两只「不同的股票」。
func (uc *RegisterStockUseCase) Execute(ctx context.Context, cmd RegisterStockCommand) (RegisterStockResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return RegisterStockResult{}, err
	}
	code, err := ddd.ParseStockCode(cmd.StockCode)
	if err != nil {
		return RegisterStockResult{}, err
	}
	industry := strings.TrimSpace(cmd.IndustryCode)
	if err := uc.checkIndustry(ctx, industry); err != nil {
		return RegisterStockResult{}, err
	}

	now := uc.clk.Now()
	existing, err := uc.stocks.FindByCode(ctx, code)
	switch {
	case err == nil:
		if name := strings.TrimSpace(cmd.CompanyName); name != "" {
			existing.Rename(name, now)
		}
		if industry != "" {
			existing.AssignIndustry(industry, now)
		}
		if cmd.Tags != nil {
			existing.SetTags(cmd.Tags, now)
		}
		if err := uc.stocks.Save(ctx, existing); err != nil {
			return RegisterStockResult{}, fmt.Errorf("investor: update stock: %w", err)
		}
		return RegisterStockResult{StockCode: code.String(), Created: false}, nil
	case errors.Is(err, domain.ErrNotFound):
		stock, err := domain.NewStock(
			domain.NewStockId(uc.ids.New()), owner, code,
			cmd.CompanyName, industry, cmd.Tags, now,
		)
		if err != nil {
			return RegisterStockResult{}, fmt.Errorf("investor: create stock: %w", err)
		}
		if err := uc.stocks.Save(ctx, stock); err != nil {
			return RegisterStockResult{}, fmt.Errorf("investor: save stock: %w", err)
		}
		return RegisterStockResult{StockCode: code.String(), Created: true}, nil
	default:
		return RegisterStockResult{}, fmt.Errorf("investor: load stock: %w", err)
	}
}

// checkIndustry 校验行业代码存在；空串表示不归类，直接通过。
//
// 校验放在应用层而不是数据库外键：外键只会把错误变成一句 23503，
// 用户看到的应当是「这个行业代码不存在」。
func (uc *RegisterStockUseCase) checkIndustry(ctx context.Context, code string) error {
	if code == "" {
		return nil
	}
	if _, err := uc.industries.Find(ctx, code); err != nil {
		if errors.Is(err, domain.ErrIndustryNotFound) {
			return fmt.Errorf("%w: %s", domain.ErrIndustryNotFound, code)
		}
		return fmt.Errorf("investor: load industry: %w", err)
	}
	return nil
}
