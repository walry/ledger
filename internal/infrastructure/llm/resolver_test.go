package llm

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

func newChatConfig(t *testing.T, id string, owner ddd.OwnerID, model, baseURL string, active bool) *modelconfig.ModelConfig {
	t.Helper()
	cfg, err := modelconfig.NewModelConfig(
		modelconfig.ModelConfigId(id), owner, id, modelconfig.UsageChat, modelconfig.ProviderOpenAI,
		baseURL, "test-key", model, 0, modelconfig.DefaultParameters(), time.Now(),
	)
	if err != nil {
		t.Fatalf("new chat config: %v", err)
	}
	if active {
		cfg.Activate(time.Now())
	}
	return cfg
}

func TestChatResolverSelectsActiveChatConfigPerOwner(t *testing.T) {
	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{
		newChatConfig(t, "system-chat", "", "system-model", "http://system", true),
		newChatConfig(t, "user-chat", "user-1", "user-model", "http://user", true),
	}}
	resolver := NewChatResolver(repo, NewClientFactory())

	if _, model, err := resolver.Resolve(ddd.WithOwner(context.Background(), "user-1")); err != nil || model != "user-model" {
		t.Fatalf("user resolve: model=%q err=%v", model, err)
	}
	if _, model, err := resolver.Resolve(ddd.WithOwner(context.Background(), "user-2")); err != nil || model != "system-model" {
		t.Fatalf("system fallback: model=%q err=%v", model, err)
	}
	if _, model, err := resolver.Resolve(context.Background()); err != nil || model != "system-model" {
		t.Fatalf("no owner fallback: model=%q err=%v", model, err)
	}
}

func TestChatResolverIgnoresOtherUsage(t *testing.T) {
	embedding, err := modelconfig.NewModelConfig(
		modelconfig.ModelConfigId("emb"), "user-1", "emb", modelconfig.UsageEmbedding,
		modelconfig.ProviderOpenAI, "http://emb", "key", "embed-model", 1536,
		modelconfig.DefaultParameters(), time.Now(),
	)
	if err != nil {
		t.Fatalf("new embedding config: %v", err)
	}
	embedding.Activate(time.Now())

	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{embedding}}
	resolver := NewChatResolver(repo, NewClientFactory())
	if _, _, err := resolver.Resolve(ddd.WithOwner(context.Background(), "user-1")); !errors.Is(err, modelconfig.ErrNoActive) {
		t.Fatalf("expected ErrNoActive, got %v", err)
	}
}

func TestResolvingClientInjectsResolvedModel(t *testing.T) {
	var gotModel string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected authorization %q", r.Header.Get("Authorization"))
		}
		var body struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		gotModel = body.Model
		_, _ = w.Write([]byte(`{
			"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}
		}`))
	}))
	defer server.Close()

	repo := &fakeModelRepo{configs: []*modelconfig.ModelConfig{
		newChatConfig(t, "user-chat", "user-1", "gpt-dynamic", server.URL, true),
	}}
	resolver := NewChatResolver(repo, NewClientFactory())
	client := NewResolvingClient(resolver)

	resp, err := client.Invoke(ddd.WithOwner(context.Background(), "user-1"), modelconfig.Request{
		Messages: []modelconfig.Message{{Role: modelconfig.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if resp.Content != "ok" {
		t.Fatalf("response content = %q", resp.Content)
	}
	if gotModel != "gpt-dynamic" {
		t.Fatalf("request model = %q, want gpt-dynamic", gotModel)
	}
}

func TestResolvingClientNoActiveConfig(t *testing.T) {
	resolver := NewChatResolver(&fakeModelRepo{}, NewClientFactory())
	client := NewResolvingClient(resolver)
	if _, err := client.Invoke(context.Background(), modelconfig.Request{}); !errors.Is(err, modelconfig.ErrNoActive) {
		t.Fatalf("expected ErrNoActive, got %v", err)
	}
}
