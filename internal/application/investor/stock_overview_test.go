package investor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/domain/report/reporttest"
)

type fakeStocks struct {
	stock *domain.Stock
	err   error
}

func (f fakeStocks) Save(context.Context, *domain.Stock) error { return nil }

func (f fakeStocks) FindByCode(context.Context, ddd.StockCode) (*domain.Stock, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.stock, nil
}

func (f fakeStocks) List(context.Context, domain.StockQuery) ([]*domain.Stock, int64, error) {
	return nil, 0, nil
}

func (f fakeStocks) ListCodes(context.Context) ([]ddd.StockCode, error) { return nil, nil }

func (f fakeStocks) CountByIndustry(context.Context) (map[string]int, error) { return nil, nil }

func (f fakeStocks) DeleteByCode(context.Context, ddd.StockCode) error { return nil }

type fakeIndustries struct {
	byCode map[string]domain.Industry
}

func (f fakeIndustries) List(context.Context) ([]domain.Industry, error) { return nil, nil }

func (f fakeIndustries) Find(_ context.Context, code string) (domain.Industry, error) {
	if item, ok := f.byCode[code]; ok {
		return item, nil
	}
	return domain.Industry{}, domain.ErrIndustryNotFound
}

func newStock(t *testing.T, code, industry string) *domain.Stock {
	t.Helper()
	parsed, err := ddd.ParseStockCode(code)
	if err != nil {
		t.Fatalf("ParseStockCode: %v", err)
	}
	now := time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)
	return domain.RehydrateStock(
		domain.NewStockId("st-1"), ddd.OwnerID("owner-1"), parsed,
		"贵州茅台", industry, "CNY", nil, now, now,
	)
}

func newOverview(t *testing.T, stocks fakeStocks, industries fakeIndustries,
	reports []*reportdomain.Report, snaps map[reportdomain.ReportId]*reportdomain.ReportSnapshot) *StockOverviewUseCase {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	collector := NewSeriesCollector(fakeStockReports{reports: reports}, fakeSnapshots{byID: snaps}, emptyCatalog{}, registry)
	return NewStockOverviewUseCase(stocks, industries, collector)
}

// 未登记的标的不在概览入口出现：ErrNotFound 原样上抛，由 HTTP 层映射成 404。
func TestStockOverviewNotFound(t *testing.T) {
	uc := newOverview(t, fakeStocks{err: domain.ErrNotFound}, fakeIndustries{}, nil, nil)
	_, err := uc.Execute(context.Background(), StockOverviewCommand{StockCode: "600519.SH"})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// 概览把序列、来源、行业名与结论一次性装配好；结论与 M3 产物同源。
func TestStockOverviewAssemblesSeriesAndConclusions(t *testing.T) {
	stock := newStock(t, "600519.SH", "SW.801120")
	rep := parsedReport(t, "rp-24", "2024.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	// 毛利率 40% → 30%（2023 → 2024），跨过 2 个百分点的告警线。
	snap := reporttest.Snapshot(t, reporttest.Statement{
		Kind:         reportdomain.StatementIncome,
		Unit:         "万元",
		SourcePeriod: "2024-12-31",
		Current:      fyPeriod(t, 2024, 24),
		Prior:        fyPeriod(t, 2023, 23),
		Rows: []reporttest.Row{
			{Label: "营业收入", Code: "IS.REV.OPERATING", Current: f64(2000), Prior: f64(1800)},
			{Label: "营业成本", Code: "IS.COST.OPERATING", Current: f64(1400), Prior: f64(1080)},
		},
	})

	uc := newOverview(t,
		fakeStocks{stock: stock},
		fakeIndustries{byCode: map[string]domain.Industry{"SW.801120": {Code: "SW.801120", Name: "食品饮料"}}},
		[]*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-24": snap},
	)
	result, err := uc.Execute(context.Background(), StockOverviewCommand{StockCode: "600519.SH"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	if result.StockCode != "600519.SH" || result.CompanyName != "贵州茅台" {
		t.Errorf("stock = %s/%s", result.StockCode, result.CompanyName)
	}
	if result.IndustryName != "食品饮料" || result.Scope != "consolidated" {
		t.Errorf("industry/scope = %s/%s", result.IndustryName, result.Scope)
	}
	// 本期列 2024 + 对比列 2023。
	if len(result.Points) != 2 || len(result.Sources) != 2 {
		t.Fatalf("points = %d, sources = %d, want 2/2", len(result.Points), len(result.Sources))
	}
	if result.Points[1].Year != 2024 || result.Points[1].ReportID != "rp-24" {
		t.Errorf("latest point = %d/%s", result.Points[1].Year, result.Points[1].ReportID)
	}

	var marginChange *ConclusionDTO
	for i := range result.Conclusions {
		if result.Conclusions[i].Code == "GM_CHANGE" {
			marginChange = &result.Conclusions[i]
		}
	}
	if marginChange == nil {
		t.Fatalf("missing GM_CHANGE in %+v", result.Conclusions)
	}
	if marginChange.Level != domain.LevelWarn {
		t.Errorf("GM_CHANGE level = %s, want warn", marginChange.Level)
	}
	if len(marginChange.Evidence) != 2 {
		t.Errorf("GM_CHANGE evidence = %d, want 2", len(marginChange.Evidence))
	}
}
