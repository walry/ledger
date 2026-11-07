package agent

import (
	"context"
	"errors"
	"fmt"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	"github.com/walry/ledger/internal/domain/ddd"
	tooldomain "github.com/walry/ledger/internal/domain/tool"
	"github.com/walry/ledger/pkg/clock"
)

// UnbindToolUseCase 解绑草稿智能体的工具。
type UnbindToolUseCase struct {
	repo agentdomain.Repository
	clk  clock.Clock
	bus  ddd.EventBus
}

// NewUnbindToolUseCase 创建解绑工具用例。
func NewUnbindToolUseCase(repo agentdomain.Repository, clk clock.Clock, bus ddd.EventBus) *UnbindToolUseCase {
	return &UnbindToolUseCase{repo: repo, clk: clk, bus: bus}
}

// Execute 执行解绑。
func (uc *UnbindToolUseCase) Execute(ctx context.Context, cmd UnbindToolCommand) (UnbindToolResult, error) {
	a, err := uc.repo.FindByID(ctx, agentdomain.NewAgentId(cmd.AgentID))
	if err != nil {
		if errors.Is(err, agentdomain.ErrNotFound) {
			return UnbindToolResult{}, fmt.Errorf("agent: %s not found: %w", cmd.AgentID, err)
		}
		return UnbindToolResult{}, fmt.Errorf("agent: load agent: %w", err)
	}
	if a.IsSystem() {
		return UnbindToolResult{}, errors.New("agent: builtin agent is read-only")
	}
	if err := a.UnbindTool(tooldomain.NewToolId(cmd.ToolID), uc.clk.Now()); err != nil {
		return UnbindToolResult{}, fmt.Errorf("agent: unbind tool: %w", err)
	}
	if err := uc.repo.Save(ctx, a); err != nil {
		return UnbindToolResult{}, fmt.Errorf("agent: save agent: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, a.PullEvents()); err != nil {
		return UnbindToolResult{}, fmt.Errorf("agent: publish events: %w", err)
	}
	return UnbindToolResult{AgentID: a.ID().String()}, nil
}
