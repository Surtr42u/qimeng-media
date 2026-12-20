package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qimeng-media/server/internal/landiscovery"
)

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

func TestListenWithFallbackEnabledSwitchesToFreePortAndServes(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("预占测试端口失败: %v", err)
	}
	defer func() { _ = occupied.Close() }()

	ln, actualAddr, fellBack, err := listenWithFallback(occupied.Addr().String(), true)
	if err != nil {
		t.Fatalf("autoFallback=true 应自动切到空闲端口: %v", err)
	}
	defer func() { _ = ln.Close() }()

	if !fellBack {
		t.Fatalf("端口被占用后应标记 fellBack=true")
	}
	actualPort := extractPort(actualAddr)
	if actualPort == 0 || actualAddr == occupied.Addr().String() || actualPort == landiscovery.Port {
		t.Fatalf("回退监听地址异常: occupied=%s actual=%s", occupied.Addr().String(), actualAddr)
	}

	// 验证回退监听器可正常提供 HTTP 服务。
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

func TestRuntimeEndpointWriteAndOwnerOnlyCleanup(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 20, 8, 30, 0, 0, time.UTC)
	ep := buildRuntimeEndpoint(4242, 23456, ":23456", now)
	if ep.LocalURL != "http://127.0.0.1:23456" {
		t.Fatalf("通配监听 LocalURL 异常: %+v", ep)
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
