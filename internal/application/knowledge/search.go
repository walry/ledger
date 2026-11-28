package knowledge

import (
	"context"
	"errors"
	"fmt"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
)

// SearchKnowledgeUseCase 在知识库中检索相关切片。
type SearchKnowledgeUseCase struct {
	kbs       knowledgedomain.KnowledgeBaseRepository
	retriever knowledgesvc.Retriever
}

// NewSearchKnowledgeUseCase 创建知识检索用例。
func NewSearchKnowledgeUseCase(kbs knowledgedomain.KnowledgeBaseRepository, retriever knowledgesvc.Retriever) *SearchKnowledgeUseCase {
	return &SearchKnowledgeUseCase{kbs: kbs, retriever: retriever}
}

// Execute 执行检索。未指定知识库时检索当前用户的全部知识库。
func (uc *SearchKnowledgeUseCase) Execute(ctx context.Context, q SearchQuery) (SearchResult, error) {
	kbIDs := make([]knowledgedomain.KnowledgeBaseId, 0, len(q.KnowledgeBaseIDs))
	if len(q.KnowledgeBaseIDs) == 0 {
		bases, _, err := uc.kbs.List(ctx, 0, 0)
		if err != nil {
			return SearchResult{}, fmt.Errorf("knowledge: list knowledge bases: %w", err)
		}
		for _, kb := range bases {
			kbIDs = append(kbIDs, kb.ID())
		}
	} else {
		for _, id := range q.KnowledgeBaseIDs {
			kb, err := uc.kbs.FindByID(ctx, knowledgedomain.NewKnowledgeBaseId(id))
			if err != nil {
				if errors.Is(err, knowledgedomain.ErrNotFound) {
					return SearchResult{}, fmt.Errorf("knowledge: knowledge base %s not found: %w", id, err)
				}
				return SearchResult{}, fmt.Errorf("knowledge: load knowledge base: %w", err)
			}
			kbIDs = append(kbIDs, kb.ID())
		}
	}
	chunks, err := uc.retriever.Retrieve(ctx, q.Query, kbIDs, q.TopK)
	if err != nil {
		return SearchResult{}, fmt.Errorf("knowledge: retrieve: %w", err)
	}
	items := make([]ChunkDTO, 0, len(chunks))
	for _, c := range chunks {
		items = append(items, ChunkDTO{
			KnowledgeBaseID: c.KnowledgeBaseID.String(),
			DocumentID:      c.DocumentID.String(),
			ChunkID:         c.ChunkID.String(),
			Content:         c.Content,
			Score:           c.Score,
			Metadata:        c.Metadata,
		})
	}
	return SearchResult{Chunks: items}, nil
}
