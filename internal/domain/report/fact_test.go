package report

import (
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

// TestNewFactValidation 覆盖事实构建时的不变量。
//
// 这些错误当场报出来，比落库之后由指标层给出一个错数便宜得多。
func TestNewFactValidation(t *testing.T) {
	conf := 0.9
	bad := 1.5
	cases := []struct {
		name    string
		code    string
		period  int64
		order   int
		value   *float64
		reason  NullReason
		conf    *float64
		wantErr string
	}{
		{name: "科目为空", code: "  ", period: 1, wantErr: "account code"},
		{name: "期间未落库", code: "BS.CA.CASH", period: 0, wantErr: "period id"},
		{name: "序号为负", code: "BS.CA.CASH", period: 1, order: -1, wantErr: "sort order"},
		{name: "未知空值原因", code: "BS.CA.CASH", period: 1, reason: "whatever", wantErr: "null reason"},
		{name: "有值又标空值", code: "BS.CA.CASH", period: 1, value: f64(1), reason: NullDash, wantErr: "has a value"},
		{name: "置信度越界", code: "BS.CA.CASH", period: 1, value: f64(1), conf: &bad, wantErr: "confidence"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewFact(tc.code, tc.period, tc.order, tc.value, nil, "", tc.reason, tc.conf)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
	if _, err := NewFact("BS.CA.CASH", 1, 0, f64(1), f64(10000), "1,000.00", "", &conf); err != nil {
		t.Fatalf("valid fact rejected: %v", err)
	}
}

// TestFactNullTrinary 证明空值三态可区分。
//
// 「报表印了 -」「这一格空白」「读到了内容但解析失败」是三种不同的信号：
// 前两种是报表作者的表达，第三种是抽取缺陷。压成一个 nil 之后，
// 抽取质量无从度量，人工校对也不知道该补哪一格。
func TestFactNullTrinary(t *testing.T) {
	dash, err := NewFact("BS.CA.AR", 7, 0, nil, nil, "-", NullDash, nil)
	if err != nil {
		t.Fatalf("dash fact: %v", err)
	}
	blank, err := NewFact("BS.CA.AR", 7, 1, nil, nil, "", NullBlank, nil)
	if err != nil {
		t.Fatalf("blank fact: %v", err)
	}
	broken, err := NewFact("BS.CA.AR", 7, 2, nil, nil, "1,2O0.00", NullParseError, nil)
	if err != nil {
		t.Fatalf("parse_error fact: %v", err)
	}
	zero, err := NewFact("BS.CA.AR", 7, 3, f64(0), f64(0), "0.00", "", nil)
	if err != nil {
		t.Fatalf("zero fact: %v", err)
	}

	for _, f := range []Fact{dash, blank, broken, zero} {
		if f.HasValue() && f.NullReason() != "" {
			t.Fatalf("%s/%d has both a value and a null reason", f.AccountCode(), f.SortOrder())
		}
	}
	if dash.NullReason() != NullDash || blank.NullReason() != NullBlank || broken.NullReason() != NullParseError {
		t.Fatalf("null reasons collapsed: %q %q %q", dash.NullReason(), blank.NullReason(), broken.NullReason())
	}
	if zero.NullReason() != "" {
		t.Fatalf("a real 0 must not carry a null reason, got %q", zero.NullReason())
	}
	if !zero.HasValue() || *zero.Value() != 0 {
		t.Fatal("a printed 0 is a value, not a missing one")
	}
	if dash.RawText() != "-" || blank.RawText() != "" {
		t.Fatalf("raw text lost: %q %q", dash.RawText(), blank.RawText())
	}
}

// TestFactRehydrateKeepsOrigin 证明来源与置信度在持久化往返后不丢。
func TestFactRehydrateKeepsOrigin(t *testing.T) {
	f := RehydrateFact("BS.CA.CASH", 3, 12, f64(1000), f64(0.1), "1,000.00", "", OriginManual, f64(0.8))
	if f.Origin() != OriginManual {
		t.Fatalf("expected manual origin, got %q", f.Origin())
	}
	if f.Confidence() == nil || *f.Confidence() != 0.8 {
		t.Fatalf("confidence lost: %v", f.Confidence())
	}
	if f.Origin().Valid() == false {
		t.Fatal("manual origin must be valid")
	}
	if got := RehydrateFact("BS.CA.CASH", 3, 0, nil, nil, "", NullBlank, "", nil); got.Origin() != OriginExtract {
		t.Fatalf("empty origin must default to extract, got %q", got.Origin())
	}
}

// TestNewFactOverrideKey 证明人工校对不挂在 run 上（重解析不丢）。
func TestNewFactOverrideKey(t *testing.T) {
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	o, err := NewFactOverride(NewReportId("r1"), ScopeConsolidated, "BS.CA.AR", 42, f64(12), "12.00", "u1", true, at)
	if err != nil {
		t.Fatalf("override: %v", err)
	}
	if o.Key() != "BS.CA.AR|42" {
		t.Fatalf("unexpected key %q", o.Key())
	}
	if !o.Confirmed() || o.ModifiedBy() != "u1" || !o.ModifiedAt().Equal(at) {
		t.Fatal("override audit fields lost")
	}
	// 人工确认「这里确实没有数」是合法操作：用来压掉抽取误读出来的值。
	if _, err := NewFactOverride(NewReportId("r1"), ScopeConsolidated, "BS.CA.AR", 42, nil, "", "u1", true, at); err != nil {
		t.Fatalf("nil-value override rejected: %v", err)
	}

	bad := []struct {
		name string
		rep  ReportId
		sc   StatementScope
		code string
		pid  int64
	}{
		{"缺报告", "", ScopeConsolidated, "BS.CA.AR", 1},
		{"口径非法", "r1", "group", "BS.CA.AR", 1},
		{"缺科目", "r1", ScopeConsolidated, " ", 1},
		{"期间未落库", "r1", ScopeConsolidated, "BS.CA.AR", 0},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewFactOverride(tc.rep, tc.sc, tc.code, tc.pid, nil, "", "u1", true, at); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
