package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
)

// GetDocumentUseCase 查询单个文档详情：原文 + 有序切片。
//
// 仓储层已按归属用户过滤，越权访问会表现为 not found。
type GetDocumentUseCase struct {
	docs knowledgedomain.DocumentRepository
}

// NewGetDocumentUseCase 创建文档详情用例。
func NewGetDocumentUseCase(docs knowledgedomain.DocumentRepository) *GetDocumentUseCase {
	return &GetDocumentUseCase{docs: docs}
}

// Execute 执行查询。
func (uc *GetDocumentUseCase) Execute(ctx context.Context, cmd GetDocumentCommand) (DocumentDetailDTO, error) {
	doc, err := uc.docs.FindByID(ctx, knowledgedomain.NewDocumentId(cmd.DocumentID))
	if err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return DocumentDetailDTO{}, fmt.Errorf("knowledge: document %s not found: %w", cmd.DocumentID, err)
		}
		return DocumentDetailDTO{}, fmt.Errorf("knowledge: load document: %w", err)
	}

	chunks := doc.Chunks()
	chunkDTOs := make([]ChunkViewDTO, 0, len(chunks))
	for _, c := range chunks {
		chunkDTOs = append(chunkDTOs, ChunkViewDTO{
			ChunkID:    c.ID().String(),
			Index:      c.Index(),
			Content:    c.Content(),
			TokenCount: c.TokenCount(),
			Metadata:   c.Metadata(),
		})
	}

	content := doc.Content()
	if strings.TrimSpace(content) == "" {
		// 历史文档没有持久化原文时，按切片顺序回退拼接，至少能预览到内容
		content = joinChunkText(chunks)
	}

	src := doc.Source()
	return DocumentDetailDTO{
		DocumentID:      doc.ID().String(),
		KnowledgeBaseID: doc.KnowledgeBaseID().String(),
		Title:           doc.Title(),
		SourceKind:      string(src.Kind),
		SourceRefID:     src.RefID,
		Status:          string(doc.Status()),
		FailureReason:   doc.FailureReason(),
		ChunkCount:      len(chunks),
		Content:         content,
		Chunks:          chunkDTOs,
		CreatedAt:       doc.CreatedAt(),
		UpdatedAt:       doc.UpdatedAt(),
	}, nil
}

// joinChunkText 按切片顺序拼接文本，作为缺失原文时的兜底预览。
func joinChunkText(chunks []*knowledgedomain.Chunk) string {
	var b strings.Builder
	for _, c := range chunks {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(c.Content())
	}
	return b.String()
}
