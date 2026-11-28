package documentreader

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
)

// ErrBlockedURL 表示链接被 SSRF 防护拒绝（非公网可达目标、非法 scheme、
// 带认证信息等）。调用方可用 errors.Is 判定并与抓取失败区分。
var ErrBlockedURL = errors.New("documentreader: url is not allowed")

// maxRedirects 限制重定向跳数：每一跳都会重新做一次目标校验。
const maxRedirects = 5

// deniedIPv4Prefixes 是 netip 的 IsPrivate / IsLinkLocal* / IsMulticast
// 没有覆盖、但同样不可公网访问的保留段。链路本地区段（169.254.0.0/16、
// fe80::/10，含 169.254.169.254 云元数据）由 IsLinkLocalUnicast 负责。
var deniedIPv4Prefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // 本网络
	netip.MustParsePrefix("100.64.0.0/10"), // 运营商级 NAT，常用于内网穿透
	netip.MustParsePrefix("192.0.0.0/24"),  // IETF 协议分配
	netip.MustParsePrefix("198.18.0.0/15"), // 基准测试
	netip.MustParsePrefix("240.0.0.0/4"),   // 保留（含 255.255.255.255）
}

// urlGuard 是 SSRF 防护策略：只允许访问公网可达的 http/https 目标。
//
// 校验发生在三层，任何一层都不能省：
//  1. URL 层：scheme、主机名、认证信息；
//  2. 解析层：解析出的每个 IP 都必须公网可达，可尽早给出可读错误；
//  3. 连接层：Dialer.Control 在 TCP 建连前拿到真正要连的 IP 再校验一次，
//     从而挡住「先解析成公网 IP、建连时再换成内网 IP」的 DNS rebinding。
type urlGuard struct {
	// allowLoopback 仅用于测试访问本机 httptest 服务，生产路径永远为 false。
	allowLoopback bool
	resolver      *net.Resolver
}

// validateURL 做 URL 层与解析层校验。
func (g urlGuard) validateURL(ctx context.Context, target *url.URL) error {
	if target.Scheme != "http" && target.Scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme %q", ErrBlockedURL, target.Scheme)
	}
	if target.User != nil {
		return fmt.Errorf("%w: credentials in url are not allowed", ErrBlockedURL)
	}
	host := strings.TrimSpace(target.Hostname())
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrBlockedURL)
	}
	return g.checkHost(ctx, host)
}

// checkHost 校验主机名：IP 字面量直接判定，域名先解析再逐个判定。
func (g urlGuard) checkHost(ctx context.Context, host string) error {
	if ip, err := netip.ParseAddr(host); err == nil {
		return g.checkIP(ip)
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return fmt.Errorf("%w: host %q is local", ErrBlockedURL, host)
	}

	resolver := g.resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	addrs, err := resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("documentreader: resolve %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("%w: host %q resolves to no address", ErrBlockedURL, host)
	}
	for _, addr := range addrs {
		if err := g.checkIP(addr); err != nil {
			return fmt.Errorf("host %q: %w", host, err)
		}
	}
	return nil
}

// validateAddr 是连接层校验：address 形如 1.2.3.4:443。
func (g urlGuard) validateAddr(_, address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: unexpected dial address %q", ErrBlockedURL, address)
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: dial address %q is not an ip", ErrBlockedURL, address)
	}
	return g.checkIP(ip)
}

// checkIP 判定单个 IP 是否允许访问。
func (g urlGuard) checkIP(ip netip.Addr) error {
	if !ip.IsValid() {
		return fmt.Errorf("%w: invalid ip", ErrBlockedURL)
	}
	ip = ip.Unmap() // ::ffff:127.0.0.1 之类的映射地址按 IPv4 判定
	if ip.IsLoopback() {
		if g.allowLoopback {
			return nil
		}
		return fmt.Errorf("%w: loopback address %s", ErrBlockedURL, ip)
	}
	if isDeniedIP(ip) {
		return fmt.Errorf("%w: address %s is not publicly routable", ErrBlockedURL, ip)
	}
	return nil
}

func isDeniedIP(ip netip.Addr) bool {
	switch {
	case ip.IsUnspecified(), ip.IsPrivate(), ip.IsMulticast(), ip.IsInterfaceLocalMulticast():
		return true
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast():
		return true
	}
	if ip.Is4() {
		for _, prefix := range deniedIPv4Prefixes {
			if prefix.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// controlFunc 适配 net.Dialer.Control 的签名（其 RawConn 参数在本策略中不使用）。
func (g urlGuard) controlFunc() func(network, address string, _ syscall.RawConn) error {
	return func(network, address string, _ syscall.RawConn) error {
		return g.validateAddr(network, address)
	}
}

// checkRedirect 逐跳校验重定向目标，并限制跳数。
func (g urlGuard) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("%w: too many redirects (%d)", ErrBlockedURL, len(via))
	}
	return g.validateURL(req.Context(), req.URL)
}
