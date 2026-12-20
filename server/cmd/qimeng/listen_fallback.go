package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"qimeng-media/server/internal/landiscovery"
)

const (
	// runtimeEndpointFile 是 DataDir 下记录当前进程实际监听端点的 JSON 文件名，
	// 供 Windows 启动器与桌面壳在端口回退时发现真实本地端口并防止同库双实例。
	runtimeEndpointFile = "runtime-endpoint.json"
	// fallbackListenMaxAttempts 控制 OS 随机端口偶发撞到局域网发现端口（18421）时的最大重试次数。
	fallbackListenMaxAttempts = 5
	// Windows Winsock 错误码（与跨平台 syscall.EADDRINUSE/EACCES 互补，无需按平台拆文件）：
	// 10048 = WSAEADDRINUSE，10013 = WSAEACCES（winnat TCP 保留段常见错误）。
	wsaEAddrInUse syscall.Errno = 10048
	wsaEAcces     syscall.Errno = 10013

	runtimeEndpointFilePerm     = 0o600
	runtimeEndpointMaxReadBytes = 16 << 10
)

// runtimeEndpoint 落盘于 <DataDir>/runtime-endpoint.json，记录本进程真实监听端口。
type runtimeEndpoint struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	Listen    string `json:"listen"`
	LocalURL  string `json:"localUrl"`
	StartedAt string `json:"startedAt"`
}

// isPortBindConflictError 跨平台识别端口占用（EADDRINUSE / 10048）与权限/保留段拒绝（EACCES / 10013）。
func isPortBindConflictError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, syscall.EACCES) {
		return true
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno == wsaEAddrInUse || errno == wsaEAcces
	}
	return false
}

// listenWithFallback 优先绑定首选地址 addr；若绑定失败且属于端口占用或保留段拒绝，
// 且 autoFallback=true，则在同一 host 上绑定 OS 分配的随机空闲端口（避开 18421 局域网发现端口）。
// 返回实际监听器、解析后的实际监听地址（含 :0 解析结果）、是否触发回退与错误。
func listenWithFallback(addr string, autoFallback bool) (net.Listener, string, bool, error) {
	host, _, splitErr := net.SplitHostPort(addr)
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		actualAddr := formatBoundListenAddr(host, splitErr == nil, ln)
		return ln, actualAddr, false, nil
	}
	if !autoFallback || !isPortBindConflictError(err) || splitErr != nil {
		return nil, "", false, err
	}

	fallbackTarget := net.JoinHostPort(host, "0")
	for attempt := 0; attempt < fallbackListenMaxAttempts; attempt++ {
		fbLn, fbErr := net.Listen("tcp", fallbackTarget)
		if fbErr != nil {
			return nil, "", false, fmt.Errorf("自动切换空闲端口失败: %w", fbErr)
		}
		port := listenerPort(fbLn)
		if port == landiscovery.Port && attempt < fallbackListenMaxAttempts-1 {
			_ = fbLn.Close()
			continue
		}
		actualAddr := formatBoundListenAddr(host, true, fbLn)
		return fbLn, actualAddr, true, nil
	}
	return nil, "", false, fmt.Errorf("自动切换空闲端口超过最大重试次数 (%d)", fallbackListenMaxAttempts)
}

func listenerPort(ln net.Listener) int {
	if ln == nil {
		return 0
	}
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr != nil {
		return tcpAddr.Port
	}
	return extractPort(ln.Addr().String())
}

func extractPort(addr string) int {
	_, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return 0
	}
	return port
}

func formatBoundListenAddr(host string, hasHost bool, ln net.Listener) string {
	port := listenerPort(ln)
	if hasHost && port > 0 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	return ln.Addr().String()
}

func localURLForListen(actualAddr string, port int) string {
	host, _, err := net.SplitHostPort(actualAddr)
	if err != nil || host == "" || host == "0.0.0.0" || host == "::" {
		return fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func buildRuntimeEndpoint(pid, port int, actualListen string, startedAt time.Time) runtimeEndpoint {
	return runtimeEndpoint{
		PID:       pid,
		Port:      port,
		Listen:    actualListen,
		LocalURL:  localURLForListen(actualListen, port),
		StartedAt: startedAt.UTC().Format(time.RFC3339),
	}
}

// writeRuntimeEndpoint 原子写入 <dataDir>/runtime-endpoint.json（0600 临时文件 + os.Root 重命名）。
func writeRuntimeEndpoint(dataDir string, ep runtimeEndpoint) error {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return errors.New("runtime-endpoint: dataDir 为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("runtime-endpoint: 创建数据目录: %w", err)
	}
	raw, err := json.Marshal(ep)
	if err != nil {
		return fmt.Errorf("runtime-endpoint: 序列化 JSON: %w", err)
	}
	raw = append(raw, '\n')

	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("runtime-endpoint: 打开安全根目录: %w", err)
	}
	defer func() { _ = root.Close() }()

	var randBuf [6]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("runtime-endpoint: 生成临时文件名: %w", err)
	}
	tmpName := ".runtime-endpoint-" + hex.EncodeToString(randBuf[:]) + ".tmp"
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, runtimeEndpointFilePerm)
	if err != nil {
		return fmt.Errorf("runtime-endpoint: 创建临时文件: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpName)
		}
	}()

	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return fmt.Errorf("runtime-endpoint: 写入临时文件: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("runtime-endpoint: 刷盘临时文件: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("runtime-endpoint: 关闭临时文件: %w", err)
	}
	if err := root.Rename(tmpName, runtimeEndpointFile); err != nil {
		return fmt.Errorf("runtime-endpoint: 原子发布文件: %w", err)
	}
	cleanup = false
	return nil
}

// removeRuntimeEndpointIfOwner 仅在 <dataDir>/runtime-endpoint.json 记录的 pid 匹配当前进程时清理。
func removeRuntimeEndpointIfOwner(dataDir string, pid int) error {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("runtime-endpoint: 打开安全根目录: %w", err)
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(runtimeEndpointFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("runtime-endpoint: 打开文件核验 PID: %w", err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, runtimeEndpointMaxReadBytes))
	_ = f.Close()
	if readErr != nil {
		return fmt.Errorf("runtime-endpoint: 读取文件核验 PID: %w", readErr)
	}
	var ep runtimeEndpoint
	if err := json.Unmarshal(raw, &ep); err != nil || ep.PID != pid {
		return nil
	}
	if err := root.Remove(runtimeEndpointFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("runtime-endpoint: 清理文件失败: %w", err)
	}
	return nil
}
