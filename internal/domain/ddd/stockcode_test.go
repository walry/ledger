package ddd

import "testing"

func TestParseStockCode(t *testing.T) {
	cases := []struct {
		raw    string
		want   string
		market string
	}{
		{"600519", "600519.SH", "SH"},
		{"600519.SH", "600519.SH", "SH"},
		{"600519.XSHG", "600519.SH", "SH"},
		{"sh600519", "600519.SH", "SH"},
		{" 600519.sh ", "600519.SH", "SH"},
		{"688981.SH", "688981.SH", "SH"},
		{"000001", "000001.SZ", "SZ"},
		{"300750.sz", "300750.SZ", "SZ"},
		{"SZ000001", "000001.SZ", "SZ"},
		{"200002", "200002.SZ", "SZ"},
		{"430047", "430047.BJ", "BJ"},
		{"bj830799", "830799.BJ", "BJ"},
		{"920002", "920002.BJ", "BJ"},
		{"900901", "900901.SH", "SH"},
	}
	for _, c := range cases {
		got, err := ParseStockCode(c.raw)
		if err != nil {
			t.Fatalf("ParseStockCode(%q): unexpected error: %v", c.raw, err)
		}
		if got.String() != c.want {
			t.Errorf("ParseStockCode(%q) = %q, want %q", c.raw, got.String(), c.want)
		}
		if got.Market() != c.market {
			t.Errorf("ParseStockCode(%q).Market() = %q, want %q", c.raw, got.Market(), c.market)
		}
	}
}

func TestParseStockCodeRejects(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"60051",     // 5 位
		"6005190",   // 7 位
		"60051A",    // 非数字
		"600519.SZ", // 后缀与代码段冲突
		"600519.XX", // 未知后缀
		"600519.SH.1",
		"510300", // 5 开头的基金，不在 A 股股票代码段内
		"100001",
		"sh",
		"ABC600519",
	}
	for _, raw := range cases {
		if got, err := ParseStockCode(raw); err == nil {
			t.Errorf("ParseStockCode(%q) = %q, want error", raw, got.String())
		}
	}
}

func TestStockCodeZero(t *testing.T) {
	var zero StockCode
	if !zero.IsZero() {
		t.Fatal("zero value should be zero")
	}
	if zero.String() != "" {
		t.Fatalf("zero value String() = %q, want empty", zero.String())
	}
	code, err := ParseStockCode("600519")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := ParseStockCode("sh600519")
	if !code.Equal(again) {
		t.Fatalf("%q and %q should be equal", code.String(), again.String())
	}
}
