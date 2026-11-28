package investor

import (
	"encoding/json"
	"strings"
	"testing"
)

// ---- 夹具 ----

// testPoint 造一个序列点；indicators 只放有值的指标（missing 的本来就不该参与判断）。
func testPoint(label string, year int, amounts, indicators map[string]float64) Point {
	point := Point{Label: label, Year: year, Duration: DurationFiscalYear, Healthy: true}
	if len(amounts) > 0 {
		point.Amounts = amounts
	}
	if len(indicators) > 0 {
		point.Indicators = make(map[string]IndicatorValue, len(indicators))
		for code, value := range indicators {
			v := value
			point.Indicators[code] = IndicatorValue{Value: &v, Status: IndicatorOK}
		}
	}
	return point
}

func findConclusion(list []Conclusion, code string) (Conclusion, bool) {
	for _, item := range list {
		if item.Code == code {
			return item, true
		}
	}
	return Conclusion{}, false
}

// ---- 趋势 ----

// 三年以上才给 CAGR；跨度按年份差算，不是按点数算。
func TestAnalyzeRevenueCAGR(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2021-12-31", 2021, map[string]float64{"IS.REV.OPERATING": 100}, nil),
		testPoint("2022-12-31", 2022, map[string]float64{"IS.REV.OPERATING": 110}, nil),
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 121}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 133.1}, nil),
	}}

	item, ok := findConclusion(Analyze(series), "REV_CAGR")
	if !ok {
		t.Fatal("missing REV_CAGR")
	}
	if item.Level != LevelInfo {
		t.Errorf("level = %s, want info", item.Level)
	}
	if !strings.Contains(item.Message, "10.0%") {
		t.Errorf("message = %q, want 10.0%%", item.Message)
	}
	if len(item.Evidence) != 2 {
		t.Fatalf("evidence = %d, want 2", len(item.Evidence))
	}
	if item.Evidence[0].Source != EvidenceAccount || item.Evidence[0].Code != "IS.REV.OPERATING" {
		t.Errorf("evidence[0] = %+v, want account evidence", item.Evidence[0])
	}
	if item.Evidence[1].Value == nil || *item.Evidence[1].Value != 133.1 {
		t.Errorf("evidence[1].Value = %v, want 133.1", item.Evidence[1].Value)
	}
}

// 跨度不足三年不给 CAGR：两年只有同比，没有「复合」。
func TestAnalyzeNoCAGRWithinTwoYears(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 100}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 130}, nil),
	}}

	for _, item := range Analyze(series) {
		if item.Code == "REV_CAGR" || item.Code == "NP_CAGR" {
			t.Errorf("unexpected %s with 1-year span", item.Code)
		}
	}
}

// 负基数不算增速：数学上能开方，经济上没有意义。
func TestAnalyzeNoCAGRFromNegativeBase(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2021-12-31", 2021, map[string]float64{"IS.PROFIT.NET": -50}, nil),
		testPoint("2022-12-31", 2022, map[string]float64{"IS.PROFIT.NET": 10}, nil),
		testPoint("2023-12-31", 2023, map[string]float64{"IS.PROFIT.NET": 20}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.PROFIT.NET": 30}, nil),
	}}

	if _, ok := findConclusion(Analyze(series), "NP_CAGR"); ok {
		t.Error("NP_CAGR should not be given for a negative starting base")
	}
}

// 连续下降两期即提示，方向写进 code 里，前端不必解析中文。
func TestAnalyzeConsecutiveDecrease(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2021-12-31", 2021, map[string]float64{"IS.REV.OPERATING": 100}, nil),
		testPoint("2022-12-31", 2022, map[string]float64{"IS.REV.OPERATING": 120}, nil),
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 110}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 100}, nil),
	}}

	item, ok := findConclusion(Analyze(series), "REV_CONSECUTIVE_DOWN")
	if !ok {
		t.Fatal("missing REV_CONSECUTIVE_DOWN")
	}
	if item.Level != LevelWarn {
		t.Errorf("level = %s, want warn", item.Level)
	}
	if len(item.Evidence) != 3 {
		t.Errorf("evidence = %d, want 3 (两段变化三个点)", len(item.Evidence))
	}
}

// 科目中间缺一期就断开：缺值不等于 0，跨过缺口比较会把「没披露」读成变化。
func TestAnalyzeStreakBreaksOnMissingAccount(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2021-12-31", 2021, map[string]float64{"IS.REV.OPERATING": 100}, nil),
		testPoint("2022-12-31", 2022, map[string]float64{"IS.COST.OPERATING": 80}, nil),
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 90}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 80}, nil),
	}}

	// 跳过 2022 会得到 100→90→80 两段下降，那是把「没披露」当成数据点。
	// 正确行为是缺口之后只剩 90→80 一段，不足以称「连续」。
	if item, ok := findConclusion(Analyze(series), "REV_CONSECUTIVE_DOWN"); ok {
		t.Errorf("streak should break at the gap, got %+v", item.Evidence)
	}
}

// ROE 用中位数，避免单年减值把均值拽走。
func TestAnalyzeROEMedian(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2022-12-31", 2022, nil, map[string]float64{"ROE": 10}),
		testPoint("2023-12-31", 2023, nil, map[string]float64{"ROE": 30}),
		testPoint("2024-12-31", 2024, nil, map[string]float64{"ROE": 12}),
	}}

	item, ok := findConclusion(Analyze(series), "ROE_MEDIAN")
	if !ok {
		t.Fatal("missing ROE_MEDIAN")
	}
	if !strings.Contains(item.Message, "12.0%") {
		t.Errorf("message = %q, want median 12.0%%", item.Message)
	}
	if !strings.Contains(item.Message, "相当") {
		t.Errorf("message = %q, want 最新与中位数相当", item.Message)
	}
}

// ---- 质量 ----

// 净现比三档：>=1 正常、<1 提示、<0.5 风险。
func TestAnalyzeOcfNiLevels(t *testing.T) {
	cases := []struct {
		value float64
		level string
	}{
		{1.4, LevelInfo},
		{0.8, LevelWarn},
		{0.3, LevelRisk},
	}
	for _, tc := range cases {
		series := Series{Points: []Point{
			testPoint("2024-12-31", 2024, nil, map[string]float64{"OCF_NI": tc.value}),
		}}
		item, ok := findConclusion(Analyze(series), "OCF_NI")
		if !ok {
			t.Fatalf("value %v: missing OCF_NI", tc.value)
		}
		if item.Level != tc.level {
			t.Errorf("value %v: level = %s, want %s", tc.value, item.Level, tc.level)
		}
		if len(item.Evidence) != 1 || item.Evidence[0].Source != EvidenceIndicator {
			t.Errorf("value %v: evidence = %+v", tc.value, item.Evidence)
		}
	}
}

// 毛利率下降按百分点算，资产负债率上升同理；临界值以内只陈述不告警。
func TestAnalyzeMarginAndLeverageChanges(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2023-12-31", 2023, nil, map[string]float64{"GM": 40, "DEBT_RATIO": 40}),
		testPoint("2024-12-31", 2024, nil, map[string]float64{"GM": 36, "DEBT_RATIO": 44}),
	}}

	all := Analyze(series)
	gm, ok := findConclusion(all, "GM_CHANGE")
	if !ok {
		t.Fatal("missing GM_CHANGE")
	}
	if gm.Level != LevelWarn {
		t.Errorf("GM_CHANGE level = %s, want warn (掉 4 个百分点)", gm.Level)
	}
	if !strings.Contains(gm.Message, "4.0 个百分点") {
		t.Errorf("GM_CHANGE message = %q", gm.Message)
	}
	debt, ok := findConclusion(all, "DEBT_RATIO_CHANGE")
	if !ok {
		t.Fatal("missing DEBT_RATIO_CHANGE")
	}
	if debt.Level != LevelInfo {
		t.Errorf("DEBT_RATIO_CHANGE level = %s, want info (涨 4 个百分点，未到 5)", debt.Level)
	}
}

// 只有一期时不做变动判断：没有参照就不该说「上升」。
func TestAnalyzeNoChangeWithSinglePoint(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2024-12-31", 2024, nil, map[string]float64{"GM": 36}),
	}}

	for _, item := range Analyze(series) {
		if strings.HasSuffix(item.Code, "_CHANGE") {
			t.Errorf("unexpected %s with one point", item.Code)
		}
	}
}

// ---- 风险 ----

// 勾稽失败是报告级事实：证据指向报告，没有数值。
func TestAnalyzeUnhealthyExcluded(t *testing.T) {
	series := Series{
		Points: []Point{testPoint("2024-12-31", 2024, nil, nil)},
		Excluded: []ExcludedReport{{
			ReportID:   "rp-bad",
			ReportName: "2024-bad.pdf",
			Period:     "2024-12-31",
			Reason:     ExcludeUnhealthy,
			Detail:     "资产总计 1000 ≠ 负债和权益 900",
		}},
	}

	item, ok := findConclusion(Analyze(series), "UNHEALTHY_PERIOD")
	if !ok {
		t.Fatal("missing UNHEALTHY_PERIOD")
	}
	if item.Level != LevelRisk {
		t.Errorf("level = %s, want risk", item.Level)
	}
	if len(item.Evidence) != 1 {
		t.Fatalf("evidence = %d, want 1", len(item.Evidence))
	}
	if item.Evidence[0].Source != EvidenceReport || item.Evidence[0].Code != "rp-bad" {
		t.Errorf("evidence = %+v, want report evidence", item.Evidence[0])
	}
	if item.Evidence[0].Value != nil {
		t.Error("report evidence should have nil value")
	}
}

// 覆盖率不足只说「数据还不够」，到 warn 为止，不能说成公司有问题。
func TestAnalyzeLowCoverage(t *testing.T) {
	point := testPoint("2024-12-31", 2024, nil, nil)
	point.Coverage = Coverage{MustTotal: 10, MustMapped: 5}

	item, ok := findConclusion(Analyze(Series{Points: []Point{point}}), "LOW_COVERAGE")
	if !ok {
		t.Fatal("missing LOW_COVERAGE")
	}
	if item.Level != LevelWarn {
		t.Errorf("level = %s, want warn", item.Level)
	}
	if !strings.Contains(item.Message, "5/10") {
		t.Errorf("message = %q", item.Message)
	}
}

// 没有科目清单（MustTotal=0）时不知道覆盖率，不能当成 0% 触发告警。
func TestAnalyzeCoverageUnknownSkipsWarning(t *testing.T) {
	series := Series{Points: []Point{testPoint("2024-12-31", 2024, nil, nil)}}
	if _, ok := findConclusion(Analyze(series), "LOW_COVERAGE"); ok {
		t.Error("LOW_COVERAGE should not fire when coverage is unknown")
	}
}

// 经营现金流连续为负是风险，不是提示。
func TestAnalyzeNegativeOcf(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2023-12-31", 2023, map[string]float64{"CF.OP.NET": -10}, nil),
		testPoint("2024-12-31", 2024, map[string]float64{"CF.OP.NET": -20}, nil),
	}}

	item, ok := findConclusion(Analyze(series), "NEGATIVE_OCF")
	if !ok {
		t.Fatal("missing NEGATIVE_OCF")
	}
	if item.Level != LevelRisk {
		t.Errorf("level = %s, want risk", item.Level)
	}
	if len(item.Evidence) != 2 {
		t.Errorf("evidence = %d, want 2", len(item.Evidence))
	}
}

// 应收天数连续上升提示收入质量；两期就够，单期波动不算。
func TestAnalyzeArDaysRising(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2022-12-31", 2022, nil, map[string]float64{"AR_DAYS": 45}),
		testPoint("2023-12-31", 2023, nil, map[string]float64{"AR_DAYS": 50}),
		testPoint("2024-12-31", 2024, nil, map[string]float64{"AR_DAYS": 55}),
	}}

	item, ok := findConclusion(Analyze(series), "AR_DAYS_CONSECUTIVE_UP")
	if !ok {
		t.Fatal("missing AR_DAYS_CONSECUTIVE_UP")
	}
	if item.Level != LevelWarn {
		t.Errorf("level = %s, want warn", item.Level)
	}
}

// 商誉占比过高是提示级信号（会计估计问题，不等于现金流问题）。
func TestAnalyzeHighGoodwill(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2024-12-31", 2024, nil, map[string]float64{"GW_EQ": 45}),
	}}

	item, ok := findConclusion(Analyze(series), "HIGH_GOODWILL")
	if !ok {
		t.Fatal("missing HIGH_GOODWILL")
	}
	if item.Level != LevelWarn {
		t.Errorf("level = %s, want warn", item.Level)
	}
}

// ---- 契约 ----

// 空序列不 panic、不编结论。
func TestAnalyzeEmptySeries(t *testing.T) {
	if got := Analyze(Series{}); len(got) != 0 {
		t.Errorf("conclusions = %+v, want none", got)
	}
}

// 同一输入两次调用结果完全一致（产物要能当指纹复用）。
func TestAnalyzeDeterministic(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2022-12-31", 2022, map[string]float64{"IS.REV.OPERATING": 100, "IS.PROFIT.NET": 10}, map[string]float64{"ROE": 8}),
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 110, "IS.PROFIT.NET": 12}, map[string]float64{"ROE": 9}),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 121, "IS.PROFIT.NET": 15}, map[string]float64{"ROE": 10}),
	}}

	first, err := json.Marshal(Analyze(series))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	second, err := json.Marshal(Analyze(series))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(first) != string(second) {
		t.Errorf("output differs between runs")
	}
}

// 只给证据，不给买卖意见。
func TestAnalyzeNeverAdvises(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2023-12-31", 2023, map[string]float64{"IS.REV.OPERATING": 100}, map[string]float64{"OCF_NI": 0.3, "GM": 40}),
		testPoint("2024-12-31", 2024, map[string]float64{"IS.REV.OPERATING": 90}, map[string]float64{"OCF_NI": 0.2, "GM": 30}),
	}}
	banned := []string{"买入", "卖出", "增持", "减持", "建议"}
	for _, item := range Analyze(series) {
		for _, word := range banned {
			if strings.Contains(item.Message, word) {
				t.Errorf("%s message contains advice word %q: %s", item.Code, word, item.Message)
			}
		}
		if len(item.Evidence) == 0 {
			t.Errorf("%s has no evidence", item.Code)
		}
	}
}

// ---- 资本回报：ROE 是不是生意挣的 ----

// goodBusinessPoint 造一个 ROE/ROIC 双过线、有息负债低的点。
// 三个数都走指标，与产物的读取方式一致（序列点里没有可拼凑的科目）。
func goodBusinessPoint(label string, year int, roe, roic float64) Point {
	return testPoint(label, year, nil,
		map[string]float64{"ROE": roe, "ROIC": roic, "INTEREST_DEBT_EQ": 10})
}

// returnPoint 造一个指定 ROE / ROIC / 有息负债率的点。
func returnPoint(label string, year int, roe, roic, debtEq float64) Point {
	return testPoint(label, year, nil,
		map[string]float64{"ROE": roe, "ROIC": roic, "INTEREST_DEBT_EQ": debtEq})
}

func TestAnalyzeGoodBusiness(t *testing.T) {
	series := Series{Points: []Point{
		goodBusinessPoint("2022-12-31", 2022, 18, 16),
		goodBusinessPoint("2023-12-31", 2023, 17, 15.5),
		goodBusinessPoint("2024-12-31", 2024, 19, 17),
	}}

	item, ok := findConclusion(Analyze(series), "GOOD_BUSINESS")
	if !ok {
		t.Fatal("missing GOOD_BUSINESS")
	}
	if item.Level != LevelInfo {
		t.Errorf("level = %s, want info", item.Level)
	}
	if !strings.Contains(item.Message, "连续 3 年达标") {
		t.Errorf("message = %q, want 连续 3 年达标", item.Message)
	}
	if !strings.Contains(item.Message, "有息负债/股东权益 10%") {
		t.Errorf("message = %q, want 有息负债/股东权益 10%%", item.Message)
	}
	// 达标各期两条指标证据（ROE / ROIC）+ 当期的有息负债率。
	if len(item.Evidence) != 7 {
		t.Fatalf("evidence = %d, want 7", len(item.Evidence))
	}
	if item.Evidence[0].Source != EvidenceIndicator || item.Evidence[0].Code != "ROE" ||
		item.Evidence[0].Period != "2022-12-31" {
		t.Errorf("evidence[0] = %+v, want ROE 2022-12-31", item.Evidence[0])
	}
	last := item.Evidence[len(item.Evidence)-1]
	if last.Source != EvidenceIndicator || last.Code != "INTEREST_DEBT_EQ" || last.Period != "2024-12-31" {
		t.Errorf("last evidence = %+v, want 当期的有息负债率", last)
	}
}

// 达标期数不足门槛不说「长期」，只报当下。
func TestAnalyzeGoodBusinessShortHistory(t *testing.T) {
	series := Series{Points: []Point{
		goodBusinessPoint("2023-12-31", 2023, 18, 16),
		goodBusinessPoint("2024-12-31", 2024, 19, 17),
	}}

	item, ok := findConclusion(Analyze(series), "GOOD_BUSINESS")
	if !ok {
		t.Fatal("missing GOOD_BUSINESS")
	}
	if !strings.Contains(item.Message, "只有 2 期可比数据") {
		t.Errorf("message = %q, want 期数不足的说明", item.Message)
	}
	if strings.Contains(item.Message, "连续") {
		t.Errorf("message = %q, 不足门槛时不该说连续", item.Message)
	}
}

// 连续达标被中间一期打断，年数只数最新那一段。
func TestAnalyzeGoodBusinessStreakBreaks(t *testing.T) {
	series := Series{Points: []Point{
		goodBusinessPoint("2022-12-31", 2022, 18, 16),
		// 杠杆偏高：这一期不算达标。
		returnPoint("2023-12-31", 2023, 20, 16, 90),
		goodBusinessPoint("2024-12-31", 2024, 19, 17),
	}}

	item, ok := findConclusion(Analyze(series), "GOOD_BUSINESS")
	if !ok {
		t.Fatal("missing GOOD_BUSINESS")
	}
	if !strings.Contains(item.Message, "只有 1 期可比数据") {
		t.Errorf("message = %q, want 只有 1 期", item.Message)
	}
}

// ROE 高但 ROIC 不到门槛：高 ROE 里有杠杆的成分，降级为 warn。
func TestAnalyzeLeveragedRoe(t *testing.T) {
	series := Series{Points: []Point{
		returnPoint("2024-12-31", 2024, 22, 9, 90),
	}}

	item, ok := findConclusion(Analyze(series), "LEVERAGED_ROE")
	if !ok {
		t.Fatal("missing LEVERAGED_ROE")
	}
	if item.Level != LevelWarn {
		t.Errorf("level = %s, want warn", item.Level)
	}
	for _, want := range []string{"投入资本回报率仅 9.0%", "有息负债为股东权益的 90%"} {
		if !strings.Contains(item.Message, want) {
			t.Errorf("message = %q, want 包含 %q", item.Message, want)
		}
	}
	// ROE / ROIC / 有息负债率三条指标证据。
	if len(item.Evidence) != 3 {
		t.Errorf("evidence = %d, want 3", len(item.Evidence))
	}
	if item, _ := findConclusion(Analyze(series), "GOOD_BUSINESS"); item.Code != "" {
		t.Error("GOOD_BUSINESS 不该与 LEVERAGED_ROE 同时出现")
	}
}

// 资本效率过线但杠杆过高：同样不是好生意。
func TestAnalyzeLeveragedRoeOnDebtOnly(t *testing.T) {
	series := Series{Points: []Point{
		returnPoint("2024-12-31", 2024, 20, 18, 70),
	}}

	item, ok := findConclusion(Analyze(series), "LEVERAGED_ROE")
	if !ok {
		t.Fatal("missing LEVERAGED_ROE")
	}
	if strings.Contains(item.Message, "投入资本回报率") {
		t.Errorf("message = %q, ROIC 过线时不该提它", item.Message)
	}
	if !strings.Contains(item.Message, "有息负债为股东权益的 70%") {
		t.Errorf("message = %q, want 杠杆说明", item.Message)
	}
}

// ROE 不到门槛不发言：赚得少由趋势与 ROE_MEDIAN 表达，这里不重复。
func TestAnalyzeCapitalReturnSilentBelowRoeBar(t *testing.T) {
	series := Series{Points: []Point{
		returnPoint("2023-12-31", 2023, 8, 5, 90),
		returnPoint("2024-12-31", 2024, 8, 5, 90),
	}}

	for _, item := range Analyze(series) {
		if item.Code == "GOOD_BUSINESS" || item.Code == "LEVERAGED_ROE" {
			t.Errorf("unexpected %s with ROE below bar", item.Code)
		}
	}
}

// 缺 ROIC 又缺有息负债率时无从判断，宁可不说话也不猜。
func TestAnalyzeCapitalReturnSkipsUnknownInputs(t *testing.T) {
	series := Series{Points: []Point{
		testPoint("2024-12-31", 2024, nil, map[string]float64{"ROE": 25}),
	}}

	for _, item := range Analyze(series) {
		if item.Code == "GOOD_BUSINESS" || item.Code == "LEVERAGED_ROE" {
			t.Errorf("unexpected %s without ROIC or leverage", item.Code)
		}
	}
}

// 资不抵债时该比率为负，safe_div 只拦零分母不拦负数：
// 负杠杆既不是好生意也不是杠杆型 ROE，按算不出来处理。
func TestAnalyzeCapitalReturnSkipsNegativeLeverage(t *testing.T) {
	profile := profileAt(returnPoint("2024-12-31", 2024, 25, 20, -50))
	if profile.debtEqOK {
		t.Fatal("负杠杆不该算作有效输入")
	}
	if profile.passes() {
		t.Error("负杠杆的点不该判为达标")
	}
	for _, item := range Analyze(Series{Points: []Point{
		returnPoint("2024-12-31", 2024, 25, 20, -50),
	}}) {
		if item.Code == "GOOD_BUSINESS" || item.Code == "LEVERAGED_ROE" {
			t.Errorf("unexpected %s with negative leverage", item.Code)
		}
	}
}
