package report

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Duration 是期间的长度类型。
//
// 它决定「这个数字代表哪一段时间」，也是期间维度独立成表的理由：
// 季报里同一张利润表会同时出现「本季度」与「年初至今」两列，
// 只有「本期/上期」两个槽位时必然把两者混为一谈。
type Duration string

const (
	// DurationInstant 时点值（资产负债表）。start 与 end 相同。
	DurationInstant Duration = "instant"
	// DurationQuarter 单季度（恰好一个自然季度）。
	DurationQuarter Duration = "q"
	// DurationYTD 年初至期末累计，如 1-6 月、1-9 月。
	DurationYTD Duration = "ytd"
	// DurationFiscalYear 全年。
	DurationFiscalYear Duration = "fy"
)

// Valid 判断期间类型是否已知。
func (d Duration) Valid() bool {
	switch d {
	case DurationInstant, DurationQuarter, DurationYTD, DurationFiscalYear:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (d Duration) String() string { return string(d) }

// IsPoint 判断是否为时点值（资产负债表口径）。
func (d Duration) IsPoint() bool { return d == DurationInstant }

// ErrUnparsablePeriod 表示期间写法无法识别。
//
// 解析层应当把无法识别的列整列留档到 extra_columns，而不是猜一个期间：
// 猜错期间不会报错，只会让之后所有的同比、环比静默错位。
var ErrUnparsablePeriod = errors.New("report: period label is not recognized")

// Period 是期间维度的值对象（对应 dim_period 一行）。
//
// start/end 是日历日期，统一用 UTC 零点表示，避免时区把 12-31 变成 12-30。
// 时点值（instant）满足 start == end：用同一个日期而不是空值，
// 唯一约束 (start, end, duration) 才能生效（NULL 在 PostgreSQL 里互不相等）。
type Period struct {
	id       int64
	year     int
	quarter  int
	start    time.Time
	end      time.Time
	duration Duration
	label    string
}

// NewPeriod 创建期间并校验其内部一致性。
//
// quarter 仅在 Duration 为 q 时有意义，其余情况按 0 处理（落库为 NULL）。
func NewPeriod(year, quarter int, start, end time.Time, d Duration) (Period, error) {
	if !d.Valid() {
		return Period{}, fmt.Errorf("report: invalid period duration %q", d)
	}
	if year <= 0 {
		return Period{}, errors.New("report: period fiscal year is required")
	}
	start, end = dateOnly(start), dateOnly(end)
	if start.IsZero() || end.IsZero() {
		return Period{}, errors.New("report: period start and end are required")
	}
	if end.Before(start) {
		return Period{}, fmt.Errorf("report: period end %s is before start %s", fmtDate(end), fmtDate(start))
	}
	switch d {
	case DurationInstant:
		if !start.Equal(end) {
			return Period{}, fmt.Errorf("report: instant period must have start == end, got %s..%s", fmtDate(start), fmtDate(end))
		}
		quarter = 0
	case DurationQuarter:
		if quarter < 1 || quarter > 4 {
			return Period{}, fmt.Errorf("report: invalid fiscal quarter %d", quarter)
		}
		qStart, qEnd := quarterSpan(year, quarter)
		if !start.Equal(qStart) || !end.Equal(qEnd) {
			return Period{}, fmt.Errorf("report: %dQ%d span mismatch, got %s..%s", year, quarter, fmtDate(start), fmtDate(end))
		}
	case DurationFiscalYear:
		if !start.Equal(date(year, 1, 1)) || !end.Equal(date(year, 12, 31)) {
			return Period{}, fmt.Errorf("report: fiscal year %d span mismatch, got %s..%s", year, fmtDate(start), fmtDate(end))
		}
		quarter = 0
	default: // DurationYTD
		if !start.Equal(date(year, 1, 1)) {
			return Period{}, fmt.Errorf("report: ytd period must start at %d-01-01, got %s", year, fmtDate(start))
		}
		quarter = 0
	}
	return Period{
		year:     year,
		quarter:  quarter,
		start:    start,
		end:      end,
		duration: d,
		label:    periodLabel(year, quarter, end, d),
	}, nil
}

// RehydratePeriod 从持久化状态重建期间（含数据库主键）。
func RehydratePeriod(id int64, year, quarter int, start, end time.Time, d Duration, label string) Period {
	start, end = dateOnly(start), dateOnly(end)
	if label == "" {
		label = periodLabel(year, quarter, end, d)
	}
	return Period{id: id, year: year, quarter: quarter, start: start, end: end, duration: d, label: label}
}

// ID 返回数据库主键，0 表示尚未落库。
func (p Period) ID() int64 { return p.id }

// WithID 返回带主键的副本（由仓储在 Ensure 之后回填）。
func (p Period) WithID(id int64) Period {
	p.id = id
	return p
}

// Year 返回会计年度。
func (p Period) Year() int { return p.year }

// Quarter 返回会计季度，仅单季度期间为非 0。
func (p Period) Quarter() int { return p.quarter }

// Start 返回期间起点（含）。
func (p Period) Start() time.Time { return p.start }

// End 返回期间终点（含）。
func (p Period) End() time.Time { return p.end }

// Duration 返回期间类型。
func (p Period) Duration() Duration { return p.duration }

// Label 返回规范标签，如 2024-12-31 / 2024Q3 / 2024Q1-6 / FY2024。
func (p Period) Label() string { return p.label }

// Valid 判断是否为零值（零值表示「未解析出期间」）。
func (p Period) Valid() bool { return p.duration.Valid() && !p.start.IsZero() }

// IsPoint 判断是否为时点值。
func (p Period) IsPoint() bool { return p.duration.IsPoint() }

// PriorYear 返回上一年度的同一期间（「上年同期」）。
func (p Period) PriorYear() (Period, error) {
	if !p.Valid() {
		return Period{}, errors.New("report: period is zero")
	}
	return NewPeriod(p.year-1, p.quarter,
		p.start.AddDate(-1, 0, 0), p.end.AddDate(-1, 0, 0), p.duration)
}

// Opening 返回本期期初的时点值（「期初」/「年初」）。
//
// 时点值取上年末；流量值取本期起始日的前一天（如 Q2 的期初是 03-31）。
func (p Period) Opening() (Period, error) {
	if !p.Valid() {
		return Period{}, errors.New("report: period is zero")
	}
	var at time.Time
	if p.duration.IsPoint() {
		at = date(p.end.Year()-1, 12, 31)
	} else {
		at = p.start.AddDate(0, 0, -1)
	}
	return NewPeriod(at.Year(), 0, at, at, DurationInstant)
}

// periodLabel 生成规范标签。标签只用于展示与排查，唯一性由 (start, end, duration) 保证。
func periodLabel(year, quarter int, end time.Time, d Duration) string {
	switch d {
	case DurationInstant:
		return fmtDate(end)
	case DurationQuarter:
		return fmt.Sprintf("%dQ%d", year, quarter)
	case DurationYTD:
		return fmt.Sprintf("%dQ1-%d", year, int(end.Month()))
	default:
		return fmt.Sprintf("FY%d", year)
	}
}

// quarterSpan 返回某会计年度的某个自然季度区间。
func quarterSpan(year, quarter int) (time.Time, time.Time) {
	startMonth := 3*quarter - 2
	return date(year, startMonth, 1), monthEnd(year, startMonth+2)
}

// ParsePeriodLabel 解析报表列头里的期间写法。
//
// kind 决定「只有日期时归约成什么期间」：资产负债表是时点值，
// 利润表/现金流量表的列头写 2024-09-30 时含义是 1-9 月累计。
//
// base 只在相对写法（本期/上年同期/期初）时使用；绝对写法会忽略它。
// 无法识别时返回 ErrUnparsablePeriod，调用方应把该列整列留档而不是猜。
func ParsePeriodLabel(raw string, kind StatementKind, base Period) (Period, error) {
	norm := normalizePeriodLabel(raw)
	if norm == "" {
		return Period{}, fmt.Errorf("%w: empty label", ErrUnparsablePeriod)
	}
	if rel, ok := relativePeriodLabel[norm]; ok {
		if !base.Valid() {
			return Period{}, fmt.Errorf("%w: relative label %q needs a base period", ErrUnparsablePeriod, raw)
		}
		return rel.resolve(base)
	}
	if m := reISOYear.FindStringSubmatch(norm); m != nil {
		return fiscalYearPeriod(atoi(m[1]))
	}
	if m := reQuarterEn.FindStringSubmatch(norm); m != nil {
		return quarterPeriod(atoi(m[1]), atoi(m[2]))
	}
	if m := reZhDate.FindStringSubmatch(norm); m != nil {
		return periodFromDate(kind, atoi(m[1]), atoi(m[2]), atoi(m[3]))
	}
	if m := reZhMonthRange.FindStringSubmatch(norm); m != nil {
		return monthRangePeriod(atoi(m[1]), atoi(m[2]), atoi(m[3]))
	}
	if m := reZhYearMonth.FindStringSubmatch(norm); m != nil {
		return periodFromDate(kind, atoi(m[1]), atoi(m[2]), 0)
	}
	if m := reZhQuarter.FindStringSubmatch(norm); m != nil {
		return quarterPeriod(atoi(m[1]), atoi(m[2]))
	}
	if m := reZhYear.FindStringSubmatch(norm); m != nil {
		return fiscalYearPeriod(atoi(m[1]))
	}
	if m := reISODate.FindStringSubmatch(norm); m != nil {
		return periodFromDate(kind, atoi(m[1]), atoi(m[2]), atoi(m[3]))
	}
	return Period{}, fmt.Errorf("%w: %q", ErrUnparsablePeriod, raw)
}

// 期间写法的正则。解析前已做归一化：全角转半角、各种破折号统一成 '-'、
// 去掉空白、中文数字季度转成阿拉伯数字。
var (
	reISOYear      = regexp.MustCompile("^FY(\\d{4})$")
	reISODate      = regexp.MustCompile("^(\\d{4})-(\\d{1,2})-(\\d{1,2})$")
	reQuarterEn    = regexp.MustCompile("^(\\d{4})Q([1-4])$")
	reZhDate       = regexp.MustCompile("^(\\d{4})年(\\d{1,2})月(\\d{1,2})日?$")
	reZhMonthRange = regexp.MustCompile("^(\\d{4})年(\\d{1,2})月?-(\\d{1,2})月?$")
	reZhYearMonth  = regexp.MustCompile("^(\\d{4})年(\\d{1,2})月$")
	reZhQuarter    = regexp.MustCompile("^(\\d{4})年?(?:第)?([1-4])季度?$")
	reZhYear       = regexp.MustCompile("^(\\d{4})(?:年(?:度|报)?|财年)?$")
)

// relativeKind 是相对期间写法。
type relativeKind int

const (
	relSelf      relativeKind = iota // 本期
	relPriorYear                     // 上年同期
	relOpening                       // 期初
)

func (k relativeKind) resolve(base Period) (Period, error) {
	switch k {
	case relPriorYear:
		return base.PriorYear()
	case relOpening:
		return base.Opening()
	default:
		return base, nil
	}
}

// relativePeriodLabel 收拢财报列头里常见的相对写法。
//
// 「上期」按上年同期解释：A 股年报的对比列几乎总是上年同一期间，
// 而非「上一个季度」。真正的环比语义不会出现在报表列头里。
var relativePeriodLabel = map[string]relativeKind{
	"本期": relSelf, "本期末": relSelf, "本期数": relSelf,
	"本期金额": relSelf, "期末": relSelf, "期末数": relSelf, "年末": relSelf,

	"上期": relPriorYear, "上期数": relPriorYear, "上期金额": relPriorYear,
	"上年同期": relPriorYear, "上年同期末": relPriorYear, "上年同期数": relPriorYear,
	"去年同期": relPriorYear, "上年": relPriorYear, "上年度": relPriorYear,
	"上年末": relPriorYear, "上年年末": relPriorYear,

	"期初": relOpening, "期初数": relOpening, "期初余额": relOpening,
	"年初": relOpening, "年初数": relOpening, "年初余额": relOpening, "本年初": relOpening,
}

// periodFromDate 把日期归约成期间。
//
// 资产负债表：日期就是时点。利润表/现金流量表：日期是「截至该日」，
// 按季度末日归约（12-31 → 全年，03-31 → 一季度，06-30 / 09-30 → 年初至今）。
// 非季末日期无法用现有期间类型表达，直接返回错误。
func periodFromDate(kind StatementKind, year, month, day int) (Period, error) {
	if month < 1 || month > 12 {
		return Period{}, fmt.Errorf("%w: month %d", ErrUnparsablePeriod, month)
	}
	if day <= 0 {
		day = monthEnd(year, month).Day()
	}
	at := date(year, month, day)
	if at.Day() != day || int(at.Month()) != month {
		return Period{}, fmt.Errorf("%w: invalid date %d-%d-%d", ErrUnparsablePeriod, year, month, day)
	}
	if kind == StatementBalanceSheet {
		return NewPeriod(year, 0, at, at, DurationInstant)
	}
	if !at.Equal(monthEnd(year, month)) {
		return Period{}, fmt.Errorf("%w: %s is not a period end for %s", ErrUnparsablePeriod, fmtDate(at), kind)
	}
	switch month {
	case 12:
		return fiscalYearPeriod(year)
	case 3:
		return quarterPeriod(year, 1)
	case 6, 9:
		return NewPeriod(year, 0, date(year, 1, 1), at, DurationYTD)
	default:
		return Period{}, fmt.Errorf("%w: %s cannot be expressed as a %s period", ErrUnparsablePeriod, fmtDate(at), kind)
	}
}

// monthRangePeriod 处理「2024年1-3月」这类区间写法。
func monthRangePeriod(year, startMonth, endMonth int) (Period, error) {
	if startMonth < 1 || endMonth > 12 || startMonth > endMonth {
		return Period{}, fmt.Errorf("%w: invalid month range %d-%d", ErrUnparsablePeriod, startMonth, endMonth)
	}
	start := date(year, startMonth, 1)
	end := monthEnd(year, endMonth)
	switch {
	case startMonth == 1 && endMonth == 12:
		return fiscalYearPeriod(year)
	case (startMonth-1)%3 == 0 && endMonth == startMonth+2:
		return NewPeriod(year, (startMonth+2)/3, start, end, DurationQuarter)
	case startMonth == 1:
		return NewPeriod(year, 0, start, end, DurationYTD)
	default:
		return Period{}, fmt.Errorf("%w: month range %d-%d is neither a quarter nor ytd", ErrUnparsablePeriod, startMonth, endMonth)
	}
}

func fiscalYearPeriod(year int) (Period, error) {
	return NewPeriod(year, 0, date(year, 1, 1), date(year, 12, 31), DurationFiscalYear)
}

func quarterPeriod(year, quarter int) (Period, error) {
	if quarter < 1 || quarter > 4 {
		return Period{}, fmt.Errorf("%w: quarter %d", ErrUnparsablePeriod, quarter)
	}
	start, end := quarterSpan(year, quarter)
	return NewPeriod(year, quarter, start, end, DurationQuarter)
}

// normalizePeriodLabel 把各种写法归一化到可被正则识别的形式：
// 全角转半角、破折号统一成 '-'、去掉空白与「的」、中文数字季度转阿拉伯数字。
func normalizePeriodLabel(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune(r - '０' + '0')
		case r == '－' || r == '—' || r == '–' || r == '~' || r == '～' || r == 'ー' || r == '至':
			b.WriteRune('-')
		case r == '／' || r == '/':
			b.WriteRune('-')
		case r == 'Ｑ' || r == 'ｑ':
			b.WriteRune('Q')
		case r == 'q':
			b.WriteRune('Q')
		case r == '一':
			b.WriteRune('1')
		case r == '二':
			b.WriteRune('2')
		case r == '三':
			b.WriteRune('3')
		case r == '四':
			b.WriteRune('4')
		case r == ' ' || r == '\u00a0' || r == '\u3000' || r == '的':
			// 丢弃
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// date 返回 UTC 零点日期。
func date(year, month, day int) time.Time {
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
}

// monthEnd 返回某年某月的最后一天。
func monthEnd(year, month int) time.Time {
	return time.Date(year, time.Month(month)+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
}

// dateOnly 去掉时间部分，把带时区的时间归到 UTC 日历日。
func dateOnly(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	y, m, d := t.Date()
	return date(y, int(m), d)
}

func fmtDate(t time.Time) string { return t.Format("2006-01-02") }
