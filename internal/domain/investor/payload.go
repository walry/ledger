package investor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Kind 是分析产物的对象类型。
type Kind string

const (
	// KindStock 是个股分析（单只标的的期间序列）。
	KindStock Kind = "stock"
	// KindIndustry 是行业分析（横截面），M4 落地。
	//
	// 现在就把常量定下来，是为了让 submit 能明确拒绝它，
	// 而不是把行业代码当成股票代码悄悄跑出一份个股产物。
	KindIndustry Kind = "industry"
)

// Valid 判断类型是否受支持。
func (k Kind) Valid() bool { return k == KindStock || k == KindIndustry }

// Payload 是一次分析产物的完整数值内容。
//
// 它是**产物**而不是取数中间结果：字段只增不改，且刻意不复用 Series
// （Series 是取数入口的返回类型，会随取数逻辑演进）。已经生成的产物要能
// 原样读回来，所以这里的切片/结论全部是快照，不持有指针。
//
// Payload 一经写入即不可变。revision 变的是数据，不是这份结构。
type Payload struct {
	Kind Kind
	// Subject 是对象代码：个股为归一化股票代码（600519.SH）。
	Subject string
	// SubjectName 是公司名或行业名，仅用于展示。
	SubjectName  string
	IndustryCode string
	IndustryName string
	// Scope 是报表口径（consolidated / parent）。
	Scope string
	// FromYear / ToYear 是序列实际覆盖的年份，用于回答「这份分析算了几年」。
	FromYear int
	ToYear   int
	Points   []Point
	Excluded []ExcludedReport
	Warnings []Warning
	// Conclusions 是派生结论，按固定顺序（趋势→质量→资本回报→风险）。
	Conclusions []Conclusion

	// CrossSection 是行业产物的横截面内容；个股产物为 nil。
	//
	// 用指针区分「不是行业」与「行业但没样本」：前者整块不出现，
	// 后者会有一个 SampleSize=0 且带 insufficient_samples 警告的结构。
	// 个股产物的 Points 与行业产物的 CrossSection 互斥，由 Kind 决定读哪一个。
	CrossSection *CrossSection
}

// NewStockPayload 把取数结果固化成个股产物内容。
//
// 年份区间由点集推导而不是由调用方传入：调用方传的区间与实际点可能不一致
// （例如用户要求 2020-2024 但只上传了三年），产物里应当记录**实际**覆盖范围。
func NewStockPayload(s Series, subjectName, industryCode, industryName string) Payload {
	points := make([]Point, len(s.Points))
	copy(points, s.Points)
	excluded := make([]ExcludedReport, len(s.Excluded))
	copy(excluded, s.Excluded)
	warnings := make([]Warning, len(s.Warnings))
	copy(warnings, s.Warnings)

	payload := Payload{
		Kind:         KindStock,
		Subject:      s.StockCode,
		SubjectName:  subjectName,
		IndustryCode: industryCode,
		IndustryName: industryName,
		Scope:        s.Scope,
		Points:       points,
		Excluded:     excluded,
		Warnings:     warnings,
		// 结论由序列直接派生，和数字一起固化：否则指纹只覆盖数字不覆盖结论，
		// 「同一份数字配两份不同的结论」就会在复用判定之外悄悄发生。
		Conclusions: Analyze(s),
	}
	if len(points) > 0 {
		payload.FromYear = points[0].Year
		payload.ToYear = points[len(points)-1].Year
	}
	return payload
}

// NewIndustryPayload 把行业横截面固化成行业产物内容。
//
// 年份区间优先取趋势覆盖的范围：横截面只是其中一年，趋势才是产物真正的
// 时间跨度；没有趋势时退回到横截面期间所在年份。
// 警告同时写进 Payload.Warnings 与 CrossSection.Warnings：前者让两种产物
// 的响应形状一致，后者让 CrossSection 单独被读取时信息完整。
func NewIndustryPayload(
	section CrossSection, industryCode, industryName, scope string,
) Payload {
	copied := section.clone()
	out := Payload{
		Kind:         KindIndustry,
		Subject:      industryCode,
		SubjectName:  industryName,
		IndustryCode: industryCode,
		IndustryName: industryName,
		Scope:        scope,
		Warnings:     append([]Warning(nil), section.Warnings...),
		CrossSection: &copied,
	}
	switch {
	case len(section.Trend) > 0:
		out.FromYear = section.Trend[0].Year
		out.ToYear = section.Trend[len(section.Trend)-1].Year
	case section.Year > 0:
		out.FromYear = section.Year
		out.ToYear = section.Year
	}
	return out
}

// Fingerprint 是产物数值内容的指纹。
//
// 用内容而不是「报告 id + revision」做指纹，是因为影响数字的东西不止重解析：
// 人工校对（report_fact_overrides）同样会改变指标值，却不会产生新的 ParseRun。
// 用内容做指纹，两件事一次覆盖，而且「同样的内容 = 同一份产物」本身就是
// 复用的定义。
//
// JSON 编码是确定性的：Go 会按 key 排序 map，切片保持原序，而结论与排除清单
// 在生成时已排好序（见 sortExcluded 与 Analyze 的固定顺序）。因此同一输入
// 永远得到同一指纹——这是产物能当缓存键的前提。
func (p Payload) Fingerprint() (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		// 唯一现实的可能是指标里出现 NaN / Inf（除零后的脏数据）。
		// 这时不能退回「时间戳指纹」——那会让复用在无声中失效，
		// 也不能返回空串——那会让不同产物撞同一个键。直接拒绝生成。
		return "", fmt.Errorf("investor: encode payload: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Years 返回序列覆盖的年数（含首尾）。
func (p Payload) Years() int {
	if p.FromYear == 0 || p.ToYear < p.FromYear {
		return 0
	}
	return p.ToYear - p.FromYear + 1
}

// IsEmpty 判断产物是否没有任何可解读的数值。
//
// 行业产物没有 Points（它的主体是横截面），所以不能只看 Points：
// 那会把一份样本充足的行业产物判成空，进而让解读直接失败。
func (p Payload) IsEmpty() bool {
	if p.Kind == KindIndustry {
		return p.CrossSection == nil || p.CrossSection.SampleSize == 0
	}
	return len(p.Points) == 0
}
