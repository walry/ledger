package investor

import (
	"testing"
	"time"
)

var industryTestNow = time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)

// industrySection 造一个最小可用的行业横截面。
func industrySection() CrossSection {
	peers := []PeerSeries{
		peerWithROE("600001.SH", 2023, 10),
		peerWithROE("600001.SH", 2024, 12),
		peerWithROE("600002.SH", 2023, 20),
		peerWithROE("600002.SH", 2024, 22),
		peerWithROE("600003.SH", 2024, 26),
		peerWithROE("600004.SH", 2024, 28),
		peerWithROE("600005.SH", 2024, 30),
	}
	return BuildCrossSection(peers, "2024-12-31", []string{"ROE"})
}

func TestNewIndustryPayload(t *testing.T) {
	section := industrySection()
	payload := NewIndustryPayload(section, "801010", "农林牧渔", "consolidated")

	if payload.Kind != KindIndustry {
		t.Errorf("kind = %s, want %s", payload.Kind, KindIndustry)
	}
	if payload.Subject != "801010" || payload.IndustryCode != "801010" || payload.IndustryName != "农林牧渔" {
		t.Errorf("subject = %q/%q/%q", payload.Subject, payload.IndustryCode, payload.IndustryName)
	}
	if payload.CrossSection == nil || payload.CrossSection.SampleSize != 5 {
		t.Fatalf("crossSection = %+v, want 5 samples", payload.CrossSection)
	}
	if payload.FromYear != 2023 || payload.ToYear != 2024 {
		t.Errorf("years = %d-%d, want 2023-2024 from trend", payload.FromYear, payload.ToYear)
	}
	if payload.Years() != 2 {
		t.Errorf("years() = %d, want 2", payload.Years())
	}
	if len(payload.Warnings) != len(section.Warnings) {
		t.Errorf("warnings = %+v, want copy of %+v", payload.Warnings, section.Warnings)
	}
}

func TestIndustryPayloadWithoutTrendUsesSectionYear(t *testing.T) {
	peers := make([]PeerSeries, 0, 5)
	for i, code := range []string{"A", "B", "C", "D", "E"} {
		peers = append(peers, peerWithROE(code, 2024, float64(i)))
	}
	payload := NewIndustryPayload(BuildCrossSection(peers, "2024-12-31", []string{"ROE"}),
		"801010", "农林牧渔", "consolidated")
	if payload.FromYear != 2024 || payload.ToYear != 2024 {
		t.Errorf("years = %d-%d, want 2024-2024", payload.FromYear, payload.ToYear)
	}
}

func TestIndustryPayloadIsNotEmptyWhenSamplesExist(t *testing.T) {
	payload := NewIndustryPayload(industrySection(), "801010", "农林牧渔", "consolidated")
	if payload.IsEmpty() {
		t.Fatal("industry payload with samples reported as empty")
	}
	if !NewIndustryPayload(CrossSection{}, "801010", "农林牧渔", "consolidated").IsEmpty() {
		t.Fatal("industry payload without samples reported as non-empty")
	}
}

// 指纹必须覆盖横截面：样本或名次一变，指纹就变。
func TestIndustryPayloadFingerprintCoversCrossSection(t *testing.T) {
	first := NewIndustryPayload(industrySection(), "801010", "农林牧渔", "consolidated")
	firstPrint, err := first.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if len(firstPrint) != 64 {
		t.Errorf("fingerprint = %q, want 64 hex chars", firstPrint)
	}

	again, err := NewIndustryPayload(industrySection(), "801010", "农林牧渔", "consolidated").Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if again != firstPrint {
		t.Fatalf("fingerprint unstable: %s vs %s", firstPrint, again)
	}

	changed := industrySection()
	changed.Samples[0].Indicators["ROE"] = 99
	other, err := NewIndustryPayload(changed, "801010", "农林牧渔", "consolidated").Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint: %v", err)
	}
	if other == firstPrint {
		t.Error("fingerprint ignored a changed sample")
	}
}

// Payload() 必须隔离聚合内部状态，包括 CrossSection 里的 map。
func TestAnalysisRunPayloadClonesCrossSection(t *testing.T) {
	payload := NewIndustryPayload(industrySection(), "801010", "农林牧渔", "consolidated")
	run, err := NewAnalysisRun(
		NewAnalysisRunId("run-1"), "owner-1", KindIndustry, "801010", 1,
		"fp", payload, false, industryTestNow,
	)
	if err != nil {
		t.Fatalf("new run: %v", err)
	}
	got := run.Payload()
	if got.CrossSection == nil {
		t.Fatal("cross section is nil")
	}
	got.CrossSection.Samples[0].Indicators["ROE"] = 12345
	got.CrossSection.Trend[0].Medians["ROE"] = 12345

	fresh := run.Payload()
	if fresh.CrossSection.Samples[0].Indicators["ROE"] == 12345 {
		t.Error("mutating returned samples changed the aggregate")
	}
	if fresh.CrossSection.Trend[0].Medians["ROE"] == 12345 {
		t.Error("mutating returned trend changed the aggregate")
	}
}
