package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"testing"

	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

func TestWordParserExtractsTable(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	xml := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
  <w:body>
    <w:p><w:r><w:t>资产负债表</w:t></w:r></w:p>
    <w:tbl>
      <w:tr><w:tc><w:p><w:r><w:t>项目</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>期末余额</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>期初余额</w:t></w:r></w:p></w:tc></w:tr>
      <w:tr><w:tc><w:p><w:r><w:t>货币资金</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>1,234.56</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>1,000.00</w:t></w:r></w:p></w:tc></w:tr>
    </w:tbl>
    <w:p><w:r><w:t>利润表</w:t></w:r></w:p>
  </w:body>
</w:document>`
	if _, err := w.Write([]byte(xml)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	doc, err := NewWordParser().Parse(context.Background(), reportservice.ParseInput{
		Data:     buf.Bytes(),
		Filename: "report.docx",
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(doc.Sections) != 3 {
		t.Fatalf("expected 3 sections, got %d: %+v", len(doc.Sections), doc.Sections)
	}
	table := doc.Sections[1]
	if string(table.Type) != "table" || len(table.Tables) != 1 {
		t.Fatalf("expected table section, got %+v", table)
	}
	got := table.Tables[0]
	if got.Caption() != "资产负债表" {
		t.Fatalf("unexpected caption %q", got.Caption())
	}
	if len(got.Headers()) != 3 || len(got.Rows()) != 1 {
		t.Fatalf("unexpected table shape: headers=%v rows=%v", got.Headers(), got.Rows())
	}
	if got.Rows()[0][0] != "货币资金" || got.Rows()[0][1] != "1,234.56" {
		t.Fatalf("unexpected row: %v", got.Rows()[0])
	}
}
