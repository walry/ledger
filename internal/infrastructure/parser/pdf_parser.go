// Package parser 提供 report 领域 Parser 端口的基础设施实现。
//
// 本包只依赖标准库以及 PDF/Excel 解析库，不感知应用层与运行时。
package parser

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/ledongthuc/pdf"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// PDFParser 实现 reportservice.Parser，基于 github.com/ledongthuc/pdf。
type PDFParser struct{}

// NewPDFParser 创建 PDF 解析器。
func NewPDFParser() *PDFParser { return &PDFParser{} }

var (
	reChapter   = regexp.MustCompile(`^第[一二三四五六七八九十百千零0-9]+章`)
	reSection   = regexp.MustCompile(`^第[一二三四五六七八九十百千零0-9]+节`)
	reCnNum     = regexp.MustCompile(`^[一二三四五六七八九十]+、`)
	reCnParen   = regexp.MustCompile(`^（[一二三四五六七八九十]+）`)
	reCnParenAs = regexp.MustCompile(`^\([一二三四五六七八九十]+\)`)
)

// Supports 判断是否支持该格式：content-type 为 application/pdf 或文件名为 .pdf。
func (p *PDFParser) Supports(contentType, filename string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if ct == "application/pdf" {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(filename)), ".pdf")
}

// Parse 提取 PDF 全文并按财务报告标题切分为章节。
func (p *PDFParser) Parse(ctx context.Context, in reportservice.ParseInput) (report.ParsedDocument, error) {
	if err := ctx.Err(); err != nil {
		return report.ParsedDocument{}, err
	}
	progress := in.Progress
	r, err := pdf.NewReader(bytes.NewReader(in.Data), int64(len(in.Data)))
	if err != nil {
		progress.Fail(report.TraceStageParse, "PDF 文件无法打开", err, reportservice.Field("filename", in.Filename))
		return report.ParsedDocument{}, err
	}
	pages, text, err := extractPDFPages(ctx, r, progress)
	if err != nil {
		return report.ParsedDocument{}, err
	}
	sections := buildSections(pages)
	withTables := 0
	for _, s := range sections {
		if len(s.Tables) > 0 {
			withTables++
		}
	}
	// 页级进度只说「翻到哪一页」，这条总结说「翻完得到什么」：
	// 页数正常但章节/表格为 0，问题就在切分而不是读取。
	progress.Info(report.TraceStageParse, "PDF 切分完成",
		reportservice.Field("pages", len(pages)),
		reportservice.Field("sections", len(sections)),
		reportservice.Field("withTables", withTables),
		reportservice.Field("rawTextLen", len([]rune(text))))
	return report.ParsedDocument{
		RawText:  text,
		Sections: sections,
	}, nil
}

// pdfPage 是一页的纯文本与提取到的表格。
//
// number 是页码（从 1 起）：空页会被跳过，因此不能拿切片下标当页码。
type pdfPage struct {
	number int
	text   string
	tables []report.Table
}

// extractPDFPages 逐页提取文本与表格，并按页序拼接全文。
//
// 逐页处理是为了让表格能挂在同一页的标题章节下；全文拼接方式与原实现一致，
// 因此 RawText 内容不变。
func extractPDFPages(ctx context.Context, r *pdf.Reader, progress reportservice.ProgressReporter) ([]pdfPage, string, error) {
	fonts := make(map[string]*pdf.Font)
	total := r.NumPage()
	pages := make([]pdfPage, 0, total)
	var b strings.Builder
	var layout *pdfTableLayout
	tablesFound := 0
	// 每 step 页上报一次：单页 GetPlainText 可能就要 1s+，
	// 逐页上报会被 2s 节流压成全丢，进度反而看不出在动。
	step := total / 10
	if step < 10 {
		step = 10
	}
	for i := 1; i <= total; i++ {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		// 复用字体缓存，避免逐页重复解析 charmap。
		for _, name := range p.Fonts() {
			if _, ok := fonts[name]; !ok {
				f := p.Font(name)
				fonts[name] = &f
			}
		}
		text, err := p.GetPlainText(fonts)
		if err != nil {
			continue
		}
		b.WriteString(text)
		tables, next := extractPageTables(p.Content(), i, layout)
		layout = next
		tablesFound += len(tables)
		pages = append(pages, pdfPage{number: i, text: text, tables: tables})
		if i%step == 0 || i == total {
			progress.Report(reportservice.Progress{
				Stage:   report.TraceStageParse,
				Level:   report.TraceInfo,
				Message: fmt.Sprintf("读取 PDF 第 %d/%d 页", i, total),
				// 同一阶段只留一个节流键：进度是「覆盖式」的，
				// 后一条比前一条更新，没必要保留中间每一条。
				Key: "pdf/pages",
				Fields: []report.TraceField{
					reportservice.Field("pagesDone", i),
					reportservice.Field("pagesTotal", total),
					reportservice.Field("tablesFound", tablesFound),
				},
			})
		}
	}
	return pages, b.String(), nil
}

// buildSections 按页切分章节，并把该页提取到的表格挂到对应的报表标题章节上。
//
// 表格章节按报表标题合并：同一张报表跨页时（标题相同）追加到同一章节，
// 这样抽取器能按章节一次性拿到整张报表。
func buildSections(pages []pdfPage) []report.ParsedSection {
	sections := make([]report.ParsedSection, 0, len(pages)*4)
	for _, page := range pages {
		sections = append(sections, splitSections(page.text)...)
		for _, table := range page.tables {
			sections = attachTable(sections, table, page.text)
		}
	}
	return sections
}

// attachTable 把表格挂到对应的报表章节，返回可能已扩容的章节列表。
//
// pageText 是该表格所在页的文本，作为新建章节的上下文：报表期间、金额单位都
// 只出现在页面文字里（如「2024 年 12 月 31 日」「单位：元」）。
func attachTable(sections []report.ParsedSection, table report.Table, pageText string) []report.ParsedSection {
	caption := strings.TrimSpace(table.Caption())
	if caption == "" {
		// 识别不出报表名的表格单独成节，避免混进三大报表。
		if n := len(sections); n > 0 && sections[n-1].Type == report.SectionTable && sections[n-1].Title == "" {
			sections[n-1].Tables = append(sections[n-1].Tables, table)
			return sections
		}
		return append(sections, report.ParsedSection{
			Type:   report.SectionTable,
			Tables: []report.Table{table},
		})
	}
	key := normalizeTitle(caption)
	for i := len(sections) - 1; i >= 0; i-- {
		if sections[i].Type != report.SectionTable {
			continue
		}
		if normalizeTitle(sections[i].Title) == key {
			sections[i].Tables = append(sections[i].Tables, table)
			return sections
		}
	}
	context := ""
	if rePDFStatementTitle.MatchString(caption) {
		// 只有三大报表需要页面文字（识别报告期间与金额单位）；附注表格数量多，
		// 重复挂页面文本会显著放大附注体量。
		context = pageText
	}
	return append(sections, report.ParsedSection{
		Type:    report.SectionTable,
		Title:   caption,
		Content: context,
		Tables:  []report.Table{table},
	})
}

// normalizeTitle 去掉空白与编号，便于标题匹配。
func normalizeTitle(s string) string {
	return strings.Join(strings.Fields(rePDFTitlePrefix.ReplaceAllString(strings.TrimSpace(s), "")), "")
}

// splitSections 依据标题模式将纯文本切分为章节。
func splitSections(text string) []report.ParsedSection {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")

	sections := make([]report.ParsedSection, 0)
	var para []string
	flushPara := func() {
		content := strings.TrimSpace(strings.Join(para, "\n"))
		para = para[:0]
		if content == "" {
			return
		}
		sections = append(sections, report.ParsedSection{
			Type:    report.SectionParagraph,
			Content: content,
		})
	}

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			flushPara()
			continue
		}
		if typ, level, ok := headingKind(line); ok {
			flushPara()
			sections = append(sections, report.ParsedSection{
				Type:  typ,
				Title: line,
				Level: level,
			})
			continue
		}
		para = append(para, line)
	}
	flushPara()
	return sections
}

// headingKind 识别一行是否为标题，并返回其类型与层级。
func headingKind(line string) (report.SectionType, int, bool) {
	switch {
	case reChapter.MatchString(line):
		return report.SectionChapter, 1, true
	case reSection.MatchString(line):
		return report.SectionHeading, 2, true
	case reCnParen.MatchString(line), reCnParenAs.MatchString(line):
		return report.SectionHeading, 3, true
	case reCnNum.MatchString(line):
		return report.SectionHeading, 2, true
	}
	// 全大写且较短的英文行视为标题。
	if isAllCapsHeading(line) {
		return report.SectionHeading, 2, true
	}
	return "", 0, false
}

func isAllCapsHeading(line string) bool {
	if len(line) < 2 || len(line) > 60 {
		return false
	}
	hasLetter := false
	for _, r := range line {
		switch {
		case r >= 'A' && r <= 'Z':
			hasLetter = true
		case r >= 'a' && r <= 'z':
			return false
		default:
			// 允许空格、数字与常见标点
		}
	}
	return hasLetter
}
