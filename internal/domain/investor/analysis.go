package investor

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// 结论等级。
//
// 只有三档，且都不含「建议」：risk 是已经发生的事实（勾稽失败、经营现金流为负），
// warn 是值得追问的变化（毛利率下滑、覆盖率不足），info 是中性陈述。
// 「买入 / 卖出」不在这个模块的表达范围内——它给证据，不给意见。
const (
	LevelInfo = "info"
	LevelWarn = "warn"
	LevelRisk = "risk"
)

// 证据的来源类型。
const (
	// EvidenceIndicator 指向一个指标，Code 是指标代码（如 ROE）。
	EvidenceIndicator = "indicator"
	// EvidenceAccount 指向一个科目原值，Code 是标准科目代码（如 IS.REV.OPERATING）。
	EvidenceAccount = "account"
	// EvidenceReport 指向一份报告，Code 是报告 ID（勾稽失败这类报告级判断）。
	EvidenceReport = "report"
)

// 派生结论的阈值与门槛。
//
// 全部集中在这里：同一个数字常被趋势、质量、风险三处共用（例如净现比），
// 散落在各个函数里迟早会出现「同一个指标两种口径」。要改口径就改这里，
// 并且一次性把受影响的结论全部重算。
const (
	// CAGRMinSpan 是算年复合增速所需的最小年跨度。两年之间只有同比，
	// 把它叫「复合」会高估口径的稳定性。
	CAGRMinSpan = 3
	// ConsecutivePeriods 是「连续同向」的期数门槛（变化次数）。
	ConsecutivePeriods = 2
	// CoverageWarnRatio 是 must 级科目映射率的告警线。
	CoverageWarnRatio = 0.8
	// OcfNiWarn 是净现比告警线：低于 1 说明利润没有变成现金。
	OcfNiWarn = 1.0
	// OcfNiRisk 是净现比风险线：现金与利润严重背离。
	OcfNiRisk = 0.5
	// CashToRevWarn 是收现比告警线。
	CashToRevWarn = 1.0
	// GrossMarginDropWarn 是毛利率下降告警线，单位百分点。
	GrossMarginDropWarn = 2.0
	// DebtRatioRiseWarn 是资产负债率上升告警线，单位百分点。
	DebtRatioRiseWarn = 5.0
	// GoodwillToEquityWarn 是「商誉/归母净资产」告警线，单位百分数。
	GoodwillToEquityWarn = 30.0
	// ArDaysRiseWarn 是应收天数连续上升告警所需的变化次数。
	ArDaysRiseWarn = 2
	// NegativeOcfPeriods 是经营现金流连续为负的期数门槛。
	NegativeOcfPeriods = 2
	// RoeMedianWindow 是 ROE 中位数取样的最大期数。
	RoeMedianWindow = 3
	// RoeQualityBar 与 RoicQualityBar 是「这门生意值得长期持有」的门槛，单位百分数。
	// 15% 不是精确的科学，是一个量级：长期回报低于它的生意，把利润留在公司里
	// 不如还给股东。两个门槛同时要求，缺一个都不算——只看 ROE 分不清
	// 「生意挣的」和「借钱放大的」。
	RoeQualityBar  = 15.0
	RoicQualityBar = 15.0
	// InterestDebtToEquityBar 是「有息负债/所有者权益」的上限，单位百分数。
	// 用有息负债而不是资产负债率：应付账款、合同负债是供应商给的浮存金，
	// 把它算进杠杆，会把好生意误判成高杠杆。
	InterestDebtToEquityBar = 50.0
	// QualityYears 是「好生意」要求连续达标的年数。一年可能只是一次涨价，
	// 连续三年才勉强算得上一种生意特征。
	QualityYears = 3
)

// Conclusion 是一条派生结论。
//
// Code 稳定（前端按它分组、产物按它做指纹），Message 是人话，Evidence 是
// 支撑这句话的数字。三者缺一不可：没有证据的结论在这个模块里不可接受，
// 因为读它的人需要自己复核。
type Conclusion struct {
	// Code 是机器可读标识，如 REV_CAGR、OCF_NI、AR_DAYS_CONSECUTIVE_UP。
	Code string
	// Level 是 LevelInfo / LevelWarn / LevelRisk。
	Level string
	// Message 是给人看的一句话。
	Message string
	// Evidence 至少一条：要么指向指标，要么指向科目，要么指向报告。
	Evidence []Evidence
}

// Evidence 是结论背后的一个数。
type Evidence struct {
	// Source 是 EvidenceIndicator / EvidenceAccount / EvidenceReport。
	Source string
	// Code 是指标代码、标准科目代码或报告 ID，含义由 Source 决定。
	Code string
	// Period 是与 Point.Label 同源的期间标签。
	Period string
	// Value 是当期数值（指标按它自己的单位，科目按元）。
	// 报告级证据没有数值，为 nil——这里不用 0 代替「没有数」。
	Value *float64
}

// Analyze 从序列派生结论。纯函数：只读入参，不查库、不调模型、不改入参。
//
// 输入假定 Points 按期间升序（SeriesCollector 保证），一年一点。
// 数据不足时**不猜**：跨度不够就不算 CAGR，指标 missing 就不做该指标的判断，
// 科目中间缺一期就断掉那一段连续性。结论里出现一个凭空的数字，
// 比少一条结论危险得多。
func Analyze(series Series) []Conclusion {
	var out []Conclusion
	out = append(out, trendConclusions(series.Points)...)
	out = append(out, qualityConclusions(series.Points)...)
	out = append(out, capitalReturnConclusions(series.Points)...)
	out = append(out, riskConclusions(series)...)
	return out
}

// streakMetrics 是「连续同向」盯的几个量。
//
// 用科目原值而不是指标：同比、毛利率都可能因为口径变化被置为 missing，
// 而绝对值只要报表里有就能直接比。顺序即输出顺序，保证结论可复现。
var streakMetrics = []struct {
	code    string
	name    string
	account string
}{
	{"REV", "营业收入", "IS.REV.OPERATING"},
	{"NP", "归母净利润", "IS.PROFIT.NET"},
	{"OCF", "经营现金流", "CF.OP.NET"},
}

// trendConclusions 判断区间增速与方向。
func trendConclusions(points []Point) []Conclusion {
	if len(points) == 0 {
		return nil
	}
	first, last := points[0], points[len(points)-1]
	var out []Conclusion
	if span := last.Year - first.Year; span >= CAGRMinSpan {
		if c, ok := cagrConclusion(first, last, span, "REV_CAGR", "营业收入", "IS.REV.OPERATING"); ok {
			out = append(out, c)
		}
		if c, ok := cagrConclusion(first, last, span, "NP_CAGR", "归母净利润", "IS.PROFIT.NET"); ok {
			out = append(out, c)
		}
	}
	out = append(out, streakConclusions(points)...)
	if c, ok := roeMedianConclusion(points); ok {
		out = append(out, c)
	}
	return out
}

// cagrConclusion 计算首末两期的年复合增速。
//
// 首末任一为非正数时不给结论：负基数开 n 次方没有经济含义，
// 强行算出来的是数学玩具，不是增速。
func cagrConclusion(first, last Point, span int, code, name, account string) (Conclusion, bool) {
	from, ok := first.Amounts[account]
	if !ok || from <= 0 {
		return Conclusion{}, false
	}
	to, ok := last.Amounts[account]
	if !ok || to <= 0 {
		return Conclusion{}, false
	}
	rate := math.Pow(to/from, 1/float64(span)) - 1
	level := LevelInfo
	if rate < 0 {
		level = LevelWarn
	}
	return Conclusion{
		Code:  code,
		Level: level,
		Message: fmt.Sprintf("%s→%s %s年复合增速 %.1f%%",
			first.Label, last.Label, name, rate*100),
		Evidence: []Evidence{
			accountEvidence(account, first.Label, from),
			accountEvidence(account, last.Label, to),
		},
	}, true
}

// streakConclusions 找最新一段连续同向变化。
func streakConclusions(points []Point) []Conclusion {
	var out []Conclusion
	for _, metric := range streakMetrics {
		used, values := trailingAccountValues(points, metric.account)
		dir, changes := latestStreak(values)
		if changes < ConsecutivePeriods {
			continue
		}
		code, word, level := "_CONSECUTIVE_UP", "上升", LevelInfo
		if dir < 0 {
			code, word, level = "_CONSECUTIVE_DOWN", "下降", LevelWarn
		}
		evidence := make([]Evidence, 0, changes+1)
		for i := len(used) - changes - 1; i < len(used); i++ {
			evidence = append(evidence, accountEvidence(metric.account, used[i].Label, values[i]))
		}
		out = append(out, Conclusion{
			Code:  metric.code + code,
			Level: level,
			Message: fmt.Sprintf("%s连续 %d 期%s（%s→%s）", metric.name, changes, word,
				used[len(used)-changes-1].Label, used[len(used)-1].Label),
			Evidence: evidence,
		})
	}
	return out
}

// roeMedianConclusion 给出近几期 ROE 的中位数与最新值的位置。
//
// 用中位数而不是均值：单年异常（大额减值、一次性收益）会把均值拽走，
// 中位数回答的是「常态盈利水平大概多少」。
func roeMedianConclusion(points []Point) (Conclusion, bool) {
	window := lastPoints(points, RoeMedianWindow)
	values := make([]float64, 0, len(window))
	used := make([]Point, 0, len(window))
	for _, point := range window {
		value, ok := indicatorValue(point, "ROE")
		if !ok {
			continue
		}
		values = append(values, value)
		used = append(used, point)
	}
	if len(values) < 2 {
		return Conclusion{}, false
	}
	middle := median(values)
	latest := values[len(values)-1]
	position := "与中位数相当"
	switch {
	case latest > middle:
		position = "高于中位数"
	case latest < middle:
		position = "低于中位数"
	}
	evidence := make([]Evidence, 0, len(values))
	for i, point := range used {
		evidence = append(evidence, indicatorEvidence("ROE", point.Label, values[i]))
	}
	return Conclusion{
		Code:  "ROE_MEDIAN",
		Level: LevelInfo,
		Message: fmt.Sprintf("近 %d 期 ROE 中位数 %.1f%%，最新 %.1f%% %s",
			len(values), middle, latest, position),
		Evidence: evidence,
	}, true
}

// qualityConclusions 看最新一期的「利润质量」。
//
// 只对**最新点**下质量结论：质量是当下的判断，把 2021 年的净现比拿出来说事，
// 除了一致性没有别的意义。变动类结论才需要上一点做参照。
func qualityConclusions(points []Point) []Conclusion {
	latest, ok := lastPoint(points)
	if !ok {
		return nil
	}
	var out []Conclusion
	if value, ok := indicatorValue(latest, "OCF_NI"); ok {
		level := LevelInfo
		switch {
		case value < OcfNiRisk:
			level = LevelRisk
		case value < OcfNiWarn:
			level = LevelWarn
		}
		out = append(out, Conclusion{
			Code:    "OCF_NI",
			Level:   level,
			Message: fmt.Sprintf("%s 净现比 %.2f：%s", latest.Label, value, ocfNiText(value)),
			Evidence: []Evidence{
				indicatorEvidence("OCF_NI", latest.Label, value),
			},
		})
	}
	if value, ok := indicatorValue(latest, "CASH_TO_REV"); ok {
		level := LevelInfo
		if value < CashToRevWarn {
			level = LevelWarn
		}
		out = append(out, Conclusion{
			Code:    "CASH_TO_REV",
			Level:   level,
			Message: fmt.Sprintf("%s 收现比 %.2f：%s", latest.Label, value, cashToRevText(value)),
			Evidence: []Evidence{
				indicatorEvidence("CASH_TO_REV", latest.Label, value),
			},
		})
	}
	previous, ok := pointBeforeLast(points)
	if !ok {
		return out
	}
	if c, ok := changeConclusion(previous, latest, "GM", "毛利率", GrossMarginDropWarn, true); ok {
		out = append(out, c)
	}
	if c, ok := changeConclusion(previous, latest, "DEBT_RATIO", "资产负债率", DebtRatioRiseWarn, false); ok {
		out = append(out, c)
	}
	return out
}

// changeConclusion 比较相邻两期的同一个指标。
//
// delta 的单位与指标一致：毛利率、资产负债率都是百分数（Scale=100），
// 所以「2.0」就是 2 个百分点，不是相对变化，message 里也按百分点写。
func changeConclusion(from, to Point, code, name string, limit float64, warnOnDrop bool) (Conclusion, bool) {
	previous, ok := indicatorValue(from, code)
	if !ok {
		return Conclusion{}, false
	}
	current, ok := indicatorValue(to, code)
	if !ok {
		return Conclusion{}, false
	}
	delta := current - previous
	trend := "上升"
	if delta < 0 {
		trend = "下降"
	}
	level := LevelInfo
	if warnOnDrop && delta <= -limit {
		level = LevelWarn
	}
	if !warnOnDrop && delta >= limit {
		level = LevelWarn
	}
	return Conclusion{
		Code:  code + "_CHANGE",
		Level: level,
		Message: fmt.Sprintf("%s较 %s %s %.1f 个百分点（%.2f%% → %.2f%%）",
			name, from.Label, trend, math.Abs(delta), previous, current),
		Evidence: []Evidence{
			indicatorEvidence(code, from.Label, previous),
			indicatorEvidence(code, to.Label, current),
		},
	}, true
}

// capitalReturnConclusions 判断高 ROE 是生意挣的还是杠杆借来的。
//
// 只看最新一期做判断，但「连续几年都达标」是结论强度的一部分：把连续达标
// 的年数写进 message，读者才知道这是一次性的高回报，还是一种生意特征。
// ROE 不达标的点在这里不发言——那是「赚得少」，不是「赚得假」，
// 趋势与 ROE_MEDIAN 已经把话说清楚，重复下结论只会稀释信号。
func capitalReturnConclusions(points []Point) []Conclusion {
	latest, ok := lastPoint(points)
	if !ok {
		return nil
	}
	profile := profileAt(latest)
	if !profile.roeOK || profile.roe < RoeQualityBar {
		return nil
	}
	// ROIC 与有息负债率同时缺失时连「是不是杠杆」都无从判断，宁可不说话。
	// 只要有一个能算出来并且跌破门槛，就足以提醒「这个 ROE 要打折看」。
	if !profile.roicOK && !profile.debtEqOK {
		return nil
	}
	if profile.passes() {
		return []Conclusion{goodBusinessConclusion(points, latest, profile)}
	}
	if c, ok := leveragedRoeConclusion(latest, profile); ok {
		return []Conclusion{c}
	}
	return nil
}

// goodBusinessConclusion 给出「回报来自生意本身」的结论，并附上连续达标的年数。
func goodBusinessConclusion(points []Point, latest Point, profile returnProfile) Conclusion {
	streak, used := qualifyingStreak(points)
	evidence := make([]Evidence, 0, len(used)*2+1)
	for _, point := range used {
		if value, ok := indicatorValue(point, "ROE"); ok {
			evidence = append(evidence, indicatorEvidence("ROE", point.Label, value))
		}
		if value, ok := indicatorValue(point, "ROIC"); ok {
			evidence = append(evidence, indicatorEvidence("ROIC", point.Label, value))
		}
	}
	// 杠杆只证当期：它回答的是「现在的 ROE 有多少是借来的」，
	// 历史各期的负债结构对这句话没有增量信息。
	evidence = append(evidence, indicatorEvidence("INTEREST_DEBT_EQ", latest.Label, profile.debtEq))

	message := fmt.Sprintf("%s ROE %.1f%%、ROIC %.1f%%、有息负债/股东权益 %.0f%%：本期达标，但只有 %d 期可比数据，持续性还看不出来",
		latest.Label, profile.roe, profile.roic, profile.debtEq, streak)
	if streak >= QualityYears {
		message = fmt.Sprintf("%s ROE %.1f%%、ROIC %.1f%%、有息负债/股东权益 %.0f%%：连续 %d 年达标，回报来自生意本身，不是杠杆",
			latest.Label, profile.roe, profile.roic, profile.debtEq, streak)
	}
	return Conclusion{
		Code:     "GOOD_BUSINESS",
		Level:    LevelInfo,
		Message:  message,
		Evidence: evidence,
	}
}

// leveragedRoeConclusion 说出高 ROE 卡在哪一道门槛上。
//
// 两条失败原因可以同时出现，也可以只出现一条：只有 ROIC 低时不能断言「靠借钱」，
// 所以 message 只说「这个 ROE 不能直接当成生意本身的回报」，把具体原因交给分句。
func leveragedRoeConclusion(latest Point, profile returnProfile) (Conclusion, bool) {
	var clauses []string
	if profile.roicOK && profile.roic < RoicQualityBar {
		clauses = append(clauses, fmt.Sprintf("投入资本回报率仅 %.1f%%（低于 %.0f%%）",
			profile.roic, RoicQualityBar))
	}
	if profile.debtEqOK && profile.debtEq > InterestDebtToEquityBar {
		clauses = append(clauses, fmt.Sprintf("有息负债为股东权益的 %.0f%%（高于 %.0f%%）",
			profile.debtEq, InterestDebtToEquityBar))
	}
	if len(clauses) == 0 {
		return Conclusion{}, false
	}
	evidence := []Evidence{indicatorEvidence("ROE", latest.Label, profile.roe)}
	if profile.roicOK {
		evidence = append(evidence, indicatorEvidence("ROIC", latest.Label, profile.roic))
	}
	evidence = append(evidence, indicatorEvidence("INTEREST_DEBT_EQ", latest.Label, profile.debtEq))
	return Conclusion{
		Code:  "LEVERAGED_ROE",
		Level: LevelWarn,
		Message: fmt.Sprintf("%s ROE %.1f%%，但%s：这个 ROE 不能直接当成生意本身的回报",
			latest.Label, profile.roe, strings.Join(clauses, "、")),
		Evidence: evidence,
	}, true
}

// qualifyingStreak 从最新一期往回数连续达标的点，返回年数与用到的点（升序）。
func qualifyingStreak(points []Point) (int, []Point) {
	start := len(points)
	for i := len(points) - 1; i >= 0; i-- {
		if !profileAt(points[i]).passes() {
			break
		}
		start = i
	}
	return len(points) - start, points[start:]
}

// returnProfile 是判断「ROE 有多少是生意挣的」所需的三个数。
//
// 三个数全部读指标，不再从 Amounts 拼：有息负债的科目构成与 coalesce 语义
// 只存在于指标目录的 INTEREST_DEBT 表达式里，这里重算一遍就会有两个口径。
type returnProfile struct {
	// roe / roic 单位百分数。
	roe    float64
	roeOK  bool
	roic   float64
	roicOK bool
	// debtEq 是有息负债 / 股东权益，单位百分数。
	debtEq   float64
	debtEqOK bool
}

// passes 判断三个门槛是否同时成立。
//
// 每一期都要重新算，不能拿最新一期的结论往历史上套：早期没有 ROIC
// （ROIC 要平均投入资本，最早一期缺上期数据）就不该计入连续年数。
func (p returnProfile) passes() bool {
	return p.roeOK && p.roe >= RoeQualityBar &&
		p.roicOK && p.roic >= RoicQualityBar &&
		p.debtEqOK && p.debtEq <= InterestDebtToEquityBar
}

func profileAt(point Point) returnProfile {
	var profile returnProfile
	profile.roe, profile.roeOK = indicatorValue(point, "ROE")
	profile.roic, profile.roicOK = indicatorValue(point, "ROIC")
	value, ok := indicatorValue(point, "INTEREST_DEBT_EQ")
	// 负权益（资不抵债）会让这个比率为负，而 safe_div 只拦零分母、不拦负数。
	// 负杠杆既不是「好生意」也不是「杠杆撑起来的 ROE」，按算不出来处理：
	// 资不抵债该由风险结论说，不该混进资本回报的判断。
	profile.debtEq, profile.debtEqOK = value, ok && value >= 0
	return profile
}

// riskConclusions 找已经发生的问题。
//
// 这里的每一条都是「有数字支撑的事实」，不是预测：勾稽失败、连续为负、
// 商誉过高、应收天数持续上升。覆盖率不足也是事实——它说的是「这份报告
// 的数据还不够下结论」，而不是「公司有问题」，所以只到 warn。
func riskConclusions(series Series) []Conclusion {
	var out []Conclusion
	for _, excluded := range series.Excluded {
		if excluded.Reason != ExcludeUnhealthy {
			continue
		}
		out = append(out, Conclusion{
			Code:  "UNHEALTHY_PERIOD",
			Level: LevelRisk,
			Message: fmt.Sprintf("%s 的报告勾稽未通过，已排除在趋势之外：%s",
				excluded.Period, excluded.Detail),
			Evidence: []Evidence{reportEvidence(excluded.ReportID, excluded.Period)},
		})
	}
	for _, point := range series.Points {
		ratio, ok := point.Coverage.Ratio()
		if !ok || ratio >= CoverageWarnRatio {
			continue
		}
		value := ratio
		out = append(out, Conclusion{
			Code:  "LOW_COVERAGE",
			Level: LevelWarn,
			Message: fmt.Sprintf("%s 必填科目仅映射 %d/%d（%.0f%%），指标口径不完整",
				point.Label, point.Coverage.MustMapped, point.Coverage.MustTotal, ratio*100),
			Evidence: []Evidence{{
				Source: EvidenceIndicator, Code: "coverage", Period: point.Label, Value: &value,
			}},
		})
	}
	if c, ok := negativeOcfConclusion(series.Points); ok {
		out = append(out, c)
	}
	if c, ok := goodwillConclusion(series.Points); ok {
		out = append(out, c)
	}
	if c, ok := arDaysConclusion(series.Points); ok {
		out = append(out, c)
	}
	return out
}

// negativeOcfConclusion 找最新一段连续经营现金流为负。
func negativeOcfConclusion(points []Point) (Conclusion, bool) {
	used, values := trailingAccountValues(points, "CF.OP.NET")
	periods := 0
	for i := len(values) - 1; i >= 0 && values[i] < 0; i-- {
		periods++
	}
	if periods < NegativeOcfPeriods {
		return Conclusion{}, false
	}
	start := len(values) - periods
	evidence := make([]Evidence, 0, periods)
	for i := start; i < len(values); i++ {
		evidence = append(evidence, accountEvidence("CF.OP.NET", used[i].Label, values[i]))
	}
	return Conclusion{
		Code:  "NEGATIVE_OCF",
		Level: LevelRisk,
		Message: fmt.Sprintf("经营现金流连续 %d 期为负（%s→%s）", periods,
			used[start].Label, used[len(used)-1].Label),
		Evidence: evidence,
	}, true
}

// goodwillConclusion 判断最新一期的商誉是否过重。
func goodwillConclusion(points []Point) (Conclusion, bool) {
	latest, ok := lastPoint(points)
	if !ok {
		return Conclusion{}, false
	}
	value, ok := indicatorValue(latest, "GW_EQ")
	if !ok || value < GoodwillToEquityWarn {
		return Conclusion{}, false
	}
	return Conclusion{
		Code:  "HIGH_GOODWILL",
		Level: LevelWarn,
		Message: fmt.Sprintf("%s 商誉/归母净资产 %.1f%%，高于 %.0f%% 的告警线",
			latest.Label, value, GoodwillToEquityWarn),
		Evidence: []Evidence{indicatorEvidence("GW_EQ", latest.Label, value)},
	}, true
}

// arDaysConclusion 判断应收账款周转天数是否连续上升。
//
// 应收天数上升意味着「卖出去的货越来越多地挂在账上」，是收入质量的
// 早期信号；连续两期上升已经排除单季波动，值得提示。
func arDaysConclusion(points []Point) (Conclusion, bool) {
	used, values := trailingIndicatorValues(points, "AR_DAYS")
	dir, changes := latestStreak(values)
	if dir <= 0 || changes < ArDaysRiseWarn {
		return Conclusion{}, false
	}
	start := len(values) - changes - 1
	evidence := make([]Evidence, 0, changes+1)
	for i := start; i < len(values); i++ {
		evidence = append(evidence, indicatorEvidence("AR_DAYS", used[i].Label, values[i]))
	}
	return Conclusion{
		Code:  "AR_DAYS_CONSECUTIVE_UP",
		Level: LevelWarn,
		Message: fmt.Sprintf("应收账款周转天数连续 %d 期上升（%s→%s）", changes,
			used[start].Label, used[len(used)-1].Label),
		Evidence: evidence,
	}, true
}

func ocfNiText(value float64) string {
	switch {
	case value < 0:
		return "经营现金流为负，净利润没有现金支撑"
	case value < OcfNiRisk:
		return "现金回款明显跟不上利润"
	case value < OcfNiWarn:
		return "利润的现金含量偏低"
	default:
		return "利润基本转化为现金"
	}
}

func cashToRevText(value float64) string {
	if value < 0 {
		return "销售回款为负，需核对现金流分类"
	}
	if value < CashToRevWarn {
		return "收入没有全部收回现金"
	}
	return "销售回款覆盖营业收入"
}

// trailingAccountValues 取「从最早一期开始、科目一直有值」的那一段。
//
// 中间某期缺这个科目就从那里断开——缺值不等于 0，跨过缺口比较两个不相邻
// 的期间，会把「没披露」读成「变化」。
func trailingAccountValues(points []Point, account string) ([]Point, []float64) {
	var used []Point
	var values []float64
	for _, point := range points {
		value, ok := point.Amounts[account]
		if !ok {
			used, values = nil, nil
			continue
		}
		used = append(used, point)
		values = append(values, value)
	}
	return used, values
}

// trailingIndicatorValues 同 trailingAccountValues，取的是指标值。
func trailingIndicatorValues(points []Point, code string) ([]Point, []float64) {
	var used []Point
	var values []float64
	for _, point := range points {
		value, ok := indicatorValue(point, code)
		if !ok {
			used, values = nil, nil
			continue
		}
		used = append(used, point)
		values = append(values, value)
	}
	return used, values
}

// latestStreak 从最新一期往回数连续同向变化：dir 为 +1/-1，changes 为变化次数。
//
// 只看最新那一段：历史上的方向翻转不构成「正在持续」。相等视为断开，
// 因为「没变」既不是上升也不是下降。
func latestStreak(values []float64) (dir, changes int) {
	for i := len(values) - 1; i > 0; i-- {
		step := 0
		switch {
		case values[i] > values[i-1]:
			step = 1
		case values[i] < values[i-1]:
			step = -1
		}
		if step == 0 {
			break
		}
		if dir == 0 {
			dir = step
		} else if step != dir {
			break
		}
		changes++
	}
	return dir, changes
}

func lastPoint(points []Point) (Point, bool) {
	if len(points) == 0 {
		return Point{}, false
	}
	return points[len(points)-1], true
}

func pointBeforeLast(points []Point) (Point, bool) {
	if len(points) < 2 {
		return Point{}, false
	}
	return points[len(points)-2], true
}

// lastPoints 取最近的 n 个点；不足 n 个时全给。
func lastPoints(points []Point, n int) []Point {
	if len(points) <= n {
		return points
	}
	return points[len(points)-n:]
}

func indicatorValue(point Point, code string) (float64, bool) {
	value, ok := point.Indicators[code]
	if !ok || value.Value == nil {
		return 0, false
	}
	return *value.Value, true
}

func indicatorEvidence(code, period string, value float64) Evidence {
	v := value
	return Evidence{Source: EvidenceIndicator, Code: code, Period: period, Value: &v}
}

func accountEvidence(code, period string, value float64) Evidence {
	v := value
	return Evidence{Source: EvidenceAccount, Code: code, Period: period, Value: &v}
}

// reportEvidence 是报告级证据：没有数值，靠 ReportID + Period 定位。
func reportEvidence(reportID, period string) Evidence {
	return Evidence{Source: EvidenceReport, Code: reportID, Period: period}
}

// median 返回中位数；不修改入参。
func median(values []float64) float64 {
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}
