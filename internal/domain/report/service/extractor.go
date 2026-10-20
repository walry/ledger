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
}

// ExtractedItem 是抽取器产出的行项目。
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
	Method     string
}

// Extractor 是财务报告结构化抽取端口。
type Extractor interface {
	Extract(ctx context.Context, in ExtractionInput) (ExtractionResult, error)
}
