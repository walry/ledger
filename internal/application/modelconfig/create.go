package modelconfig

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	modelconfigdomain "github.com/walry/ledger/internal/domain/modelconfig"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// CreateModelConfigUseCase 创建模型连接配置。
type CreateModelConfigUseCase struct {
	repo            modelconfigdomain.Repository
	ids             idgen.Generator
	clk             clock.Clock
	bus             ddd.EventBus
	vectorDimension int
}

// NewCreateModelConfigUseCase 创建模型配置用例。
func NewCreateModelConfigUseCase(
	repo modelconfigdomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
	bus ddd.EventBus,
	vectorDimension EmbeddingDimension,
) *CreateModelConfigUseCase {
	return &CreateModelConfigUseCase{repo: repo, ids: ids, clk: clk, bus: bus, vectorDimension: int(vectorDimension)}
}

// Execute 执行创建。
func (uc *CreateModelConfigUseCase) Execute(ctx context.Context, cmd CreateModelConfigCommand) (CreateModelConfigResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return CreateModelConfigResult{}, err
	}
	if !cmd.Usage.Valid() {
		return CreateModelConfigResult{}, errors.New("modelconfig: invalid usage")
	}
	dimension, err := normalizeDimension(cmd.Usage, cmd.Dimension, uc.vectorDimension)
	if err != nil {
		return CreateModelConfigResult{}, fmt.Errorf("modelconfig: create model config: %w", err)
	}
	now := uc.clk.Now()
	mc, err := modelconfigdomain.NewModelConfig(
		modelconfigdomain.ModelConfigId(uc.ids.New()),
		owner,
		cmd.Name,
		cmd.Usage,
		cmd.Provider,
		cmd.BaseURL,
		cmd.APIKey,
		cmd.Model,
		dimension,
		cmd.Parameters,
		now,
	)
	if err != nil {
		return CreateModelConfigResult{}, fmt.Errorf("modelconfig: create model config: %w", err)
	}
	// 该用途下还没有生效配置时，新配置自动生效。
	if _, err := uc.repo.FindActive(ctx, cmd.Usage); errors.Is(err, modelconfigdomain.ErrNoActive) {
		mc.Activate(now)
	} else if err != nil {
		return CreateModelConfigResult{}, fmt.Errorf("modelconfig: check active config: %w", err)
	}
	if err := uc.repo.Save(ctx, mc); err != nil {
		return CreateModelConfigResult{}, fmt.Errorf("modelconfig: save model config: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, mc.PullEvents()); err != nil {
		return CreateModelConfigResult{}, fmt.Errorf("modelconfig: publish events: %w", err)
	}
	return CreateModelConfigResult{ConfigID: mc.ID().String()}, nil
}
