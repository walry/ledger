package embedding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/knowledge"
	"github.com/walry/ledger/internal/domain/knowledge/service"
)

// defaultBaseURL 是 baseURL 缺省时的 OpenAI 服务地址。
const defaultBaseURL = "https://api.openai.com/v1"

// maxBatchSize 是单次 /embeddings 请求携带的最大文本数。
//
// OpenAI 官方允许更大的批量，但不少兼容网关对批量有硬限制（例如阿里云 MaaS
// 报 "batch size is invalid, it should not be larger than 20"），因此按 20 拆分。
const maxBatchSize = 20

// OpenAIEmbedder 通过 OpenAI /embeddings 协议生成文本向量。
type OpenAIEmbedder struct {
	baseURL   string
	apiKey    string
	model     string
	dimension int
	http      *http.Client
}

// NewOpenAIEmbedder 构造 OpenAI 向量化器。baseURL 末尾斜杠会被裁剪，
// 为空时使用 OpenAI 默认地址。
func NewOpenAIEmbedder(baseURL, apiKey, model string, dimension int) *OpenAIEmbedder {
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return &OpenAIEmbedder{
		baseURL:   baseURL,
		apiKey:    apiKey,
		model:     model,
		dimension: dimension,
		// 设置超时：网关无响应时避免任务一直挂在 running 状态。
		http: &http.Client{Timeout: 60 * time.Second},
	}
}

var _ service.Embedder = (*OpenAIEmbedder)(nil)

type embeddingsRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingsResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// Embed 将一批文本转为向量，返回顺序与输入一致。
//
// 文本按 maxBatchSize 分批请求，兼容对单次批量有上限的网关。
func (e *OpenAIEmbedder) Embed(ctx context.Context, texts []string) ([]knowledge.Embedding, error) {
	if len(texts) == 0 {
		return []knowledge.Embedding{}, nil
	}

	out := make([]knowledge.Embedding, 0, len(texts))
	for start := 0; start < len(texts); start += maxBatchSize {
		end := min(start+maxBatchSize, len(texts))
		batch, err := e.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

// embedBatch 发起一次 /embeddings 请求，texts 长度不得超过 maxBatchSize。
func (e *OpenAIEmbedder) embedBatch(ctx context.Context, texts []string) ([]knowledge.Embedding, error) {
	body, err := json.Marshal(embeddingsRequest{Model: e.model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("embedding/openai: encode request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, e.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("embedding/openai: build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+e.apiKey)

	resp, err := e.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("embedding/openai: request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("embedding/openai: read response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// 带上请求地址与响应片段：base URL 少了版本前缀时这里通常只有 404，
		// 不打印目标地址很难判断该补哪一段路径。
		return nil, fmt.Errorf("embedding/openai: http %d %s: %s",
			resp.StatusCode, httpReq.URL.String(), truncate(string(data), 200))
	}

	var parsed embeddingsResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("embedding/openai: decode response: %w", err)
	}
	if parsed.Error != nil {
		return nil, fmt.Errorf("embedding/openai: %s", parsed.Error.Message)
	}
	if len(parsed.Data) != len(texts) {
		return nil, fmt.Errorf("embedding/openai: expected %d embeddings, got %d", len(texts), len(parsed.Data))
	}

	out := make([]knowledge.Embedding, len(texts))
	for _, item := range parsed.Data {
		if item.Index < 0 || item.Index >= len(texts) {
			return nil, fmt.Errorf("embedding/openai: embedding index %d out of range", item.Index)
		}
		emb, err := knowledge.NewEmbedding(e.model, item.Embedding)
		if err != nil {
			return nil, fmt.Errorf("embedding/openai: %w", err)
		}
		out[item.Index] = emb
	}
	return out, nil
}

// Dimension 返回向量维度。
func (e *OpenAIEmbedder) Dimension() int { return e.dimension }

// Model 返回模型名。
func (e *OpenAIEmbedder) Model() string { return e.model }

// truncate 截断响应体，避免把整页 HTML 错误页写进日志。
func truncate(s string, limit int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit]) + "..."
}
