package research

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qimeng-media/server/internal/config"
)

// fakeSidecar 起一个 loopback 假 sidecar（/healthz + /lens），返回客户端。
func fakeSidecar(t *testing.T, healthStatus int) *SidecarClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(healthStatus)
		case "/lens":
			if _, _, err := r.FormFile("file"); err != nil {
				t.Errorf("sidecar 未收到 file: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true,"status":"ok","text_sha256":"t","elapsed_ms":10,"topTitles":[{"title":"T","domain":"example.com"}],"links":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewSidecarClient(server.URL, "synthetic-token")
	if err != nil {
		t.Fatalf("构造假 sidecar 客户端失败: %v", err)
	}
	return client
}

// newLensService 用注入的 sidecar 构造服务（研究默认启用）。
func newLensService(t *testing.T, sidecar *SidecarClient, tweak func(*config.ResearchConfig)) *Service {
	t.Helper()
	cfg := config.ResearchConfig{
		Enabled: true, LensPerHour: 20, LensPerDay: 100, ProviderPerMinute: 20,
		EvidenceDir: t.TempDir(),
	}
	if tweak != nil {
		tweak(&cfg)
	}
	svc, err := New(Options{
		Config: cfg, DataDir: t.TempDir(), Sidecar: sidecar,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("构造研究服务失败: %v", err)
	}
	return svc
}

// TestServiceContextReportsProvidersAndSidecar：context 的 provider 矩阵、
// 限额与 sidecar 状态（含 pending）。
func TestServiceContextReportsProvidersAndSidecar(t *testing.T) {
	svc := newLensService(t, fakeSidecar(t, http.StatusOK), nil)
	info := svc.Context(context.Background())
	if !info.Enabled {
		t.Fatal("enabled 应为 true")
	}
	if len(info.Providers) != 7 {
		t.Fatalf("provider 数 = %d, 期望 7", len(info.Providers))
	}
	for _, provider := range info.Providers {
		if !provider.Enabled {
			t.Errorf("%s 未启用", provider.Name)
		}
		if provider.Limits.PerMinute != 20 || provider.Limits.PerDay != 0 {
			t.Errorf("%s 限额 = %+v", provider.Name, provider.Limits)
		}
	}
	if info.Providers[0].Name != NameFxTwitter || info.Providers[6].Name != NameBing {
		t.Errorf("provider 顺序 = %v", info.Providers)
	}
	if !info.Sidecar.Configured || !info.Sidecar.Available {
		t.Errorf("sidecar = %+v, 期望 configured+available", info.Sidecar)
	}
	if info.LensLimits.PerHour != 20 || info.LensLimits.PerDay != 100 {
		t.Errorf("Lens 限额 = %+v", info.LensLimits)
	}
	if info.FetchedAt.IsZero() {
		t.Error("FetchedAt 不应为零值")
	}
}

// TestServiceLensBudget：Lens 每日预算耗尽返回 ErrLensRateLimited。
func TestServiceLensBudget(t *testing.T) {
	sidecar := fakeSidecar(t, http.StatusOK)
	svc := newLensService(t, sidecar, func(c *config.ResearchConfig) {
		c.LensPerHour = 5
		c.LensPerDay = 1
	})
	ctx := context.Background()
	if _, err := svc.Lens(ctx, []byte("img"), "image/png"); err != nil {
		t.Fatalf("第一次 Lens 失败: %v", err)
	}
	if _, err := svc.Lens(ctx, []byte("img"), "image/png"); err != ErrLensRateLimited {
		t.Fatalf("第二次 err = %v, 期望 ErrLensRateLimited", err)
	}
}

// TestDisabledService：研究关闭时 context 可读，查询/Lens 显式禁用。
func TestDisabledService(t *testing.T) {
	svc := newLensService(t, fakeSidecar(t, http.StatusOK), func(c *config.ResearchConfig) { c.Enabled = false })
	if svc.Enabled() {
		t.Fatal("enabled 应为 false")
	}
	info := svc.Context(context.Background())
	if info.Enabled {
		t.Error("context.enabled 应为 false")
	}
	if info.Sidecar.Available {
		t.Error("关闭时不应探测 sidecar")
	}
	if _, err := svc.Query(context.Background(), NameFxTwitter, Query{Operation: OperationAuthor, Target: "a"}); err != ErrDisabled {
		t.Fatalf("查询 err = %v, 期望 ErrDisabled", err)
	}
	if _, err := svc.Lens(context.Background(), []byte("img"), "image/png"); err != ErrSidecarDisabled {
		t.Fatalf("Lens err = %v, 期望 ErrSidecarDisabled", err)
	}
}

// TestLensWithoutSidecar：启用研究但未配置 sidecar 时 Lens 返回禁用错误。
func TestLensWithoutSidecar(t *testing.T) {
	svc := newLensService(t, nil, nil)
	if svc.SidecarConfigured() {
		t.Fatal("未注入 sidecar 时不应视为已配置")
	}
	if _, err := svc.Lens(context.Background(), []byte("img"), "image/png"); err != ErrSidecarDisabled {
		t.Fatalf("err = %v, 期望 ErrSidecarDisabled", err)
	}
}

// TestTargetValidation：空串、超长与控制字符在 service 层拒绝。
func TestTargetValidation(t *testing.T) {
	svc := newLensService(t, fakeSidecar(t, http.StatusOK), nil)
	cases := []string{"", "   ", strings.Repeat("a", MaxTargetRunes+1), "bad\x00target"}
	for _, target := range cases {
		if _, err := svc.Query(context.Background(), NameBing, Query{Operation: OperationSearch, Target: target}); err != ErrInvalidTarget {
			t.Errorf("target %q err = %v, 期望 ErrInvalidTarget", target, err)
		}
	}
}

// TestServiceProviderProxyStartupLogAndRedaction：验证启动装配日志仅在启用且
// 配置显式代理时输出脱敏后的 scheme://host:port，非法代理构造期拒绝且不泄露凭据。
func TestServiceProviderProxyStartupLogAndRedaction(t *testing.T) {
	// 1) 非法代理即使在 Enabled=false 时也 fail-closed 拒绝，且不泄露凭据。
	_, err := New(Options{
		Config: config.ResearchConfig{
			Enabled:       false,
			ProviderProxy: "ftp://proxy-user:synthetic-secret-xyz@127.0.0.1:7890",
		},
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err == nil {
		t.Fatal("非法 provider_proxy 应在 Service 构造期报错")
	}
	if strings.Contains(err.Error(), "synthetic-secret-xyz") || strings.Contains(err.Error(), "proxy-user") {
		t.Fatalf("构造错误泄露代理凭据: %v", err)
	}

	// 2) Enabled=true + 带凭据代理：输出结构化 Info 日志，且仅含脱敏后的 scheme://host:port。
	var logBuf bytes.Buffer
	svc, err := New(Options{
		Config: config.ResearchConfig{
			Enabled:       true,
			ProviderProxy: "http://proxy-user:synthetic-secret-xyz@127.0.0.1:7890",
			EvidenceDir:   t.TempDir(),
		},
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
	})
	if err != nil {
		t.Fatalf("合法代理构造失败: %v", err)
	}
	if got := svc.ProviderProxyRedacted(); got != "http://127.0.0.1:7890" {
		t.Fatalf("ProviderProxyRedacted() = %q, 期望 http://127.0.0.1:7890", got)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, `"egressMode":"explicit_proxy"`) || !strings.Contains(logged, `"proxy":"http://127.0.0.1:7890"`) {
		t.Fatalf("启动日志缺少脱敏代理信息: %s", logged)
	}
	if strings.Contains(logged, "synthetic-secret-xyz") || strings.Contains(logged, "proxy-user") {
		t.Fatalf("启动日志泄露代理凭据: %s", logged)
	}

	// 3) 未配置代理时维持默认直连，不额外输出显式代理日志。
	var directBuf bytes.Buffer
	directSvc, err := New(Options{
		Config:  config.ResearchConfig{Enabled: true, EvidenceDir: t.TempDir()},
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewJSONHandler(&directBuf, nil)),
	})
	if err != nil {
		t.Fatalf("直连模式构造失败: %v", err)
	}
	if directSvc.ProviderProxyRedacted() != "" {
		t.Fatalf("直连模式 ProviderProxyRedacted() = %q, 期望空串", directSvc.ProviderProxyRedacted())
	}
	if strings.Contains(directBuf.String(), "explicit_proxy") {
		t.Fatalf("直连模式不应输出显式代理日志: %s", directBuf.String())
	}
}

// TestServiceQueryProxyUnavailableLogsRedacted：代理不可达时 Query 返回
// provider_unavailable/PROXY_UNAVAILABLE，并记录脱敏代理地址的 Warn 日志。
func TestServiceQueryProxyUnavailableLogsRedacted(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("分配临时端口失败: %v", err)
	}
	closedAddr := ln.Addr().String()
	_ = ln.Close()

	var logBuf bytes.Buffer
	svc, err := New(Options{
		Config: config.ResearchConfig{
			Enabled:       true,
			ProviderProxy: "http://proxy-user:synthetic-secret-xyz@" + closedAddr,
			EvidenceDir:   t.TempDir(),
		},
		DataDir: t.TempDir(),
		Logger:  slog.New(slog.NewJSONHandler(&logBuf, nil)),
	})
	if err != nil {
		t.Fatalf("构造研究服务失败: %v", err)
	}

	res, err := svc.Query(context.Background(), NameFxTwitter, Query{Operation: OperationAuthor, Target: "synthetic"})
	if err != nil {
		t.Fatalf("Query 返回协议错误 = %v, 期望 200 语义的 provider_unavailable", err)
	}
	if res.Status != StatusProviderUnavailable || res.Err == nil || res.Err.Code != "PROXY_UNAVAILABLE" {
		t.Fatalf("Query 结果 = %+v, 期望 status=provider_unavailable code=PROXY_UNAVAILABLE", res)
	}
	logged := logBuf.String()
	if !strings.Contains(logged, `"code":"PROXY_UNAVAILABLE"`) || !strings.Contains(logged, `"proxy":"http://`+closedAddr+`"`) {
		t.Fatalf("运行期代理失败日志缺少结构化字段: %s", logged)
	}
	if strings.Contains(logged, "synthetic-secret-xyz") || strings.Contains(logged, "proxy-user") {
		t.Fatalf("运行期日志泄露代理凭据: %s", logged)
	}
}
