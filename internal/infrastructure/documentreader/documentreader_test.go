package documentreader

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	knowledge "github.com/walry/ledger/internal/domain/knowledge"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

type stubReportRepo struct {
	report *reportdomain.Report
	err    error
}

func (s stubReportRepo) Save(context.Context, *reportdomain.Report) error { return nil }

func (s stubReportRepo) FindByID(context.Context, reportdomain.ReportId) (*reportdomain.Report, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.report == nil {
		return nil, reportdomain.ErrNotFound
	}
	return s.report, nil
}

func (s stubReportRepo) List(context.Context, reportdomain.ListQuery) ([]*reportdomain.Report, int64, error) {
	return nil, 0, nil
}

func (s stubReportRepo) FindByChecksum(context.Context, string) (*reportdomain.Report, error) {
	return nil, reportdomain.ErrNotFound
}

func (s stubReportRepo) Delete(context.Context, reportdomain.ReportId) error { return nil }

func newReport(t *testing.T, rawText string, sections ...*reportdomain.Section) *reportdomain.Report {
	t.Helper()
	report, err := reportdomain.Rehydrate(
		reportdomain.NewReportId("report-1"), "user-1", "2024 年报",
		reportdomain.Source{}, reportdomain.CompanyInfo{}, reportdomain.StatusParsed,
		sections, rawText, "", time.Now(), nil, nil,
	)
	if err != nil {
		t.Fatalf("rehydrate report: %v", err)
	}
	return report
}

func TestReportReaderReturnsRawText(t *testing.T) {
	reader := NewReportReader(stubReportRepo{report: newReport(t, "  合并资产负债表……  ")})

	text, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceReport, RefID: "report-1"})
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if text != "合并资产负债表……" {
		t.Fatalf("unexpected text %q", text)
	}
}

func TestReportReaderFallsBackToSections(t *testing.T) {
	section := reportdomain.NewSection(reportdomain.NewSectionId("s-1"), reportdomain.SectionParagraph, "经营情况", 1, 0)
	section.SetContent("营业收入同比增长 12%")
	reader := NewReportReader(stubReportRepo{report: newReport(t, "", section)})

	text, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceReport, RefID: "report-1"})
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	if !strings.Contains(text, "经营情况") || !strings.Contains(text, "营业收入同比增长 12%") {
		t.Fatalf("expected section text, got %q", text)
	}
}

func TestReportReaderPropagatesNotFound(t *testing.T) {
	reader := NewReportReader(stubReportRepo{})

	_, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceReport, RefID: "missing"})
	if !errors.Is(err, reportdomain.ErrNotFound) {
		t.Fatalf("expected report not found, got %v", err)
	}
}

type stubLoader struct {
	data []byte
	err  error
}

func (s stubLoader) Load(context.Context, string) ([]byte, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.data, nil
}

type capturingParser struct {
	doc reportdomain.ParsedDocument
	err error
	got reportservice.ParseInput
}

func (p *capturingParser) Supports(string, string) bool { return true }

func (p *capturingParser) Parse(_ context.Context, in reportservice.ParseInput) (reportdomain.ParsedDocument, error) {
	p.got = in
	if p.err != nil {
		return reportdomain.ParsedDocument{}, p.err
	}
	return p.doc, nil
}

func TestFileReaderParsesStoredFile(t *testing.T) {
	parser := &capturingParser{doc: reportdomain.ParsedDocument{RawText: "文件正文"}}
	reader := NewFileReader(stubLoader{data: []byte("ignored")}, parser)

	text, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceFile, RefID: "/data/uploads/abc.pdf"})
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if text != "文件正文" {
		t.Fatalf("unexpected text %q", text)
	}
	if parser.got.Filename != "abc.pdf" {
		t.Fatalf("expected base filename, got %q", parser.got.Filename)
	}
	if parser.got.ContentType != "application/pdf" {
		t.Fatalf("expected content type from extension, got %q", parser.got.ContentType)
	}
}

func TestFileReaderReportsLoadError(t *testing.T) {
	loader := stubLoader{err: errors.New("boom")}
	reader := NewFileReader(loader, &capturingParser{})

	if _, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceFile, RefID: "x"}); err == nil {
		t.Fatal("expected load error")
	}
}

func TestURLReaderExtractsHTMLText(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><head><style>.a{}</style><script>var x=1</script></head>" +
			"<body><h1>年度报告</h1><p>营业收入 &amp; 净利润</p></body></html>"))
	}))
	defer server.Close()

	text, err := newURLReaderWithGuard(urlGuard{allowLoopback: true}).
		Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: server.URL})
	if err != nil {
		t.Fatalf("read url: %v", err)
	}
	if !strings.Contains(text, "年度报告") || !strings.Contains(text, "营业收入 & 净利润") {
		t.Fatalf("unexpected text %q", text)
	}
	if strings.Contains(text, "var x") || strings.Contains(text, "<h1>") || strings.Contains(text, ".a{}") {
		t.Fatalf("expected tags and scripts stripped, got %q", text)
	}
}

func TestURLReaderRejectsBadResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	reader := newURLReaderWithGuard(urlGuard{allowLoopback: true})
	if _, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: server.URL}); err == nil {
		t.Fatal("expected status error")
	}

	if _, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: "file:///etc/passwd"}); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected scheme rejection, got %v", err)
	}
	if _, err := reader.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: "not-a-url"}); err == nil {
		t.Fatal("expected url parse error")
	}
}
