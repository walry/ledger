package coa

import (
	"context"
	"strings"
	"testing"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/domain/report/reporttest"
	"github.com/walry/ledger/pkg/clock"
)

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
	return f.snapshot, nil
}

// fakeRowMappingRepo 记下要写入的映射改动，不落库。
type fakeRowMappingRepo struct {
	changes []reportdomain.RowMappingChange
}

func (f *fakeRowMappingRepo) Apply(ctx context.Context, reportID reportdomain.ReportId, kind reportdomain.StatementKind, scope reportdomain.StatementScope, sortOrder int, mapping reportdomain.Mapping) error {
	return f.ApplyAll(ctx, reportID, []reportdomain.RowMappingChange{{
		Kind: kind, Scope: scope, SortOrder: sortOrder, Mapping: mapping,
	}})
}

func (f *fakeRowMappingRepo) ApplyAll(_ context.Context, _ reportdomain.ReportId, changes []reportdomain.RowMappingChange) error {
	f.changes = append(f.changes, changes...)
	return nil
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

func testCatalog() fakeCatalog {
	return fakeCatalog{accounts: []coadomain.Account{
		{Code: "BS.CA.AR", Name: "应收账款", Required: "must"},
		{Code: "BS.CA.INVENTORY", Name: "存货", Required: "must"},
		{Code: "BS.CA.CASH", Name: "货币资金", Required: "core", Aliases: []string{"库存现金"}},
		{Code: "IS.REV.OPERATING", Name: "营业收入", Required: "must", Aliases: []string{"营业总收入"}},
	}}
}

// ownerCtx 带上操作人：写映射要记 mapping_by，用例会 RequireOwner。
func ownerCtx() context.Context {
	return ddd.WithOwner(context.Background(), ddd.NewOwnerID("u-test"))
}

func balanceSnapshot(t *testing.T, rows ...reporttest.Row) *reportdomain.ReportSnapshot {
	t.Helper()
	return reporttest.Snapshot(t, reporttest.Statement{
		Kind: reportdomain.StatementBalanceSheet, Unit: "万元", SourcePeriod: "2024-12-31",
		Rows: rows,
	})
}

func amount(v float64) *float64 { return &v }

func newList(t *testing.T, snapshot *reportdomain.ReportSnapshot) *ListMappingsUseCase {
	t.Helper()
	return NewListMappingsUseCase(
		fakeReportRepo{found: true},
		fakeSnapshotRepo{snapshot: snapshot},
		testCatalog(),
	)
}

func TestListMappingsReadsPersistedMapping(t *testing.T) {
	snapshot := balanceSnapshot(t,
		reporttest.Row{Label: "应收账款", Code: "BS.CA.AR", Confidence: amount(1), Current: amount(10)},
		reporttest.Row{Label: "库存现金", Code: "BS.CA.CASH", Confidence: amount(0.9), Current: amount(11)},
		reporttest.Row{Label: "表头残留行", Status: reportdomain.MappingRejected, Current: amount(12)},
	)
	res, err := newList(t, snapshot).Execute(context.Background(), ListMappingsCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d", len(res.Items))
	}

	first := res.Items[0]
	if first.StatementID != "balance_sheet:consolidated" {
		t.Errorf("statementId = %q", first.StatementID)
	}
	if first.Code != "BS.CA.AR" || first.Source != string(reportdomain.MappingAuto) || first.Confidence != 1 {
		t.Errorf("row0 = %+v", first)
	}
	if first.Unit != "万元" || first.Current == nil || *first.Current != 10 {
		t.Errorf("row0 value = %v unit = %q (必须是披露单位，不是元)", first.Current, first.Unit)
	}
	second := res.Items[1]
	if second.Code != "BS.CA.CASH" || second.Confidence != 0.9 {
		t.Errorf("row1 = %+v", second)
	}
	third := res.Items[2]
	if third.Code != "" || third.Source != string(reportdomain.MappingRejected) {
		t.Errorf("row2 = %+v", third)
	}

	if res.Summary.Total != 3 || res.Summary.Mapped != 2 || res.Summary.Rejected != 1 || res.Summary.Unmapped != 0 {
		t.Errorf("summary = %+v", res.Summary)
	}
	if res.Summary.MustTotal != 3 { // AR / INVENTORY / REV
		t.Errorf("mustTotal = %d", res.Summary.MustTotal)
	}
	if res.Summary.MustMapped != 1 { // 只有 AR 被映射
		t.Errorf("mustMapped = %d", res.Summary.MustMapped)
	}
}

func TestListMappingsCountsUnmapped(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "无法识别的行", Current: amount(10)})
	res, err := newList(t, snapshot).Execute(context.Background(), ListMappingsCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Summary.Unmapped != 1 || res.Items[0].Source != string(reportdomain.MappingUnmapped) {
		t.Errorf("summary = %+v, item = %+v", res.Summary, res.Items[0])
	}
	// 未映射的行也要带回原文数值：面板要能显示「这一行没识别，但它有数」。
	if res.Items[0].Current == nil || *res.Items[0].Current != 10 {
		t.Errorf("unmapped row value = %v", res.Items[0].Current)
	}
}

func newUpdate(t *testing.T, snapshot *reportdomain.ReportSnapshot, rows *fakeRowMappingRepo) *UpdateMappingsUseCase {
	t.Helper()
	return NewUpdateMappingsUseCase(
		fakeReportRepo{found: true},
		fakeSnapshotRepo{snapshot: snapshot},
		rows,
		testCatalog(),
		clock.System(),
	)
}

func TestUpdateMappingsWritesRow(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "应收账款", Code: "BS.CA.AR"})
	rows := &fakeRowMappingRepo{}
	res, err := newUpdate(t, snapshot, rows).Execute(ownerCtx(), UpdateMappingsCommand{
		ReportID: "rp-1",
		Items: []MappingUpdate{
			{StatementID: "balance_sheet:consolidated", SortOrder: 0, Code: "BS.CA.CASH", Status: string(reportdomain.MappingManual)},
		},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if res.Updated != 1 {
		t.Errorf("updated = %d", res.Updated)
	}
	if len(rows.changes) != 1 {
		t.Fatalf("changes = %+v", rows.changes)
	}
	change := rows.changes[0]
	if change.Kind != reportdomain.StatementBalanceSheet || change.Scope != reportdomain.ScopeConsolidated || change.SortOrder != 0 {
		t.Errorf("change target = %+v", change)
	}
	if change.Mapping.Code() != "BS.CA.CASH" || change.Mapping.Status() != reportdomain.MappingManual {
		t.Errorf("change mapping = %+v", change.Mapping)
	}
	if change.Mapping.By() == "" || change.Mapping.At() == nil {
		t.Errorf("change mapping has no audit trail: %+v", change.Mapping)
	}
}

func TestUpdateMappingsConfirmsAutoMatch(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "应收账款", Code: "BS.CA.AR", Confidence: amount(1)})
	rows := &fakeRowMappingRepo{}
	if _, err := newUpdate(t, snapshot, rows).Execute(ownerCtx(), UpdateMappingsCommand{
		ReportID: "rp-1",
		Items: []MappingUpdate{
			{StatementID: "balance_sheet:consolidated", SortOrder: 0, Code: "BS.CA.AR", Status: string(reportdomain.MappingConfirmed)},
		},
	}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if rows.changes[0].Mapping.Status() != reportdomain.MappingConfirmed {
		t.Errorf("status = %s", rows.changes[0].Mapping.Status())
	}
	// 确认不改科目，自动匹配的置信度是「机器当年有多确定」的历史事实，要保留。
	if c := rows.changes[0].Mapping.Confidence(); c == nil || *c != 1 {
		t.Errorf("confidence = %v", c)
	}
}

func TestUpdateMappingsRejectsUnknownAccount(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "应收账款", Code: "BS.CA.AR"})
	_, err := newUpdate(t, snapshot, &fakeRowMappingRepo{}).Execute(ownerCtx(), UpdateMappingsCommand{
		ReportID: "rp-1",
		Items: []MappingUpdate{
			{StatementID: "balance_sheet:consolidated", SortOrder: 0, Code: "BS.CA.NOPE", Status: string(reportdomain.MappingManual)},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "unknown account") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateMappingsRejectsForeignRow(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "应收账款", Code: "BS.CA.AR"})
	_, err := newUpdate(t, snapshot, &fakeRowMappingRepo{}).Execute(ownerCtx(), UpdateMappingsCommand{
		ReportID: "rp-1",
		Items: []MappingUpdate{
			{StatementID: "income_statement:consolidated", SortOrder: 0, Code: "BS.CA.AR", Status: string(reportdomain.MappingManual)},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "row not found") {
		t.Fatalf("err = %v", err)
	}
}

func TestUpdateMappingsRejectedNeedsNoCode(t *testing.T) {
	snapshot := balanceSnapshot(t, reporttest.Row{Label: "表头残留", Code: "BS.CA.AR"})
	rows := &fakeRowMappingRepo{}
	if _, err := newUpdate(t, snapshot, rows).Execute(ownerCtx(), UpdateMappingsCommand{
		ReportID: "rp-1",
		Items: []MappingUpdate{
			{StatementID: "balance_sheet:consolidated", SortOrder: 0, Code: "BS.CA.AR", Status: string(reportdomain.MappingRejected)},
		},
	}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if rows.changes[0].Mapping.Code() != "" {
		t.Errorf("rejected mapping must clear code, got %q", rows.changes[0].Mapping.Code())
	}
}

// 「恢复自动匹配」要按当前 matcher 重算再写回，而不是删一行了事。
func TestResetMappingsRecomputesAuto(t *testing.T) {
	snapshot := balanceSnapshot(t,
		reporttest.Row{Label: "应收账款", Code: "BS.CA.CASH", Status: reportdomain.MappingManual},
		reporttest.Row{Label: "无法识别的行", Code: "BS.CA.AR", Status: reportdomain.MappingManual},
	)
	rows := &fakeRowMappingRepo{}
	uc := NewResetMappingsUseCase(
		fakeReportRepo{found: true}, fakeSnapshotRepo{snapshot: snapshot}, rows, testCatalog(), clock.System(),
	)
	if err := uc.Execute(context.Background(), "rp-1"); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(rows.changes) != 2 {
		t.Fatalf("changes = %+v", rows.changes)
	}
	if got := rows.changes[0].Mapping; got.Code() != "BS.CA.AR" || got.Status() != reportdomain.MappingAuto {
		t.Errorf("row0 = %s/%s, want BS.CA.AR/auto", got.Code(), got.Status())
	}
	if got := rows.changes[1].Mapping; got.Code() != "" || got.Status() != reportdomain.MappingUnmapped {
		t.Errorf("row1 = %s/%s, want unmapped", got.Code(), got.Status())
	}
}

func TestResetMappingsSkipsSectionRows(t *testing.T) {
	snapshot := balanceSnapshot(t,
		reporttest.Row{Label: "流动资产：", Status: reportdomain.MappingSection},
	)
	rows := &fakeRowMappingRepo{}
	uc := NewResetMappingsUseCase(
		fakeReportRepo{found: true}, fakeSnapshotRepo{snapshot: snapshot}, rows, testCatalog(), clock.System(),
	)
	if err := uc.Execute(context.Background(), "rp-1"); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(rows.changes) != 0 {
		t.Errorf("section rows must not be re-mapped: %+v", rows.changes)
	}
}
