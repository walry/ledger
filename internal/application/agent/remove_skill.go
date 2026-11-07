package agent

import (
	"context"
	"errors"
	"fmt"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	"github.com/walry/ledger/internal/domain/ddd"
	"github.com/walry/ledger/pkg/clock"
)

// RemoveSkillUseCase 解绑草稿智能体的技能。
type RemoveSkillUseCase struct {
	repo agentdomain.Repository
	clk  clock.Clock
	bus  ddd.EventBus
}

// NewRemoveSkillUseCase 创建解绑技能用例。
func NewRemoveSkillUseCase(repo agentdomain.Repository, clk clock.Clock, bus ddd.EventBus) *RemoveSkillUseCase {
	return &RemoveSkillUseCase{repo: repo, clk: clk, bus: bus}
}

// Execute 执行解绑。
func (uc *RemoveSkillUseCase) Execute(ctx context.Context, cmd RemoveSkillCommand) (RemoveSkillResult, error) {
	a, err := uc.repo.FindByID(ctx, agentdomain.NewAgentId(cmd.AgentID))
	if err != nil {
		if errors.Is(err, agentdomain.ErrNotFound) {
			return RemoveSkillResult{}, fmt.Errorf("agent: %s not found: %w", cmd.AgentID, err)
		}
		return RemoveSkillResult{}, fmt.Errorf("agent: load agent: %w", err)
	}
	if a.IsSystem() {
		return RemoveSkillResult{}, errors.New("agent: builtin agent is read-only")
	}
	if err := a.RemoveSkill(cmd.SkillID, uc.clk.Now()); err != nil {
		return RemoveSkillResult{}, fmt.Errorf("agent: remove skill: %w", err)
	}
	if err := uc.repo.Save(ctx, a); err != nil {
		return RemoveSkillResult{}, fmt.Errorf("agent: save agent: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, a.PullEvents()); err != nil {
		return RemoveSkillResult{}, fmt.Errorf("agent: publish events: %w", err)
	}
	return RemoveSkillResult{AgentID: a.ID().String()}, nil
}
