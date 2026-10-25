package modelconfig

import (
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

var testNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newTestConfig(t *testing.T, usage Usage, provider ProviderType, dimension int) *ModelConfig {
	t.Helper()
	mc, err := NewModelConfig(
		ModelConfigId("mc-1"), ddd.OwnerID("user-1"), "test", usage, provider,
		"", "key", "model-x", dimension, DefaultParameters(), testNow,
	)
	if err != nil {
		t.Fatalf("new model config: %v", err)
	}
	return mc
}

func TestNewModelConfigValidatesUsageAndProvider(t *testing.T) {
	tests := []struct {
		name     string
		usage    Usage
		provider ProviderType
		dim      int
		wantErr  bool
	}{
		{"chat openai", UsageChat, ProviderOpenAI, 0, false},
		{"chat anthropic", UsageChat, ProviderAnthropic, 0, false},
		{"embedding openai", UsageEmbedding, ProviderOpenAI, 1536, false},
		{"embedding anthropic", UsageEmbedding, ProviderAnthropic, 1536, true},
		{"embedding without dimension", UsageEmbedding, ProviderOpenAI, 0, true},
		{"chat with dimension", UsageChat, ProviderOpenAI, 1536, true},
		{"rerank cohere", UsageRerank, ProviderCohere, 0, false},
		{"rerank openai", UsageRerank, ProviderOpenAI, 0, true},
		{"unknown usage", Usage("image"), ProviderOpenAI, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewModelConfig(
				ModelConfigId("mc-1"), ddd.OwnerID("user-1"), "test", tt.usage, tt.provider,
				"", "key", "model-x", tt.dim, DefaultParameters(), testNow,
			)
			if (err != nil) != tt.wantErr {
				t.Fatalf("wantErr=%v, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestModelConfigActivate(t *testing.T) {
	mc := newTestConfig(t, UsageChat, ProviderOpenAI, 0)
	if mc.Active() {
		t.Fatal("new config should not be active")
	}
	mc.Activate(testNow)
	if !mc.Active() {
		t.Fatal("config should be active")
	}
	if events := mc.PullEvents(); len(events) != 2 { // created + activated
		t.Fatalf("expected 2 events, got %d", len(events))
	}

	mc.Disable(testNow)
	if mc.Active() {
		t.Fatal("disabled config should not stay active")
	}
	mc.Activate(testNow)
	if mc.Active() {
		t.Fatal("disabled config cannot be activated")
	}
}

func TestParseUsage(t *testing.T) {
	for _, v := range []string{"", "chat", "embedding", "rerank"} {
		if _, err := ParseUsage(v); err != nil {
			t.Fatalf("ParseUsage(%q): %v", v, err)
		}
	}
	if _, err := ParseUsage("image"); err == nil {
		t.Fatal("expected error for unknown usage")
	}
}
