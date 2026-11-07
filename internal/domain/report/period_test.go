package report

import (
	"errors"
	"testing"
	"time"
)

func mustPeriod(t *testing.T, year, quarter int, start, end string, d Duration) Period {
	t.Helper()
	p, err := NewPeriod(year, quarter, mustDate(t, start), mustDate(t, end), d)
	if err != nil {
		t.Fatalf("NewPeriod(%d,%d,%s,%s,%s): %v", year, quarter, start, end, d, err)
	}
	return p
}

func mustDate(t *testing.T, raw string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02", raw)
	if err != nil {
		t.Fatalf("parse date %q: %v", raw, err)
	}
	return v
}

// TestParsePeriodLabel 覆盖真实报表里出现过的期间写法。
func TestParsePeriodLabel(t *testing.T) {
	fy2024 := mustPeriod(t, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	q3 := mustPeriod(t, 2024, 3, "2024-07-01", "2024-09-30", DurationQuarter)
	q1 := mustPeriod(t, 2024, 1, "2024-01-01", "2024-03-31", DurationQuarter)
	ytd6 := mustPeriod(t, 2024, 0, "2024-01-01", "2024-06-30", DurationYTD)
	ytd9 := mustPeriod(t, 2024, 0, "2024-01-01", "2024-09-30", DurationYTD)
	inst1231 := mustPeriod(t, 2024, 0, "2024-12-31", "2024-12-31", DurationInstant)
	q2 := mustPeriod(t, 2024, 2, "2024-04-01", "2024-06-30", DurationQuarter)

	cases := []struct {
		name string
		raw  string
		kind StatementKind
		base Period
		want Period
	}{
		// ---------- 全年 ----------
		{name: "年份裸写", raw: "2024", kind: StatementIncome, want: fy2024},
		{name: "年份加年", raw: "2024年", kind: StatementIncome, want: fy2024},
		{name: "年度", raw: "2024年度", kind: StatementIncome, want: fy2024},
		{name: "年报", raw: "2024年报", kind: StatementCashFlow, want: fy2024},
		{name: "财年", raw: "2024财年", kind: StatementIncome, want: fy2024},
		{name: "FY前缀", raw: "FY2024", kind: StatementIncome, want: fy2024},

		// ---------- 单季度 ----------
		{name: "Q写法", raw: "2024Q3", kind: StatementIncome, want: q3},
		{name: "第N季度", raw: "2024年第3季度", kind: StatementIncome, want: q3},
		{name: "中文季度", raw: "2024年第三季度", kind: StatementIncome, want: q3},
		{name: "N季度", raw: "2024年3季度", kind: StatementIncome, want: q3},
		{name: "全角Q", raw: "２０２４Ｑ３", kind: StatementIncome, want: q3},

		// ---------- 月份区间 ----------
		{name: "1-3月", raw: "2024年1-3月", kind: StatementIncome, want: q1},
		{name: "1月-3月", raw: "2024年1月-3月", kind: StatementIncome, want: q1},
		{name: "1至3月", raw: "2024年1月至3月", kind: StatementIncome, want: q1},
		{name: "1-6月", raw: "2024年1-6月", kind: StatementIncome, want: ytd6},
		{name: "1-9月", raw: "2024年1-9月", kind: StatementCashFlow, want: ytd9},
		{name: "1-12月", raw: "2024年1-12月", kind: StatementIncome, want: fy2024},

		// ---------- 日期 ----------
		{name: "ISO日期-资产负债表", raw: "2024-12-31", kind: StatementBalanceSheet, want: inst1231},
		{name: "斜杠日期", raw: "2024/12/31", kind: StatementBalanceSheet, want: inst1231},
		{name: "中文日期", raw: "2023年12月31日", kind: StatementBalanceSheet, want: mustPeriod(t, 2023, 0, "2023-12-31", "2023-12-31", DurationInstant)},
		{name: "ISO日期-利润表归约全年", raw: "2024-12-31", kind: StatementIncome, want: fy2024},
		{name: "ISO日期-利润表归约Q1", raw: "2024-03-31", kind: StatementIncome, want: q1},
		{name: "ISO日期-利润表归约YTD", raw: "2024-09-30", kind: StatementIncome, want: ytd9},
		{name: "年月-资产负债表", raw: "2024年6月", kind: StatementBalanceSheet, want: mustPeriod(t, 2024, 0, "2024-06-30", "2024-06-30", DurationInstant)},
		{name: "年月-利润表", raw: "2024年12月", kind: StatementIncome, want: fy2024},

		// ---------- 相对写法 ----------
		{name: "本期", raw: "本期", kind: StatementIncome, base: fy2024, want: fy2024},
		{name: "本期末", raw: "本期末", kind: StatementBalanceSheet, base: inst1231, want: inst1231},
		{name: "上年同期-全年", raw: "上年同期", kind: StatementIncome, base: fy2024,
			want: mustPeriod(t, 2023, 0, "2023-01-01", "2023-12-31", DurationFiscalYear)},
		{name: "上年同期-季度", raw: "上年同期", kind: StatementIncome, base: q3,
			want: mustPeriod(t, 2023, 3, "2023-07-01", "2023-09-30", DurationQuarter)},
		{name: "去年同期-时点", raw: "去年同期", kind: StatementBalanceSheet, base: inst1231,
			want: mustPeriod(t, 2023, 0, "2023-12-31", "2023-12-31", DurationInstant)},
		{name: "上期按上年同期解释", raw: "上期数", kind: StatementIncome, base: ytd9,
			want: mustPeriod(t, 2023, 0, "2023-01-01", "2023-09-30", DurationYTD)},
		{name: "期初-时点", raw: "期初", kind: StatementBalanceSheet, base: inst1231,
			want: mustPeriod(t, 2023, 0, "2023-12-31", "2023-12-31", DurationInstant)},
		{name: "年初-全年", raw: "年初", kind: StatementBalanceSheet, base: fy2024,
			want: mustPeriod(t, 2023, 0, "2023-12-31", "2023-12-31", DurationInstant)},
		{name: "期初-二季度", raw: "期初余额", kind: StatementBalanceSheet, base: q2,
			want: mustPeriod(t, 2024, 0, "2024-03-31", "2024-03-31", DurationInstant)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePeriodLabel(tc.raw, tc.kind, tc.base)
			if err != nil {
				t.Fatalf("ParsePeriodLabel(%q): %v", tc.raw, err)
			}
			if got.Duration() != tc.want.Duration() ||
				!got.Start().Equal(tc.want.Start()) ||
				!got.End().Equal(tc.want.End()) {
				t.Fatalf("ParsePeriodLabel(%q) = %s %s..%s, want %s %s..%s",
					tc.raw, got.Duration(), fmtDate(got.Start()), fmtDate(got.End()),
					tc.want.Duration(), fmtDate(tc.want.Start()), fmtDate(tc.want.End()))
			}
			if got.Quarter() != tc.want.Quarter() {
				t.Fatalf("ParsePeriodLabel(%q) quarter = %d, want %d", tc.raw, got.Quarter(), tc.want.Quarter())
			}
		})
	}
}

// TestParsePeriodLabelUnparsable 确认识别不了时返回错误而不是猜一个期间。
func TestParsePeriodLabelUnparsable(t *testing.T) {
	fy2024 := mustPeriod(t, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	cases := []struct {
		raw  string
		kind StatementKind
		base Period
	}{
		{raw: "", kind: StatementIncome},
		{raw: "   ", kind: StatementIncome},
		{raw: "营业收入", kind: StatementIncome},
		{raw: "2024年4-9月", kind: StatementIncome},  // 跨季度且非年初开始
		{raw: "2024年5-7月", kind: StatementIncome},  // 非季度非 ytd
		{raw: "2024-05-15", kind: StatementIncome}, // 利润表不能用月中日期表达
		{raw: "2024年2月", kind: StatementIncome},    // 单月无法用现有期间类型表达
		{raw: "上年同期", kind: StatementIncome},       // 相对写法缺 base
		{raw: "期初", kind: StatementBalanceSheet},   // 同上
		{raw: "24年度", kind: StatementIncome},
	}
	for _, tc := range cases {
		if _, err := ParsePeriodLabel(tc.raw, tc.kind, tc.base); !errors.Is(err, ErrUnparsablePeriod) {
			t.Fatalf("ParsePeriodLabel(%q) err = %v, want ErrUnparsablePeriod", tc.raw, err)
		}
	}
	// 绝对写法不应依赖 base：base 为零值时仍能解析
	if _, err := ParsePeriodLabel("2024年度", StatementIncome, Period{}); err != nil {
		t.Fatalf("absolute label with zero base: %v", err)
	}
	if _, err := ParsePeriodLabel("本期", StatementIncome, fy2024); err != nil {
		t.Fatalf("relative label with base: %v", err)
	}
}

// TestNewPeriodValidation 覆盖构造期的不变量。
func TestNewPeriodValidation(t *testing.T) {
	cases := []struct {
		name    string
		d       Duration
		year    int
		quarter int
		start   string
		end     string
	}{
		{name: "未知类型", d: "month", year: 2024, start: "2024-01-01", end: "2024-01-31"},
		{name: "时点值区间不为零", d: DurationInstant, year: 2024, start: "2024-01-01", end: "2024-12-31"},
		{name: "季度区间不匹配", d: DurationQuarter, year: 2024, quarter: 3, start: "2024-06-01", end: "2024-09-30"},
		{name: "季度号越界", d: DurationQuarter, year: 2024, quarter: 5, start: "2024-10-01", end: "2024-12-31"},
		{name: "全年区间不匹配", d: DurationFiscalYear, year: 2024, start: "2024-01-01", end: "2024-06-30"},
		{name: "ytd 不从年初开始", d: DurationYTD, year: 2024, start: "2024-04-01", end: "2024-06-30"},
		{name: "结束早于开始", d: DurationYTD, year: 2024, start: "2024-10-01", end: "2024-09-30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewPeriod(tc.year, tc.quarter, mustDate(t, tc.start), mustDate(t, tc.end), tc.d); err == nil {
				t.Fatalf("NewPeriod(%s) expected error", tc.name)
			}
		})
	}
}

// TestPeriodLabel 确认标签稳定且人能读。
func TestPeriodLabel(t *testing.T) {
	cases := []struct {
		p    Period
		want string
	}{
		{mustPeriod(t, 2024, 0, "2024-12-31", "2024-12-31", DurationInstant), "2024-12-31"},
		{mustPeriod(t, 2024, 3, "2024-07-01", "2024-09-30", DurationQuarter), "2024Q3"},
		{mustPeriod(t, 2024, 0, "2024-01-01", "2024-09-30", DurationYTD), "2024Q1-9"},
		{mustPeriod(t, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear), "FY2024"},
	}
	for _, tc := range cases {
		if got := tc.p.Label(); got != tc.want {
			t.Fatalf("Label() = %q, want %q", got, tc.want)
		}
	}
}

// TestPeriodRehydrate 确认从库中读回的期间与写入时等价。
func TestPeriodRehydrate(t *testing.T) {
	fy := mustPeriod(t, 2024, 0, "2024-01-01", "2024-12-31", DurationFiscalYear)
	got := RehydratePeriod(7, 2024, 0, fy.Start(), fy.End(), fy.Duration(), "")
	if got.ID() != 7 {
		t.Fatalf("ID = %d, want 7", got.ID())
	}
	if got.Label() != "FY2024" {
		t.Fatalf("Label = %q, want FY2024", got.Label())
	}
	if !got.Start().Equal(fy.Start()) || !got.End().Equal(fy.End()) {
		t.Fatalf("rehydrated span drifted: %s..%s", fmtDate(got.Start()), fmtDate(got.End()))
	}
	// 带时区的时间应按日历日归到 UTC 零点
	withZone := RehydratePeriod(8, 2024, 0,
		time.Date(2024, 1, 1, 8, 0, 0, 0, time.FixedZone("CST", 8*3600)),
		time.Date(2024, 12, 31, 8, 0, 0, 0, time.FixedZone("CST", 8*3600)),
		DurationFiscalYear, "FY2024")
	if fmtDate(withZone.Start()) != "2024-01-01" || fmtDate(withZone.End()) != "2024-12-31" {
		t.Fatalf("timezone not normalized: %s..%s", fmtDate(withZone.Start()), fmtDate(withZone.End()))
	}
}

// TestPeriodZeroValue 确认零值可被安全识别，不会当成有效期间。
func TestPeriodZeroValue(t *testing.T) {
	var p Period
	if p.Valid() {
		t.Fatal("zero period should be invalid")
	}
	if _, err := p.PriorYear(); err == nil {
		t.Fatal("PriorYear on zero period should fail")
	}
	if _, err := p.Opening(); err == nil {
		t.Fatal("Opening on zero period should fail")
	}
}
