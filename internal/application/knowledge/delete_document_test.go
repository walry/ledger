package knowledge

import (
	"context"
	"errors"
	"testing"
	"time"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/pkg/clock"
)

type deleteDocRepo struct {
	docs    map[string]*knowledgedomain.Document
	deleted []string
}

func (r *deleteDocRepo) Save(context.Context, *knowledgedomain.Document) error { return nil }
func (r *deleteDocRepo) FindByID(_ context.Context, id knowledgedomain.DocumentId) (*knowledgedomain.Document, error) {
	d, ok := r.docs[id.String()]
	if !ok {
		return nil, knowledgedomain.ErrNotFound
	}
	return d, nil
}
func (r *deleteDocRepo) FindBySource(context.Context, knowledgedomain.KnowledgeBaseId, knowledgedomain.SourceKind, string) (*knowledgedomain.Document, error) {
	return nil, knowledgedomain.ErrNotFound
}
func (r *deleteDocRepo) ListByKnowledgeBase(context.Context, knowledgedomain.KnowledgeBaseId) ([]*knowledgedomain.Document, error) {
	return nil, nil
}
func (r *deleteDocRepo) Delete(_ context.Context, id knowledgedomain.DocumentId) error {
	r.deleted = append(r.deleted, id.String())
	return nil
}

type deleteKBRepo struct {
	kb    *knowledgedomain.KnowledgeBase
	saved int
}

func (r *deleteKBRepo) Save(_ context.Context, kb *knowledgedomain.KnowledgeBase) error {
	r.kb = kb
	r.saved++
	return nil
}
func (r *deleteKBRepo) FindByID(_ context.Context, id knowledgedomain.KnowledgeBaseId) (*knowledgedomain.KnowledgeBase, error) {
	if r.kb == nil || r.kb.ID() != id {
		return nil, knowledgedomain.ErrNotFound
	}
	return r.kb, nil
}
func (r *deleteKBRepo) List(context.Context, int, int) ([]*knowledgedomain.KnowledgeBase, int64, error) {
	return nil, 0, nil
}
func (r *deleteKBRepo) Delete(context.Context, knowledgedomain.KnowledgeBaseId) error { return nil }

type deleteRetriever struct {
	deleted []string
}

func (r *deleteRetriever) Upsert(context.Context, knowledgedomain.KnowledgeBaseId, *knowledgedomain.Document) error {
	return nil
}
func (r *deleteRetriever) DeleteDocument(_ context.Context, _ knowledgedomain.KnowledgeBaseId, docID knowledgedomain.DocumentId) error {
	r.deleted = append(r.deleted, docID.String())
	return nil
}
func (r *deleteRetriever) Retrieve(context.Context, string, []knowledgedomain.KnowledgeBaseId, int) ([]knowledgesvc.RetrievedChunk, error) {
	return nil, nil
}

func newDeleteUseCase(docs *deleteDocRepo, kbs *deleteKBRepo, ret *deleteRetriever) *DeleteDocumentUseCase {
	return NewDeleteDocumentUseCase(docs, kbs, ret, clock.System(), nil)
}

func TestDeleteDocumentRemovesVectorsRowAndRef(t *testing.T) {
	doc := testDocument("原文")
	now := time.Now()
	kb := knowledgedomain.RehydrateKnowledgeBase(
		knowledgedomain.NewKnowledgeBaseId("kb-1"), "user-1", "财务报告知识库", "", "", 1024,
		[]knowledgedomain.DocumentRef{{DocumentID: doc.ID(), Title: doc.Title()}}, now, now,
	)
	docs := &deleteDocRepo{docs: map[string]*knowledgedomain.Document{"doc-1": doc}}
	kbs := &deleteKBRepo{kb: kb}
	ret := &deleteRetriever{}

	if err := newDeleteUseCase(docs, kbs, ret).Execute(context.Background(), DeleteDocumentCommand{DocumentID: "doc-1"}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(ret.deleted) != 1 || ret.deleted[0] != "doc-1" {
		t.Errorf("vectors deleted = %v, want [doc-1]", ret.deleted)
	}
	if len(docs.deleted) != 1 || docs.deleted[0] != "doc-1" {
		t.Errorf("documents deleted = %v, want [doc-1]", docs.deleted)
	}
	if kbs.saved != 1 {
		t.Errorf("knowledge base saved %d times, want 1", kbs.saved)
	}
	if got := len(kbs.kb.Documents()); got != 0 {
		t.Errorf("refs = %d, want 0 after delete", got)
	}
}

func TestDeleteDocumentNotFound(t *testing.T) {
	docs := &deleteDocRepo{docs: map[string]*knowledgedomain.Document{}}
	kbs := &deleteKBRepo{}
	err := newDeleteUseCase(docs, kbs, &deleteRetriever{}).
		Execute(context.Background(), DeleteDocumentCommand{DocumentID: "missing"})
	if !errors.Is(err, knowledgedomain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if len(docs.deleted) != 0 {
		t.Errorf("should not delete anything, got %v", docs.deleted)
	}
}
