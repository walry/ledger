package report

import (
	"context"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"

	"github.com/walry/ledger/pkg/clock"
)

// 这一组用例守的是详情页按列渲染的验收口径：Cells 是唯一的取值来源，
// 每一格的位置、数值、人工校对标记都必须自成一套完整答案。
// （曾经用来比对的 Current/Prior 两列投影已经删除，这里不再有「第二份输出」可对。）

func TestStatementDTOCellsCarryEveryColumn(t *testing.T) {
	cur := reportdomain.RehydratePeriod(1, 2024, 0,
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationFiscalYear, "FY2024")
	pri := reportdomain.RehydratePeriod(2, 2023, 0,
		time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2023, 12, 31, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationFiscalYear, "FY2023")
	row := reportdomain.RehydrateRow("营业收入", "", 0, 0, true,
		reportdomain.RehydrateMapping("IS.REV.OPERATING", reportdomain.MappingAuto, nil, "", nil))
	// 事实以「元」入库，raw_value 保留披露单位（万元）里的原数；
	// 人工校对也按「元」写入，读出时再折回万元——两条路径的单位口径必须一致。
	facts := []reportdomain.Fact{
		reportdomain.RehydrateFact("IS.REV.OPERATING", cur.ID(), 0, f64(12_000_000), f64(1200), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("IS.REV.OPERATING", pri.ID(), 0, f64(10_000_000), f64(1000), "", "", reportdomain.OriginExtract, nil),
	}
	override := reportdomain.RehydrateFactOverride(
		reportdomain.NewReportId("rp-1"), reportdomain.ScopeConsolidated, "IS.REV.OPERATING", pri.ID(),
		f64(10_800_000), "", true, "u-1", time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC))
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated, "合并利润表", "CNY", "万元", 1e4,
		"2024年度", nil,
		[]reportdomain.PeriodRef{reportdomain.RehydratePeriodRef(0, cur), reportdomain.RehydratePeriodRef(1, pri)},
		[]*reportdomain.Row{row}, facts,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, []reportdomain.FactOverride{override},
	)

	dto := statementDTO(snapshot, stmt)
	if len(dto.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(dto.Items))
	}
	item := dto.Items[0]
	if len(item.Cells) != 2 {
		t.Fatalf("cells = %d, want 2", len(item.Cells))
	}
	// 第一列是纯机器值，第二列带人工校对。
	if got := item.Cells[0].Value; got == nil || *got != 1200 {
		t.Fatalf("cell0 value = %v, want 1200", got)
	}
	// 人工校对压过机器值：这一格必须是 1080 而不是 1000。
	if *item.Cells[1].Value != 1080 {
		t.Fatalf("cell1 value = %v, want 1080", *item.Cells[1].Value)
	}
	if *item.Cells[1].Machine != 1000 {
		t.Fatalf("cell1 machine = %v, want 1000", *item.Cells[1].Machine)
	}
	if !item.Cells[1].Confirmed || item.Cells[0].Confirmed {
		t.Fatalf("confirmed = [%v %v], want [false true]", item.Cells[0].Confirmed, item.Cells[1].Confirmed)
	}
	if item.ModifiedBy != "u-1" {
		t.Fatalf("ModifiedBy = %q, want u-1", item.ModifiedBy)
	}

	// 期间与列必须一一对应，前端就是靠这条下标关系拼表头的。
	if len(dto.Periods) != len(item.Cells) {
		t.Fatalf("periods = %d, cells = %d", len(dto.Periods), len(item.Cells))
	}
	for i, p := range dto.Periods {
		if p.Ordinal != item.Cells[i].Ordinal {
			t.Fatalf("period[%d].Ordinal = %d, cell.Ordinal = %d", i, p.Ordinal, item.Cells[i].Ordinal)
		}
	}
}

// 季报三列：本季度 / 年初至今 / 上年同期。旧两列模型会把「年初至今」整列丢掉，
// 这里确认它现在能作为第 3 个格子存在，且金额落在正确的期间上。
func TestStatementDTOKeepsQuarterlyThirdColumn(t *testing.T) {
	q := reportdomain.RehydratePeriod(11, 2024, 3,
		time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2024Q3")
	ytd := reportdomain.RehydratePeriod(12, 2024, 0,
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationYTD, "2024YTD")
	prior := reportdomain.RehydratePeriod(13, 2023, 3,
		time.Date(2023, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2023, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2023Q3")
	row := reportdomain.RehydrateRow("营业收入", "", 0, 0, true,
		reportdomain.RehydrateMapping("IS.REV.OPERATING", reportdomain.MappingAuto, nil, "", nil))
	facts := []reportdomain.Fact{
		reportdomain.RehydrateFact("IS.REV.OPERATING", q.ID(), 0, f64(100), f64(100), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("IS.REV.OPERATING", ytd.ID(), 0, f64(300), f64(300), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("IS.REV.OPERATING", prior.ID(), 0, f64(90), f64(90), "", "", reportdomain.OriginExtract, nil),
	}
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated, "合并利润表", "CNY", "万元", 1e4,
		"2024年三季度", nil,
		[]reportdomain.PeriodRef{
			reportdomain.RehydratePeriodRef(0, q),
			reportdomain.RehydratePeriodRef(1, ytd),
			reportdomain.RehydratePeriodRef(2, prior),
		},
		[]*reportdomain.Row{row}, facts,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)

	dto := statementDTO(snapshot, stmt)
	if len(dto.Periods) != 3 {
		t.Fatalf("periods = %d, want 3", len(dto.Periods))
	}
	item := dto.Items[0]
	want := []float64{100, 300, 90}
	if len(item.Cells) != len(want) {
		t.Fatalf("cells = %d, want %d", len(item.Cells), len(want))
	}
	for i, w := range want {
		if item.Cells[i].Ordinal != i {
			t.Fatalf("cell[%d].Ordinal = %d", i, item.Cells[i].Ordinal)
		}
		if item.Cells[i].Value == nil || *item.Cells[i].Value != w {
			t.Fatalf("cell[%d] = %v, want %v", i, item.Cells[i].Value, w)
		}
	}
}

// 校对写回同样要按列走，不能只覆盖本期/上期。
func TestUpdateOverrideWritesEveryColumn(t *testing.T) {
	q, ytd, prior := threePeriods()
	row := reportdomain.RehydrateRow("营业收入", "", 0, 0, true,
		reportdomain.RehydrateMapping("IS.REV.OPERATING", reportdomain.MappingAuto, nil, "", nil))
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated, "合并利润表", "CNY", "万元", 1e4,
		"2024年三季度", nil,
		[]reportdomain.PeriodRef{
			reportdomain.RehydratePeriodRef(0, q),
			reportdomain.RehydratePeriodRef(1, ytd),
			reportdomain.RehydratePeriodRef(2, prior),
		},
		[]*reportdomain.Row{row}, nil,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)
	overrides := &recordingOverrideRepo{}
	uc := NewUpdateStatementOverrideUseCase(fakeSnapshotRepo{snap: snapshot}, overrides,
		clock.Fixed(time.Date(2024, 11, 1, 0, 0, 0, 0, time.UTC)))

	err := uc.Execute(ownerCtx(t), UpdateStatementOverrideCommand{
		ReportID:    "rp-1",
		StatementID: "income_statement:consolidated",
		SortOrder:   0,
		Cells: []OverrideCell{
			{Ordinal: 0, Value: f64(101)},
			{Ordinal: 1, Value: f64(301)},
			{Ordinal: 2, Value: f64(91)},
		},
		Confirmed: true,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(overrides.upserts) != 3 {
		t.Fatalf("upserts = %d, want 3", len(overrides.upserts))
	}
	// 每列落到自己的期间上，且按表头单位折成元：万元 → ×1e4。
	wantPeriods := []int64{q.ID(), ytd.ID(), prior.ID()}
	for i, o := range overrides.upserts {
		if o.PeriodID() != wantPeriods[i] {
			t.Fatalf("upsert[%d].PeriodID = %d, want %d", i, o.PeriodID(), wantPeriods[i])
		}
		if o.Value() == nil || *o.Value() != []float64{101e4, 301e4, 91e4}[i] {
			t.Fatalf("upsert[%d].Value = %v", i, o.Value())
		}
	}
}

// 撤销要点掉全部列：少点一列，那一列的人工值会永远留在库里，而且页面上看不出来。
func TestResetOverrideClearsEveryColumn(t *testing.T) {
	q, ytd, prior := threePeriods()
	row := reportdomain.RehydrateRow("营业收入", "", 0, 0, true,
		reportdomain.RehydrateMapping("IS.REV.OPERATING", reportdomain.MappingAuto, nil, "", nil))
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated, "合并利润表", "CNY", "万元", 1e4,
		"2024年三季度", nil,
		[]reportdomain.PeriodRef{
			reportdomain.RehydratePeriodRef(0, q),
			reportdomain.RehydratePeriodRef(1, ytd),
			reportdomain.RehydratePeriodRef(2, prior),
		},
		[]*reportdomain.Row{row}, nil,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)
	overrides := &recordingOverrideRepo{}
	uc := NewResetStatementOverrideUseCase(fakeSnapshotRepo{snap: snapshot}, overrides)
	if err := uc.Execute(ownerCtx(t), ResetStatementOverrideCommand{
		ReportID: "rp-1", StatementID: "income_statement:consolidated", SortOrder: 0,
	}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if len(overrides.resets) != 3 {
		t.Fatalf("resets = %d, want 3", len(overrides.resets))
	}
}

func threePeriods() (reportdomain.Period, reportdomain.Period, reportdomain.Period) {
	q := reportdomain.RehydratePeriod(11, 2024, 3,
		time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2024Q3")
	ytd := reportdomain.RehydratePeriod(12, 2024, 0,
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationYTD, "2024YTD")
	prior := reportdomain.RehydratePeriod(13, 2023, 3,
		time.Date(2023, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2023, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2023Q3")
	return q, ytd, prior
}

type fakeSnapshotRepo struct{ snap *reportdomain.ReportSnapshot }

func (f fakeSnapshotRepo) Load(context.Context, reportdomain.ReportId) (*reportdomain.ReportSnapshot, error) {
	return f.snap, nil
}

// recordingOverrideRepo 只记账不落库，用来断言写了几列、写到哪个期间。
type recordingOverrideRepo struct {
	upserts []reportdomain.FactOverride
	resets  []int64
}

func (r *recordingOverrideRepo) ListByReport(context.Context, reportdomain.ReportId) ([]reportdomain.FactOverride, error) {
	return r.upserts, nil
}

func (r *recordingOverrideRepo) Upsert(_ context.Context, o reportdomain.FactOverride) error {
	r.upserts = append(r.upserts, o)
	return nil
}

func (r *recordingOverrideRepo) Reset(_ context.Context, _ reportdomain.ReportId, _ reportdomain.StatementScope, _ string, periodID int64) error {
	r.resets = append(r.resets, periodID)
	return nil
}

func ownerCtx(t *testing.T) context.Context {
	t.Helper()
	return ddd.WithOwner(context.Background(), ddd.NewOwnerID("u-1"))
}

// 行来源必须原样出现在 DTO 里，前端才有东西可显示；
// 没有来源的行要保持 nil——展示一个「第 0 页第 0 行」比不展示更误导。
func TestStatementDTOCarriesRowSource(t *testing.T) {
	cur := reportdomain.RehydratePeriod(1, 2024, 0,
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 12, 31, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationFiscalYear, "FY2024")
	withSource := reportdomain.RehydrateRow("货币资金", "", 0, 0, false,
		reportdomain.RehydrateMapping("BS.CASH", reportdomain.MappingAuto, nil, "", nil))
	withSource.SetSource(reportdomain.NewRowSource(86, "合并资产负债表", 5, "货币资金 | 1,234.56"))
	withoutSource := reportdomain.RehydrateRow("应收账款", "", 0, 1, false,
		reportdomain.RehydrateMapping("BS.AR", reportdomain.MappingAuto, nil, "", nil))
	facts := []reportdomain.Fact{
		reportdomain.RehydrateFact("BS.CASH", cur.ID(), 0, f64(1234.56), f64(1234.56), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("BS.AR", cur.ID(), 1, f64(20), f64(20), "", "", reportdomain.OriginExtract, nil),
	}
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementBalanceSheet, reportdomain.ScopeConsolidated, "合并资产负债表", "CNY", "元", 1,
		"2024年度", nil,
		[]reportdomain.PeriodRef{reportdomain.RehydratePeriodRef(0, cur)},
		[]*reportdomain.Row{withSource, withoutSource}, facts,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)

	dto := statementDTO(snapshot, stmt)
	if len(dto.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(dto.Items))
	}
	src := dto.Items[0].Source
	if src == nil {
		t.Fatal("item 0 lost its source")
	}
	if src.Page != 86 || src.Table != "合并资产负债表" || src.Row != 5 {
		t.Fatalf("source = %d / %q / %d", src.Page, src.Table, src.Row)
	}
	if src.Text != "货币资金 | 1,234.56" {
		t.Fatalf("source text = %q", src.Text)
	}
	if dto.Items[1].Source != nil {
		t.Fatalf("item without a source must not fabricate one: %+v", dto.Items[1].Source)
	}
}
