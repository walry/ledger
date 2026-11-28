package coa

import (
	"context"
	"testing"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// 映射面板曾经写死「本期 / 上期」两列，季报的「年初至今」根本出不来。
// 这条用例守住「列数由报表自己声明」：三列就返回三列，顺序不乱。
func TestListMappingsKeepsEveryPeriod(t *testing.T) {
	q3 := reportdomain.RehydratePeriod(21, 2024, 3,
		time.Date(2024, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2024Q3")
	ytd := reportdomain.RehydratePeriod(22, 2024, 0,
		time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2024, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationYTD, "2024YTD")
	prior := reportdomain.RehydratePeriod(23, 2023, 3,
		time.Date(2023, 7, 1, 0, 0, 0, 0, time.UTC), time.Date(2023, 9, 30, 0, 0, 0, 0, time.UTC),
		reportdomain.DurationQuarter, "2023Q3")

	row := reportdomain.RehydrateRow("营业收入", "", 0, 0, true,
		reportdomain.RehydrateMapping("IS.REV.OPERATING", reportdomain.MappingAuto, amount(1), "", nil))
	// 事实以元入库，raw_value 保留披露单位（万元）里的原数。
	facts := []reportdomain.Fact{
		reportdomain.RehydrateFact("IS.REV.OPERATING", q3.ID(), 0, amount(3_000_000), amount(300), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("IS.REV.OPERATING", ytd.ID(), 0, amount(8_000_000), amount(800), "", "", reportdomain.OriginExtract, nil),
		reportdomain.RehydrateFact("IS.REV.OPERATING", prior.ID(), 0, amount(2_500_000), amount(250), "", "", reportdomain.OriginExtract, nil),
	}
	stmt := reportdomain.NewStatementSnapshot(
		reportdomain.StatementIncome, reportdomain.ScopeConsolidated, "合并利润表", "CNY", "万元", 1e4,
		"2024Q3", nil,
		[]reportdomain.PeriodRef{
			reportdomain.RehydratePeriodRef(0, q3),
			reportdomain.RehydratePeriodRef(1, ytd),
			reportdomain.RehydratePeriodRef(2, prior),
		},
		[]*reportdomain.Row{row}, facts,
	)
	snapshot := reportdomain.NewReportSnapshot(
		reportdomain.NewReportId("rp-1"), reportdomain.NewRunId("run-1"), 1, "rule",
		time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC),
		[]*reportdomain.StatementSnapshot{stmt}, nil, nil,
	)

	res, err := newList(t, snapshot).Execute(context.Background(), ListMappingsCommand{ReportID: "rp-1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(res.Items))
	}
	item := res.Items[0]
	if len(item.Cells) != 3 || len(item.Periods) != 3 {
		t.Fatalf("cells = %d periods = %d, want 3/3", len(item.Cells), len(item.Periods))
	}
	for i, want := range []string{"2024Q3", "2024YTD", "2023Q3"} {
		if item.Periods[i] != want {
			t.Errorf("period[%d] = %q, want %q", i, item.Periods[i], want)
		}
	}
	for i, want := range []float64{300, 800, 250} {
		if item.Cells[i] == nil || *item.Cells[i] != want {
			t.Errorf("cell[%d] = %v, want %v（披露单位，不是元）", i, item.Cells[i], want)
		}
	}
	// 旧字段只能是新字段的投影，不能是另一套算法。
	if item.Current == nil || *item.Current != *item.Cells[0] {
		t.Errorf("Current = %v, Cells[0] = %v", item.Current, item.Cells[0])
	}
	if item.Prior == nil || *item.Prior != *item.Cells[1] {
		t.Errorf("Prior = %v, Cells[1] = %v", item.Prior, item.Cells[1])
	}
}
