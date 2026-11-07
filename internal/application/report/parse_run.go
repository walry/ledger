package report

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// 本文件负责把「抽取结果」翻译成新模型（ParseRun + ParsedStatement + Fact）。
//
// 这是解析产物唯一的落库路径：抽取器给的是「一张表 + 两列金额」，
// 这里补上它缺的那一半信息——列头对应哪个期间、金额是什么单位、
// 每一行映射到哪个标准科目。这三件事都在落库前做完，而不是留到算指标时
// 临时推断：期间猜错不报错，只会让之后所有同比环比静默错位。

// parseRunBuilder 把一份抽取结果装配成一次解析产物。
type parseRunBuilder struct {
	periods reportdomain.PeriodRepository
	matcher *coadomain.Matcher
	ids     idgen.Generator
	// fallback 是报表声明的报告期（如「2025 年」），只在单张表的期间认不出来时兜底。
	fallback string
}

func newParseRunBuilder(periods reportdomain.PeriodRepository, catalog coadomain.Catalog, ids idgen.Generator) *parseRunBuilder {
	return &parseRunBuilder{periods: periods, matcher: coadomain.NewMatcher(catalog), ids: ids}
}

// withFallback 指定报表级期间，作为单表期间认不出来时的兜底。
//
// 抽取器并不总能给每张表都填上期间：现金流量表在不少年报里表头只有「金额1/上期金额」，
// 报表级期间也是空的。新模型以期间为维度，认不出期间就只能整张跳过——
// 三张表少一张不会报错，只会让现金流指标静默变成「缺科目」。
// 报告本身声明的报告期足以补上这个洞：同一份年报里的三张表说的是同一个期间。
func (b *parseRunBuilder) withFallback(label string) *parseRunBuilder {
	b.fallback = strings.TrimSpace(label)
	return b
}

// build 装配一次解析产物。
//
// 单张报表的期间无法归约时，跳过这张表而不是让整次解析失败：
// 少一张表仍比整份报告解析失败有用。跳过的原因由 skipped 返回，调用方写进 trace。
func (b *parseRunBuilder) build(
	ctx context.Context,
	reportID reportdomain.ReportId,
	owner ddd.OwnerID,
	revision int,
	method string,
	runID reportdomain.RunId,
	in reportservice.ExtractionResult,
	now time.Time,
) (*reportdomain.ParseRun, []string, error) {
	prepared, skipped, err := b.prepareStatements(ctx, in.Statements, now)
	if err != nil {
		return nil, skipped, err
	}
	if len(prepared) == 0 {
		return nil, skipped, errors.New("report: no statement could be resolved into periods")
	}
	// run id 由调用方给：它同时是这次处理尝试的轨迹 id，先有日志、后有 run 行。
	if runID == "" {
		runID = reportdomain.RunId(b.ids.New())
	}
	run, err := reportdomain.NewParseRun(
		runID, reportID, owner, revision,
		method, coaVersion, matcherVersion, now,
	)
	if err != nil {
		return nil, skipped, err
	}
	for _, stmt := range prepared {
		if err := run.AddStatement(stmt); err != nil {
			return nil, skipped, err
		}
	}
	if err := b.addNotes(run, in.Notes, now); err != nil {
		return nil, skipped, err
	}
	checks, err := checksForRun(run)
	if err != nil {
		return nil, skipped, err
	}
	for _, c := range checks {
		if err := run.AddCheck(c); err != nil {
			return nil, skipped, err
		}
	}
	if err := run.Succeed(now); err != nil {
		return nil, skipped, err
	}
	return run, skipped, nil
}

// coaVersion / matcherVersion 记录「这次结果是用哪一版规则算出来的」。
//
// 目前两者都没有独立版本号：科目表随应用发布整体更新，匹配规则写死在代码里。
// 先落固定值，等它们真的可独立演进时再替换——留空会让「这次指标为什么变了」无从答起。
const (
	coaVersion     = "builtin-v1"
	matcherVersion = "exact-v1"
)

// addNotes 把附注挂到 run 上。
//
// 附注随 run 落库而不是随报告：重解析会重新抽一遍附注，挂在报告上就只能覆盖，
// 覆盖即丢失。抽不出内容的附注直接跳过，不制造空行。
func (b *parseRunBuilder) addNotes(run *reportdomain.ParseRun, notes []reportservice.ExtractedNote, now time.Time) error {
	for _, n := range notes {
		note, err := reportdomain.NewNote(
			reportdomain.NoteId(b.ids.New()),
			run.ReportID(),
			run.ID(),
			run.OwnerID(),
			n.NoteNo, n.NoteType, n.Title, n.Content,
			n.SortOrder, run.Method(), now,
		)
		if err != nil {
			// 一条空附注不该让整次解析失败：附注是辅助材料，正文才是主产物。
			continue
		}
		if err := run.AddNote(note); err != nil {
			return err
		}
	}
	return nil
}

// prepareStatements 把抽取出来的表逐张翻译成 ParsedStatement。
func (b *parseRunBuilder) prepareStatements(
	ctx context.Context,
	statements []reportservice.ExtractedStatement,
	now time.Time,
) ([]*reportdomain.ParsedStatement, []string, error) {
	out := make([]*reportdomain.ParsedStatement, 0, len(statements))
	skipped := make([]string, 0)
	for _, stmt := range statements {
		parsed, err := b.prepareStatement(ctx, stmt, now)
		if err != nil {
			if errors.Is(err, reportdomain.ErrUnparsablePeriod) {
				skipped = append(skipped, fmt.Sprintf("%s: %v", stmt.Kind, err))
				continue
			}
			return nil, skipped, err
		}
		out = append(out, parsed)
	}
	return out, skipped, nil
}

func (b *parseRunBuilder) prepareStatement(
	ctx context.Context,
	stmt reportservice.ExtractedStatement,
	now time.Time,
) (*reportdomain.ParsedStatement, error) {
	refs, extra, err := b.resolvePeriods(ctx, stmt)
	if err != nil {
		return nil, err
	}

	factor := reportdomain.UnitFactor(stmt.Unit)
	parsed, err := reportdomain.NewParsedStatement(
		stmt.Kind, stmt.Scope, stmt.Title, stmt.Currency, stmt.Unit,
		factor, stmt.Period, refs,
	)
	if err != nil {
		return nil, err
	}
	for _, header := range extra {
		parsed.AddExtraColumn(header)
	}

	seen := make(map[int]struct{}, len(stmt.Items))
	for _, item := range stmt.Items {
		order := item.SortOrder
		if _, dup := seen[order]; dup {
			// 同一份抽取结果里行号重复说明上游有 bug，但落库不该因此失败：
			// 保留第一行，剩下的丢弃，少一行比整份报告打不开好。
			continue
		}
		seen[order] = struct{}{}
		row, err := b.buildRow(item, order, now)
		if err != nil {
			continue
		}
		if err := parsed.AddRow(row); err != nil {
			return nil, err
		}
		if err := addFacts(parsed, row, item, refs, factor); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

// buildRow 造一行原文并写入自动匹配结果。
func (b *parseRunBuilder) buildRow(item reportservice.ExtractedItem, order int, now time.Time) (*reportdomain.Row, error) {
	source := reportdomain.NewRowSource(item.SourcePage, item.SourceTable, item.SourceRow, item.SourceText)
	row, err := reportdomain.NewRow(item.Label, item.Section, item.Level, order, item.IsTotal)
	if err != nil {
		return nil, err
	}
	row.SetSource(source)
	if isEmptyRow(item) && coadomain.IsSectionLabel(item.Label) {
		// 标题行本就不该映射：让它留在分母里，覆盖率永远到不了 100%。
		section := reportdomain.RehydrateRow(
			item.Label, item.Section, item.Level, order, item.IsTotal,
			reportdomain.SectionMapping(),
		)
		section.SetSource(source)
		return section, nil
	}
	suggestion, ok := b.matcher.Suggest(item.Label)
	if !ok {
		return row, nil
	}
	confidence := suggestion.Confidence
	if err := row.AutoMatch(suggestion.Code, &confidence, now); err != nil {
		return nil, err
	}
	return row, nil
}

// isEmptyRow 判断这一行是否完全没有金额（含原文）。
func isEmptyRow(item reportservice.ExtractedItem) bool {
	return item.Current == nil && item.Prior == nil &&
		item.CurrentText == "" && item.PriorText == ""
}

// addFacts 把一行的本期/上期金额折成事实。
//
// 未映射的行同样留事实，挂在占位科目代码上（`@row:<种类>:<行号>`）：
// 详情页要把这一行印出来的数字原样画出来，人工事后把这一行映射到科目时，
// 只要原地改事实的科目代码就能立刻生效，不必为了一个映射改动重跑整份报告。
// 占位事实被有效事实视图（`v_fact_effective`）排除，不会混进指标。
//
// 金额按报表单位换算到「元」再落库（每股类科目除外），这样读出来
// 可以直接参与计算，不必再问一次「这张表是什么单位」。
func addFacts(
	parsed *reportdomain.ParsedStatement,
	row *reportdomain.Row,
	item reportservice.ExtractedItem,
	refs []reportdomain.PeriodRef,
	factor float64,
) error {
	code := row.Mapping().Code()
	if code == "" {
		code = reportdomain.RowPlaceholderCode(parsed.Kind(), row.SortOrder())
	}
	scale := factor
	if !reportdomain.ScalesWithUnit(code) {
		scale = 1
	}
	columns := [2]struct {
		value *float64
		text  string
	}{
		{item.Current, item.CurrentText},
		{item.Prior, item.PriorText},
	}
	for ordinal, column := range columns {
		if ordinal >= len(refs) {
			break
		}
		nullReason := reportdomain.NullReason("")
		var value *float64
		var rawValue *float64
		if column.value != nil {
			scaled := *column.value * scale
			value = &scaled
			raw := *column.value
			rawValue = &raw
		} else {
			nullReason = nullReasonFromText(column.text)
			if nullReason == "" {
				// 完全空白的格子没有信息量，不落事实：否则每张表每个空格都成一行噪音。
				continue
			}
		}
		fact, err := reportdomain.NewFact(
			code, refs[ordinal].ID(), row.SortOrder(),
			value, rawValue, column.text, nullReason, row.Mapping().Confidence(),
		)
		if err != nil {
			return err
		}
		if err := parsed.AddFact(fact); err != nil {
			return err
		}
	}
	return nil
}

// nullReasonFromText 解释「这一格为什么没有数字」。
//
// 三态的意义在于区分「报表说没有」（dash / na）和「我们没读出来」（parse_error）：
// 前者可以放心当 0 参与分析，后者必须让人来看。
func nullReasonFromText(text string) reportdomain.NullReason {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	switch {
	case isDashText(t):
		return reportdomain.NullDash
	case isNotApplicableText(t):
		return reportdomain.NullNA
	default:
		return reportdomain.NullParseError
	}
}

var dashTexts = map[string]bool{
	"-": true, "--": true, "---": true, "——": true, "—": true, "–": true,
	"－": true, "／": true, "\\": true, "\\ ": true,
}

func isDashText(t string) bool { return dashTexts[t] }

func isNotApplicableText(t string) bool {
	upper := strings.ToUpper(t)
	return upper == "N/A" || upper == "NA" || t == "不适用" || t == "无"
}

// resolvePeriods 把列头还原成期间，返回本次要声明的列与无法归约的额外列。
//
// 只有两列会带金额（抽取器只有本期/上期两个槽位），第三列及以后整列进 extra：
// 与其猜它的语义，不如原样留档——季报里的「年初至今」列被静默丢弃，
// 正是这次重构要解决的问题之一。
func (b *parseRunBuilder) resolvePeriods(
	ctx context.Context,
	stmt reportservice.ExtractedStatement,
) ([]reportdomain.PeriodRef, []string, error) {
	kind := stmt.Kind
	columns := stmt.Columns
	sourcePeriod := strings.TrimSpace(stmt.Period)

	base, baseErr := reportdomain.ParsePeriodLabel(sourcePeriod, kind, reportdomain.Period{})
	if baseErr != nil {
		// 报表级期间都认不出来时，退而求其次：用第一列表头当基准。
		if len(columns) > 0 {
			if parsed, err := reportdomain.ParsePeriodLabel(columns[0], kind, reportdomain.Period{}); err == nil {
				base, baseErr = parsed, nil
			}
		}
	}
	if baseErr != nil && b.fallback != "" {
		// 最后退到报告声明的报告期。宁可沿用整份报告的期间，也不要丢一整张表：
		// 期间对不上会被勾稽校验发现，整张表消失则不会有任何报错。
		if parsed, err := reportdomain.ParsePeriodLabel(b.fallback, kind, reportdomain.Period{}); err == nil {
			base, baseErr = parsed, nil
		}
	}
	if baseErr != nil {
		return nil, nil, fmt.Errorf("report: %s: %w", sourcePeriod, baseErr)
	}

	refs := make([]reportdomain.PeriodRef, 0, 2)
	seen := make(map[int64]struct{}, 2)
	for ordinal := 0; ordinal < 2; ordinal++ {
		period, err := columnPeriod(kind, base, columns, ordinal)
		if err != nil {
			if ordinal == 0 {
				return nil, nil, err
			}
			// 对比列还原失败时整次放弃这张表：少一列金额不报错，只会让同比算错。
			return nil, nil, fmt.Errorf("report: %s comparison column: %w", kind, err)
		}
		persisted, err := b.periods.Ensure(ctx, period)
		if err != nil {
			return nil, nil, fmt.Errorf("report: persist period %s: %w", period.Label(), err)
		}
		if _, dup := seen[persisted.ID()]; dup {
			// 两列指向同一个期间（例如只有一列数据、另一列靠推算），只声明一次。
			continue
		}
		seen[persisted.ID()] = struct{}{}
		ref, err := reportdomain.NewPeriodRef(ordinal, persisted)
		if err != nil {
			return nil, nil, err
		}
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return nil, nil, fmt.Errorf("report: %s: no column period could be resolved", kind)
	}

	extra := make([]string, 0, 2)
	for i := len(refs); i < len(columns); i++ {
		if header := strings.TrimSpace(columns[i]); header != "" {
			extra = append(extra, header)
		}
	}
	return refs, extra, nil
}

// columnPeriod 解析第 ordinal 列的期间。
//
// 列头优先：报表上印的「2023年12月31日」比任何推算都可靠。
// 列头缺失或认不出来时才回落到推算——对照列按上年同类期间解释，
// 资产负债表取上年末（时点值），利润表/现金流量表取上年同期（流量值）。
func columnPeriod(
	kind reportdomain.StatementKind,
	base reportdomain.Period,
	columns []string,
	ordinal int,
) (reportdomain.Period, error) {
	if ordinal < len(columns) {
		if header := strings.TrimSpace(columns[ordinal]); header != "" {
			if parsed, err := reportdomain.ParsePeriodLabel(header, kind, base); err == nil {
				return parsed, nil
			}
		}
	}
	if ordinal == 0 {
		return base, nil
	}
	if kind == reportdomain.StatementBalanceSheet {
		return base.Opening()
	}
	return base.PriorYear()
}

// runWriter 把一次抽取结果写进 ParseRun——这是解析产物唯一的落库路径。
//
// 与旧的 StatementRepository.Replace 的根本区别：Replace 是「删了再写」，
// 同一份报告只留最后一版；这里每次解析都是新的一行 revision，
// 旧版本连同它的事实、附注、勾稽结果一起留着。
type runWriter struct {
	periods reportdomain.PeriodRepository
	runs    reportdomain.RunRepository
	catalog coadomain.Catalog
	ids     idgen.Generator
	clk     clock.Clock
	trace   *tracer
	logger  *slog.Logger
}

func newRunWriter(
	periods reportdomain.PeriodRepository,
	runs reportdomain.RunRepository,
	catalog coadomain.Catalog,
	ids idgen.Generator,
	clk clock.Clock,
	trace *tracer,
	logger *slog.Logger,
) *runWriter {
	if logger == nil {
		logger = slog.Default()
	}
	if clk == nil {
		clk = clock.System()
	}
	return &runWriter{
		periods: periods, runs: runs, catalog: catalog,
		ids: ids, clk: clk, trace: trace, logger: logger,
	}
}

// save 写入一份解析产物。
//
// 与双写期不同，这里的失败不再被吞掉：解析产物是唯一的报表数据，
// 写不进去就是这次解析失败了，调用方必须把任务标红并说明原因——
// 静默降级会让详情页显示一份空报告，比报错更难排查。
func (w *runWriter) save(
	ctx context.Context,
	reportID reportdomain.ReportId,
	owner ddd.OwnerID,
	method string,
	in reportservice.ExtractionResult,
	fallbackPeriod string,
	runID reportdomain.RunId,
) error {
	if w == nil || w.runs == nil || w.periods == nil || w.catalog == nil {
		return errors.New("report: parse run storage is not configured")
	}
	start := w.clk.Now()
	method = extractionMethod(method)
	// 落库这两条日志也属于同一次尝试：交给调用方定好的 run id，
	// 详情页按 run 筛选时才不会漏掉「写进去了但失败了」这种最关键的一行。
	trace := w.trace.scoped(runID)
	revision, err := w.runs.NextRevision(ctx, reportID)
	if err != nil {
		return fmt.Errorf("report: next parse run revision: %w", err)
	}
	run, skipped, err := newParseRunBuilder(w.periods, w.catalog, w.ids).
		withFallback(fallbackPeriod).
		build(ctx, reportID, owner, revision, method, runID, in, w.clk.Now())
	if err != nil {
		return fmt.Errorf("report: build parse run: %w", err)
	}
	if len(skipped) > 0 {
		// 少一张表也照写：剩下的表仍然可用，缺的那张由 trace 指出来源。
		trace.warn(ctx, reportID, reportdomain.TraceStageRun, "部分报表无法归约期间，已跳过",
			fld("revision", revision), fld("skipped", strings.Join(skipped, "; ")))
	}
	if err := w.runs.SaveRun(ctx, run); err != nil {
		return fmt.Errorf("report: save parse run: %w", err)
	}
	facts := 0
	for _, stmt := range run.Statements() {
		facts += len(stmt.Facts())
	}
	trace.done(ctx, reportID, reportdomain.TraceStageRun, "写入解析产物完成", time.Since(start),
		fld("runId", run.ID().String()),
		fld("revision", revision),
		fld("statements", len(run.Statements())),
		fld("notes", len(run.Notes())),
		fld("facts", facts),
		fld("checks", len(run.Checks())),
		fld("healthy", run.Healthy()),
	)
	return nil
}

// runChecksSource 把一次解析产物当作勾稽校验的取值来源。
//
// 取值顺序刻意与旧实现 matrix.setCurrent 对齐：先按 (种类, 口径) 排报表，
// 再按行号排行，同一科目取第一条非空值。
type runChecksSource struct {
	values map[string]map[indicatordomain.Phase]*float64
}

func (s runChecksSource) Value(code string, ph indicatordomain.Phase) *float64 {
	phases, ok := s.values[code]
	if !ok {
		return nil
	}
	return phases[ph]
}

func (s runChecksSource) Has(code string) bool {
	_, ok := s.values[code]
	return ok
}

// checksForRun 由解析产物直接算出勾稽结果。
//
// 落库后勾稽不再只是「有人打开指标页才会算」的副产物：列表页能按健康度筛选，
// 分析任务可以在不健康的报告上直接拒绝运行。
func checksForRun(run *reportdomain.ParseRun) ([]reportdomain.CheckRecord, error) {
	source, scope := runSource(run)
	unit := 1.0
	statements := append([]*reportdomain.ParsedStatement{}, run.Statements()...)
	sort.SliceStable(statements, func(i, j int) bool {
		if statements[i].Kind() != statements[j].Kind() {
			return statements[i].Kind() < statements[j].Kind()
		}
		return statements[i].Scope() < statements[j].Scope()
	})
	for _, stmt := range statements {
		if factor := stmt.UnitFactor(); factor > unit {
			unit = factor
		}
	}
	checks := indicatordomain.RunChecks(source, unit)
	out := make([]reportdomain.CheckRecord, 0, len(checks))
	for _, c := range checks {
		record, err := reportdomain.NewCheckRecord(
			scope, c.Code, reportdomain.CheckStatus(c.Status),
			c.Left, c.Right, c.Diff, c.Tolerance, c.Detail,
		)
		if err != nil {
			return nil, fmt.Errorf("report: build check %s: %w", c.Code, err)
		}
		out = append(out, record)
	}
	return out, nil
}

// runSource 把解析产物摊平成「科目 → 期间值」的取值表，并返回报表口径。
func runSource(run *reportdomain.ParseRun) (runChecksSource, reportdomain.StatementScope) {
	values := make(map[string]map[indicatordomain.Phase]*float64, 64)
	scope := reportdomain.ScopeConsolidated
	statements := append([]*reportdomain.ParsedStatement{}, run.Statements()...)
	sort.SliceStable(statements, func(i, j int) bool {
		if statements[i].Kind() != statements[j].Kind() {
			return statements[i].Kind() < statements[j].Kind()
		}
		return statements[i].Scope() < statements[j].Scope()
	})
	for _, stmt := range statements {
		if stmt.Scope().Valid() {
			scope = stmt.Scope()
		}
		rows := append([]*reportdomain.Row{}, stmt.Rows()...)
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].SortOrder() < rows[j].SortOrder() })
		for _, row := range rows {
			code := row.Mapping().Code()
			if code == "" {
				continue
			}
			phases, ok := values[code]
			if !ok {
				phases = make(map[indicatordomain.Phase]*float64, 2)
				values[code] = phases
			}
			if _, set := phases[indicatordomain.PhaseCurrent]; !set {
				if v := stmt.ValueAt(row, 0); v != nil {
					phases[indicatordomain.PhaseCurrent] = v
				}
			}
			if _, set := phases[indicatordomain.PhaseOpening]; !set {
				if v := stmt.ValueAt(row, 1); v != nil {
					phases[indicatordomain.PhaseOpening] = v
				}
			}
		}
	}
	return runChecksSource{values: values}, scope
}
