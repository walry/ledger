package modelconfig

import (
	"context"
	"errors"
)

// ErrNotFound 表示模型配置不存在。
var ErrNotFound = errors.New("modelconfig: not found")

// ErrNoActive 表示某用途下没有生效配置。
var ErrNoActive = errors.New("modelconfig: no active config")

// ErrDimensionMismatch 表示 embedding 维度与向量表维度不一致。
var ErrDimensionMismatch = errors.New("modelconfig: embedding dimension does not match vector dimension")

// Repository 是模型配置聚合的仓储接口。
type Repository interface {
	Save(ctx context.Context, m *ModelConfig) error
	FindByID(ctx context.Context, id ModelConfigId) (*ModelConfig, error)
	// FindActive 返回当前用户某用途下生效的配置；无用户配置时回退到系统默认配置。
	FindActive(ctx context.Context, usage Usage) (*ModelConfig, error)
	// List 按用途分页查询；usage 为空表示不过滤。
	List(ctx context.Context, usage Usage, offset, limit int) ([]*ModelConfig, int64, error)
	Delete(ctx context.Context, id ModelConfigId) error
}
