package investor

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	codomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// SeriesCollector 把一只股票的多份报告汇总成一条期间序列。
//
// 它是投资者分析**唯一**的取数入口：概览、分析产物、行业横截面都调它，
// 避免「页面上看到的 ROE」和「分析里用的 ROE」各算一遍、然后算出两个数。
type SeriesCollector struct {
	reports   reportdomain.StockRepository
	snapshots reportdomain.SnapshotRepository
	catalog   codomain.Catalog
	registry  *indicatordomain.Registry
}

// NewSeriesCollector 创建取数器。
func NewSeriesCollector(
	reports reportdomain.StockRepository,
	snapshots reportdomain.SnapshotRepository,
	catalog codomain.Catalog,
	registry *indicatordomain.Registry,
) *SeriesCollector {
	return &SeriesCollector{
		reports: reports, snapshots: snapshots, catalog: catalog, registry: registry,
	}
}

// IndicatorCodes 返回横截面要计算的指标代码，顺序即指标定义的声明顺序。
//
// 横截面只认「可视化指标」：Hidden 的辅助指标是表达式的中间量，
// 拿出来做同业排名没有意义，而且它们通常是别的指标的线性组合。
func (c *SeriesCollector) IndicatorCodes() []string {
	if c.registry == nil {
		return nil
	}
	defs := c.registry.Visible()
	out := make([]string, 0, len(defs))
	for _, def := range defs {
		out = append(out, def.Code)
	}
	return out
}

// Collect 组装某只股票在指定口径下的年度序列。
//
// 三条取舍（设计文档 §5.2 的落地细节）：
//
//   - 同一年只保留一个点。序列的用途是看年度趋势，把年报与三季报混在一条线上，
//     同比就变成两种口径相减。同一年内按 年报 > 累计 > 单季 > 时点 取舍，
//     被淘汰的报告写进 Excluded，而不是静默丢弃。
//   - 每个点取该年的年末列：利润表/现金流量表给 fy，资产负债表给 instant，
//     两者期间 ID 不同，各自按年份匹配，不假装它们相等。
//   - 勾稽失败的报告整份排除。一份报表内部对不上，说明抽取本身就不可信，
//     这样的数字进入趋势比缺一年更危险。
func (c *SeriesCollector) Collect(
	ctx context.Context,
	code ddd.StockCode,
	scope reportdomain.StatementScope,
) (domain.Series, error) {
	series := domain.Series{StockCode: code.String(), Scope: scope.String()}
	reports, err := c.reports.ListByStock(ctx, code)
	if err != nil {
		return domain.Series{}, fmt.Errorf("investor: list reports for %s: %w", code, err)
	}

	var candidates []candidate
	for _, rep := range reports {
		cands, skip, err := c.candidatesOf(ctx, rep, scope)
		if err != nil {
			return domain.Series{}, err
		}
		if skip != nil {
			series.Excluded = append(series.Excluded, *skip)
			continue
		}
		candidates = append(candidates, cands...)
	}

	points, excluded, warnings := c.selectPoints(candidates, scope)
	series.Points = points
	series.Excluded = append(series.Excluded, excluded...)
	series.Warnings = append(series.Warnings, warnings...)
	sortExcluded(series.Excluded)
	series.Warnings = append(series.Warnings, historyWarnings(series.Points)...)
	return series, nil
}

// candidate 是一份报告贡献的一个期间列。
//
// 主点来自报表第 0 列（本期），次点来自第 1 列（对比期）。次点同样进候选池：
// 缺一份 2023 年报时，2024 年报的对比列就是唯一能拿到的 2023 数据。
type candidate struct {
	report    *reportdomain.Report
	snapshot  *reportdomain.ReportSnapshot
	period    reportdomain.PeriodRef
	primary   bool
	evaluated indicatordomain.SnapshotResult // 仅主点有效
	healthy   bool
}

// candidatesOf 把一份报告转成候选点；不能参与时返回排除记录而不是报错。
//
// 只有基础设施错误（快照读不出来）才向上返回 error——「这份报告不该进趋势」
// 是业务判断，必须留在数据里让用户看到。
func (c *SeriesCollector) candidatesOf(
	ctx context.Context,
	rep *reportdomain.Report,
	scope reportdomain.StatementScope,
) ([]candidate, *domain.ExcludedReport, error) {
	skip := func(period, reason, detail string) *domain.ExcludedReport {
		return &domain.ExcludedReport{
			ReportID:   rep.ID().String(),
			ReportName: rep.Name(),
			Period:     period,
			ParsedAt:   rep.ParsedAt(),
			Reason:     reason,
			Detail:     detail,
		}
	}

	if rep.Status() != reportdomain.StatusParsed {
		return nil, skip("", domain.ExcludeNotParsed,
			fmt.Sprintf("报告状态为 %s，尚未解析完成", rep.Status())), nil
	}
	snapshot, err := c.snapshots.Load(ctx, rep.ID())
	if err != nil {
		return nil, nil, fmt.Errorf("investor: load snapshot %s: %w", rep.ID(), err)
	}
	if snapshot.IsEmpty() {
		return nil, skip("", domain.ExcludeNoParseRun, "报告状态为 parsed，但没有成功的解析产物"), nil
	}
	stmt := anchorStatement(snapshot, scope)
	if stmt == nil {
		return nil, skip("", domain.ExcludeScopeMissing,
			fmt.Sprintf("没有%s口径的报表", scopeLabel(scope))), nil
	}
	if cur := reportCurrency(stmt, rep); cur != "" && !isCNY(cur) {
		return nil, skip(stmt.SourcePeriod(), domain.ExcludeCurrencyMismatch,
			fmt.Sprintf("币种为 %s，不做汇率折算", cur)), nil
	}
	primary, ok := stmt.PeriodAt(0)
	if !ok {
		return nil, skip(stmt.SourcePeriod(), domain.ExcludeNoPeriod,
			"报表没有本期列绑定，无法定位期间"), nil
	}
	if !hasPeriodData(snapshot, scope, primary.ID()) {
		return nil, skip(primary.Label(), domain.ExcludeEmptyPeriod,
			"本期列没有解析出任何数值"), nil
	}
	evaluated := indicatordomain.EvaluateSnapshot(c.registry, c.catalog, snapshot, scope)
	if !evaluated.Healthy {
		return nil, skip(primary.Label(), domain.ExcludeUnhealthy,
			fmt.Sprintf("勾稽校验未通过（%s）", failedChecks(evaluated.Checks))), nil
	}

	out := []candidate{{
		report: rep, snapshot: snapshot, period: primary,
		primary: true, evaluated: evaluated, healthy: true,
	}}
	if prior, ok := stmt.PeriodAt(1); ok && hasPeriodData(snapshot, scope, prior.ID()) {
		out = append(out, candidate{
			report: rep, snapshot: snapshot, period: prior, healthy: true,
		})
	}
	return out, nil, nil
}

// anchorStatement 选出代表「这份报告期间」的那张表。
//
// 利润表与现金流量表带 duration，能区分年报和季报；资产负债表只有时点，
// 一份 2024 年报和一份 2024 三季报的资产负债表都是 instant，无法单独判断
// 覆盖多长时间，所以流量表优先。
func anchorStatement(
	snapshot *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
) *reportdomain.StatementSnapshot {
	for _, kind := range []reportdomain.StatementKind{
		reportdomain.StatementIncome,
		reportdomain.StatementCashFlow,
		reportdomain.StatementBalanceSheet,
	} {
		if stmt := snapshot.Statement(kind, scope); stmt != nil {
			return stmt
		}
	}
	for _, stmt := range snapshot.Statements() {
		if stmt.Scope() == scope {
			return stmt
		}
	}
	return nil
}

func reportCurrency(stmt *reportdomain.StatementSnapshot, rep *reportdomain.Report) string {
	if cur := strings.TrimSpace(stmt.Currency()); cur != "" {
		return cur
	}
	return strings.TrimSpace(rep.Company().Currency)
}

// isCNY 只认明确写成人民币的币种。空值按人民币处理（历史数据没记币种），
// 其余一律排除——没有汇率就不要假装能换算。
func isCNY(cur string) bool {
	switch strings.ToUpper(strings.TrimSpace(cur)) {
	case "CNY", "RMB", "人民币":
		return true
	default:
		return false
	}
}

// selectPoints 按年份分组，每年选一个代表点，被整份淘汰的报告进 Excluded。
//
// 期间的**区间由本期列决定**：对比列只用于填补区间内缺失的年份，不向前后外推。
// 理由很实际——用户传了 2022、2023、2024 三年报告，序列就该是三年；
// 把 2022 年报的 2021 对比列也算进来，等于凭空多出一年没有上传过的数据。
//
// 唯一例外是「只有一年本期列」：这时区间退化成一点，没有洞可补。若仍按上面的规则
// 执行，只传一份年报的用户永远拿不到第二个点、永远算不出趋势——而这份报告的对比列
// 恰恰就是唯一可用的上年数据。此时把对比列一并收下，取舍仍走 betterCandidate。
func (c *SeriesCollector) selectPoints(
	candidates []candidate,
	scope reportdomain.StatementScope,
) ([]domain.Point, []domain.ExcludedReport, []domain.Warning) {
	byYear := make(map[int][]candidate, len(candidates))
	primaryByYear := make(map[int][]candidate, len(candidates))
	minYear, maxYear := 0, 0
	for _, cand := range candidates {
		year := cand.period.Period().Year()
		byYear[year] = append(byYear[year], cand)
		if !cand.primary {
			continue
		}
		primaryByYear[year] = append(primaryByYear[year], cand)
		if minYear == 0 || year < minYear {
			minYear = year
		}
		if year > maxYear {
			maxYear = year
		}
	}
	if len(primaryByYear) == 0 {
		return nil, nil, nil
	}
	years := make([]int, 0, len(primaryByYear))
	for year := range primaryByYear {
		years = append(years, year)
	}
	if len(primaryByYear) == 1 {
		// 退化区间：只有一份报告的本期列，对比列是唯一的上期数据来源。
		for year := range byYear {
			if _, ok := primaryByYear[year]; ok {
				continue
			}
			years = append(years, year)
		}
	} else {
		for year := minYear + 1; year < maxYear; year++ {
			if _, ok := primaryByYear[year]; ok {
				continue
			}
			if len(byYear[year]) > 0 {
				years = append(years, year)
			}
		}
	}
	sort.Ints(years)

	points := make([]domain.Point, 0, len(years))
	var excluded []domain.ExcludedReport
	var warnings []domain.Warning
	for _, year := range years {
		group := primaryByYear[year]
		if len(group) == 0 {
			// 区间内的空洞：用对比列补齐（此时 group 全是次点）。
			group = byYear[year]
		}
		winner := 0
		for i := 1; i < len(group); i++ {
			if betterCandidate(group[i], group[winner]) {
				winner = i
			}
		}
		win := group[winner]
		point := c.materialize(win, scope)

		for i, cand := range group {
			if i == winner {
				continue
			}
			// 对比列不是「报告」，输给本期列属于正常取舍，不进 Excluded——
			// Excluded 的语义是「这份报告被排除了」，不是「这一列没用上」。
			if !cand.primary {
				continue
			}
			// 两份报告都把同一年当作本期，且粒度相同：这是重述，不是普通对比列。
			if cand.primary && win.primary &&
				cand.period.Period().Duration() == win.period.Period().Duration() &&
				cand.report.ID() != win.report.ID() {
				point.Restated = true
			}
			excluded = append(excluded, domain.ExcludedReport{
				ReportID:   cand.report.ID().String(),
				ReportName: cand.report.Name(),
				Period:     cand.period.Label(),
				ParsedAt:   cand.report.ParsedAt(),
				Reason:     excludeReason(cand, win),
				Detail:     excludeDetail(cand, win),
			})
		}
		if point.Restated {
			warnings = append(warnings, domain.Warning{
				Code: domain.WarningRestated,
				Message: fmt.Sprintf("%d 年存在重述，采用 %s 上传的版本",
					year, parsedAtOf(win.report).Format("2006-01")),
			})
		}
		points = append(points, point)
	}
	return points, excluded, warnings
}

// betterCandidate 判断 a 是否比 b 更适合代表同一年。
//
// 顺序固定：粒度更完整 > 本期列 > 解析更晚 > 版本更高 > 报告 ID。
// 末尾用 ID 兜底是为了让同输入永远得到同输出——产物要能作为指纹复用。
func betterCandidate(a, b candidate) bool {
	if ra, rb := durationRank(a.period), durationRank(b.period); ra != rb {
		return ra < rb
	}
	if a.primary != b.primary {
		return a.primary
	}
	if pa, pb := parsedAtOf(a.report), parsedAtOf(b.report); !pa.Equal(pb) {
		return pa.After(pb)
	}
	if ra, rb := a.snapshot.Revision(), b.snapshot.Revision(); ra != rb {
		return ra > rb
	}
	return a.report.ID().String() < b.report.ID().String()
}

func durationRank(ref reportdomain.PeriodRef) int {
	switch ref.Period().Duration() {
	case reportdomain.DurationFiscalYear:
		return 0
	case reportdomain.DurationYTD:
		return 1
	case reportdomain.DurationQuarter:
		return 2
	default: // instant
		return 3
	}
}

func excludeReason(loser, winner candidate) string {
	if durationRank(loser.period) > durationRank(winner.period) {
		return domain.ExcludeLowerGranularity
	}
	return domain.ExcludeSuperseded
}

func excludeDetail(loser, winner candidate) string {
	if excludeReason(loser, winner) == domain.ExcludeLowerGranularity {
		return fmt.Sprintf("同年已有%s，本报告为%s",
			durationLabel(winner.period), durationLabel(loser.period))
	}
	return fmt.Sprintf("同期已采用 %s（%s 的%s）",
		winner.period.Label(), winner.report.Name(), durationLabel(winner.period))
}

func durationLabel(ref reportdomain.PeriodRef) string {
	switch ref.Period().Duration() {
	case reportdomain.DurationFiscalYear:
		return "年报"
	case reportdomain.DurationYTD:
		return "累计报告"
	case reportdomain.DurationQuarter:
		return fmt.Sprintf("%d 季报", ref.Period().Quarter())
	default:
		return "时点报表"
	}
}

// materialize 把候选点转成产物点。
//
// 次点的指标必须按目标年份重算：EvaluateSnapshot 只认每张表的第 0 列，
// 直接拿主点的结果会给 2023 这个点贴上 2024 的数字。
func (c *SeriesCollector) materialize(cand candidate, scope reportdomain.StatementScope) domain.Point {
	period := cand.period.Period()
	evaluated := cand.evaluated
	if !cand.primary {
		shifted := shiftSnapshotToYear(cand.snapshot, scope, period.Year())
		evaluated = indicatordomain.EvaluateSnapshot(c.registry, c.catalog, shifted, scope)
	}

	indicators := make(map[string]domain.IndicatorValue, len(evaluated.Indicators))
	for _, res := range evaluated.Indicators {
		indicators[res.Code] = domain.IndicatorValue{
			Value:  res.Value,
			Status: statusOf(res),
			Reason: res.Reason,
		}
	}
	return domain.Point{
		Label:    cand.period.Label(),
		Year:     period.Year(),
		Duration: period.Duration().String(),
		Quarter:  period.Quarter(),
		ReportID: cand.report.ID().String(),
		Revision: cand.snapshot.Revision(),
		ParsedAt: parsedAtOf(cand.report),
		Healthy:  cand.healthy,
		Coverage: domain.Coverage{
			MustTotal:  evaluated.Coverage.MustTotal,
			MustMapped: evaluated.Coverage.MustMapped,
		},
		Indicators: indicators,
		Amounts:    amountsFor(cand.snapshot, scope, period.Year(), period.Duration()),
	}
}

func statusOf(res indicatordomain.Result) string {
	if res.Value == nil {
		return domain.IndicatorMissing
	}
	return domain.IndicatorOK
}

// amountsFor 取某一年换算成元后的科目原值。
//
// 按「年份 + 粒度」匹配每张表的列，而不是按一个期间 ID：利润表是 fy(2024)、
// 资产负债表是 instant(2024-12-31)，同一个年份对应两个不同的 dim_period 行。
func amountsFor(
	snapshot *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
	year int,
	duration reportdomain.Duration,
) map[string]float64 {
	ids := make(map[int64]struct{}, len(snapshot.Statements()))
	for _, stmt := range snapshot.Statements() {
		if stmt.Scope() != scope {
			continue
		}
		if ref, ok := periodForYear(stmt, year, duration); ok {
			ids[ref.ID()] = struct{}{}
		}
	}
	out := make(map[string]float64, 32)
	for _, cell := range snapshot.Effective() {
		if cell.Scope() != scope {
			continue
		}
		fact := cell.Fact()
		if !fact.HasValue() {
			continue
		}
		if _, ok := ids[fact.PeriodID()]; !ok {
			continue
		}
		if code := fact.AccountCode(); code != "" {
			out[code] = *fact.Value()
		}
	}
	return out
}

// hasPeriodData 判断某个期间是否至少有一个有效数值。
//
// 表头声明了「本期/上期」不等于这两列真的有数：缺一列会让指标全空，
// 却仍然生成一个 0 值都没有的点，把「没数据」伪装成「数据全缺」。
func hasPeriodData(
	snapshot *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
	periodID int64,
) bool {
	for _, cell := range snapshot.Effective() {
		if cell.Scope() != scope {
			continue
		}
		fact := cell.Fact()
		if fact.PeriodID() == periodID && fact.HasValue() && fact.AccountCode() != "" {
			return true
		}
	}
	return false
}

// periodForYear 在同一张表里找某一年对应的列，优先同粒度。
func periodForYear(
	stmt *reportdomain.StatementSnapshot,
	year int,
	duration reportdomain.Duration,
) (reportdomain.PeriodRef, bool) {
	var fallback reportdomain.PeriodRef
	for _, ref := range stmt.Periods() {
		period := ref.Period()
		if period.Year() != year {
			continue
		}
		if period.Duration() == duration {
			return ref, true
		}
		if fallback.IsZero() {
			fallback = ref
		}
	}
	return fallback, !fallback.IsZero()
}

// shiftSnapshotToYear 生成一份「把指定年份摆到第 0 列」的快照。
//
// 只保留该年有列的表：某张表没有这一年的数据却留着旧的第 0 列，
// 会被 EvaluateSnapshot 当成本期值混进来。
func shiftSnapshotToYear(
	snapshot *reportdomain.ReportSnapshot,
	scope reportdomain.StatementScope,
	year int,
) *reportdomain.ReportSnapshot {
	statements := make([]*reportdomain.StatementSnapshot, 0, len(snapshot.Statements()))
	for _, stmt := range snapshot.Statements() {
		if stmt.Scope() != scope {
			continue
		}
		current, ordinal, ok := refOfYear(stmt, year)
		if !ok {
			continue
		}
		periods := []reportdomain.PeriodRef{reportdomain.RehydratePeriodRef(0, current.Period())}
		if next, ok := refAtOrdinal(stmt.Periods(), ordinal+1); ok {
			periods = append(periods, reportdomain.RehydratePeriodRef(1, next.Period()))
		}
		statements = append(statements, reportdomain.NewStatementSnapshot(
			stmt.Kind(), stmt.Scope(), stmt.Title(), stmt.Currency(), stmt.Unit(),
			stmt.UnitFactor(), stmt.SourcePeriod(), stmt.ExtraColumns(),
			periods, stmt.Rows(), stmt.Facts(),
		))
	}
	return reportdomain.NewReportSnapshot(
		snapshot.ReportID(), snapshot.RunID(), snapshot.Revision(), snapshot.Method(),
		snapshot.ParsedAt(), statements, snapshot.Effective(), snapshot.Overrides(),
	)
}

func refOfYear(
	stmt *reportdomain.StatementSnapshot,
	year int,
) (reportdomain.PeriodRef, int, bool) {
	for _, ref := range stmt.Periods() {
		if ref.Period().Year() == year {
			return ref, ref.Ordinal(), true
		}
	}
	return reportdomain.PeriodRef{}, 0, false
}

func refAtOrdinal(refs []reportdomain.PeriodRef, ordinal int) (reportdomain.PeriodRef, bool) {
	for _, ref := range refs {
		if ref.Ordinal() == ordinal {
			return ref, true
		}
	}
	return reportdomain.PeriodRef{}, false
}

func failedChecks(checks []indicatordomain.Check) string {
	var codes []string
	for _, check := range checks {
		if check.Status == indicatordomain.CheckFail {
			codes = append(codes, check.Code)
		}
	}
	if len(codes) == 0 {
		return "未知校验项"
	}
	return strings.Join(codes, "、")
}

func scopeLabel(scope reportdomain.StatementScope) string {
	if scope == reportdomain.ScopeParent {
		return "母公司"
	}
	return "合并"
}

func parsedAtOf(rep *reportdomain.Report) time.Time {
	if at := rep.ParsedAt(); at != nil {
		return *at
	}
	return time.Time{}
}

// historyWarnings 在序列成型后补「能不能看趋势」的提示。
func historyWarnings(points []domain.Point) []domain.Warning {
	var out []domain.Warning
	if len(points) < domain.MinTrendPoints {
		out = append(out, domain.Warning{
			Code: domain.WarningInsufficientHistory,
			Message: fmt.Sprintf("只有 %d 个完整期间，不足以给出趋势（至少需要 %d 个）",
				len(points), domain.MinTrendPoints),
		})
	}
	if len(points) == 0 {
		return out
	}
	for _, point := range points {
		if point.Duration == domain.DurationFiscalYear {
			return out
		}
	}
	out = append(out, domain.Warning{
		Code:    domain.WarningInterimOnly,
		Message: "没有年报，趋势按季报/半年报的累计口径给出",
	})
	return out
}

func sortExcluded(items []domain.ExcludedReport) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Period != items[j].Period {
			return items[i].Period < items[j].Period
		}
		return items[i].ReportID < items[j].ReportID
	})
}
