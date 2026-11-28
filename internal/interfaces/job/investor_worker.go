package job

import (
	"context"
	"errors"
	"log/slog"
	"time"

	investorapp "github.com/walry/ledger/internal/application/investor"
	"github.com/walry/ledger/internal/domain/ddd"
	investordomain "github.com/walry/ledger/internal/domain/investor"
)

// InvestorWorker 轮询投资者分析产物队列并执行。
//
// 数值在 SubmitAnalysis 里已经算完，这里只补解读；所以一个慢模型不会拖住
// 提交请求，而提交请求也不会因为模型没配好而失败。
type InvestorWorker struct {
	run      *investorapp.RunAnalysisUseCase
	runs     investordomain.AnalysisRepository
	logger   *slog.Logger
	interval time.Duration
}

// NewInvestorWorker 创建工作者。
func NewInvestorWorker(
	run *investorapp.RunAnalysisUseCase,
	runs investordomain.AnalysisRepository,
	logger *slog.Logger,
) *InvestorWorker {
	if logger == nil {
		logger = slog.Default()
	}
	return &InvestorWorker{run: run, runs: runs, logger: logger, interval: 2 * time.Second}
}

// Start 启动 workers 个并发工作者，直到 ctx 取消。
func (w *InvestorWorker) Start(ctx context.Context, workers int) {
	if workers <= 0 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		go w.loop(ctx, i)
	}
}

func (w *InvestorWorker) loop(ctx context.Context, id int) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.drain(ctx, id)
		}
	}
}

func (w *InvestorWorker) drain(ctx context.Context, id int) {
	for {
		run, err := w.runs.ClaimNextQueued(ctx)
		if err != nil {
			// 队列空是常态，不是错误。
			if !errors.Is(err, investordomain.ErrAnalysisNotFound) {
				w.logger.Error("claim investor analysis", "worker", id, "error", err)
			}
			return
		}
		runID := run.ID().String()
		// 产物执行期间的所有仓储调用都必须以产物归属用户为作用域：
		// 产物本身可能已经被登记在别人的池子里（脏数据），但那不该让它读到别人的报告。
		runCtx := ddd.WithOwner(ctx, run.OwnerID())
		w.logger.Info("investor analysis started", "worker", id, "analysisId", runID)
		if err := w.run.Execute(runCtx, investorapp.RunAnalysisCommand{AnalysisID: runID}); err != nil {
			w.logger.Error("investor analysis failed", "worker", id, "analysisId", runID, "error", err)
			continue
		}
		w.logger.Info("investor analysis finished", "worker", id, "analysisId", runID)
	}
}
