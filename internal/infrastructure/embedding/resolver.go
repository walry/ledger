package embedding

import (
	"context"
	"fmt"

	"github.com/walry/ledger/internal/domain/knowledge"
	"github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/internal/domain/modelconfig"
)

// Resolver 按当前用户解析生效的 embedding 配置并生成向量。
type Resolver struct {
	repo      modelconfig.Repository
	dimension int
}

// NewResolver 构造向量化解析器。dimension 是向量表固定维度。
func NewResolver(repo modelconfig.Repository, dimension int) *Resolver {
	return &Resolver{repo: repo, dimension: dimension}
}

var _ service.Embedder = (*Resolver)(nil)

// Embed 使用当前用户生效的 embedding 配置生成向量。
func (r *Resolver) Embed(ctx context.Context, texts []string) ([]knowledge.Embedding, error) {
	cfg, err := r.repo.FindActive(ctx, modelconfig.UsageEmbedding)
	if err != nil {
		return nil, fmt.Errorf("embedding: resolve embedding config: %w", err)
	}
	if cfg.APIKey() == "" {
		return nil, fmt.Errorf("embedding: api key is required for model config %q", cfg.ID().String())
	}
	client := NewOpenAIEmbedder(cfg.BaseURL(), cfg.APIKey(), cfg.Model(), cfg.Dimension())
	return client.Embed(ctx, texts)
}

// Dimension 返回向量表维度。
func (r *Resolver) Dimension() int { return r.dimension }

// Model 返回模型名；需要用户上下文，故此处不提供。
func (r *Resolver) Model() string { return "" }

// ActiveEmbedding 返回当前用户生效的 embedding 模型名与维度。
func (r *Resolver) ActiveEmbedding(ctx context.Context) (string, int, error) {
	cfg, err := r.repo.FindActive(ctx, modelconfig.UsageEmbedding)
	if err != nil {
		return "", 0, fmt.Errorf("embedding: resolve embedding config: %w", err)
	}
	return cfg.Model(), cfg.Dimension(), nil
}
