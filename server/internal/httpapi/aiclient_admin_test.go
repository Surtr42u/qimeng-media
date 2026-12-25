package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/auth"
	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// TestAIClientAdminEndpoints 覆盖凭据管理 HTTP 面：管理员会话可创建/列表/
// 轮换/撤销；AI 客户端即使只读也被拒绝访问管理与审计端点；轮换后旧 token
// 立即失效。
func TestAIClientAdminEndpoints(t *testing.T) {
	env := newAIHTTPEnv(t)
	status, body := env.request(t, http.MethodPost, "/api/v1/ai-clients", env.adminToken,
		strings.NewReader(`{"label":"console","scopes":["read"]}`), "application/json", nil)
	if status != http.StatusCreated {
		t.Fatalf("创建客户端 = %d %s，期望 201", status, body)
	}
	var secret gen.AiClientSecret
	if err := json.Unmarshal(body, &secret); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	if secret.Token == "" || secret.Client.Label != "console" || secret.Client.Id == "" {
		t.Fatalf("创建响应异常: %+v", secret)
	}
	clientID := secret.Client.Id

	status, body = env.request(t, http.MethodGet, "/api/v1/ai-clients", env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("列表 = %d %s", status, body)
	}
	var list gen.AiClientList
	if err := json.Unmarshal(body, &list); err != nil || len(list.Items) != 1 || list.Items[0].Id != clientID {
		t.Fatalf("列表内容异常: %+v err=%v", list, err)
	}
	if len(list.Items[0].Scopes) != 1 || list.Items[0].Scopes[0] != gen.AiScopeRead {
		t.Fatalf("列表 scope 异常: %+v", list.Items[0].Scopes)
	}

	// 只读 AI 客户端可读业务端点，但不能读管理/审计面。
	if status, body = env.request(t, http.MethodGet, "/api/v1/libraries", secret.Token, nil, "", nil); status != http.StatusOK {
		t.Fatalf("read scope 读 libraries = %d %s", status, body)
	}
	if status, body = env.request(t, http.MethodGet, "/api/v1/ai-clients", secret.Token, nil, "", nil); status != http.StatusForbidden {
		t.Fatalf("AI 读管理面 = %d %s，期望 403", status, body)
	}
	if status, body = env.request(t, http.MethodGet, "/api/v1/ai-audit", secret.Token, nil, "", nil); status != http.StatusForbidden {
		t.Fatalf("AI 读审计面 = %d %s，期望 403", status, body)
	}

	status, body = env.request(t, http.MethodPost, "/api/v1/ai-clients/"+clientID+"/rotate", env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("轮换 = %d %s", status, body)
	}
	var rotated gen.AiClientSecret
	if err := json.Unmarshal(body, &rotated); err != nil || rotated.Token == "" || rotated.Token == secret.Token {
		t.Fatalf("轮换响应异常: %+v err=%v", rotated, err)
	}
	if status, _ = env.request(t, http.MethodGet, "/api/v1/libraries", secret.Token, nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("旧 token 轮换后 = %d，期望 401", status)
	}
	if status, body = env.request(t, http.MethodGet, "/api/v1/libraries", rotated.Token, nil, "", nil); status != http.StatusOK {
		t.Fatalf("新 token = %d %s，期望 200", status, body)
	}

	status, body = env.request(t, http.MethodDelete, "/api/v1/ai-clients/"+clientID, env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("撤销 = %d %s", status, body)
	}
	var revoked gen.AiClient
	if err := json.Unmarshal(body, &revoked); err != nil || revoked.RevokedAt == nil {
		t.Fatalf("撤销响应异常: %+v err=%v", revoked, err)
	}
	if status, _ = env.request(t, http.MethodDelete, "/api/v1/ai-clients/"+clientID, env.adminToken, nil, "", nil); status != http.StatusOK {
		t.Fatalf("重复撤销 = %d，期望 200 幂等", status)
	}
	if status, _ = env.request(t, http.MethodGet, "/api/v1/libraries", rotated.Token, nil, "", nil); status != http.StatusUnauthorized {
		t.Fatalf("撤销后 token = %d，期望 401", status)
	}
}

// TestAIClientAuditQuery 覆盖管理员审计查询：AI 写请求被拒也入账，返回
// 元数据与稳定分页游标。
func TestAIClientAuditQuery(t *testing.T) {
	env := newAIHTTPEnv(t)
	client, token := env.createClient(t, "audit-reader", []aiauth.Scope{aiauth.ScopeRead}, nil)
	for _, payload := range []string{`{"name":"synthetic"}`, `{"name":"synthetic-2"}`} {
		if status, _ := env.request(t, http.MethodPost, "/api/v1/tags", token,
			strings.NewReader(payload), "application/json", nil); status != http.StatusForbidden {
			t.Fatalf("缺少 tag.write 的写请求 = %d，期望 403", status)
		}
	}
	status, body := env.request(t, http.MethodGet, "/api/v1/ai-audit?clientId="+client.ID+"&limit=1", env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("审计查询 = %d %s", status, body)
	}
	var page gen.AiAuditList
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("解析审计失败: %v", err)
	}
	if len(page.Items) != 1 || page.NextCursor == nil || *page.NextCursor == "" {
		t.Fatalf("第一页 = %+v，期望 1 项且有游标", page)
	}
	item := page.Items[0]
	if item.ClientId != client.ID || item.Action != "tag.write" || item.StatusCode != http.StatusForbidden || item.Method != http.MethodPost {
		t.Fatalf("审计条目异常: %+v", item)
	}
	status, body = env.request(t, http.MethodGet, "/api/v1/ai-audit?clientId="+client.ID+"&limit=1&cursor="+*page.NextCursor, env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("审计第二页 = %d %s", status, body)
	}
	var second gen.AiAuditList
	if err := json.Unmarshal(body, &second); err != nil || len(second.Items) != 1 || second.Items[0].Id == item.Id {
		t.Fatalf("第二页异常: %+v err=%v", second, err)
	}
}

// TestAIClientRateLimit 覆盖按客户端限流：突发用尽 429 RATE_LIMITED，且
// 只有 AI 客户端受此限流（管理员会话不受影响）。
func TestAIClientRateLimit(t *testing.T) {
	env := newAIHTTPEnvWithConfig(t, &config.AIConfig{RateLimitPerMinute: 60, RateLimitBurst: 2})
	_, token := env.createClient(t, "rate-limited", []aiauth.Scope{aiauth.ScopeRead}, nil)
	for i := 0; i < 2; i++ {
		if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", token, nil, "", nil); status != http.StatusOK {
			t.Fatalf("第 %d 次请求 = %d %s，期望 200", i+1, status, body)
		}
	}
	status, body := env.request(t, http.MethodGet, "/api/v1/libraries", token, nil, "", nil)
	if status != http.StatusTooManyRequests || aiErrorCode(t, body) != codeRateLimited {
		t.Fatalf("超限请求 = %d %s，期望 429 RATE_LIMITED", status, body)
	}
	if status, body := env.request(t, http.MethodGet, "/api/v1/libraries", env.adminToken, nil, "", nil); status != http.StatusOK {
		t.Fatalf("管理员会话不应被 AI 限流影响: %d %s", status, body)
	}
}

// TestRequiredAIScopeAssetSubroutes 覆盖资产子路由的映射顺序：解绑标签是
// asset.write，删除资产才是 asset.delete；删除回收站/清空同样走 asset.delete。
func TestRequiredAIScopeAssetSubroutes(t *testing.T) {
	cases := []struct {
		method string
		path   string
		scope  aiauth.Scope
		mapped bool
	}{
		{http.MethodDelete, "/api/v1/assets/a1/tags/alice", aiauth.ScopeAssetWrite, true},
		{http.MethodDelete, "/api/v1/assets/a1/timeline-tags/t1", aiauth.ScopeAssetWrite, true},
		{http.MethodPut, "/api/v1/assets/a1/tags", aiauth.ScopeAssetWrite, true},
		{http.MethodPut, "/api/v1/assets/a1/source-characters", aiauth.ScopeAssetWrite, true},
		{http.MethodPost, "/api/v1/assets/a1/timeline-tags", aiauth.ScopeAssetWrite, true},
		{http.MethodDelete, "/api/v1/assets/a1", aiauth.ScopeAssetDelete, true},
		{http.MethodDelete, "/api/v1/trash/t1", aiauth.ScopeAssetDelete, true},
		{http.MethodDelete, "/api/v1/trash", aiauth.ScopeAssetDelete, true},
		{http.MethodPost, "/api/v1/trash/t1/restore", aiauth.ScopeTrashRestore, true},
		{http.MethodPost, "/api/v1/assets/upload", aiauth.ScopeAssetUpload, true},
		{http.MethodPost, "/api/v1/assets/a1/replace", aiauth.ScopeAssetUpload, true},
		{http.MethodGet, "/api/v1/assets/sequence-gaps", aiauth.ScopeRead, true},
		{http.MethodPost, "/api/v1/assets/batch-organize", aiauth.ScopeMediaOrganize, true},
		{http.MethodGet, "/api/v1/tags", aiauth.ScopeRead, true},
		{http.MethodPost, "/api/v1/tags", aiauth.ScopeTagWrite, true},
		{http.MethodPatch, "/api/v1/tags/t1", "", false},
		{http.MethodDelete, "/api/v1/tags/t1", "", false},
		{http.MethodPut, "/api/v1/sources/custom", aiauth.ScopeSourceWrite, true},
		{http.MethodPost, "/api/v1/libraries", aiauth.ScopeLibraryWrite, true},
		{http.MethodPut, "/api/v1/libraries/lib1/allowed-media-types", aiauth.ScopeLibraryWrite, true},
		{http.MethodPost, "/api/v1/libraries/lib1/ingest-local/batch", aiauth.ScopeLibraryWrite, true},
		{http.MethodGet, "/api/v1/authors/a1/profile/avatar", aiauth.ScopeRead, true},
		{http.MethodPut, "/api/v1/authors/a1/profile", aiauth.ScopeAuthorWrite, true},
		{http.MethodPut, "/api/v1/authors/a1/profile/avatar", aiauth.ScopeAuthorWrite, true},
		{http.MethodDelete, "/api/v1/authors/a1", aiauth.ScopeAuthorDestructive, true},
		{http.MethodGet, "/api/v1/system/hash-backfill", aiauth.ScopeRead, true},
		{http.MethodGet, "/api/v1/system/phash-backfill", aiauth.ScopeRead, true},
		{http.MethodGet, "/api/v1/system/logs", aiauth.ScopeRead, true},
		{http.MethodGet, "/api/v1/system/diagnostics", aiauth.ScopeRead, true},
		{http.MethodGet, "/api/v1/client-logs", aiauth.ScopeRead, true},
		{http.MethodPost, "/api/v1/client-logs", "", false},
		{http.MethodPut, "/api/v1/config", "", false},
		{http.MethodGet, "/api/v1/ai-clients", "", false},
		{http.MethodPost, "/api/v1/ai-clients/clean-retired-scopes", "", false},
		{http.MethodGet, "/api/v1/ai-audit", "", false},
		{http.MethodGet, "/metrics", "", false},
		{http.MethodGet, "/api/v1/config", "", false},
		{http.MethodGet, "/api/v1/system/status", "", false},
	}
	for _, tc := range cases {
		scope, _, mapped := requiredAIScope(tc.method, tc.path)
		if mapped != tc.mapped || scope != tc.scope {
			t.Fatalf("%s %s = (%q,%v)，期望 (%q,%v)", tc.method, tc.path, scope, mapped, tc.scope, tc.mapped)
		}
	}
}

// TestAIClientAuthorAvatarScope 锁定作者离线头像缓存写入端点与 author.write scope 绑定。
func TestAIClientAuthorAvatarScope(t *testing.T) {
	const avatarBody = `{"avatarDataBase64":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="}`
	env := newAIHTTPEnv(t)
	_, readToken := env.createClient(t, "avatar-reader", []aiauth.Scope{aiauth.ScopeRead}, nil)
	_, writeToken := env.createClient(t, "avatar-writer", []aiauth.Scope{aiauth.ScopeAuthorWrite}, nil)

	status, body := env.request(t, http.MethodPut, "/api/v1/authors/missing/profile/avatar", readToken,
		strings.NewReader(avatarBody), "application/json", nil)
	if status != http.StatusForbidden || aiErrorCode(t, body) != codeForbiddenScope {
		t.Fatalf("read scope 写头像缓存 = %d %s，期望 403 FORBIDDEN_SCOPE", status, body)
	}
	status, body = env.request(t, http.MethodPut, "/api/v1/authors/missing/profile/avatar", writeToken,
		strings.NewReader(avatarBody), "application/json", nil)
	if status != http.StatusNotFound {
		t.Fatalf("author.write scope 写不存在作者头像缓存 = %d %s，期望 404（已通过 scope 门禁）", status, body)
	}
}

// TestAIClientObservabilityReadAndCleanRetiredScopes 锁定 OBS-3/OBS-4 AI read 只读诊断放行
// 与管理面隔离，及 OBS-5 POST /api/v1/ai-clients/clean-retired-scopes 仅管理员会话访问。
func TestAIClientObservabilityReadAndCleanRetiredScopes(t *testing.T) {
	env := newAIHTTPEnv(t)
	_, readToken := env.createClient(t, "obs-reader", []aiauth.Scope{aiauth.ScopeRead}, nil)

	// AI read scope 可只读访问脱敏客户端日志、服务端日志与内核诊断。
	for _, path := range []string{"/api/v1/client-logs", "/api/v1/system/logs", "/api/v1/system/diagnostics"} {
		if status, body := env.request(t, http.MethodGet, path, readToken, nil, "", nil); status != http.StatusOK {
			t.Fatalf("AI read 访问 %s = %d %s，期望 200", path, status, body)
		}
	}
	// AI 凭据仍被禁止写 client-logs、读 /system/status、/metrics、/config 与清理退役 scope。
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/client-logs"},
		{http.MethodGet, "/api/v1/system/status"},
		{http.MethodGet, "/metrics"},
		{http.MethodGet, "/api/v1/config"},
		{http.MethodPost, "/api/v1/ai-clients/clean-retired-scopes"},
	} {
		if status, body := env.request(t, tc.method, tc.path, readToken, nil, "", nil); status != http.StatusForbidden {
			t.Fatalf("AI 调用 %s %s = %d %s，期望 403", tc.method, tc.path, status, body)
		}
	}

	// 写入两条存量退役 scope 客户端行，验证管理员清理端点的 dryRun 默认与执行行为。
	ctx := context.Background()
	nowStr := store.FormatTimestamp(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	for _, row := range []db.CreateAiClientParams{
		{ID: "legacy-mixed", Label: "mixed", TokenHash: auth.TokenHash("tok-legacy-m"), ScopesJson: `["read","device.apply"]`, DeviceIdsJson: `[]`, CreatedAt: nowStr, ExpiresAt: sql.NullString{}, RevokedAt: sql.NullString{}, LastUsedAt: sql.NullString{}},
		{ID: "legacy-retired", Label: "retired-only", TokenHash: auth.TokenHash("tok-legacy-r"), ScopesJson: `["maintenance.read"]`, DeviceIdsJson: `[]`, CreatedAt: nowStr, ExpiresAt: sql.NullString{}, RevokedAt: sql.NullString{}, LastUsedAt: sql.NullString{}},
	} {
		if err := env.q.CreateAiClient(ctx, row); err != nil {
			t.Fatalf("插入存量客户端失败: %v", err)
		}
	}

	// 1. 空 body 默认 dryRun=true。
	status, body := env.request(t, http.MethodPost, "/api/v1/ai-clients/clean-retired-scopes", env.adminToken, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("默认 dryRun = %d %s", status, body)
	}
	var preview gen.CleanRetiredScopesResult
	if err := json.Unmarshal(body, &preview); err != nil || !preview.DryRun || len(preview.Cleaned) != 1 || len(preview.RetiredOnly) != 1 {
		t.Fatalf("预览结果异常: %+v err=%v", preview, err)
	}

	// 2. 显式 dryRun=false + revokeRetiredOnly=true 执行清理。
	status, body = env.request(t, http.MethodPost, "/api/v1/ai-clients/clean-retired-scopes", env.adminToken,
		strings.NewReader(`{"dryRun":false,"revokeRetiredOnly":true}`), "application/json", nil)
	if status != http.StatusOK {
		t.Fatalf("执行清理 = %d %s", status, body)
	}
	var applied gen.CleanRetiredScopesResult
	if err := json.Unmarshal(body, &applied); err != nil || applied.DryRun || len(applied.Cleaned) != 1 || len(applied.RetiredOnly) != 1 || !applied.RetiredOnly[0].Revoked {
		t.Fatalf("执行清理结果异常: %+v err=%v", applied, err)
	}
}
