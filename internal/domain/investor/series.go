package investor

import "time"

// 指标在序列点里的状态。
//
// 与 indicator.Result.Status 刻意不同名：indicator 用 undefined 表示「算不出来」，
// 而产物里的 missing 更贴近阅读者的问题——「这里缺一个数，缺的原因是 Reason」。
// 两者之间的映射只在 collect 一处发生，上游改词不会破坏已生成产物。
const (
	// IndicatorOK 表示这个期间该指标有值。
	IndicatorOK = "ok"
	// IndicatorMissing 表示这个期间该指标算不出来；Value 为 nil，Reason 必填。
	IndicatorMissing = "missing"
)

// 报告被排除出序列的原因（机器可读，前端据此分组）。
const (
	// ExcludeNotParsed 报告还没解析完成（uploaded / parsing / failed）。
	ExcludeNotParsed = "not_parsed"
	// ExcludeNoParseRun 报告状态是 parsed，但没有成功的解析产物。
	ExcludeNoParseRun = "no_parse_run"
	// ExcludeScopeMissing 没有所选口径的报表（例如只有合并报表却要母公司口径）。
	ExcludeScopeMissing = "scope_missing"
	// ExcludeNoPeriod 报表没有本期列绑定，无法定位期间。
	ExcludeNoPeriod = "no_period"
	// ExcludeEmptyPeriod 本期列没有解析出任何数值，这份报告进不了序列。
	ExcludeEmptyPeriod = "empty_period"
	// ExcludeCurrencyMismatch 币种不是人民币，不做汇率折算，整份排除。
	ExcludeCurrencyMismatch = "currency_mismatch"
	// ExcludeUnhealthy 勾稽校验失败。错误的地基上算出来的趋势比没有更危险。
	ExcludeUnhealthy = "unhealthy"
	// ExcludeLowerGranularity 同一年已有年报，季报/半年报被年报取代。
	ExcludeLowerGranularity = "lower_granularity"
	// ExcludeSuperseded 同一期间存在更新的报告（重述），旧版本让位。
	ExcludeSuperseded = "superseded"
)

// 序列级警告码。
const (
	// WarningInsufficientHistory 完整期间不足两个，不给趋势。
	WarningInsufficientHistory = "insufficient_history"
	// WarningInterimOnly 全部期间都来自季报/半年报，没有一份年报。
	WarningInterimOnly = "interim_only"
	// WarningRestated 某个期间存在重述，已采用更新的一份。
	WarningRestated = "restated"
)

// MinTrendPoints 是给出趋势所需的最少期间数。
const MinTrendPoints = 2

// 期间粒度，用来比较「同一年里哪份报告更完整」。
//
// 顺序即优先级：年报 > 半年报/季报累计 > 单季 > 时点。
const (
	DurationFiscalYear = "fy"
	DurationYTD        = "ytd"
	DurationQuarter    = "q"
	DurationInstant    = "instant"
)

// Point 是序列里的一个期间点。
//
// 它是产物的一部分，刻意不直接复用 indicator.Result：指标定义会持续演进，
// 而已经生成的分析产物要能原样读回来。字段只增不改。
type Point struct {
	// Label 是规范期间标签，如 2024-12-31。
	Label string
	Year  int
	// Duration 是期间类型（fy / ytd / q / instant）。同一年只保留一个点，
	// 它的粒度说明这个数字覆盖多长时间，消费方据此决定能不能做同比。
	Duration string
	// Quarter 仅在 Duration 为 q 时非 0。
	Quarter int
	// ReportID / Revision / ParsedAt 指向数据来源，便于复核。
	ReportID string
	Revision int
	ParsedAt time.Time
	// Healthy 是**整份报告**的勾稽结论。勾稽是对报告的判断，不随取哪一列变化。
	Healthy bool
	// Restated 表示该期间存在更早的一份报告，本点来自重述后的版本。
	Restated bool
	// Coverage 是这一点上 must 级科目的映射情况。
	// 覆盖率不足时结论该说「数据还没准备好」，而不是把缺失当成 0。
	Coverage Coverage
	// Indicators 按指标代码存放；缺失的指标同样出现，附带 Reason。
	Indicators map[string]IndicatorValue
	// Amounts 是本期换算成元后的科目原值（只含有值的已映射科目）。
	// 存科目而不是指标，行业规模、集中度这类聚合才有原料，且不必回查报告。
	Amounts map[string]float64
}

// Coverage 是必填科目的映射情况。
//
// 只有两个数：must 级的科目总数与已映射数。不在这里存缺失清单——
// 那是报告的映射明细，序列点只需要「够不够做结论」这一个判断。
type Coverage struct {
	MustTotal  int
	MustMapped int
}

// Ratio 返回映射率；没有科目清单（MustTotal 为 0）时返回 false，
// 表示「不知道覆盖情况」，不能当成 0% 去触发告警。
func (c Coverage) Ratio() (float64, bool) {
	if c.MustTotal <= 0 {
		return 0, false
	}
	return float64(c.MustMapped) / float64(c.MustTotal), true
}

// IndicatorValue 是某个指标在某一点上的值。
type IndicatorValue struct {
	Value  *float64
	Status string
	Reason string
}

// ExcludedReport 记录一份没有进入序列的报告及其原因。
//
// 必须输出给前端：用户看到「2023 年缺一年」，第一反应是数据丢了；
// 只有明确写着「该报告勾稽失败」或「该报告是季报，已被年报取代」，
// 结论才是可复核的。
type ExcludedReport struct {
	ReportID   string
	ReportName string
	// Period 是该报告解析出的期间标签，未解析时为空。
	Period   string
	ParsedAt *time.Time
	// Reason 是 Exclude* 常量之一。
	Reason string
	// Detail 是一句人话，说明为什么排除。
	Detail string
}

// Warning 是序列级提示，例如期间不足、存在重述。
type Warning struct {
	// Code 是 Warning* 常量之一。
	Code    string
	Message string
}

// Series 是一只标的的期间序列。
//
// Points 按期间升序，一年一点；Excluded 与 Warnings 一并返回，
// 让调用方能在给出结论的同时交代「哪些数据没有用、为什么」。
type Series struct {
	StockCode string
	Scope     string
	Points    []Point
	Excluded  []ExcludedReport
	Warnings  []Warning
}

// Latest 返回最新的一个点。
func (s Series) Latest() (Point, bool) {
	if len(s.Points) == 0 {
		return Point{}, false
	}
	return s.Points[len(s.Points)-1], true
}

// HasTrend 判断是否有足够的期间给出趋势。
func (s Series) HasTrend() bool { return len(s.Points) >= MinTrendPoints }
