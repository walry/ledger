package report

import "testing"

// 指纹只认内容：同样的字节无论叫什么名字都是同一份文档。
func TestChecksumIgnoresFilenameAndOrder(t *testing.T) {
	a := Checksum([]byte("%PDF-1.7 资产负债表"))
	b := Checksum([]byte("%PDF-1.7 资产负债表"))
	if a == "" || a != b {
		t.Fatalf("same content must hash equally: %q vs %q", a, b)
	}
	if len(a) != 64 {
		t.Fatalf("expected 64 hex chars for sha256, got %d (%q)", len(a), a)
	}
	if c := Checksum([]byte("%PDF-1.7 利润表")); c == a {
		t.Fatal("different content must not collide")
	}
}

// 空内容没有指纹：去重要靠它判定「无法比较」，不能拿 sha256("") 当一份文档的身份。
func TestChecksumOfEmptyContentIsEmpty(t *testing.T) {
	if got := Checksum(nil); got != "" {
		t.Fatalf("checksum of empty content = %q, want empty", got)
	}
	if got := Checksum([]byte{}); got != "" {
		t.Fatalf("checksum of zero-length content = %q, want empty", got)
	}
}
