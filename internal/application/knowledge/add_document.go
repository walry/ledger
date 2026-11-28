package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// AddDocumentUseCase 向知识库新增文档：读取正文、切片、向量化、写入向量库并建立索引。
//
// 正文不再由调用方直接提供，而是按来源类型交给 DocumentReader 读取：
// 报告走报告仓库、文件走文件存储 + 解析器、链接走抓取 + HTML 转文本。
type AddDocumentUseCase struct {
	kbs       knowledgedomain.KnowledgeBaseRepository
	docs      knowledgedomain.DocumentRepository
	chunker   knowledgesvc.Chunker
	embedder  knowledgesvc.Embedder
	retriever knowledgesvc.Retriever
	reader    knowledgesvc.DocumentReader
	ids       idgen.Generator
	clk       clock.Clock
	bus       ddd.EventBus
}

// NewAddDocumentUseCase 创建新增文档用例。
func NewAddDocumentUseCase(
	kbs knowledgedomain.KnowledgeBaseRepository,
	docs knowledgedomain.DocumentRepository,
	chunker knowledgesvc.Chunker,
	embedder knowledgesvc.Embedder,
	retriever knowledgesvc.Retriever,
	reader knowledgesvc.DocumentReader,
	ids idgen.Generator,
	clk clock.Clock,
	bus ddd.EventBus,
) *AddDocumentUseCase {
	return &AddDocumentUseCase{
		kbs: kbs, docs: docs, chunker: chunker, embedder: embedder,
		retriever: retriever, reader: reader, ids: ids, clk: clk, bus: bus,
	}
}

// Execute 执行新增。
func (uc *AddDocumentUseCase) Execute(ctx context.Context, cmd AddDocumentCommand) (AddDocumentResult, error) {
	kbID := knowledgedomain.NewKnowledgeBaseId(cmd.KnowledgeBaseID)
	kb, err := uc.kbs.FindByID(ctx, kbID)
	if err != nil {
		if errors.Is(err, knowledgedomain.ErrNotFound) {
			return AddDocumentResult{}, fmt.Errorf("knowledge: knowledge base %s not found: %w", cmd.KnowledgeBaseID, err)
		}
		return AddDocumentResult{}, fmt.Errorf("knowledge: load knowledge base: %w", err)
	}

	now := uc.clk.Now()
	source := knowledgedomain.SourceRef{
		Kind:  cmd.SourceKind,
		RefID: cmd.SourceRefID,
		Title: cmd.Title,
	}
	text, err := uc.resolveText(ctx, source, cmd.Text)
	if err != nil {
		return AddDocumentResult{}, err
	}
	doc, err := knowledgedomain.NewDocument(
		knowledgedomain.DocumentId(uc.ids.New()),
		kb.OwnerID(),
		kbID,
		source,
		cmd.Title,
		text,
		now,
	)
	if err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: create document: %w", err)
	}

	chunks, err := buildChunks(ctx, uc.chunker, uc.embedder, uc.ids, text, cmd.Sections)
	if err != nil {
		return AddDocumentResult{}, err
	}
	if err := doc.ReplaceChunks(chunks, now); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: replace chunks: %w", err)
	}
	if uc.retriever != nil {
		if err := uc.retriever.Upsert(ctx, kbID, doc); err != nil {
			return AddDocumentResult{}, fmt.Errorf("knowledge: upsert chunks: %w", err)
		}
	}
	if err := doc.MarkIndexed(uc.clk.Now()); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: mark indexed: %w", err)
	}
	if err := uc.docs.Save(ctx, doc); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: save document: %w", err)
	}
	if err := kb.AddDocument(doc.ToRef(), uc.clk.Now()); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: register document ref: %w", err)
	}
	if err := uc.kbs.Save(ctx, kb); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: save knowledge base: %w", err)
	}

	events := append(doc.PullEvents(), kb.PullEvents()...)
	if err := publishEvents(ctx, uc.bus, events); err != nil {
		return AddDocumentResult{}, fmt.Errorf("knowledge: publish events: %w", err)
	}
	return AddDocumentResult{DocumentID: doc.ID().String(), ChunkCount: len(doc.Chunks())}, nil
}

// resolveText 确定文档正文：调用方已持有原文时（如报告索引）直接使用，
// 否则按来源类型读取——HTTP 新增文档走的就是这条路径。
func (uc *AddDocumentUseCase) resolveText(ctx context.Context, source knowledgedomain.SourceRef, text string) (string, error) {
	if trimmed := strings.TrimSpace(text); trimmed != "" {
		return trimmed, nil
	}
	if uc.reader == nil {
		return "", errors.New("knowledge: document reader is not configured")
	}
	read, err := uc.reader.Read(ctx, source)
	if err != nil {
		return "", fmt.Errorf("knowledge: read source: %w", err)
	}
	return read, nil
}

type pendingChunk struct {
	content  string
	metadata map[string]string
	tokens   int
}

// buildChunks 切片文本并按需向量化，产出文档切片实体。被 add/reindex 复用。
//
// 当 Sections 非空时按章节分别切片，并把章节信息写入每个 chunk 的 metadata；
// 否则保持原有的整段文本切片行为。
func buildChunks(ctx context.Context, chunker knowledgesvc.Chunker, embedder knowledgesvc.Embedder, ids idgen.Generator, text string, sections []SectionInput) ([]*knowledgedomain.Chunk, error) {
	pending := make([]pendingChunk, 0)
	if len(sections) > 0 {
		for _, section := range sections {
			content := strings.TrimSpace(section.Text)
			if content == "" {
				continue
			}
			if title := strings.TrimSpace(section.Title); title != "" && !strings.HasPrefix(content, title) {
				content = title + "\n" + content
			}
			raw, err := chunker.Chunk(ctx, content, knowledgesvc.ChunkOptions{})
			if err != nil {
				return nil, fmt.Errorf("knowledge: chunk section: %w", err)
			}
			for _, rc := range raw {
				metadata := cloneMetadata(section.Metadata)
				if section.ID != "" {
					metadata["section_id"] = section.ID
				}
				metadata["section_title"] = section.Title
				metadata["section_type"] = section.Type
				metadata["section_order"] = strconv.Itoa(section.Order)
				metadata["index"] = strconv.Itoa(len(pending))
				pending = append(pending, pendingChunk{content: rc.Content, metadata: metadata, tokens: rc.Tokens})
			}
		}
	}

	if len(pending) == 0 && strings.TrimSpace(text) != "" {
		raw, err := chunker.Chunk(ctx, text, knowledgesvc.ChunkOptions{})
		if err != nil {
			return nil, fmt.Errorf("knowledge: chunk text: %w", err)
		}
		for _, rc := range raw {
			pending = append(pending, pendingChunk{content: rc.Content, metadata: rc.Metadata, tokens: rc.Tokens})
		}
	}
	if len(pending) == 0 {
		return nil, errors.New("knowledge: text produced no chunks")
	}

	contents := make([]string, len(pending))
	for i := range pending {
		contents[i] = pending[i].content
	}
	var embeddings []knowledgedomain.Embedding
	if embedder != nil {
		var err error
		embeddings, err = embedder.Embed(ctx, contents)
		if err != nil {
			return nil, fmt.Errorf("knowledge: embed chunks: %w", err)
		}
		if len(embeddings) != len(pending) {
			return nil, fmt.Errorf("knowledge: embedder returned %d vectors for %d chunks", len(embeddings), len(pending))
		}
	}
	chunks := make([]*knowledgedomain.Chunk, 0, len(pending))
	for i := range pending {
		chunk, err := knowledgedomain.NewChunk(knowledgedomain.ChunkId(ids.New()), i, pending[i].content, pending[i].metadata)
		if err != nil {
			return nil, fmt.Errorf("knowledge: build chunk: %w", err)
		}
		if pending[i].tokens > 0 {
			chunk.SetTokenCount(pending[i].tokens)
		}
		if embeddings != nil {
			chunk.SetEmbedding(embeddings[i])
		}
		chunks = append(chunks, chunk)
	}
	return chunks, nil
}

func cloneMetadata(in map[string]string) map[string]string {
	out := make(map[string]string, len(in)+8)
	for k, v := range in {
		out[k] = v
	}
	return out
}
