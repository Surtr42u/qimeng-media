package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"qimeng-media/server/internal/landiscovery"
)

func reserveFreeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("探测临时空闲端口失败: %v", err)
	}
	port := listenerPort(ln)
	_ = ln.Close()
	return port
}

func TestParseFallbackPorts(t *testing.T) {
	// 缺省返回 [18420, 28420, 38420]。
	if got := parseFallbackPorts(""); !slices.Equal(got, []int{18420, 28420, 38420}) {
		t.Fatalf("默认备选端口池异常: got=%v", got)
	}
	// 非法项、越界项、18421 与重复项自动忽略并保序。
	if got := parseFallbackPorts(" 19001, bad, 0, 70000, 18421, 19002, 19001 "); !slices.Equal(got, []int{19001, 19002}) {
		t.Fatalf("自定义备选端口池解析异常: got=%v", got)
	}
}

func TestListenWithFallbackDisabledFailsWhenPortOccupied(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占测试端口失败: %v", err)
	}
	defer func() { _ = occupied.Close() }()

	ln, _, fellBack, err := listenWithFallback(occupied.Addr().String(), false)
	if err == nil {
		_ = ln.Close()
		t.Fatalf("autoFallback=false 时端口被占用应失败，实际成功")
	}
	if fellBack {
		t.Fatalf("autoFallback=false 不应标记 fellBack=true")
	}
}

func TestListenWithFallbackDeterministicPoolOrderAndEnvOverride(t *testing.T) {
	// 预占首选端口与池内第 1 个备选端口，验证确定性命中第 2 个备选端口。
	preferred, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占首选端口失败: %v", err)
	}
	defer func() { _ = preferred.Close() }()

	poolBusy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占池内首个备选端口失败: %v", err)
	}
	defer func() { _ = poolBusy.Close() }()

	poolFree := reserveFreeLoopbackPort(t)
	t.Setenv(fallbackPortsEnv, fmt.Sprintf("%d,bad,18421,%d,%d",
		listenerPort(preferred), listenerPort(poolBusy), poolFree))

	ln, actualAddr, fellBack, err := listenWithFallback(preferred.Addr().String(), true)
	if err != nil {
		t.Fatalf("autoFallback=true 应命中池内可用备选端口: %v", err)
	}
	defer func() { _ = ln.Close() }()

	if !fellBack {
		t.Fatal("回退成功后应标记 fellBack=true")
	}
	if gotPort := extractPort(actualAddr); gotPort != poolFree {
		t.Fatalf("应确定性命中备选端口 %d，实际得到 %d (%s)", poolFree, gotPort, actualAddr)
	}
}

func TestListenWithFallbackFallsBackToEphemeralWhenPoolExhausted(t *testing.T) {
	preferred, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占首选端口失败: %v", err)
	}
	defer func() { _ = preferred.Close() }()

	busy1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占备选端口 1 失败: %v", err)
	}
	defer func() { _ = busy1.Close() }()

	busy2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占备选端口 2 失败: %v", err)
	}
	defer func() { _ = busy2.Close() }()

	ln, actualAddr, fellBack, err := listenWithFallbackPorts(
		preferred.Addr().String(), true, []int{listenerPort(busy1), listenerPort(busy2)},
	)
	if err != nil {
		t.Fatalf("备选池全占后应兜底 :0: %v", err)
	}
	defer func() { _ = ln.Close() }()

	if !fellBack {
		t.Fatal("兜底 :0 后应标记 fellBack=true")
	}
	actualPort := extractPort(actualAddr)
	if actualPort == 0 || actualPort == listenerPort(preferred) || actualPort == listenerPort(busy1) || actualPort == listenerPort(busy2) || actualPort == landiscovery.Port {
		t.Fatalf("兜底端口异常: got=%d (%s)", actualPort, actualAddr)
	}

	// 验证兜底监听器可正常提供 HTTP 服务。
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ready"))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	resp, err := http.Get(localURLForListen(actualAddr, actualPort) + "/readyz")
	if err != nil {
		t.Fatalf("访问回退端口 HTTP 服务失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ready" {
		t.Fatalf("回退端口响应异常: status=%d body=%q", resp.StatusCode, body)
	}
}

func TestListenWithFallbackResolvesZeroPort(t *testing.T) {
	ln, actualAddr, fellBack, err := listenWithFallback("127.0.0.1:0", false)
	if err != nil {
		t.Fatalf("绑定 :0 失败: %v", err)
	}
	defer func() { _ = ln.Close() }()

	if fellBack {
		t.Fatalf("显式 :0 成功绑定不应标记 fellBack=true")
	}
	if port := extractPort(actualAddr); port <= 0 {
		t.Fatalf("绑定 :0 应解析出有效端口，得到 actualAddr=%q", actualAddr)
	}
}

func TestRuntimeEndpointWriteWithInstanceIDAndOwnerOnlyCleanup(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	ep := buildRuntimeEndpoint(4242, 18420, ":18420", "inst-uuid-test-001", now)
	if ep.LocalURL != "http://127.0.0.1:18420" || ep.InstanceID != "inst-uuid-test-001" {
		t.Fatalf("通配监听 LocalURL 或 InstanceID 异常: %+v", ep)
	}
	if err := writeRuntimeEndpoint(dataDir, ep); err != nil {
		t.Fatalf("写入 runtime-endpoint.json 失败: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, runtimeEndpointFile))
	if err != nil {
		t.Fatalf("读取 runtime-endpoint.json 失败: %v", err)
	}
	var decoded runtimeEndpoint
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("解析 runtime-endpoint.json 失败: %v", err)
	}
	if decoded != ep {
		t.Fatalf("落盘内容不一致: got=%+v want=%+v", decoded, ep)
	}

	// PID 不匹配时绝不误删其他进程的端点文件。
	if err := removeRuntimeEndpointIfOwner(dataDir, 9999); err != nil {
		t.Fatalf("非所属 PID 清理不应报错: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, runtimeEndpointFile)); err != nil {
		t.Fatalf("非所属 PID 不应删除 runtime-endpoint.json: %v", err)
	}

	// PID 匹配时正确清理。
	if err := removeRuntimeEndpointIfOwner(dataDir, 4242); err != nil {
		t.Fatalf("所属 PID 清理失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, runtimeEndpointFile)); !os.IsNotExist(err) {
		t.Fatalf("所属 PID 应已删除 runtime-endpoint.json: err=%v", err)
	}
}
