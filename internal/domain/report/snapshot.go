package report

import (
	"fmt"
	"strings"
	"time"
)

// ReportSnapshot 是一份报告「当前有效」的只读快照。
//
// 指标计算、详情页、映射面板、导出共用它。在此之前，这几处各自把
// 「报表行 + 人工校对 + 自动匹配」拼了一遍，拼法只要有一处不同，
// 页面上看到的数和指标里用的数就会悄悄不一样，而且没人能说得清哪一步错了。
//
// 快照同时给出两套事实，区别只在合并范围：
//
//   - Statements[].Facts：最新一次解析产物的原样值，用来「把这张表画出来」。
//     详情页展示的是「最近一次解析看到的表」，跨版本拼合会让行和值对不上。
//   - Effective：跨版本合并 + 人工值优先的有效值，用来算指标。局部重解析
//     只写了一部分科目时，没被覆盖的科目继续从更早的版本可见。
type ReportSnapshot struct {
	reportID   ReportId
	runID      RunId
	revision   int
	method     string
	parsedAt   time.Time
	statements []*StatementSnapshot
	effective  []EffectiveCell
	overrides  []FactOverride
}

// NewReportSnapshot 组装一份快照。
//
// runID 为空表示这份报告还没有成功的解析产物——「还没解析」是正常状态，
// 不是错误：调用方拿到空快照后按「无结构化数据」处理即可。
func NewReportSnapshot(
	reportID ReportId,
	runID RunId,
	revision int,
	method string,
	parsedAt time.Time,
	statements []*StatementSnapshot,
	effective []EffectiveCell,
	overrides []FactOverride,
) *ReportSnapshot {
	return &ReportSnapshot{
		reportID: reportID, runID: runID, revision: revision, method: method,
		parsedAt:   parsedAt,
		statements: append([]*StatementSnapshot{}, statements...),
		effective:  append([]EffectiveCell{}, effective...),
		overrides:  append([]FactOverride{}, overrides...),
	}
}

// ReportID 返回所属报告。
func (s *ReportSnapshot) ReportID() ReportId { return s.reportID }

// RunID 返回快照取自哪一次解析产物，空表示还没有解析结果。
func (s *ReportSnapshot) RunID() RunId { return s.runID }

// Revision 返回解析版本号，0 表示还没有解析结果。
func (s *ReportSnapshot) Revision() int { return s.revision }

// Method 返回这次解析用的抽取方式（rule / llm / hybrid）。
func (s *ReportSnapshot) Method() string { return s.method }

// ParsedAt 返回解析完成时间。
func (s *ReportSnapshot) ParsedAt() time.Time { return s.parsedAt }

// Statements 返回报表（按种类、口径升序）。
func (s *ReportSnapshot) Statements() []*StatementSnapshot {
	return append([]*StatementSnapshot{}, s.statements...)
}

// Statement 按种类与口径查找报表，找不到返回 nil。
func (s *ReportSnapshot) Statement(kind StatementKind, scope StatementScope) *StatementSnapshot {
	for _, stmt := range s.statements {
		if stmt.kind == kind && stmt.scope == scope {
			return stmt
		}
	}
	return nil
}

// Effective 返回跨版本合并后的有效事实（已排除未映射行的占位事实）。
func (s *ReportSnapshot) Effective() []EffectiveCell {
	return append([]EffectiveCell{}, s.effective...)
}

// Overrides 返回该报告的人工校对记录，供详情页区分机器值与人工值。
func (s *ReportSnapshot) Overrides() []FactOverride {
	return append([]FactOverride{}, s.overrides...)
}

// IsEmpty 判断是否还没有解析产物。
func (s *ReportSnapshot) IsEmpty() bool { return s.runID.IsZero() }

// StatementSnapshot 是快照里的一张报表：表头（列 → 期间）+ 行目录 + 事实。
type StatementSnapshot struct {
	kind         StatementKind
	scope        StatementScope
	title        string
	currency     string
	unit         string
	unitFactor   float64
	sourcePeriod string
	extraColumns []string
	periods      []PeriodRef
	rows         []*Row
	facts        []Fact
}

// NewStatementSnapshot 组装一张报表快照。
func NewStatementSnapshot(
	kind StatementKind,
	scope StatementScope,
	title, currency, unit string,
	unitFactor float64,
	sourcePeriod string,
	extraColumns []string,
	periods []PeriodRef,
	rows []*Row,
	facts []Fact,
) *StatementSnapshot {
	return &StatementSnapshot{
		kind: kind, scope: scope, title: title, currency: currency, unit: unit,
		unitFactor: unitFactor, sourcePeriod: sourcePeriod,
		extraColumns: append([]string{}, extraColumns...),
		periods:      append([]PeriodRef{}, periods...),
		rows:         append([]*Row{}, rows...),
		facts:        append([]Fact{}, facts...),
	}
}

// Kind 返回报表种类。
func (s *StatementSnapshot) Kind() StatementKind { return s.kind }

// Scope 返回报表口径。
func (s *StatementSnapshot) Scope() StatementScope { return s.scope }

// Title 返回报表标题。
func (s *StatementSnapshot) Title() string { return s.title }

// Currency 返回币种。
func (s *StatementSnapshot) Currency() string { return s.currency }

// Unit 返回披露单位原文。
func (s *StatementSnapshot) Unit() string { return s.unit }

// UnitFactor 返回披露单位换算成元的系数。
func (s *StatementSnapshot) UnitFactor() float64 { return s.unitFactor }

// SourcePeriod 返回表头原文写的期间。
func (s *StatementSnapshot) SourcePeriod() string { return s.sourcePeriod }

// ExtraColumns 返回未能归约成期间的列头原文。
func (s *StatementSnapshot) ExtraColumns() []string { return append([]string{}, s.extraColumns...) }

// Periods 返回按列序排列的期间绑定。
func (s *StatementSnapshot) Periods() []PeriodRef { return append([]PeriodRef{}, s.periods...) }

// PeriodAt 返回指定列序的期间。
func (s *StatementSnapshot) PeriodAt(ordinal int) (PeriodRef, bool) {
	for _, ref := range s.periods {
		if ref.Ordinal() == ordinal {
			return ref, true
		}
	}
	return PeriodRef{}, false
}

// Rows 返回行目录。
func (s *StatementSnapshot) Rows() []*Row { return append([]*Row{}, s.rows...) }

// Facts 返回最新一次解析的事实（含未映射行的占位事实）。
func (s *StatementSnapshot) Facts() []Fact { return append([]Fact{}, s.facts...) }

// RowAt 按行号查找行。
func (s *StatementSnapshot) RowAt(sortOrder int) (*Row, bool) {
	for _, row := range s.rows {
		if row.SortOrder() == sortOrder {
			return row, true
		}
	}
	return nil, false
}

// RawValue 返回某一行在指定列上的机器值，单位与报表披露一致（不是元）。
//
// 这里按（行号, 期间）取值，不看行的映射代码：未映射的行同样有原文数值，
// 详情页要能把它画出来。参与指标的事实由 Effective 提供，两者不混用——
// 这里是「表上印的」，那里是「折算成元、跨版本合并、人工压过机器」的。
func (s *StatementSnapshot) RawValue(row *Row, ordinal int) *float64 {
	if row == nil {
		return nil
	}
	ref, ok := s.PeriodAt(ordinal)
	if !ok {
		return nil
	}
	for i := range s.facts {
		f := s.facts[i]
		if f.sortOrder == row.SortOrder() && f.periodID == ref.ID() {
			return f.RawValue()
		}
	}
	return nil
}

// RawText 返回某一行在指定列上的原文（用于区分 - 与空白）。
func (s *StatementSnapshot) RawText(row *Row, ordinal int) string {
	if row == nil {
		return ""
	}
	ref, ok := s.PeriodAt(ordinal)
	if !ok {
		return ""
	}
	for i := range s.facts {
		f := s.facts[i]
		if f.sortOrder == row.SortOrder() && f.periodID == ref.ID() {
			return f.RawText()
		}
	}
	return ""
}

// EffectiveCell 是有效事实视图的一行：一条事实，加上它属于哪张报表。
//
// 视图按（报告, 口径, 科目, 期间）合并，本身不含报表种类；指标计算需要
// 把期间翻译成「本期列 / 对比列」，必须知道它来自哪张表，所以带上 kind。
type EffectiveCell struct {
	kind  StatementKind
	scope StatementScope
	fact  Fact
}

// NewEffectiveCell 组装一条有效事实。
func NewEffectiveCell(kind StatementKind, scope StatementScope, fact Fact) EffectiveCell {
	return EffectiveCell{kind: kind, scope: scope, fact: fact}
}

// Kind 返回报表种类。
func (c EffectiveCell) Kind() StatementKind { return c.kind }

// Scope 返回报表口径。
func (c EffectiveCell) Scope() StatementScope { return c.scope }

// Fact 返回事实本身。
func (c EffectiveCell) Fact() Fact { return c.fact }

// StatementKey 返回一张报表的稳定标识：<kind>:<scope>。
//
// 新模型里没有 statement 代理主键——一张表由（run, 种类, 口径）唯一确定。
// 对外仍需一个字符串 id：前端按它切 tab、按它把指标操作数定位回报表行。
// 用自然键拼出来，读和写两边算出的值必然一致。
func StatementKey(kind StatementKind, scope StatementScope) string {
	return kind.String() + ":" + scope.String()
}

// ParseStatementKey 是 StatementKey 的逆运算。
func ParseStatementKey(raw string) (StatementKind, StatementScope, error) {
	parts := strings.SplitN(strings.TrimSpace(raw), ":", 2)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("report: invalid statement key %q", raw)
	}
	kind, scope := StatementKind(parts[0]), StatementScope(parts[1])
	if !kind.Valid() || !scope.Valid() {
		return "", "", fmt.Errorf("report: invalid statement key %q", raw)
	}
	return kind, scope, nil
}

// CellView 是某一行某一列「人工校对前后」的完整取值。
//
// 详情页的兼容字段、映射面板、导出都从这里取：一个格子同时需要机器值、
// 人工值与最终值，三者在别处各算一遍迟早会算出三种答案。
//
// 金额一律用报表披露单位（元只出现在 Effective 里）：同一格里混用两种量纲，
// 数字会差几个数量级，而页面上看不出任何异常。
type CellView struct {
	machine    *float64
	manual     *float64
	value      *float64
	text       string
	textManual string
	confirmed  bool
	modifiedBy string
	modifiedAt time.Time
}

// Machine 返回解析产出的原始值（披露单位）。
func (c CellView) Machine() *float64 { return c.machine }

// Manual 返回人工录入的值（已折回披露单位），nil 表示没有人工值。
func (c CellView) Manual() *float64 { return c.manual }

// Value 返回最终展示值：人工值优先，缺省回落到机器值。
func (c CellView) Value() *float64 { return c.value }

// Text 返回最终展示原文（区分 "-" 与空白）。
func (c CellView) Text() string { return c.text }

// TextManual 返回人工录入的原文。
func (c CellView) TextManual() string { return c.textManual }

// Confirmed 表示这一格是否有人工校对。
func (c CellView) Confirmed() bool { return c.confirmed }

// ModifiedBy 返回校对人的标识。
func (c CellView) ModifiedBy() string { return c.modifiedBy }

// ModifiedAt 返回校对时间。
func (c CellView) ModifiedAt() time.Time { return c.modifiedAt }

// CellView 取某行某列的机器值、人工值与最终值。
//
// 人工校对按（口径, 科目, 期间）存放，所以同一科目被多行命中时这些行会看到
// 同一个校对结果。这是校对粒度的固有结果，不是这里要解决的问题。
func (s *ReportSnapshot) CellView(stmt *StatementSnapshot, row *Row, ordinal int) CellView {
	view := CellView{}
	if stmt == nil || row == nil {
		return view
	}
	ref, ok := stmt.PeriodAt(ordinal)
	if !ok {
		return view
	}
	view.machine = stmt.RawValue(row, ordinal)
	view.value = view.machine
	view.text = stmt.RawText(row, ordinal)

	code := row.Mapping().Code()
	if code == "" {
		return view
	}
	scale := stmt.unitFactor
	if !ScalesWithUnit(code) {
		scale = 1
	}
	for i := range s.overrides {
		o := s.overrides[i]
		if o.scope != stmt.scope || o.accountCode != code || o.periodID != ref.ID() || !o.confirmed {
			continue
		}
		view.manual = undoUnit(o.value, scale)
		view.textManual = o.rawText
		view.confirmed = true
		view.modifiedBy = o.modifiedBy
		view.modifiedAt = o.modifiedAt
		// 人工值为 nil 表示「确认这里确实没有数」，要压掉机器值而不是回退。
		view.value = view.manual
		view.text = o.rawText
		break
	}
	return view
}

// undoUnit 把「元」折回报表披露单位。
func undoUnit(v *float64, scale float64) *float64 {
	if v == nil || scale == 0 || scale == 1 {
		return v
	}
	out := *v / scale
	return &out
}
