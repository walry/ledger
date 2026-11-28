package investor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/walry/ledger/pkg/clock"

	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ---- 行业取数的测试替身 ----

// industryStockRepo 按 IndustryCodes 过滤，模拟真实的 StockRepository.List。
// 过滤条件本身就是被测试的一部分：漏掉子行业或忘记套 user_id，
// 都会在这里表现为成员数不符。
type industryStockRepo struct {
	stocks []*domain.Stock
}

func (f industryStockRepo) Save(context.Context, *domain.Stock) error { return nil }

func (f industryStockRepo) FindByCode(context.Context, ddd.StockCode) (*domain.Stock, error) {
	return nil, domain.ErrNotFound
}

func (f industryStockRepo) List(_ context.Context, q domain.StockQuery) ([]*domain.Stock, int64, error) {
	if len(q.IndustryCodes) == 0 {
		return f.stocks, int64(len(f.stocks)), nil
	}
	want := make(map[string]bool, len(q.IndustryCodes))
	for _, code := range q.IndustryCodes {
		want[code] = true
	}
	var out []*domain.Stock
	for _, stock := range f.stocks {
		if want[stock.IndustryCode()] {
			out = append(out, stock)
		}
	}
	return out, int64(len(out)), nil
}

func (f industryStockRepo) ListCodes(context.Context) ([]ddd.StockCode, error) { return nil, nil }

func (f industryStockRepo) CountByIndustry(context.Context) (map[string]int, error) {
	return nil, nil
}

func (f industryStockRepo) DeleteByCode(context.Context, ddd.StockCode) error { return nil }

// industryDict 是一个行业树：List 必须返回全部节点，递归子行业才走得通。
type industryDict struct {
	items map[string]domain.Industry
}

func (f industryDict) List(context.Context) ([]domain.Industry, error) {
	out := make([]domain.Industry, 0, len(f.items))
	for _, item := range f.items {
		out = append(out, item)
	}
	return out, nil
}

func (f industryDict) Find(_ context.Context, code string) (domain.Industry, error) {
	if item, ok := f.items[code]; ok {
		return item, nil
	}
	return domain.Industry{}, domain.ErrIndustryNotFound
}

func (f industryDict) Save(context.Context, *domain.Industry) error { return nil }

// stockReportsByCode 让每只标的有各自的报告清单。
type stockReportsByCode map[ddd.StockCode][]*reportdomain.Report

func (f stockReportsByCode) ListByStock(_ context.Context, code ddd.StockCode) ([]*reportdomain.Report, error) {
	return f[code], nil
}

func (f stockReportsByCode) ListStocks(context.Context) ([]reportdomain.StockRef, error) {
	return nil, nil
}

// ---- 行业夹具 ----

func industryStock(t *testing.T, code, name, industry string) *domain.Stock {
	t.Helper()
	parsed, err := ddd.ParseStockCode(code)
	if err != nil {
		t.Fatalf("ParseStockCode %s: %v", code, err)
	}
	at := time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)
	return domain.RehydrateStock(
		domain.NewStockId("st-"+code), ddd.OwnerID("owner-1"), parsed,
		name, industry, "CNY", nil, at, at,
	)
}

// industryPeer 描述一只标的的年报：毛利率由 cost 比例决定，收入决定规模与排名。
type industryPeer struct {
	code    string
	name    string
	year    int
	revenue float64 // 万元
	cost    float64 // 万元
}

// industryFixtureSet 是一套完整的行业数据：标的仓储、行业字典、取数器。
type industryFixtureSet struct {
	stocks    industryStockRepo
	dict      industryDict
	collector *IndustryCollector
}

// industryFixture 按 peers 造出标的、报告、快照，返回可直接驱动行业取数的四件套。
func industryFixture(t *testing.T, industry string, peers []industryPeer) industryFixtureSet {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}

	stocks := make([]*domain.Stock, 0, len(peers))
	reports := stockReportsByCode{}
	snaps := map[reportdomain.ReportId]*reportdomain.ReportSnapshot{}
	for i, peer := range peers {
		stock := industryStock(t, peer.code, peer.name, industry)
		stocks = append(stocks, stock)
		if peer.year == 0 {
			continue // 没有报告：用于验证 no_report 排除
		}
		id := reportdomain.NewReportId("rp-" + peer.code)
		reports[stock.Code()] = []*reportdomain.Report{
			parsedReport(t, string(id), peer.code+".pdf", time.Date(peer.year+1, 4, 1, 9, 0, 0, 0, time.UTC)),
		}
		snaps[id] = incomeSnapshot(t, peer.revenue, peer.cost,
			fyPeriod(t, peer.year, int64(100+i)), fyPeriod(t, peer.year-1, int64(200+i)))
	}

	series := NewSeriesCollector(reports, fakeSnapshots{byID: snaps}, emptyCatalog{}, registry)
	repo := industryStockRepo{stocks: stocks}
	dict := industryDict{items: map[string]domain.Industry{
		industry: {Code: industry, Name: "食品饮料"},
	}}
	return industryFixtureSet{stocks: repo, dict: dict, collector: NewIndustryCollector(repo, dict, series)}
}

// fivePeers 是验收用的标准样本：毛利率 50%/45%/40%/35%/30%，收入递增。
func fivePeers() []industryPeer {
	return []industryPeer{
		{code: "600001.SH", name: "甲公司", year: 2024, revenue: 1000, cost: 500},
		{code: "600002.SH", name: "乙公司", year: 2024, revenue: 2000, cost: 1100},
		{code: "600003.SH", name: "丙公司", year: 2024, revenue: 3000, cost: 1800},
		{code: "600004.SH", name: "丁公司", year: 2024, revenue: 4000, cost: 2600},
		{code: "600005.SH", name: "戊公司", year: 2024, revenue: 5000, cost: 3500},
	}
}

// ---- 验收用例 ----

// 验收 1：样本 ≥ 5 → 输出中位数与 P25/P75、排名、百分位。
// 数据本身来自真实快照，保证概览页和个股页用的是同一套指标。
func TestIndustryOverviewWithEnoughSamples(t *testing.T) {
	fixture := industryFixture(t, "SW.801120", fivePeers())
	uc := NewIndustryOverviewUseCase(fixture.collector)

	res, err := uc.Execute(context.Background(), IndustryOverviewCommand{IndustryCode: "SW.801120"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	section := res.CrossSection
	if section.Period != "FY2024" || section.Duration != domain.DurationFiscalYear {
		t.Fatalf("period = %q/%q", section.Period, section.Duration)
	}
	if section.SampleSize != 5 || section.Registered != 5 || res.Candidates != 5 {
		t.Fatalf("sampleSize/registered/candidates = %d/%d/%d", section.SampleSize, section.Registered, res.Candidates)
	}
	if len(section.Excluded) != 0 {
		t.Fatalf("excluded = %+v", section.Excluded)
	}

	gm := crossSectionIndicator(t, section, "GM")
	if gm.Participants != 5 {
		t.Fatalf("GM participants = %d", gm.Participants)
	}
	if gm.Distribution == nil {
		t.Fatal("样本 5 家必须有分位")
	}
	// 毛利率 50/45/40/35/30 → 中位数 40，P25 35，P75 45（线性插值）。
	if !almost(gm.Distribution.Median, 40) || !almost(gm.Distribution.P25, 35) || !almost(gm.Distribution.P75, 45) {
		t.Fatalf("GM distribution = %+v", *gm.Distribution)
	}
	if len(gm.Ranking) != 5 {
		t.Fatalf("ranking = %d 条", len(gm.Ranking))
	}
	if gm.Ranking[0].StockCode != "600001.SH" || gm.Ranking[0].Rank != 1 {
		t.Fatalf("榜首 = %+v", gm.Ranking[0])
	}
	if gm.Ranking[0].Percentile == nil || !almost(*gm.Ranking[0].Percentile, 1) {
		t.Fatalf("榜首 percentile = %v", gm.Ranking[0].Percentile)
	}
	if gm.Ranking[4].Percentile == nil || !almost(*gm.Ranking[4].Percentile, 0) {
		t.Fatalf("末位 percentile = %v", gm.Ranking[4].Percentile)
	}

	// 验收 5：fy 且成员 ≥ 5 → 规模与集中度都有值。
	if section.Scale == nil || section.Concentration == nil {
		t.Fatalf("scale/concentration = %v/%v", section.Scale, section.Concentration)
	}
	if section.Concentration.Members != 5 {
		t.Fatalf("concentration members = %d", section.Concentration.Members)
	}
	// 年报的对比列会补出上一年的点，所以趋势是 FY2023 + FY2024 两点。
	if len(section.Trend) != 2 || section.Trend[1].Label != "FY2024" {
		t.Fatalf("trend = %+v", section.Trend)
	}
	for _, point := range section.Trend {
		if point.Members != 5 {
			t.Fatalf("%s 成员数 = %d, want 5", point.Label, point.Members)
		}
	}
}

// 验收 2 + 4：样本不足时不输出分位，且 sampleSize + excluded == 登记数。
// 排除原因必须是机器可读的：no_report / missing_period 各自对得上号。
func TestIndustryOverviewInsufficientSamples(t *testing.T) {
	peers := []industryPeer{
		{code: "600001.SH", name: "甲公司", year: 2024, revenue: 1000, cost: 500},
		{code: "600002.SH", name: "乙公司", year: 2024, revenue: 2000, cost: 1100},
		{code: "600003.SH", name: "丙公司", year: 2024, revenue: 3000, cost: 1800},
		// 只有 2023 年报：横截面选 2024 时它不参与。
		{code: "600004.SH", name: "丁公司", year: 2023, revenue: 4000, cost: 2600},
		// 一家报告都没登记。
		{code: "600005.SH", name: "戊公司", year: 0},
	}
	fixture := industryFixture(t, "SW.801120", peers)
	res, err := NewIndustryOverviewUseCase(fixture.collector).
		Execute(context.Background(), IndustryOverviewCommand{IndustryCode: "SW.801120"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	section := res.CrossSection
	if section.SampleSize != 3 || section.Registered != 5 || len(section.Excluded) != 2 {
		t.Fatalf("sampleSize/registered/excluded = %d/%d/%d", section.SampleSize, section.Registered, len(section.Excluded))
	}
	if got := section.SampleSize + len(section.Excluded); got != res.Candidates {
		t.Fatalf("sampleSize + excluded = %d, candidates = %d", got, res.Candidates)
	}
	wantReason := map[string]string{"600004.SH": domain.ExcludeMissingPeriod, "600005.SH": domain.ExcludeNoReport}
	for _, excluded := range section.Excluded {
		if excluded.Reason != wantReason[excluded.StockCode] {
			t.Errorf("%s 排除原因 = %q, want %q", excluded.StockCode, excluded.Reason, wantReason[excluded.StockCode])
		}
	}
	if !hasInsufficientWarning(section.Warnings) {
		t.Fatalf("warnings = %+v", section.Warnings)
	}
	for _, item := range section.Indicators {
		if item.Distribution != nil {
			t.Fatalf("%s 样本不足却输出了分位", item.Code)
		}
		if len(item.Ranking) != 0 {
			t.Fatalf("%s 样本不足却输出了排名", item.Code)
		}
	}
	// 规模是三张表的求和，没有样本门槛；集中度依赖份额，样本不足时没有意义。
	if section.Concentration != nil {
		t.Fatalf("样本不足不应输出集中度：%+v", *section.Concentration)
	}
}

// 子行业的标的必须算进父行业：分组页的成员数少了，用户会以为没登记。
func TestIndustryCollectorIncludesSubIndustry(t *testing.T) {
	base := industryFixture(t, "SW.801120", fivePeers())
	dict := industryDict{items: map[string]domain.Industry{
		"SW.801120": {Code: "SW.801120", Name: "食品饮料"},
		"SW.801121": {Code: "SW.801121", Name: "白酒", ParentCode: "SW.801120"},
		"SW.801130": {Code: "SW.801130", Name: "银行"},
	}}
	res, err := NewIndustryOverviewUseCase(
		NewIndustryCollector(
			industryStockRepo{stocks: []*domain.Stock{
				industryStock(t, "600001.SH", "甲公司", "SW.801120"),
				industryStock(t, "600002.SH", "乙公司", "SW.801121"),
				industryStock(t, "600003.SH", "丙公司", "SW.801130"),
			}},
			dict, base.collector.series,
		),
	).Execute(context.Background(), IndustryOverviewCommand{IndustryCode: "SW.801120"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Candidates != 2 {
		t.Fatalf("candidates = %d, want 2（父行业 + 子行业，不含其他行业）", res.Candidates)
	}
}

// 行业代码不存在时返回 ErrIndustryNotFound，而不是一个空横截面。
func TestIndustryOverviewUnknownIndustry(t *testing.T) {
	fixture := industryFixture(t, "SW.801120", fivePeers())
	_, err := NewIndustryOverviewUseCase(fixture.collector).
		Execute(context.Background(), IndustryOverviewCommand{IndustryCode: "SW.999999"})
	if err != domain.ErrIndustryNotFound {
		t.Fatalf("err = %v, want ErrIndustryNotFound", err)
	}
}

// ---- 行业产物 ----

// 行业提交必须走横截面分支：subject 是行业代码、payload 里是 CrossSection，
// 而不是把行业代码当股票代码跑出一份空的个股序列。
func TestSubmitIndustryAnalysisCreatesArtifact(t *testing.T) {
	fixture := industryFixture(t, "SW.801120", fivePeers())
	runs := &fakeRuns{}
	uc := NewSubmitAnalysisUseCase(
		fixture.stocks, fixture.dict, fixture.collector.series, fixture.collector,
		runs, &seqIDs{}, clock.Fixed(analysisNow),
	)

	res, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Kind: "industry", Subject: "SW.801120"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Kind != string(domain.KindIndustry) || res.Subject != "SW.801120" || res.Revision != 1 {
		t.Fatalf("result = %+v", res)
	}
	run, err := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(res.AnalysisID))
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	payload := run.Payload()
	if payload.Kind != domain.KindIndustry || payload.Subject != "SW.801120" || payload.SubjectName != "食品饮料" {
		t.Fatalf("payload = %+v", payload)
	}
	if payload.CrossSection == nil || payload.CrossSection.SampleSize != 5 {
		t.Fatalf("crossSection = %+v", payload.CrossSection)
	}
	if len(payload.Points) != 0 {
		t.Fatalf("行业产物不应带期间序列：%+v", payload.Points)
	}
	if payload.IsEmpty() {
		t.Fatal("有样本的行业产物不能判定为空")
	}

	// 同一份数据再提交一次：命中指纹，不新占一个 revision。
	// 复用的前提是前一版已经 succeeded——未完成的产物还不能证明这个结论。
	markSucceeded(t, runs, res.AnalysisID)
	again, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Kind: "industry", Subject: "SW.801120"})
	if err != nil {
		t.Fatalf("Execute again: %v", err)
	}
	if !again.Reused || again.AnalysisID != res.AnalysisID || again.Fingerprint != res.Fingerprint {
		t.Fatalf("reuse = %+v, first = %+v", again, res)
	}
}

// 行业没有有效样本时不能生成产物：空横截面会被读成「这个行业没有问题」。
func TestSubmitIndustryWithoutSamplesFails(t *testing.T) {
	fixture := industryFixture(t, "SW.801120", []industryPeer{
		{code: "600001.SH", name: "甲公司", year: 0},
	})
	uc := NewSubmitAnalysisUseCase(
		fixture.stocks, fixture.dict, fixture.collector.series, fixture.collector,
		&fakeRuns{}, &seqIDs{}, clock.Fixed(analysisNow),
	)
	_, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Kind: "industry", Subject: "SW.801120"})
	if !errors.Is(err, ErrAnalysisNoData) {
		t.Fatalf("err = %v, want ErrAnalysisNoData", err)
	}
}

// ---- 工具 ----

func crossSectionIndicator(t *testing.T, section CrossSectionDTO, code string) IndicatorDistributionDTO {
	t.Helper()
	for _, item := range section.Indicators {
		if item.Code == code {
			return item
		}
	}
	t.Fatalf("横截面里没有指标 %s", code)
	return IndicatorDistributionDTO{}
}

func hasInsufficientWarning(warnings []WarningDTO) bool {
	for _, w := range warnings {
		if w.Code == domain.WarningInsufficientSamples {
			return true
		}
	}
	return false
}

func almost(got, want float64) bool { return got-want < 1e-9 && want-got < 1e-9 }
