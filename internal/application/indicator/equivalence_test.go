package indicator

import (
	"encoding/json"
	"testing"

	codomain "github.com/walry/ledger/internal/domain/coa"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/domain/report/reporttest"
)

// 本文件是 EvaluateSnapshot 抽取的等价性闸门。
//
// legacyCompute 是重构前 ComputeUseCase.compute 的**逐行冻结副本**，连同它自己的
// 矩阵类型一起留在测试里，不引用被测实现的任何内部符号。这样它不是「换个写法重算
// 一遍」，而是一份独立的语义参照：只要新实现把报表顺序、矩阵取值或覆盖率口径改了
// 一点点，两边就会分叉。
//
// 冻结副本的全部意义在于「不改」。后续若确认新实现无误，可以直接删掉这个文件；
// 但不要在副本里「顺手修个 bug」——那样闸门就失效了。

// ---- 冻结副本：旧实现 ----

type legacyMatrix struct {
	current map[string]float64
	opening map[string]float64
}

func newLegacyMatrix() *legacyMatrix {
	return &legacyMatrix{
		current: make(map[string]float64, 64),
		opening: make(map[string]float64, 64),
	}
}

func (m *legacyMatrix) setCurrent(code string, v float64) {
	if _, exists := m.current[code]; !exists {
		m.current[code] = v
	}
}

func (m *legacyMatrix) setOpening(code string, v float64) {
	if _, exists := m.opening[code]; !exists {
		m.opening[code] = v
	}
}

func (m *legacyMatrix) has(code string) bool {
	_, ok := m.current[code]
	return ok
}

func (m *legacyMatrix) hasAnyValue() bool { return len(m.current) > 0 }

func (m *legacyMatrix) source() indicatordomain.Source { return legacySource{m: m} }

type legacySource struct{ m *legacyMatrix }

func (s legacySource) Value(code string, ph indicatordomain.Phase) *float64 {
	return s.m.value(code, ph == indicatordomain.PhaseOpening)
}

func (s legacySource) Has(code string) bool { return s.m.has(code) }

func (m *legacyMatrix) value(code string, opening bool) *float64 {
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

type legacyOperandSource struct {
	statementID string
	sortOrder   int
	label       string
}

// legacyCompute 是重构前 uc.compute 的冻结副本，返回与 ComputeResult 同构的值。
func legacyCompute(
	registry *indicatordomain.Registry,
	catalog codomain.Catalog,
	snapshot *reportdomain.ReportSnapshot,
	codeFilter []string,
	scope reportdomain.StatementScope,
) ComputeResult {
	result := ComputeResult{ReportID: "rp-1", Scope: scope.String()}
	matrix := newLegacyMatrix()
	sourceRows := make(map[string]legacyOperandSource, 64)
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
			continue
		}
		fact := cell.Fact()
		if !fact.HasValue() {
			continue
		}
		code := fact.AccountCode()
		if cur, ok := stmt.PeriodAt(0); ok && fact.PeriodID() == cur.ID() {
			matrix.setCurrent(code, *fact.Value())
			recordLegacySourceRow(sourceRows, code, stmt, fact)
			continue
		}
		if prior, ok := stmt.PeriodAt(1); ok && fact.PeriodID() == prior.ID() {
			matrix.setOpening(code, *fact.Value())
			recordLegacySourceRow(sourceRows, code, stmt, fact)
		}
	}

	if !matrix.hasAnyValue() {
		result.Warnings = append(result.Warnings, "报告尚未解析出结构化报表，或报表口径与所选不一致，无法计算指标")
	}

	source := matrix.source()
	result.Checks = indicatordomain.RunChecks(source, unit)
	result.Healthy = indicatordomain.Healthy(result.Checks)

	for _, def := range registry.All() {
		if def.Hidden {
			continue
		}
		if len(codeFilter) > 0 && !contains(codeFilter, def.Code) {
			continue
		}
		if res, ok := registry.Evaluate(def.Code, source); ok {
			enrichLegacyOperands(&res, catalog, sourceRows)
			result.Indicators = append(result.Indicators, res)
		}
	}

	cov := indicatordomain.Coverage{}
	for _, account := range catalog.Accounts() {
		if account.Required != "must" {
			continue
		}
		cov.MustTotal++
		if matrix.has(account.Code) {
			cov.MustMapped++
			continue
		}
		cov.MissingMust = append(cov.MissingMust, account.Code)
	}
	result.Coverage = cov
	return result
}

func recordLegacySourceRow(rows map[string]legacyOperandSource, code string, stmt *reportdomain.StatementSnapshot, fact reportdomain.Fact) {
	if _, ok := rows[code]; ok {
		return
	}
	label := ""
	if row, ok := stmt.RowAt(fact.SortOrder()); ok {
		label = row.Label()
	}
	rows[code] = legacyOperandSource{
		statementID: reportdomain.StatementKey(stmt.Kind(), stmt.Scope()),
		sortOrder:   fact.SortOrder(),
		label:       label,
	}
}

func enrichLegacyOperands(res *indicatordomain.Result, catalog codomain.Catalog, rows map[string]legacyOperandSource) {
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

// ---- 双跑比对 ----

// assertEquivalence 逐字段比较两条路径，任何差异都用 JSON 摊平后打印，
// 免得只看到「结构不相等」却不知道差在哪个指标的哪个操作数上。
func assertEquivalence(t *testing.T, name string, want, got ComputeResult) {
	t.Helper()
	// Indicators 的切片内容比较依赖顺序，这里刻意保留顺序：注册表顺序变了
	// 也算行为变化（前端按返回顺序渲染）。
	if equalJSON(t, want, got) {
		return
	}
	wantJSON, _ := json.MarshalIndent(want, "", "  ")
	gotJSON, _ := json.MarshalIndent(got, "", "  ")
	t.Errorf(
		"%s: EvaluateSnapshot 与旧实现不一致\n--- legacy ---\n%s\n--- current ---\n%s",
		name, wantJSON, gotJSON,
	)
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	aj, err := json.Marshal(a)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	bj, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("marshal current: %v", err)
	}
	return string(aj) == string(bj)
}

// newEquivalenceHarness 复用 compute_test.go 的科目表，另加两个「core」科目，
// 用来验证覆盖率只数 must 级别的科目。
func newEquivalenceHarness(t *testing.T, snapshot *reportdomain.ReportSnapshot) (*indicatordomain.Registry, codomain.Catalog) {
	t.Helper()
	uc := newUseCase(t, snapshot)
	return uc.registry, uc.catalog
}

func runBoth(
	t *testing.T,
	name string,
	snapshot *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
	codes []string,
) {
	t.Helper()
	registry, catalog := newEquivalenceHarness(t, snapshot)
	want := legacyCompute(registry, catalog, snapshot, codes, scope)
	got := indicatordomain.EvaluateSnapshot(registry, catalog, snapshot, scope)
	if len(codes) > 0 {
		got.Indicators = filterCodes(got.Indicators, codes)
	}
	// SnapshotResult 不含 ReportID/Scope（那是调用上下文，由应用层补），
	// 这里补回去才能和冻结副本逐字段对齐。
	assertEquivalence(t, name, want, ComputeResult{
		ReportID:   "rp-1",
		Scope:      scope.String(),
		Period:     got.Period,
		Indicators: got.Indicators,
		Checks:     got.Checks,
		Healthy:    got.Healthy,
		Coverage:   got.Coverage,
		Unmapped:   got.Unmapped,
		Warnings:   got.Warnings,
	})
}

// TestEvaluateSnapshotEquivalence 用同一批夹具同时跑新旧两条路径。
//
// 覆盖的语义点与 compute_test.go 一一对应，另外补了三条旧测试没覆盖的：
// 跨表同科目「先到先得」、母公司口径隔离、单位不一致时取最大单位做容差。
func TestEvaluateSnapshotEquivalence(t *testing.T) {
	full := reporttest.Snapshot(t,
		reporttest.Statement{
			Kind: reportdomain.StatementBalanceSheet, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				plain("货币资金", 100.0, 90.0),
				row("应收账款", "BS.CA.AR", 100.0, 80.0),
				row("存货", "BS.CA.INVENTORY", 200.0, 200.0),
				row("流动资产合计", "BS.CA.TOTAL", 300.0, 280.0),
				row("资产总计", "BS.ASSET.TOTAL", 1000.0, 900.0),
				row("短期借款", "BS.CL.SHORT_LOAN", 100.0, 100.0),
				row("应付账款", "BS.CL.AP", 50.0, 40.0),
				row("流动负债合计", "BS.CL.TOTAL", 150.0, 140.0),
				row("负债合计", "BS.LIAB.TOTAL", 400.0, 380.0),
				row("归属于母公司所有者权益合计", "BS.EQ.TOTAL_PARENT", 500.0, 450.0),
			},
		},
		reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("营业收入", "IS.REV.OPERATING", 2000.0, 1800.0),
				row("营业成本", "IS.COST.OPERATING", 1200.0, 1100.0),
				row("销售费用", "IS.EXP.SELLING", 100.0, 90.0),
				row("管理费用", "IS.EXP.ADMIN", 80.0, 70.0),
				row("研发费用", "IS.EXP.RD", 0.0, 0.0),
				row("财务费用", "IS.EXP.FINANCE", 20.0, 20.0),
				row("营业利润", "IS.OP.PROFIT", 250.0, 220.0),
				row("净利润", "IS.PROFIT.NET", 200.0, 180.0),
				row("归属于母公司股东的净利润", "IS.PROFIT.NET_PARENT", 180.0, 160.0),
			},
		},
		reporttest.Statement{
			Kind: reportdomain.StatementCashFlow, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("经营活动产生的现金流量净额", "CF.OP.NET", 150.0, 160.0),
				row("购建固定资产、无形资产和其他长期资产支付的现金", "CF.INV.CAPEX", 50.0, 40.0),
			},
		},
	)

	t.Run("完整三表", func(t *testing.T) {
		runBoth(t, "full", full, reportdomain.ScopeConsolidated, nil)
	})
	t.Run("按指标裁剪", func(t *testing.T) {
		runBoth(t, "codes", full, reportdomain.ScopeConsolidated, []string{"GM", "ROE", "EPS"})
	})
	t.Run("裁剪到不存在的指标", func(t *testing.T) {
		runBoth(t, "codes-miss", full, reportdomain.ScopeConsolidated, []string{"NOT_A_CODE"})
	})

	t.Run("空快照", func(t *testing.T) {
		runBoth(t, "empty", reporttest.Snapshot(t), reportdomain.ScopeConsolidated, nil)
	})

	t.Run("只有利润表", func(t *testing.T) {
		only := reporttest.Snapshot(t, reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("营业收入", "IS.REV.OPERATING", 1000.0, 900.0),
				row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
			},
		})
		runBoth(t, "income-only", only, reportdomain.ScopeConsolidated, nil)
	})

	t.Run("人工校对压过机器值", func(t *testing.T) {
		overridden := reporttest.Snapshot(t, reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				{
					Label: "营业收入", Code: "IS.REV.OPERATING",
					Current: number(1000), Prior: number(900),
					OverrideCurrent: number(1250),
				},
				row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
			},
		})
		runBoth(t, "override", overridden, reportdomain.ScopeConsolidated, nil)
	})

	t.Run("人工否决的行不提供值", func(t *testing.T) {
		rejected := reporttest.Snapshot(t, reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				{
					Label: "营业收入", Status: reportdomain.MappingRejected,
					Current: number(1000), Prior: number(900),
				},
				row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
			},
		})
		runBoth(t, "rejected", rejected, reportdomain.ScopeConsolidated, nil)
	})

	t.Run("期初值全部缺失", func(t *testing.T) {
		noPrior := reporttest.Snapshot(t, reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				{Label: "营业收入", Code: "IS.REV.OPERATING", Current: number(1000)},
				{Label: "营业成本", Code: "IS.COST.OPERATING", Current: number(600)},
			},
		})
		runBoth(t, "no-prior", noPrior, reportdomain.ScopeConsolidated, nil)
	})
}

// TestEvaluateSnapshotScopeIsolation 证明母公司口径不会读到合并报表的值。
//
// 这是抽取时最容易写错的一处：statements 按 scope 过滤，effective cells 也必须
// 按 scope 过滤，漏一处就会把合并数当成母公司数。
func TestEvaluateSnapshotScopeIsolation(t *testing.T) {
	snapshot := reporttest.Snapshot(t,
		reporttest.Statement{
			Kind: reportdomain.StatementIncome, Scope: reportdomain.ScopeConsolidated,
			Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("营业收入", "IS.REV.OPERATING", 2000.0, 1800.0),
				row("营业成本", "IS.COST.OPERATING", 1200.0, 1100.0),
			},
		},
		reporttest.Statement{
			Kind: reportdomain.StatementIncome, Scope: reportdomain.ScopeParent,
			Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("营业收入", "IS.REV.OPERATING", 800.0, 700.0),
				row("营业成本", "IS.COST.OPERATING", 500.0, 450.0),
			},
		},
	)

	runBoth(t, "consolidated", snapshot, reportdomain.ScopeConsolidated, nil)
	runBoth(t, "parent", snapshot, reportdomain.ScopeParent, nil)

	registry, catalog := newEquivalenceHarness(t, snapshot)
	parent := indicatordomain.EvaluateSnapshot(registry, catalog, snapshot, reportdomain.ScopeParent)
	for _, res := range parent.Indicators {
		if res.Code != "GM" {
			continue
		}
		if res.Value == nil {
			t.Fatalf("GM(parent) = nil, reason=%s", res.Reason)
		}
		// (800-500)/800 = 37.5%，若读到合并数会变成 40%。
		if diff := *res.Value - 37.5; diff > 0.01 || diff < -0.01 {
			t.Errorf("GM(parent) = %v, want 37.5 (母公司口径)", *res.Value)
		}
	}
}

// TestEvaluateSnapshotFirstWinsAcrossStatements 钉住「先到先得」。
//
// 同一个科目被两张表同时命中时，遍历顺序决定取谁。这里让资产负债表里出现一个
// 也叫 BS.ASSET.TOTAL 的「其中项」行，值更小——若顺序反了，资产总计会被它顶掉，
// 负债率随之变化。
func TestEvaluateSnapshotFirstWinsAcrossStatements(t *testing.T) {
	snapshot := reporttest.Snapshot(t,
		reporttest.Statement{
			Kind: reportdomain.StatementBalanceSheet, Unit: "元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("资产总计", "BS.ASSET.TOTAL", 1000.0, 900.0),
				row("资产总计（其中项）", "BS.ASSET.TOTAL", 700.0, 600.0),
				row("负债合计", "BS.LIAB.TOTAL", 400.0, 380.0),
			},
		},
	)

	runBoth(t, "first-wins", snapshot, reportdomain.ScopeConsolidated, nil)

	registry, catalog := newEquivalenceHarness(t, snapshot)
	got := indicatordomain.EvaluateSnapshot(registry, catalog, snapshot, reportdomain.ScopeConsolidated)
	for _, res := range got.Indicators {
		if res.Code != "DEBT_RATIO" {
			continue
		}
		if res.Value == nil {
			t.Fatalf("DEBT_RATIO = nil, reason=%s", res.Reason)
		}
		// 400/1000 = 40%；若被其中项顶掉，会变成 400/700 = 57.14%。
		if diff := *res.Value - 40; diff > 0.01 || diff < -0.01 {
			t.Errorf("DEBT_RATIO = %v, want 40 (先到先得)", *res.Value)
		}
	}
}

// TestEvaluateSnapshotCoverageOnlyCountsMust 钉住覆盖率口径：
// core / extended 科目不进分母，否则「覆盖率」会被稀释成一个没人看得懂的数字。
func TestEvaluateSnapshotCoverageOnlyCountsMust(t *testing.T) {
	snapshot := reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
		Rows: []reporttest.Row{
			row("营业收入", "IS.REV.OPERATING", 1000.0, 900.0),
			row("销售费用", "IS.EXP.SELLING", 100.0, 90.0),
		},
	})
	registry, catalog := newEquivalenceHarness(t, snapshot)

	got := indicatordomain.EvaluateSnapshot(registry, catalog, snapshot, reportdomain.ScopeConsolidated)
	if got.Coverage.MustTotal == 0 {
		t.Fatal("MustTotal = 0")
	}
	// 夹具里 IS.REV.OPERATING 是 must 且已映射；IS.EXP.SELLING 是 core。
	if got.Coverage.MustMapped != 1 {
		t.Errorf("MustMapped = %d, want 1 (只有营业收入是 must 且有值)", got.Coverage.MustMapped)
	}
	for _, code := range got.Coverage.MissingMust {
		if code == "IS.EXP.SELLING" {
			t.Error("core 科目不应出现在 MustMissing 里")
		}
	}
	runBoth(t, "coverage", snapshot, reportdomain.ScopeConsolidated, nil)
}
