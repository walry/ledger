package investor

import (
	"math"
	"testing"
)

// ---- 夹具 ----

// peer 造一个行业成分；points 按期间升序。
func peer(code, name string, points ...Point) PeerSeries {
	return PeerSeries{StockCode: code, StockName: name, Points: points}
}

// peerWithROE 造一条只有 ROE 的单期样本。
func peerWithROE(code string, year int, roe float64) PeerSeries {
	return peer(code, code, testPoint(
		labelOf(year), year, nil, map[string]float64{"ROE": roe},
	))
}

func labelOf(year int) string {
	switch year {
	case 2021:
		return "2021-12-31"
	case 2022:
		return "2022-12-31"
	case 2023:
		return "2023-12-31"
	case 2024:
		return "2024-12-31"
	default:
		return ""
	}
}

func indicatorOf(t *testing.T, section CrossSection, code string) IndicatorCrossSection {
	t.Helper()
	for _, item := range section.Indicators {
		if item.Code == code {
			return item
		}
	}
	t.Fatalf("indicator %s not found in %+v", code, section.Indicators)
	return IndicatorCrossSection{}
}

func hasWarning(section CrossSection, code string) bool {
	for _, item := range section.Warnings {
		if item.Code == code {
			return true
		}
	}
	return false
}

func almostEqual(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// ---- 验收 1：样本 >= 5 输出分位与排名 ----

func TestBuildCrossSectionQuantilesAndRanking(t *testing.T) {
	peers := []PeerSeries{
		peerWithROE("600001.SH", 2024, 10),
		peerWithROE("600002.SH", 2024, 20),
		peerWithROE("600003.SH", 2024, 30),
		peerWithROE("600004.SH", 2024, 40),
		peerWithROE("600005.SH", 2024, 50),
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})

	if section.SampleSize != 5 {
		t.Fatalf("sampleSize = %d, want 5", section.SampleSize)
	}
	if section.Period != "2024-12-31" || section.Year != 2024 {
		t.Errorf("period = %s/%d, want 2024-12-31/2024", section.Period, section.Year)
	}
	if len(section.Warnings) != 0 {
		t.Errorf("warnings = %+v, want none", section.Warnings)
	}

	item := indicatorOf(t, section, "ROE")
	if item.Participants != 5 {
		t.Fatalf("participants = %d, want 5", item.Participants)
	}
	if item.Distribution == nil {
		t.Fatal("distribution is nil, want stats")
	}
	want := Distribution{Count: 5, Min: 10, P25: 20, Median: 30, P75: 40, Max: 50, Mean: 30}
	if *item.Distribution != want {
		t.Errorf("distribution = %+v, want %+v", *item.Distribution, want)
	}
	if len(item.Ranking) != 5 {
		t.Fatalf("ranking = %d, want 5", len(item.Ranking))
	}
	first := item.Ranking[0]
	if first.StockCode != "600005.SH" || first.Rank != 1 {
		t.Errorf("first = %+v, want 600005.SH rank 1", first)
	}
	if first.Percentile == nil || !almostEqual(*first.Percentile, 1) {
		t.Errorf("first percentile = %v, want 1", first.Percentile)
	}
	last := item.Ranking[4]
	if last.Rank != 5 || last.Percentile == nil || !almostEqual(*last.Percentile, 0) {
		t.Errorf("last = %+v, want rank 5 percentile 0", last)
	}
}

// ---- 验收 2：样本 < 5 输出警告，不给分位与排名 ----

func TestBuildCrossSectionInsufficientSamples(t *testing.T) {
	peers := []PeerSeries{
		peerWithROE("600001.SH", 2024, 10),
		peerWithROE("600002.SH", 2024, 20),
		peerWithROE("600003.SH", 2024, 30),
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})

	if section.SampleSize != 3 {
		t.Fatalf("sampleSize = %d, want 3", section.SampleSize)
	}
	if !hasWarning(section, WarningInsufficientSamples) {
		t.Fatalf("warnings = %+v, want %s", section.Warnings, WarningInsufficientSamples)
	}
	item := indicatorOf(t, section, "ROE")
	if item.Distribution != nil {
		t.Errorf("distribution = %+v, want nil", item.Distribution)
	}
	if len(item.Ranking) != 0 {
		t.Errorf("ranking = %+v, want empty", item.Ranking)
	}
	if item.Participants != 3 {
		t.Errorf("participants = %d, want 3", item.Participants)
	}
}

// ---- 验收 3：同值并列名次跳号 ----

func TestRankingCompetitionTies(t *testing.T) {
	items := []PeerRank{
		{StockCode: "A", Value: 50},
		{StockCode: "B", Value: 40},
		{StockCode: "C", Value: 40},
		{StockCode: "D", Value: 30},
		{StockCode: "E", Value: 20},
	}
	ranks := rankingOf(items)
	want := map[string]int{"A": 1, "B": 2, "C": 2, "D": 4, "E": 5}
	for _, item := range ranks {
		if item.Rank != want[item.StockCode] {
			t.Errorf("%s rank = %d, want %d", item.StockCode, item.Rank, want[item.StockCode])
		}
	}
	// 3,3,5 的经典场景：第三名并列时，下一个名次是 5。
	tied := []PeerRank{
		{StockCode: "A", Value: 30},
		{StockCode: "B", Value: 20},
		{StockCode: "C", Value: 10},
		{StockCode: "D", Value: 10},
		{StockCode: "E", Value: 5},
	}
	ranks = rankingOf(tied)
	if ranks[2].Rank != 3 || ranks[3].Rank != 3 || ranks[4].Rank != 5 {
		t.Errorf("tie ranks = %d,%d,%d, want 3,3,5", ranks[2].Rank, ranks[3].Rank, ranks[4].Rank)
	}
	if ranks[2].Percentile == nil || ranks[3].Percentile == nil {
		t.Fatal("tied percentile is nil")
	}
	if !almostEqual(*ranks[2].Percentile, *ranks[3].Percentile) {
		t.Errorf("tied percentiles differ: %v vs %v", *ranks[2].Percentile, *ranks[3].Percentile)
	}
}

// 单样本时 percentile 必须是 nil：0/0 没有约定值。
func TestRankingSingleSampleHasNoPercentile(t *testing.T) {
	ranks := rankingOf([]PeerRank{{StockCode: "A", Value: 1}})
	if len(ranks) != 1 {
		t.Fatalf("ranks = %d, want 1", len(ranks))
	}
	if ranks[0].Rank != 1 {
		t.Errorf("rank = %d, want 1", ranks[0].Rank)
	}
	if ranks[0].Percentile != nil {
		t.Errorf("percentile = %v, want nil", *ranks[0].Percentile)
	}
}

// ---- 验收 4：sampleSize + excluded == 登记数 ----

func TestCrossSectionAccounting(t *testing.T) {
	peers := []PeerSeries{
		peerWithROE("600001.SH", 2024, 10),
		peerWithROE("600002.SH", 2024, 12),
		peerWithROE("600003.SH", 2024, 14),
		peerWithROE("600004.SH", 2024, 16),
		// 有报告，但只覆盖 2023 年：missing_period。
		{StockCode: "600005.SH", StockName: "五号", Points: []Point{
			testPoint("2023-12-31", 2023, nil, map[string]float64{"ROE": 9}),
		}},
		// 一份报告都没有可用数据：沿用报告级原因。
		{StockCode: "600006.SH", StockName: "六号", Excluded: []ExcludedReport{
			{ReportID: "r1", Reason: ExcludeUnhealthy, Detail: "资产负债表不平"},
		}},
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})

	if section.SampleSize != 4 {
		t.Errorf("sampleSize = %d, want 4", section.SampleSize)
	}
	if len(section.Excluded) != 2 {
		t.Fatalf("excluded = %d (%+v), want 2", len(section.Excluded), section.Excluded)
	}
	if section.Registered() != len(peers) {
		t.Errorf("registered = %d, want %d", section.Registered(), len(peers))
	}
	if section.Excluded[0].StockCode != "600005.SH" || section.Excluded[0].Reason != ExcludeMissingPeriod {
		t.Errorf("excluded[0] = %+v, want 600005.SH/%s", section.Excluded[0], ExcludeMissingPeriod)
	}
	if section.Excluded[1].StockCode != "600006.SH" || section.Excluded[1].Reason != ExcludeUnhealthy {
		t.Errorf("excluded[1] = %+v, want 600006.SH/%s", section.Excluded[1], ExcludeUnhealthy)
	}
}

// 一份可用报告都没有时，标的级原因取最严重的那条。
func TestPeerExclusionPrefersSevereReason(t *testing.T) {
	peers := []PeerSeries{{
		StockCode: "600001.SH",
		Excluded: []ExcludedReport{
			{Reason: ExcludeNotParsed, Detail: "还在解析"},
			{Reason: ExcludeUnhealthy, Detail: "勾稽失败"},
			{Reason: ExcludeSuperseded, Detail: "被重述取代"},
		},
	}}
	section := BuildCrossSection(peers, "2024-12-31", nil)
	if len(section.Excluded) != 1 {
		t.Fatalf("excluded = %d, want 1", len(section.Excluded))
	}
	if section.Excluded[0].Reason != ExcludeUnhealthy {
		t.Errorf("reason = %s, want %s", section.Excluded[0].Reason, ExcludeUnhealthy)
	}
}

// 完全没传报告的标的也要出现在 excluded 里，否则登记数与样本数对不上。
func TestPeerExclusionNoReport(t *testing.T) {
	section := BuildCrossSection([]PeerSeries{{StockCode: "600001.SH"}}, "2024-12-31", nil)
	if len(section.Excluded) != 1 || section.Excluded[0].Reason != ExcludeNoReport {
		t.Fatalf("excluded = %+v, want one %s", section.Excluded, ExcludeNoReport)
	}
	if section.Registered() != 1 {
		t.Errorf("registered = %d, want 1", section.Registered())
	}
}

// ---- 验收 5：CR4/HHI 只对 fy 且成员 >= 5 ----

func TestConcentrationOnlyForFiscalYearWithEnoughMembers(t *testing.T) {
	revenue := func(code string, value float64) PeerSeries {
		return peer(code, code, testPoint(
			"2024-12-31", 2024,
			map[string]float64{AccountRevenue: value},
			map[string]float64{"ROE": 10},
		))
	}
	peers := []PeerSeries{
		revenue("600001.SH", 100),
		revenue("600002.SH", 200),
		revenue("600003.SH", 300),
		revenue("600004.SH", 400),
		revenue("600005.SH", 500),
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})

	if section.Scale == nil {
		t.Fatal("scale is nil, want sum")
	}
	if !almostEqual(section.Scale.Revenue, 1500) {
		t.Errorf("revenue = %v, want 1500", section.Scale.Revenue)
	}
	if section.Concentration == nil {
		t.Fatal("concentration is nil, want CR4/HHI")
	}
	// 前 4 名 = 500+400+300+200 = 1400 / 1500
	if !almostEqual(section.Concentration.CR4, 1400.0/1500.0) {
		t.Errorf("CR4 = %v, want %v", section.Concentration.CR4, 1400.0/1500.0)
	}
	// (1+4+9+16+25) / 225
	if !almostEqual(section.Concentration.HHI, 55.0/225.0) {
		t.Errorf("HHI = %v, want %v", section.Concentration.HHI, 55.0/225.0)
	}
	if section.Concentration.Members != 5 {
		t.Errorf("members = %d, want 5", section.Concentration.Members)
	}
}

func TestConcentrationSkippedForInterimAndSmallSamples(t *testing.T) {
	interim := func(code string, value float64) PeerSeries {
		point := testPoint("2024-09-30", 2024, map[string]float64{AccountRevenue: value},
			map[string]float64{"ROE": 10})
		point.Duration = DurationQuarter
		return peer(code, code, point)
	}
	peers := []PeerSeries{
		interim("600001.SH", 100), interim("600002.SH", 200), interim("600003.SH", 300),
		interim("600004.SH", 400), interim("600005.SH", 500),
	}
	section := BuildCrossSection(peers, "2024-09-30", []string{"ROE"})
	if section.SampleSize != 5 {
		t.Fatalf("sampleSize = %d, want 5", section.SampleSize)
	}
	if section.Scale != nil || section.Concentration != nil {
		t.Errorf("scale/concentration = %+v/%+v, want nil for interim",
			section.Scale, section.Concentration)
	}

	// 年报但只有 4 家有营收 → 不计算集中度（规模仍汇总）。
	small := []PeerSeries{
		peer("A", "A", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 1}, map[string]float64{"ROE": 1})),
		peer("B", "B", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 2}, map[string]float64{"ROE": 2})),
		peer("C", "C", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 3}, map[string]float64{"ROE": 3})),
		peer("D", "D", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 4}, map[string]float64{"ROE": 4})),
	}
	section = BuildCrossSection(small, "2024-12-31", []string{"ROE"})
	if section.Concentration != nil {
		t.Errorf("concentration = %+v, want nil for < %d members", section.Concentration, MinPeerSamples)
	}
	if section.Scale == nil || !almostEqual(section.Scale.Revenue, 10) {
		t.Errorf("scale = %+v, want revenue 10", section.Scale)
	}
}

// 负营收/零营收不进入集中度分母，但仍在规模合计里。
func TestConcentrationIgnoresNonPositiveRevenue(t *testing.T) {
	makePeer := func(code string, revenue float64) PeerSeries {
		return peer(code, code, testPoint("2024-12-31", 2024,
			map[string]float64{AccountRevenue: revenue}, nil))
	}
	peers := []PeerSeries{
		makePeer("A", 100), makePeer("B", 100), makePeer("C", 100),
		makePeer("D", 100), makePeer("E", 100), makePeer("F", 0),
	}
	section := BuildCrossSection(peers, "2024-12-31", nil)
	if section.Scale == nil || !almostEqual(section.Scale.Revenue, 500) {
		t.Errorf("scale = %+v, want 500", section.Scale)
	}
	if section.Concentration == nil {
		t.Fatal("concentration is nil, want computed from 5 positive members")
	}
	if section.Concentration.Members != 5 {
		t.Errorf("members = %d, want 5", section.Concentration.Members)
	}
	if !almostEqual(section.Concentration.CR4, 0.8) {
		t.Errorf("CR4 = %v, want 0.8", section.Concentration.CR4)
	}
}

// ---- 期间选择 ----

func TestSelectCrossSectionPeriodTakesMode(t *testing.T) {
	peers := []PeerSeries{
		peer("A", "A", testPoint("2023-12-31", 2023, nil, nil), testPoint("2024-12-31", 2024, nil, nil)),
		peer("B", "B", testPoint("2023-12-31", 2023, nil, nil), testPoint("2024-12-31", 2024, nil, nil)),
		peer("C", "C", testPoint("2024-12-31", 2024, nil, nil)),
		peer("D", "D", testPoint("2023-12-31", 2023, nil, nil)),
	}
	if got := SelectCrossSectionPeriod(peers); got != "2024-12-31" {
		t.Errorf("period = %s, want 2024-12-31 (mode)", got)
	}
}

func TestSelectCrossSectionPeriodTieTakesLater(t *testing.T) {
	peers := []PeerSeries{
		peer("A", "A", testPoint("2023-12-31", 2023, nil, nil)),
		peer("B", "B", testPoint("2024-12-31", 2024, nil, nil)),
	}
	if got := SelectCrossSectionPeriod(peers); got != "2024-12-31" {
		t.Errorf("period = %s, want 2024-12-31 (tie -> later)", got)
	}
}

// 季报不参与默认期间选择，否则整个行业会被拖到一个只有单季数据的日期。
func TestSelectCrossSectionPeriodIgnoresInterim(t *testing.T) {
	point := testPoint("2024-09-30", 2024, nil, nil)
	point.Duration = DurationQuarter
	peers := []PeerSeries{
		peer("A", "A", testPoint("2023-12-31", 2023, nil, nil)),
		peer("B", "B", point),
	}
	if got := SelectCrossSectionPeriod(peers); got != "2023-12-31" {
		t.Errorf("period = %s, want 2023-12-31", got)
	}
}

// ---- 趋势 ----

func TestIndustryTrendUsesMedianAndCountsMembers(t *testing.T) {
	peers := []PeerSeries{
		peer("A", "A",
			testPoint("2023-12-31", 2023, nil, map[string]float64{"ROE": 10}),
			testPoint("2024-12-31", 2024, nil, map[string]float64{"ROE": 12})),
		peer("B", "B",
			testPoint("2023-12-31", 2023, nil, map[string]float64{"ROE": 20}),
			testPoint("2024-12-31", 2024, nil, map[string]float64{"ROE": 20})),
		peer("C", "C",
			testPoint("2024-12-31", 2024, nil, map[string]float64{"ROE": 100})),
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})
	if len(section.Trend) != 2 {
		t.Fatalf("trend = %+v, want 2 periods", section.Trend)
	}
	if section.Trend[0].Year != 2023 || section.Trend[0].Members != 2 {
		t.Errorf("2023 trend = %+v, want members 2", section.Trend[0])
	}
	if !almostEqual(section.Trend[0].Medians["ROE"], 15) {
		t.Errorf("2023 median = %v, want 15", section.Trend[0].Medians["ROE"])
	}
	if section.Trend[1].Members != 3 {
		t.Errorf("2024 members = %d, want 3", section.Trend[1].Members)
	}
	// 三个值 12/20/100 的中位数是 20，均值 44——这正是用中位数的原因。
	if !almostEqual(section.Trend[1].Medians["ROE"], 20) {
		t.Errorf("2024 median = %v, want 20", section.Trend[1].Medians["ROE"])
	}
}

func TestIndustryTrendSkipsInterim(t *testing.T) {
	interim := testPoint("2024-09-30", 2024, nil, map[string]float64{"ROE": 99})
	interim.Duration = DurationQuarter
	peers := []PeerSeries{peer("A", "A", testPoint("2024-12-31", 2024, nil,
		map[string]float64{"ROE": 10}), interim)}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE"})
	if len(section.Trend) != 1 || section.Trend[0].Label != "2024-12-31" {
		t.Fatalf("trend = %+v, want only the fy point", section.Trend)
	}
}

// ---- 指标缺失不影响其它指标 ----

func TestMissingIndicatorKeepsPeerInOtherDistributions(t *testing.T) {
	peers := []PeerSeries{
		peer("A", "A", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 100},
			map[string]float64{"ROE": 10})),
		peer("B", "B", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 200},
			map[string]float64{"ROE": 20})),
		peer("C", "C", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 300},
			map[string]float64{"ROE": 30})),
		peer("D", "D", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 400},
			map[string]float64{"ROE": 40})),
		peer("E", "E", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 500},
			map[string]float64{"ROE": 50})),
		// 第六家没有 ROE（例如缺净资产），但营收参与集中度。
		peer("F", "F", testPoint("2024-12-31", 2024, map[string]float64{AccountRevenue: 600},
			map[string]float64{"GM": 30})),
	}
	section := BuildCrossSection(peers, "2024-12-31", []string{"ROE", "GM"})
	if section.SampleSize != 6 {
		t.Fatalf("sampleSize = %d, want 6", section.SampleSize)
	}
	roe := indicatorOf(t, section, "ROE")
	if roe.Participants != 5 {
		t.Errorf("ROE participants = %d, want 5", roe.Participants)
	}
	if roe.Distribution == nil {
		t.Fatal("ROE distribution is nil, want stats from 5 participants")
	}
	gm := indicatorOf(t, section, "GM")
	if gm.Participants != 1 || gm.Distribution != nil {
		t.Errorf("GM = %+v, want 1 participant and no distribution", gm)
	}
	// 只有 GM、没有 ROE 的 F 仍然计入行业规模。
	if section.Scale == nil || !almostEqual(section.Scale.Revenue, 2100) {
		t.Errorf("scale = %+v, want revenue 2100", section.Scale)
	}
}
