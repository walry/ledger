package modelconfig

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	modelconfigdomain "github.com/walry/ledger/internal/domain/modelconfig"
	"github.com/walry/ledger/pkg/clock"
)

// ActivateModelConfigUseCase 把模型配置设为所属用途的生效配置。
type ActivateModelConfigUseCase struct {
	repo modelconfigdomain.Repository
	clk  clock.Clock
	bus  ddd.EventBus
}

// NewActivateModelConfigUseCase 创建激活模型配置用例。
func NewActivateModelConfigUseCase(repo modelconfigdomain.Repository, clk clock.Clock, bus ddd.EventBus) *ActivateModelConfigUseCase {
	return &ActivateModelConfigUseCase{repo: repo, clk: clk, bus: bus}
}

// Execute 执行激活。
func (uc *ActivateModelConfigUseCase) Execute(ctx context.Context, cmd ActivateModelConfigCommand) error {
	mc, err := uc.repo.FindByID(ctx, modelconfigdomain.NewModelConfigId(cmd.ConfigID))
	if err != nil {
		if errors.Is(err, modelconfigdomain.ErrNotFound) {
			return fmt.Errorf("modelconfig: %s not found: %w", cmd.ConfigID, err)
		}
		return fmt.Errorf("modelconfig: load model config: %w", err)
	}
	if mc.OwnerID().IsZero() {
		return errors.New("modelconfig: system default config cannot be activated by users")
	}
	if !mc.Enabled() {
		return errors.New("modelconfig: disabled config cannot be activated")
	}
	mc.Activate(uc.clk.Now())
	if err := uc.repo.Save(ctx, mc); err != nil {
		return fmt.Errorf("modelconfig: save model config: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, mc.PullEvents()); err != nil {
		return fmt.Errorf("modelconfig: publish events: %w", err)
	}
	return nil
}
