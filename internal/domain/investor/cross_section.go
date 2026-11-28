package investor

import (
	"fmt"
	"math"
	"sort"
)

// MinPeerSamples 是行业横截面输出分位与排名所需的最小样本数。
//
// 少于 5 个样本时，P25/P75 只是两个数据点之间的插值，排名也几乎没有区分度。
// 少样本分位是「精确的错误」，比不给更糟：读者会拿一个由 3 家公司算出来的
// 中位数当作行业水位。因此不足门槛时只输出样本清单 + insufficient_samples 警告，
// 分布与排名字段整体为 nil。
const MinPeerSamples = 5

// 横截面级别的警告与排除原因。
//
// 排除原因是**标的级**的（这只股票为什么没进样本），与 report 级别的
// ExcludeNotParsed / ExcludeUnhealthy 等共用命名空间但不共用语义：
// 前者解释「这一行样本为什么缺席」，后者解释「这份报告为什么被丢掉」。
const (
	// WarningInsufficientSamples 表示样本数不足，未输出分位与排名。
	WarningInsufficientSamples = "insufficient_samples"
	// ExcludeNoReport 表示该标的没有任何已上传的报告。
	ExcludeNoReport = "no_report"
	// ExcludeMissingPeriod 表示该标的有报告，但不覆盖横截面所选期间。
	ExcludeMissingPeriod = "missing_period"
)

// 行业规模与集中度用到的科目代码（原值，单位元）。
//
// 这几个是标准科目表的稳定编码，不是指标：指标会随定义演进而变，
// 行业合计要的是「同一张报表上的同一个数」，用科目才能跨公司相加。
const (
	AccountRevenue     = "IS.REV.OPERATING"
	AccountNetProfit   = "IS.PROFIT.NET"
	AccountTotalAssets = "BS.ASSET.TOTAL"
)

// PeerSeries 是行业横截面的一个成分：一只标的的期间序列。
//
// Points / Excluded 直接来自 SeriesCollector 对这只标的的取数结果，
// 不再做任何加工——横截面只做「同一期间对齐 + 跨标的聚合」。
type PeerSeries struct {
	StockCode string
	StockName string
	Points    []Point
	Excluded  []ExcludedReport
}

// PeerSample 是一个进入横截面的样本：某只标的在所选期间上的数。
//
// Indicators 只包含有值的指标（missing 的不进 map），因此「这家公司缺 ROE」
// 不会以 0 的形式参与分布；Amounts 同理。这是 §5.4「关键指标缺失 → 该指标
// 不计入其分布，但标的仍参与其他指标」的落点。
type PeerSample struct {
	StockCode  string
	StockName  string
	Duration   string
	Coverage   Coverage
	Indicators map[string]float64
	Amounts    map[string]float64
}

// PeerExclusion 是一个没有进入横截面的标的及原因。
//
// 与 ExcludedReport 分开是因为粒度不同：一个标的可能有多份报告，
// 但横截面只关心「这家公司为什么没进样本」，这样才能让
// SampleSize + len(Excluded) == 登记数 这个等式成立。
type PeerExclusion struct {
	StockCode string
	StockName string
	// Reason 是 Exclude* 常量之一；标的级原因见 ExcludeNoReport / ExcludeMissingPeriod。
	Reason string
	// Detail 是一句人话，说明为什么这只标的没进样本。
	Detail string
}

// Distribution 是一个指标的分布统计。
//
// 主口径是中位数而不是均值：行业里一家巨亏公司能把均值拉到毫无意义，
// 中位数回答的是「典型公司大概什么水平」。均值仍然给出，供需要总量感觉时参考。
type Distribution struct {
	Count  int
	Min    float64
	P25    float64
	Median float64
	P75    float64
	Max    float64
	Mean   float64
}

// PeerRank 是一个标的在一个指标上的名次。
//
// Rank 用竞争排名：同值同名次，下一个名次跳号（3,3,5 而不是 3,3,4）。
// Percentile = (n - rank) / (n - 1)；样本只有 1 个时为 nil——
// 0/0 不该被约定成 0 或 1，那会让「唯一样本既是最差也是最好」。
type PeerRank struct {
	StockCode  string
	StockName  string
	Value      float64
	Rank       int
	Percentile *float64
}

// IndicatorCrossSection 是一个指标的横截面。
//
// Participants 是有该指标值的样本数；它可能小于 SampleSize（有的公司缺这个指标），
// 分布与排名只按 Participants 计算。Participants < MinPeerSamples 时
// Distribution / Ranking 为 nil，但 Participants 仍然给出。
type IndicatorCrossSection struct {
	Code         string
	Participants int
	Distribution *Distribution
	Ranking      []PeerRank
}

// IndustryScale 是行业规模合计（元）。
//
// 只汇总有值的样本：缺营业收入的样本不计 0，否则「没披露」会被读成「收入为零」。
// 因此这个合计的分母是「有该科目的公司」，不是整个行业。
type IndustryScale struct {
	Revenue     float64
	NetProfit   float64
	TotalAssets float64
}

// Concentration 是行业集中度，只对年报口径计算。
//
// CR4 = 前 4 名营收 / 行业营收；HHI = Σ(份额²)，份额是小数（0~1），
// 因此 HHI 也在 0~1，不乘 10000。
type Concentration struct {
	CR4     float64
	HHI     float64
	Members int
}

// IndustryTrendPoint 是某一期间上的行业指标中位数。
//
// 用逐年中位数而不是合计：行业成员会变（新上市、退市、当年没传报告），
// 合计值的同比变化里混着「成员变了」和「公司变好了」两件事，无法区分。
// Members 记录该期间参与计算的标的数，读者据此判断这个中位数可不可信。
type IndustryTrendPoint struct {
	Label   string
	Year    int
	Members int
	// Medians 按指标代码存放；该期间没有任何值的指标不出现。
	Medians map[string]float64
}

// CrossSection 是一次行业横截面的完整结果。
type CrossSection struct {
	// Period 是所选期间标签（如 2024-12-31）；没有可用期间时为空。
	Period string
	// Year 是 Period 对应的年份，供产物记录区间使用。
	Year int
	// Duration 是样本的期间粒度；全部样本一致时取该值，混合时取最高优先级的一种。
	Duration string
	// SampleSize 是进入横截面的标的数。
	SampleSize int
	// Samples 按股票代码升序，保证同一输入产出同一份 payload 指纹。
	Samples []PeerSample
	// Excluded 按股票代码升序；SampleSize + len(Excluded) 等于候选标的数。
	Excluded []PeerExclusion
	// Indicators 按调用方传入的指标代码顺序排列，只含有值的指标。
	Indicators []IndicatorCrossSection
	// Scale 仅当年报口径且有样本时非空。
	Scale *IndustryScale
	// Concentration 仅当年报口径且营收样本数 >= MinPeerSamples 时非空。
	Concentration *Concentration
	// Trend 按期间升序，只含年报点。
	Trend []IndustryTrendPoint
	// Warnings 是横截面级提示（目前只有 insufficient_samples）。
	Warnings []Warning
}

// Registered 返回参与本次横截面的候选标的数（样本 + 排除）。
//
// 这不是从数据库再查一次「登记数」，而是本次取数的自洽校验：
// 任何一个候选标的都必须落在样本或排除清单里，不允许静默消失。
func (c CrossSection) Registered() int { return c.SampleSize + len(c.Excluded) }

// SelectCrossSectionPeriod 选出默认横截面期间。
//
// 规则：每只标的取自己最新的年报期间，然后取出现次数最多的那个期间；
// 平票取较新的期间（标签是 ISO 日期，字典序即时间序）。
// 用「众数」而不是「最大值」：某家公司单独早一年披露，不该把整个行业
// 的横截面拖到那一年、只剩它一家样本。
func SelectCrossSectionPeriod(peers []PeerSeries) string {
	counts := make(map[string]int, len(peers))
	for _, peer := range peers {
		for i := len(peer.Points) - 1; i >= 0; i-- {
			if peer.Points[i].Duration != DurationFiscalYear {
				continue
			}
			counts[peer.Points[i].Label]++
			break
		}
	}
	best, bestCount := "", 0
	for label, count := range counts {
		if count > bestCount || (count == bestCount && label > best) {
			best, bestCount = label, count
		}
	}
	return best
}

// BuildCrossSection 计算指定期间的行业横截面。纯函数：只读入参、不查库。
//
// 过滤顺序固定（§5.4）：没有该期间数据的标的进 Excluded（一标的一条），
// 有数据的进 Samples；指标级缺失不影响标的参与其他指标。
// 所有输出切片都按代码/期间排序，同一输入永远得到同一结果——这是产物指纹
// 能当缓存键的前提。
func BuildCrossSection(peers []PeerSeries, period string, indicatorCodes []string) CrossSection {
	section := CrossSection{
		Period:     period,
		Indicators: make([]IndicatorCrossSection, 0, len(indicatorCodes)),
	}
	var samples []PeerSample
	for _, peer := range peers {
		point, ok := pointAtLabel(peer.Points, period)
		if !ok {
			section.Excluded = append(section.Excluded, peerExclusionOf(peer, period))
			continue
		}
		samples = append(samples, PeerSample{
			StockCode:  peer.StockCode,
			StockName:  peer.StockName,
			Duration:   point.Duration,
			Coverage:   point.Coverage,
			Indicators: valuesOf(point.Indicators),
			Amounts:    cloneAmounts(point.Amounts),
		})
		if durationRank(point.Duration) > durationRank(section.Duration) {
			section.Duration = point.Duration
		}
		if point.Year > section.Year {
			section.Year = point.Year
		}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].StockCode < samples[j].StockCode })
	sort.Slice(section.Excluded, func(i, j int) bool { return section.Excluded[i].StockCode < section.Excluded[j].StockCode })
	section.Samples = samples
	section.SampleSize = len(samples)

	if section.SampleSize < MinPeerSamples {
		section.Warnings = append(section.Warnings, Warning{
			Code: WarningInsufficientSamples,
			Message: fmt.Sprintf("有效样本 %d 家，少于 %d 家，不输出分位与排名",
				section.SampleSize, MinPeerSamples),
		})
	}

	for _, code := range indicatorCodes {
		ranks := make([]PeerRank, 0, len(samples))
		for _, sample := range samples {
			value, ok := sample.Indicators[code]
			if !ok {
				continue
			}
			ranks = append(ranks, PeerRank{
				StockCode: sample.StockCode, StockName: sample.StockName, Value: value,
			})
		}
		if len(ranks) == 0 {
			continue
		}
		item := IndicatorCrossSection{Code: code, Participants: len(ranks)}
		if len(ranks) >= MinPeerSamples {
			item.Distribution = distributionOf(ranks)
			item.Ranking = rankingOf(ranks)
		}
		section.Indicators = append(section.Indicators, item)
	}

	if section.Duration == DurationFiscalYear {
		section.Scale = industryScale(samples)
		section.Concentration = industryConcentration(samples)
	}
	section.Trend = industryTrend(peers, indicatorCodes)
	return section
}

// pointAtLabel 取标签完全匹配的期间点。
//
// 用标签而不是年份：fy(2024) 与 instant(2024-12-31) 在 dim_period 里是两行，
// 按年份匹配会把「年报」和「年末时点」当成同一个数。
func pointAtLabel(points []Point, label string) (Point, bool) {
	if label == "" {
		return Point{}, false
	}
	for _, point := range points {
		if point.Label == label {
			return point, true
		}
	}
	return Point{}, false
}

// peerExclusionOf 解释一只标的为什么没进横截面。
func peerExclusionOf(peer PeerSeries, period string) PeerExclusion {
	out := PeerExclusion{StockCode: peer.StockCode, StockName: peer.StockName}
	if len(peer.Points) > 0 {
		out.Reason = ExcludeMissingPeriod
		out.Detail = fmt.Sprintf("该标的没有 %s 的期间数据", period)
		return out
	}
	if len(peer.Excluded) == 0 {
		out.Reason = ExcludeNoReport
		out.Detail = "该标的没有任何已上传的报告"
		return out
	}
	// 一份报告都没有可用时，取最严重的原因作为标的级原因：
	// 「勾稽失败」比「还没解析完」更能解释为什么这家公司缺席。
	worst := peer.Excluded[0]
	for _, item := range peer.Excluded[1:] {
		if exclusionPriority(item.Reason) < exclusionPriority(worst.Reason) {
			worst = item
		}
	}
	out.Reason = worst.Reason
	out.Detail = worst.Detail
	if out.Detail == "" {
		out.Detail = worst.ReportName
	}
	return out
}

// exclusionPriority 给报告级排除原因排严重程度：数字越小越严重。
func exclusionPriority(reason string) int {
	switch reason {
	case ExcludeUnhealthy:
		return 0
	case ExcludeCurrencyMismatch:
		return 1
	case ExcludeNotParsed:
		return 2
	case ExcludeNoParseRun:
		return 3
	case ExcludeScopeMissing:
		return 4
	case ExcludeNoPeriod:
		return 5
	case ExcludeEmptyPeriod:
		return 6
	case ExcludeLowerGranularity:
		return 7
	case ExcludeSuperseded:
		return 8
	default:
		return 9
	}
}

// indicatorValues 把点上「有值」的指标提成裸数字。
func valuesOf(indicators map[string]IndicatorValue) map[string]float64 {
	if len(indicators) == 0 {
		return nil
	}
	out := make(map[string]float64, len(indicators))
	for code, value := range indicators {
		if value.Value == nil {
			continue
		}
		out[code] = *value.Value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneAmounts(amounts map[string]float64) map[string]float64 {
	if len(amounts) == 0 {
		return nil
	}
	out := make(map[string]float64, len(amounts))
	for code, value := range amounts {
		out[code] = value
	}
	return out
}

// distributionOf 计算分布；入参至少一个值。
func distributionOf(ranks []PeerRank) *Distribution {
	values := make([]float64, len(ranks))
	for i, item := range ranks {
		values[i] = item.Value
	}
	sort.Float64s(values)
	return &Distribution{
		Count:  len(values),
		Min:    values[0],
		P25:    quantileSorted(values, 0.25),
		Median: quantileSorted(values, 0.5),
		P75:    quantileSorted(values, 0.75),
		Max:    values[len(values)-1],
		Mean:   mean(values),
	}
}

// rankingOf 按值降序排名，同值同名次并跳号。
func rankingOf(ranks []PeerRank) []PeerRank {
	out := append([]PeerRank(nil), ranks...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		// 同值时按代码排序：名次相同，输出顺序仍要确定。
		return out[i].StockCode < out[j].StockCode
	})
	n := len(out)
	rank := 0
	for i := range out {
		if i == 0 || out[i].Value != out[i-1].Value {
			rank = i + 1
		}
		out[i].Rank = rank
		if n > 1 {
			percentile := float64(n-rank) / float64(n-1)
			out[i].Percentile = &percentile
		}
	}
	return out
}

// industryScale 汇总规模科目；一条都没有时返回 nil（而不是全 0 的假规模）。
func industryScale(samples []PeerSample) *IndustryScale {
	scale := IndustryScale{}
	found := false
	for _, sample := range samples {
		if value, ok := sample.Amounts[AccountRevenue]; ok {
			scale.Revenue += value
			found = true
		}
		if value, ok := sample.Amounts[AccountNetProfit]; ok {
			scale.NetProfit += value
			found = true
		}
		if value, ok := sample.Amounts[AccountTotalAssets]; ok {
			scale.TotalAssets += value
			found = true
		}
	}
	if !found {
		return nil
	}
	return &scale
}

// industryConcentration 计算 CR4 与 HHI。
//
// 只用营收为正的样本：0 或负数份额没有意义（负收入公司不该被算成
// 「一个小份额」再让其他份额加起来超过 1）。营收样本不足 5 家时返回 nil。
func industryConcentration(samples []PeerSample) *Concentration {
	revenues := make([]float64, 0, len(samples))
	for _, sample := range samples {
		if value, ok := sample.Amounts[AccountRevenue]; ok && value > 0 {
			revenues = append(revenues, value)
		}
	}
	if len(revenues) < MinPeerSamples {
		return nil
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(revenues)))
	total := 0.0
	for _, value := range revenues {
		total += value
	}
	top4 := 0.0
	for i := 0; i < 4 && i < len(revenues); i++ {
		top4 += revenues[i]
	}
	hhi := 0.0
	for _, value := range revenues {
		share := value / total
		hhi += share * share
	}
	return &Concentration{
		CR4:     top4 / total,
		HHI:     hhi,
		Members: len(revenues),
	}
}

// industryTrend 计算逐年中位数，只取年报点。
//
// 不把季报/半年报混进来：同一张趋势图上 fy 与 q 的中位数不在一个口径，
// 成员一换就会产生一个纯属披露节奏的跳变。
func industryTrend(peers []PeerSeries, indicatorCodes []string) []IndustryTrendPoint {
	type group struct {
		label   string
		year    int
		points  []Point
		members map[string]struct{}
	}
	groups := make(map[string]*group)
	for _, peer := range peers {
		for _, point := range peer.Points {
			if point.Duration != DurationFiscalYear {
				continue
			}
			g, ok := groups[point.Label]
			if !ok {
				g = &group{label: point.Label, year: point.Year, members: make(map[string]struct{})}
				groups[point.Label] = g
			}
			g.points = append(g.points, point)
			g.members[peer.StockCode] = struct{}{}
		}
	}

	out := make([]IndustryTrendPoint, 0, len(groups))
	for _, g := range groups {
		item := IndustryTrendPoint{
			Label:   g.label,
			Year:    g.year,
			Members: len(g.members),
			Medians: make(map[string]float64),
		}
		for _, code := range indicatorCodes {
			values := make([]float64, 0, len(g.points))
			for _, point := range g.points {
				value, ok := indicatorValue(point, code)
				if !ok {
					continue
				}
				values = append(values, value)
			}
			if len(values) == 0 {
				continue
			}
			sort.Float64s(values)
			item.Medians[code] = quantileSorted(values, 0.5)
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Year != out[j].Year {
			return out[i].Year < out[j].Year
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// quantileSorted 在**已排序**切片上求 p 分位（线性插值，p ∈ [0,1]）。
//
// 与 median 的定义一致：偶数个样本的中位数是中间两个的均值。
// 入参必须非空且已升序——这里不复制也不再排序，调用方负责。
func quantileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 1 {
		return sorted[len(sorted)-1]
	}
	position := p * float64(len(sorted)-1)
	lower := int(math.Floor(position))
	upper := int(math.Ceil(position))
	if lower == upper {
		return sorted[lower]
	}
	weight := position - float64(lower)
	return sorted[lower]*(1-weight) + sorted[upper]*weight
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	total := 0.0
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

// durationRank 给出期间粒度的优先级，用于混合样本时选中「最完整」的粒度。
func durationRank(duration string) int {
	switch duration {
	case DurationFiscalYear:
		return 4
	case DurationYTD:
		return 3
	case DurationQuarter:
		return 2
	case DurationInstant:
		return 1
	default:
		return 0
	}
}

// clone 返回深拷贝，供聚合在对外返回 payload 时隔离内部状态。
//
// 切片与 map 都复制一层：Payload 是不可变产物，调用方改到 CrossSection
// 里的任何一个 map 都不该反过来改掉已落库对象的字段。
func (c CrossSection) clone() CrossSection {
	out := c
	out.Samples = make([]PeerSample, len(c.Samples))
	for i, sample := range c.Samples {
		out.Samples[i] = PeerSample{
			StockCode: sample.StockCode, StockName: sample.StockName,
			Duration: sample.Duration, Coverage: sample.Coverage,
			Indicators: cloneValues(sample.Indicators), Amounts: cloneAmounts(sample.Amounts),
		}
	}
	out.Excluded = append([]PeerExclusion(nil), c.Excluded...)
	out.Indicators = make([]IndicatorCrossSection, len(c.Indicators))
	for i, item := range c.Indicators {
		copied := item
		if item.Distribution != nil {
			distribution := *item.Distribution
			copied.Distribution = &distribution
		}
		copied.Ranking = append([]PeerRank(nil), item.Ranking...)
		for j := range copied.Ranking {
			if copied.Ranking[j].Percentile == nil {
				continue
			}
			percentile := *copied.Ranking[j].Percentile
			copied.Ranking[j].Percentile = &percentile
		}
		out.Indicators[i] = copied
	}
	if c.Scale != nil {
		scale := *c.Scale
		out.Scale = &scale
	}
	if c.Concentration != nil {
		concentration := *c.Concentration
		out.Concentration = &concentration
	}
	out.Trend = make([]IndustryTrendPoint, len(c.Trend))
	for i, point := range c.Trend {
		copied := point
		copied.Medians = cloneValues(point.Medians)
		out.Trend[i] = copied
	}
	out.Warnings = append([]Warning(nil), c.Warnings...)
	return out
}

func cloneValues(values map[string]float64) map[string]float64 {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]float64, len(values))
	for key, value := range values {
		out[key] = value
	}
	return out
}
