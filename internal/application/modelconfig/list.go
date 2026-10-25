package modelconfig

import (
	"context"
	"fmt"

	modelconfigdomain "github.com/walry/ledger/internal/domain/modelconfig"
)

// ListModelConfigsUseCase 分页查询模型配置。
type ListModelConfigsUseCase struct {
	repo            modelconfigdomain.Repository
	vectorDimension int
}

// NewListModelConfigsUseCase 创建模型配置列表用例。
func NewListModelConfigsUseCase(repo modelconfigdomain.Repository, vectorDimension EmbeddingDimension) *ListModelConfigsUseCase {
	return &ListModelConfigsUseCase{repo: repo, vectorDimension: int(vectorDimension)}
}

// Execute 执行分页查询。
func (uc *ListModelConfigsUseCase) Execute(ctx context.Context, cmd ListModelConfigsCommand) (ListModelConfigsResult, error) {
	configs, total, err := uc.repo.List(ctx, cmd.Usage, cmd.Offset, cmd.Limit)
	if err != nil {
		return ListModelConfigsResult{}, fmt.Errorf("modelconfig: list model configs: %w", err)
	}
	items := make([]ModelConfigDTO, 0, len(configs))
	for _, mc := range configs {
		items = append(items, toModelConfigDTO(mc))
	}
	return ListModelConfigsResult{Configs: items, Total: total, VectorDimension: uc.vectorDimension}, nil
}

// toModelConfigDTO 映射为 DTO，且绝不携带 APIKey。
func toModelConfigDTO(mc *modelconfigdomain.ModelConfig) ModelConfigDTO {
	return ModelConfigDTO{
		ConfigID:   mc.ID().String(),
		Name:       mc.Name(),
		Usage:      mc.Usage().String(),
		Provider:   string(mc.Provider()),
		BaseURL:    mc.BaseURL(),
		Model:      mc.Model(),
		Dimension:  mc.Dimension(),
		Parameters: mc.Parameters(),
		Enabled:    mc.Enabled(),
		Active:     mc.Active(),
		System:     mc.OwnerID().IsZero(),
		CreatedAt:  mc.CreatedAt(),
		UpdatedAt:  mc.UpdatedAt(),
	}
}
