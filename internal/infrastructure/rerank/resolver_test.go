package rerank

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	"github.com/walry/ledger/internal/domain/knowledge"
	"github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/internal/domain/modelconfig"
)

type fakeModelRepo struct {
	configs []*modelconfig.ModelConfig
}

func (r *fakeModelRepo) Save(context.Context, *modelconfig.ModelConfig) error { return nil }
func (r *fakeModelRepo) FindByID(context.Context, modelconfig.ModelConfigId) (*modelconfig.ModelConfig, error) {
	return nil, modelconfig.ErrNotFound
}
func (r *fakeModelRepo) List(context.Context, modelconfig.Usage, int, int) ([]*modelconfig.ModelConfig, int64, error) {
	return r.configs, int64(len(r.configs)), nil
}
func (r *fakeModelRepo) Delete(context.Context, modelconfig.ModelConfigId) error { return nil }

func (r *fakeModelRepo) FindActive(ctx context.Context, usage modelconfig.Usage) (*modelconfig.ModelConfig, error) {
	owner, scoped := ddd.OwnerFrom(ctx)
	var system *modelconfig.ModelConfig
	for _, c := range r.configs {
		if c.Usage() != usage || !c.Active() || !c.Enabled() {
			continue
		}
		switch {
		case c.OwnerID().IsZero():
			if system == nil {
				system = c
			}
		case scoped && c.OwnerID() == owner:
			return c, nil
		}
	}
	if system != nil {
		return system, nil
	}
	return nil, modelconfig.ErrNoActive
}

func newRerankConfig(t *testing.T, provider modelconfig.ProviderType, baseURL string, active bool) *modelconfig.ModelConfig {
	t.Helper()
	cfg, err := modelconfig.NewModelConfig(
		modelconfig.ModelConfigId("rerank"), "user-1", "rerank", modelconfig.UsageRerank, provider,
		baseURL, "test-key", "rerank-model", 0, modelconfig.DefaultParameters(), time.Now(),
	)
	if err != nil {
		t.Fatalf("new rerank config: %v", err)
	}
	if active {
		cfg.Activate(time.Now())
	}
	return cfg
}

func testChunks() []service.RetrievedChunk {
	return []service.RetrievedChunk{
		{KnowledgeBaseID: knowledge.NewKnowledgeBaseId("kb"), DocumentID: knowledge.NewDocumentId("doc"), ChunkID: knowledge.NewChunkId("c1"), Content: "first", Score: 0.9},
		{KnowledgeBaseID: knowledge.NewKnowledgeBaseId("kb"), DocumentID: knowledge.NewDocumentId("doc"), ChunkID: knowledge.NewChunkId("c2"), Content: "second", Score: 0.8},
	}
}

func TestResolverReranksWithActiveConfig(t *testing.T) {
	var gotPath, gotModel, gotQuery string
	var gotDocuments []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		var body struct {
			Model     string   `json:"model"`
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
			TopN      int      `json:"top_n"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel, gotQuery, gotDocuments = body.Model, body.Query, body.Documents
		_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.95},{"index":0,"relevance_score":0.20}]}`))
	}))
	defer server.Close()

	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{
		newRerankConfig(t, modelconfig.ProviderRerankCompatible, server.URL, true),
	}}
	resolver := NewResolver(repo)

	ctx := ddd.WithOwner(context.Background(), "user-1")
	chunks, err := resolver.Rerank(ctx, "net income", testChunks(), 2)
	if err != nil {
		t.Fatalf("rerank: %v", err)
	}
	if gotPath != "/rerank" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotModel != "rerank-model" || gotQuery != "net income" {
		t.Fatalf("model=%q query=%q", gotModel, gotQuery)
	}
	if len(gotDocuments) != 2 || gotDocuments[0] != "first" || gotDocuments[1] != "second" {
		t.Fatalf("documents = %v", gotDocuments)
	}
	if len(chunks) != 2 || chunks[0].ChunkID.String() != "c2" {
		t.Fatalf("unexpected order: %+v", chunks)
	}
	if chunks[0].Score != 0.95 {
		t.Fatalf("score = %v, want 0.95", chunks[0].Score)
	}
}

func TestResolverUsesCohereEndpoint(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":1}]}`))
	}))
	defer server.Close()

	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{
		newRerankConfig(t, modelconfig.ProviderCohere, server.URL, true),
	}}
	if _, err := NewResolver(repo).Rerank(ddd.WithOwner(context.Background(), "user-1"), "q", testChunks(), 1); err != nil {
		t.Fatalf("rerank: %v", err)
	}
	if gotPath != "/v2/rerank" {
		t.Fatalf("path = %q, want /v2/rerank", gotPath)
	}
}

func TestResolverFallsBackToPassthrough(t *testing.T) {
	resolver := NewResolver(&fakeModelRepo{})
	chunks := testChunks()
	out, err := resolver.Rerank(context.Background(), "q", chunks, 1)
	if err != nil {
		t.Fatalf("rerank: %v", err)
	}
	if len(out) != 1 || out[0].ChunkID.String() != "c1" {
		t.Fatalf("unexpected fallback: %+v", out)
	}
}
