package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

const (
	// parsedRawTextPreviewRunes 是 RawText 预览截断长度（按 rune 计，避免切坏中文）。
	parsedRawTextPreviewRunes = 2000
	// parsedContentPreviewRunes 是章节正文预览截断长度。
	parsedContentPreviewRunes = 500
	// parsedTableRowsPreview 是表格预览行数。
	parsedTableRowsPreview = 3
)

// ExtractorVariants 暴露 rule/llm 单实例，供调试接口对比；任一字段可为 nil。
type ExtractorVariants struct {
	Rule reportservice.Extractor
	LLM  reportservice.Extractor
}

// GetParsedReportUseCase 只读调试用例：返回 Parser 中间产物，并按需实时重跑抽取。
type GetParsedReportUseCase struct {
	repo      reportdomain.Repository
	extractor reportservice.Extractor
	variants  ExtractorVariants
	logger    *slog.Logger
}

// NewGetParsedReportUseCase 创建解析结果调试用例。
func NewGetParsedReportUseCase(
	repo reportdomain.Repository,
	extractor reportservice.Extractor,
	variants ExtractorVariants,
	logger *slog.Logger,
) *GetParsedReportUseCase {
	if logger == nil {
		logger = slog.Default()
	}
	return &GetParsedReportUseCase{repo: repo, extractor: extractor, variants: variants, logger: logger}
}

// GetParsedReportCommand 是查询输入。Extract 为 false 时跳过抽取重算。
type GetParsedReportCommand struct {
	ReportID  string
	Extract   bool
	Extractor string
}

// GetParsedReportResult 是解析中间产物 DTO。
type GetParsedReportResult struct {
	ReportID         string
	Name             string
	Status           string
	Source           ParsedSourceDTO
	RawTextLen       int
	RawTextPreview   string
	RawTextTruncated bool
	Sections         []ParsedSectionDTO
	// Extraction 为 nil 表示本次请求跳过了抽取（extract=false）。
	Extraction *ParsedExtractionDTO
}

// ParsedSourceDTO 是源文件信息。
type ParsedSourceDTO struct {
	Filename    string
	ContentType string
}

// ParsedSectionDTO 是章节中间结果。
type ParsedSectionDTO struct {
	ID             string
	Type           string
	Title          string
	Level          int
	Order          int
	ContentLen     int
	ContentPreview string
	TableCount     int
	Tables         []ParsedTableDTO
}

// ParsedTableDTO 是表格中间结果（仅预览前几行）。
type ParsedTableDTO struct {
	Index       int
	Caption     string
	Headers     []string
	RowCount    int
	RowsPreview [][]string
}

// ParsedExtractionDTO 是 Extractor 中间结果。
type ParsedExtractionDTO struct {
	Method     string
	Extractor  string
	Error      string
	Company    ParsedCompanyDTO
	Statements []ParsedStatementSummaryDTO
	NoteCount  int
}

// ParsedCompanyDTO 是识别到的公司信息。
type ParsedCompanyDTO struct {
	StockCode   string
	CompanyName string
	Period      string
	Currency    string
}

// ParsedStatementSummaryDTO 是抽取出的单张报表概要。
type ParsedStatementSummaryDTO struct {
	Kind      string
	Scope     string
	Title     string
	Period    string
	Currency  string
	Unit      string
	Columns   []string
	ItemCount int
}

// Execute 执行查询。
func (uc *GetParsedReportUseCase) Execute(ctx context.Context, cmd GetParsedReportCommand) (GetParsedReportResult, error) {
	r, err := uc.repo.FindByID(ctx, reportdomain.NewReportId(cmd.ReportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return GetParsedReportResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, err)
		}
		return GetParsedReportResult{}, fmt.Errorf("report: load report: %w", err)
	}

	rawPreview, rawTruncated := truncatePreview(r.RawText(), parsedRawTextPreviewRunes)
	sections := make([]ParsedSectionDTO, 0, len(r.Sections()))
	tableCount := 0
	for _, s := range r.Sections() {
		if s == nil {
			continue
		}
		tables := s.Tables()
		tableCount += len(tables)
		contentPreview, _ := truncatePreview(s.Content(), parsedContentPreviewRunes)
		dto := ParsedSectionDTO{
			ID:             s.ID().String(),
			Type:           string(s.Type()),
			Title:          s.Title(),
			Level:          s.Level(),
			Order:          s.Order(),
			ContentLen:     len([]rune(s.Content())),
			ContentPreview: contentPreview,
			TableCount:     len(tables),
			Tables:         make([]ParsedTableDTO, 0, len(tables)),
		}
		for i, t := range tables {
			rows := t.Rows()
			previewRows := rows
			if len(previewRows) > parsedTableRowsPreview {
				previewRows = previewRows[:parsedTableRowsPreview]
			}
			dto.Tables = append(dto.Tables, ParsedTableDTO{
				Index:       i,
				Caption:     t.Caption(),
				Headers:     t.Headers(),
				RowCount:    len(rows),
				RowsPreview: previewRows,
			})
		}
		sections = append(sections, dto)
	}

	result := GetParsedReportResult{
		ReportID:         r.ID().String(),
		Name:             r.Name(),
		Status:           r.Status().String(),
		Source:           ParsedSourceDTO{Filename: r.Source().Filename, ContentType: r.Source().ContentType},
		RawTextLen:       len([]rune(r.RawText())),
		RawTextPreview:   rawPreview,
		RawTextTruncated: rawTruncated,
		Sections:         sections,
	}
	if !cmd.Extract {
		return result, nil
	}

	extractor, name, err := uc.selectExtractor(cmd.Extractor)
	if err != nil {
		return GetParsedReportResult{}, err
	}
	extraction := &ParsedExtractionDTO{Extractor: name}
	// 调试接口显式不接进度：它不落轨迹，也不该替用户写一份日志。
	extracted, extractErr := extractor.Extract(ctx, reportservice.ExtractionInput{
		RawText:     r.RawText(),
		Sections:    r.Sections(),
		Filename:    r.Source().Filename,
		ContentType: r.Source().ContentType,
	})
	if extractErr != nil {
		uc.logger.Warn("debug extract failed",
			"reportId", r.ID().String(),
			"extractor", name,
			"error", extractErr,
		)
		extraction.Error = extractErr.Error()
		result.Extraction = extraction
		return result, nil
	}
	extraction.Method = extracted.Method
	extraction.Company = ParsedCompanyDTO{
		StockCode:   extracted.Company.StockCode,
		CompanyName: extracted.Company.CompanyName,
		Period:      extracted.Company.Period,
		Currency:    extracted.Company.Currency,
	}
	extraction.NoteCount = len(extracted.Notes)
	extraction.Statements = make([]ParsedStatementSummaryDTO, 0, len(extracted.Statements))
	for _, s := range extracted.Statements {
		extraction.Statements = append(extraction.Statements, statementSummaryDTO(s))
	}
	result.Extraction = extraction
	uc.logger.Info("debug extract done",
		"reportId", r.ID().String(),
		"extractor", name,
		"method", extracted.Method,
		"statements", len(extracted.Statements),
		"notes", len(extracted.Notes),
		"sectionCount", len(sections),
		"tableCount", tableCount,
	)
	return result, nil
}

// RawText 返回完整 RawText（不截断），供 GET /reports/:id/raw 使用。
func (uc *GetParsedReportUseCase) RawText(ctx context.Context, reportID string) (string, string, error) {
	r, err := uc.repo.FindByID(ctx, reportdomain.NewReportId(reportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return "", "", fmt.Errorf("report: %s not found: %w", reportID, err)
		}
		return "", "", fmt.Errorf("report: load report: %w", err)
	}
	return r.RawText(), r.Source().Filename, nil
}

func (uc *GetParsedReportUseCase) selectExtractor(name string) (reportservice.Extractor, string, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "":
		if uc.extractor == nil {
			return nil, "", errors.New("report: extractor is not configured")
		}
		return uc.extractor, "default", nil
	case "rule":
		if uc.variants.Rule == nil {
			return nil, "", errors.New("report: rule extractor is not configured")
		}
		return uc.variants.Rule, "rule", nil
	case "llm":
		if uc.variants.LLM == nil {
			return nil, "", errors.New("report: llm extractor is not configured")
		}
		return uc.variants.LLM, "llm", nil
	default:
		return nil, "", fmt.Errorf("report: unknown extractor %q (want rule or llm)", name)
	}
}

func statementSummaryDTO(s reportservice.ExtractedStatement) ParsedStatementSummaryDTO {
	return ParsedStatementSummaryDTO{
		Kind:      s.Kind.String(),
		Scope:     s.Scope.String(),
		Title:     s.Title,
		Period:    s.Period,
		Currency:  s.Currency,
		Unit:      s.Unit,
		Columns:   s.Columns,
		ItemCount: len(s.Items),
	}
}

// truncatePreview 按 rune 截断，返回预览文本与是否被截断。
func truncatePreview(s string, limit int) (string, bool) {
	runes := []rune(s)
	if len(runes) <= limit {
		return s, false
	}
	return string(runes[:limit]), true
}
