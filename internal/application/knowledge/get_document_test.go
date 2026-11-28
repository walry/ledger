package knowledge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
)

type fakeDocRepo struct {
	docs map[string]*knowledgedomain.Document
}

func (f *fakeDocRepo) Save(context.Context, *knowledgedomain.Document) error { return nil }

func (f *fakeDocRepo) FindByID(_ context.Context, id knowledgedomain.DocumentId) (*knowledgedomain.Document, error) {
	d, ok := f.docs[id.String()]
	if !ok {
		return nil, knowledgedomain.ErrNotFound
	}
	return d, nil
}

func (f *fakeDocRepo) FindBySource(context.Context, knowledgedomain.KnowledgeBaseId, knowledgedomain.SourceKind, string) (*knowledgedomain.Document, error) {
	return nil, knowledgedomain.ErrNotFound
}

func (f *fakeDocRepo) ListByKnowledgeBase(context.Context, knowledgedomain.KnowledgeBaseId) ([]*knowledgedomain.Document, error) {
	return nil, nil
}

func (f *fakeDocRepo) Delete(context.Context, knowledgedomain.DocumentId) error { return nil }

func testChunk(index int, content string) *knowledgedomain.Chunk {
	return knowledgedomain.RehydrateChunk(
		knowledgedomain.NewChunkId(fmt.Sprintf("chunk-%d", index)), index, content,
		knowledgedomain.Embedding{}, map[string]string{"section_title": "经营情况"}, 16,
	)
}

func testDocument(content string, chunks ...*knowledgedomain.Chunk) *knowledgedomain.Document {
	now := time.Now()
	src := knowledgedomain.SourceRef{Kind: knowledgedomain.SourceReport, RefID: "rp-1", Title: "2024 年报"}
	return knowledgedomain.RehydrateDocument(
		knowledgedomain.NewDocumentId("doc-1"), "user-1", knowledgedomain.NewKnowledgeBaseId("kb-1"),
		src, "2024 年报", content, chunks,
		knowledgedomain.DocIndexed, "", now, now,
	)
}

func TestGetDocumentReturnsContentAndChunks(t *testing.T) {
	repo := &fakeDocRepo{docs: map[string]*knowledgedomain.Document{
		"doc-1": testDocument("完整原文", testChunk(0, "第一段"), testChunk(1, "第二段")),
	}}
	uc := NewGetDocumentUseCase(repo)

	res, err := uc.Execute(context.Background(), GetDocumentCommand{DocumentID: "doc-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Content != "完整原文" {
		t.Errorf("Content = %q, want 完整原文", res.Content)
	}
	if len(res.Chunks) != 2 {
		t.Fatalf("chunks = %d, want 2", len(res.Chunks))
	}
	if res.Chunks[0].Index != 0 || res.Chunks[0].Content != "第一段" {
		t.Errorf("chunk[0] = %+v", res.Chunks[0])
	}
	if res.Chunks[1].Metadata["section_title"] != "经营情况" {
		t.Errorf("chunk[1] metadata = %v", res.Chunks[1].Metadata)
	}
	if res.SourceRefID != "rp-1" {
		t.Errorf("SourceRefID = %q", res.SourceRefID)
	}
}

// 老文档没有持久化原文时，按切片顺序拼接兜底，保证预览可用。
func TestGetDocumentFallsBackToChunkText(t *testing.T) {
	repo := &fakeDocRepo{docs: map[string]*knowledgedomain.Document{
		"doc-1": testDocument("", testChunk(0, "第一段"), testChunk(1, "第二段")),
	}}
	uc := NewGetDocumentUseCase(repo)

	res, err := uc.Execute(context.Background(), GetDocumentCommand{DocumentID: "doc-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Content != "第一段\n第二段" {
		t.Errorf("Content = %q, want 第一段\\n第二段", res.Content)
	}
}

func TestGetDocumentNotFound(t *testing.T) {
	uc := NewGetDocumentUseCase(&fakeDocRepo{docs: map[string]*knowledgedomain.Document{}})
	_, err := uc.Execute(context.Background(), GetDocumentCommand{DocumentID: "missing"})
	if !errors.Is(err, knowledgedomain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
