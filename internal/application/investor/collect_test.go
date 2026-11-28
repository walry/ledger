package investor

import (
	"context"
	"testing"
	"time"

	codomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/domain/report/reporttest"
)

// ---- 测试替身 ----

type fakeStockReports struct {
	reports []*reportdomain.Report
}

func (f fakeStockReports) ListByStock(context.Context, ddd.StockCode) ([]*reportdomain.Report, error) {
	return f.reports, nil
}

func (f fakeStockReports) ListStocks(context.Context) ([]reportdomain.StockRef, error) {
	return nil, nil
}

type fakeSnapshots struct {
	byID map[reportdomain.ReportId]*reportdomain.ReportSnapshot
}

func (f fakeSnapshots) Load(_ context.Context, id reportdomain.ReportId) (*reportdomain.ReportSnapshot, error) {
	if snap, ok := f.byID[id]; ok {
		return snap, nil
	}
	return reportdomain.NewReportSnapshot(id, "", 0, "", time.Time{}, nil, nil, nil), nil
}

// emptyCatalog 让指标只依赖注册表，不掺入覆盖率的科目清单。
type emptyCatalog struct{}

func (emptyCatalog) Accounts() []codomain.Account { return nil }
func (emptyCatalog) Lookup(string) (codomain.Account, bool) {
	return codomain.Account{}, false
}

// ---- 夹具 ----

func f64(v float64) *float64 { return &v }

// fyPeriod 造一个全年期间，id 需在每个快照内唯一。
func fyPeriod(t *testing.T, year int, id int64) reportdomain.Period {
	t.Helper()
	p, err := reportdomain.NewPeriod(
		year, 0,
		time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationFiscalYear,
	)
	if err != nil {
		t.Fatalf("NewPeriod fy %d: %v", year, err)
	}
	return p.WithID(id)
}

// ytdPeriod 造一个年初至 9 月底的累计期间，代表三季报。
func ytdPeriod(t *testing.T, year int, id int64) reportdomain.Period {
	t.Helper()
	p, err := reportdomain.NewPeriod(
		year, 0,
		time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(year, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationYTD,
	)
	if err != nil {
		t.Fatalf("NewPeriod ytd %d: %v", year, err)
	}
	return p.WithID(id)
}

func parsedReport(t *testing.T, id, name string, parsedAt time.Time) *reportdomain.Report {
	t.Helper()
	at := parsedAt
	rep, err := reportdomain.Rehydrate(
		reportdomain.NewReportId(id), ddd.OwnerID("owner-1"), name,
		reportdomain.Source{}, reportdomain.CompanyInfo{Currency: "CNY"},
		reportdomain.StatusParsed, nil, "", "",
		parsedAt.Add(-time.Hour), &at, nil,
	)
	if err != nil {
		t.Fatalf("Rehydrate %s: %v", id, err)
	}
	return rep
}

// incomeSnapshot 造一张利润表：收入、成本两行，单位万元。
func incomeSnapshot(t *testing.T, revenue, cost float64, cur, pri reportdomain.Period) *reportdomain.ReportSnapshot {
	t.Helper()
	return reporttest.Snapshot(t, reporttest.Statement{
		Kind:         reportdomain.StatementIncome,
		Unit:         "万元",
		SourcePeriod: cur.Label(),
		Current:      cur,
		Prior:        pri,
		Rows: []reporttest.Row{
			{Label: "营业收入", Code: "IS.REV.OPERATING", Current: f64(revenue), Prior: f64(revenue * 0.9)},
			{Label: "营业成本", Code: "IS.COST.OPERATING", Current: f64(cost), Prior: f64(cost * 0.9)},
		},
	})
}

func newCollector(t *testing.T, reports []*reportdomain.Report, snaps map[reportdomain.ReportId]*reportdomain.ReportSnapshot) *SeriesCollector {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	return NewSeriesCollector(
		fakeStockReports{reports: reports},
		fakeSnapshots{byID: snaps},
		emptyCatalog{},
		registry,
	)
}

func collect(t *testing.T, c *SeriesCollector) domain.Series {
	t.Helper()
	code, err := ddd.ParseStockCode("600519.SH")
	if err != nil {
		t.Fatalf("ParseStockCode: %v", err)
	}
	series, err := c.Collect(context.Background(), code, reportdomain.ScopeConsolidated)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	return series
}

// ---- 验收用例 ----

// 验收 1：三年报告 → 三个 fy 点，顺序与年份正确。
func TestCollectThreeAnnualReports(t *testing.T) {
	reports := []*reportdomain.Report{
		parsedReport(t, "rp-24", "2024.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)),
		parsedReport(t, "rp-23", "2023.pdf", time.Date(2024, 4, 1, 9, 0, 0, 0, time.UTC)),
		parsedReport(t, "rp-22", "2022.pdf", time.Date(2023, 4, 1, 9, 0, 0, 0, time.UTC)),
	}
	snaps := map[reportdomain.ReportId]*reportdomain.ReportSnapshot{
		"rp-24": incomeSnapshot(t, 2000, 1200, fyPeriod(t, 2024, 24), fyPeriod(t, 2023, 23)),
		"rp-23": incomeSnapshot(t, 1800, 1100, fyPeriod(t, 2023, 23), fyPeriod(t, 2022, 22)),
		"rp-22": incomeSnapshot(t, 1500, 900, fyPeriod(t, 2022, 22), fyPeriod(t, 2021, 21)),
	}
	series := collect(t, newCollector(t, reports, snaps))

	if len(series.Points) != 3 {
		t.Fatalf("points = %d, want 3: %+v", len(series.Points), series.Points)
	}
	wantYears := []int{2022, 2023, 2024}
	for i, point := range series.Points {
		if point.Year != wantYears[i] {
			t.Errorf("points[%d].Year = %d, want %d", i, point.Year, wantYears[i])
		}
		if point.Duration != domain.DurationFiscalYear {
			t.Errorf("points[%d].Duration = %s, want fy", i, point.Duration)
		}
		if !point.Healthy {
			t.Errorf("points[%d] healthy = false", i)
		}
	}
	if series.HasTrend() != true {
		t.Error("three years should have trend")
	}
	latest := series.Points[2]
	if got := latest.Indicators["GM"]; got.Status != domain.IndicatorOK || got.Value == nil || *got.Value != 40 {
		t.Errorf("GM(2024) = %+v, want ok 40", got)
	}
	if got := latest.Amounts["IS.REV.OPERATING"]; got != 2000*1e4 {
		t.Errorf("revenue(2024) = %v, want %v", got, 2000*1e4)
	}
	if series.Points[2].Restated {
		t.Error("no restatement should be flagged")
	}
}

// 验收 2：同年年报 + 季报并存 → 取年报，季报进 Excluded。
func TestCollectPrefersAnnualReport(t *testing.T) {
	annual := parsedReport(t, "rp-fy", "2024-annual.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	quarterly := parsedReport(t, "rp-q3", "2024-q3.pdf", time.Date(2024, 10, 25, 9, 0, 0, 0, time.UTC))
	snaps := map[reportdomain.ReportId]*reportdomain.ReportSnapshot{
		"rp-fy": incomeSnapshot(t, 2000, 1200, fyPeriod(t, 2024, 24), fyPeriod(t, 2023, 23)),
		"rp-q3": incomeSnapshot(t, 1500, 900, ytdPeriod(t, 2024, 34), ytdPeriod(t, 2023, 33)),
	}
	series := collect(t, newCollector(t, []*reportdomain.Report{quarterly, annual}, snaps))

	var got2024 *domain.Point
	for i := range series.Points {
		if series.Points[i].Year == 2024 {
			got2024 = &series.Points[i]
		}
	}
	if got2024 == nil {
		t.Fatal("missing 2024 point")
	}
	if got2024.Duration != domain.DurationFiscalYear || got2024.ReportID != "rp-fy" {
		t.Errorf("2024 point = %s/%s, want fy/rp-fy", got2024.Duration, got2024.ReportID)
	}
	if !hasExcluded(series.Excluded, "rp-q3", domain.ExcludeLowerGranularity) {
		t.Errorf("quarterly primary not excluded as lower_granularity: %+v", series.Excluded)
	}
	// 2023 同时有年报的对比列（fy）与季报的对比列（ytd），粒度更完整的 fy 胜出。
	if prior, ok := pointOfYear(series.Points, 2023); !ok || prior.Duration != domain.DurationFiscalYear {
		t.Errorf("2023 point = %+v, want fy", prior)
	}
}

// 验收 3：同一期间两份报告 → 取 parsedAt 更晚者，旧者让位并标 restated。
func TestCollectRestatement(t *testing.T) {
	older := parsedReport(t, "rp-old", "2023-original.pdf", time.Date(2024, 6, 1, 9, 0, 0, 0, time.UTC))
	newer := parsedReport(t, "rp-new", "2023-restated.pdf", time.Date(2024, 8, 1, 9, 0, 0, 0, time.UTC))
	snaps := map[reportdomain.ReportId]*reportdomain.ReportSnapshot{
		"rp-old": incomeSnapshot(t, 1000, 600, fyPeriod(t, 2023, 23), fyPeriod(t, 2022, 22)),
		"rp-new": incomeSnapshot(t, 1100, 600, fyPeriod(t, 2023, 23), fyPeriod(t, 2022, 22)),
	}
	series := collect(t, newCollector(t, []*reportdomain.Report{older, newer}, snaps))

	// 本期列只有 2023 一年，对比列的 2022 因此也算一个点；重述裁决看 2023 那一点。
	point, ok := pointOfYear(series.Points, 2023)
	if !ok {
		t.Fatalf("missing 2023 point: %+v", series.Points)
	}
	if len(series.Points) != 2 {
		t.Fatalf("points = %d, want 2 (2023 + 2022 对比列): %+v", len(series.Points), series.Points)
	}
	if point.ReportID != "rp-new" {
		t.Errorf("ReportID = %s, want rp-new (later parsedAt)", point.ReportID)
	}
	if !point.Restated {
		t.Error("Restated = false, want true")
	}
	if got := point.Amounts["IS.REV.OPERATING"]; got != 1100*1e4 {
		t.Errorf("revenue = %v, want %v (restated version)", got, 1100*1e4)
	}
	if !hasExcluded(series.Excluded, "rp-old", domain.ExcludeSuperseded) {
		t.Errorf("older report not excluded as superseded: %+v", series.Excluded)
	}
	if !hasWarning(series.Warnings, domain.WarningRestated) {
		t.Errorf("missing restated warning: %+v", series.Warnings)
	}
}

// 验收 4：勾稽失败的报告不参与趋势，出现在 Excluded。
func TestCollectExcludesUnhealthyReport(t *testing.T) {
	rep := parsedReport(t, "rp-bad", "2024-bad.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	snap := reporttest.Snapshot(t, reporttest.Statement{
		Kind:         reportdomain.StatementBalanceSheet,
		Unit:         "元",
		SourcePeriod: "2024-12-31",
		Current:      fyPeriod(t, 2024, 24),
		Prior:        fyPeriod(t, 2023, 23),
		Rows: []reporttest.Row{
			// 资产 1000 ≠ 负债和权益 900，C1 必然失败。
			{Label: "资产总计", Code: "BS.ASSET.TOTAL", Current: f64(1000), Prior: f64(900)},
			{Label: "负债和所有者权益总计", Code: "BS.LIAB_EQ.TOTAL", Current: f64(900), Prior: f64(900)},
		},
	})
	series := collect(t, newCollector(t, []*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-bad": snap}))

	if len(series.Points) != 0 {
		t.Fatalf("points = %d, want 0: %+v", len(series.Points), series.Points)
	}
	if !hasExcluded(series.Excluded, "rp-bad", domain.ExcludeUnhealthy) {
		t.Errorf("unhealthy report not excluded: %+v", series.Excluded)
	}
	if !hasWarning(series.Warnings, domain.WarningInsufficientHistory) {
		t.Errorf("missing insufficient_history warning: %+v", series.Warnings)
	}
}

// 验收 5：缺科目时指标保留 reason，不出现 0 或推测值。
func TestCollectKeepsMissingIndicatorReason(t *testing.T) {
	rep := parsedReport(t, "rp-24", "2024.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	snap := reporttest.Snapshot(t, reporttest.Statement{
		Kind:         reportdomain.StatementIncome,
		Unit:         "万元",
		SourcePeriod: "2024-12-31",
		Current:      fyPeriod(t, 2024, 24),
		Prior:        fyPeriod(t, 2023, 23),
		Rows: []reporttest.Row{
			// 只有收入，没有成本：毛利率算不出来。
			{Label: "营业收入", Code: "IS.REV.OPERATING", Current: f64(2000), Prior: f64(1800)},
		},
	})
	series := collect(t, newCollector(t, []*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-24": snap}))

	point, ok := pointOfYear(series.Points, 2024)
	if !ok {
		t.Fatalf("missing 2024 point: %+v", series.Points)
	}
	gm := point.Indicators["GM"]
	if gm.Status != domain.IndicatorMissing {
		t.Errorf("GM.Status = %s, want missing", gm.Status)
	}
	if gm.Value != nil {
		t.Errorf("GM.Value = %v, want nil (no guessing)", *gm.Value)
	}
	if gm.Reason != indicatordomain.ReasonMissingAccount {
		t.Errorf("GM.Reason = %q, want %q", gm.Reason, indicatordomain.ReasonMissingAccount)
	}
	if _, ok := point.Amounts["IS.COST.OPERATING"]; ok {
		t.Error("missing account should not appear in amounts")
	}
}

// 次点补齐：只有 2024 年报时，对比列仍可提供 2023 年的数字。
func TestCollectUsesComparativeColumn(t *testing.T) {
	rep := parsedReport(t, "rp-24", "2024.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	snap := incomeSnapshot(t, 2000, 1200, fyPeriod(t, 2024, 24), fyPeriod(t, 2023, 23))
	series := collect(t, newCollector(t, []*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-24": snap}))

	if len(series.Points) != 2 {
		t.Fatalf("points = %d, want 2: %+v", len(series.Points), series.Points)
	}
	prior := series.Points[0]
	if prior.Year != 2023 || prior.ReportID != "rp-24" {
		t.Fatalf("prior point = %d/%s, want 2023/rp-24", prior.Year, prior.ReportID)
	}
	if got := prior.Indicators["GM"]; got.Status != domain.IndicatorOK || got.Value == nil {
		t.Errorf("GM(2023 from comparative) = %+v, want a value", got)
	}
	// 对比列收入 = 2000 * 0.9 万元。
	if got := prior.Amounts["IS.REV.OPERATING"]; got != 1800*1e4 {
		t.Errorf("revenue(2023 comparative) = %v, want %v", got, 1800*1e4)
	}
}

// 币种不是人民币的报告整份排除，不做汇率折算。
func TestCollectExcludesForeignCurrency(t *testing.T) {
	rep := parsedReport(t, "rp-usd", "2024-usd.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	period := fyPeriod(t, 2024, 24)
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated,
		"利润表", "USD", "元", 1, "2024-12-31", nil,
		[]reportdomain.PeriodRef{reportdomain.RehydratePeriodRef(0, period)},
		nil, nil,
	)
	snap := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-usd"), reportdomain.NewRunId("run-usd"),
		1, "rule", time.Now(), []*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)
	series := collect(t, newCollector(t, []*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-usd": snap}))

	if len(series.Points) != 0 {
		t.Fatalf("points = %d, want 0", len(series.Points))
	}
	if !hasExcluded(series.Excluded, "rp-usd", domain.ExcludeCurrencyMismatch) {
		t.Errorf("foreign currency report not excluded: %+v", series.Excluded)
	}
}

// 只有一份报告时明确给出 insufficient_history，而不是让前端自己数。
func TestCollectWarnsInsufficientHistory(t *testing.T) {
	rep := parsedReport(t, "rp-24", "2024.pdf", time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC))
	snap := incomeSnapshot(t, 2000, 1200, fyPeriod(t, 2024, 24), fyPeriod(t, 2023, 23))
	// 把对比列去掉，只留一个期间。
	snap = reporttest.Snapshot(t, reporttest.Statement{
		Kind:         reportdomain.StatementIncome,
		Unit:         "万元",
		SourcePeriod: "2024-12-31",
		Current:      fyPeriod(t, 2024, 24),
		Prior:        fyPeriod(t, 2023, 23),
		Rows: []reporttest.Row{
			{Label: "营业收入", Code: "IS.REV.OPERATING", Current: f64(2000)},
			{Label: "营业成本", Code: "IS.COST.OPERATING", Current: f64(1200)},
		},
	})
	// Prior 没有事实，因而不是候选点。
	_ = snap
	series := collect(t, newCollector(t, []*reportdomain.Report{rep},
		map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-24": snap}))

	if len(series.Points) != 1 {
		t.Fatalf("points = %d, want 1", len(series.Points))
	}
	if !hasWarning(series.Warnings, domain.WarningInsufficientHistory) {
		t.Errorf("missing insufficient_history warning: %+v", series.Warnings)
	}
}

// ---- 断言辅助 ----

// pointOfYear 按年份取点：允许对比列补点后，点序不再是「一份报告一个点」。
func pointOfYear(points []domain.Point, year int) (domain.Point, bool) {
	for _, point := range points {
		if point.Year == year {
			return point, true
		}
	}
	return domain.Point{}, false
}

func hasExcluded(items []domain.ExcludedReport, reportID, reason string) bool {
	for _, item := range items {
		if item.ReportID == reportID && item.Reason == reason {
			return true
		}
	}
	return false
}

func hasWarning(items []domain.Warning, code string) bool {
	for _, item := range items {
		if item.Code == code {
			return true
		}
	}
	return false
}
