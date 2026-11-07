// Package reporttest 提供测试用的报表快照构造器。
//
// 快照是 M5 之后所有读路径的唯一入口（指标、详情、映射、导出），
// 但它的字段几乎全是私有的、期间必须带主键：在每个测试文件里手写一遍
// 「造期间 → 造行 → 造事实 → 折算单位」，抄到第三份就会有一份算错，
// 而错误的夹具只会让测试证明错误的事情。
package reporttest

import (
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/report"
)

// Row 描述待造的一行。
//
// Current / Prior 用报表披露单位给（和报表上印的一致），构造器负责折算成元；
// OverrideCurrent / OverridePrior 模拟人工校对后的有效值，同样用披露单位。
// Code 为空表示这一行没有映射到任何科目。
type Row struct {
	Label   string
	Section string
	Level   int
	Code    string
	// Status 为空时按 Code 推导：有科目代码就是 auto，没有就是 unmapped。
	Status          report.MappingStatus
	Confidence      *float64
	Current         *float64
	Prior           *float64
	OverrideCurrent *float64
	OverridePrior   *float64
}

// Statement 描述待造的一张报表。
type Statement struct {
	Kind         report.StatementKind
	Scope        report.StatementScope
	Title        string
	Unit         string
	SourcePeriod string
	// Current / Prior 是列绑定；为零值时按 2024-12-31 / 2023-12-31 期末时点补。
	Current report.Period
	Prior   report.Period
	Rows    []Row
}

// Period 造一个带主键的期末时点期间。
func Period(t testing.TB, year int, id int64) report.Period {
	t.Helper()
	day := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
	p, err := report.NewPeriod(year, 0, day, day, report.DurationInstant)
	if err != nil {
		t.Fatalf("NewPeriod: %v", err)
	}
	return p.WithID(id)
}

// Snapshot 组装一份快照。
//
// 事实与有效事实都从行推导：有效事实就是「人工值优先、否则机器值」，
// 和 v_fact_effective 的三层合并结果一致。
func Snapshot(t testing.TB, statements ...Statement) *report.ReportSnapshot {
	t.Helper()
	now := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	snaps := make([]*report.StatementSnapshot, 0, len(statements))
	effective := make([]report.EffectiveCell, 0, 16)
	overrides := make([]report.FactOverride, 0, 4)

	for _, spec := range statements {
		scope := spec.Scope
		if scope == "" {
			scope = report.ScopeConsolidated
		}
		cur := spec.Current
		if !cur.Valid() {
			cur = Period(t, 2024, 1)
		}
		pri := spec.Prior
		if !pri.Valid() {
			pri = Period(t, 2023, 2)
		}
		kind := spec.Kind
		refs := []report.PeriodRef{
			report.RehydratePeriodRef(0, cur),
			report.RehydratePeriodRef(1, pri),
		}
		factor := report.UnitFactor(spec.Unit)
		rows := make([]*report.Row, 0, len(spec.Rows))
		facts := make([]report.Fact, 0, len(spec.Rows)*2)

		for i, row := range spec.Rows {
			rows = append(rows, buildRow(t, row, i, now))
			for ordinal, column := range [2]struct {
				raw      *float64
				override *float64
			}{
				{row.Current, row.OverrideCurrent},
				{row.Prior, row.OverridePrior},
			} {
				if column.raw == nil {
					continue
				}
				periodID := refs[ordinal].ID()
				code := row.Code
				if code == "" {
					code = report.RowPlaceholderCode(kind, i)
				}
				value := scale(column.raw, factor, code)
				raw := *column.raw
				facts = append(facts, report.RehydrateFact(
					code, periodID, i, value, &raw, "", "", report.OriginExtract, row.Confidence,
				))
				if row.Code == "" {
					// 未映射行的占位事实不参与指标，与视图一致。
					continue
				}
				cell := report.RehydrateFact(
					row.Code, periodID, i, value, &raw, "", "", report.OriginExtract, row.Confidence,
				)
				if column.override != nil {
					scaled := scale(column.override, factor, row.Code)
					cell = report.RehydrateFact(
						row.Code, periodID, i, scaled, &raw, "", "", report.OriginManual, nil,
					)
					o, err := report.NewFactOverride(
						report.NewReportId("rp-1"), scope, row.Code, periodID,
						scaled, "", "u-1", true, now,
					)
					if err != nil {
						t.Fatalf("NewFactOverride: %v", err)
					}
					overrides = append(overrides, o)
				}
				effective = append(effective, report.NewEffectiveCell(kind, scope, cell))
			}
		}

		snaps = append(snaps, report.NewStatementSnapshot(
			spec.Kind, scope, spec.Title, "CNY", spec.Unit, factor, spec.SourcePeriod,
			nil, refs, rows, facts,
		))
	}

	return report.NewReportSnapshot(
		report.NewReportId("rp-1"), report.NewRunId("run-1"), 1, "rule", now,
		snaps, effective, overrides,
	)
}

func buildRow(t testing.TB, spec Row, order int, now time.Time) *report.Row {
	t.Helper()
	status := spec.Status
	if status == "" {
		if spec.Code != "" {
			status = report.MappingAuto
		} else {
			status = report.MappingUnmapped
		}
	}
	return report.RehydrateRow(
		spec.Label, spec.Section, spec.Level, order, false,
		report.RehydrateMapping(spec.Code, status, spec.Confidence, "", &now),
	)
}

func scale(v *float64, factor float64, code string) *float64 {
	if v == nil || !report.ScalesWithUnit(code) {
		if v == nil {
			return nil
		}
		out := *v
		return &out
	}
	out := *v * factor
	return &out
}
