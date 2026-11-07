package report

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// RunStatus 是一次解析产物的状态。
type RunStatus string

const (
	// RunRunning 正在解析。
	RunRunning RunStatus = "running"
	// RunSucceeded 解析完成，产物可用。
	RunSucceeded RunStatus = "succeeded"
	// RunFailed 解析失败，已写入的部分保留用于排查。
	RunFailed RunStatus = "failed"
)

// Valid 判断状态是否已知。
func (s RunStatus) Valid() bool {
	return s == RunRunning || s == RunSucceeded || s == RunFailed
}

// String 返回字符串形式。
func (s RunStatus) String() string { return string(s) }

// Terminated 判断是否已结束（成功或失败）。
func (s RunStatus) Terminated() bool { return s == RunSucceeded || s == RunFailed }

// CheckStatus 是勾稽校验的状态。
type CheckStatus string

const (
	// CheckPass 勾稽通过。
	CheckPass CheckStatus = "pass"
	// CheckFail 勾稽失败。
	CheckFail CheckStatus = "fail"
	// CheckSkipped 依赖科目缺失，无法判断（不是通过）。
	CheckSkipped CheckStatus = "skipped"
)

// Valid 判断状态是否已知。
func (s CheckStatus) Valid() bool {
	return s == CheckPass || s == CheckFail || s == CheckSkipped
}

// String 返回字符串形式。
func (s CheckStatus) String() string { return string(s) }

// CheckRecord 是一条勾稽校验结果（对应 report_checks 一行）。
//
// 校验结果落库后不再只是算指标时的副产物：列表页能按「勾稽是否通过」
// 筛选，分析任务可以在不健康的报告上直接拒绝运行。
type CheckRecord struct {
	scope     StatementScope
	code      string
	status    CheckStatus
	left      *float64
	right     *float64
	diff      *float64
	tolerance *float64
	detail    string
}

// NewCheckRecord 创建一条校验结果。
func NewCheckRecord(scope StatementScope, code string, status CheckStatus, left, right, diff, tolerance *float64, detail string) (CheckRecord, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return CheckRecord{}, errors.New("report: check code is required")
	}
	if !scope.Valid() {
		return CheckRecord{}, fmt.Errorf("report: invalid check scope %q", scope)
	}
	if !status.Valid() {
		return CheckRecord{}, fmt.Errorf("report: invalid check status %q", status)
	}
	return CheckRecord{
		scope: scope, code: code, status: status,
		left: left, right: right, diff: diff, tolerance: tolerance,
		detail: strings.TrimSpace(detail),
	}, nil
}

// Scope 返回口径。
func (c CheckRecord) Scope() StatementScope { return c.scope }

// Code 返回校验项代码（C1..C6）。
func (c CheckRecord) Code() string { return c.code }

// Status 返回校验状态。
func (c CheckRecord) Status() CheckStatus { return c.status }

// Left 返回左值。
func (c CheckRecord) Left() *float64 { return c.left }

// Right 返回右值。
func (c CheckRecord) Right() *float64 { return c.right }

// Diff 返回差额。
func (c CheckRecord) Diff() *float64 { return c.diff }

// Tolerance 返回容差。
func (c CheckRecord) Tolerance() *float64 { return c.tolerance }

// Detail 返回说明文字。
func (c CheckRecord) Detail() string { return c.detail }

// PeriodRef 声明「报表的某一列对应哪个期间」。
//
// ordinal 0 是本期列，1 是对比列。对比列属于哪个期间必须由解析显式声明，
// 不能靠「减一年」推算：利润表的对比列是 fy(2023)，资产负债表的对比列是
// instant(2023-12-31)，两者都叫「上期」但含义完全不同。
type PeriodRef struct {
	ordinal int
	period  Period
}

// NewPeriodRef 创建列与期间的绑定。
func NewPeriodRef(ordinal int, p Period) (PeriodRef, error) {
	if ordinal < 0 {
		return PeriodRef{}, fmt.Errorf("report: period ordinal %d is negative", ordinal)
	}
	if !p.Valid() {
		return PeriodRef{}, errors.New("report: period ref requires a resolved period")
	}
	return PeriodRef{ordinal: ordinal, period: p}, nil
}

// RehydratePeriodRef 从持久化状态重建列绑定。
func RehydratePeriodRef(ordinal int, p Period) PeriodRef {
	return PeriodRef{ordinal: ordinal, period: p}
}

// Ordinal 返回列序（0 = 本期列）。
func (r PeriodRef) Ordinal() int { return r.ordinal }

// Period 返回绑定的期间。
func (r PeriodRef) Period() Period { return r.period }

// ID 返回期间维度主键，0 表示尚未落库。
func (r PeriodRef) ID() int64 { return r.period.ID() }

// Label 返回规范期间标签。
func (r PeriodRef) Label() string { return r.period.Label() }

// IsZero 判断是否为零值。
func (r PeriodRef) IsZero() bool { return !r.period.Valid() }

// ParsedStatement 是一次解析产出的「一张表」。
//
// 结构是 header（列 → 期间）+ 行目录 + 事实，而不是「本期值 + 上期值」。
// 季报里同一张利润表会同时印「本季度」与「年初至今」，两列都属于本期数据，
// 只有两个槽位时其中一列必然被丢掉。
//
// 取值语义：同一标准科目可能被多行命中（主科目 + 其中项），
// Value 取 sortOrder 最小的非空值——与旧实现「先到先得」逐字节等价，
// 这是 M5 等价性验证能成立的前提。
type ParsedStatement struct {
	kind         StatementKind
	scope        StatementScope
	title        string
	currency     string
	unit         string
	unitFactor   float64
	sourcePeriod string
	periods      []PeriodRef
	extraColumns []string
	rows         []*Row
	facts        []Fact
}

// NewParsedStatement 创建一张解析出的报表。
//
// unitFactor 是「披露单位 → 元」的系数（元 1、千元 1e3、万元 1e4、亿元 1e8）。
// 它落在表头上而不是算指标时临时推导：单位读错一次，指标全错，
// 而放在这里可以一处修正、全局生效。
func NewParsedStatement(kind StatementKind, scope StatementScope, title, currency, unit string, unitFactor float64, sourcePeriod string, periods []PeriodRef) (*ParsedStatement, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("report: invalid statement kind %q", kind)
	}
	if scope == "" {
		scope = ScopeConsolidated
	}
	if !scope.Valid() {
		return nil, fmt.Errorf("report: invalid statement scope %q", scope)
	}
	if unitFactor <= 0 {
		return nil, fmt.Errorf("report: unit factor %v must be positive", unitFactor)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = kind.DefaultTitle()
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = "CNY"
	}
	seen := make(map[int]struct{}, len(periods))
	for _, ref := range periods {
		if _, dup := seen[ref.Ordinal()]; dup {
			return nil, fmt.Errorf("report: duplicate period ordinal %d in %s/%s", ref.Ordinal(), kind, scope)
		}
		seen[ref.Ordinal()] = struct{}{}
	}
	return &ParsedStatement{
		kind:         kind,
		scope:        scope,
		title:        title,
		currency:     currency,
		unit:         strings.TrimSpace(unit),
		unitFactor:   unitFactor,
		sourcePeriod: strings.TrimSpace(sourcePeriod),
		periods:      append([]PeriodRef{}, periods...),
		rows:         make([]*Row, 0),
		facts:        make([]Fact, 0),
	}, nil
}

// Kind 返回报表种类。
func (s *ParsedStatement) Kind() StatementKind { return s.kind }

// Scope 返回报表口径。
func (s *ParsedStatement) Scope() StatementScope { return s.scope }

// Title 返回报表标题。
func (s *ParsedStatement) Title() string { return s.title }

// Currency 返回币种。
func (s *ParsedStatement) Currency() string { return s.currency }

// Unit 返回披露单位原文（元 / 千元 / 万元 / 亿元）。
func (s *ParsedStatement) Unit() string { return s.unit }

// UnitFactor 返回披露单位换算成元的系数。
func (s *ParsedStatement) UnitFactor() float64 { return s.unitFactor }

// SourcePeriod 返回表头原文写的期间（如「2024年度」）。
func (s *ParsedStatement) SourcePeriod() string { return s.sourcePeriod }

// Periods 返回按 ordinal 升序排列的列绑定。
func (s *ParsedStatement) Periods() []PeriodRef {
	out := append([]PeriodRef{}, s.periods...)
	sort.Slice(out, func(i, j int) bool { return out[i].ordinal < out[j].ordinal })
	return out
}

// PeriodAt 返回指定列序的期间。
func (s *ParsedStatement) PeriodAt(ordinal int) (PeriodRef, bool) {
	for _, ref := range s.periods {
		if ref.ordinal == ordinal {
			return ref, true
		}
	}
	return PeriodRef{}, false
}

// CurrentPeriod 返回本期列（ordinal 0）。
func (s *ParsedStatement) CurrentPeriod() (PeriodRef, bool) { return s.PeriodAt(0) }

// PriorPeriod 返回对比列（ordinal 1）。
func (s *ParsedStatement) PriorPeriod() (PeriodRef, bool) { return s.PeriodAt(1) }

// ExtraColumns 返回未能识别成期间的列头原文（原样留档）。
func (s *ParsedStatement) ExtraColumns() []string { return append([]string{}, s.extraColumns...) }

// AddExtraColumn 记录一个无法归约为期间、但确实有数值的列。
//
// 宁可留档也不要猜：期间猜错不会报错，只会让之后所有同比环比静默错位。
func (s *ParsedStatement) AddExtraColumn(header string) {
	header = strings.TrimSpace(header)
	if header == "" {
		return
	}
	s.extraColumns = append(s.extraColumns, header)
}

// Rows 返回行目录（只读副本）。
func (s *ParsedStatement) Rows() []*Row { return append([]*Row{}, s.rows...) }

// AddRow 追加一行原文。sortOrder 必须唯一，它是事实聚合的键之一。
func (s *ParsedStatement) AddRow(row *Row) error {
	if row == nil {
		return errors.New("report: row is required")
	}
	if _, exists := s.RowAt(row.sortOrder); exists {
		return fmt.Errorf("report: duplicate row sort order %d in %s/%s", row.sortOrder, s.kind, s.scope)
	}
	s.rows = append(s.rows, row)
	return nil
}

// RowAt 按 sortOrder 查找行。
func (s *ParsedStatement) RowAt(sortOrder int) (*Row, bool) {
	for _, row := range s.rows {
		if row.sortOrder == sortOrder {
			return row, true
		}
	}
	return nil, false
}

// Facts 返回全部事实（只读副本）。
func (s *ParsedStatement) Facts() []Fact { return append([]Fact{}, s.facts...) }

// AddFact 追加一条事实。
//
// 事实必须落在已声明的列上、并且能指回某一行原文：否则它就是一条
// 没人能解释来历的数字，宁可当场报错也不要写进库。
func (s *ParsedStatement) AddFact(f Fact) error {
	if f.IsZero() {
		return errors.New("report: fact is zero")
	}
	if !s.declaresPeriod(f.periodID) {
		return fmt.Errorf("report: fact period %d is not declared in %s/%s header", f.periodID, s.kind, s.scope)
	}
	if _, ok := s.RowAt(f.sortOrder); !ok {
		return fmt.Errorf("report: fact references unknown row %d in %s/%s", f.sortOrder, s.kind, s.scope)
	}
	s.facts = append(s.facts, f)
	return nil
}

// declaresPeriod 判断某个期间是否在表头声明过。
func (s *ParsedStatement) declaresPeriod(periodID int64) bool {
	for _, ref := range s.periods {
		if ref.ID() == periodID {
			return true
		}
	}
	return false
}

// Value 返回某一行在指定列上的金额。
//
// 未映射的行返回 nil；同一科目被多行命中时取 sortOrder 最小的非空值。
// 这是旧实现 matrix.setCurrent 的「先到先得」，保留它才能保证重构前后指标一致。
func (s *ParsedStatement) Value(row *Row, ref PeriodRef) *float64 {
	if row == nil || ref.ID() <= 0 {
		return nil
	}
	code := row.Mapping().Code()
	if code == "" {
		return nil
	}
	pid := ref.ID()
	best := -1
	var out *float64
	for _, f := range s.facts {
		if f.accountCode != code || f.periodID != pid || f.value == nil {
			continue
		}
		if best < 0 || f.sortOrder < best {
			best = f.sortOrder
			out = f.value
		}
	}
	return out
}

// ValueAt 按列序取值（0 = 本期列）。
func (s *ParsedStatement) ValueAt(row *Row, ordinal int) *float64 {
	ref, ok := s.PeriodAt(ordinal)
	if !ok {
		return nil
	}
	return s.Value(row, ref)
}

// ParseRun 是一次解析产物（聚合根）。
//
// 替代旧模型「一张可覆盖的报表」：每次解析产生一个新的 run，revision 递增，
// 旧 run 永久保留。这样「这次指标为什么和上次不一样」才有答案——
// 可以 diff 两个 run，并对着 coa_version / matcher_version 判断是抽取变了
// 还是映射变了，而不是只能看到最终数字。
type ParseRun struct {
	id             RunId
	reportID       ReportId
	ownerID        ddd.OwnerID
	revision       int
	method         string
	coaVersion     string
	matcherVersion string
	status         RunStatus
	startedAt      time.Time
	finishedAt     *time.Time
	failureReason  string
	statements     []*ParsedStatement
	notes          []*Note
	checks         []CheckRecord
}

// NewParseRun 创建一次解析。
func NewParseRun(id RunId, reportID ReportId, ownerID ddd.OwnerID, revision int, method, coaVersion, matcherVersion string, now time.Time) (*ParseRun, error) {
	if id.IsZero() {
		return nil, errors.New("report: parse run id is required")
	}
	if reportID.IsZero() {
		return nil, errors.New("report: parse run report id is required")
	}
	if ownerID.IsZero() {
		return nil, errors.New("report: parse run owner is required")
	}
	if revision < 1 {
		return nil, fmt.Errorf("report: parse run revision %d must start at 1", revision)
	}
	coaVersion = strings.TrimSpace(coaVersion)
	if coaVersion == "" {
		return nil, errors.New("report: parse run requires a coa version")
	}
	matcherVersion = strings.TrimSpace(matcherVersion)
	if matcherVersion == "" {
		return nil, errors.New("report: parse run requires a matcher version")
	}
	return &ParseRun{
		id: id, reportID: reportID, ownerID: ownerID, revision: revision,
		method:     strings.TrimSpace(method),
		coaVersion: coaVersion, matcherVersion: matcherVersion,
		status: RunRunning, startedAt: now.UTC(),
		statements: make([]*ParsedStatement, 0),
		notes:      make([]*Note, 0),
		checks:     make([]CheckRecord, 0),
	}, nil
}

// RehydrateParseRun 从持久化状态重建解析（不覆盖状态机，状态与时间直接取库值）。
func RehydrateParseRun(id RunId, reportID ReportId, ownerID ddd.OwnerID, revision int, method, coaVersion, matcherVersion string, status RunStatus, startedAt time.Time, finishedAt *time.Time, failureReason string) (*ParseRun, error) {
	if !status.Valid() {
		return nil, fmt.Errorf("report: invalid parse run status %q", status)
	}
	return &ParseRun{
		id: id, reportID: reportID, ownerID: ownerID, revision: revision,
		method: method, coaVersion: coaVersion, matcherVersion: matcherVersion,
		status: status, startedAt: startedAt, finishedAt: finishedAt, failureReason: failureReason,
		statements: make([]*ParsedStatement, 0),
		notes:      make([]*Note, 0),
		checks:     make([]CheckRecord, 0),
	}, nil
}

// ID 返回解析标识。
func (r *ParseRun) ID() RunId { return r.id }

// ReportID 返回所属报告。
func (r *ParseRun) ReportID() ReportId { return r.reportID }

// OwnerID 返回归属用户。
func (r *ParseRun) OwnerID() ddd.OwnerID { return r.ownerID }

// Revision 返回该报告的解析版本号（从 1 开始）。
func (r *ParseRun) Revision() int { return r.revision }

// Method 返回抽取方式（rule / llm / hybrid）。
func (r *ParseRun) Method() string { return r.method }

// CoaVersion 返回当时使用的标准科目表版本。
func (r *ParseRun) CoaVersion() string { return r.coaVersion }

// MatcherVersion 返回当时使用的匹配器版本。
func (r *ParseRun) MatcherVersion() string { return r.matcherVersion }

// Status 返回解析状态。
func (r *ParseRun) Status() RunStatus { return r.status }

// StartedAt 返回开始时间。
func (r *ParseRun) StartedAt() time.Time { return r.startedAt }

// FinishedAt 返回结束时间，nil 表示未结束。
func (r *ParseRun) FinishedAt() *time.Time { return r.finishedAt }

// FailureReason 返回失败原因。
func (r *ParseRun) FailureReason() string { return r.failureReason }

// Statements 返回解析出的报表（只读副本）。
func (r *ParseRun) Statements() []*ParsedStatement {
	return append([]*ParsedStatement{}, r.statements...)
}

// Statement 按种类与口径查找报表。
func (r *ParseRun) Statement(kind StatementKind, scope StatementScope) (*ParsedStatement, bool) {
	for _, s := range r.statements {
		if s.kind == kind && s.scope == scope {
			return s, true
		}
	}
	return nil, false
}

// AddStatement 追加一张报表。同一 (种类, 口径) 只能有一张。
func (r *ParseRun) AddStatement(s *ParsedStatement) error {
	if s == nil {
		return errors.New("report: statement is required")
	}
	if _, exists := r.Statement(s.kind, s.scope); exists {
		return fmt.Errorf("report: duplicate statement %s/%s in run %s", s.kind, s.scope, r.id)
	}
	r.statements = append(r.statements, s)
	return nil
}

// Notes 返回附注（只读副本）。附注随 run 一起落库、一起替换：
// 重解析产生新 run，旧 run 的附注原样留着，可以对着两次解析比附注。
func (r *ParseRun) Notes() []*Note { return append([]*Note{}, r.notes...) }

// AddNote 追加一条附注。
//
// 附注必须属于本 run：报告对不上说明调用方把别的报告的附注挂了进来，
// 这种错误不会自己暴露，只会在详情页悄悄串数据。
func (r *ParseRun) AddNote(n *Note) error {
	if n == nil {
		return errors.New("report: note is required")
	}
	if n.RunID() != r.id {
		return fmt.Errorf("report: note %s belongs to run %s, not %s", n.ID(), n.RunID(), r.id)
	}
	if n.ReportID() != r.reportID {
		return fmt.Errorf("report: note %s belongs to report %s, not %s", n.ID(), n.ReportID(), r.reportID)
	}
	r.notes = append(r.notes, n)
	return nil
}

// Checks 返回勾稽结果（只读副本）。
func (r *ParseRun) Checks() []CheckRecord { return append([]CheckRecord{}, r.checks...) }

// AddCheck 追加一条勾稽结果。同一 (口径, 校验项) 只能有一条。
func (r *ParseRun) AddCheck(c CheckRecord) error {
	for _, existing := range r.checks {
		if existing.scope == c.scope && existing.code == c.code {
			return fmt.Errorf("report: duplicate check %s/%s in run %s", c.code, c.scope, r.id)
		}
	}
	r.checks = append(r.checks, c)
	return nil
}

// Healthy 判断是否存在勾稽失败。
//
// skipped 不算失败：它表示「数据不足以判断」，把它当失败会让所有报告
// 永远不健康。这与 indicator.Healthy 的口径保持一致。
func (r *ParseRun) Healthy() bool {
	for _, c := range r.checks {
		if c.status == CheckFail {
			return false
		}
	}
	return true
}

// Succeed 标记解析成功。只有进行中的解析可以成功，重复结束是调用方缺陷。
func (r *ParseRun) Succeed(now time.Time) error {
	if r.status != RunRunning {
		return fmt.Errorf("report: parse run %s is %s, cannot succeed", r.id, r.status)
	}
	r.status = RunSucceeded
	t := now.UTC()
	r.finishedAt = &t
	return nil
}

// Fail 标记解析失败。已写入的产物保留，用于排查「抽到一半崩了」。
func (r *ParseRun) Fail(reason string, now time.Time) error {
	if r.status != RunRunning {
		return fmt.Errorf("report: parse run %s is %s, cannot fail", r.id, r.status)
	}
	r.status = RunFailed
	r.failureReason = strings.TrimSpace(reason)
	t := now.UTC()
	r.finishedAt = &t
	return nil
}
