// 本文件把「一份报告快照 → 一组指标结果」这条路径下沉到领域层。
//
// 之前它藏在 application/indicator.ComputeUseCase 的私有方法里，投资者分析
// 要按标的批量算多份报告，只能复制一份——而这里有三条**不能复制**的语义：
//
//  1. 报表遍历顺序（先到先得）：同一科目被两张表同时命中，先出现的表胜出；
//  2. 矩阵取值规则：本期取 PeriodAt(0)，期初取 PeriodAt(1)，只认同 ordinal，
//     不按日期推断；
//  3. 覆盖率口径：只统计 Required == "must" 的科目，判定依据是「本期有没有值」。
//
// 任何一条被抄错，页面上都看不出异常，数字却会悄悄换一个。所以这里做成纯函数，
// 单报告指标与标的序列共用同一份实现。
package indicator

import (
	codomain "github.com/walry/ledger/internal/domain/coa"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// WarningNoStatements 表示快照里没有该口径的有效值。
//
// 两种情况共用一句：报告还没解析出结构化报表，或者解析出来的报表是另一种口径
// （选合并报表但只有母公司报表）。对使用者而言要做的下一步都是「换口径或先解析」。
const WarningNoStatements = "报告尚未解析出结构化报表，或报表口径与所选不一致，无法计算指标"

// requiredMustLevel 与标准科目表里的「强制执行」级别一致。
const requiredMustLevel = "must"

// Coverage 描述强制执行科目在这份报告里的映射情况。
//
// 它是「这份报告能不能用来做分析」的直接信号：覆盖率不足时，指标算不出来
// 不是 bug，而是数据还没准备好。
type Coverage struct {
	MustTotal   int      `json:"mustTotal"`
	MustMapped  int      `json:"mustMapped"`
	MissingMust []string `json:"missingMust,omitempty"`
}

// SnapshotResult 是一次求值的完整结果。
//
// 不含 ReportID / Scope：那是「调用的上下文」，由调用方自己带上。
// 这里只回答「这份快照能算出什么」。
type SnapshotResult struct {
	Period     string
	Indicators []Result
	Checks     []Check
	Healthy    bool
	Coverage   Coverage
	Unmapped   []string
	Warnings   []string
}

// EvaluateSnapshot 把一份报告快照折算成指标结果。
//
// scope 决定只取哪一种口径的报表；statements 与 effective cells 都按它过滤，
// 两者必须一致，否则会出现「列头来自合并报表、值来自母公司报表」的错配。
//
// 纯函数：不读库、不调模型、不写状态。调用方负责加载快照。
func EvaluateSnapshot(
	reg *Registry,
	catalog codomain.Catalog,
	snap *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
) SnapshotResult {
	result := SnapshotResult{}
	matrix := newMatrix()
	// 科目 → 报表行来源，供指标结果下钻到三大报表的具体一行
	sourceRows := make(map[string]operandSource, 64)
	// 勾稽容差按「披露单位」推导，取参与本次计算的最大单位（跨表口径不一致时保守取大）
	unit := 1.0

	for _, stmt := range snap.Statements() {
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

	for _, cell := range snap.Effective() {
		if cell.Scope() != scope {
			continue
		}
		stmt := snap.Statement(cell.Kind(), cell.Scope())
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
		result.Warnings = append(result.Warnings, WarningNoStatements)
	}

	source := matrix.source()
	result.Checks = RunChecks(source, unit)
	result.Healthy = Healthy(result.Checks)

	for _, def := range reg.All() {
		if def.Hidden {
			continue
		}
		res, ok := reg.Evaluate(def.Code, source)
		if !ok {
			continue
		}
		enrichOperands(&res, catalog, sourceRows)
		result.Indicators = append(result.Indicators, res)
	}

	result.Coverage = coverage(catalog, matrix)
	return result
}

// coverage 统计强制执行科目的映射情况。
//
// 只看「本期有没有值」：期初值缺失不影响这份报表能否用于分析，
// 它只是让同比类指标算不出来，那件事由指标自己的 Reason 说明。
func coverage(catalog codomain.Catalog, matrix *matrix) Coverage {
	cov := Coverage{}
	for _, account := range catalog.Accounts() {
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
func recordSourceRow(
	rows map[string]operandSource,
	code string,
	stmt *reportdomain.StatementSnapshot,
	fact reportdomain.Fact,
) {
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
func enrichOperands(res *Result, catalog codomain.Catalog, rows map[string]operandSource) {
	for i := range res.Operands {
		op := &res.Operands[i]
		if acc, ok := catalog.Lookup(op.Code); ok {
			op.Name = acc.Name
		}
		if row, ok := rows[op.Code]; ok {
			op.StatementID = row.statementID
			op.SortOrder = row.sortOrder
			op.Label = row.label
		}
	}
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

func (m *matrix) source() Source { return matrixSource{m: m} }

type matrixSource struct{ m *matrix }

func (s matrixSource) Value(code string, ph Phase) *float64 {
	return s.m.value(code, ph == PhaseOpening)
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
