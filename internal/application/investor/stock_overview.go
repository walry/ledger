package investor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// StockOverviewCommand 是个股概览的输入。
type StockOverviewCommand struct {
	StockCode string
	// Scope 为空时按合并报表口径；母公司口径只允许显式指定。
	Scope string
}

// StockOverviewResult 是个股概览（查询响应，字段 PascalCase）。
//
// Points 之外还要带 Excluded 与 Sources：用户看到「2023 年缺了一年」时，
// 必须能查到是因为勾稽失败、还是被年报取代、还是根本没传。
type StockOverviewResult struct {
	StockCode    string
	CompanyName  string
	IndustryCode string
	IndustryName string
	Currency     string
	Scope        string
	Points       []SeriesPointDTO
	Excluded     []ExcludedReportDTO
	Warnings     []WarningDTO
	// Conclusions 是派生结论（趋势/质量/风险），与 M3 异步产物同一套纯函数。
	// 概览里就给出来：这些结论只依赖序列，不需要模型，多等一步没有意义。
	Conclusions []ConclusionDTO
	// Sources 指向每个点的来源报告，供前端做「点一下回到报告」。
	Sources []OverviewSourceDTO
}

// SeriesPointDTO 是序列点。
type SeriesPointDTO struct {
	Label    string
	Year     int
	Duration string
	Quarter  int
	ReportID string
	Revision int
	ParsedAt time.Time
	Healthy  bool
	Restated bool
	// Coverage 是必填科目的映射情况；MustTotal 为 0 表示没有科目清单。
	Coverage CoverageDTO
	// Indicators 缺失的指标同样返回，Status=missing 且 Reason 说明原因。
	Indicators map[string]IndicatorValueDTO
	Amounts    map[string]float64
}

// CoverageDTO 是必填科目的映射率。
type CoverageDTO struct {
	MustTotal  int
	MustMapped int
}

// ConclusionDTO 是一条派生结论。
type ConclusionDTO struct {
	Code     string
	Level    string
	Message  string
	Evidence []EvidenceDTO
}

// EvidenceDTO 是结论背后的一个数；Value 为 nil 表示报告级证据（没有数值）。
type EvidenceDTO struct {
	Source string
	Code   string
	Period string
	Value  *float64
}

// IndicatorValueDTO 是某个指标在某一点上的值。
type IndicatorValueDTO struct {
	Value  *float64
	Status string
	Reason string
}

// ExcludedReportDTO 是被排除的报告。
type ExcludedReportDTO struct {
	ReportID   string
	ReportName string
	Period     string
	ParsedAt   *time.Time
	Reason     string
	Detail     string
}

// WarningDTO 是序列级提示。
type WarningDTO struct {
	Code    string
	Message string
}

// OverviewSourceDTO 是数据来源。
type OverviewSourceDTO struct {
	ReportID string
	Revision int
	Period   string
	ParsedAt time.Time
}

// StockOverviewUseCase 组装个股概览。
//
// 同步返回：只加载该股票的几份快照，毫秒级；完整分析要扫行业并调模型，
// 走异步产物（M3）。两者共用 SeriesCollector，页面上看到的数就是分析用的数。
type StockOverviewUseCase struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	collector  *SeriesCollector
}

// NewStockOverviewUseCase 创建个股概览用例。
func NewStockOverviewUseCase(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	collector *SeriesCollector,
) *StockOverviewUseCase {
	return &StockOverviewUseCase{stocks: stocks, industries: industries, collector: collector}
}

// Execute 执行查询。
//
// 概览以「已登记的标的」为前提：没有登记说明用户还没把它当作自选，
// 列表页的未归类清单才是入口。报告本身仍可通过报告模块访问。
func (uc *StockOverviewUseCase) Execute(ctx context.Context, cmd StockOverviewCommand) (StockOverviewResult, error) {
	scope, err := parseOverviewScope(cmd.Scope)
	if err != nil {
		return StockOverviewResult{}, err
	}
	code, err := ddd.ParseStockCode(cmd.StockCode)
	if err != nil {
		return StockOverviewResult{}, err
	}
	stock, err := uc.stocks.FindByCode(ctx, code)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return StockOverviewResult{}, err
		}
		return StockOverviewResult{}, fmt.Errorf("investor: load stock: %w", err)
	}

	series, err := uc.collector.Collect(ctx, code, scope)
	if err != nil {
		return StockOverviewResult{}, err
	}

	result := StockOverviewResult{
		StockCode:    stock.Code().String(),
		CompanyName:  stock.Name(),
		IndustryCode: stock.IndustryCode(),
		Currency:     stock.Currency(),
		Scope:        series.Scope,
		Points:       make([]SeriesPointDTO, 0, len(series.Points)),
		Excluded:     make([]ExcludedReportDTO, 0, len(series.Excluded)),
		Warnings:     make([]WarningDTO, 0, len(series.Warnings)),
		Sources:      make([]OverviewSourceDTO, 0, len(series.Points)),
	}
	if name, err := uc.industryName(ctx, stock.IndustryCode()); err != nil {
		return StockOverviewResult{}, err
	} else {
		result.IndustryName = name
	}

	// 点/排除/结论的 DTO 转换与产物查询共用（见 get_analysis.go）：
	// 同一个数字在两个页面不该有两种字段名。
	for _, point := range series.Points {
		result.Points = append(result.Points, pointDTO(point))
		result.Sources = append(result.Sources, OverviewSourceDTO{
			ReportID: point.ReportID,
			Revision: point.Revision,
			Period:   point.Label,
			ParsedAt: point.ParsedAt,
		})
	}
	for _, item := range series.Excluded {
		result.Excluded = append(result.Excluded, excludedDTO(item))
	}
	for _, item := range series.Warnings {
		result.Warnings = append(result.Warnings, WarningDTO{Code: item.Code, Message: item.Message})
	}
	for _, conclusion := range domain.Analyze(series) {
		result.Conclusions = append(result.Conclusions, conclusionDTO(conclusion))
	}
	return result, nil
}

// evidenceDTOs 转换证据列表；没有证据时返回 nil，序列化成 null 而不是 []。
func evidenceDTOs(items []domain.Evidence) []EvidenceDTO {
	if len(items) == 0 {
		return nil
	}
	out := make([]EvidenceDTO, 0, len(items))
	for _, item := range items {
		out = append(out, EvidenceDTO{
			Source: item.Source, Code: item.Code, Period: item.Period, Value: item.Value,
		})
	}
	return out
}

// industryName 返回行业中文名；未归类或字典里查不到时返回空串。
//
// 行业名只是展示用，查不到不该让整页失败：行业代码有外键约束，
// 真正的脏数据在写入时就已经被挡住了。
func (uc *StockOverviewUseCase) industryName(ctx context.Context, code string) (string, error) {
	if code == "" {
		return "", nil
	}
	industry, err := uc.industries.Find(ctx, code)
	if err != nil {
		if errors.Is(err, domain.ErrIndustryNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("investor: load industry: %w", err)
	}
	return industry.Name, nil
}

// parseOverviewScope 与报告指标接口保持同一套口径取值。
func parseOverviewScope(raw string) (reportdomain.StatementScope, error) {
	scope := strings.TrimSpace(raw)
	if scope == "" {
		return reportdomain.ScopeConsolidated, nil
	}
	if scope != "consolidated" && scope != "parent" {
		return "", fmt.Errorf("investor: unknown scope %q", raw)
	}
	return reportdomain.StatementScope(scope), nil
}
