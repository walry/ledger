package documentreader

import (
	"context"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	knowledge "github.com/walry/ledger/internal/domain/knowledge"
)

// maxURLBytes 限制单次抓取的响应体大小，避免一个链接拖垮进程。
const maxURLBytes = 10 << 20

// urlTimeout 是单次抓取的总超时（含重定向与读体）。
const urlTimeout = 30 * time.Second

// URLReader 抓取外部链接并抽成纯文本（来源类型 url，RefID 为链接）。
//
// 用户填写的链接不可信，因此每次抓取都经过 SSRF 防护（见 urlGuard）：
// 只允许公网可达的 http/https 目标，内网、环回、云元数据等地址一律拒绝。
//
// 只做最小可用的 HTML 转文本：去掉脚本/样式，块级标签换行，其余标签剔除，
// 再还原实体。假定页面为 UTF-8；其它编码得不到正确的中文文本。
type URLReader struct {
	client httpClient
	guard  urlGuard
}

// httpClient 是 URLReader 需要的最小 HTTP 能力，便于测试替换。
type httpClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// NewURLReader 创建带 SSRF 防护的链接读取器。
func NewURLReader() *URLReader {
	guard := urlGuard{}
	return &URLReader{client: newGuardedHTTPClient(guard), guard: guard}
}

// newURLReaderWithGuard 用指定策略创建读取器，仅测试需要放行本机地址时使用。
func newURLReaderWithGuard(guard urlGuard) *URLReader {
	return &URLReader{client: newGuardedHTTPClient(guard), guard: guard}
}

// newGuardedHTTPClient 组装带防护的客户端：连接层校验 + 逐跳重定向校验。
func newGuardedHTTPClient(guard urlGuard) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: guard.controlFunc(),
	}
	transport := &http.Transport{
		// 显式不用环境代理：代理会绕过连接层校验，等于把内网访问权交出去。
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Timeout:       urlTimeout,
		Transport:     transport,
		CheckRedirect: guard.checkRedirect,
	}
}

// Kind 返回支持的来源类型。
func (r *URLReader) Kind() knowledge.SourceKind { return knowledge.SourceURL }

// Read 抓取链接并返回纯文本。
func (r *URLReader) Read(ctx context.Context, ref knowledge.SourceRef) (string, error) {
	raw := strings.TrimSpace(ref.RefID)
	target, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("documentreader: invalid url %q: %w", raw, err)
	}
	if err := r.guard.validateURL(ctx, target); err != nil {
		return "", fmt.Errorf("documentreader: url %q: %w", raw, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", fmt.Errorf("documentreader: build request: %w", err)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("documentreader: fetch %s: %w", raw, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("documentreader: fetch %s: unexpected status %d", raw, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxURLBytes+1))
	if err != nil {
		return "", fmt.Errorf("documentreader: read %s: %w", raw, err)
	}
	if len(body) > maxURLBytes {
		return "", fmt.Errorf("documentreader: %s exceeds %d bytes", raw, maxURLBytes)
	}

	text := string(body)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "html") {
		text = htmlToText(text)
	}
	return strings.TrimSpace(text), nil
}

var (
	htmlDroppedBlocks = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?<[/](script|style|noscript)>`)
	htmlBlockTags     = regexp.MustCompile(`(?i)<[/]?(p|div|br|li|tr|td|th|h[1-6]|section|article|header|footer|nav|table|ul|ol|pre|blockquote)[^>]*>`)
	htmlAnyTag        = regexp.MustCompile(`(?s)<[^>]*>`)
	inlineSpaces      = regexp.MustCompile(`[ \t\x{00a0}]+`)
)

// htmlToText 把 HTML 片段转成按行组织的纯文本。
func htmlToText(raw string) string {
	text := htmlDroppedBlocks.ReplaceAllString(raw, " ")
	text = htmlBlockTags.ReplaceAllString(text, "\n")
	text = htmlAnyTag.ReplaceAllString(text, " ")
	text = html.UnescapeString(text)

	lines := make([]string, 0, 64)
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(inlineSpaces.ReplaceAllString(line, " ")); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return strings.Join(lines, "\n")
}
