package report

import (
	"context"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// UploadReportCommand 是上传报告的输入。
type UploadReportCommand struct {
	Name        string
	Filename    string
	ContentType string
	Data        []byte
	StoragePath string
	// 公司信息：用户可选填写，未填写的字段解析后从报告中提取补齐。
	StockCode    string
	CompanyName  string
	ReportPeriod string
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
	// RunID 是这次处理尝试的标识，由调用方（解析任务/重跑抽取）给定；
	// 为空时由本用例自己生成——手动触发解析没有外面的 run，但它同样是一次尝试。
	RunID reportdomain.RunId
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
	// 公司信息
	StockCode     string
	CompanyName   string
	ReportPeriod  string
	Currency      string
	CompanySource string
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
	// Periods 是按列序排列的期间绑定，前端据此动态生成金额列。
	// Columns 是它的兼容投影（期间标签 + 未能归约的列头原文）。
	Periods []PeriodDTO
	Method  string
	Items   []StatementItemDTO
}

// PeriodDTO 是一列金额所属的会计期间。
type PeriodDTO struct {
	// Ordinal 是列序：0 为本期，1 为对比期。
	Ordinal int
	Label   string
	Start   string
	End     string
	// Duration 是期间类型：instant / q / ytd / fy。
	Duration string
}

// StatementCellDTO 是一个行项目在一列上的取值。
//
// 详情页按 Cells 逐列渲染，长度与所属报表的 Periods 一致：
// 季报的「本季度 / 年初至今 / 上年同期」三列因此都能画出来，
// 而不是只有前两列有位置。
type StatementCellDTO struct {
	// Ordinal 是列序，与 PeriodDTO.Ordinal 一一对应。
	Ordinal int
	// Machine 是解析产出的原始值，Manual 是人工校对值，均为披露单位。
	Machine *float64
	Manual  *float64
	// Value 是最终展示值：有人工值取人工值。
	Value *float64
	// Text 是最终展示原文，用于区分「-」与空白。
	Text string
	// TextManual 是人工录入的原文。
	TextManual string
	// Confirmed 表示这一列是否被人工校对过。
	Confirmed bool
}

// StatementItemDTO 是财务报表行项目 DTO。
//
// 取值只有 Cells 一个来源，按列序排列，长度与所属报表的 Periods 一致。
// 曾经并存的 Current* / Prior* 两列投影已经删除：它只是 Cells[0] / Cells[1]
// 的副本，却让「一行有多少列」出现了两种答案，季报的第三列在那套字段里无处安放。
type StatementItemDTO struct {
	StatementID string
	Label       string
	Section     string
	Level       int
	SortOrder   int
	Cells       []StatementCellDTO
	Confirmed   bool
	ModifiedBy  string
	ModifiedAt  *time.Time
	IsTotal     bool
	// Source 是这一行的原始出处，nil 表示来源未知（LLM 抽取、旧数据）。
	Source *RowSourceDTO
}

// RowSourceDTO 说明一行原文是从源文件的哪里读出来的。
//
// 详情页把「第 3 页 · 合并资产负债表 · 第 5 行」和原始行文本一起显示，
// 校对的人不必再凭科目名去 PDF 里翻找，也能一眼看出列有没有错位。
type RowSourceDTO struct {
	// Page 是源文件页码（PDF 从 1 起），0 表示该格式没有页码。
	Page int
	// Table 是源表格名称（PDF 报表标题 / Excel sheet 名 / Word 表标题）。
	Table string
	// Row 是该行在源表格数据行里的序号，从 1 起；0 表示未知。
	Row int
	// Text 是原始行文本，单元格用「 | 」拼接。
	Text string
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
	// Keyword 对企业信息做模糊匹配：报告名称、公司名称、股票代码。
	Keyword string
	Offset  int
	Limit   int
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
	StockCode    string
	CompanyName  string
	ReportPeriod string
}

// publishEvents 发布聚合累积的领域事件，bus 为空时安全跳过。
func publishEvents(ctx context.Context, bus ddd.EventBus, events []ddd.DomainEvent) error {
	if bus == nil || len(events) == 0 {
		return nil
	}
	return bus.Publish(ctx, events...)
}
