package job

import (
	"context"
	"errors"
	"log/slog"
	"time"

	reportapp "github.com/walry/ledger/internal/application/report"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ReportWorker 轮询 report_jobs 并执行解析/抽取与向量化任务。
type ReportWorker struct {
	parse    *reportapp.RunParseJobUseCase
	index    *reportapp.RunIndexJobUseCase
	jobs     reportdomain.JobRepository
	logger   *slog.Logger
	interval time.Duration
	lease    time.Duration
}

// NewReportWorker 创建报告任务 worker。
func NewReportWorker(
	parse *reportapp.RunParseJobUseCase,
	index *reportapp.RunIndexJobUseCase,
	jobs reportdomain.JobRepository,
	logger *slog.Logger,
	lease time.Duration,
) *ReportWorker {
	if logger == nil {
		logger = slog.Default()
	}
	if lease <= 0 {
		lease = 30 * time.Minute
	}
	return &ReportWorker{
		parse: parse, index: index, jobs: jobs, logger: logger,
		interval: 2 * time.Second, lease: lease,
	}
}

// Start 启动 workers 个并发工作者，直到 ctx 取消。
func (w *ReportWorker) Start(ctx context.Context, workers int) {
	if workers <= 0 {
		workers = 1
	}
	for i := 0; i < workers; i++ {
		go w.loop(ctx, i)
	}
}

func (w *ReportWorker) loop(ctx context.Context, id int) {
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

func (w *ReportWorker) drain(ctx context.Context, id int) {
	now := time.Now()
	if err := w.jobs.RequeueExpired(ctx, now.Add(-w.lease), now); err != nil {
		w.logger.Error("requeue expired report jobs", "worker", id, "error", err)
	}
	for {
		job, err := w.jobs.ClaimNext(ctx, time.Now())
		if err != nil {
			if !errors.Is(err, reportdomain.ErrJobNotFound) {
				w.logger.Error("claim report job", "worker", id, "error", err)
			}
			return
		}
		w.run(ctx, id, job)
	}
}

func (w *ReportWorker) run(ctx context.Context, workerID int, job *reportdomain.ReportJob) {
	reportID := job.ReportID().String()
	taskCtx := ddd.WithOwner(ctx, job.OwnerID())
	w.logger.Info("report job started", "worker", workerID, "jobId", job.ID().String(), "kind", job.Kind().String(), "reportId", reportID)

	var err error
	switch job.Kind() {
	case reportdomain.JobParse:
		err = w.parse.Execute(taskCtx, reportID)
	case reportdomain.JobIndex:
		err = w.index.Execute(taskCtx, reportID)
	default:
		err = errors.New("report: unknown job kind")
	}
	now := time.Now()
	if err == nil {
		if markErr := w.jobs.MarkSucceeded(taskCtx, job.ID(), now); markErr != nil {
			w.logger.Error("mark report job succeeded", "jobId", job.ID().String(), "error", markErr)
		}
		w.logger.Info("report job finished", "worker", workerID, "jobId", job.ID().String(), "kind", job.Kind().String())
		return
	}

	if job.CanRetry() {
		retryAt := now.Add(retryBackoff(job.Attempts()))
		if markErr := w.jobs.MarkRetry(taskCtx, job.ID(), err.Error(), retryAt, now); markErr != nil {
			w.logger.Error("mark report job retry", "jobId", job.ID().String(), "error", markErr)
		}
		w.logger.Error("report job failed; scheduled retry", "worker", workerID, "jobId", job.ID().String(), "retryAt", retryAt, "error", err)
		return
	}
	if markErr := w.jobs.MarkFailed(taskCtx, job.ID(), err.Error(), now); markErr != nil {
		w.logger.Error("mark report job failed", "jobId", job.ID().String(), "error", markErr)
	}
	w.logger.Error("report job failed permanently", "worker", workerID, "jobId", job.ID().String(), "error", err)
}

func retryBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	delay := 30 * time.Second
	for i := 1; i < attempts; i++ {
		delay *= 2
		if delay >= 30*time.Minute {
			return 30 * time.Minute
		}
	}
	return delay
}
