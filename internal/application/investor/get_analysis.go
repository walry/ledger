package investor

import (
	"context"
	"errors"
	"fmt"
	"time"

	domain "github.com/walry/ledger/internal/domain/investor"
)

// GetAnalysisCommand 是查询单份产物的输入。
type GetAnalysisCommand struct {
	AnalysisID string
}

// AnalysisPayloadDTO 是产物里的数值内容（查询响应，PascalCase）。
//
// 与个股概览的 DTO 刻意共用点/结论/排除项类型：同一个数字在两个页面
// 不应该有两种字段名，否则前端要为「概览的 ROE」和「产物的 ROE」写两套渲染。
type AnalysisPayloadDTO struct {
	Kind         string
	Subject      string
	SubjectName  string
	IndustryCode string
	IndustryName string
	Scope        string
	FromYear     int
	ToYear       int
	Years        int
	Points       []SeriesPointDTO
	Excluded     []ExcludedReportDTO
	Warnings     []WarningDTO
	Conclusions  []ConclusionDTO
	// CrossSection 只出现在行业产物里；个股产物为 null。
	CrossSection *CrossSectionDTO
}

// GetAnalysisResult 是单份产物的完整响应。
type GetAnalysisResult struct {
	AnalysisID       string
	Kind             string
	Subject          string
	Revision         int
	Status           string
	Fingerprint      string
	Payload          AnalysisPayloadDTO
	Narrative        string
	NarrativeErr     string
	ModelConfigID    string
	PromptVersion    string
	IncludeNarrative bool
	CreatedAt        time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
}

// GetAnalysisUseCase 查询单份产物。
type GetAnalysisUseCase struct {
	runs domain.AnalysisRepository
}

// NewGetAnalysisUseCase 创建查询用例。
func NewGetAnalysisUseCase(runs domain.AnalysisRepository) *GetAnalysisUseCase {
	return &GetAnalysisUseCase{runs: runs}
}

// Execute 执行查询。
//
// 不按状态过滤：queued / running 也要能查，页面靠状态决定是显示「分析中」
// 还是产物内容；这正是前端 2s 轮询的依据。
func (uc *GetAnalysisUseCase) Execute(ctx context.Context, cmd GetAnalysisCommand) (GetAnalysisResult, error) {
	run, err := uc.runs.FindByID(ctx, domain.NewAnalysisRunId(cmd.AnalysisID))
	if err != nil {
		if errors.Is(err, domain.ErrAnalysisNotFound) {
			return GetAnalysisResult{}, err
		}
		return GetAnalysisResult{}, fmt.Errorf("investor: load analysis: %w", err)
	}
	return GetAnalysisResult{
		AnalysisID:       run.ID().String(),
		Kind:             string(run.Kind()),
		Subject:          run.Subject(),
		Revision:         run.Revision(),
		Status:           string(run.Status()),
		Fingerprint:      run.Fingerprint(),
		Payload:          payloadDTO(run.Payload()),
		Narrative:        run.Narrative(),
		NarrativeErr:     run.NarrativeErr(),
		ModelConfigID:    run.ModelConfigID(),
		PromptVersion:    run.PromptVersion(),
		IncludeNarrative: run.IncludeNarrative(),
		CreatedAt:        run.CreatedAt(),
		StartedAt:        run.StartedAt(),
		FinishedAt:       run.FinishedAt(),
	}, nil
}

// payloadDTO 转换数值产物。
func payloadDTO(p domain.Payload) AnalysisPayloadDTO {
	out := AnalysisPayloadDTO{
		Kind:         string(p.Kind),
		Subject:      p.Subject,
		SubjectName:  p.SubjectName,
		IndustryCode: p.IndustryCode,
		IndustryName: p.IndustryName,
		Scope:        p.Scope,
		FromYear:     p.FromYear,
		ToYear:       p.ToYear,
		Years:        p.Years(),
		Points:       make([]SeriesPointDTO, 0, len(p.Points)),
		Excluded:     make([]ExcludedReportDTO, 0, len(p.Excluded)),
		Warnings:     make([]WarningDTO, 0, len(p.Warnings)),
	}
	for _, point := range p.Points {
		out.Points = append(out.Points, pointDTO(point))
	}
	for _, item := range p.Excluded {
		out.Excluded = append(out.Excluded, excludedDTO(item))
	}
	for _, item := range p.Warnings {
		out.Warnings = append(out.Warnings, WarningDTO{Code: item.Code, Message: item.Message})
	}
	for _, conclusion := range p.Conclusions {
		out.Conclusions = append(out.Conclusions, conclusionDTO(conclusion))
	}
	if p.CrossSection != nil {
		section := crossSectionDTO(*p.CrossSection)
		out.CrossSection = &section
	}
	return out
}

// pointDTO 转换一个序列点。概览与产物共用，避免两处字段名漂移。
func pointDTO(point domain.Point) SeriesPointDTO {
	indicators := make(map[string]IndicatorValueDTO, len(point.Indicators))
	for code, value := range point.Indicators {
		indicators[code] = IndicatorValueDTO{
			Value: value.Value, Status: value.Status, Reason: value.Reason,
		}
	}
	return SeriesPointDTO{
		Label:      point.Label,
		Year:       point.Year,
		Duration:   point.Duration,
		Quarter:    point.Quarter,
		ReportID:   point.ReportID,
		Revision:   point.Revision,
		ParsedAt:   point.ParsedAt,
		Healthy:    point.Healthy,
		Restated:   point.Restated,
		Coverage:   CoverageDTO{MustTotal: point.Coverage.MustTotal, MustMapped: point.Coverage.MustMapped},
		Indicators: indicators,
		Amounts:    point.Amounts,
	}
}

func excludedDTO(item domain.ExcludedReport) ExcludedReportDTO {
	return ExcludedReportDTO{
		ReportID:   item.ReportID,
		ReportName: item.ReportName,
		Period:     item.Period,
		ParsedAt:   item.ParsedAt,
		Reason:     item.Reason,
		Detail:     item.Detail,
	}
}

func conclusionDTO(conclusion domain.Conclusion) ConclusionDTO {
	return ConclusionDTO{
		Code:     conclusion.Code,
		Level:    conclusion.Level,
		Message:  conclusion.Message,
		Evidence: evidenceDTOs(conclusion.Evidence),
	}
}
