package investor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// ErrAnalysisKindUnsupported 表示产物类型不受支持。
var ErrAnalysisKindUnsupported = errors.New("investor: analysis kind is not supported")

// ErrAnalysisNoData 表示这个对象当前没有任何可用期间点，算不出产物。
var ErrAnalysisNoData = errors.New("investor: no period data to analyze")

// maxRevisionAttempts 是版本号冲突后的重试次数。
//
// 冲突只在两个请求同时提交同一只股票时出现，重算一次版本号几乎必然成功；
// 留三次是防止「两个并发请求互相插队」的极端情况。
const maxRevisionAttempts = 3

// SubmitAnalysisCommand 是提交分析的输入。
type SubmitAnalysisCommand struct {
	// Kind 为空按个股处理；industry 走行业横截面。
	Kind    string
	Subject string
	// Scope 为空时按合并报表口径。
	Scope string
	// Period 是行业横截面的期间；为空时自动选择样本中出现次数最多的最新年报。
	// 个股分析不需要它（期间由序列本身决定）。
	Period string
	// IncludeNarrative 为 false 时只产出数字，worker 不调模型。
	IncludeNarrative bool
}

// SubmitAnalysisResult 是提交分析的输出（动作响应，HTTP 层转 camelCase）。
type SubmitAnalysisResult struct {
	AnalysisID string
	Kind       string
	Subject    string
	Revision   int
	Status     string
	// Reused 表示命中已有 succeeded 产物：没有新建版本，直接返回旧产物。
	Reused bool
	// Fingerprint 是本次提交的内容指纹，前端可在「数据已更新」提示里对比。
	Fingerprint string
}

// SubmitAnalysisUseCase 计算数值产物并写入队列。
//
// 数值部分在提交时算完，而不是留给 worker：复用的判定条件就是「内容指纹相同」，
// 而指纹只有算完 payload 才知道。好处是产物一入队数字就固化了，之后的重解析
// 不会影响这一版；代价是提交请求要扫一遍该对象的报告快照——只读本地库，
// 与真正的耗时项（模型调用）不在一个量级。行业分析要扫整个行业，
// 这笔开销正是它有独立异步入口的原因。
type SubmitAnalysisUseCase struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	collector  *SeriesCollector
	industry   *IndustryCollector
	runs       domain.AnalysisRepository
	ids        idgen.Generator
	clk        clock.Clock
}

// NewSubmitAnalysisUseCase 创建提交分析用例。
func NewSubmitAnalysisUseCase(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	collector *SeriesCollector,
	industry *IndustryCollector,
	runs domain.AnalysisRepository,
	ids idgen.Generator,
	clk clock.Clock,
) *SubmitAnalysisUseCase {
	return &SubmitAnalysisUseCase{
		stocks: stocks, industries: industries, collector: collector, industry: industry,
		runs: runs, ids: ids, clk: clk,
	}
}

// Execute 执行提交。
func (uc *SubmitAnalysisUseCase) Execute(ctx context.Context, cmd SubmitAnalysisCommand) (SubmitAnalysisResult, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return SubmitAnalysisResult{}, err
	}
	kind, err := parseAnalysisKind(cmd.Kind)
	if err != nil {
		return SubmitAnalysisResult{}, err
	}
	scope, err := parseOverviewScope(cmd.Scope)
	if err != nil {
		return SubmitAnalysisResult{}, err
	}

	var (
		payload domain.Payload
		subject string
	)
	if kind == domain.KindIndustry {
		payload, subject, err = uc.industryPayload(ctx, cmd.Subject, scope, cmd.Period)
	} else {
		payload, subject, err = uc.stockPayload(ctx, cmd.Subject, scope)
	}
	if err != nil {
		return SubmitAnalysisResult{}, err
	}
	return uc.persist(ctx, owner, kind, subject, payload, cmd.IncludeNarrative)
}

// stockPayload 组装个股产物；以「已登记的标的」为前提，与概览一致。
func (uc *SubmitAnalysisUseCase) stockPayload(
	ctx context.Context, rawCode string, scope reportdomain.StatementScope,
) (domain.Payload, string, error) {
	code, err := ddd.ParseStockCode(rawCode)
	if err != nil {
		return domain.Payload{}, "", err
	}
	stock, err := uc.stocks.FindByCode(ctx, code)
	if err != nil {
		return domain.Payload{}, "", err
	}
	series, err := uc.collector.Collect(ctx, code, scope)
	if err != nil {
		return domain.Payload{}, "", err
	}
	if len(series.Points) == 0 {
		return domain.Payload{}, "", fmt.Errorf("%w: %s", ErrAnalysisNoData, code.String())
	}

	industryName := ""
	if stock.IndustryCode() != "" {
		// 行业名只是展示字段，查不到不影响产物本身（与概览同一处理）。
		if industry, err := uc.industries.Find(ctx, stock.IndustryCode()); err == nil {
			industryName = industry.Name
		}
	}
	return domain.NewStockPayload(series, stock.Name(), stock.IndustryCode(), industryName),
		code.String(), nil
}

// industryPayload 组装行业产物。
//
// 行业代码不做股票代码归一化：801010 与 600519.SH 是两套命名空间，
// 走 ParseStockCode 只会把合法行业代码判成非法。
func (uc *SubmitAnalysisUseCase) industryPayload(
	ctx context.Context, rawCode string, scope reportdomain.StatementScope, period string,
) (domain.Payload, string, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return domain.Payload{}, "", fmt.Errorf("%w: industry code is required", domain.ErrIndustryNotFound)
	}
	result, err := uc.industry.Collect(ctx, code, scope, period)
	if err != nil {
		return domain.Payload{}, "", err
	}
	if result.Section.SampleSize == 0 {
		return domain.Payload{}, "", fmt.Errorf("%w: industry %s", ErrAnalysisNoData, code)
	}
	return domain.NewIndustryPayload(
			result.Section, result.Industry.Code, result.Industry.Name, result.Scope,
		),
		result.Industry.Code, nil
}

// persist 落库：先查同指纹的成功产物，没有再分配版本号。
//
// 这段逻辑对个股与行业完全相同，抽出来是为了让复用判定只有一处实现——
// 两条路径各写一份的话，「行业产物能不能复用」迟早会变成两种答案。
func (uc *SubmitAnalysisUseCase) persist(
	ctx context.Context,
	owner ddd.OwnerID,
	kind domain.Kind,
	subject string,
	payload domain.Payload,
	includeNarrative bool,
) (SubmitAnalysisResult, error) {
	fingerprint, err := payload.Fingerprint()
	if err != nil {
		return SubmitAnalysisResult{}, err
	}

	reused, err := uc.runs.FindSucceededByFingerprint(ctx, kind, subject, fingerprint)
	switch {
	case err == nil:
		return SubmitAnalysisResult{
			AnalysisID:  reused.ID().String(),
			Kind:        string(reused.Kind()),
			Subject:     reused.Subject(),
			Revision:    reused.Revision(),
			Status:      string(reused.Status()),
			Reused:      true,
			Fingerprint: reused.Fingerprint(),
		}, nil
	case errors.Is(err, domain.ErrAnalysisNotFound):
		// 没命中，继续新建。
	default:
		return SubmitAnalysisResult{}, fmt.Errorf("investor: lookup analysis: %w", err)
	}

	now := uc.clk.Now()
	var lastErr error
	for attempt := 0; attempt < maxRevisionAttempts; attempt++ {
		revision, err := uc.runs.NextRevision(ctx, kind, subject)
		if err != nil {
			return SubmitAnalysisResult{}, fmt.Errorf("investor: next revision: %w", err)
		}
		run, err := domain.NewAnalysisRun(
			domain.NewAnalysisRunId(uc.ids.New()), owner, kind, subject, revision,
			fingerprint, payload, includeNarrative, now,
		)
		if err != nil {
			return SubmitAnalysisResult{}, fmt.Errorf("investor: build analysis run: %w", err)
		}
		if err := uc.runs.Create(ctx, run); err != nil {
			if errors.Is(err, domain.ErrRevisionConflict) {
				lastErr = err
				continue
			}
			return SubmitAnalysisResult{}, fmt.Errorf("investor: create analysis run: %w", err)
		}
		return SubmitAnalysisResult{
			AnalysisID:  run.ID().String(),
			Kind:        string(run.Kind()),
			Subject:     run.Subject(),
			Revision:    run.Revision(),
			Status:      string(run.Status()),
			Reused:      false,
			Fingerprint: run.Fingerprint(),
		}, nil
	}
	return SubmitAnalysisResult{}, fmt.Errorf("investor: allocate revision: %w", lastErr)
}

// parseAnalysisKind 解析产物类型；空串按个股处理。
func parseAnalysisKind(raw string) (domain.Kind, error) {
	kind := domain.Kind(strings.TrimSpace(raw))
	if kind == "" {
		return domain.KindStock, nil
	}
	if !kind.Valid() {
		return "", fmt.Errorf("%w: %s", ErrAnalysisKindUnsupported, kind)
	}
	return kind, nil
}
