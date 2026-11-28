package investor

import (
	"context"

	domain "github.com/walry/ledger/internal/domain/investor"
)

// IndustryOverviewCommand 是行业概览的输入。
type IndustryOverviewCommand struct {
	IndustryCode string
	// Scope 为空时按合并报表口径。
	Scope string
	// Period 为空时自动选择样本中出现次数最多的最新年报期间。
	Period string
}

// IndustryOverviewResult 是行业概览（查询响应，PascalCase）。
//
// 只有头部信息在横截面之外：行业名、口径与登记数。成员、分布、集中度、
// 趋势全部复用产物里的 CrossSectionDTO——同一个横截面在概览页和产物里
// 不该有两种字段名。
type IndustryOverviewResult struct {
	IndustryCode string
	IndustryName string
	Scope        string
	// Candidates 是该行业下登记的标的数；等于 SampleSize + len(Excluded)。
	Candidates   int
	CrossSection CrossSectionDTO
}

// CrossSectionDTO 是行业横截面。
type CrossSectionDTO struct {
	Period     string
	Year       int
	Duration   string
	SampleSize int
	// Registered = SampleSize + len(Excluded)：候选标的必须全部有交代。
	Registered    int
	Samples       []PeerSampleDTO
	Excluded      []PeerExclusionDTO
	Indicators    []IndicatorDistributionDTO
	Scale         *IndustryScaleDTO
	Concentration *ConcentrationDTO
	Trend         []IndustryTrendPointDTO
	Warnings      []WarningDTO
}

// PeerSampleDTO 是一个进入横截面的样本。
type PeerSampleDTO struct {
	StockCode  string
	StockName  string
	Coverage   CoverageDTO
	Indicators map[string]float64
	Amounts    map[string]float64
}

// PeerExclusionDTO 是一个没有进入横截面的标的。
type PeerExclusionDTO struct {
	StockCode string
	StockName string
	Reason    string
	Detail    string
}

// DistributionDTO 是一个指标的分布；样本不足时整个字段为 null。
type DistributionDTO struct {
	Count  int
	Min    float64
	P25    float64
	Median float64
	P75    float64
	Max    float64
	Mean   float64
}

// PeerRankDTO 是一个标的在一个指标上的名次。
type PeerRankDTO struct {
	StockCode  string
	StockName  string
	Value      float64
	Rank       int
	Percentile *float64
}

// IndicatorDistributionDTO 是一个指标的横截面。
type IndicatorDistributionDTO struct {
	Code         string
	Participants int
	Distribution *DistributionDTO
	Ranking      []PeerRankDTO
}

// IndustryScaleDTO 是行业规模合计（元）。
type IndustryScaleDTO struct {
	Revenue     float64
	NetProfit   float64
	TotalAssets float64
}

// ConcentrationDTO 是行业集中度；CR4/HHI 只在年报口径且成员 >= 5 时有值。
type ConcentrationDTO struct {
	CR4     float64
	HHI     float64
	Members int
}

// IndustryTrendPointDTO 是某一期间的行业指标中位数。
type IndustryTrendPointDTO struct {
	Label   string
	Year    int
	Members int
	Medians map[string]float64
}

// IndustryOverviewUseCase 组装行业概览。
//
// 同步返回：只读本用户的报告快照与行业/标的表，不调模型。
// 需要 LLM 解读的完整行业分析走 POST /investor/analyses（kind=industry）。
type IndustryOverviewUseCase struct {
	collector *IndustryCollector
}

// NewIndustryOverviewUseCase 创建行业概览用例。
func NewIndustryOverviewUseCase(collector *IndustryCollector) *IndustryOverviewUseCase {
	return &IndustryOverviewUseCase{collector: collector}
}

// Execute 执行查询。
func (uc *IndustryOverviewUseCase) Execute(
	ctx context.Context, cmd IndustryOverviewCommand,
) (IndustryOverviewResult, error) {
	scope, err := parseOverviewScope(cmd.Scope)
	if err != nil {
		return IndustryOverviewResult{}, err
	}
	result, err := uc.collector.Collect(ctx, cmd.IndustryCode, scope, cmd.Period)
	if err != nil {
		return IndustryOverviewResult{}, err
	}
	return IndustryOverviewResult{
		IndustryCode: result.Industry.Code,
		IndustryName: result.Industry.Name,
		Scope:        result.Scope,
		Candidates:   result.Candidates,
		CrossSection: crossSectionDTO(result.Section),
	}, nil
}

// crossSectionDTO 转换横截面；概览与产物共用。
func crossSectionDTO(section domain.CrossSection) CrossSectionDTO {
	out := CrossSectionDTO{
		Period:     section.Period,
		Year:       section.Year,
		Duration:   section.Duration,
		SampleSize: section.SampleSize,
		Registered: section.Registered(),
		Samples:    make([]PeerSampleDTO, 0, len(section.Samples)),
		Excluded:   make([]PeerExclusionDTO, 0, len(section.Excluded)),
		Indicators: make([]IndicatorDistributionDTO, 0, len(section.Indicators)),
		Trend:      make([]IndustryTrendPointDTO, 0, len(section.Trend)),
		Warnings:   make([]WarningDTO, 0, len(section.Warnings)),
	}
	for _, sample := range section.Samples {
		out.Samples = append(out.Samples, PeerSampleDTO{
			StockCode:  sample.StockCode,
			StockName:  sample.StockName,
			Coverage:   CoverageDTO{MustTotal: sample.Coverage.MustTotal, MustMapped: sample.Coverage.MustMapped},
			Indicators: sample.Indicators,
			Amounts:    sample.Amounts,
		})
	}
	for _, item := range section.Excluded {
		out.Excluded = append(out.Excluded, PeerExclusionDTO{
			StockCode: item.StockCode, StockName: item.StockName,
			Reason: item.Reason, Detail: item.Detail,
		})
	}
	for _, item := range section.Indicators {
		out.Indicators = append(out.Indicators, IndicatorDistributionDTO{
			Code:         item.Code,
			Participants: item.Participants,
			Distribution: distributionDTO(item.Distribution),
			Ranking:      peerRanksDTO(item.Ranking),
		})
	}
	if section.Scale != nil {
		out.Scale = &IndustryScaleDTO{
			Revenue:     section.Scale.Revenue,
			NetProfit:   section.Scale.NetProfit,
			TotalAssets: section.Scale.TotalAssets,
		}
	}
	if section.Concentration != nil {
		out.Concentration = &ConcentrationDTO{
			CR4: section.Concentration.CR4, HHI: section.Concentration.HHI,
			Members: section.Concentration.Members,
		}
	}
	for _, point := range section.Trend {
		out.Trend = append(out.Trend, IndustryTrendPointDTO{
			Label: point.Label, Year: point.Year, Members: point.Members, Medians: point.Medians,
		})
	}
	for _, item := range section.Warnings {
		out.Warnings = append(out.Warnings, WarningDTO{Code: item.Code, Message: item.Message})
	}
	return out
}

func distributionDTO(distribution *domain.Distribution) *DistributionDTO {
	if distribution == nil {
		return nil
	}
	return &DistributionDTO{
		Count:  distribution.Count,
		Min:    distribution.Min,
		P25:    distribution.P25,
		Median: distribution.Median,
		P75:    distribution.P75,
		Max:    distribution.Max,
		Mean:   distribution.Mean,
	}
}

func peerRanksDTO(ranks []domain.PeerRank) []PeerRankDTO {
	if len(ranks) == 0 {
		return nil
	}
	out := make([]PeerRankDTO, 0, len(ranks))
	for _, item := range ranks {
		out = append(out, PeerRankDTO{
			StockCode: item.StockCode, StockName: item.StockName,
			Value: item.Value, Rank: item.Rank, Percentile: item.Percentile,
		})
	}
	return out
}
