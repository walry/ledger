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
// M5 起它只读一份「有效快照」：期间归属、单位换算、同一科目多行命中取哪条、
// 人工值是否压过机器值，全都在解析阶段定好并落库。这里不再有 matcher、
// 不再有临时推导的单位系数，也不再有一张靠遍历报表行灌出来的内存矩阵——
// 那些逻辑挪到写入侧之后，指标计算从「重新推导一遍业务语义」变成「取数」。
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
	return uc.compute(cmd, scope, snapshot), nil
}

// compute 把快照折算成指标结果。
//
// 遍历顺序刻意与旧实现一致（报表按种类、口径升序），因为「先到先得」
// 依赖这个顺序：同一科目被两张表同时命中时，先出现的那张表的值胜出。
// 顺序一变，页面上看不出任何异常，数字却会悄悄换一个。
func (uc *ComputeUseCase) compute(cmd ComputeCommand, scope reportdomain.StatementScope, snapshot *reportdomain.ReportSnapshot) ComputeResult {
	result := ComputeResult{ReportID: cmd.ReportID, Scope: scope.String()}
	matrix := newMatrix()
	// 科目 → 报表行来源，供指标结果下钻到三大报表的具体一行
	sourceRows := make(map[string]operandSource, 64)
	// 勾稽容差按「披露单位」推导，取参与本次计算的最大单位（跨表口径不一致时保守取大）
	unit := 1.0

	for _, stmt := range snapshot.Statements() {
		if stmt.Scope() != scope {
			continue
		}
		if result.Period == "" {
			result.Period = stmt.SourcePeriod()
		}
		if stmt.UnitFactor() > unit {
			unit = stmt.UnitFactor()
		}
		// 未映射清单只数「本可以是科目、但没匹配上」的行：标题行与人工否决
		// 已经明确表态，混进分母只会让这个数字永远降不到 0。
		for _, row := range stmt.Rows() {
			if row.Mapping().Status() == reportdomain.MappingUnmapped {
				result.Unmapped = append(result.Unmapped, row.Label())
			}
		}
	}

	for _, cell := range snapshot.Effective() {
		if cell.Scope() != scope {
			continue
		}
		stmt := snapshot.Statement(cell.Kind(), cell.Scope())
		if stmt == nil {
			// 事实来自更早版本、而最新一版没解析出这张表：没有列头就无法判断
			// 它属于本期还是对比期，宁可不用，也不靠「减一年」猜。
			continue
		}
		fact := cell.Fact()
		if !fact.HasValue() {
			continue
		}
		code := fact.AccountCode()
		if cur, ok := stmt.PeriodAt(0); ok && fact.PeriodID() == cur.ID() {
			matrix.setCurrent(code, *fact.Value())
			recordSourceRow(sourceRows, code, stmt, fact)
			continue
		}
		if prior, ok := stmt.PeriodAt(1); ok && fact.PeriodID() == prior.ID() {
			matrix.setOpening(code, *fact.Value())
			recordSourceRow(sourceRows, code, stmt, fact)
		}
	}

	if !matrix.hasAnyValue() {
		result.Warnings = append(result.Warnings, "报告尚未解析出结构化报表，或报表口径与所选不一致，无法计算指标")
	}

	source := matrix.source()
	result.Checks = indicatordomain.RunChecks(source, unit)
	result.Healthy = indicatordomain.Healthy(result.Checks)

	for _, def := range uc.registry.All() {
		if def.Hidden {
			continue
		}
		if len(cmd.Codes) > 0 && !contains(cmd.Codes, def.Code) {
			continue
		}
		if res, ok := uc.registry.Evaluate(def.Code, source); ok {
			uc.enrichOperands(&res, sourceRows)
			result.Indicators = append(result.Indicators, res)
		}
	}

	result.Coverage = uc.coverage(matrix)
	return result
}

// coverage 统计强制执行科目的映射情况，直接反映「这份报表能不能用来做分析」。
func (uc *ComputeUseCase) coverage(matrix *matrix) Coverage {
	cov := Coverage{}
	for _, account := range uc.catalog.Accounts() {
		if account.Required != requiredMustLevel {
			continue
		}
		cov.MustTotal++
		if matrix.has(account.Code) {
			cov.MustMapped++
			continue
		}
		cov.MissingMust = append(cov.MissingMust, account.Code)
	}
	return cov
}

// operandSource 记录某个标准科目来自哪张报表的哪一行，供下钻定位。
type operandSource struct {
	statementID string
	sortOrder   int
	label       string
}

// recordSourceRow 记录科目行的来源（先到先得，与 matrix.setCurrent 一致）。
func recordSourceRow(rows map[string]operandSource, code string, stmt *reportdomain.StatementSnapshot, fact reportdomain.Fact) {
	if _, ok := rows[code]; ok {
		return
	}
	label := ""
	if row, ok := stmt.RowAt(fact.SortOrder()); ok {
		label = row.Label()
	}
	rows[code] = operandSource{
		statementID: reportdomain.StatementKey(stmt.Kind(), stmt.Scope()),
		sortOrder:   fact.SortOrder(),
		label:       label,
	}
}

// enrichOperands 给指标结果的操作数回填科目中文名与报表行来源。
func (uc *ComputeUseCase) enrichOperands(res *indicatordomain.Result, rows map[string]operandSource) {
	for i := range res.Operands {
		op := &res.Operands[i]
		if acc, ok := uc.catalog.Lookup(op.Code); ok {
			op.Name = acc.Name
		}
		if row, ok := rows[op.Code]; ok {
			op.StatementID = row.statementID
			op.SortOrder = row.sortOrder
			op.Label = row.label
		}
	}
}

// requiredMustLevel 与标准科目表里的「强制执行」级别一致。
const requiredMustLevel = "must"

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

// matrix 是「标准科目 → 本期/期初」的取值容器。
type matrix struct {
	current map[string]float64
	opening map[string]float64
}

func newMatrix() *matrix {
	return &matrix{
		current: make(map[string]float64, 64),
		opening: make(map[string]float64, 64),
	}
}

// setCurrent 采用「先到先得」：同一科目被多行命中时保留首次非空值，
// 避免后来者（如某些公司的「其中项」）覆盖主科目。
func (m *matrix) setCurrent(code string, v float64) {
	if _, exists := m.current[code]; !exists {
		m.current[code] = v
	}
}

func (m *matrix) setOpening(code string, v float64) {
	if _, exists := m.opening[code]; !exists {
		m.opening[code] = v
	}
}

func (m *matrix) has(code string) bool {
	_, ok := m.current[code]
	return ok
}

func (m *matrix) hasAnyValue() bool {
	return len(m.current) > 0
}

func (m *matrix) source() indicatordomain.Source { return matrixSource{m: m} }

type matrixSource struct{ m *matrix }

func (s matrixSource) Value(code string, ph indicatordomain.Phase) *float64 {
	return s.m.value(code, ph == indicatordomain.PhaseOpening)
}

func (s matrixSource) Has(code string) bool { return s.m.has(code) }

func (m *matrix) value(code string, opening bool) *float64 {
	if opening {
		if v, ok := m.opening[code]; ok {
			out := v
			return &out
		}
		return nil
	}
	if v, ok := m.current[code]; ok {
		out := v
		return &out
	}
	return nil
}
