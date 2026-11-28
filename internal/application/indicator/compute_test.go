package indicator

import (
	"context"
	"testing"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/domain/report/reporttest"
)

// ---- 测试替身 ----

type fakeReportRepo struct{ found bool }

func (f fakeReportRepo) Save(context.Context, *reportdomain.Report) error { return nil }
func (f fakeReportRepo) FindByID(context.Context, reportdomain.ReportId) (*reportdomain.Report, error) {
	if !f.found {
		return nil, reportdomain.ErrNotFound
	}
	return &reportdomain.Report{}, nil
}
func (f fakeReportRepo) List(context.Context, reportdomain.ListQuery) ([]*reportdomain.Report, int64, error) {
	return nil, 0, nil
}
func (f fakeReportRepo) FindByChecksum(context.Context, string) (*reportdomain.Report, error) {
	return nil, reportdomain.ErrNotFound
}
func (f fakeReportRepo) Delete(context.Context, reportdomain.ReportId) error { return nil }

type fakeSnapshotRepo struct{ snapshot *reportdomain.ReportSnapshot }

func (f fakeSnapshotRepo) Load(context.Context, reportdomain.ReportId) (*reportdomain.ReportSnapshot, error) {
	if f.snapshot == nil {
		return reportdomain.NewReportSnapshot(reportdomain.NewReportId("rp-1"), "", 0, "", time.Time{}, nil, nil, nil), nil
	}
	return f.snapshot, nil
}

type fakeCatalog struct{ accounts []coadomain.Account }

func (f fakeCatalog) Accounts() []coadomain.Account { return f.accounts }
func (f fakeCatalog) Lookup(code string) (coadomain.Account, bool) {
	for _, a := range f.accounts {
		if a.Code == code {
			return a, true
		}
	}
	return coadomain.Account{}, false
}

func account(code, name string, required string) coadomain.Account {
	return coadomain.Account{Code: code, Name: name, Required: required, Decimals: 2}
}

// ---- 测试数据 ----

func number(v float64) *float64 { return &v }

// row 造一行已映射的报表行；金额用披露单位。
func row(label, code string, cur, pri float64) reporttest.Row {
	return reporttest.Row{Label: label, Code: code, Current: number(cur), Prior: number(pri)}
}

// plain 造一行没有映射到科目的报表行。
func plain(label string, cur, pri float64) reporttest.Row {
	return reporttest.Row{Label: label, Current: number(cur), Prior: number(pri)}
}

func newUseCase(t *testing.T, snapshot *reportdomain.ReportSnapshot) *ComputeUseCase {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	catalog := fakeCatalog{accounts: []coadomain.Account{
		account("BS.CA.AR", "应收账款", "must"),
		account("BS.CA.NOTE_RECV", "应收票据", "core"),
		account("BS.CA.INVENTORY", "存货", "must"),
		account("BS.CA.TOTAL", "流动资产合计", "must"),
		account("BS.ASSET.TOTAL", "资产总计", "must"),
		account("BS.CL.SHORT_LOAN", "短期借款", "must"),
		account("BS.CL.AP", "应付账款", "must"),
		account("BS.CL.TOTAL", "流动负债合计", "core"),
		account("BS.LIAB.TOTAL", "负债合计", "core"),
		account("BS.EQ.TOTAL_PARENT", "归属于母公司所有者权益合计", "must"),
		account("IS.REV.OPERATING", "营业收入", "must"),
		account("IS.COST.OPERATING", "营业成本", "must"),
		account("IS.EXP.SELLING", "销售费用", "core"),
		account("IS.EXP.ADMIN", "管理费用", "core"),
		account("IS.EXP.RD", "研发费用", "core"),
		account("IS.EXP.FINANCE", "财务费用", "core"),
		account("IS.OP.PROFIT", "营业利润", "must"),
		account("IS.PROFIT.NET", "净利润", "must"),
		account("IS.PROFIT.NET_PARENT", "归属于母公司股东的净利润", "must"),
		account("CF.OP.NET", "经营活动产生的现金流量净额", "core"),
		account("CF.INV.CAPEX", "购建固定资产、无形资产和其他长期资产支付的现金", "core"),
	}}
	return NewComputeUseCase(fakeReportRepo{found: true}, fakeSnapshotRepo{snapshot: snapshot}, catalog, registry)
}

// ---- 用例 ----

func TestComputeIndicatorsEndToEnd(t *testing.T) {
	// 报表单位是万元：所有金额类指标都必须折算成元再计算/输出
	snapshot := reporttest.Snapshot(t,
		reporttest.Statement{
			Kind: reportdomain.StatementBalanceSheet, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				plain("货币资金", 100.0, 90.0),
				row("应收账款", "BS.CA.AR", 100.0, 80.0),
				row("存货", "BS.CA.INVENTORY", 200.0, 200.0),
				row("流动资产合计", "BS.CA.TOTAL", 300.0, 280.0),
				row("资产总计", "BS.ASSET.TOTAL", 1000.0, 900.0),
				row("短期借款", "BS.CL.SHORT_LOAN", 100.0, 100.0),
				row("应付账款", "BS.CL.AP", 50.0, 40.0),
				row("流动负债合计", "BS.CL.TOTAL", 150.0, 140.0),
				row("负债合计", "BS.LIAB.TOTAL", 400.0, 380.0),
				row("归属于母公司所有者权益合计", "BS.EQ.TOTAL_PARENT", 500.0, 450.0),
			},
		},
		reporttest.Statement{
			Kind: reportdomain.StatementIncome, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("营业收入", "IS.REV.OPERATING", 2000.0, 1800.0),
				row("营业成本", "IS.COST.OPERATING", 1200.0, 1100.0),
				row("销售费用", "IS.EXP.SELLING", 100.0, 90.0),
				row("管理费用", "IS.EXP.ADMIN", 80.0, 70.0),
				row("研发费用", "IS.EXP.RD", 0.0, 0.0),
				row("财务费用", "IS.EXP.FINANCE", 20.0, 20.0),
				row("营业利润", "IS.OP.PROFIT", 250.0, 220.0),
				row("净利润", "IS.PROFIT.NET", 200.0, 180.0),
				row("归属于母公司股东的净利润", "IS.PROFIT.NET_PARENT", 180.0, 160.0),
			},
		},
		reporttest.Statement{
			Kind: reportdomain.StatementCashFlow, Unit: "万元", SourcePeriod: "2024-12-31",
			Rows: []reporttest.Row{
				row("经营活动产生的现金流量净额", "CF.OP.NET", 150.0, 160.0),
				row("购建固定资产、无形资产和其他长期资产支付的现金", "CF.INV.CAPEX", 50.0, 40.0),
			},
		},
	)

	uc := newUseCase(t, snapshot)
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	byCode := map[string]indicatordomain.Result{}
	for _, r := range res.Indicators {
		byCode[r.Code] = r
	}
	assertValue(t, byCode, "GM", 40)         // (2000-1200)/2000
	assertValue(t, byCode, "NPM", 10)        // 200/2000
	assertValue(t, byCode, "ROE", 37.89)     // 180 / ((500+450)/2) = 37.89%
	assertValue(t, byCode, "DEBT_RATIO", 40) // 400/1000
	assertValue(t, byCode, "OCF_NI", 0.75)   // 150/200
	assertValue(t, byCode, "FCF", 100*1e4)   // 100 万元 → 元
	assertValue(t, byCode, "EXP_RATIO", 10)  // (100+80+0+20)/2000
	assertValue(t, byCode, "REV_YOY", 11.11) // (2000-1800)/1800

	// 缺少依赖科目的指标必须给出原因，而不是 0
	if byCode["EPS"].Status != indicatordomain.StatusUndefined {
		t.Errorf("EPS status = %s, want undefined (缺少股本)", byCode["EPS"].Status)
	}
	if byCode["CCC"].Status != indicatordomain.StatusUndefined {
		t.Errorf("CCC status = %s, want undefined (缺少应付天数依赖)", byCode["CCC"].Status)
	}

	if res.Coverage.MustTotal == 0 {
		t.Fatal("coverage not computed")
	}
	if res.Period != "2024-12-31" {
		t.Errorf("period = %q", res.Period)
	}
	if len(res.Unmapped) == 0 {
		t.Error("expected unmapped rows (货币资金 不在测试科目表中)")
	}
}

func TestComputeIndicatorsUnknownReport(t *testing.T) {
	registry, _ := indicatordomain.Builtins()
	uc := NewComputeUseCase(fakeReportRepo{found: false}, fakeSnapshotRepo{}, fakeCatalog{}, registry)
	_, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "missing"})
	if err == nil {
		t.Fatal("expected not found error")
	}
}

func TestComputeIndicatorsFiltersCodes(t *testing.T) {
	snapshot := reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
		Rows: []reporttest.Row{
			row("营业收入", "IS.REV.OPERATING", 1000.0, 900.0),
			row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
		},
	})
	uc := newUseCase(t, snapshot)
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1", Codes: []string{"GM"}})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Indicators) != 1 || res.Indicators[0].Code != "GM" {
		t.Fatalf("indicators = %+v", res.Indicators)
	}
}

func TestComputeIndicatorsEmptyStatements(t *testing.T) {
	uc := newUseCase(t, reporttest.Snapshot(t))
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Error("expected a warning when no statements are parsed")
	}
	for _, r := range res.Indicators {
		if r.Status != indicatordomain.StatusUndefined {
			t.Errorf("%s = %v, want undefined", r.Code, r.Value)
		}
	}
}

// 指标结果必须能下钻到「用了哪些科目 → 来自哪一行」：操作数带上科目名与报表行来源。
func TestComputeEnrichesOperands(t *testing.T) {
	snapshot := reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
		Rows: []reporttest.Row{
			row("营业收入", "IS.REV.OPERATING", 1000.0, 900.0),
			row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
		},
	})

	uc := newUseCase(t, snapshot)
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1", Codes: []string{"GM"}})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Indicators) != 1 {
		t.Fatalf("indicators = %+v", res.Indicators)
	}
	ops := res.Indicators[0].Operands
	if len(ops) != 2 {
		t.Fatalf("GM operands = %+v, want 2 (REV + COST)", ops)
	}
	rev := ops[0]
	if rev.Code != "IS.REV.OPERATING" || rev.Name != "营业收入" {
		t.Errorf("operand[0] = %+v", rev)
	}
	if rev.StatementID != "income_statement:consolidated" || rev.SortOrder != 0 || rev.Label != "营业收入" {
		t.Errorf("operand[0] source = %s#%d %q", rev.StatementID, rev.SortOrder, rev.Label)
	}
	if ops[1].Code != "IS.COST.OPERATING" || ops[1].Name != "营业成本" {
		t.Errorf("operand[1] = %+v", ops[1])
	}
}

func assertValue(t *testing.T, index map[string]indicatordomain.Result, code string, want float64) {
	t.Helper()
	r, ok := index[code]
	if !ok {
		t.Fatalf("%s not computed", code)
	}
	if r.Value == nil {
		t.Fatalf("%s = nil (reason=%s, missing=%v)", code, r.Reason, r.Missing)
	}
	if diff := *r.Value - want; diff > 0.02 || diff < -0.02 {
		t.Fatalf("%s = %v, want %v", code, *r.Value, want)
	}
}

// 指标必须用「有效事实」而不是最新一版解析的原始值：人工校对压过机器值。
func TestComputeUsesEffectiveValue(t *testing.T) {
	snapshot := reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
		Rows: []reporttest.Row{
			{
				Label: "营业收入", Code: "IS.REV.OPERATING",
				Current: number(1000), Prior: number(900),
				// 人工把本期收入改成 1250
				OverrideCurrent: number(1250),
			},
			row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
		},
	})

	uc := newUseCase(t, snapshot)
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1", Codes: []string{"GM"}})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	byCode := map[string]indicatordomain.Result{}
	for _, r := range res.Indicators {
		byCode[r.Code] = r
	}
	assertValue(t, byCode, "GM", 52) // (1250-600)/1250
}

// 人工否决的行不再提供科目值：指标必须变成「算不出来」，而不是退回机器值。
func TestComputeSkipsRejectedRow(t *testing.T) {
	snapshot := reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementIncome, Unit: "元", SourcePeriod: "2024-12-31",
		Rows: []reporttest.Row{
			{
				Label: "营业收入", Status: reportdomain.MappingRejected,
				Current: number(1000), Prior: number(900),
			},
			row("营业成本", "IS.COST.OPERATING", 600.0, 500.0),
		},
	})
	uc := newUseCase(t, snapshot)
	res, err := uc.Execute(context.Background(), ComputeCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, r := range res.Indicators {
		if r.Code == "GM" && r.Value != nil {
			t.Fatalf("GM should not be computed after rejecting revenue row")
		}
	}
}
