package report

import (
	"context"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// UploadReportCommand 是上传报告的输入。
type UploadReportCommand struct {
	Name        string
	Filename    string
	ContentType string
	Data        []byte
	StoragePath string
}

// UploadReportResult 是上传报告的输出。
type UploadReportResult struct {
	ReportID string
	JobID    string
}

// ParseReportCommand 是解析报告的输入。
type ParseReportCommand struct {
	ReportID    string
	Data        []byte
	Filename    string
	ContentType string
}

// ParseReportResult 是解析报告的输出。
type ParseReportResult struct {
	ReportID     string
	SectionCount int
}

// GetReportCommand 是查询单个报告的输入。
type GetReportCommand struct {
	ReportID string
}

// GetReportResult 是报告详情 DTO。
type GetReportResult struct {
	ReportID      string
	Name          string
	Status        string
	ContentType   string
	Filename      string
	StoragePath   string
	FailureReason string
	SectionCount  int
	Sections      []SectionDTO
	Statements    []StatementDTO
	Notes         []NoteDTO
	Jobs          []ReportJobDTO
}

// SectionDTO 是章节摘要 DTO。
type SectionDTO struct {
	ID      string
	Type    string
	Title   string
	Level   int
	Order   int
	Content string
}

// StatementDTO 是财务报表 DTO。
type StatementDTO struct {
	StatementID string
	Kind        string
	Scope       string
	Title       string
	Period      string
	Currency    string
	Unit        string
	Columns     []string
	Method      string
	Items       []StatementItemDTO
}

// StatementItemDTO 是财务报表行项目 DTO。
type StatementItemDTO struct {
	Label       string
	Section     string
	Level       int
	SortOrder   int
	CurrentText string
	PriorText   string
	Current     *float64
	Prior       *float64
	IsTotal     bool
}

// NoteDTO 是附注 DTO。
type NoteDTO struct {
	NoteID    string
	NoteNo    string
	NoteType  string
	Title     string
	Content   string
	SortOrder int
	Method    string
}

// ReportJobDTO 是报告处理任务 DTO。
type ReportJobDTO struct {
	JobID       string
	Kind        string
	Status      string
	Attempts    int
	MaxAttempts int
	LastError   string
	RunAfter    time.Time
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// ListReportsCommand 是分页查询报告的输入。
type ListReportsCommand struct {
	Status string
	Offset int
	Limit  int
}

// ListReportsResult 是报告列表 DTO。
type ListReportsResult struct {
	Reports []ReportSummaryDTO
	Total   int64
}

// ReportSummaryDTO 是报告列表项 DTO。
type ReportSummaryDTO struct {
	ReportID     string
	Name         string
	Status       string
	SectionCount int
}

// publishEvents 发布聚合累积的领域事件，bus 为空时安全跳过。
func publishEvents(ctx context.Context, bus ddd.EventBus, events []ddd.DomainEvent) error {
	if bus == nil || len(events) == 0 {
		return nil
	}
	return bus.Publish(ctx, events...)
}
