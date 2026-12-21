package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qimeng-media/server/internal/events"
)

// syncBuffer 为并发日志捕获提供互斥保护，避免 -race 下的读写竞态。
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTestLogger() (*slog.Logger, *syncBuffer) {
	buf := &syncBuffer{}
	logger := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return logger, buf
}

// trackServerConns 挂载 ConnState 钩子追踪所有服务端连接协程生命周期，返回的等待函数可确保
// net/http.(*conn).serve 全部执行完 defer 后再结束测试，避免残留后台协程与后续修改 time.Local 的测试触发 -race。
func trackServerConns(srv *http.Server) func() {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		tracked = make(map[net.Conn]struct{})
	)
	srv.ConnState = func(c net.Conn, state http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		switch state {
		case http.StateNew:
			if _, ok := tracked[c]; !ok {
				tracked[c] = struct{}{}
				wg.Add(1)
			}
		case http.StateClosed, http.StateHijacked:
			if _, ok := tracked[c]; ok {
				delete(tracked, c)
				wg.Done()
			}
		}
	}
	return wg.Wait
}

func TestWaitAllWithTimeoutCompletesBeforeDeadline(t *testing.T) {
	logger, logs := newTestLogger()

	done := make(chan struct{})
	go func() {
		time.Sleep(10 * time.Millisecond)
		close(done)
	}()

	start := time.Now()
	waitAllWithTimeout(logger, time.Second,
		shutdownWaitTask{name: "媒体库扫描调度", wait: waitDone(done)},
		shutdownWaitTask{name: "空回调忽略项", wait: nil},
	)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("正常完成不应拖到超时: %v", elapsed)
	}
	if out := logs.String(); out != "" {
		t.Fatalf("正常收敛不应输出告警日志，得到: %s", out)
	}
}

func TestWaitAllWithTimeoutSharesDeadlineConcurrently(t *testing.T) {
	logger, logs := newTestLogger()

	const timeout = 100 * time.Millisecond
	stuck := make(chan struct{})
	var fastFinished atomic.Bool
	var (
		mu        sync.Mutex
		deadlines []time.Time
	)
	recordAndStick := func(ctx context.Context) error {
		if d, ok := ctx.Deadline(); ok {
			mu.Lock()
			deadlines = append(deadlines, d)
			mu.Unlock()
		}
		return waitDone(stuck)(ctx)
	}

	start := time.Now()
	waitAllWithTimeout(logger, timeout,
		shutdownWaitTask{name: "卡死扫描任务A", wait: recordAndStick},
		shutdownWaitTask{name: "卡死自愈任务B", wait: recordAndStick},
		shutdownWaitTask{name: "卡死回填任务C", wait: recordAndStick},
		shutdownWaitTask{
			name: "正常快速任务",
			wait: func(ctx context.Context) error {
				select {
				case <-time.After(10 * time.Millisecond):
					fastFinished.Store(true)
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		},
	)
	elapsed := time.Since(start)
	// 3 个卡死任务若串行等待至少耗时 300ms，并发共享同一 100ms deadline 应在单次超时附近返回。
	if elapsed >= 260*time.Millisecond {
		t.Fatalf("并发收敛耗时异常（疑似串行累加或挂起）: %v", elapsed)
	}
	if !fastFinished.Load() {
		t.Fatal("卡死任务不应阻塞健康快速任务完成")
	}
	if len(deadlines) != 3 {
		t.Fatalf("记录到的卡死任务 deadline 数 = %d, want 3", len(deadlines))
	}
	for i := 1; i < len(deadlines); i++ {
		if !deadlines[i].Equal(deadlines[0]) {
			t.Fatalf("并发任务应共享同一个 deadline: [0]=%v [%d]=%v", deadlines[0], i, deadlines[i])
		}
	}

	out := logs.String()
	if !strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("超时应输出 WARN 日志，得到: %s", out)
	}
	for _, stuckName := range []string{"卡死扫描任务A", "卡死自愈任务B", "卡死回填任务C"} {
		if !strings.Contains(out, stuckName) {
			t.Fatalf("超时日志缺少卡死任务 %q，得到: %s", stuckName, out)
		}
	}
	if strings.Contains(out, "正常快速任务") {
		t.Fatalf("健康完成任务不应输出告警日志，得到: %s", out)
	}
}

func TestWaitAllWithTimeoutAllocatesFreshIndependentContext(t *testing.T) {
	logger, logs := newTestLogger()

	// 第一轮等待故意耗尽其独立超时，验证下一轮等待不会继承过期上下文。
	waitAllWithTimeout(logger, 15*time.Millisecond, shutdownWaitTask{
		name: "前置超时任务",
		wait: func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		},
	})

	var secondCtxErr error
	var secondRemaining time.Duration
	waitAllWithTimeout(logger, 500*time.Millisecond, shutdownWaitTask{
		name: "缩略图及图片尺寸回填",
		wait: func(ctx context.Context) error {
			secondCtxErr = ctx.Err()
			if deadline, ok := ctx.Deadline(); ok {
				secondRemaining = time.Until(deadline)
			}
			return nil
		},
	})

	if secondCtxErr != nil {
		t.Fatalf("第二轮等待拿到已取消/过期上下文: %v", secondCtxErr)
	}
	if secondRemaining < 200*time.Millisecond {
		t.Fatalf("第二轮等待应拥有独立新鲜超时余量，实际剩余: %v", secondRemaining)
	}
	if strings.Contains(logs.String(), "缩略图及图片尺寸回填") {
		t.Fatalf("第二轮正常收敛不应产生告警日志: %s", logs.String())
	}
}

func TestShutdownHTTPServerFastAfterSSEShutdown(t *testing.T) {
	logger, logs := newTestLogger()
	bus := events.NewBus(logger, events.DefaultBuffer)
	defer bus.Close()

	sse := events.NewHandler(bus, events.WithHeartbeat(time.Hour), events.WithLogger(logger))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/events", sse.ServeHTTP)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试端口失败: %v", err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	waitConns := trackServerConns(srv)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	reqCtx, cancelReq := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelReq()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+ln.Addr().String()+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("建立 SSE 连接失败: %v", err)
	}
	defer resp.Body.Close()

	// 读完首帧 retry 与 hello，确认服务端 handler 已进入活跃事件循环。
	reader := bufio.NewReader(resp.Body)
	for range 2 {
		for {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				t.Fatalf("读取 SSE 首帧失败: %v", readErr)
			}
			if line == "\n" {
				break
			}
		}
	}
	if got := sse.ActiveConnections(); got != 1 {
		t.Fatalf("活跃 SSE 连接数 = %d, want 1", got)
	}

	// 模拟 main 关服顺序：先 ShutdownSSE 释放长连接，再 shutdownHTTPServer。
	start := time.Now()
	sse.Shutdown()
	shutdownHTTPServer(logger, srv, 3*time.Second)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("释放 SSE 后 HTTP 优雅关闭仍耗时过长: %v", elapsed)
	}
	if out := logs.String(); strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("正常释放 SSE 后不应触发关服超时告警，得到: %s", out)
	}
	if _, err := reader.ReadString('\n'); !errors.Is(err, io.EOF) {
		t.Fatalf("关服后 SSE 客户端应读到 EOF，得到: %v", err)
	}
	_ = resp.Body.Close()
	if got := sse.ActiveConnections(); got != 0 {
		t.Fatalf("关服后活跃 SSE 连接数 = %d, want 0", got)
	}
	if got := bus.SubscriberCount(); got != 0 {
		t.Fatalf("关服后总线订阅数 = %d, want 0", got)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve 退出错误 = %v, want http.ErrServerClosed", err)
	}
	waitConns()
}

func TestShutdownHTTPServerForcesCloseOnTimeout(t *testing.T) {
	logger, logs := newTestLogger()

	started := make(chan struct{})
	release := make(chan struct{})
	handlerDone := make(chan struct{})

	mux := http.NewServeMux()
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, _ *http.Request) {
		defer close(handlerDone)
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听测试端口失败: %v", err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	waitConns := trackServerConns(srv)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	tr := &http.Transport{DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr}

	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		resp, reqErr := client.Get("http://" + ln.Addr().String() + "/slow")
		if reqErr == nil {
			_ = resp.Body.Close()
		}
	}()

	<-started
	start := time.Now()
	shutdownHTTPServer(logger, srv, 30*time.Millisecond)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("超时强关应及时返回，耗时: %v", elapsed)
	}

	close(release)
	<-handlerDone
	<-clientDone
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve 退出错误 = %v, want http.ErrServerClosed", err)
	}
	waitConns()
	if out := logs.String(); !strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("超时强制关服应记录 WARN 日志，得到: %s", out)
	}
}
