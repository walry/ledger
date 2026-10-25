// Package rerank 提供 Cohere/Jina 兼容的检索重排客户端。
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/walry/ledger/internal/domain/knowledge/service"
	"github.com/walry/ledger/internal/domain/modelconfig"
)

// 供应商默认服务地址。
const (
	defaultCohereBaseURL = "https://api.cohere.com"
	defaultJinaBaseURL   = "https://api.jina.ai/v1"
)

// Client 通过 /rerank 协议对检索结果重新打分。
type Client struct {
	baseURL  string
	apiKey   string
	model    string
	provider modelconfig.ProviderType
	http     *http.Client
}

// NewClient 依据模型配置构造重排客户端。
func NewClient(cfg *modelconfig.ModelConfig) (*Client, error) {
	if cfg == nil {
		return nil, errors.New("rerank: model config is nil")
	}
	baseURL := strings.TrimRight(cfg.BaseURL(), "/")
	if baseURL == "" {
		switch cfg.Provider() {
		case modelconfig.ProviderCohere:
			baseURL = defaultCohereBaseURL
		case modelconfig.ProviderJina:
			baseURL = defaultJinaBaseURL
		default:
			return nil, fmt.Errorf("rerank: base url is required for provider %q", cfg.Provider())
		}
	}
	return &Client{
		baseURL:  baseURL,
		apiKey:   cfg.APIKey(),
		model:    cfg.Model(),
		provider: cfg.Provider(),
		http:     &http.Client{},
	}, nil
}

type rerankRequest struct {
	Model     string   `json:"model"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
	TopN      int      `json:"top_n"`
}

type rerankResponse struct {
	Results []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
	} `json:"results"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type scoredChunk struct {
	chunk service.RetrievedChunk
	score float64
}

// Rerank 对切片重新排序并返回前 topN 条。
func (c *Client) Rerank(ctx context.Context, query string, chunks []service.RetrievedChunk, topN int) ([]service.RetrievedChunk, error) {
	if len(chunks) == 0 {
		return chunks, nil
	}
	if topN <= 0 || topN > len(chunks) {
		topN = len(chunks)
	}
	documents := make([]string, len(chunks))
	for i, chunk := range chunks {
		documents[i] = chunk.Content
	}

	body, err := json.Marshal(rerankRequest{
		Model:     c.model,
		Query:     query,
		Documents: documents,
		TopN:      topN,
	})
	if err != nil {
		return nil, fmt.Errorf("rerank: encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("rerank: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank: request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("rerank: read response: %w", err)
	}
	var parsed rerankResponse
	if err := json.Unmarshal(data, &parsed); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("rerank: http %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("rerank: decode response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("rerank: http %d: %s", resp.StatusCode, errorMessage(parsed))
	}
	if parsed.Error != nil {
		return nil, fmt.Errorf("rerank: %s", parsed.Error.Message)
	}

	scored := make([]scoredChunk, 0, len(parsed.Results))
	if len(parsed.Results) == 0 {
		return truncate(chunks, topN), nil
	}
	for _, item := range parsed.Results {
		if item.Index < 0 || item.Index >= len(chunks) {
			return nil, fmt.Errorf("rerank: result index %d out of range", item.Index)
		}
		scored = append(scored, scoredChunk{chunk: chunks[item.Index], score: item.RelevanceScore})
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].score > scored[j].score })

	if len(scored) > topN {
		scored = scored[:topN]
	}
	out := make([]service.RetrievedChunk, len(scored))
	for i, item := range scored {
		chunk := item.chunk
		chunk.Score = item.score
		out[i] = chunk
	}
	return out, nil
}

func (c *Client) endpoint() string {
	if c.provider == modelconfig.ProviderCohere {
		return c.baseURL + "/v2/rerank"
	}
	return c.baseURL + "/rerank"
}

func errorMessage(resp rerankResponse) string {
	if resp.Error != nil && resp.Error.Message != "" {
		return resp.Error.Message
	}
	return "unknown error"
}
