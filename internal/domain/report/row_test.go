package report

import (
	"testing"
	"time"
)

var mappingAt = time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)

// TestRowMappingLifecycle 覆盖自动匹配 → 人工确认 → 改派 → 否决的状态迁移。
//
// 人工给的结果必须一直压过机器：旧模型只落人工覆盖、自动匹配每次重算，
// 结果同一份报告在不同时间算出的指标不一样，而且没人说得清是哪一步变了。
func TestRowMappingLifecycle(t *testing.T) {
	row, err := NewRow("货币资金", "流动资产", 0, 3, false)
	if err != nil {
		t.Fatalf("NewRow: %v", err)
	}
	if row.Mapping().IsMapped() {
		t.Fatal("a fresh row must start unmapped")
	}
	if row.Mapping().Status() != MappingUnmapped {
		t.Fatalf("expected unmapped status, got %q", row.Mapping().Status())
	}

	if err := row.AutoMatch("BS.CA.CASH", f64(0.92), mappingAt); err != nil {
		t.Fatalf("AutoMatch: %v", err)
	}
	if row.Mapping().Status() != MappingAuto || !row.Mapping().IsMapped() {
		t.Fatalf("expected auto mapping, got %q", row.Mapping().Status())
	}

	if err := row.Confirm("u1", mappingAt); err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if row.Mapping().Status() != MappingConfirmed {
		t.Fatalf("expected confirmed, got %q", row.Mapping().Status())
	}
	if !row.Mapping().Status().HumanConfirmed() {
		t.Fatal("confirmed mapping must survive re-matching")
	}
	if row.Mapping().Confidence() == nil || *row.Mapping().Confidence() != 0.92 {
		t.Fatal("confirmation must keep the matcher's original confidence")
	}
	if row.Mapping().By() != "u1" || row.Mapping().At() == nil {
		t.Fatal("confirmation must record who and when")
	}

	if err := row.AssignManually("BS.CA.TRADING_FIN_ASSET", "u2", mappingAt); err != nil {
		t.Fatalf("AssignManually: %v", err)
	}
	if row.Mapping().Code() != "BS.CA.TRADING_FIN_ASSET" || row.Mapping().Status() != MappingManual {
		t.Fatalf("manual assignment lost: %q/%q", row.Mapping().Code(), row.Mapping().Status())
	}
	if row.Mapping().Confidence() != nil {
		t.Fatal("a hand-picked account carries no matcher confidence")
	}

	row.RejectMapping("u3", mappingAt)
	if row.Mapping().Status() != MappingRejected || row.Mapping().IsMapped() {
		t.Fatalf("rejected mapping must not resolve to an account, got %q/%q", row.Mapping().Status(), row.Mapping().Code())
	}
	if row.Mapping().By() != "u3" {
		t.Fatal("rejection must keep the operator")
	}
}

// TestRowConfirmRequiresAccount 证明未映射的行无法被「确认」。
func TestRowConfirmRequiresAccount(t *testing.T) {
	row, err := NewRow("其中：应收利息", "", 1, 9, false)
	if err != nil {
		t.Fatalf("NewRow: %v", err)
	}
	if err := row.Confirm("u1", mappingAt); err == nil {
		t.Fatal("expected an error confirming an unmapped row")
	}
	if err := row.AssignManually("", "u1", mappingAt); err == nil {
		t.Fatal("expected an error assigning an empty account")
	}
}

// TestNewRowValidation 覆盖行构建时的不变量。
func TestNewRowValidation(t *testing.T) {
	if _, err := NewRow("  ", "", 0, 0, false); err == nil {
		t.Fatal("expected an error for an empty label")
	}
	row, err := NewRow("  一年内到期的非流动资产  ", " 流动资产 ", -3, 12, true)
	if err != nil {
		t.Fatalf("NewRow: %v", err)
	}
	if row.Label() != "一年内到期的非流动资产" || row.Section() != "流动资产" {
		t.Fatalf("labels must be trimmed: %q %q", row.Label(), row.Section())
	}
	if row.Level() != 0 {
		t.Fatalf("negative level must clamp to 0, got %d", row.Level())
	}
	if !row.IsTotal() || row.SortOrder() != 12 {
		t.Fatal("row flags lost")
	}
}

// TestMappingConfidenceRange 证明置信度越界会被拒绝。
func TestMappingConfidenceRange(t *testing.T) {
	bad := 1.4
	if _, err := NewAutoMapping("BS.CA.CASH", &bad, mappingAt); err == nil {
		t.Fatal("expected an error for confidence > 1")
	}
	if _, err := NewAutoMapping("  ", nil, mappingAt); err == nil {
		t.Fatal("expected an error for an empty code")
	}
}

// TestRehydrateRowDefaultsUnmapped 证明空状态从库里读回来是「未映射」而不是非法状态。
func TestRehydrateRowDefaultsUnmapped(t *testing.T) {
	row := RehydrateRow("货币资金", "", 0, 0, false, Mapping{})
	if row.Mapping().Status() != MappingUnmapped {
		t.Fatalf("expected unmapped, got %q", row.Mapping().Status())
	}

	confirmed := RehydrateMapping("BS.CA.CASH", MappingConfirmed, nil, "u1", &mappingAt)
	row = RehydrateRow("货币资金", "", 0, 0, false, confirmed)
	if !row.Mapping().IsMapped() || row.Mapping().Status() != MappingConfirmed {
		t.Fatalf("confirmed mapping lost: %q", row.Mapping().Status())
	}
}

// RowSource 是一行金额的证据链：页码、表名、行号、原文。
// 它必须能承载完整来源，也要能表达「来源未知」——纯文本兜底和模型抽取都没有版面信息，
// 那种情况下前端不能显示一行「第 0 页 · 第 0 行」的假来源。
func TestRowSourceCarriesProvenance(t *testing.T) {
	row, err := NewRow("货币资金", "", 0, 0, false)
	if err != nil {
		t.Fatalf("NewRow: %v", err)
	}
	if !row.Source().IsZero() {
		t.Fatalf("a fresh row must have no source, got %+v", row.Source())
	}

	row.SetSource(NewRowSource(86, "合并资产负债表", 5, "货币资金 | 127,398,915,484.11 | 115,456,300,910.64"))
	src := row.Source()
	if src.Page() != 86 {
		t.Errorf("page = %d, want 86", src.Page())
	}
	if src.Table() != "合并资产负债表" {
		t.Errorf("table = %q", src.Table())
	}
	if src.RowIndex() != 5 {
		t.Errorf("row = %d, want 5", src.RowIndex())
	}
	if src.Text() != "货币资金 | 127,398,915,484.11 | 115,456,300,910.64" {
		t.Errorf("text = %q", src.Text())
	}
	if src.IsZero() {
		t.Error("a filled source must not be zero")
	}
}

// 负数页码/行号按 0 处理：来源是辅助信息，解析器算错一次不该让整份报告落库失败。
func TestNewRowSourceNormalizesInput(t *testing.T) {
	src := NewRowSource(-3, "  合并资产负债表  ", -7, "  货币资金  ")
	if src.Page() != 0 || src.RowIndex() != 0 {
		t.Fatalf("negative values not clamped: page=%d row=%d", src.Page(), src.RowIndex())
	}
	if src.Table() != "合并资产负债表" || src.Text() != "货币资金" {
		t.Fatalf("not trimmed: table=%q text=%q", src.Table(), src.Text())
	}
	if !NewRowSource(0, "", 0, "").IsZero() {
		t.Error("empty source must be zero")
	}
}
