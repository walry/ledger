package investor

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// ListAnalysesCommand 是产物列表的输入。
type ListAnalysesCommand struct {
	Kind    string
	Subject string
	// AllRevisions 为 false 时每个标的只返回最新一版（列表页默认认知）。
	AllRevisions bool
	Offset       int
	Limit        int
}

// AnalysisSummaryDTO 是列表项（不含 payload：列表页只要状态与区间，
// 把每年几十个指标一起传回去会让接口从几 KB 变成几百 KB）。
type AnalysisSummaryDTO struct {
	AnalysisID   string
	Kind         string
	Subject      string
	SubjectName  string
	Revision     int
	Status       string
	FromYear     int
	ToYear       int
	Years        int
	HasNarrative bool
	NarrativeErr string
	CreatedAt    time.Time
	FinishedAt   *time.Time
}

// ListAnalysesResult 是产物列表。
type ListAnalysesResult struct {
	Analyses []AnalysisSummaryDTO
	Total    int64
}

// ListAnalysesUseCase 查询产物列表。
type ListAnalysesUseCase struct {
	runs domain.AnalysisRepository
}

// NewListAnalysesUseCase 创建列表用例。
func NewListAnalysesUseCase(runs domain.AnalysisRepository) *ListAnalysesUseCase {
	return &ListAnalysesUseCase{runs: runs}
}

// Execute 执行查询。
//
// 默认 limit 取 10：产物永久保留、只增版本，列表页不设上限的话，
// 一个常看的标的几年后会把首页撑满历史版本。
func (uc *ListAnalysesUseCase) Execute(ctx context.Context, cmd ListAnalysesCommand) (ListAnalysesResult, error) {
	kind := domain.Kind(strings.TrimSpace(cmd.Kind))
	if kind != "" && !kind.Valid() {
		return ListAnalysesResult{}, fmt.Errorf("%w: %s", ErrAnalysisKindUnsupported, kind)
	}
	limit := cmd.Limit
	if limit <= 0 {
		limit = 10
	}
	subject := strings.TrimSpace(cmd.Subject)
	// 过滤条件按归一化代码匹配：sh600519 这类写法不能因为与入库格式不同就查不到产物。
	// 行业代码（M4）原样匹配——它不是股票代码，过一遍归一化只会报错。
	if subject != "" && (kind == "" || kind == domain.KindStock) {
		code, err := ddd.ParseStockCode(subject)
		if err != nil {
			return ListAnalysesResult{}, err
		}
		subject = code.String()
	}

	runs, total, err := uc.runs.List(ctx, domain.AnalysisQuery{
		Kind:         kind,
		Subject:      subject,
		AllRevisions: cmd.AllRevisions,
		Offset:       cmd.Offset,
		Limit:        limit,
	})
	if err != nil {
		return ListAnalysesResult{}, fmt.Errorf("investor: list analyses: %w", err)
	}
	out := ListAnalysesResult{
		Analyses: make([]AnalysisSummaryDTO, 0, len(runs)),
		Total:    total,
	}
	for _, run := range runs {
		payload := run.Payload()
		out.Analyses = append(out.Analyses, AnalysisSummaryDTO{
			AnalysisID:   run.ID().String(),
			Kind:         string(run.Kind()),
			Subject:      run.Subject(),
			SubjectName:  payload.SubjectName,
			Revision:     run.Revision(),
			Status:       string(run.Status()),
			FromYear:     payload.FromYear,
			ToYear:       payload.ToYear,
			Years:        payload.Years(),
			HasNarrative: run.Narrative() != "",
			NarrativeErr: run.NarrativeErr(),
			CreatedAt:    run.CreatedAt(),
			FinishedAt:   run.FinishedAt(),
		})
	}
	return out, nil
}
