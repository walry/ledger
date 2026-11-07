// Package excel 实现把工作簿结构渲染成 xlsx（端口 export.Writer）。
package excel

import (
	"bytes"

	"github.com/xuri/excelize/v2"

	"github.com/walry/ledger/internal/application/export"
)

// Writer 基于 excelize 实现导出端口。
type Writer struct{}

// NewWriter 创建写出器。
func NewWriter() *Writer { return &Writer{} }

var _ export.Writer = (*Writer)(nil)

const (
	headerFill = "#F2F3F5"
	headerFont = "#1F2328"
)

// Write 渲染工作簿。
func (w *Writer) Write(wb export.Workbook) ([]byte, error) {
	file := excelize.NewFile()
	defer func() { _ = file.Close() }()

	headerStyle, err := file.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: headerFont},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{headerFill}},
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border: []excelize.Border{
			{Type: "bottom", Color: "#D0D7DE", Style: 1},
		},
	})
	if err != nil {
		return nil, err
	}
	wrapStyle, err := file.NewStyle(&excelize.Style{
		Alignment: &excelize.Alignment{Vertical: "top", WrapText: true},
	})
	if err != nil {
		return nil, err
	}

	first := file.GetSheetName(0)
	for i, sheet := range wb.Sheets {
		name := sheet.Name
		if i == 0 {
			if err := file.SetSheetName(first, name); err != nil {
				return nil, err
			}
		} else if _, err := file.NewSheet(name); err != nil {
			return nil, err
		}

		if len(sheet.Header) > 0 {
			if err := writeHeader(file, name, sheet.Header, headerStyle); err != nil {
				return nil, err
			}
		}
		// 表头固定占 1 行；数据从第 2 行开始（没有表头则从第 1 行开始）
		dataOffset := 1
		if len(sheet.Header) > 0 {
			dataOffset = 2
		}
		for rowIdx, row := range sheet.Rows {
			for colIdx, cell := range row {
				axis, err := excelize.CoordinatesToCellName(colIdx+1, rowIdx+dataOffset)
				if err != nil {
					return nil, err
				}
				if cell.Number != nil {
					if err := file.SetCellFloat(name, axis, *cell.Number, -1, 64); err != nil {
						return nil, err
					}
					continue
				}
				if err := file.SetCellStr(name, axis, cell.Text); err != nil {
					return nil, err
				}
				if len(cell.Text) > 40 {
					if err := file.SetCellStyle(name, axis, axis, wrapStyle); err != nil {
						return nil, err
					}
				}
			}
		}
		for colIdx, width := range sheet.Widths {
			col, err := excelize.ColumnNumberToName(colIdx + 1)
			if err != nil {
				return nil, err
			}
			if err := file.SetColWidth(name, col, col, width); err != nil {
				return nil, err
			}
		}
		if sheet.FreezeRows > 0 {
			cell, err := excelize.CoordinatesToCellName(1, sheet.FreezeRows+1)
			if err != nil {
				return nil, err
			}
			if err := file.SetPanes(name, &excelize.Panes{
				Freeze:      true,
				YSplit:      sheet.FreezeRows,
				TopLeftCell: cell,
				ActivePane:  "bottomLeft",
			}); err != nil {
				return nil, err
			}
		}
	}

	file.SetActiveSheet(0)
	var buf bytes.Buffer
	if err := file.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeHeader(file *excelize.File, sheet string, header []string, style int) error {
	for i, title := range header {
		axis, err := excelize.CoordinatesToCellName(i+1, 1)
		if err != nil {
			return err
		}
		if err := file.SetCellStr(sheet, axis, title); err != nil {
			return err
		}
		if err := file.SetCellStyle(sheet, axis, axis, style); err != nil {
			return err
		}
	}
	if err := file.SetRowHeight(sheet, 1, 22); err != nil {
		return err
	}
	return nil
}
