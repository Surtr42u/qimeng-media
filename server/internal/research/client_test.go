package research

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// mustNewClient 构造测试客户端，失败即终止当前用例。
func mustNewClient(t *testing.T, opts ClientOptions) *Client {
	t.Helper()
	client, err := NewClient(opts)
	if err != nil {
		t.Fatalf("NewClient 报错: %v", err)
	}
	return client
}

// trustTestTLS 让客户端信任 httptest.NewTLSServer 的本地自签测试证书，
// 保持完整 TLS 域名校验证书链，不使用 InsecureSkipVerify。
func trustTestTLS(t *testing.T, client *Client, upstream *httptest.Server) {
	t.Helper()
	clientTr, ok := client.http.Transport.(*http.Transport)
	if !ok {
		t.Fatal("client Transport 不是 *http.Transport")
	}
	upTr, ok := upstream.Client().Transport.(*http.Transport)
	if !ok || upTr.TLSClientConfig == nil {
		t.Fatal("upstream 缺少 TLSClientConfig")
	}
	clientTr.TLSClientConfig = upTr.TLSClientConfig.Clone()
}

// pipeTunnel 在两条 TCP 连接间双向转发并在任一端结束时半关闭对端。
func pipeTunnel(clientConn net.Conn, clientReader io.Reader, upConn net.Conn) {
	deadline := time.Now().Add(5 * time.Second)
	_ = clientConn.SetDeadline(deadline)
	_ = upConn.SetDeadline(deadline)
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upConn, clientReader)
		if tc, ok := upConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, upConn)
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}

type stubProxyRecorder struct {
	addr  string
	hits  atomic.Int32
	mu    sync.Mutex
	hosts []string
}

func (r *stubProxyRecorder) recordHost(h string) {
	r.mu.Lock()
	r.hosts = append(r.hosts, h)
	r.mu.Unlock()
}

func (r *stubProxyRecorder) recordedHosts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.hosts))
	copy(out, r.hosts)
	return out
}

// startStubConnectProxy 启动本地 HTTP CONNECT 代理桩，所有隧道连向 targetAddr。
// requiredAuth 非空时严格校验 Proxy-Authorization 头，否则回 407。
func startStubConnectProxy(t *testing.T, targetAddr, requiredAuth string) *stubProxyRecorder {
	t.Helper()
	rec := &stubProxyRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.hits.Add(1)
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT supported", http.StatusMethodNotAllowed)
			return
		}
		rec.recordHost(r.Host)
		if requiredAuth != "" && r.Header.Get("Proxy-Authorization") != requiredAuth {
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		upConn, err := net.DialTimeout("tcp", targetAddr, 2*time.Second)
		if err != nil {
			http.Error(w, "dial failed", http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			_ = upConn.Close()
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		clientConn, bufRW, err := hj.Hijack()
		if err != nil {
			_ = upConn.Close()
			return
		}
		defer func() {
			_ = clientConn.Close()
			_ = upConn.Close()
		}()
		if _, err := io.WriteString(clientConn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
			return
		}
		pipeTunnel(clientConn, bufRW, upConn)
	}))
	t.Cleanup(srv.Close)
	rec.addr = srv.Listener.Addr().String()
	return rec
}

// startStubSOCKS5Proxy 启动最小本地 SOCKS5 桩（仅接受无认证 + FQDN 域名 CONNECT），
// 验证客户端把域名原样发给代理而不做本机 DNS 解析。
func startStubSOCKS5Proxy(t *testing.T, targetAddr string) *stubProxyRecorder {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听本地 SOCKS5 桩失败: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	rec := &stubProxyRecorder{addr: ln.Addr().String()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			rec.hits.Add(1)
			go handleStubSOCKS5Conn(conn, targetAddr, rec)
		}
	}()
	return rec
}

func handleStubSOCKS5Conn(conn net.Conn, targetAddr string, rec *stubProxyRecorder) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var greet [2]byte
	if _, err := io.ReadFull(conn, greet[:]); err != nil || greet[0] != 0x05 {
		return
	}
	methods := make([]byte, int(greet[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	var reqHdr [4]byte
	// reqHdr[3]==0x03 锁定 FQDN 域名模式（非本地解析的 IP）。
	if _, err := io.ReadFull(conn, reqHdr[:]); err != nil || reqHdr[0] != 0x05 || reqHdr[1] != 0x01 || reqHdr[3] != 0x03 {
		return
	}
	var lenBuf [1]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return
	}
	rest := make([]byte, int(lenBuf[0])+2)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return
	}
	domain := string(rest[:lenBuf[0]])
	port := int(rest[lenBuf[0]])<<8 | int(rest[lenBuf[0]+1])
	rec.recordHost(fmt.Sprintf("%s:%d", domain, port))
	upConn, err := net.DialTimeout("tcp", targetAddr, 2*time.Second)
	if err != nil {
		return
	}
	defer func() { _ = upConn.Close() }()
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	pipeTunnel(conn, conn, upConn)
}

// TestClientRejectsForeignHost 锁定主机白名单：URL 由 provider 固定拼装，
// 任何非白名单主机（含被篡改的基地址）都必须被拒绝。
func TestClientRejectsForeignHost(t *testing.T) {
	client := mustNewClient(t, ClientOptions{AllowedHosts: []string{"api.example.com"}})
	_, err := client.Fetch(context.Background(), Request{URL: "https://evil.example.org/x"})
	if err == nil {
		t.Fatal("非白名单主机应被拒绝")
	}
	var fetcherr *FetchError
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchHostNotAllowed {
		t.Fatalf("错误类别 = %v, 期望 FetchHostNotAllowed", err)
	}
}

// TestClientRejectsPlainHTTPForPublicHosts：生产形态只允许 https；http 只有
// 测试回环开口（AllowLoopback + 127.0.0.1 字面量）。
func TestClientRejectsPlainHTTPForPublicHosts(t *testing.T) {
	client := mustNewClient(t, ClientOptions{AllowedHosts: []string{"api.example.com"}})
	_, err := client.Fetch(context.Background(), Request{URL: "http://api.example.com/x"})
	var fetcherr *FetchError
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchInvalidURL {
		t.Fatalf("错误类别 = %v, 期望 FetchInvalidURL", err)
	}
}

// TestClientRejectsUserinfo：带凭据的 URL 会把账号密码送进上游，直接拒绝。
func TestClientRejectsUserinfo(t *testing.T) {
	client := mustNewClient(t, ClientOptions{AllowedHosts: []string{"api.example.com"}})
	_, err := client.Fetch(context.Background(), Request{URL: "https://user:pass@api.example.com/x"})
	var fetcherr *FetchError
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchInvalidURL {
		t.Fatalf("错误类别 = %v, 期望 FetchInvalidURL", err)
	}
}

// TestClientDirectModeBlocksFakeIPAndIgnoresEnvProxy：未配置显式代理时，
// 100% 保持原直连公网 IP 校验（拦截 198.18.x.x fake-IP / 私网 / 回环），且忽略环境代理。
func TestClientDirectModeBlocksFakeIPAndIgnoresEnvProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")

	for _, ip := range []string{"198.18.1.1", "127.0.0.1", "10.0.0.1"} {
		client := mustNewClient(t, ClientOptions{AllowedHosts: []string{ip}})
		_, err := client.Fetch(context.Background(), Request{URL: "https://" + ip + "/probe"})
		var fetcherr *FetchError
		if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchBlockedAddress {
			t.Errorf("直连 %s 错误 = %v, 期望 FetchBlockedAddress", ip, err)
		}
	}
}

// TestClientDoesNotFollowRedirect：上游把请求重定向到别处（含内网）必须失败，
// 且只发一次请求。
func TestClientDoesNotFollowRedirect(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "http://127.0.0.1:9/elsewhere", http.StatusFound)
	}))
	defer server.Close()
	client := mustNewClient(t, ClientOptions{AllowedHosts: []string{"127.0.0.1"}, AllowLoopback: true})
	if _, err := client.Fetch(context.Background(), Request{URL: server.URL + "/x"}); err == nil {
		t.Fatal("重定向应返回错误而不是跟随")
	}
	if hits != 1 {
		t.Fatalf("上游被请求 %d 次, 期望 1 次（不跟随重定向）", hits)
	}
}

// TestClientTimeoutAndSizeLimit：超时与响应超限必须分类为 FetchTimeout /
// FetchTooLarge，且不把正文带进错误消息。
func TestClientTimeoutAndSizeLimit(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(150 * time.Millisecond):
		}
		_, _ = w.Write([]byte("late"))
	}))
	defer slow.Close()
	client := mustNewClient(t, ClientOptions{AllowedHosts: []string{"127.0.0.1"}, AllowLoopback: true, Timeout: 30 * time.Millisecond})
	_, err := client.Fetch(context.Background(), Request{URL: slow.URL + "/x"})
	var fetcherr *FetchError
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchTimeout {
		t.Fatalf("错误 = %v, 期望 FetchTimeout", err)
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("0123456789abcdef"))
	}))
	defer big.Close()
	limited := mustNewClient(t, ClientOptions{AllowedHosts: []string{"127.0.0.1"}, AllowLoopback: true, MaxBytes: 8})
	_, err = limited.Fetch(context.Background(), Request{URL: big.URL + "/x"})
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchTooLarge {
		t.Fatalf("错误 = %v, 期望 FetchTooLarge", err)
	}
}

// TestNewClientRejectsInvalidProxyURL：构造期对非法代理 URL 严格 fail-closed，
// 且错误信息绝不泄露 URL 中的凭据明文。
func TestNewClientRejectsInvalidProxyURL(t *testing.T) {
	cases := []string{
		"ftp://127.0.0.1:7890",
		"http://",
		"http://:7890",
		"http://127.0.0.1",
		"http://127.0.0.1:7890/path",
		"http://127.0.0.1:7890?a=1",
		"http://127.0.0.1:7890#frag",
		"http://proxy-user:synthetic-secret-xyz@bad host:7890",
	}
	for _, raw := range cases {
		_, err := NewClient(ClientOptions{AllowedHosts: []string{"api.example.com"}, ProxyURL: raw})
		if err == nil {
			t.Errorf("非法代理 %q 应在构造期报错", raw)
			continue
		}
		if strings.Contains(err.Error(), "synthetic-secret-xyz") || strings.Contains(err.Error(), "proxy-user") {
			t.Errorf("代理构造错误泄露凭据: %v", err)
		}
	}
}

// TestClientExplicitHTTPConnectProxySuccess：配置本地 stub HTTP CONNECT 代理后，
// 白名单域名经代理完成真实 TLS 请求（无需本机 DNS 可达），凭据自动透传且对外脱敏。
func TestClientExplicitHTTPConnectProxySuccess(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()

	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("proxy-user:synthetic-secret-xyz"))
	proxy := startStubConnectProxy(t, upstream.Listener.Addr().String(), wantAuth)
	client := mustNewClient(t, ClientOptions{
		AllowedHosts: []string{"api.example.com"},
		ProxyURL:     "http://proxy-user:synthetic-secret-xyz@" + proxy.addr,
	})
	trustTestTLS(t, client, upstream)

	if got := client.ProxyRedacted(); got != "http://"+proxy.addr {
		t.Fatalf("ProxyRedacted() = %q, 期望 %q", got, "http://"+proxy.addr)
	}
	resp, err := client.Fetch(context.Background(), Request{URL: "https://api.example.com/v1/ok"})
	if err != nil {
		t.Fatalf("经显式 CONNECT 代理请求失败: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("响应 = %d %q, 期望 200 {\"ok\":true}", resp.StatusCode, string(resp.Body))
	}
	hosts := proxy.recordedHosts()
	if len(hosts) != 1 || hosts[0] != "api.example.com:443" {
		t.Fatalf("代理收到的 CONNECT 目标 = %v, 期望 [api.example.com:443]", hosts)
	}
}

// TestClientExplicitSOCKS5ProxyForwardsDomain：socks5 与 socks5h 均把目标域名
// 直接交由代理远端解析（FQDN 模式），不触发本机 fake-IP 校验。
func TestClientExplicitSOCKS5ProxyForwardsDomain(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "socks-ok")
	}))
	defer upstream.Close()

	for _, scheme := range []string{"socks5", "socks5h"} {
		proxy := startStubSOCKS5Proxy(t, upstream.Listener.Addr().String())
		client := mustNewClient(t, ClientOptions{
			AllowedHosts: []string{"api.example.com"},
			ProxyURL:     scheme + "://" + proxy.addr,
		})
		trustTestTLS(t, client, upstream)

		resp, err := client.Fetch(context.Background(), Request{URL: "https://api.example.com/ok"})
		if err != nil {
			t.Fatalf("%s 代理请求失败: %v", scheme, err)
		}
		if resp.StatusCode != http.StatusOK || string(resp.Body) != "socks-ok" {
			t.Fatalf("%s 响应 = %d %q", scheme, resp.StatusCode, string(resp.Body))
		}
		hosts := proxy.recordedHosts()
		if len(hosts) != 1 || hosts[0] != "api.example.com:443" {
			t.Fatalf("%s 代理收到的 FQDN = %v, 期望 [api.example.com:443]", scheme, hosts)
		}
	}
}

// TestClientExplicitProxyFailClosedNeverDirect：代理端口已关闭、CONNECT 被拒或
// 拨号目标漂移时严格 fail-closed，直连上游桩必须收到 0 次请求且错误不含代理凭据。
func TestClientExplicitProxyFailClosedNeverDirect(t *testing.T) {
	var directHits atomic.Int32
	directStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		_, _ = io.WriteString(w, "direct-should-not-happen")
	}))
	defer directStub.Close()

	// 申请临时端口后立即关闭，模拟不可达代理。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配临时端口失败: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	client := mustNewClient(t, ClientOptions{
		AllowedHosts:  []string{"127.0.0.1"},
		AllowLoopback: true,
		ProxyURL:      "http://proxy-user:synthetic-secret-xyz@" + closedAddr,
	})
	_, err = client.Fetch(context.Background(), Request{URL: directStub.URL + "/probe"})
	var fetcherr *FetchError
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchProxyUnavailable {
		t.Fatalf("关闭代理时错误 = %v, 期望 FetchProxyUnavailable", err)
	}
	if strings.Contains(err.Error(), "synthetic-secret-xyz") || strings.Contains(err.Error(), "proxy-user") {
		t.Fatalf("代理不可达错误泄露凭据: %v", err)
	}
	if directHits.Load() != 0 {
		t.Fatalf("代理不可用时直连桩收到 %d 次请求, 期望 0 次", directHits.Load())
	}

	// 双保险校验：即使拨号器被传入非代理目标地址，也必须拒绝而绝不直连。
	if _, derr := client.dialProxyContext(context.Background(), "tcp", directStub.Listener.Addr().String()); !errors.As(derr, &fetcherr) || fetcherr.Kind != FetchProxyUnavailable {
		t.Fatalf("非代理拨号目标错误 = %v, 期望 FetchProxyUnavailable", derr)
	}
	if directHits.Load() != 0 {
		t.Fatalf("旁路拨号后直连桩收到 %d 次请求, 期望 0 次", directHits.Load())
	}

	// 代理拒绝 CONNECT（如 407 鉴权失败）同样 fail-closed 且不泄露凭据。
	rejectProxy := startStubConnectProxy(t, directStub.Listener.Addr().String(), "Basic wrong-expected")
	authFailClient := mustNewClient(t, ClientOptions{
		AllowedHosts: []string{"api.example.com"},
		ProxyURL:     "http://proxy-user:synthetic-secret-xyz@" + rejectProxy.addr,
	})
	_, err = authFailClient.Fetch(context.Background(), Request{URL: "https://api.example.com/probe"})
	if !errors.As(err, &fetcherr) || fetcherr.Kind != FetchProxyUnavailable {
		t.Fatalf("代理 407 拒绝时错误 = %v, 期望 FetchProxyUnavailable", err)
	}
	if strings.Contains(err.Error(), "synthetic-secret-xyz") || strings.Contains(err.Error(), "proxy-user") {
		t.Fatalf("代理 407 错误泄露凭据: %v", err)
	}
}

// TestClientExplicitProxyEnforcesSecurityInvariants：代理模式下仍 100% 强制执行
// 域名白名单、HTTPS-only、禁重定向、响应大小硬上限与超时。
func TestClientExplicitProxyEnforcesSecurityInvariants(t *testing.T) {
	var redirectHits atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			redirectHits.Add(1)
			http.Redirect(w, r, "https://api.example.com/after", http.StatusFound)
		case "/big":
			_, _ = io.WriteString(w, "0123456789abcdef")
		case "/slow":
			select {
			case <-r.Context().Done():
			case <-time.After(600 * time.Millisecond):
			}
			_, _ = io.WriteString(w, "late")
		default:
			_, _ = io.WriteString(w, "ok")
		}
	}))
	defer upstream.Close()

	proxy := startStubConnectProxy(t, upstream.Listener.Addr().String(), "")
	client := mustNewClient(t, ClientOptions{
		AllowedHosts: []string{"api.example.com"},
		ProxyURL:     "http://" + proxy.addr,
		MaxBytes:     8,
	})
	trustTestTLS(t, client, upstream)

	// 1) 非白名单域名与非 https 在发往代理前即被拒绝（代理 0 次命中）。
	var fetcherr *FetchError
	if _, err := client.Fetch(context.Background(), Request{URL: "https://evil.example.org/x"}); !errors.As(err, &fetcherr) || fetcherr.Kind != FetchHostNotAllowed {
		t.Fatalf("非白名单错误 = %v, 期望 FetchHostNotAllowed", err)
	}
	if _, err := client.Fetch(context.Background(), Request{URL: "http://api.example.com/x"}); !errors.As(err, &fetcherr) || fetcherr.Kind != FetchInvalidURL {
		t.Fatalf("非 https 错误 = %v, 期望 FetchInvalidURL", err)
	}
	if proxy.hits.Load() != 0 {
		t.Fatalf("白名单/https 拦截前不应连接代理，实际命中 %d 次", proxy.hits.Load())
	}

	// 2) 302 重定向在代理模式下仍禁止跟随。
	if _, err := client.Fetch(context.Background(), Request{URL: "https://api.example.com/redirect"}); err == nil {
		t.Fatal("代理模式下重定向应返回错误")
	}
	if redirectHits.Load() != 1 {
		t.Fatalf("重定向请求次数 = %d, 期望 1", redirectHits.Load())
	}

	// 3) 响应超字节上限仍返回 FetchTooLarge。
	if _, err := client.Fetch(context.Background(), Request{URL: "https://api.example.com/big"}); !errors.As(err, &fetcherr) || fetcherr.Kind != FetchTooLarge {
		t.Fatalf("超限响应错误 = %v, 期望 FetchTooLarge", err)
	}

	// 4) 独立短超时客户端验证超时分类（为本地 TLS 握手留足余量，避免 -race 偶发抖动）。
	slowClient := mustNewClient(t, ClientOptions{
		AllowedHosts: []string{"api.example.com"},
		ProxyURL:     "http://" + proxy.addr,
		Timeout:      120 * time.Millisecond,
	})
	trustTestTLS(t, slowClient, upstream)
	if _, err := slowClient.Fetch(context.Background(), Request{URL: "https://api.example.com/slow"}); !errors.As(err, &fetcherr) || fetcherr.Kind != FetchTimeout {
		t.Fatalf("慢响应错误 = %v, 期望 FetchTimeout", err)
	}
}

// TestClassifyStatus 锁定上游状态到结果状态的映射（provider 共用口径）。
func TestClassifyStatus(t *testing.T) {
	cases := map[int]Status{
		200: StatusOk,
		204: StatusOk,
		404: StatusNotFound,
		410: StatusNotFound,
		401: StatusBlocked,
		403: StatusBlocked,
		451: StatusBlocked,
		429: StatusRateLimited,
		500: StatusProviderUnavailable,
		502: StatusProviderUnavailable,
		503: StatusProviderUnavailable,
	}
	for code, want := range cases {
		got, _ := classifyStatus(code)
		if got != want {
			t.Errorf("classifyStatus(%d) = %q, 期望 %q", code, got, want)
		}
	}
}

// TestUnavailableClassification：抓取错误要映射成稳定的 error.code，
// 且消息里不含内网地址/响应正文。
func TestUnavailableClassification(t *testing.T) {
	cases := map[FetchErrorKind]string{
		FetchTimeout:          "UPSTREAM_TIMEOUT",
		FetchTooLarge:         "UPSTREAM_RESPONSE_TOO_LARGE",
		FetchHostNotAllowed:   "HOST_NOT_ALLOWED",
		FetchBlockedAddress:   "ADDRESS_BLOCKED",
		FetchInvalidURL:       "INVALID_UPSTREAM_URL",
		FetchProxyUnavailable: "PROXY_UNAVAILABLE",
	}
	for kind, want := range cases {
		res := unavailable(&FetchError{Kind: kind, Message: "synthetic"})
		if res.Status != StatusProviderUnavailable {
			t.Errorf("kind %d 状态 = %q, 期望 provider_unavailable", kind, res.Status)
		}
		if res.Err == nil || res.Err.Code != want {
			t.Errorf("kind %d code = %v, 期望 %q", kind, res.Err, want)
		}
	}
}
