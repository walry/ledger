package report

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/infrastructure/eventhub"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// FileLoader 是后台任务读取原始文件所需的最小能力。
type FileLoader interface {
	Load(ctx context.Context, path string) ([]byte, error)
}

// EnqueueJobUseCase 负责把报告处理任务写入任务表。
type EnqueueJobUseCase struct {
	jobs        reportdomain.JobRepository
	reports     reportdomain.Repository
	ids         idgen.Generator
	clk         clock.Clock
	maxAttempts int
	hub         *eventhub.Hub
}

// NewEnqueueJobUseCase 创建任务入队用例。hub 可为 nil（不推送事件）。
func NewEnqueueJobUseCase(
	jobs reportdomain.JobRepository,
	reports reportdomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
	maxAttempts int,
	hub *eventhub.Hub,
) *EnqueueJobUseCase {
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	return &EnqueueJobUseCase{jobs: jobs, reports: reports, ids: ids, clk: clk, maxAttempts: maxAttempts, hub: hub}
}

// EnqueueResult 是入队结果。
type EnqueueResult struct {
	JobID  string
	Status string
}

// Parse 入队解析/抽取任务。
func (uc *EnqueueJobUseCase) Parse(ctx context.Context, reportID string) (EnqueueResult, error) {
	return uc.enqueue(ctx, reportID, reportdomain.JobParse)
}

// Index 入队向量化任务。
func (uc *EnqueueJobUseCase) Index(ctx context.Context, reportID string) (EnqueueResult, error) {
	return uc.enqueue(ctx, reportID, reportdomain.JobIndex)
}

func (uc *EnqueueJobUseCase) enqueue(ctx context.Context, reportID string, kind reportdomain.JobKind) (EnqueueResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return EnqueueResult{}, err
	}
	if reportID == "" {
		return EnqueueResult{}, errors.New("report: report id is required")
	}
	if uc.reports != nil {
		if _, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(reportID)); err != nil {
			return EnqueueResult{}, fmt.Errorf("report: load report %s: %w", reportID, err)
		}
	}
	job, err := reportdomain.NewReportJob(
		reportdomain.JobId(uc.ids.New()),
		owner,
		reportdomain.NewReportId(reportID),
		kind,
		uc.maxAttempts,
		uc.clk.Now(),
	)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("report: create job: %w", err)
	}
	saved, err := uc.jobs.Enqueue(ctx, job)
	if err != nil {
		return EnqueueResult{}, fmt.Errorf("report: enqueue %s job: %w", kind, err)
	}
	// 通知前端：有新任务入队，列表/详情需要重新取数
	if uc.hub != nil {
		uc.hub.Publish(owner, eventhub.Event{
			Type:     eventhub.TypeJobQueued,
			ReportID: reportID,
			JobID:    saved.ID().String(),
			JobKind:  kind.String(),
			Status:   saved.Status().String(),
		})
	}
	return EnqueueResult{JobID: saved.ID().String(), Status: saved.Status().String()}, nil
}
