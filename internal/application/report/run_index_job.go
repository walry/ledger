package report

import (
	"context"
	"errors"
	"fmt"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ReportIndexer 是报告向量化能力的端口。
type ReportIndexer interface {
	IndexReport(ctx context.Context, reportID string) error
}

// RunIndexJobUseCase 执行报告向量化任务。
type RunIndexJobUseCase struct {
	reports reportdomain.Repository
	indexer ReportIndexer
}

// NewRunIndexJobUseCase 创建向量化任务用例。
func NewRunIndexJobUseCase(reports reportdomain.Repository, indexer ReportIndexer) *RunIndexJobUseCase {
	return &RunIndexJobUseCase{reports: reports, indexer: indexer}
}

// Execute 执行向量化任务。
func (uc *RunIndexJobUseCase) Execute(ctx context.Context, reportID string) error {
	if uc.indexer == nil {
		return errors.New("report: indexer is not configured")
	}
	r, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(reportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return fmt.Errorf("report: %s not found: %w", reportID, err)
		}
		return fmt.Errorf("report: load report: %w", err)
	}
	if r.Status() != reportdomain.StatusParsed {
		return fmt.Errorf("report: cannot index in status %s", r.Status())
	}
	return uc.indexer.IndexReport(ctx, reportID)
}
