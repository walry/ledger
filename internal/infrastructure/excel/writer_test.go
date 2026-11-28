package excel

import (
	"bytes"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/walry/ledger/internal/application/export"
)

func TestWriteProducesReadableWorkbook(t *testing.T) {
	value := 40.12
	missing := export.NumberCell(nil)
	wb := export.Workbook{Sheets: []export.Sheet{
		{
			Name:       "指标",
			Header:     []string{"指标", "数值", "状态"},
			Rows:       [][]export.Cell{{export.TextCell("毛利率"), export.NumberCell(&value), export.TextCell("有值")}, {export.TextCell("扣非净利同比"), missing, export.TextCell("无法计算")}},
			Widths:     []float64{20, 12, 10},
			FreezeRows: 1,
		},
		{
			Name:   "勾稽校验",
			Header: []string{"编号", "结果"},
			Rows:   [][]export.Cell{{export.TextCell("C1"), export.TextCell("通过")}},
		},
	}}

	data, err := NewWriter().Write(wb)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	file, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("open workbook: %v", err)
	}
	defer file.Close()

	sheets := file.GetSheetList()
	if len(sheets) != 2 || sheets[0] != "指标" || sheets[1] != "勾稽校验" {
		t.Fatalf("sheets = %v", sheets)
	}

	rows, err := file.GetRows("指标")
	if err != nil {
		t.Fatalf("GetRows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (header + 2)", len(rows))
	}
	if rows[0][0] != "指标" || rows[1][0] != "毛利率" {
		t.Errorf("unexpected content: %v", rows)
	}
	// 数值必须落成数字类型（Excel 中数字单元格没有 t 属性），
	// 否则分析师在 Excel 里拉不了透视表
	typ, err := file.GetCellType("指标", "B2")
	if err != nil {
		t.Fatalf("GetCellType: %v", err)
	}
	if typ == excelize.CellTypeSharedString || typ == excelize.CellTypeInlineString {
		t.Errorf("B2 stored as string, want numeric")
	}
	if got, err := file.GetCellValue("指标", "B2"); err != nil || got != "40.12" {
		t.Errorf("B2 = %q (err=%v), want 40.12", got, err)
	}
	// 无值落成占位符，而不是 0
	if got, err := file.GetCellValue("指标", "B3"); err != nil || got != "—" {
		t.Errorf("B3 = %q (err=%v), want —", got, err)
	}
}
