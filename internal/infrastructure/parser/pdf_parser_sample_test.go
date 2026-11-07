package parser

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/internal/infrastructure/extractor"
)

// TestPDFParserSampleDocument 用真实年报做端到端校验：
//
//	SAMPLE_PDF=/path/to/annual_report.pdf go test ./internal/infrastructure/parser -run SampleDocument
//
// 未设置 SAMPLE_PDF 时跳过（财报 PDF 体积大，不进仓库）。
func TestPDFParserSampleDocument(t *testing.T) {
	path := os.Getenv("SAMPLE_PDF")
	if path == "" {
		t.Skip("SAMPLE_PDF not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read sample: %v", err)
	}
	rec := &progressRecorder{}
	doc, err := NewPDFParser().Parse(context.Background(), reportservice.ParseInput{
		Data: data, Filename: "sample.pdf", ContentType: "application/pdf",
		Progress: rec.reporter(),
	})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	// 页级进度：至少一条，且最后一条的 pagesDone 必须等于总页数——
	// 少一页就说明循环提前退出了（页对象为空时 continue 是正常路径）。
	pageLines := 0
	var last reportservice.Progress
	for _, e := range rec.entries {
		if strings.Contains(e.Message, "读取 PDF 第") {
			pageLines++
			last = e
		}
	}
	if pageLines == 0 {
		t.Fatalf("no page progress reported: %v", rec.messages())
	}
	if done, total := progressField(last, "pagesDone"), progressField(last, "pagesTotal"); done != total {
		t.Errorf("last page progress = %s/%s, want equal", done, total)
	}
	if _, ok := rec.find("PDF 切分完成"); !ok {
		t.Errorf("missing section summary: %v", rec.messages())
	}

	tableCount := 0
	captions := map[string]int{}
	for _, s := range doc.Sections {
		for _, tb := range s.Tables {
			tableCount++
			captions[tb.Caption()]++
		}
	}
	if tableCount == 0 {
		t.Fatal("no tables extracted from sample report")
	}
	for _, want := range []string{"合并资产负债表", "合并利润表", "合并现金流量表"} {
		if captions[want] == 0 {
			t.Errorf("statement %q not found, captions=%v", want, captions)
		}
	}

	sections := make([]*report.Section, 0, len(doc.Sections))
	for i, ps := range doc.Sections {
		s := report.NewSection(report.SectionId(fmt.Sprintf("s%d", i)), ps.Type, ps.Title, ps.Level, i)
		if ps.Content != "" {
			s.SetContent(ps.Content)
		}
		for _, tb := range ps.Tables {
			s.AddTable(tb)
		}
		sections = append(sections, s)
	}
	res, err := extractor.NewRuleExtractorWithLogger(slog.New(slog.NewTextHandler(os.Stderr, nil))).
		Extract(context.Background(), reportservice.ExtractionInput{
			RawText: doc.RawText, Sections: sections,
			Filename: "sample.pdf", ContentType: "application/pdf",
		})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	// 三表各合并/母公司两套报表，共 6 张：一旦续页或列布局串到隔壁报表，
	// 两套报表会被并成一套，这里的数量与科目值就会立刻对不上。
	if len(res.Statements) != 6 {
		t.Fatalf("statements = %d, want 6", len(res.Statements))
	}
	scopes := map[string]map[string]bool{}
	for _, st := range res.Statements {
		if scopes[st.Kind.String()] == nil {
			scopes[st.Kind.String()] = map[string]bool{}
		}
		scopes[st.Kind.String()][st.Scope.String()] = true
	}
	for _, kind := range []string{"balance_sheet", "income_statement", "cash_flow_statement"} {
		if len(scopes[kind]) != 2 {
			t.Errorf("kind %s scopes = %v, want consolidated+parent", kind, scopes[kind])
		}
	}
	// 抽样校验一行金额，确认数值是按列落位而不是错列。
	var cash *reportservice.ExtractedItem
	for i := range res.Statements {
		st := res.Statements[i]
		if st.Kind.String() != "balance_sheet" || st.Scope.String() != "consolidated" {
			continue
		}
		for j := range st.Items {
			if st.Items[j].Label == "货币资金" {
				cash = &st.Items[j]
			}
		}
	}
	if cash == nil || cash.Current == nil || *cash.Current != 127398915484.11 {
		t.Fatalf("货币资金 = %+v, want 127398915484.11", cash)
	}
	// 来源是这一行金额的证据：页码、表名、行号、原文缺一不可。
	// 真实年报的表格都在正文页里，页码为 0 就说明页码没跟着表格走。
	if cash.SourcePage <= 0 || cash.SourceTable == "" || cash.SourceRow <= 0 || cash.SourceText == "" {
		t.Fatalf("货币资金 source = page %d / %q / row %d / %q",
			cash.SourcePage, cash.SourceTable, cash.SourceRow, cash.SourceText)
	}

	for _, s := range doc.Sections {
		for _, tb := range s.Tables {
			if tb.Page() <= 0 {
				t.Errorf("table %q has no page number", tb.Caption())
			}
		}
	}
	for _, st := range res.Statements {
		for _, it := range st.Items {
			if it.SourceText == "" {
				t.Errorf("%s/%s item %q has no source text", st.Kind, st.Scope, it.Label)
			}
		}
	}
	for _, st := range res.Statements {
		withValue := 0
		for _, it := range st.Items {
			if it.Current != nil && *it.Current != 0 {
				withValue++
			}
		}
		if withValue == 0 {
			t.Errorf("statement %s/%s has no values", st.Kind, st.Scope)
		}
		t.Logf("statement %s/%s items=%d withValue=%d period=%q", st.Kind, st.Scope, len(st.Items), withValue, st.Period)
	}
}
