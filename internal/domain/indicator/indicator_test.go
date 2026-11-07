package indicator

import (
	"math"
	"testing"
)

type fakeSource struct {
	current map[string]float64
	opening map[string]float64
}

func (f fakeSource) Value(code string, ph Phase) *float64 {
	m := f.current
	if ph == PhaseOpening {
		m = f.opening
	}
	if v, ok := m[code]; ok {
		out := v
		return &out
	}
	return nil
}

func (f fakeSource) Has(code string) bool {
	_, ok := f.current[code]
	return ok
}

func newFake(current, opening map[string]float64) fakeSource {
	if opening == nil {
		opening = map[string]float64{}
	}
	return fakeSource{current: current, opening: opening}
}

func approx(t *testing.T, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("value is nil, want %v", want)
	}
	if math.Abs(*got-want) > 1e-6 {
		t.Fatalf("value = %v, want %v", *got, want)
	}
}

func TestParsePrecedence(t *testing.T) {
	n, err := Parse("1 + 2 * 3 - 4 / 2")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	env := &evalEnv{source: emptySource{}, missing: map[string]struct{}{}}
	approx(t, evalNode(n, env, PhaseCurrent), 5)
}

func TestParseRejectsUnknownFunction(t *testing.T) {
	if _, err := Parse("http_get('x')"); err == nil {
		t.Fatal("expected error for whitelist violation")
	}
}

func TestParseRejectsBadArity(t *testing.T) {
	if _, err := Parse("safe_div(1)"); err == nil {
		t.Fatal("expected arity error")
	}
}

func TestNullPropagation(t *testing.T) {
	src := newFake(map[string]float64{"BS.CA.CASH": 100}, nil)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "BS.CA.CASH + BS.CA.AR",
	}})
	res := reg.EvaluateAll(src)[0]
	if res.Status != StatusUndefined {
		t.Fatalf("status = %s, want undefined", res.Status)
	}
	if res.Reason != ReasonMissingAccount {
		t.Fatalf("reason = %s, want %s", res.Reason, ReasonMissingAccount)
	}
	if len(res.Missing) != 1 || res.Missing[0] != "BS.CA.AR" {
		t.Fatalf("missing = %v", res.Missing)
	}
}

func TestSafeDivZero(t *testing.T) {
	src := newFake(map[string]float64{"A": 1, "B": 0, "IS.REV.OPERATING": 1, "IS.COST.OPERATING": 0}, nil)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "safe_div(IS.REV.OPERATING - IS.COST.OPERATING, IS.COST.OPERATING)",
	}})
	res := reg.EvaluateAll(src)[0]
	if res.Status != StatusUndefined || res.Reason != ReasonDivZero {
		t.Fatalf("res = %+v", res)
	}
}

func TestYoyNegativeBase(t *testing.T) {
	src := newFake(
		map[string]float64{"IS.REV.OPERATING": 120},
		map[string]float64{"IS.REV.OPERATING": -80},
	)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "yoy(IS.REV.OPERATING)", Unit: "%", Scale: 100,
	}})
	res := reg.EvaluateAll(src)[0]
	if res.Status != StatusUndefined || res.Reason != ReasonNegativeBase {
		t.Fatalf("res = %+v", res)
	}
}

func TestYoyPositive(t *testing.T) {
	src := newFake(
		map[string]float64{"IS.REV.OPERATING": 120},
		map[string]float64{"IS.REV.OPERATING": 100},
	)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "yoy(IS.REV.OPERATING)", Unit: "%", Scale: 100, Decimals: 2,
	}})
	res := reg.EvaluateAll(src)[0]
	approx(t, res.Value, 20)
}

func TestAvgFallsBackToEnding(t *testing.T) {
	src := newFake(map[string]float64{"BS.CA.INVENTORY": 100}, nil)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "avg(BS.CA.INVENTORY)", Decimals: 2,
	}})
	res := reg.EvaluateAll(src)[0]
	approx(t, res.Value, 100)
	if res.Basis != "ending" {
		t.Fatalf("basis = %q, want ending", res.Basis)
	}
}

func TestAvgUsesOpening(t *testing.T) {
	src := newFake(
		map[string]float64{"BS.CA.INVENTORY": 120},
		map[string]float64{"BS.CA.INVENTORY": 80},
	)
	reg := mustRegistry(t, []*Definition{{
		Code: "T", Name: "t", Expression: "avg(BS.CA.INVENTORY)", Decimals: 2,
	}})
	res := reg.EvaluateAll(src)[0]
	approx(t, res.Value, 100)
	if res.Basis != "average" {
		t.Fatalf("basis = %q, want average", res.Basis)
	}
}

func TestIndicatorDependency(t *testing.T) {
	src := newFake(
		map[string]float64{
			"BS.CA.AR": 365, "BS.CA.NOTE_RECV": 0,
			"BS.CA.INVENTORY": 365, "BS.CL.AP": 0, "BS.CL.NOTE_PAY": 0,
			"IS.REV.OPERATING": 730, "IS.COST.OPERATING": 365,
		},
		nil,
	)
	reg := mustRegistry(t, []*Definition{
		{Code: "AR_DAYS", Name: "应收天数", Expression: "safe_div(avg(BS.CA.AR + BS.CA.NOTE_RECV), IS.REV.OPERATING) * 365", Decimals: 1},
		{Code: "INV_DAYS", Name: "存货天数", Expression: "safe_div(avg(BS.CA.INVENTORY), IS.COST.OPERATING) * 365", Decimals: 1},
		{Code: "AP_DAYS", Name: "应付天数", Expression: "safe_div(avg(BS.CL.AP + BS.CL.NOTE_PAY), IS.COST.OPERATING) * 365", Decimals: 1},
		{Code: "CCC", Name: "现金周期", Expression: "AR_DAYS + INV_DAYS - AP_DAYS", Decimals: 1},
	})
	results := reg.EvaluateAll(src)
	byCode := map[string]Result{}
	for _, r := range results {
		byCode[r.Code] = r
	}
	approx(t, byCode["AR_DAYS"].Value, 182.5)
	approx(t, byCode["INV_DAYS"].Value, 365)
	approx(t, byCode["AP_DAYS"].Value, 0)
	approx(t, byCode["CCC"].Value, 547.5)
}

func TestDependencyPropagatesMissingAccount(t *testing.T) {
	src := newFake(map[string]float64{"IS.REV.OPERATING": 100, "IS.COST.OPERATING": 60}, nil)
	reg := mustRegistry(t, []*Definition{
		{Code: "GM", Name: "毛利率", Expression: "safe_div(IS.REV.OPERATING - IS.COST.OPERATING, IS.REV.OPERATING)", Scale: 100, Decimals: 2},
		{Code: "GM_YOY", Name: "毛利率变动", Expression: "GM - 0.4", Scale: 100, Decimals: 2},
	})
	byCode := map[string]Result{}
	for _, r := range reg.EvaluateAll(src) {
		byCode[r.Code] = r
	}
	approx(t, byCode["GM"].Value, 40)
	approx(t, byCode["GM_YOY"].Value, 0)
}

func TestMissingFlowsThroughIndicatorReference(t *testing.T) {
	// CCC 依赖 AR_DAYS，而 AR_DAYS 缺少应收账款 → 根因应被带到 CCC 上
	src := newFake(map[string]float64{"IS.REV.OPERATING": 100, "IS.COST.OPERATING": 60, "BS.CA.INVENTORY": 10, "BS.CL.AP": 5}, nil)
	reg := mustRegistry(t, []*Definition{
		{Code: "AR_DAYS", Name: "应收天数", Expression: "safe_div(avg(BS.CA.AR), IS.REV.OPERATING) * 365"},
		{Code: "CCC", Name: "现金周期", Expression: "AR_DAYS + 1"},
	})
	byCode := map[string]Result{}
	for _, r := range reg.EvaluateAll(src) {
		byCode[r.Code] = r
	}
	if byCode["CCC"].Status != StatusUndefined {
		t.Fatalf("CCC status = %s", byCode["CCC"].Status)
	}
	if len(byCode["CCC"].Missing) == 0 || byCode["CCC"].Missing[0] != "BS.CA.AR" {
		t.Fatalf("CCC missing = %v, want BS.CA.AR", byCode["CCC"].Missing)
	}
}

func TestCycleDetection(t *testing.T) {
	_, err := NewRegistry([]*Definition{
		{Code: "A", Name: "a", Expression: "B + 1"},
		{Code: "B", Name: "b", Expression: "A + 1"},
	})
	if err == nil {
		t.Fatal("expected cycle error")
	}
}

func TestUnknownIndicatorReference(t *testing.T) {
	_, err := NewRegistry([]*Definition{{Code: "A", Name: "a", Expression: "NOPE + 1"}})
	if err == nil {
		t.Fatal("expected unknown reference error")
	}
}

func TestCagrReportsInsufficientHistory(t *testing.T) {
	src := newFake(map[string]float64{"IS.REV.OPERATING": 100}, map[string]float64{"IS.REV.OPERATING": 80})
	reg := mustRegistry(t, []*Definition{{Code: "T", Name: "t", Expression: "cagr(IS.REV.OPERATING, 3)"}})
	res := reg.EvaluateAll(src)[0]
	if res.Status != StatusUndefined || res.Reason != ReasonInsufficientHistory {
		t.Fatalf("res = %+v", res)
	}
}

func TestBuiltinsLoad(t *testing.T) {
	reg, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins(): %v", err)
	}
	if got := len(reg.Visible()); got != 30 {
		t.Errorf("visible indicators = %d, want 30", got)
	}
	if got := len(reg.All()); got != 34 {
		t.Errorf("all indicators = %d, want 34 (30 + 4 helper)", got)
	}
}

func TestBuiltinsEvaluateWithEmptySource(t *testing.T) {
	reg, err := Builtins()
	if err != nil {
		t.Fatalf("Builtins(): %v", err)
	}
	for _, res := range reg.EvaluateAll(emptySource{}) {
		if res.Status != StatusUndefined {
			t.Errorf("%s: status = %s, want undefined on empty source", res.Code, res.Status)
		}
		if res.Reason == "" {
			t.Errorf("%s: undefined without reason", res.Code)
		}
	}
}

func mustRegistry(t *testing.T, defs []*Definition) *Registry {
	t.Helper()
	reg, err := NewRegistry(defs)
	if err != nil {
		t.Fatalf("NewRegistry(): %v", err)
	}
	return reg
}
