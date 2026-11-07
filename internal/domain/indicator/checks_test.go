package indicator

import "testing"

func fullSource() fakeSource {
	return newFake(
		map[string]float64{
			"BS.ASSET.TOTAL":         1000,
			"BS.LIAB_EQ.TOTAL":       1000,
			"BS.CA.TOTAL":            300,
			"BS.NCA.TOTAL":           700,
			"BS.CA.CASH":             100,
			"BS.CA.AR":               100,
			"BS.CA.INVENTORY":        100,
			"IS.PROFIT.NET":          200,
			"IS.PROFIT.NET_PARENT":   180,
			"IS.PROFIT.NET_MINORITY": 20,
			"CF.SUP.NET_INCREASE":    10,
			"CF.SUP.NET_PROFIT":      200,
		},
		map[string]float64{
			"BS.CA.CASH": 90,
		},
	)
}

func checkByCode(checks []Check, code string) Check {
	for _, c := range checks {
		if c.Code == code {
			return c
		}
	}
	return Check{}
}

func TestChecksAllPass(t *testing.T) {
	checks := RunChecks(fullSource(), 1)
	for _, c := range checks {
		if c.Status != CheckPass {
			t.Errorf("%s = %s (%s)", c.Code, c.Status, c.Detail)
		}
	}
	if !Healthy(checks) {
		t.Error("Healthy() = false, but no check failed")
	}
	if got := checkByCode(checks, "C6"); got.Status != CheckPass {
		t.Errorf("C6 = %s (%s)", got.Status, got.Detail)
	}
}

func TestCheckC5ProfitVsCashFlow(t *testing.T) {
	src := fullSource() // CF.SUP.NET_PROFIT = 200 = IS.PROFIT.NET
	if got := checkByCode(RunChecks(src, 1), "C5"); got.Status != CheckPass {
		t.Fatalf("C5 = %s (%s)", got.Status, got.Detail)
	}
	src.current["CF.SUP.NET_PROFIT"] = 190
	if got := checkByCode(RunChecks(src, 1), "C5"); got.Status != CheckFail {
		t.Fatalf("C5 = %s, want fail", got.Status)
	}
	delete(src.current, "CF.SUP.NET_PROFIT")
	if got := checkByCode(RunChecks(src, 1), "C5"); got.Status != CheckSkipped {
		t.Fatalf("C5 = %s, want skipped when CF.SUP.NET_PROFIT missing", got.Status)
	}
}

func TestCheckC1FailsOnImbalance(t *testing.T) {
	src := fullSource()
	src.current["BS.LIAB_EQ.TOTAL"] = 990 // 资产 1000 ≠ 负债+权益 990
	got := checkByCode(RunChecks(src, 1), "C1")
	if got.Status != CheckFail {
		t.Fatalf("C1 = %s, want fail", got.Status)
	}
	if got.Diff == nil || *got.Diff < 9 {
		t.Fatalf("diff = %v", got.Diff)
	}
}

func TestCheckToleranceAbsorbsRounding(t *testing.T) {
	src := fullSource()
	src.current["BS.ASSET.TOTAL"] = 1000.5 // 0.5 元差异，在 1 元容差内
	got := checkByCode(RunChecks(src, 1), "C1")
	if got.Status != CheckPass {
		t.Fatalf("C1 = %s, want pass within tolerance", got.Status)
	}
}

func TestCheckC3SkippedWhenMinorityMissing(t *testing.T) {
	src := fullSource()
	delete(src.current, "IS.PROFIT.NET_MINORITY")
	got := checkByCode(RunChecks(src, 1), "C3")
	if got.Status != CheckSkipped {
		t.Fatalf("C3 = %s, want skipped", got.Status)
	}
	if got.Detail == "" {
		t.Error("skipped check must explain why")
	}
}

func TestCheckC4CashReconciliation(t *testing.T) {
	src := fullSource()
	// 期初 90 + 净增加 10 = 期末 100，一致
	if got := checkByCode(RunChecks(src, 1), "C4"); got.Status != CheckPass {
		t.Fatalf("C4 = %s (%s)", got.Status, got.Detail)
	}
	src.current["BS.CA.CASH"] = 200 // 期末被改动，勾稽断裂
	if got := checkByCode(RunChecks(src, 1), "C4"); got.Status != CheckFail {
		t.Fatalf("C4 = %s, want fail", got.Status)
	}
}

func TestCheckC6DetectsDetailOverflow(t *testing.T) {
	src := fullSource()
	src.current["BS.CA.AR"] = 500 // 明细合计 700 > 合计 300
	got := checkByCode(RunChecks(src, 1), "C6")
	if got.Status != CheckFail {
		t.Fatalf("C6 = %s, want fail", got.Status)
	}
}

func TestCheckC6SkipsWhenTooFewDetails(t *testing.T) {
	src := newFake(map[string]float64{"BS.CA.TOTAL": 300, "BS.CA.CASH": 100}, nil)
	got := checkByCode(RunChecks(src, 1), "C6")
	if got.Status != CheckSkipped {
		t.Fatalf("C6 = %s, want skipped", got.Status)
	}
}

// 容差按披露单位推导：同一份报表，万元口径能容忍的差额是元口径的 1 万倍。
func TestToleranceFollowsDisclosureUnit(t *testing.T) {
	src := fullSource()
	src.current["BS.ASSET.TOTAL"] = 1000 + 1 // 元口径下差 1 元
	if got := checkByCode(RunChecks(src, 1), "C1"); got.Status != CheckPass {
		t.Fatalf("元口径 1 元差额应通过，实际 %s", got.Status)
	}

	// 万元口径：一份 363 亿的报表，差 1 万元属于舍入，差 100 万元才是真错
	big := newFake(map[string]float64{
		"BS.ASSET.TOTAL":   36_370_000_000,
		"BS.LIAB_EQ.TOTAL": 36_370_000_000 - 10_000,
	}, nil)
	got := checkByCode(RunChecks(big, 1e4), "C1")
	if got.Status != CheckPass {
		t.Fatalf("万元口径 1 万元差额应通过，实际 %s（容差 %v）", got.Status, *got.Tolerance)
	}

	big.current["BS.LIAB_EQ.TOTAL"] = 36_370_000_000 - 1_000_000
	got = checkByCode(RunChecks(big, 1e4), "C1")
	if got.Status != CheckFail {
		t.Fatalf("万元口径 100 万元差额应判失败（旧的 0.01%% 相对容差会放过它），实际 %s", got.Status)
	}
}

func TestToleranceReportsItsBasis(t *testing.T) {
	src := fullSource()
	got := checkByCode(RunChecks(src, 1e4), "C1")
	if got.Tolerance == nil || *got.Tolerance != 2e4 {
		t.Fatalf("C1 tolerance = %v, want 20000", got.Tolerance)
	}
	if got.Detail == "" {
		t.Error("通过的校验也应说明容差依据")
	}
}
