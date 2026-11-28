package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ReportIndexRemover 删除报告对应的知识库文档与向量切片。
type ReportIndexRemover interface {
	RemoveReportIndex(ctx context.Context, reportID string) error
}

// FileRemover 删除报告的原始文件。
type FileRemover interface {
	Delete(ctx context.Context, path string) error
}

// DeleteReportUseCase 删除报告及其全部关联数据。
//
// 「删除一个文档 = 清除所有与之关联的项」：向量与知识库文档先清理，随后仓储在一次
// 事务内删除三表、科目行、附注、人工校对结果、章节、处理任务与报告行本身，
// 最后清理原始文件。任一步失败都会中止并保留数据，可安全重试。
type DeleteReportUseCase struct {
	reports reportdomain.Repository
	index   ReportIndexRemover
	files   FileRemover
	logger  *slog.Logger
}

// NewDeleteReportUseCase 创建删除报告用例。
func NewDeleteReportUseCase(
	reports reportdomain.Repository,
	index ReportIndexRemover,
	files FileRemover,
	logger *slog.Logger,
) *DeleteReportUseCase {
	if logger == nil {
		logger = slog.Default()
	}
	return &DeleteReportUseCase{reports: reports, index: index, files: files, logger: logger}
}

// DeleteReportCommand 是删除报告的入参。
type DeleteReportCommand struct {
	ReportID string
}

// Execute 删除报告。
func (uc *DeleteReportUseCase) Execute(ctx context.Context, cmd DeleteReportCommand) error {
	if cmd.ReportID == "" {
		return errors.New("report: report id is required")
	}
	id := reportdomain.NewReportId(cmd.ReportID)
	r, err := uc.reports.FindByID(ctx, id)
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		return fmt.Errorf("report: load report: %w", err)
	}
	storagePath := r.Source().StoragePath

	// 先清理向量与知识库文档：失败时中止删除，避免报告没了但向量还在。
	if uc.index != nil {
		if err := uc.index.RemoveReportIndex(ctx, cmd.ReportID); err != nil {
			return fmt.Errorf("report: remove index: %w", err)
		}
	}
	// 报告行与全部抽取内容在仓储的同一个事务里删除：要么全删，要么全留。
	if err := uc.reports.Delete(ctx, id); err != nil {
		return fmt.Errorf("report: delete report: %w", err)
	}

	// 报告记录已删除，文件清理失败只记录日志，不让接口返回失败造成误解。
	if uc.files != nil && storagePath != "" {
		if err := uc.files.Delete(ctx, storagePath); err != nil {
			uc.logger.Warn("delete report source file failed",
				"reportId", cmd.ReportID, "path", storagePath, "error", err)
		}
	}
	return nil
}
