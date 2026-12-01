package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/thumbnail"
)

func TestGetInstanceAnonymousHeadersAndPayload(t *testing.T) {
	env := newTestEnv(t)

	resp, err := http.Get(env.ts.URL + "/api/v1/instance")
	if err != nil {
		t.Fatalf("匿名请求 /api/v1/instance 失败: %v", err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200；body=%s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q，期望 no-store", got)
	}
	if got := resp.Header.Get("Content-Type"); got != contentTypeJSON {
		t.Errorf("Content-Type = %q，期望 %q", got, contentTypeJSON)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q，期望 nosniff", got)
	}
	if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q，期望 DENY", got)
	}

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("响应不是合法 JSON: %v (body=%s)", err, body)
	}
	if len(payload) != 2 {
		t.Fatalf("仅允许返回 instanceId 与 version 两个字段，实际: %v", payload)
	}
	instanceID, ok := payload["instanceId"].(string)
	if !ok || instanceID == "" {
		t.Fatalf("instanceId 缺失或非非空字符串: %v", payload["instanceId"])
	}
	if parsed, err := uuid.Parse(instanceID); err != nil || parsed.Version() != 4 {
		t.Fatalf("instanceId 不是合法 UUID v4: %q (%v)", instanceID, err)
	}
	version, ok := payload["version"].(string)
	if !ok || version == "" {
		t.Fatalf("version 缺失或非非空字符串: %v", payload["version"])
	}

	// 严禁泄露路径、库名或内网地址等敏感信息。
	raw := string(body)
	for _, forbidden := range []string{env.dataDir, env.media, "测试库", "127.0.0.1", "localhost"} {
		if forbidden != "" && strings.Contains(raw, forbidden) {
			t.Errorf("/api/v1/instance 响应泄露敏感信息 %q: %s", forbidden, raw)
		}
	}
}

func TestGetInstanceStableAcrossServerRestart(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "restart.db")
	conn, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}

	fetch := func(ver string) (string, string) {
		t.Helper()
		bus := events.NewBus(nil, 0)
		t.Cleanup(bus.Close)
		thumbs := thumbnail.NewGenerator(dataDir, nil, thumbnail.Options{})
		t.Cleanup(thumbs.Close)
		srv, err := New(Deps{
			Conn:        conn,
			Queries:     db.New(conn),
			Bus:         bus,
			Cfg:         &config.Config{DataDir: dataDir},
			Thumbs:      thumbs,
			MediaSecret: []byte("test-secret-0123456789abcdef0123456789"),
			Version:     ver,
		})
		if err != nil {
			t.Fatalf("构造 Server 失败: %v", err)
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/v1/instance", nil)
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("期望 200，得到 %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			InstanceID string `json:"instanceId"`
			Version    string `json:"version"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("解析响应失败: %v", err)
		}
		return out.InstanceID, out.Version
	}

	id1, ver1 := fetch("0.1.0+deadbeef1234")
	id2, ver2 := fetch("0.1.0+deadbeef1234")
	if id1 == "" || id1 != id2 {
		t.Fatalf("重启后 instanceId 不一致: %q vs %q", id1, id2)
	}
	if ver1 != "0.1.0+deadbeef1234" || ver2 != "0.1.0+deadbeef1234" {
		t.Fatalf("version 回显不匹配: %q / %q", ver1, ver2)
	}
}

func TestGetInstanceRejectsUntrustedHost(t *testing.T) {
	env := newTestEnvRaw(t)
	req, err := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/instance", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "evil.example.com"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("非白名单 Host 期望 403，得到 %d", resp.StatusCode)
	}
}
