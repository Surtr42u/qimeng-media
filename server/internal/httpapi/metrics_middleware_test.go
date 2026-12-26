// metrics_middleware_test.go：HTTP 请求指标中间件行为锁定。
//
// 关键行为假设（本测试存在的原因）：gen 的 StdHTTPServerOptions.Middlewares
// 在 ServeMux 路由匹配**之后**执行，此时 r.Pattern 已被 Go 1.22+ 的
// ServeMux 设置为命中的路由模板——endpoint 必须是模板而非实际 URL
// （低基数红线）。这里用同代 ServeMux 模式注册复现该时序；registry 用
// NewBusinessMetrics 独立实例，断言互不叠加。
package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/applog"
	"qimeng-media/server/internal/sysmon"
)

// newMetricsTestMux 按与 gen 生成物相同的形态（方法+通配符模式）注册路由
// 并包上指标中间件，metrics 用独立实例。
func newMetricsTestMux(t *testing.T) (*http.ServeMux, *sysmon.BusinessMetrics) {
	t.Helper()
	metrics := sysmon.NewBusinessMetrics()
	mw := newMetricsMiddleware(metrics)
	mux := http.NewServeMux()
	register := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, mw(h))
	}
	register("GET /api/v1/assets/{assetId}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("asset"))
	})
	register("POST /api/v1/assets/upload", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
	})
	// 排除清单四条原样注册（含 SSE 流，验证 Flusher 透传）。
	register("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("metrics"))
	})
	register("GET /api/v1/healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	register("GET /api/v1/readyz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	register("GET /api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		// 模拟 SSE：断言经过中间件后仍是 Flusher（丢失断言会 500）。
		if _, ok := w.(http.Flusher); !ok {
			t.Error("statusRecorder 丢失了 http.Flusher，SSE 将无法工作")
			return
		}
		_, _ = w.Write([]byte("event: hello\n\n"))
	})
	return mux, metrics
}

// metricsText 拉取 Prometheus 文本输出（走封装层 Handler，不摸底层 collector）。
func metricsText(t *testing.T, m *sysmon.BusinessMetrics) string {
	t.Helper()
	rec := httptest.NewRecorder()
	m.Handler()(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

// TestMetricsMiddleware_endpointIsRouteTemplate 锁定 endpoint=路由模板：
// 实际 URL 的路径参数（abc-123）绝不能出现在 label 里。
func TestMetricsMiddleware_endpointIsRouteTemplate(t *testing.T) {
	mux, metrics := newMetricsTestMux(t)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/assets/abc-123", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("应 200，got %d", res.Code)
	}
	out := metricsText(t, metrics)
	want := `http_requests_total{code="200",endpoint="/api/v1/assets/{assetId}",method="GET"} 1`
	if !strings.Contains(out, want) {
		t.Errorf("应包含 %q，实际输出：\n%s", want, out)
	}
	if strings.Contains(out, "abc-123") {
		t.Errorf("endpoint 退化成了实际 URL（高基数），输出：\n%s", out)
	}
	// duration 直方图对同一 endpoint 有观测（count=1）。
	if !strings.Contains(out, `http_request_duration_seconds_count{endpoint="/api/v1/assets/{assetId}"}`) {
		t.Errorf("duration 直方图缺观测，输出：\n%s", out)
	}
}

// TestMetricsMiddleware_statusCodeCaptured：显式 WriteHeader 的非 200 状态
// 码必须如实进入 code label。
func TestMetricsMiddleware_statusCodeCaptured(t *testing.T) {
	mux, metrics := newMetricsTestMux(t)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/v1/assets/upload", nil))
	if res.Code != http.StatusCreated {
		t.Fatalf("应 201，got %d", res.Code)
	}
	out := metricsText(t, metrics)
	want := `http_requests_total{code="201",endpoint="/api/v1/assets/upload",method="POST"} 1`
	if !strings.Contains(out, want) {
		t.Errorf("应包含 %q，实际输出：\n%s", want, out)
	}
}

// TestMetricsMiddleware_excludedEndpoints：排除清单四条路由即使命中处理
// 也整条不计数（qps 与 duration 都不产生序列）。
func TestMetricsMiddleware_excludedEndpoints(t *testing.T) {
	mux, metrics := newMetricsTestMux(t)
	for _, path := range []string{"/metrics", "/api/v1/healthz", "/api/v1/readyz"} {
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK {
			t.Errorf("%s 处理应正常 200，got %d", path, res.Code)
		}
	}
	out := metricsText(t, metrics)
	if strings.Contains(out, "http_requests_total") {
		t.Errorf("排除清单路由不应产生 http_requests_total 序列，输出：\n%s", out)
	}
	if strings.Contains(out, "http_request_duration_seconds") {
		t.Errorf("排除清单路由不应产生 duration 序列，输出：\n%s", out)
	}
}

// rfRecorder 是实现了 io.ReaderFrom 的底层 writer（模拟 net/http 的
// response）：记录 ReadFrom 是否被委托到它。httptest.ResponseRecorder 没有
// ReadFrom 方法（go doc 实测），无法用于验证委托路径，故自建。
type rfRecorder struct {
	http.ResponseWriter
	readFromCalled bool
	n              int64
}

func (w *rfRecorder) ReadFrom(src io.Reader) (int64, error) {
	w.readFromCalled = true
	n, err := io.Copy(io.Discard, src)
	w.n += n
	return n, err
}

// TestMetricsMiddleware_readFromDelegated 锁定 ReadFrom 委托：handler 经
// ReadFrom 输出（http.ServeContent 的实际路径）时，statusRecorder 必须把
// ReadFrom 转给底层 writer 的 ReadFrom（否则底层 sendfile 零拷贝退化为
// 用户态缓冲拷贝），且状态码捕获在 ReadFrom 路径上不失效（隐式 200）。
func TestMetricsMiddleware_readFromDelegated(t *testing.T) {
	metrics := sysmon.NewBusinessMetrics()
	h := newMetricsMiddleware(metrics)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		rf, ok := w.(io.ReaderFrom)
		if !ok {
			t.Fatal("statusRecorder 未实现 io.ReaderFrom，ServeContent 大文件发送将退化为用户态拷贝")
		}
		if _, err := rf.ReadFrom(strings.NewReader("payload")); err != nil {
			t.Fatalf("ReadFrom 失败: %v", err)
		}
	}))
	bottom := &rfRecorder{ResponseWriter: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assets/abc-123", nil)
	req.Pattern = "GET /api/v1/assets/{assetId}" // 复现 ServeMux 匹配后的时序
	h.ServeHTTP(bottom, req)
	if !bottom.readFromCalled {
		t.Error("statusRecorder 未把 ReadFrom 委托给底层 writer 的 ReadFrom（sendfile 断路）")
	}
	out := metricsText(t, metrics)
	want := `http_requests_total{code="200",endpoint="/api/v1/assets/{assetId}",method="GET"} 1`
	if !strings.Contains(out, want) {
		t.Errorf("ReadFrom 路径状态码捕获失效，应包含 %q，实际输出：\n%s", want, out)
	}
}

// TestMetricsMiddleware_sseFlusherPreserved：/api/v1/events 虽不计数，
// 但响应链必须保留 Flusher（SSE 逐帧 flush 依赖），响应内容不被破坏，
// 且整条路由（qps 与 duration）确认不产生任何序列（排除口径的反向断言）。
func TestMetricsMiddleware_sseFlusherPreserved(t *testing.T) {
	mux, metrics := newMetricsTestMux(t)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/v1/events", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("SSE 应 200，got %d", res.Code)
	}
	if !strings.Contains(res.Body.String(), "event: hello") {
		t.Errorf("SSE 首帧应原样写出，got %q", res.Body.String())
	}
	out := metricsText(t, metrics)
	if strings.Contains(out, "http_requests_total") {
		t.Errorf("SSE 排除路径不应产生 http_requests_total 序列，输出：\n%s", out)
	}
	if strings.Contains(out, "http_request_duration_seconds") {
		t.Errorf("SSE 排除路径不应产生 duration 序列，输出：\n%s", out)
	}
}

// TestStatusRecorder_writtenBytesWriteAndReadFrom 验证 statusRecorder 在 Write、
// 底层支持 io.ReaderFrom（sendfile 零拷贝委托）与兜底 io.Copy 三条路径上均精确
// 累计写出字节数且不重复计数。
func TestStatusRecorder_writtenBytesWriteAndReadFrom(t *testing.T) {
	t.Run("Write 累计字节", func(t *testing.T) {
		rec := &statusRecorder{ResponseWriter: httptest.NewRecorder()}
		if _, err := rec.Write([]byte("hello ")); err != nil {
			t.Fatalf("第一次 Write 失败: %v", err)
		}
		if _, err := rec.Write([]byte("world!")); err != nil {
			t.Fatalf("第二次 Write 失败: %v", err)
		}
		if rec.writtenBytes != 12 {
			t.Fatalf("writtenBytes = %d, want 12", rec.writtenBytes)
		}
		if rec.statusCode() != http.StatusOK {
			t.Fatalf("statusCode = %d, want 200", rec.statusCode())
		}
	})

	t.Run("ReadFrom 委托零拷贝路径累计字节", func(t *testing.T) {
		bottom := &rfRecorder{ResponseWriter: httptest.NewRecorder()}
		rec := &statusRecorder{ResponseWriter: bottom}
		n, err := rec.ReadFrom(strings.NewReader("0123456789abcdef"))
		if err != nil {
			t.Fatalf("ReadFrom 失败: %v", err)
		}
		if !bottom.readFromCalled {
			t.Fatal("未委托底层 io.ReaderFrom（sendfile 断路）")
		}
		if n != 16 || bottom.n != 16 || rec.writtenBytes != 16 {
			t.Fatalf("ReadFrom 字节数异常: n=%d bottom.n=%d writtenBytes=%d, want 16", n, bottom.n, rec.writtenBytes)
		}
	})

	t.Run("ReadFrom 兜底 io.Copy 路径不重复计数", func(t *testing.T) {
		bottom := httptest.NewRecorder()
		rec := &statusRecorder{ResponseWriter: bottom}
		n, err := rec.ReadFrom(strings.NewReader("fallback-body"))
		if err != nil {
			t.Fatalf("ReadFrom 兜底失败: %v", err)
		}
		const want = int64(len("fallback-body"))
		if n != want || rec.writtenBytes != want || int64(bottom.Body.Len()) != want {
			t.Fatalf("兜底路径字节数异常: n=%d writtenBytes=%d bodyLen=%d, want %d",
				n, rec.writtenBytes, bottom.Body.Len(), want)
		}
	})
}

// TestMetricsMiddleware_slowRequestObserverReceivesBytes 验证慢请求回调收到
// Write 与 ReadFrom 路径各自真实写出的字节数。
func TestMetricsMiddleware_slowRequestObserverReceivesBytes(t *testing.T) {
	t.Run("Write 路径", func(t *testing.T) {
		metrics := sysmon.NewBusinessMetrics()
		var gotBytes int64
		var gotStatus int
		var called bool
		mw := newMetricsMiddlewareWithThreshold(metrics, 0, func(_ *http.Request, _ string, status int, _ time.Duration, writtenBytes int64) {
			called = true
			gotStatus = status
			gotBytes = writtenBytes
		})
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("chunk-data"))
		}))
		req := httptest.NewRequest(http.MethodGet, "/media/orig/asset-1", nil)
		req.Pattern = "GET /media/orig/{assetId}"
		h.ServeHTTP(httptest.NewRecorder(), req)
		if !called {
			t.Fatal("未触发慢请求回调")
		}
		if gotStatus != http.StatusPartialContent || gotBytes != int64(len("chunk-data")) {
			t.Fatalf("回调参数异常: status=%d bytes=%d", gotStatus, gotBytes)
		}
	})

	t.Run("ReadFrom 零拷贝委托路径", func(t *testing.T) {
		metrics := sysmon.NewBusinessMetrics()
		var gotBytes int64
		var called bool
		mw := newMetricsMiddlewareWithThreshold(metrics, 0, func(_ *http.Request, _ string, _ int, _ time.Duration, writtenBytes int64) {
			called = true
			gotBytes = writtenBytes
		})
		h := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			rf, ok := w.(io.ReaderFrom)
			if !ok {
				t.Fatal("statusRecorder 未实现 io.ReaderFrom")
			}
			_, _ = rf.ReadFrom(strings.NewReader("stream-bytes-12345"))
		}))
		bottom := &rfRecorder{ResponseWriter: httptest.NewRecorder()}
		req := httptest.NewRequest(http.MethodGet, "/media/orig/asset-2", nil)
		req.Pattern = "GET /media/orig/{assetId}"
		h.ServeHTTP(bottom, req)
		if !called || !bottom.readFromCalled {
			t.Fatalf("期望触发回调并走 ReadFrom 委托: called=%v delegated=%v", called, bottom.readFromCalled)
		}
		if gotBytes != int64(len("stream-bytes-12345")) {
			t.Fatalf("writtenBytes = %d, want %d", gotBytes, len("stream-bytes-12345"))
		}
	})
}

// TestOnSlowRequest_diagnosticAttrs 验证 Server.onSlowRequest 输出 bytes、
// clientCanceled 与条件性脱敏截断的 range 属性。
func TestOnSlowRequest_diagnosticAttrs(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	logStore, err := applog.NewRotatingStore(applog.Options{
		LogDir: "off",
		Level:  slog.LevelInfo,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("创建内存日志存储失败: %v", err)
	}
	t.Cleanup(func() { _ = logStore.Close() })
	srv := &Server{
		logger:   slog.New(logStore),
		logStore: logStore,
		now:      func() time.Time { return now },
	}

	// 1. 常规请求：无 Range 时省略 range 属性，clientCanceled=false，bytes 如实记录。
	req1 := httptest.NewRequest(http.MethodGet, "/media/orig/a1", nil)
	srv.onSlowRequest(req1, "/media/orig/{assetId}", http.StatusOK, 3200*time.Millisecond, 35*1024*1024)

	// 2. 携带合法 Range 且客户端已取消：clientCanceled=true，range 保留。
	ctx2, cancel2 := context.WithCancel(context.Background())
	cancel2()
	req2 := httptest.NewRequest(http.MethodGet, "/media/orig/a2", nil).WithContext(ctx2)
	req2.Header.Set("Range", "bytes=0-1048575")
	srv.onSlowRequest(req2, "/media/orig/{assetId}", http.StatusPartialContent, 1500*time.Millisecond, 0)

	// 3. 超长且夹带敏感令牌的 Range：必须脱敏并截断至 ≤64 字符。
	secretToken := "secretTokenValue987654321"
	req3 := httptest.NewRequest(http.MethodGet, "/media/orig/a3", nil)
	req3.Header.Set("Range", "bytes=0-1023 Bearer "+secretToken+" "+strings.Repeat("x", 100))
	srv.onSlowRequest(req3, "/media/orig/{assetId}", http.StatusPartialContent, 2000*time.Millisecond, 1024)

	page := logStore.Query(applog.QueryFilter{Level: "warn", Limit: 10})
	if len(page.Items) != 3 {
		t.Fatalf("应记录 3 条慢请求日志，实际 %d", len(page.Items))
	}
	// Query 按新→旧返回：Items[0]=req3, Items[1]=req2, Items[2]=req1。
	attrs1 := page.Items[2].Attrs
	if attrs1["bytes"] != "36700160" || attrs1["clientCanceled"] != "false" {
		t.Fatalf("req1 诊断属性不符: %+v", attrs1)
	}
	if _, hasRange := attrs1["range"]; hasRange {
		t.Fatalf("req1 未带 Range 头，不应记录 range 属性: %+v", attrs1)
	}

	attrs2 := page.Items[1].Attrs
	if attrs2["bytes"] != "0" || attrs2["clientCanceled"] != "true" || attrs2["range"] != "bytes=0-1048575" {
		t.Fatalf("req2 诊断属性不符: %+v", attrs2)
	}

	attrs3 := page.Items[0].Attrs
	gotRange3 := attrs3["range"]
	if gotRange3 == "" {
		t.Fatalf("req3 应记录脱敏截断后的 range: %+v", attrs3)
	}
	if strings.Contains(gotRange3, secretToken) {
		t.Fatalf("req3 range 未脱敏敏感令牌: %q", gotRange3)
	}
	if len([]rune(gotRange3)) > slowRequestRangeMaxRunes {
		t.Fatalf("req3 range 超过 64 字符上限: len=%d val=%q", len([]rune(gotRange3)), gotRange3)
	}
}
