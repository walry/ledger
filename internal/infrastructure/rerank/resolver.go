package rerank

import (
	"context"

	"github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/internal/domain/modelconfig"
)

// Resolver 按当前用户解析生效的 rerank 配置；未配置时保持检索原顺序。
type Resolver struct {
	repo modelconfig.Repository
}

// NewResolver 构造重排解析器。
func NewResolver(repo modelconfig.Repository) *Resolver {
	return &Resolver{repo: repo}
}

var _ service.Reranker = (*Resolver)(nil)

// Rerank 使用当前用户生效的 rerank 配置重新排序；无配置或调用失败时直通截断。
func (r *Resolver) Rerank(ctx context.Context, query string, chunks []service.RetrievedChunk, topN int) ([]service.RetrievedChunk, error) {
	cfg, err := r.repo.FindActive(ctx, modelconfig.UsageRerank)
	if err != nil {
		return truncate(chunks, topN), nil
	}
	client, err := NewClient(cfg)
	if err != nil {
		return truncate(chunks, topN), nil
	}
	out, err := client.Rerank(ctx, query, chunks, topN)
	if err != nil {
		return truncate(chunks, topN), nil
	}
	return out, nil
}

func truncate(chunks []service.RetrievedChunk, topN int) []service.RetrievedChunk {
	if topN <= 0 || topN >= len(chunks) {
		return chunks
	}
	return chunks[:topN]
}
