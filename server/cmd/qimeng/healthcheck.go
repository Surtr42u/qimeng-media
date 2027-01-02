package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"qimeng-media/server/internal/config"
)

const (
	// healthcheckTimeout 略小于 Docker HEALTHCHECK 默认 5s timeout，确保探活在容器判超时前返回明确退出码。
	healthcheckTimeout = 4 * time.Second
	// healthzPath 与 api/openapi.yaml 的 /api/v1/healthz 探针路径保持一致。
	healthzPath = "/api/v1/healthz"
	// healthcheckDefaultListen 无法加载配置或 listen 为空时的兜底监听地址。
	healthcheckDefaultListen = ":8420"
	// healthcheckDrainLimit 限制探活响应体读取上限，防止异常大响应耗尽内存。
	healthcheckDrainLimit = 4 << 10
)

// resolveHealthcheckURL 解析 -healthcheck 目标 URL：显式指定 -healthcheck-url 优先，
// 否则按配置文件与环境变量解析出的 listen 端口构造本机回环 /api/v1/healthz 地址。
func resolveHealthcheckURL(explicitURL, configPath string) string {
	if trimmed := strings.TrimSpace(explicitURL); trimmed != "" {
		return trimmed
	}
	listen := healthcheckDefaultListen
	if cfg, err := config.Load(configPath); err == nil && strings.TrimSpace(cfg.Listen) != "" {
		listen = strings.TrimSpace(cfg.Listen)
	}
	return healthcheckURLFromListen(listen)
}

func healthcheckURLFromListen(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return "http://127.0.0.1:8420" + healthzPath
	}
	switch strings.TrimSpace(host) {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	return "http://" + net.JoinHostPort(host, port) + healthzPath
}

// runHealthcheckProbe 向目标探针发起轻量 HTTP GET（禁用环境变量代理，避免 HTTP_PROXY 劫持本机探活）。
func runHealthcheckProbe(ctx context.Context, targetURL string) error {
	probeCtx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return fmt.Errorf("构造健康检查请求失败: %w", err)
	}
	client := &http.Client{
		Timeout: healthcheckTimeout,
		Transport: &http.Transport{
			Proxy:             nil,
			DisableKeepAlives: true,
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("健康检查请求失败 (%s): %w", targetURL, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, healthcheckDrainLimit))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("健康检查返回非 200 状态码 (%s): %d", targetURL, resp.StatusCode)
	}
	return nil
}
