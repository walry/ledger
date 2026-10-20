package knowledge

import (
	"context"
	"errors"
	"testing"
	"time"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
)

type fakeKBRepo struct {
	owned map[string]bool
}

func (f *fakeKBRepo) Save(context.Context, *knowledgedomain.KnowledgeBase) error {
	return errors.New("not implemented")
}

func (f *fakeKBRepo) FindByID(_ context.Context, id knowledgedomain.KnowledgeBaseId) (*knowledgedomain.KnowledgeBase, error) {
	if !f.owned[id.String()] {
		return nil, knowledgedomain.ErrNotFound
	}
	now := time.Now()
	return knowledgedomain.RehydrateKnowledgeBase(id, "user-1", id.String(), "", "", 0, nil, now, now), nil
}

func (f *fakeKBRepo) List(context.Context, int, int) ([]*knowledgedomain.KnowledgeBase, int64, error) {
	now := time.Now()
	out := make([]*knowledgedomain.KnowledgeBase, 0, len(f.owned))
	for id := range f.owned {
		out = append(out, knowledgedomain.RehydrateKnowledgeBase(
			knowledgedomain.NewKnowledgeBaseId(id), "user-1", id, "", "", 0, nil, now, now))
	}
	return out, int64(len(out)), nil
}

func (f *fakeKBRepo) Delete(context.Context, knowledgedomain.KnowledgeBaseId) error {
	return errors.New("not implemented")
}

type recordingRetriever struct {
	got []knowledgedomain.KnowledgeBaseId
}

func (r *recordingRetriever) Upsert(context.Context, knowledgedomain.KnowledgeBaseId, *knowledgedomain.Document) error {
	return nil
}

func (r *recordingRetriever) DeleteDocument(context.Context, knowledgedomain.KnowledgeBaseId, knowledgedomain.DocumentId) error {
	return nil
}

func (r *recordingRetriever) Retrieve(_ context.Context, _ string, kbIDs []knowledgedomain.KnowledgeBaseId, _ int) ([]knowledgesvc.RetrievedChunk, error) {
	r.got = append([]knowledgedomain.KnowledgeBaseId{}, kbIDs...)
	return nil, nil
}

func TestSearchRejectsForeignKnowledgeBase(t *testing.T) {
	repo := &fakeKBRepo{owned: map[string]bool{"kb-1": true}}
	retriever := &recordingRetriever{}
	uc := NewSearchKnowledgeUseCase(repo, retriever)

	_, err := uc.Execute(context.Background(), SearchQuery{
		Query:            "收入",
		KnowledgeBaseIDs: []string{"kb-1", "kb-2"},
	})
	if !errors.Is(err, knowledgedomain.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if len(retriever.got) != 0 {
		t.Fatalf("retriever should not be called, got %v", retriever.got)
	}
}

func TestSearchUsesAllOwnedKnowledgeBasesByDefault(t *testing.T) {
	repo := &fakeKBRepo{owned: map[string]bool{"kb-1": true, "kb-2": true}}
	retriever := &recordingRetriever{}
	uc := NewSearchKnowledgeUseCase(repo, retriever)

	if _, err := uc.Execute(context.Background(), SearchQuery{Query: "收入"}); err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(retriever.got) != 2 {
		t.Fatalf("expected 2 owned knowledge bases, got %v", retriever.got)
	}
}
