package report

import (
	"context"
	"errors"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// UploadReportUseCase 上传报告：创建聚合（记录 ReportUploaded）、保存并发布事件。
type UploadReportUseCase struct {
	repo    reportdomain.Repository
	factory *reportdomain.Factory
	bus     ddd.EventBus
	enqueue *EnqueueJobUseCase
}

// NewUploadReportUseCase 创建上传报告用例。
func NewUploadReportUseCase(repo reportdomain.Repository, factory *reportdomain.Factory, bus ddd.EventBus, enqueue *EnqueueJobUseCase) *UploadReportUseCase {
	return &UploadReportUseCase{repo: repo, factory: factory, bus: bus, enqueue: enqueue}
}

// Execute 执行上传。
//
// 同一用户上传内容完全相同的文档时不会产生第二份报告：返回已有报告的 id
// 并同时给出 reportdomain.ErrDuplicateReport，调用方据此提示「已经传过了」。
// 返回值在错误非 nil 时通常为空，唯独这一种情况会带回 reportId——它不是失败，
// 只是这次上传不需要再做一遍。文件本身由调用方负责清理（见 HTTP 层）。
func (uc *UploadReportUseCase) Execute(ctx context.Context, cmd UploadReportCommand) (UploadReportResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return UploadReportResult{}, err
	}
	checksum := reportdomain.Checksum(cmd.Data)
	if checksum != "" {
		existing, err := uc.repo.FindByChecksum(ctx, checksum)
		if err == nil {
			return UploadReportResult{ReportID: existing.ID().String()}, reportdomain.ErrDuplicateReport
		}
		if !errors.Is(err, reportdomain.ErrNotFound) {
			return UploadReportResult{}, fmt.Errorf("report: lookup checksum: %w", err)
		}
	}
	source := reportdomain.Source{
		Filename:    cmd.Filename,
		ContentType: cmd.ContentType,
		Size:        int64(len(cmd.Data)),
		StoragePath: cmd.StoragePath,
		Checksum:    checksum,
	}
	company := reportdomain.CompanyInfo{
		StockCode:   cmd.StockCode,
		CompanyName: cmd.CompanyName,
		Period:      cmd.ReportPeriod,
	}
	r, err := uc.factory.Create(owner, cmd.Name, source, company)
	if err != nil {
		return UploadReportResult{}, fmt.Errorf("report: create report: %w", err)
	}
	if err := uc.repo.Save(ctx, r); err != nil {
		// 并发上传同一份文件：两次查询都落空，靠 (user_id, checksum) 唯一索引兜底。
		// 唯一索引拒绝时报告已经存在，把它的 id 找回来，让用户看到的是「已存在」
		// 而不是一个数据库错误。
		if errors.Is(err, reportdomain.ErrDuplicateReport) {
			if existing, findErr := uc.repo.FindByChecksum(ctx, checksum); findErr == nil {
				return UploadReportResult{ReportID: existing.ID().String()}, reportdomain.ErrDuplicateReport
			}
		}
		return UploadReportResult{}, fmt.Errorf("report: save report: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, r.PullEvents()); err != nil {
		return UploadReportResult{}, fmt.Errorf("report: publish events: %w", err)
	}
	if uc.enqueue != nil {
		job, err := uc.enqueue.Parse(ctx, r.ID().String())
		if err != nil {
			return UploadReportResult{}, fmt.Errorf("report: enqueue parse job: %w", err)
		}
		return UploadReportResult{ReportID: r.ID().String(), JobID: job.JobID}, nil
	}
	return UploadReportResult{ReportID: r.ID().String()}, nil
}
