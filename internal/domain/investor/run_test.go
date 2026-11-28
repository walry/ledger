package investor

import (
	"errors"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

func testRun(t *testing.T, revision int, payload Payload) *AnalysisRun {
	t.Helper()
	run, err := NewAnalysisRun(
		NewAnalysisRunId("ar-1"), ddd.OwnerID("owner-1"), KindStock, "600519.SH",
		revision, "fp-1", payload, true, time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("NewAnalysisRun: %v", err)
	}
	return run
}

func sampleSeries() Series {
	gm := func(v float64) IndicatorValue {
		value := v
		return IndicatorValue{Value: &value, Status: IndicatorOK}
	}
	return Series{
		StockCode: "600519.SH",
		Scope:     "consolidated",
		Points: []Point{
			{
				Label: "2023-12-31", Year: 2023, Duration: DurationFiscalYear, ReportID: "rp-23",
				Indicators: map[string]IndicatorValue{"GM": gm(40)},
				Amounts:    map[string]float64{"IS.REV.OPERATING": 1800},
			},
			{
				Label: "2024-12-31", Year: 2024, Duration: DurationFiscalYear, ReportID: "rp-24",
				Indicators: map[string]IndicatorValue{"GM": gm(30)},
				Amounts:    map[string]float64{"IS.REV.OPERATING": 2000},
			},
		},
	}
}

// 构造期校验：缺标识、缺归属、类型非法、对象为空都必须拒绝。
func TestNewAnalysisRunValidates(t *testing.T) {
	now := time.Now()
	payload := NewStockPayload(sampleSeries(), "贵州茅台", "", "")
	cases := []struct {
		name string
		id   AnalysisRunId
		own  ddd.OwnerID
		kind Kind
		subj string
		want error
	}{
		{"no id", "", "owner-1", KindStock, "600519.SH", ErrAnalysisIDRequired},
		{"no owner", "ar-1", "", KindStock, "600519.SH", ErrAnalysisOwnerRequired},
		{"bad kind", "ar-1", "owner-1", Kind("bond"), "600519.SH", ErrAnalysisKindInvalid},
		{"no subject", "ar-1", "owner-1", KindStock, "   ", ErrAnalysisSubjectRequired},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewAnalysisRun(tc.id, tc.own, tc.kind, tc.subj, 1, "fp", payload, true, now)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// 新产物从 queued 开始；revision 小于 1 时收敛到 1（新建路径可以容错，
// 读回路径不能，见 RehydrateAnalysisRun）。
func TestNewAnalysisRunDefaults(t *testing.T) {
	run := testRun(t, 0, Payload{})
	if run.Status() != RunQueued || run.Revision() != 1 {
		t.Fatalf("status/revision = %s/%d, want queued/1", run.Status(), run.Revision())
	}
	if run.StartedAt() != nil || run.FinishedAt() != nil {
		t.Fatalf("timestamps should be nil before execution")
	}
}

// Rehydrate 不纠正 revision：0 是坏数据，要原样暴露。
func TestRehydrateKeepsRevision(t *testing.T) {
	run := RehydrateAnalysisRun(
		NewAnalysisRunId("ar-1"), ddd.OwnerID("owner-1"), KindStock, "600519.SH",
		0, "fp", RunSucceeded, Payload{}, "", "", "", "", true, time.Now(), nil, nil,
	)
	if run.Revision() != 0 {
		t.Fatalf("revision = %d, want 0", run.Revision())
	}
}

// MarkRunning 只在 queued 时生效，succeeded 之后不会被改回 running。
func TestMarkRunningOnlyFromQueued(t *testing.T) {
	run := testRun(t, 1, Payload{})
	now := time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)
	run.MarkRunning(now)
	if run.Status() != RunRunning || run.StartedAt() == nil {
		t.Fatalf("status = %s, startedAt = %v", run.Status(), run.StartedAt())
	}
	run.MarkSucceeded("解读", "", "mc-1", "narrative-v1", now.Add(time.Minute))
	run.MarkRunning(now.Add(2 * time.Minute))
	if run.Status() != RunSucceeded {
		t.Fatalf("status = %s, want succeeded", run.Status())
	}
}

// 解读失败不改变状态：数字是主体，模型故障不该让一份算对的产物作废。
func TestMarkSucceededKeepsStatusOnNarrativeError(t *testing.T) {
	run := testRun(t, 1, Payload{})
	now := time.Now()
	run.MarkRunning(now)
	run.MarkSucceeded("", "narrative: no active chat model configured", "", "", now)

	if run.Status() != RunSucceeded {
		t.Fatalf("status = %s, want succeeded", run.Status())
	}
	if run.NarrativeErr() == "" {
		t.Fatalf("narrativeErr should carry the model failure")
	}
	if run.Narrative() != "" {
		t.Fatalf("narrative = %q, want empty", run.Narrative())
	}
	if run.FinishedAt() == nil {
		t.Fatalf("finishedAt should be set")
	}
}

// MarkFailed 清掉可能写了一半的解读，并把失败原因留在 narrativeErr。
func TestMarkFailed(t *testing.T) {
	run := testRun(t, 1, Payload{})
	run.MarkRunning(time.Now())
	run.MarkSucceeded("旧解读", "", "mc-1", "v1", time.Now())
	run.MarkFailed("指标准备失败", time.Now())

	if run.Status() != RunFailed {
		t.Fatalf("status = %s, want failed", run.Status())
	}
	if run.Narrative() != "" {
		t.Fatalf("narrative = %q, want empty", run.Narrative())
	}
	if run.NarrativeErr() != "指标准备失败" {
		t.Fatalf("narrativeErr = %q", run.NarrativeErr())
	}
}

// Payload 返回切片副本：调用方改它不能污染聚合内部状态。
func TestPayloadReturnsCopy(t *testing.T) {
	run := testRun(t, 1, NewStockPayload(sampleSeries(), "贵州茅台", "", ""))
	out := run.Payload()
	out.Points[0].Year = 1999
	out.Conclusions = nil

	if run.Payload().Points[0].Year != 2023 {
		t.Fatalf("内部点被外部修改污染了")
	}
	if len(run.Payload().Conclusions) == 0 {
		t.Fatalf("内部结论被外部修改污染了")
	}
}

// 指纹必须稳定：同一输入永远同一指纹，这是复用判定的前提。
func TestFingerprintStable(t *testing.T) {
	first, err := NewStockPayload(sampleSeries(), "贵州茅台", "SW.801120", "食品饮料").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	second, err := NewStockPayload(sampleSeries(), "贵州茅台", "SW.801120", "食品饮料").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	if first != second {
		t.Fatalf("两个相同内容的指纹不同：%s != %s", first, second)
	}
	if len(first) != 64 {
		t.Fatalf("指纹长度 = %d, want 64", len(first))
	}
}

// 数字变了，指纹必须跟着变——否则会复用一份旧数据。
func TestFingerprintChangesWithNumbers(t *testing.T) {
	base, err := NewStockPayload(sampleSeries(), "贵州茅台", "", "").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	changed := sampleSeries()
	changed.Points[1].Amounts["IS.REV.OPERATING"] = 2000.01
	other, err := NewStockPayload(changed, "贵州茅台", "", "").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	if base == other {
		t.Fatalf("数字变化后指纹没变")
	}
}

// 结论是产物的组成部分：毛利率从 40% 掉到 30% 必须进入结论，
// 也因此进入指纹——「同一份数字配两份不同结论」结构上不可能发生。
func TestNewStockPayloadFoldsConclusions(t *testing.T) {
	payload := NewStockPayload(sampleSeries(), "贵州茅台", "SW.801120", "食品饮料")

	if payload.FromYear != 2023 || payload.ToYear != 2024 || payload.Years() != 2 {
		t.Fatalf("years = %d-%d (%d)", payload.FromYear, payload.ToYear, payload.Years())
	}
	var found bool
	for _, conclusion := range payload.Conclusions {
		if conclusion.Code == "GM_CHANGE" {
			found = true
			if conclusion.Level != LevelWarn {
				t.Errorf("GM_CHANGE level = %s, want warn", conclusion.Level)
			}
		}
	}
	if !found {
		t.Fatalf("missing GM_CHANGE in %+v", payload.Conclusions)
	}
}

// 结论变化必须改变指纹：改动序列让结论消失，指纹应当不同。
func TestFingerprintCoversConclusions(t *testing.T) {
	withDrop, err := NewStockPayload(sampleSeries(), "贵州茅台", "", "").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	flat := sampleSeries()
	gm := 35.0
	flat.Points[1].Indicators["GM"] = IndicatorValue{Value: &gm, Status: IndicatorOK}
	withoutDrop, err := NewStockPayload(flat, "贵州茅台", "", "").Fingerprint()
	if err != nil {
		t.Fatalf("Fingerprint: %v", err)
	}
	if withDrop == withoutDrop {
		t.Fatalf("结论变化后指纹没变")
	}
}
