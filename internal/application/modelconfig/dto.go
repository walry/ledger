package modelconfig

import (
	"context"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	modelconfigdomain "github.com/walry/ledger/internal/domain/modelconfig"
)

// EmbeddingDimension 是向量表固定维度，用于校验 embedding 配置。
type EmbeddingDimension int

// CreateModelConfigCommand 是创建模型配置的输入。
type CreateModelConfigCommand struct {
	Name       string
	Usage      modelconfigdomain.Usage
	Provider   modelconfigdomain.ProviderType
	BaseURL    string
	APIKey     string
	Model      string
	Dimension  int
	Parameters modelconfigdomain.ModelParameters
}

// CreateModelConfigResult 是创建模型配置的输出。
type CreateModelConfigResult struct {
	ConfigID string
}

// UpdateModelConfigCommand 是更新模型配置的输入。
type UpdateModelConfigCommand struct {
	ConfigID   string
	Usage      modelconfigdomain.Usage
	BaseURL    string
	APIKey     string
	Model      string
	Dimension  int
	Parameters modelconfigdomain.ModelParameters
}

// UpdateModelConfigResult 是更新模型配置的输出。
type UpdateModelConfigResult struct {
	ConfigID string
}

// ActivateModelConfigCommand 是把配置设为某用途生效配置的输入。
type ActivateModelConfigCommand struct {
	ConfigID string
}

// ListModelConfigsCommand 是分页查询模型配置的输入。
type ListModelConfigsCommand struct {
	Usage  modelconfigdomain.Usage
	Offset int
	Limit  int
}

// ListModelConfigsResult 是模型配置列表 DTO。
type ListModelConfigsResult struct {
	Configs []ModelConfigDTO
	Total   int64
	// VectorDimension 是当前向量表维度，供 embedding 配置填写维度时参考。
	VectorDimension int
}

// ModelConfigDTO 是模型配置 DTO。出于安全考虑不包含 APIKey。
type ModelConfigDTO struct {
	ConfigID   string
	Name       string
	Usage      string
	Provider   string
	BaseURL    string
	Model      string
	Dimension  int
	Parameters modelconfigdomain.ModelParameters
	Enabled    bool
	// Active 表示当前用户该用途下生效的配置。
	Active bool
	// System 表示系统默认配置，所有用户可见但不可修改。
	System    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// GetModelConfigCommand 是查询单个模型配置的输入。
type GetModelConfigCommand struct {
	ConfigID string
}

// publishEvents 发布聚合累积的领域事件，bus 为空时安全跳过。
func publishEvents(ctx context.Context, bus ddd.EventBus, events []ddd.DomainEvent) error {
	if bus == nil || len(events) == 0 {
		return nil
	}
	return bus.Publish(ctx, events...)
}

// normalizeDimension 按用途归一化维度，并校验 embedding 维度与向量表一致。
func normalizeDimension(usage modelconfigdomain.Usage, dimension, vectorDimension int) (int, error) {
	if usage != modelconfigdomain.UsageEmbedding {
		return 0, nil
	}
	if dimension <= 0 {
		dimension = vectorDimension
	}
	if dimension != vectorDimension {
		return 0, modelconfigdomain.ErrDimensionMismatch
	}
	return dimension, nil
}
