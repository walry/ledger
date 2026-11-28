package report

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
)

type seqIDs struct{ n int }

func (s *seqIDs) New() string {
	s.n++
	return "id-" + string(rune('0'+s.n))
}

type fakeReportRepo struct{ r *reportdomain.Report }

func (f *fakeReportRepo) Save(_ context.Context, r *reportdomain.Report) error {
	f.r = r
	return nil
}

func (f *fakeReportRepo) FindByID(_ context.Context, id reportdomain.ReportId) (*reportdomain.Report, error) {
	if f.r == nil {
		return nil, reportdomain.ErrNotFound
	}
	return f.r, nil
}

func (f *fakeReportRepo) List(context.Context, reportdomain.ListQuery) ([]*reportdomain.Report, int64, error) {
	return nil, 0, nil
}

func (f *fakeReportRepo) FindByChecksum(context.Context, string) (*reportdomain.Report, error) {
	return nil, reportdomain.ErrNotFound
}

func (f *fakeReportRepo) Delete(context.Context, reportdomain.ReportId) error { return nil }

type fakeExtractor struct {
	method string
	calls  int
}

func (f *fakeExtractor) Extract(context.Context, reportservice.ExtractionInput) (reportservice.ExtractionResult, error) {
	f.calls++
	return reportservice.ExtractionResult{
		Method: f.method,
		Company: reportdomain.CompanyInfo{
			StockCode:   "600519",
			CompanyName: "贵州茅台酒股份有限公司",
			Period:      "2024年度",
		},
		Statements: []reportservice.ExtractedStatement{{
			Kind:    reportdomain.StatementBalanceSheet,
			Scope:   reportdomain.ScopeConsolidated,
			Title:   "资产负债表",
			Columns: []string{"期末余额", "期初余额"},
			Items: []reportservice.ExtractedItem{
				{Label: "货币资金", Current: floatPtr(100)},
				{Label: "资产总计", Current: floatPtr(200)},
			},
		}},
		Notes: []reportservice.ExtractedNote{{Title: "附注一"}},
	}, nil
}

func floatPtr(v float64) *float64 { return &v }

func newParsedReport(t *testing.T) *reportdomain.Report {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r, err := reportdomain.NewReport(
		reportdomain.NewReportId("r1"),
		ddd.NewOwnerID("u1"),
		"2024年报",
		reportdomain.Source{Filename: "report.pdf", ContentType: "application/pdf"},
		reportdomain.CompanyInfo{},
		now,
	)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	src := reportdomain.ParsedSection{
		Type:    reportdomain.SectionHeading,
		Title:   "资产负债表",
		Content: strings.Repeat("字", 600),
		Tables: []reportdomain.Table{
			reportdomain.NewTable("资产负债表", []string{"项目", "期末余额", "期初余额"}, [][]string{
				{"货币资金", "100", "90"},
				{"应收账款", "20", "10"},
				{"存货", "30", "20"},
				{"资产总计", "150", "120"},
			}),
		},
	}
	if err := r.MarkParsed(reportdomain.ParsedDocument{
		RawText:  strings.Repeat("原", 3000),
		Sections: []reportdomain.ParsedSection{src},
	}, &seqIDs{}, now); err != nil {
		t.Fatalf("mark parsed: %v", err)
	}
	return r
}

func TestGetParsedSkipsExtraction(t *testing.T) {
	uc := NewGetParsedReportUseCase(&fakeReportRepo{r: newParsedReport(t)}, &fakeExtractor{method: "rule"}, ExtractorVariants{}, nil)
	res, err := uc.Execute(context.Background(), GetParsedReportCommand{ReportID: "r1", Extract: false})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Extraction != nil {
		t.Fatalf("expected nil extraction, got %+v", res.Extraction)
	}
	if res.RawTextLen != 3000 || len([]rune(res.RawTextPreview)) != 2000 || !res.RawTextTruncated {
		t.Fatalf("unexpected raw text preview: len=%d preview=%d truncated=%v", res.RawTextLen, len([]rune(res.RawTextPreview)), res.RawTextTruncated)
	}
	if len(res.Sections) != 1 {
		t.Fatalf("expected 1 section, got %d", len(res.Sections))
	}
	s := res.Sections[0]
	if s.ContentLen != 600 || len([]rune(s.ContentPreview)) != 500 {
		t.Fatalf("unexpected content preview: len=%d preview=%d", s.ContentLen, len([]rune(s.ContentPreview)))
	}
	if s.TableCount != 1 || len(s.Tables) != 1 {
		t.Fatalf("expected 1 table, got count=%d tables=%d", s.TableCount, len(s.Tables))
	}
	tb := s.Tables[0]
	if tb.RowCount != 4 || len(tb.RowsPreview) != 3 || len(tb.Headers) != 3 {
		t.Fatalf("unexpected table preview: rows=%d preview=%d headers=%d", tb.RowCount, len(tb.RowsPreview), len(tb.Headers))
	}
}

func TestGetParsedExtractionAndVariants(t *testing.T) {
	rule := &fakeExtractor{method: "rule-variant"}
	defaultExtractor := &fakeExtractor{method: "composite"}
	uc := NewGetParsedReportUseCase(&fakeReportRepo{r: newParsedReport(t)}, defaultExtractor, ExtractorVariants{Rule: rule}, nil)

	res, err := uc.Execute(context.Background(), GetParsedReportCommand{ReportID: "r1", Extract: true})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.Extraction == nil || res.Extraction.Method != "composite" {
		t.Fatalf("expected composite extraction, got %+v", res.Extraction)
	}
	if len(res.Extraction.Statements) != 1 || res.Extraction.Statements[0].ItemCount != 2 {
		t.Fatalf("unexpected statements: %+v", res.Extraction.Statements)
	}
	if res.Extraction.NoteCount != 1 || res.Extraction.Company.StockCode != "600519" {
		t.Fatalf("unexpected extraction meta: %+v", res.Extraction)
	}

	res, err = uc.Execute(context.Background(), GetParsedReportCommand{ReportID: "r1", Extract: true, Extractor: "rule"})
	if err != nil {
		t.Fatalf("execute rule: %v", err)
	}
	if res.Extraction.Extractor != "rule" || res.Extraction.Method != "rule-variant" {
		t.Fatalf("expected rule variant, got %+v", res.Extraction)
	}
	if rule.calls != 1 || defaultExtractor.calls != 1 {
		t.Fatalf("unexpected extractor calls: rule=%d default=%d", rule.calls, defaultExtractor.calls)
	}

	if _, err := uc.Execute(context.Background(), GetParsedReportCommand{ReportID: "r1", Extract: true, Extractor: "bogus"}); err == nil {
		t.Fatal("expected error for unknown extractor")
	}
}

func TestGetParsedRawText(t *testing.T) {
	uc := NewGetParsedReportUseCase(&fakeReportRepo{r: newParsedReport(t)}, &fakeExtractor{method: "rule"}, ExtractorVariants{}, nil)
	text, filename, err := uc.RawText(context.Background(), "r1")
	if err != nil {
		t.Fatalf("raw text: %v", err)
	}
	if len([]rune(text)) != 3000 || filename != "report.pdf" {
		t.Fatalf("unexpected raw text: len=%d filename=%s", len([]rune(text)), filename)
	}
}

func TestRunExtractOnlySavesRun(t *testing.T) {
	repo := &fakeReportRepo{r: newParsedReport(t)}
	runs := &fakeRunRepo{}
	uc := NewRunExtractOnlyUseCase(repo, &fakePeriodRepo{}, runs, testCatalog(),
		&fakeExtractor{method: "rule"}, nil, &seqIDs{},
		clock.Fixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), nil)

	ctx := ddd.WithOwner(context.Background(), ddd.NewOwnerID("u1"))
	res, err := uc.Execute(ctx, RunExtractOnlyCommand{ReportID: "r1"})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	// 重跑抽取 = 追加一次 run：三表与附注都跟着新 run 落库，旧 run 原样保留。
	if len(runs.saved) != 1 {
		t.Fatalf("expected 1 saved run, got %d", len(runs.saved))
	}
	run := runs.saved[0]
	if len(run.Statements()) != 1 || len(run.Notes()) != 1 {
		t.Fatalf("run statements=%d notes=%d, want 1/1", len(run.Statements()), len(run.Notes()))
	}
	if res.Method != "rule" || len(res.Statements) != 1 || res.NoteCount != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if repo.r.Company().StockCode != "600519" {
		t.Fatalf("expected company info filled, got %+v", repo.r.Company())
	}
}

func TestRunExtractOnlyRequiresParsedStatus(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r, err := reportdomain.NewReport(
		reportdomain.NewReportId("r2"), ddd.NewOwnerID("u1"), "未解析",
		reportdomain.Source{Filename: "x.pdf"}, reportdomain.CompanyInfo{}, now,
	)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	uc := NewRunExtractOnlyUseCase(&fakeReportRepo{r: r}, &fakePeriodRepo{}, &fakeRunRepo{}, testCatalog(),
		&fakeExtractor{method: "rule"}, nil, &seqIDs{}, clock.Fixed(now), nil)
	ctx := ddd.WithOwner(context.Background(), ddd.NewOwnerID("u1"))
	if _, err := uc.Execute(ctx, RunExtractOnlyCommand{ReportID: "r2"}); !errors.Is(err, ErrExtractRequiresParsed) {
		t.Fatalf("expected ErrExtractRequiresParsed, got %v", err)
	}
}
