package httpapi

// 独立 AI 客户端凭据的 HTTP 集成测试：管理员会话兼容、scope 允许/拒绝、
// 写审计（成功与拒绝都记录）与轮换/撤销（ADR-0057 P1）。使用临时 SQLite +
// 合成数据，不访问真实库。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/thumbnail"
)

// aiHTTPEnv 是 AI 凭据测试的最小完整服务端环境（与生产同款 New 装配 +
// 一次 admin setup 拿管理员 token）。
type aiHTTPEnv struct {
	s          *Server
	ts         *httptest.Server
	adminToken string
	q          *db.Queries
}

func newAIHTTPEnv(t *testing.T) *aiHTTPEnv {
	t.Helper()
	return newAIHTTPEnvWithConfig(t, nil)
}

// newAIHTTPEnvWithConfig 允许用例覆盖 AI 限流等配置（其余装配与生产同款）。
func newAIHTTPEnvWithConfig(t *testing.T, aiCfg *config.AIConfig) *aiHTTPEnv {
	t.Helper()
	dataDir := t.TempDir()
	conn, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("迁移测试库失败: %v", err)
	}
	q := db.New(conn)
	cfg := &config.Config{DataDir: dataDir}
	if aiCfg != nil {
		cfg.AI = *aiCfg
	}
	apisrv, err := New(Deps{
		Conn: conn, Queries: q, Bus: events.NewBus(nil, 0), Cfg: cfg,
		Thumbs:      thumbnail.NewGenerator(dataDir, nil, thumbnail.Options{}),
		MediaSecret: []byte("test-secret-0123456789abcdef0123456789"),
	})
	if err != nil {
		t.Fatalf("组装服务失败: %v", err)
	}
	ts := httptest.NewServer(apisrv.Handler())
	t.Cleanup(ts.Close)

	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json",
		strings.NewReader("{\"password\":\"ai-test-password\"}"))
	if err != nil {
		t.Fatalf("setup 请求失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup 期望 201，得到 %d", resp.StatusCode)
	}
	var tokenBody map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&tokenBody); err != nil || tokenBody["token"] == "" {
		t.Fatalf("setup 未返回 token: %v", err)
	}
	return &aiHTTPEnv{s: apisrv, ts: ts, adminToken: tokenBody["token"], q: q}
}

// createClient 直接经 aiauth 服务创建客户端（管理面等价于本地 CLI）。
func (e *aiHTTPEnv) createClient(t *testing.T, label string, scopes []aiauth.Scope, devices []string) (aiauth.Client, string) {
	t.Helper()
	client, token, err := e.s.aiAuth.CreateClient(context.Background(), aiauth.CreateClientInput{
		Label: label, Scopes: scopes, DeviceIDs: devices,
	})
	if err != nil {
		t.Fatalf("创建 AI 客户端失败: %v", err)
	}
	return client, token
}

// request 发一次请求；token 为空表示不带 Authorization。
func (e *aiHTTPEnv) request(t *testing.T, method, path, token string, body io.Reader, contentType string, headers map[string]string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, e.ts.URL+path, body)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s %s 失败: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应体失败: %v", err)
	}
	return resp.StatusCode, data
}

// audits 读取某客户端最近审计行（按 created_at DESC, id DESC）。
func (e *aiHTTPEnv) audits(t *testing.T, clientID string) []db.AiAudit {
	t.Helper()
	rows, err := e.q.ListAiAuditByClient(context.Background(), db.ListAiAuditByClientParams{
		ClientID: clientID, Limit: 50,
	})
	if err != nil {
		t.Fatalf("读取审计失败: %v", err)
	}
	return rows
}

// errorCode 解析协议 Error.code。
func aiErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var apiErr gen.Error
	if err := json.Unmarshal(body, &apiErr); err != nil {
		t.Fatalf("解析错误响应失败: %v", err)
	}
	return apiErr.Code
}

func TestAIClientScopeAllowAndWriteAudit(t *testing.T) {
	env := newAIHTTPEnv(t)
	client, token := env.createClient(t, "executor", []aiauth.Scope{
		aiauth.ScopeRead, aiauth.ScopeTagWrite,
	}, nil)

	createBody := `{"name":"ai-tag-1"}`
	status, body := env.request(t, http.MethodPost, "/api/v1/tags", token,
		strings.NewReader(createBody), "application/json", map[string]string{"X-Request-Id": "ai-req-1"})
	if status != http.StatusCreated {
		t.Fatalf("AI 创建标签期望 201，得到 %d: %s", status, body)
	}
	if status, body = env.request(t, http.MethodGet, "/api/v1/tags", token, nil, "", nil); status != http.StatusOK {
		t.Fatalf("AI 读标签列表期望 200，得到 %d: %s", status, body)
	}
	if status, body = env.request(t, http.MethodGet, "/api/v1/libraries", token, nil, "", nil); status != http.StatusOK {
		t.Fatalf("AI read scope 读库列表期望 200，得到 %d: %s", status, body)
	}

	// 审计：一条写请求、请求 ID 透传、动作=所需 scope。
	rows := env.audits(t, client.ID)
	if len(rows) != 1 {
		t.Fatalf("AI 写请求审计条数 = %d，期望 1", len(rows))
	}
	audit := rows[0]
	if audit.Method != http.MethodPost || audit.Path != "/api/v1/tags" ||
		audit.Action != "tag.write" || audit.StatusCode != http.StatusCreated ||
		audit.RequestID != "ai-req-1" {
		t.Fatalf("审计字段异常: %+v", audit)
	}

	// 管理员会话不受 scope 限制，且不写 AI 审计表。
	status, body = env.request(t, http.MethodPost, "/api/v1/tags", env.adminToken,
		strings.NewReader(`{"name":"admin-tag-1"}`), "application/json", nil)
	if status != http.StatusCreated {
		t.Fatalf("管理员创建标签期望 201，得到 %d: %s", status, body)
	}
	if rows = env.audits(t, client.ID); len(rows) != 1 {
		t.Fatalf("管理员请求不应写入 AI 审计，审计条数 = %d", len(rows))
	}
}

func TestAIClientDeniedWritesAudited(t *testing.T) {
	env := newAIHTTPEnv(t)
	client, token := env.createClient(t, "readonly", []aiauth.Scope{aiauth.ScopeRead}, nil)

	// 已映射但缺 scope：source.write。
	status, body := env.request(t, http.MethodPut, "/api/v1/sources/custom", token,
		strings.NewReader(`{"names":["test"]}`), "application/json", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("缺少 source.write 期望 403 FORBIDDEN_SCOPE，得到 %d: %s", status, body)
	}
	// 已映射但缺 scope：tag.write（2026-11-08 起标签写面向 AI 开放）。
	status, body = env.request(t, http.MethodPost, "/api/v1/tags", token,
		strings.NewReader(`{"name":"synthetic"}`), "application/json", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("缺少 tag.write 期望 403 FORBIDDEN_SCOPE，得到 %d: %s", status, body)
	}
	// 仍未映射的写请求（配置修改仅限管理员）：默认拒绝，审计动作 admin。
	status, body = env.request(t, http.MethodPut, "/api/v1/config", token,
		strings.NewReader("{}"), "application/json", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("未映射写请求期望 403 FORBIDDEN_SCOPE，得到 %d: %s", status, body)
	}
	// 读请求缺 backup.export：403 且不写审计（审计只覆盖写请求）。
	status, body = env.request(t, http.MethodGet, "/api/v1/backups", token, nil, "", nil)
	if status != http.StatusForbidden {
		t.Fatalf("缺 backup.export 读取期望 403，得到 %d: %s", status, body)
	}

	rows := env.audits(t, client.ID)
	if len(rows) != 3 {
		t.Fatalf("被拒绝写请求审计条数 = %d，期望 3", len(rows))
	}
	actions := map[string]db.AiAudit{rows[0].Action: rows[0], rows[1].Action: rows[1], rows[2].Action: rows[2]}
	if entry, ok := actions["source.write"]; !ok || entry.StatusCode != http.StatusForbidden {
		t.Fatalf("缺少 source.write 拒绝审计: %+v", actions)
	}
	if entry, ok := actions["tag.write"]; !ok || entry.StatusCode != http.StatusForbidden {
		t.Fatalf("缺少 tag.write 的拒绝审计缺失: %+v", actions)
	}
	if entry, ok := actions["admin"]; !ok || entry.StatusCode != http.StatusForbidden {
		t.Fatalf("未映射写请求审计动作应为 admin: %+v", actions)
	}
}

func TestAIClientTokenRotationAndRevocation(t *testing.T) {
	env := newAIHTTPEnv(t)
	client, token := env.createClient(t, "rotating", []aiauth.Scope{aiauth.ScopeRead}, nil)
	if status, _ := env.request(t, http.MethodGet, "/api/v1/libraries", token, nil, "", nil); status != http.StatusOK {
		t.Fatalf("轮换前 token 期望 200，得到 %d", status)
	}

	_, newToken, err := env.s.aiAuth.RotateClient(context.Background(), client.ID)
	if err != nil {
		t.Fatalf("轮换客户端失败: %v", err)
	}
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", token, nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("旧 token 轮换后期望 401，得到 %d: %s", status, body)
	}
	if status, _ := env.request(t, http.MethodGet, "/api/v1/libraries", newToken, nil, "", nil); status != http.StatusOK {
		t.Fatalf("新 token 期望 200，得到 %d", status)
	}

	if err := env.s.aiAuth.RevokeClient(context.Background(), client.ID); err != nil {
		t.Fatalf("撤销客户端失败: %v", err)
	}
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", newToken, nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("撤销后 token 期望 401，得到 %d: %s", status, body)
	}
}

func TestAdminAndInvalidBearerUnchanged(t *testing.T) {
	env := newAIHTTPEnv(t)
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", "", nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("无 token 期望 401，得到 %d: %s", status, body)
	}
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", "not-a-real-token", nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("非法 token 期望 401，得到 %d: %s", status, body)
	}
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", env.adminToken, nil, "", nil); status != http.StatusOK {
		t.Fatalf("管理员会话期望 200，得到 %d: %s", status, body)
	}
}

// TestAIClientTagManagementAdminOnly 锁定 T-04 安全红线：AI 凭据持有 tag.write 与
// asset.delete 仍不能调用 PATCH/DELETE /api/v1/tags/{tagId}（返回 403 FORBIDDEN_SCOPE
// 并记审计），仅管理员会话可改树/隐标签/删标签池。
func TestAIClientTagManagementAdminOnly(t *testing.T) {
	env := newAIHTTPEnv(t)
	client, token := env.createClient(t, "tagger", []aiauth.Scope{
		aiauth.ScopeRead, aiauth.ScopeTagWrite, aiauth.ScopeAssetDelete,
	}, nil)

	// AI 持有 tag.write 允许新建标签。
	status, body := env.request(t, http.MethodPost, "/api/v1/tags", token,
		strings.NewReader(`{"name":"ai-scoped-tag","scope":"image"}`), "application/json", nil)
	if status != http.StatusCreated {
		t.Fatalf("AI 新建标签期望 201，得到 %d: %s", status, body)
	}
	var created gen.Tag
	if err := json.Unmarshal(body, &created); err != nil || created.Id == nil {
		t.Fatalf("解析新建标签失败: %v (%s)", err, body)
	}
	tagID := *created.Id

	// AI 调用 PATCH / DELETE 标签池均返回 403 FORBIDDEN_SCOPE。
	status, body = env.request(t, http.MethodPatch, "/api/v1/tags/"+tagID, token,
		strings.NewReader(`{"hidden":true}`), "application/json", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("AI PATCH 标签期望 403 FORBIDDEN_SCOPE，得到 %d: %s", status, body)
	}
	status, body = env.request(t, http.MethodDelete, "/api/v1/tags/"+tagID, token, nil, "", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("AI DELETE 标签期望 403 FORBIDDEN_SCOPE，得到 %d: %s", status, body)
	}

	// 审计记录两次被拒的管理操作（action=admin）。
	rows := env.audits(t, client.ID)
	deniedAdmin := 0
	for _, r := range rows {
		if r.StatusCode == http.StatusForbidden && r.Action == "admin" {
			deniedAdmin++
		}
	}
	if deniedAdmin != 2 {
		t.Fatalf("期望 2 条被拒 admin 审计，得到 %d: %+v", deniedAdmin, rows)
	}

	// 管理员会话允许 PATCH 与 DELETE。
	status, body = env.request(t, http.MethodPatch, "/api/v1/tags/"+tagID, env.adminToken,
		strings.NewReader(`{"hidden":true}`), "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("管理员 PATCH 标签期望 200，得到 %d: %s", status, body)
	}
	status, body = env.request(t, http.MethodDelete, "/api/v1/tags/"+tagID, env.adminToken, nil, "", nil)
	if status != http.StatusNoContent {
		t.Fatalf("管理员 DELETE 标签期望 204，得到 %d: %s", status, body)
	}
}
