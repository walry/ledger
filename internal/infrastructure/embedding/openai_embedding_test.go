package embedding

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// 验证超过单次批量上限的文本会被拆成多次请求，且返回顺序与输入一致。
func TestOpenAIEmbedderSplitsBatches(t *testing.T) {
	var mu sync.Mutex
	var sizes []int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embeddingsRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		mu.Lock()
		sizes = append(sizes, len(req.Input))
		mu.Unlock()

		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i, text := range req.Input {
			// 用文本携带的序号做向量值，便于校验跨批次拼装后的全局顺序。
			n, _ := strconv.Atoi(strings.TrimPrefix(text, "text-"))
			data[i] = item{Index: i, Embedding: []float32{float32(n)}}
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"data": data}); err != nil {
			t.Errorf("encode response: %v", err)
		}
	}))
	defer srv.Close()

	embedder := NewOpenAIEmbedder(srv.URL, "test-key", "test-model", 1)
	texts := make([]string, 45)
	for i := range texts {
		texts[i] = fmt.Sprintf("text-%d", i)
	}

	got, err := embedder.Embed(context.Background(), texts)
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(got) != len(texts) {
		t.Fatalf("expected %d embeddings, got %d", len(texts), len(got))
	}

	wantSizes := []int{maxBatchSize, maxBatchSize, 5}
	if !reflect.DeepEqual(sizes, wantSizes) {
		t.Fatalf("expected batch sizes %v, got %v", wantSizes, sizes)
	}
	for i := range got {
		if v := got[i].Vector()[0]; v != float32(i) {
			t.Fatalf("embedding %d out of order: got %v", i, v)
		}
	}
}
