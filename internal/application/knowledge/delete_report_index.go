package knowledge

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
)

// DeleteReportIndexUseCase 删除报告在默认知识库中的文档与向量切片。
type DeleteReportIndexUseCase struct {
	docs      knowledgedomain.DocumentRepository
	kbs       knowledgedomain.KnowledgeBaseRepository
	retriever knowledgesvc.Retriever
	cfg       ReportIndexConfig
}

// NewDeleteReportIndexUseCase 创建报告索引删除用例。
func NewDeleteReportIndexUseCase(
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	retriever knowledgesvc.Retriever,
	cfg ReportIndexConfig,
) *DeleteReportIndexUseCase {
	if cfg.DefaultKBName == "" {
		cfg.DefaultKBName = "财务报告知识库"
	}
	return &DeleteReportIndexUseCase{docs: docs, kbs: kbs, retriever: retriever, cfg: cfg}
}

// RemoveReportIndex 删除报告对应的知识库文档与全部向量。
//
// 未建立索引时直接返回成功，保证删除报告的操作可重复执行。
func (uc *DeleteReportIndexUseCase) RemoveReportIndex(ctx context.Context, reportID string) error {
	kbID, ok, err := findReportKnowledgeBase(ctx, uc.kbs, uc.cfg)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}

	doc, err := uc.docs.FindBySource(ctx, kbID, knowledgedomain.SourceReport, reportID)
	if err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("knowledge: find report document: %w", err)
	}

	if uc.retriever != nil {
		if err := uc.retriever.DeleteDocument(ctx, kbID, doc.ID()); err != nil {
			return fmt.Errorf("knowledge: delete vectors: %w", err)
		}
	}
	if err := uc.docs.Delete(ctx, doc.ID()); err != nil {
		return fmt.Errorf("knowledge: delete document: %w", err)
	}
	return nil
}

// findReportKnowledgeBase 只查找、不创建，避免删除动作顺手建库。
func findReportKnowledgeBase(
	ctx context.Context,
	kbs knowledgedomain.KnowledgeBaseRepository,
	cfg ReportIndexConfig,
) (knowledgedomain.KnowledgeBaseId, bool, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return "", false, err
	}
	if cfg.DefaultKBID != "" {
		id := knowledgedomain.NewKnowledgeBaseId(cfg.DefaultKBID)
		if _, err := kbs.FindByID(ctx, id); err != nil {
			if errors.Is(err, knowledgedomain.ErrNotFound) {
				return "", false, nil
			}
			return "", false, fmt.Errorf("knowledge: default knowledge base %s: %w", cfg.DefaultKBID, err)
		}
		return id, true, nil
	}

	bases, _, err := kbs.List(ctx, 0, 0)
	if err != nil {
		return "", false, fmt.Errorf("knowledge: list knowledge bases: %w", err)
	}
	for _, kb := range bases {
		if kb.Name() == cfg.DefaultKBName {
			return kb.ID(), true, nil
		}
	}

	// 索引时自动创建的库使用固定 ID，名称可能被改过，按 ID 兜底。
	id := knowledgedomain.NewKnowledgeBaseId("kb-report-" + owner.String())
	if _, err := kbs.FindByID(ctx, id); err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("knowledge: find report knowledge base: %w", err)
	}
	return id, true, nil
}
