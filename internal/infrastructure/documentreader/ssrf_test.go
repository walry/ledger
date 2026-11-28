package documentreader

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	knowledge "github.com/walry/ledger/internal/domain/knowledge"
)

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return parsed
}

func TestGuardRejectsNonPublicTargets(t *testing.T) {
	guard := urlGuard{}
	cases := []string{
		"http://127.0.0.1/admin",         // 环回
		"http://localhost:8080/",         // 本机名
		"http://[::1]/",                  // IPv6 环回
		"http://10.1.2.3/",               // 内网
		"http://192.168.1.1/",            // 内网
		"http://172.16.5.4/",             // 内网
		"http://169.254.169.254/latest/", // 云元数据
		"http://100.64.0.1/",             // CGNAT
		"http://0.0.0.0/",                // 未指定
		"http://[fd00::1]/",              // IPv6 ULA
		"http://[::ffff:127.0.0.1]/",     // IPv4-mapped 环回
		"http://224.0.0.1/",              // 组播
		"ftp://example.com/doc",          // 非 http(s)
		"file:///etc/passwd",             // 本地文件
		"http://user:pass@example.com/",  // 带认证信息
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			err := guard.validateURL(context.Background(), mustParseURL(t, raw))
			if !errors.Is(err, ErrBlockedURL) {
				t.Fatalf("expected blocked, got %v", err)
			}
		})
	}
}

func TestGuardAllowsPublicTarget(t *testing.T) {
	guard := urlGuard{}
	if err := guard.checkIP(netip.MustParseAddr("8.8.8.8")); err != nil {
		t.Fatalf("public ip should pass: %v", err)
	}
	if err := guard.checkIP(netip.MustParseAddr("2606:4700::1111")); err != nil {
		t.Fatalf("public ipv6 should pass: %v", err)
	}
}

func TestGuardChecksResolvedAddressAtDialTime(t *testing.T) {
	// 连接层校验是挡住 DNS rebinding 的关键：真正要连的 IP 必须公网可达。
	guard := urlGuard{}
	if err := guard.validateAddr("tcp", "93.184.216.34:443"); err != nil {
		t.Fatalf("public dial address should pass: %v", err)
	}
	if err := guard.validateAddr("tcp", "127.0.0.1:80"); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected loopback dial address to be blocked, got %v", err)
	}
	if err := guard.validateAddr("tcp", "[::1]:80"); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected ipv6 loopback dial address to be blocked, got %v", err)
	}
	if err := guard.validateAddr("tcp", "no-port"); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected malformed address to be blocked, got %v", err)
	}
}

func TestURLReaderBlocksInternalTargetBeforeRequest(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
	}))
	defer server.Close()

	// 默认策略不放行环回：请求必须在发出前就被拦截。
	_, err := NewURLReader().Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: server.URL})
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected blocked url, got %v", err)
	}
	if hits != 0 {
		t.Fatalf("request must not reach the server, got %d hits", hits)
	}
}

func TestURLReaderFollowsAllowedRedirect(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<p>重定向后的正文</p>"))
	}))
	defer internal.Close()

	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, internal.URL, http.StatusFound)
	}))
	defer front.Close()

	text, err := newURLReaderWithGuard(urlGuard{allowLoopback: true}).
		Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: front.URL})
	if err != nil {
		t.Fatalf("redirect should be followed: %v", err)
	}
	if !strings.Contains(text, "重定向后的正文") {
		t.Fatalf("unexpected text %q", text)
	}
}

func TestURLReaderBlocksRedirectToInternalTarget(t *testing.T) {
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 跳到一个内网字面量地址：重定向校验必须先于建连拒绝它。
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer front.Close()

	_, err := newURLReaderWithGuard(urlGuard{allowLoopback: true}).
		Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: front.URL})
	if !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected redirect to be blocked, got %v", err)
	}
}

func TestGuardRedirectLimit(t *testing.T) {
	guard := urlGuard{allowLoopback: true}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if err := guard.checkRedirect(req, make([]*http.Request, maxRedirects)); !errors.Is(err, ErrBlockedURL) {
		t.Fatalf("expected too-many-redirects error, got %v", err)
	}
	if err := guard.checkRedirect(req, make([]*http.Request, 1)); err != nil {
		t.Fatalf("single hop should pass: %v", err)
	}
}
