package llm

import (
	"context"
	"fmt"

	"github.com/walry/ledger/internal/domain/modelconfig"
)

// ChatResolver 按当前用户解析生效的对话模型配置，并构造客户端。
//
// 上下文中携带用户时优先使用该用户的生效配置，否则回退到系统默认配置。
type ChatResolver struct {
	repo    modelconfig.Repository
	factory *ClientFactory
}

// NewChatResolver 构造对话模型解析器。
func NewChatResolver(repo modelconfig.Repository, factory *ClientFactory) *ChatResolver {
	return &ChatResolver{repo: repo, factory: factory}
}

// Resolve 返回对话客户端与模型名。
func (r *ChatResolver) Resolve(ctx context.Context) (modelconfig.ClientPort, string, error) {
	cfg, err := r.repo.FindActive(ctx, modelconfig.UsageChat)
	if err != nil {
		return nil, "", fmt.Errorf("llm: resolve chat config: %w", err)
	}
	client, err := r.factory.Create(cfg)
	if err != nil {
		return nil, "", err
	}
	return client, cfg.Model(), nil
}

// ResolvingClient 是延迟解析的对话客户端：每次调用时按 ctx 中的用户解析配置。
//
// 适合上下文摘要、报告抽取等没有固定模型绑定的辅助调用。
type ResolvingClient struct {
	resolver *ChatResolver
}

// NewResolvingClient 构造延迟解析客户端。
func NewResolvingClient(resolver *ChatResolver) *ResolvingClient {
	return &ResolvingClient{resolver: resolver}
}

var _ modelconfig.ClientPort = (*ResolvingClient)(nil)

// Invoke 解析配置后执行非流式调用；请求未指定模型时使用配置中的模型。
func (c *ResolvingClient) Invoke(ctx context.Context, req modelconfig.Request) (modelconfig.Response, error) {
	client, model, err := c.resolver.Resolve(ctx)
	if err != nil {
		return modelconfig.Response{}, err
	}
	if req.Model == "" {
		req.Model = model
	}
	return client.Invoke(ctx, req)
}

// Stream 解析配置后执行流式调用；请求未指定模型时使用配置中的模型。
func (c *ResolvingClient) Stream(ctx context.Context, req modelconfig.Request) (<-chan modelconfig.Chunk, error) {
	client, model, err := c.resolver.Resolve(ctx)
	if err != nil {
		return nil, err
	}
	if req.Model == "" {
		req.Model = model
	}
	return client.Stream(ctx, req)
}
