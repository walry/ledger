package knowledge

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/pkg/clock"
)

// DeleteDocumentUseCase 删除文档：向量、文档行与知识库引用一并清理。
type DeleteDocumentUseCase struct {
	docs      knowledgedomain.DocumentRepository
	kbs       knowledgedomain.KnowledgeBaseRepository
	retriever knowledgesvc.Retriever
	clk       clock.Clock
	bus       ddd.EventBus
}

// NewDeleteDocumentUseCase 创建删除文档用例。
func NewDeleteDocumentUseCase(
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	retriever knowledgesvc.Retriever,
	clk clock.Clock,
	bus ddd.EventBus,
) *DeleteDocumentUseCase {
	return &DeleteDocumentUseCase{docs: docs, kbs: kbs, retriever: retriever, clk: clk, bus: bus}
}

// Execute 执行删除。
//
// 顺序为「先删向量、再删文档行、最后清理知识库引用」：
// 任何一步失败都会中止，避免文档已删而向量仍可被检索到。
func (uc *DeleteDocumentUseCase) Execute(ctx context.Context, cmd DeleteDocumentCommand) error {
	docID := knowledgedomain.NewDocumentId(cmd.DocumentID)
	doc, err := uc.docs.FindByID(ctx, docID)
	if err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return fmt.Errorf("knowledge: document %s not found: %w", cmd.DocumentID, err)
		}
		return fmt.Errorf("knowledge: load document: %w", err)
	}
	kbID := doc.KnowledgeBaseID()

	if uc.retriever != nil {
		if err := uc.retriever.DeleteDocument(ctx, kbID, doc.ID()); err != nil {
			return fmt.Errorf("knowledge: delete vectors: %w", err)
		}
	}
	if err := uc.docs.Delete(ctx, doc.ID()); err != nil {
		return fmt.Errorf("knowledge: delete document: %w", err)
	}

	// 知识库里的引用同步清理；老数据可能本就缺失，缺失时不影响删除结果。
	kb, err := uc.kbs.FindByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("knowledge: load knowledge base: %w", err)
	}
	if !hasDocumentRef(kb.Documents(), doc.ID()) {
		return nil
	}
	if err := kb.RemoveDocument(doc.ID(), uc.clk.Now()); err != nil {
		return fmt.Errorf("knowledge: remove document ref: %w", err)
	}
	if err := uc.kbs.Save(ctx, kb); err != nil {
		return fmt.Errorf("knowledge: save knowledge base: %w", err)
	}
	return publishEvents(ctx, uc.bus, kb.PullEvents())
}

func hasDocumentRef(refs []knowledgedomain.DocumentRef, id knowledgedomain.DocumentId) bool {
	for _, ref := range refs {
		if ref.DocumentID == id {
			return true
		}
	}
	return false
}
