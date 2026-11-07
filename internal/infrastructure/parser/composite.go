package parser

import (
	"context"
	"log/slog"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

var (
	_ reportservice.Parser = (*PDFParser)(nil)
	_ reportservice.Parser = (*ExcelParser)(nil)
	_ reportservice.Parser = (*WordParser)(nil)
	_ reportservice.Parser = (*TextParser)(nil)
	_ reportservice.Parser = (*CompositeParser)(nil)
)

// CompositeParser 按注册顺序委派给第一个 Supports 命中的解析器。
type CompositeParser struct {
	parsers []reportservice.Parser
	logger  *slog.Logger
}

// NewCompositeParser 创建组合解析器。
func NewCompositeParser(parsers ...reportservice.Parser) *CompositeParser {
	return &CompositeParser{parsers: parsers, logger: slog.Default()}
}

// NewCompositeParserWithLogger 创建带指定 logger 的组合解析器。
func NewCompositeParserWithLogger(logger *slog.Logger, parsers ...reportservice.Parser) *CompositeParser {
	if logger == nil {
		logger = slog.Default()
	}
	return &CompositeParser{parsers: parsers, logger: logger}
}

// NewDefaultParser 装配 PDF、Excel、Word、Text 四个解析器。
func NewDefaultParser() *CompositeParser {
	return NewCompositeParser(
		NewPDFParser(),
		NewExcelParser(),
		NewWordParser(),
		NewTextParser(),
	)
}

// NewDefaultParserWithLogger 装配带 logger 的默认解析器。
func NewDefaultParserWithLogger(logger *slog.Logger) *CompositeParser {
	if logger == nil {
		logger = slog.Default()
	}
	return NewCompositeParserWithLogger(logger,
		NewPDFParser(),
		NewExcelParser(),
		NewWordParser(),
		NewTextParser(),
	)
}

// Supports 判断是否有任一子解析器支持。
func (c *CompositeParser) Supports(contentType, filename string) bool {
	for _, p := range c.parsers {
		if p.Supports(contentType, filename) {
			return true
		}
	}
	return false
}

// parserName 返回解析器的可读名称，用于日志。
func parserName(p reportservice.Parser) string {
	switch p.(type) {
	case *PDFParser:
		return "pdf"
	case *ExcelParser:
		return "excel"
	case *WordParser:
		return "word"
	case *TextParser:
		return "text"
	default:
		return "unknown"
	}
}

// Parse 委派给第一个支持的解析器；若无则返回 ErrUnsupportedFormat。
func (c *CompositeParser) Parse(ctx context.Context, in reportservice.ParseInput) (report.ParsedDocument, error) {
	for _, p := range c.parsers {
		if p.Supports(in.ContentType, in.Filename) {
			c.logger.Info("parser selected",
				"parser", parserName(p),
				"contentType", in.ContentType,
				"filename", in.Filename,
			)
			in.Progress.Info(report.TraceStageParse, "选择解析器 · "+parserName(p),
				reportservice.Field("parser", parserName(p)),
				reportservice.Field("reason", selectReason(p, in.ContentType, in.Filename)),
				reportservice.Field("contentType", in.ContentType),
				reportservice.Field("filename", in.Filename))
			return p.Parse(ctx, in)
		}
	}
	c.logger.Warn("no parser supports this input",
		"contentType", in.ContentType,
		"filename", in.Filename,
	)
	in.Progress.Report(reportservice.Progress{
		Stage:   report.TraceStageParse,
		Level:   report.TraceError,
		Message: "没有解析器支持该文件格式",
		Fields: []report.TraceField{
			reportservice.Field("contentType", in.ContentType),
			reportservice.Field("filename", in.Filename),
		},
	})
	return report.ParsedDocument{}, reportservice.ErrUnsupportedFormat
}

// selectReason 说明这次命中靠的是 content-type 还是文件后缀。
//
// 用「只给一半输入」反查而不复制一份格式表：复制的那份迟早和 Supports 漂移，
// 而漂移的后果是「日志说按后缀选的，实际按 content-type 选的」这种最难查的错。
func selectReason(p reportservice.Parser, contentType, filename string) string {
	if p.Supports(contentType, "") {
		return "content-type"
	}
	if p.Supports("", filename) {
		return "suffix"
	}
	return "unknown"
}
