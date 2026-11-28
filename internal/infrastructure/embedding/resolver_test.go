package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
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

func newEmbeddingConfig(t *testing.T, id string, owner ddd.OwnerID, model, baseURL string, dimension int, active bool) *modelconfig.ModelConfig {
	t.Helper()
	cfg, err := modelconfig.NewModelConfig(
		modelconfig.ModelConfigId(id), owner, id, modelconfig.UsageEmbedding, modelconfig.ProviderOpenAI,
		baseURL, "test-key", model, dimension, modelconfig.DefaultParameters(), time.Now(),
	)
	if err != nil {
		t.Fatalf("new embedding config: %v", err)
	}
	if active {
		cfg.Activate(time.Now())
	}
	return cfg
}

func TestResolverUsesActiveEmbeddingConfig(t *testing.T) {
	var gotPath, gotAuth, gotModel string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel = body.Model
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[0.1,0.2,0.3]}]}`))
	}))
	defer server.Close()

	// 对话配置排在前面，验证按用途挑选而不是取第一条。
	chat, err := modelconfig.NewModelConfig(
		modelconfig.ModelConfigId("chat"), "user-1", "chat", modelconfig.UsageChat,
		modelconfig.ProviderOpenAI, server.URL, "test-key", "chat-model", 0,
		modelconfig.DefaultParameters(), time.Now(),
	)
	if err != nil {
		t.Fatalf("new chat config: %v", err)
	}
	chat.Activate(time.Now())

	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{
		chat,
		newEmbeddingConfig(t, "emb", "user-1", "embed-model", server.URL, 3, true),
	}}
	resolver := NewResolver(repo, 3)

	ctx := ddd.WithOwner(context.Background(), "user-1")
	vectors, err := resolver.Embed(ctx, []string{"hello"})
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(vectors) != 1 || len(vectors[0].Vector()) != 3 {
		t.Fatalf("unexpected vectors: %+v", vectors)
	}
	if gotPath != "/embeddings" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer test-key" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotModel != "embed-model" {
		t.Fatalf("model = %q", gotModel)
	}

	model, dimension, err := resolver.ActiveEmbedding(ctx)
	if err != nil || model != "embed-model" || dimension != 3 {
		t.Fatalf("ActiveEmbedding = %q, %d, %v", model, dimension, err)
	}
}

func TestResolverNoActiveEmbeddingConfig(t *testing.T) {
	resolver := NewResolver(&fakeModelRepo{}, 3)
	if _, err := resolver.Embed(context.Background(), []string{"hello"}); !errors.Is(err, modelconfig.ErrNoActive) {
		t.Fatalf("expected ErrNoActive, got %v", err)
	}
	if _, _, err := resolver.ActiveEmbedding(context.Background()); !errors.Is(err, modelconfig.ErrNoActive) {
		t.Fatalf("expected ErrNoActive, got %v", err)
	}
}
