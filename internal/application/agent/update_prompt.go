package agent

import (
	"context"
	"errors"
	"fmt"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	"github.com/walry/ledger/internal/domain/ddd"
	"github.com/walry/ledger/pkg/clock"
)

// UpdateSystemPromptUseCase 编辑草稿智能体的系统提示词。
type UpdateSystemPromptUseCase struct {
	repo agentdomain.Repository
	clk  clock.Clock
	bus  ddd.EventBus
}

// NewUpdateSystemPromptUseCase 创建编辑系统提示词用例。
func NewUpdateSystemPromptUseCase(repo agentdomain.Repository, clk clock.Clock, bus ddd.EventBus) *UpdateSystemPromptUseCase {
	return &UpdateSystemPromptUseCase{repo: repo, clk: clk, bus: bus}
}

// Execute 执行编辑。
func (uc *UpdateSystemPromptUseCase) Execute(ctx context.Context, cmd UpdateSystemPromptCommand) (UpdateSystemPromptResult, error) {
	a, err := uc.repo.FindByID(ctx, agentdomain.NewAgentId(cmd.AgentID))
	if err != nil {
		if errors.Is(err, agentdomain.ErrNotFound) {
			return UpdateSystemPromptResult{}, fmt.Errorf("agent: %s not found: %w", cmd.AgentID, err)
		}
		return UpdateSystemPromptResult{}, fmt.Errorf("agent: load agent: %w", err)
	}
	if a.IsSystem() {
		return UpdateSystemPromptResult{}, errors.New("agent: builtin agent is read-only")
	}
	prompt, err := agentdomain.NewSystemPrompt(cmd.SystemPrompt)
	if err != nil {
		return UpdateSystemPromptResult{}, fmt.Errorf("agent: build system prompt: %w", err)
	}
	if err := a.UpdateSystemPrompt(prompt, uc.clk.Now()); err != nil {
		return UpdateSystemPromptResult{}, fmt.Errorf("agent: update system prompt: %w", err)
	}
	if err := uc.repo.Save(ctx, a); err != nil {
		return UpdateSystemPromptResult{}, fmt.Errorf("agent: save agent: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, a.PullEvents()); err != nil {
		return UpdateSystemPromptResult{}, fmt.Errorf("agent: publish events: %w", err)
	}
	return UpdateSystemPromptResult{AgentID: a.ID().String()}, nil
}
