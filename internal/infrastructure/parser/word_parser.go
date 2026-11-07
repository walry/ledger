package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// WordParser 实现 reportservice.Parser，仅用标准库解析 .docx。
//
// .docx 本质是一个 zip 包，正文位于 word/document.xml；本解析器提取
// 段落与表格（<w:tbl>），不引入任何第三方 docx 依赖。
type WordParser struct{}

// NewWordParser 创建 Word 解析器。
func NewWordParser() *WordParser { return &WordParser{} }

// Supports 判断是否支持该格式。
func (p *WordParser) Supports(contentType, filename string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if ct == "application/vnd.openxmlformats-officedocument.wordprocessingml.document" {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(filename)), ".docx")
}

// Parse 解析 docx 正文为段落与表格章节。
func (p *WordParser) Parse(ctx context.Context, in reportservice.ParseInput) (report.ParsedDocument, error) {
	if err := ctx.Err(); err != nil {
		return report.ParsedDocument{}, err
	}
	progress := in.Progress
	zr, err := zip.NewReader(bytes.NewReader(in.Data), int64(len(in.Data)))
	if err != nil {
		progress.Fail(report.TraceStageParse, "docx 不是有效的压缩包", err, reportservice.Field("filename", in.Filename))
		return report.ParsedDocument{}, err
	}
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		err := fmt.Errorf("parser: word/document.xml not found")
		progress.Fail(report.TraceStageParse, "docx 内缺少 word/document.xml", err)
		return report.ParsedDocument{}, err
	}
	rc, err := doc.Open()
	if err != nil {
		return report.ParsedDocument{}, err
	}
	defer func() { _ = rc.Close() }()

	// docx 是一次性 XML 流，没有自然分片可报；只报开始，
	// 完成由 parse 用例的「解析文档完成」收尾。
	progress.Info(report.TraceStageParse, "开始解析 docx 正文",
		reportservice.Field("bytes", len(in.Data)))
	blocks, err := extractDocxBlocks(ctx, rc)
	if err != nil {
		progress.Fail(report.TraceStageParse, "docx 正文 XML 解析失败", err)
		return report.ParsedDocument{}, err
	}

	sections := make([]report.ParsedSection, 0, len(blocks))
	var raw strings.Builder
	for _, b := range blocks {
		if b.table != nil {
			table := report.NewTable(b.table.caption, b.table.headers, b.table.rows)
			md := table.Markdown()
			sections = append(sections, report.ParsedSection{
				Type:    report.SectionTable,
				Title:   b.table.caption,
				Level:   1,
				Content: md,
				Tables:  []report.Table{table},
			})
			raw.WriteString(md)
			raw.WriteString("\n")
			continue
		}
		if typ, level, ok := headingKind(b.paragraph); ok {
			sections = append(sections, report.ParsedSection{Type: typ, Title: b.paragraph, Level: level})
		} else {
			sections = append(sections, report.ParsedSection{Type: report.SectionParagraph, Content: b.paragraph})
		}
		raw.WriteString(b.paragraph)
		raw.WriteString("\n")
	}
	return report.ParsedDocument{RawText: raw.String(), Sections: sections}, nil
}

type docxTable struct {
	caption string
	headers []string
	rows    [][]string
}

type docxBlock struct {
	paragraph string
	table     *docxTable
}

// extractDocxBlocks 从 document.xml 中提取段落和表格。
func extractDocxBlocks(ctx context.Context, r io.Reader) ([]docxBlock, error) {
	dec := xml.NewDecoder(r)
	var (
		blocks      []docxBlock
		paragraph   strings.Builder
		cellText    strings.Builder
		inParagraph bool
		inText      bool
		inTable     bool
		inCell      bool
		tableCount  int
		lastText    string
		row         []string
		tableRows   [][]string
	)

	flushParagraph := func() {
		text := strings.TrimSpace(paragraph.String())
		paragraph.Reset()
		if text == "" {
			return
		}
		blocks = append(blocks, docxBlock{paragraph: text})
		lastText = text
	}

	flushTable := func() {
		normalized := normalizeRows(tableRows)
		if len(normalized) > 0 {
			tableCount++
			caption := lastText
			if caption == "" {
				caption = fmt.Sprintf("表格 %d", tableCount)
			}
			blocks = append(blocks, docxBlock{table: &docxTable{
				caption: caption,
				headers: normalized[0],
				rows:    normalized[1:],
			}})
		}
		tableRows = nil
		row = nil
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tbl":
				inTable = true
				tableRows = nil
				row = nil
			case "tr":
				if inTable {
					row = nil
				}
			case "tc":
				if inTable {
					inCell = true
					cellText.Reset()
				}
			case "p":
				inParagraph = true
				paragraph.Reset()
			case "t":
				inText = true
			case "br", "cr":
				if inCell {
					cellText.WriteByte('\n')
				} else if inParagraph {
					paragraph.WriteByte('\n')
				}
			}
		case xml.CharData:
			if !inText {
				continue
			}
			if inCell {
				cellText.Write(t)
			} else if inParagraph {
				paragraph.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if inCell {
					// 单元格内多个段落用空格连接。
					if s := strings.TrimSpace(cellText.String()); s != "" {
						cellText.WriteByte(' ')
					}
				} else if inParagraph && !inTable {
					flushParagraph()
				}
				inParagraph = false
			case "tc":
				if inTable {
					row = append(row, strings.TrimSpace(cellText.String()))
					cellText.Reset()
					inCell = false
				}
			case "tr":
				if inTable {
					tableRows = append(tableRows, row)
					row = nil
				}
			case "tbl":
				if inTable {
					flushTable()
					inTable = false
				}
			}
		}
	}
	flushParagraph()
	flushTable()
	return blocks, nil
}

// normalizeRows 去掉全空行并补齐列数。
func normalizeRows(rows [][]string) [][]string {
	out := make([][]string, 0, len(rows))
	maxCols := 0
	for _, row := range rows {
		if isEmptyRow(row) {
			continue
		}
		if len(row) > maxCols {
			maxCols = len(row)
		}
		out = append(out, row)
	}
	for i := range out {
		for len(out[i]) < maxCols {
			out[i] = append(out[i], "")
		}
	}
	return out
}
