package httpapi

// 系统面板与 /metrics 端点测试：注入假采集函数/假 handler，锁定
// 鉴权（401）、未装配（503）、部分采集失败仍 200（sysmon 错误哲学）、
// 响应 JSON 的协议字段形状（含 perCore）。
// 不依赖媒体文件/扫描器/ffmpeg——系统端点只依赖鉴权体系与两个注入点。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/applog"
	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/thumbnail"
)

// newSystemEnv 建系统端点最小环境并完成 setup 拿 Bearer token，
// 返回测试服务器与 token。cfgMods 按需调整服务端配置（如 devMode
// 两态用例改 AuthDevMode）；不传 = 全默认配置，既有用例零感知。
func newSystemEnv(t *testing.T, sysStatus func(context.Context) (sysmon.SystemStatus, error), metrics http.HandlerFunc, cfgMods ...func(*config.Config)) (*httptest.Server, string) {
	t.Helper()
	dataDir := t.TempDir()
	conn, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	cfg := &config.Config{DataDir: dataDir}
	for _, mod := range cfgMods {
		mod(cfg)
	}
	apisrv, err := New(Deps{
		Conn: conn, Queries: db.New(conn), Bus: events.NewBus(nil, 0),
		Cfg:       cfg,
		Thumbs:    thumbnail.NewGenerator(dataDir, nil, thumbnail.Options{}),
		SysStatus: sysStatus, Metrics: metrics,
		MediaSecret: []byte("test-secret-0123456789abcdef0123456789"),
	})
	if err != nil {
		t.Fatalf("组装服务失败: %v", err)
	}
	ts := httptest.NewServer(apisrv.Handler())
	t.Cleanup(ts.Close)

	body := `{"password":"system-test-pass"}`
	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("setup 请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup 期望 201，得到 %d", resp.StatusCode)
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tok); err != nil || tok.Token == "" {
		t.Fatalf("setup 未返回 token: %v", err)
	}
	return ts, tok.Token
}

// fakeSystemStatus 是固定假快照：覆盖全部协议字段（含 perCore 三核），
// 字段形状断言以它为准。
func fakeSystemStatus() sysmon.SystemStatus {
	return sysmon.SystemStatus{
		CPUPercent:   12.5,
		PerCore:      []float64{10, 20, 7.5},
		MemUsedBytes: 100, MemTotalBytes: 200,
		Disks:      []sysmon.DiskUsage{{Mount: "/media", UsedBytes: 1, TotalBytes: 2}},
		NetRxBytes: 300, NetTxBytes: 400,
		UptimeSeconds: 5,
		Version:       "test-v1",
	}
}

func TestSystemStatusOK(t *testing.T) {
	ts, token := newSystemEnv(t, func(context.Context) (sysmon.SystemStatus, error) {
		return fakeSystemStatus(), nil
	}, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d, 期望 200", resp.StatusCode)
	}
	var got map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	// 字段名与 api/openapi.yaml SystemStatus 逐一对齐；perCore 是本次
	// 接线新增字段，形状（数组、逐核数值）在此锁定。
	if v, ok := got["cpuPercent"].(float64); !ok || v != 12.5 {
		t.Errorf("cpuPercent = %v, 期望 12.5", got["cpuPercent"])
	}
	for _, key := range []string{"appRxBytes", "appTxBytes"} {
		if value, ok := got[key].(float64); !ok || value < 0 {
			t.Errorf("missing nonnegative application traffic: %s=%v", key, got[key])
		}
	}

	perCore, ok := got["perCore"].([]any)
	if !ok || len(perCore) != 3 || perCore[0].(float64) != 10 || perCore[2].(float64) != 7.5 {
		t.Errorf("perCore = %v, 期望 [10 20 7.5]", got["perCore"])
	}
	disks, ok := got["disks"].([]any)
	if !ok || len(disks) != 1 || disks[0].(map[string]any)["mount"] != "/media" {
		t.Errorf("disks = %v, 期望一项 mount=/media", got["disks"])
	}
	if got["version"] != "test-v1" || got["uptimeSeconds"].(float64) != 5 {
		t.Errorf("version/uptimeSeconds = %v/%v, 期望 test-v1/5", got["version"], got["uptimeSeconds"])
	}
	rt, ok := got["runtime"].(map[string]any)
	if !ok || rt["goroutines"].(float64) <= 0 {
		t.Errorf("SystemStatus 应包含 runtime 诊断快照，得到 %v", got["runtime"])
	}
}

// TestSystemStatusDevMode：devMode 布尔透出服务端 cfg.AuthDevMode
// （开/关两态都必须出现在响应里，不能只透 true）——Web 维护页
// 「开发模式未关」提醒条的数据源。
func TestSystemStatusDevMode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		devMode bool
	}{
		{"开启", true},
		{"关闭", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts, token := newSystemEnv(t, func(context.Context) (sysmon.SystemStatus, error) {
				return fakeSystemStatus(), nil
			}, nil, func(cfg *config.Config) { cfg.AuthDevMode = tc.devMode })
			req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/status", nil)
			if err != nil {
				t.Fatalf("构造请求失败: %v", err)
			}
			req.Header.Set("Authorization", "Bearer "+token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("请求失败: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("状态码 = %d, 期望 200", resp.StatusCode)
			}
			var got struct {
				DevMode *bool `json:"devMode"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("解析响应失败: %v", err)
			}
			if got.DevMode == nil || *got.DevMode != tc.devMode {
				t.Errorf("devMode = %v, 期望 %v（指针缺失同样算失败：字段必须透出）", got.DevMode, tc.devMode)
			}
		})
	}
}

// TestSystemStatusPartialError 锁定"部分采集失败仍 200"契约：
// sysmon 快照的聚合错误（单项失败）不应让面板整体 500。
func TestSystemStatusPartialError(t *testing.T) {
	ts, token := newSystemEnv(t, func(context.Context) (sysmon.SystemStatus, error) {
		return fakeSystemStatus(), errors.New("采集磁盘 /media: 失联")
	}, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("部分失败仍应 200，得到 %d", resp.StatusCode)
	}
}

// TestSystemStatusUnauthorized：系统面板走 Bearer（协议未标 security: []）。
func TestSystemStatusUnauthorized(t *testing.T) {
	ts, _ := newSystemEnv(t, func(context.Context) (sysmon.SystemStatus, error) {
		return fakeSystemStatus(), nil
	}, nil)
	resp, err := http.Get(ts.URL + "/api/v1/system/status")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 token 期望 401，得到 %d", resp.StatusCode)
	}
}

// TestSystemStatusUnavailable：未装配（SysStatus nil）显式 503 而非 panic。
func TestSystemStatusUnavailable(t *testing.T) {
	ts, token := newSystemEnv(t, nil, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("未装配期望 503，得到 %d", resp.StatusCode)
	}
}

// TestMetricsOK：/metrics 透传注入的 handler 输出（内容零加工）。
func TestMetricsOK(t *testing.T) {
	ts, token := newSystemEnv(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("http_requests_total 42\n"))
	}))
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d, 期望 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读响应失败: %v", err)
	}
	if !strings.Contains(string(body), "http_requests_total 42") {
		t.Errorf("指标输出被篡改: %q", body)
	}
}

func TestMetricsUnauthorized(t *testing.T) {
	ts, _ := newSystemEnv(t, nil, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("x"))
	}))
	resp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 token 期望 401，得到 %d", resp.StatusCode)
	}
}

func TestMetricsUnavailable(t *testing.T) {
	ts, token := newSystemEnv(t, nil, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("未装配期望 503，得到 %d", resp.StatusCode)
	}
}

// TestSystemDiagnosticsAndLogs 验证 OBS-4 /api/v1/system/diagnostics 与 /api/v1/system/logs
// 契约：返回内核诊断、脱敏结构化日志与零宿主机路径暴露。
func TestSystemDiagnosticsAndLogs(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "qimeng.db")
	conn, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	logDir := filepath.Join(dataDir, "logs")
	now := time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC)
	logStore, err := applog.NewRotatingStore(applog.Options{
		LogDir: logDir,
		Level:  slog.LevelInfo,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("创建 RotatingStore 失败: %v", err)
	}
	t.Cleanup(func() { _ = logStore.Close() })
	logger := slog.New(logStore)
	fakeBearer := "demo" + strings.Repeat("c", 10)
	logger.Info("服务就绪", "requestId", "req-boot")
	logger.Error(`读取失败 Bearer `+fakeBearer+` path=C:\Users\alice\sample.db`, "requestId", "req-err-1")
	logStore.RecordSlowRequest(now)

	budget := bgbudget.New(bgbudget.Options{Now: func() time.Time { return now }})
	budget.TouchForeground()

	cfg := &config.Config{DataDir: dataDir, DbPath: dbPath}
	apisrv, err := New(Deps{
		Conn: conn, Queries: db.New(conn), Bus: events.NewBus(logger, 0),
		Cfg: cfg, Thumbs: thumbnail.NewGenerator(dataDir, logger, thumbnail.Options{}),
		MediaSecret: []byte("test-secret-0123456789abcdef0123456789"),
		Logger:      logger, LogStore: logStore, BgBudget: budget,
		Now: func() time.Time { return now.Add(30 * time.Second) }, Version: "0.2.4-test",
	})
	if err != nil {
		t.Fatalf("组装服务失败: %v", err)
	}
	ts := httptest.NewServer(apisrv.Handler())
	t.Cleanup(ts.Close)

	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", strings.NewReader(`{"password":"diag-test-password"}`))
	if err != nil {
		t.Fatalf("setup 失败: %v", err)
	}
	var tok struct{ Token string }
	_ = json.NewDecoder(resp.Body).Decode(&tok)
	_ = resp.Body.Close()

	// 1. GET /api/v1/system/diagnostics：零宿主机路径，包含运行态与错误/慢请求计数。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/diagnostics", nil)
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	dResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /system/diagnostics 失败: %v", err)
	}
	dRaw, _ := io.ReadAll(dResp.Body)
	_ = dResp.Body.Close()
	if dResp.StatusCode != http.StatusOK {
		t.Fatalf("diagnostics 期望 200，得到 %d %s", dResp.StatusCode, dRaw)
	}
	if strings.Contains(string(dRaw), dataDir) || strings.Contains(string(dRaw), "qimeng.db") {
		t.Fatalf("diagnostics 不得暴露宿主机路径: %s", dRaw)
	}
	var diag map[string]any
	if err := json.Unmarshal(dRaw, &diag); err != nil {
		t.Fatalf("解码 diagnostics 失败: %v", err)
	}
	rt := diag["runtime"].(map[string]any)
	if rt["recentErrors"].(float64) < 1 || rt["recentSlowRequests"].(float64) < 1 || rt["dbBytes"].(float64) <= 0 {
		t.Fatalf("runtime 诊断指标异常: %+v", rt)
	}

	// 2. GET /api/v1/system/logs：按级别/关键词查询并严格脱敏。
	lReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/logs?level=error&q=req-err-1&limit=10", nil)
	lReq.Header.Set("Authorization", "Bearer "+tok.Token)
	lResp, err := http.DefaultClient.Do(lReq)
	if err != nil {
		t.Fatalf("GET /system/logs 失败: %v", err)
	}
	lRaw, _ := io.ReadAll(lResp.Body)
	_ = lResp.Body.Close()
	if lResp.StatusCode != http.StatusOK {
		t.Fatalf("system/logs 期望 200，得到 %d %s", lResp.StatusCode, lRaw)
	}
	if strings.Contains(string(lRaw), fakeBearer) || strings.Contains(string(lRaw), "alice") || strings.Contains(string(lRaw), logDir) {
		t.Fatalf("system/logs 泄露敏感信息或路径: %s", lRaw)
	}
	var logPage struct {
		Items              []map[string]any `json:"items"`
		TotalMatched       int              `json:"totalMatched"`
		FileLoggingEnabled bool             `json:"fileLoggingEnabled"`
	}
	if err := json.Unmarshal(lRaw, &logPage); err != nil {
		t.Fatalf("解码 system/logs 失败: %v", err)
	}
	if !logPage.FileLoggingEnabled || logPage.TotalMatched != 1 || len(logPage.Items) != 1 {
		t.Fatalf("system/logs 查询结果异常: %+v", logPage)
	}

	// 3. 非法 since 返回 400。
	badReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/logs?since=not-a-time", nil)
	badReq.Header.Set("Authorization", "Bearer "+tok.Token)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("非法 since 请求失败: %v", err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 since 期望 400，得到 %d", badResp.StatusCode)
	}
}

// TestSystemDiagnosticsLocalIngestReadiness 验证 BL-MCP-1：/api/v1/system/diagnostics
// 返回 localIngestReady 与 localIngestRootCount，且绝不回显任何真实本机路径。
func TestSystemDiagnosticsLocalIngestReadiness(t *testing.T) {
	t.Run("未配置读根", func(t *testing.T) {
		ts, token := newSystemEnv(t, nil, nil)
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/diagnostics", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("diagnostics 状态码 = %d, want 200", resp.StatusCode)
		}
		var got struct {
			LocalIngestReady     *bool `json:"localIngestReady"`
			LocalIngestRootCount *int  `json:"localIngestRootCount"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.LocalIngestReady == nil || *got.LocalIngestReady || got.LocalIngestRootCount == nil || *got.LocalIngestRootCount != 0 {
			t.Fatalf("未配置读根应返回 false/0, got=%s", raw)
		}
	})

	t.Run("已配置多个读根且零路径泄露", func(t *testing.T) {
		rootA := t.TempDir()
		rootB := t.TempDir()
		ts, token := newSystemEnv(t, nil, nil, func(cfg *config.Config) {
			cfg.IngestLocal.ReadRoots = []string{rootA, " ", rootB, "."}
		})
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/diagnostics", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("diagnostics 状态码 = %d, want 200", resp.StatusCode)
		}
		if strings.Contains(string(raw), rootA) || strings.Contains(string(raw), rootB) {
			t.Fatalf("diagnostics 严禁回显真实读根路径: %s", raw)
		}
		var got struct {
			LocalIngestReady     *bool `json:"localIngestReady"`
			LocalIngestRootCount *int  `json:"localIngestRootCount"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.LocalIngestReady == nil || !*got.LocalIngestReady || got.LocalIngestRootCount == nil || *got.LocalIngestRootCount != 2 {
			t.Fatalf("已配置 2 个有效读根应返回 true/2, got=%s", raw)
		}
	})
}
