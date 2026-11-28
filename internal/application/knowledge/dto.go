package knowledge

import (
	"context"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
)

// CreateKnowledgeBaseCommand 是创建知识库的输入。
type CreateKnowledgeBaseCommand struct {
	Name           string
	Description    string
	EmbeddingModel string
	Dimension      int
}

// CreateKnowledgeBaseResult 是创建知识库的输出。
type CreateKnowledgeBaseResult struct {
	KnowledgeBaseID string
}

// SectionInput 是准备写入知识库的一个章节。
type SectionInput struct {
	ID       string
	Title    string
	Type     string
	Order    int
	Text     string
	Metadata map[string]string
}

// AddDocumentCommand 是新增文档的输入。
//
// Text 是可选的已有原文：为空时按 SourceKind 由 DocumentReader 读取来源正文。
// HTTP 新增文档不带 Text，只有已经持有原文的调用方（报告索引）才会显式传入。
type AddDocumentCommand struct {
	KnowledgeBaseID string
	Title           string
	SourceKind      knowledgedomain.SourceKind
	SourceRefID     string
	Text            string
	Sections        []SectionInput
}

// AddDocumentResult 是新增文档的输出。
type AddDocumentResult struct {
	DocumentID string
	ChunkCount int
}

// ReindexDocumentCommand 是重建索引的输入。Text 为空时使用文档现有切片文本。
type ReindexDocumentCommand struct {
	DocumentID string
	Text       string
	Sections   []SectionInput
}

// ReindexDocumentResult 是重建索引的输出。
type ReindexDocumentResult struct {
	DocumentID string
	ChunkCount int
}

// SearchQuery 是检索知识库的输入。
type SearchQuery struct {
	Query            string
	KnowledgeBaseIDs []string
	TopK             int
}

// SearchResult 是检索知识库的输出。
type SearchResult struct {
	Chunks []ChunkDTO
}

// ChunkDTO 是检索命中的切片 DTO。
type ChunkDTO struct {
	KnowledgeBaseID string
	DocumentID      string
	ChunkID         string
	Content         string
	Score           float64
	Metadata        map[string]string
}

// ListKnowledgeBasesCommand 是分页查询知识库的输入。
type ListKnowledgeBasesCommand struct {
	Offset int
	Limit  int
}

// ListKnowledgeBasesResult 是知识库列表 DTO。
type ListKnowledgeBasesResult struct {
	KnowledgeBases []KnowledgeBaseSummaryDTO
	Total          int64
}

// KnowledgeBaseSummaryDTO 是知识库列表项 DTO。
type KnowledgeBaseSummaryDTO struct {
	KnowledgeBaseID string
	Name            string
	Description     string
	EmbeddingModel  string
	Dimension       int
	DocumentCount   int
	CreatedAt       time.Time
}

// GetKnowledgeBaseCommand 是查询单个知识库的输入。
type GetKnowledgeBaseCommand struct {
	KnowledgeBaseID string
}

// KnowledgeBaseDetailDTO 是知识库详情 DTO，含文档列表。
type KnowledgeBaseDetailDTO struct {
	KnowledgeBaseID string
	Name            string
	Description     string
	EmbeddingModel  string
	Dimension       int
	DocumentCount   int
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Documents       []DocumentDTO
}

// DocumentDTO 是文档 DTO。
type DocumentDTO struct {
	DocumentID    string
	Title         string
	SourceKind    string
	SourceRefID   string
	Status        string
	FailureReason string
	ChunkCount    int
	CreatedAt     time.Time
}

// GetDocumentCommand 是查询单个文档的输入。
type GetDocumentCommand struct {
	DocumentID string
}

// DeleteDocumentCommand 是删除文档的输入。
type DeleteDocumentCommand struct {
	DocumentID string
}

// DocumentDetailDTO 是文档详情 DTO：原文 + 有序切片，用于预览。
type DocumentDetailDTO struct {
	DocumentID      string
	KnowledgeBaseID string
	Title           string
	SourceKind      string
	SourceRefID     string
	Status          string
	FailureReason   string
	ChunkCount      int
	Content         string
	Chunks          []ChunkViewDTO
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ChunkViewDTO 是预览用的切片 DTO。
type ChunkViewDTO struct {
	ChunkID    string
	Index      int
	Content    string
	TokenCount int
	Metadata   map[string]string
}

// publishEvents 发布聚合累积的领域事件，bus 为空时安全跳过。
func publishEvents(ctx context.Context, bus ddd.EventBus, events []ddd.DomainEvent) error {
	if bus == nil || len(events) == 0 {
		return nil
	}
	return bus.Publish(ctx, events...)
}
