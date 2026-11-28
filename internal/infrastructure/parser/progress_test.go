package parser

import (
	"archive/zip"
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// progressRecorder 收集解析器上报的进度，供断言使用。
type progressRecorder struct {
	entries []reportservice.Progress
}

func (r *progressRecorder) reporter() reportservice.ProgressReporter {
	return func(p reportservice.Progress) { r.entries = append(r.entries, p) }
}

func (r *progressRecorder) messages() []string {
	out := make([]string, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e.Message)
	}
	return out
}

func (r *progressRecorder) find(substr string) (reportservice.Progress, bool) {
	for _, e := range r.entries {
		if strings.Contains(e.Message, substr) {
			return e, true
		}
	}
	return reportservice.Progress{}, false
}

func progressField(p reportservice.Progress, key string) string {
	for _, f := range p.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return ""
}

// 组合解析器要说明「选了谁」以及「凭什么选的」，否则格式识别错误时无从下手。
func TestCompositeParserReportsSelection(t *testing.T) {
	rec := &progressRecorder{}
	parser := NewDefaultParser()
	if _, err := parser.Parse(context.Background(), reportservice.ParseInput{
		Data:     []byte("第一段\n\n第二段"),
		Filename: "unlabeled.dat",
		// 只给 content-type，后缀对不上：理由应当是 content-type。
		ContentType: "text/plain",
		Progress:    rec.reporter(),
	}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	entry, ok := rec.find("选择解析器")
	if !ok {
		t.Fatalf("missing selection line in %v", rec.messages())
	}
	if got := progressField(entry, "parser"); got != "text" {
		t.Errorf("parser = %q, want text", got)
	}
	if got := progressField(entry, "reason"); got != "content-type" {
		t.Errorf("reason = %q, want content-type", got)
	}

	// 只给后缀、content-type 缺失：理由应当是 suffix。
	rec = &progressRecorder{}
	if _, err := parser.Parse(context.Background(), reportservice.ParseInput{
		Data:     []byte("第一段"),
		Filename: "report.txt",
		Progress: rec.reporter(),
	}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	entry, _ = rec.find("选择解析器")
	if got := progressField(entry, "reason"); got != "suffix" {
		t.Errorf("reason = %q, want suffix", got)
	}
}

// 没有解析器支持时必须是 error 级：这类输入重试多少次都不会成功。
func TestCompositeParserReportsUnsupportedFormat(t *testing.T) {
	rec := &progressRecorder{}
	_, err := NewDefaultParser().Parse(context.Background(), reportservice.ParseInput{
		Data:     []byte("whatever"),
		Filename: "report.xyz",
		Progress: rec.reporter(),
	})
	if err == nil {
		t.Fatal("expected unsupported format error")
	}
	entry, ok := rec.find("没有解析器支持")
	if !ok {
		t.Fatalf("missing unsupported line in %v", rec.messages())
	}
	if entry.Level != report.TraceError {
		t.Errorf("level = %v, want error", entry.Level)
	}
}

// 每个工作表一行，空表也要留痕——「少了一张表」时先看这里有没有被跳过。
func TestExcelParserReportsPerSheet(t *testing.T) {
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	// 默认工作簿自带 Sheet1，给它写点内容。
	const first = "Sheet1"
	if err := f.SetSheetRow(first, "A1", &[]any{"项目", "期末余额"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSheetRow(first, "A2", &[]any{"货币资金", 1234.5}); err != nil {
		t.Fatal(err)
	}
	// 第二张表完全空白：应当被跳过并留痕。
	if _, err := f.NewSheet("空表"); err != nil {
		t.Fatal(err)
	}
	// 第三张表有内容。
	if _, err := f.NewSheet("利润表"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSheetRow("利润表", "A1", &[]any{"项目", "本期金额"}); err != nil {
		t.Fatal(err)
	}
	if err := f.SetSheetRow("利润表", "A2", &[]any{"营业收入", 200}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}

	rec := &progressRecorder{}
	doc, err := NewExcelParser().Parse(context.Background(), reportservice.ParseInput{
		Data:     buf.Bytes(),
		Filename: "report.xlsx",
		Progress: rec.reporter(),
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(doc.Sections) != 2 {
		t.Fatalf("expected 2 sections, got %d", len(doc.Sections))
	}

	parsed := 0
	sheets := map[string]string{}
	for _, e := range rec.entries {
		if strings.Contains(e.Message, "解析工作表") {
			parsed++
			sheets[progressField(e, "sheet")] = progressField(e, "sheetsTotal")
		}
	}
	if parsed != 2 {
		t.Fatalf("expected 2 per-sheet lines, got %d: %v", parsed, rec.messages())
	}
	if _, ok := sheets["利润表"]; !ok {
		t.Errorf("missing 利润表 line: %v", rec.messages())
	}
	for sheet, total := range sheets {
		if total != "3" {
			t.Errorf("sheet %q sheetsTotal = %q, want 3", sheet, total)
		}
	}

	skipped, ok := rec.find("跳过空工作表")
	if !ok {
		t.Fatalf("missing skipped-sheet line in %v", rec.messages())
	}
	if got := progressField(skipped, "sheet"); got != "空表" {
		t.Errorf("skipped sheet = %q, want 空表", got)
	}
}

// docx 没有自然分片，只报开始；XML 缺失时要能指出缺的是什么。
func TestWordParserReportsProgressAndFailures(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("<w:document xmlns:w=\"x\"><w:body></w:body></w:document>")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	rec := &progressRecorder{}
	if _, err := NewWordParser().Parse(context.Background(), reportservice.ParseInput{
		Data:     buf.Bytes(),
		Filename: "report.docx",
		Progress: rec.reporter(),
	}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, ok := rec.find("开始解析 docx 正文"); !ok {
		t.Fatalf("missing start line in %v", rec.messages())
	}

	// 缺少 word/document.xml 的压缩包。
	var bad bytes.Buffer
	zw = zip.NewWriter(&bad)
	if _, err := zw.Create("word/other.xml"); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	rec = &progressRecorder{}
	if _, err := NewWordParser().Parse(context.Background(), reportservice.ParseInput{
		Data:     bad.Bytes(),
		Filename: "broken.docx",
		Progress: rec.reporter(),
	}); err == nil {
		t.Fatal("expected error for docx without document.xml")
	}
	entry, ok := rec.find("缺少 word/document.xml")
	if !ok {
		t.Fatalf("missing failure line in %v", rec.messages())
	}
	if entry.Level != report.TraceError {
		t.Errorf("level = %v, want error", entry.Level)
	}
}
