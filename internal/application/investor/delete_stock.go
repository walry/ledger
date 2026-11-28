package investor

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// DeleteStockUseCase 删除标的登记。
//
// 只删登记，不删报告：报告属于 report 上下文，用户删掉一条自选记录
// 不应该连带丢失上传过的财务报告。
type DeleteStockUseCase struct {
	stocks domain.StockRepository
}

// NewDeleteStockUseCase 创建删除标的用例。
func NewDeleteStockUseCase(stocks domain.StockRepository) *DeleteStockUseCase {
	return &DeleteStockUseCase{stocks: stocks}
}

// Execute 执行删除。
func (uc *DeleteStockUseCase) Execute(ctx context.Context, cmd DeleteStockCommand) error {
	code, err := ddd.ParseStockCode(cmd.StockCode)
	if err != nil {
		return err
	}
	if err := uc.stocks.DeleteByCode(ctx, code); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			// 已删过或从未登记：哨兵本身就是完整的答复，不再套一层。
			return err
		}
		return fmt.Errorf("investor: delete stock: %w", err)
	}
	return nil
}
