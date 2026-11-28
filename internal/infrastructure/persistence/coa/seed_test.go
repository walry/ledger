package coa

import (
	"encoding/json"
	"strings"
	"testing"
)

// 科目数量的硬约束：与 docs/spec-标准科目表与指标定义.md 保持一致，
// 任何增删都应同步修改本文档，否则这里会失败。
const (
	wantTotal     = 94
	wantBalance   = 49
	wantIncome    = 25
	wantCashFlow  = 20
	wantMandatory = 12
)

func TestLoadSeedCounts(t *testing.T) {
	accounts, aliases, err := LoadSeed()
	if err != nil {
		t.Fatalf("LoadSeed() error: %v", err)
	}
	if len(accounts) != wantTotal {
		t.Errorf("accounts = %d, want %d", len(accounts), wantTotal)
	}

	byStatement := map[string]int{}
	byRequired := map[string]int{}
	for _, a := range accounts {
		byStatement[a.Statement]++
		byRequired[a.Required]++
	}
	if got := byStatement["balance_sheet"]; got != wantBalance {
		t.Errorf("balance_sheet = %d, want %d", got, wantBalance)
	}
	if got := byStatement["income_statement"]; got != wantIncome {
		t.Errorf("income_statement = %d, want %d", got, wantIncome)
	}
	if got := byStatement["cash_flow_statement"]; got != wantCashFlow {
		t.Errorf("cash_flow_statement = %d, want %d", got, wantCashFlow)
	}
	if got := byRequired[RequiredMust]; got != wantMandatory {
		t.Errorf("must-level accounts = %d, want %d", got, wantMandatory)
	}
	if len(aliases) == 0 {
		t.Error("aliases is empty, mapping would rely on exact names only")
	}
}

func TestLoadSeedInvariants(t *testing.T) {
	accounts, _, err := LoadSeed()
	if err != nil {
		t.Fatalf("LoadSeed() error: %v", err)
	}
	for _, a := range accounts {
		if a.Name == "" || a.Statement == "" || a.Category == "" {
			t.Errorf("%s: incomplete row %+v", a.Code, a)
		}
		if !strings.HasPrefix(a.Code, "BS.") && !strings.HasPrefix(a.Code, "IS.") && !strings.HasPrefix(a.Code, "CF.") {
			t.Errorf("%s: unexpected code prefix", a.Code)
		}
		if a.IsTotal && a.Aggregatable {
			t.Errorf("%s: total row must not be aggregatable", a.Code)
		}
		if a.Statement == "balance_sheet" && a.PeriodType != "point" {
			t.Errorf("%s: balance sheet account must be point-in-time", a.Code)
		}
		if a.Statement != "balance_sheet" && a.PeriodType != "duration" {
			t.Errorf("%s: income/cash-flow account must be duration", a.Code)
		}
		var industries []string
		if err := json.Unmarshal(a.Industries, &industries); err != nil || len(industries) == 0 {
			t.Errorf("%s: industries is not a non-empty JSON array: %s", a.Code, a.Industries)
		}
		if a.SignFactor != 1 && a.SignFactor != -1 {
			t.Errorf("%s: sign_factor = %d", a.Code, a.SignFactor)
		}
	}
}

func TestLoadSeedSpotChecks(t *testing.T) {
	accounts, aliases, err := LoadSeed()
	if err != nil {
		t.Fatalf("LoadSeed() error: %v", err)
	}
	index := map[string]AccountRow{}
	for _, a := range accounts {
		index[a.Code] = a
	}

	cash, ok := index["BS.CA.CASH"]
	if !ok {
		t.Fatal("BS.CA.CASH missing")
	}
	if cash.Required != RequiredCore || cash.Direction != "asset" || cash.Decimals != 2 {
		t.Errorf("BS.CA.CASH = %+v", cash)
	}

	ar, ok := index["BS.CA.AR"]
	if !ok || ar.Required != RequiredMust {
		t.Errorf("BS.CA.AR should be must-level, got %+v", ar)
	}

	total, ok := index["BS.ASSET.TOTAL"]
	if !ok || !total.IsTotal || total.Aggregatable {
		t.Errorf("BS.ASSET.TOTAL should be a non-aggregatable total, got %+v", total)
	}

	eps, ok := index["IS.EPS.BASIC"]
	if !ok || eps.Decimals != 4 {
		t.Errorf("IS.EPS.BASIC should use 4 decimals, got %+v", eps)
	}

	capex, ok := index["CF.INV.CAPEX"]
	if !ok || capex.Direction != "cash" || capex.PeriodType != "duration" {
		t.Errorf("CF.INV.CAPEX = %+v", capex)
	}

	netProfit, ok := index["CF.SUP.NET_PROFIT"]
	if !ok || netProfit.Statement != "cash_flow_statement" || netProfit.PeriodType != "duration" {
		t.Errorf("CF.SUP.NET_PROFIT = %+v", netProfit)
	}

	// 别名必须真的挂到对应科目上
	found := false
	for _, al := range aliases {
		if al.Alias == "归母净利润" {
			found = true
			if al.Code != "IS.PROFIT.NET_PARENT" {
				t.Errorf("alias 归母净利润 points to %s", al.Code)
			}
		}
	}
	if !found {
		t.Error("alias 归母净利润 missing")
	}
}

func TestParseSeedRejectsInvalidData(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "duplicate code",
			yaml: `
coa_version: "test"
accounts:
  - code: BS.CA.CASH
    name: 货币资金
  - code: BS.CA.CASH
    name: 现金
`,
			want: "duplicate code",
		},
		{
			name: "alias collision across accounts",
			yaml: `
coa_version: "test"
accounts:
  - code: BS.CA.CASH
    name: 货币资金
    aliases: [现金]
  - code: BS.CA.AR
    name: 应收账款
    aliases: [现金]
`,
			want: "already used by BS.CA.CASH",
		},
		{
			name: "total row must not be aggregatable",
			yaml: `
coa_version: "test"
accounts:
  - code: BS.CA.TOTAL
    name: 流动资产合计
    is_total: true
`,
			want: "aggregatable: false",
		},
		{
			name: "bad code format",
			yaml: `
coa_version: "test"
accounts:
  - code: BS.CASH
    name: 货币资金
`,
			want: "code must look like",
		},
		{
			name: "unknown statement domain",
			yaml: `
coa_version: "test"
accounts:
  - code: XX.CA.CASH
    name: 货币资金
`,
			want: "code must look like",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := parseSeed([]byte(tc.yaml))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want contains %q", err.Error(), tc.want)
			}
		})
	}
}

func TestParseSeedRequiresVersion(t *testing.T) {
	_, _, err := parseSeed([]byte("accounts:\n  - code: BS.CA.CASH\n    name: 货币资金\n"))
	if err == nil || !strings.Contains(err.Error(), "coa_version") {
		t.Fatalf("error = %v, want coa_version required", err)
	}
}
