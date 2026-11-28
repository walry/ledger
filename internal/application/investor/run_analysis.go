package investor

import (
	"context"
	"errors"
	"fmt"

	domain "github.com/walry/ledger/internal/domain/investor"
	investorsvc "github.com/walry/ledger/internal/domain/investor/service"
	"github.com/walry/ledger/pkg/clock"
)

// RunAnalysisCommand 是执行分析的输入。
type RunAnalysisCommand struct {
	AnalysisID string
}

// RunAnalysisUseCase 执行一份已入队的产物：补写解读，然后把状态落到终态。
//
// 数值在提交时就已经算完并写入，这里只做解读。这样拆开的原因是两者失败代价不同：
// 数字算不出来是真正的失败；模型不可用只是少一段文字，不该让一份算对了的产物作废。
type RunAnalysisUseCase struct {
	runs      domain.AnalysisRepository
	narrative investorsvc.NarrativeGenerator
	clk       clock.Clock
}

// NewRunAnalysisUseCase 创建执行用例。
func NewRunAnalysisUseCase(
	runs domain.AnalysisRepository,
	narrative investorsvc.NarrativeGenerator,
	clk clock.Clock,
) *RunAnalysisUseCase {
	return &RunAnalysisUseCase{runs: runs, narrative: narrative, clk: clk}
}

// Execute 执行一份产物。
func (uc *RunAnalysisUseCase) Execute(ctx context.Context, cmd RunAnalysisCommand) error {
	run, err := uc.runs.FindByID(ctx, domain.NewAnalysisRunId(cmd.AnalysisID))
	if err != nil {
		return err
	}
	// claim 已经把行改成 running；状态不是 running 说明有人绕过队列直接调用了
	// 这个用例，或者同一行被两个 worker 抢到（不应发生）。宁可报错也不要重写
	// 一份可能已经 succeeded 的产物。
	if run.Status() != domain.RunRunning {
		return fmt.Errorf("investor: analysis %s is %s, not running", run.ID(), run.Status())
	}

	now := uc.clk.Now()
	if !run.IncludeNarrative() {
		run.MarkSucceeded("", "", "", "", now)
		return uc.runs.Update(ctx, run)
	}

	narrative, err := uc.narrative.Generate(ctx, investorsvc.NarrativeInput{Payload: run.Payload()})
	if err != nil {
		// 解读失败不改状态：payload 完整可用，用户要的是数字与结论；
		// 想重试解读就再提交一版，而不是把一份成功的分析标成失败。
		run.MarkSucceeded("", err.Error(), "", "", now)
		if updateErr := uc.runs.Update(ctx, run); updateErr != nil {
			return errors.Join(err, updateErr)
		}
		return nil
	}

	run.MarkSucceeded(narrative.Text, "", narrative.ModelConfigID, narrative.PromptVersion, now)
	return uc.runs.Update(ctx, run)
}
