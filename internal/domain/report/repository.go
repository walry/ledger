package report

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound 表示报告不存在。
var ErrNotFound = errors.New("report: not found")

// ErrJobNotFound 表示没有可领取的任务。
var ErrJobNotFound = errors.New("report: job not found")

// ListQuery 描述报告列表查询。
type ListQuery struct {
	Status Status
	Offset int
	Limit  int
}

// Repository 是报告聚合的仓储接口（实现在基础设施层）。
type Repository interface {
	Save(ctx context.Context, r *Report) error
	FindByID(ctx context.Context, id ReportId) (*Report, error)
	List(ctx context.Context, q ListQuery) ([]*Report, int64, error)
	Delete(ctx context.Context, id ReportId) error
}

// StatementRepository 是财务报表与附注的仓储接口。
type StatementRepository interface {
	// Replace 在同一个事务中替换某报告的全部报表与附注。
	Replace(ctx context.Context, reportID ReportId, statements []*Statement, notes []*Note) error
	ListByReport(ctx context.Context, reportID ReportId) ([]*Statement, error)
	ListNotes(ctx context.Context, reportID ReportId) ([]*Note, error)
}

// JobRepository 是报告处理任务的仓储接口。
type JobRepository interface {
	// Enqueue 插入任务；已存在且未在运行时重置为排队状态。
	Enqueue(ctx context.Context, job *ReportJob) (*ReportJob, error)
	// ClaimNext 原子领取最早可执行的排队任务。
	ClaimNext(ctx context.Context, now time.Time) (*ReportJob, error)
	MarkSucceeded(ctx context.Context, id JobId, now time.Time) error
	MarkRetry(ctx context.Context, id JobId, reason string, retryAt, now time.Time) error
	MarkFailed(ctx context.Context, id JobId, reason string, now time.Time) error
	// RequeueExpired 回收超过租约仍处于 running 的任务。
	RequeueExpired(ctx context.Context, before, now time.Time) error
	ListByReport(ctx context.Context, reportID ReportId) ([]*ReportJob, error)
}
