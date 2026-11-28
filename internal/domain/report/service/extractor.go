package service

import (
	"context"

	"github.com/walry/ledger/internal/domain/report"
)

// ExtractionInput 是报表抽取输入。
type ExtractionInput struct {
	RawText     string
	Sections    []*report.Section
	Filename    string
	ContentType string
	// Progress 上报抽取决策（识别到哪张报表、为何转 LLM、模型调用耗时），可为 nil。
	Progress ProgressReporter
}

// ExtractedItem 是抽取器产出的行项目。
//
// Source* 四个字段记录这一行是从源文件的哪里读出来的：人工核对详情页上的
// 一个数字时，「第几页、哪张表、第几行、原文长什么样」是唯一能自证的证据。
// 纯文本兜底抽取没有表格，只填 SourceText；LLM 抽取没有版面信息，整组留零值。
type ExtractedItem struct {
	Label       string
	Section     string
	Level       int
	SortOrder   int
	Current     *float64
	Prior       *float64
	CurrentText string
	PriorText   string
	IsTotal     bool

	// SourcePage 是源文件页码（PDF 从 1 起，Excel/Word/文本为 0）。
	SourcePage int
	// SourceTable 是源表格名称（PDF 报表标题 / Excel sheet 名 / Word 表标题）。
	SourceTable string
	// SourceRow 是该行在源表格数据行里的序号（从 1 起）。
	SourceRow int
	// SourceText 是原始行文本，单元格用「 | 」拼接。
	SourceText string
}

// ExtractedStatement 是抽取器产出的财务报表。
type ExtractedStatement struct {
	Kind     report.StatementKind
	Scope    report.StatementScope
	Title    string
	Period   string
	Currency string
	Unit     string
	Columns  []string
	Items    []ExtractedItem
}

// ExtractedNote 是抽取器产出的附注。
type ExtractedNote struct {
	NoteNo    string
	NoteType  string
	Title     string
	Content   string
	SortOrder int
}

// ExtractionResult 是一次抽取的完整结果。
type ExtractionResult struct {
	Statements []ExtractedStatement
	Notes      []ExtractedNote
	// Company 是从报告封面/抬头识别到的公司信息，可为空。
	Company report.CompanyInfo
	Method  string
}

// Extractor 是财务报告结构化抽取端口。
type Extractor interface {
	Extract(ctx context.Context, in ExtractionInput) (ExtractionResult, error)
}
