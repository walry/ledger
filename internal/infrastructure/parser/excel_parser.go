package parser

import (
	"bytes"
	"context"
	"strings"

	"github.com/xuri/excelize/v2"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// ExcelParser 实现 reportservice.Parser，基于 github.com/xuri/excelize/v2。
type ExcelParser struct{}

// NewExcelParser 创建 Excel 解析器。
func NewExcelParser() *ExcelParser { return &ExcelParser{} }

// Supports 判断是否支持该格式。
func (p *ExcelParser) Supports(contentType, filename string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch ct {
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		"application/vnd.ms-excel.sheet.macroenabled.12",
		"application/vnd.ms-excel":
		return true
	}
	name := strings.ToLower(strings.TrimSpace(filename))
	for _, ext := range []string{".xlsx", ".xlsm", ".xls"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// Parse 将每个工作表解析为一个表格章节。
func (p *ExcelParser) Parse(ctx context.Context, in reportservice.ParseInput) (report.ParsedDocument, error) {
	if err := ctx.Err(); err != nil {
		return report.ParsedDocument{}, err
	}
	progress := in.Progress
	f, err := excelize.OpenReader(bytes.NewReader(in.Data))
	if err != nil {
		progress.Fail(report.TraceStageParse, "Excel 文件无法打开", err, reportservice.Field("filename", in.Filename))
		return report.ParsedDocument{}, err
	}
	defer func() { _ = f.Close() }()

	var (
		sections []report.ParsedSection
		raw      strings.Builder
	)
	sheets := f.GetSheetList()
	for i, sheet := range sheets {
		if err := ctx.Err(); err != nil {
			return report.ParsedDocument{}, err
		}
		rows, err := f.GetRows(sheet)
		if err != nil {
			progress.Fail(report.TraceStageParse, "读取工作表失败", err, reportservice.Field("sheet", sheet))
			return report.ParsedDocument{}, err
		}
		headers, body := splitHeaderRows(rows)
		if len(headers) == 0 && len(body) == 0 {
			// 空表在年报工作簿里很常见（模板残留页），但不能静默：
			// 「少了一张表」时先看这里有没有被跳过。
			progress.Report(reportservice.Progress{
				Stage:   report.TraceStageParse,
				Level:   report.TraceInfo,
				Message: "跳过空工作表",
				// 每个 sheet 一行：靠 Key 区分，否则同文案会被 2s 节流合并成一条。
				Key: "sheet/" + sheet,
				Fields: []report.TraceField{
					reportservice.Field("sheet", sheet),
					reportservice.Field("sheetIndex", i+1),
					reportservice.Field("sheetsTotal", len(sheets)),
				},
			})
			continue
		}
		table := report.NewTable(sheet, headers, body)
		md := table.Markdown()
		sections = append(sections, report.ParsedSection{
			Type:    report.SectionTable,
			Title:   sheet,
			Level:   1,
			Content: md,
			Tables:  []report.Table{table},
		})
		raw.WriteString(md)
		raw.WriteString("\n")
		progress.Report(reportservice.Progress{
			Stage:   report.TraceStageParse,
			Level:   report.TraceInfo,
			Message: "解析工作表",
			Key:     "sheet/" + sheet,
			Fields: []report.TraceField{
				reportservice.Field("sheet", sheet),
				reportservice.Field("sheetIndex", i+1),
				reportservice.Field("sheetsTotal", len(sheets)),
				reportservice.Field("rows", len(rows)),
				reportservice.Field("tables", 1),
			},
		})
	}
	return report.ParsedDocument{
		RawText:  raw.String(),
		Sections: sections,
	}, nil
}

// splitHeaderRows 取第一个非空行为表头，其余非空行为数据。
func splitHeaderRows(rows [][]string) (headers []string, body [][]string) {
	headerTaken := false
	for _, row := range rows {
		if isEmptyRow(row) {
			continue
		}
		if !headerTaken {
			headers = append(headers, row...)
			headerTaken = true
			continue
		}
		body = append(body, row)
	}
	return headers, body
}

func isEmptyRow(row []string) bool {
	for _, cell := range row {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}
