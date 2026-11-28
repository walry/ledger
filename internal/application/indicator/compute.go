// Package indicator 提供指标计算的应用用例。
package indicator

import (
	"context"
	"errors"
	"fmt"
	"strings"

	codomain "github.com/walry/ledger/internal/domain/coa"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// 报表口径。
const (
	scopeConsolidated = "consolidated"
	scopeParent       = "parent"
)

// ComputeUseCase 计算某份报告的财务指标。
//
// 它只做三件事：加载快照、调 indicatordomain.EvaluateSnapshot、按请求裁剪指标。
// 求值语义（报表遍历顺序、矩阵取值、覆盖率口径）全在领域层——投资者分析按标的
// 批量算多份报告时走的是同一份实现，两条路径不可能算出不同的数。
type ComputeUseCase struct {
	reports   reportdomain.Repository
	snapshots reportdomain.SnapshotRepository
	catalog   codomain.Catalog
	registry  *indicatordomain.Registry
}

// NewComputeUseCase 创建指标计算用例。
func NewComputeUseCase(
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	catalog codomain.Catalog,
	registry *indicatordomain.Registry,
) *ComputeUseCase {
	return &ComputeUseCase{reports: reports, snapshots: snapshots, catalog: catalog, registry: registry}
}

// Execute 执行计算。
//
// 数据来源只有结构化报表：指标不读原文、不调模型。
// 缺科目就返回「为什么算不出来」，不做任何推测性补数。
func (uc *ComputeUseCase) Execute(ctx context.Context, cmd ComputeCommand) (ComputeResult, error) {
	scope, err := parseScope(cmd.Scope)
	if err != nil {
		return ComputeResult{}, err
	}
	reportID := reportdomain.NewReportId(cmd.ReportID)
	// 仓储基于上下文里的归属用户做隔离，越权访问会表现为 not found
	if _, err := uc.reports.FindByID(ctx, reportID); err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return ComputeResult{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, reportdomain.ErrNotFound)
		}
		return ComputeResult{}, fmt.Errorf("indicator: load report: %w", err)
	}
	snapshot, err := uc.snapshots.Load(ctx, reportID)
	if err != nil {
		return ComputeResult{}, fmt.Errorf("indicator: load snapshot: %w", err)
	}

	evaluated := indicatordomain.EvaluateSnapshot(uc.registry, uc.catalog, snapshot, scope)
	return ComputeResult{
		ReportID:   cmd.ReportID,
		Scope:      scope.String(),
		Period:     evaluated.Period,
		Indicators: filterCodes(evaluated.Indicators, cmd.Codes),
		Checks:     evaluated.Checks,
		Healthy:    evaluated.Healthy,
		Coverage:   evaluated.Coverage,
		Unmapped:   evaluated.Unmapped,
		Warnings:   evaluated.Warnings,
	}, nil
}

// filterCodes 按请求裁剪指标列表。
//
// 在求值之后裁剪而不是之前：领域函数不接受「只算哪几个」的参数，是因为
// 指标之间有引用关系，跳着算会让子指标缓存缺失；全部算完再丢几个，
// 代价只是几次浮点运算。顺序保持注册表顺序，与旧实现一致。
func filterCodes(all []indicatordomain.Result, codes []string) []indicatordomain.Result {
	if len(codes) == 0 {
		return all
	}
	// 用 nil 起始切片而不是 make(...,0,n)：一个都不命中时序列化成 null，
	// 与抽取前「过滤在求值前、结果保持零值」的返回完全一致（双跑测试钉住了这点）。
	var out []indicatordomain.Result
	for _, res := range all {
		if contains(codes, res.Code) {
			out = append(out, res)
		}
	}
	return out
}

// parseScope 校验并归一化口径。
func parseScope(raw string) (reportdomain.StatementScope, error) {
	scope := strings.TrimSpace(raw)
	if scope == "" {
		return reportdomain.ScopeConsolidated, nil
	}
	if scope != scopeConsolidated && scope != scopeParent {
		return "", fmt.Errorf("indicator: unknown scope %q", scope)
	}
	return reportdomain.StatementScope(scope), nil
}

func contains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
