package agent

import (
	"context"
	"errors"
	"fmt"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
)

// DeleteAgentUseCase 删除自定义智能体。系统内置智能体只读，不允许删除。
type DeleteAgentUseCase struct {
	repo agentdomain.Repository
}

// NewDeleteAgentUseCase 创建删除智能体用例。
func NewDeleteAgentUseCase(repo agentdomain.Repository) *DeleteAgentUseCase {
	return &DeleteAgentUseCase{repo: repo}
}

// Execute 执行删除。
func (uc *DeleteAgentUseCase) Execute(ctx context.Context, cmd DeleteAgentCommand) error {
	id := agentdomain.NewAgentId(cmd.AgentID)
	a, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, agentdomain.ErrNotFound) {
			return fmt.Errorf("agent: %s not found: %w", cmd.AgentID, err)
		}
		return fmt.Errorf("agent: load agent: %w", err)
	}
	if a.IsSystem() {
		return errors.New("agent: builtin agent is not deletable")
	}
	if err := uc.repo.Delete(ctx, id); err != nil {
		return fmt.Errorf("agent: delete agent: %w", err)
	}
	return nil
}
