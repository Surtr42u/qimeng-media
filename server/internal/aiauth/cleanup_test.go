package aiauth

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/auth"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func insertLegacyClientRow(t *testing.T, q *db.Queries, id, label, rawToken, scopesJSON string) {
	t.Helper()
	err := q.CreateAiClient(context.Background(), db.CreateAiClientParams{
		ID:            id,
		Label:         label,
		TokenHash:     auth.TokenHash(rawToken),
		ScopesJson:    scopesJSON,
		DeviceIdsJson: `[]`,
		CreatedAt:     store.FormatTimestamp(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)),
		ExpiresAt:     sql.NullString{},
		RevokedAt:     sql.NullString{},
		LastUsedAt:    sql.NullString{},
	})
	if err != nil {
		t.Fatalf("写入存量客户端行 %s 失败: %v", id, err)
	}
}

func TestCleanRetiredScopesDryRunExecuteIdempotentAndFailClosed(t *testing.T) {
	conn, err := store.Open(filepath.Join(t.TempDir(), "cleanup-test.db"))
	if err != nil {
		t.Fatalf("打开临时库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	q := db.New(conn)

	mixedToken := "sample-mixed-" + "01"
	retiredOnlyToken := "sample-retired-" + "02"
	unknownToken := "sample-unknown-" + "03"
	insertLegacyClientRow(t, q, "cli-mixed", "mixed-client", mixedToken, `["read","device.apply","maintenance.read","author.write"]`)
	insertLegacyClientRow(t, q, "cli-retired", "retired-only-client", retiredOnlyToken, `["backup.restore","maintenance.execute"]`)
	insertLegacyClientRow(t, q, "cli-unknown", "unknown-client", unknownToken, `["read","bogus.scope"]`)

	var logBuf bytes.Buffer
	clock := &testClock{now: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	svc, err := New(Options{
		Conn: conn, Queries: q, Now: clock.Now,
		Logger: slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	if err != nil {
		t.Fatalf("初始化服务失败: %v", err)
	}
	// 初始加载应触发退役 scope 兼容 WARN。
	if !strings.Contains(logBuf.String(), "已退役 scope") {
		t.Fatalf("初始加载应输出退役 scope WARN，得到: %s", logBuf.String())
	}

	ctx := context.Background()
	// 1. DryRun 仅预览不写库。
	preview, err := svc.CleanRetiredScopes(ctx, CleanRetiredScopesInput{DryRun: true, RevokeRetiredOnly: true})
	if err != nil {
		t.Fatalf("DryRun 失败: %v", err)
	}
	if !preview.DryRun || preview.ScannedCount != 3 || len(preview.Cleaned) != 1 || len(preview.RetiredOnly) != 1 {
		t.Fatalf("DryRun 摘要异常: %+v", preview)
	}
	if preview.RetiredOnly[0].Revoked {
		t.Fatal("DryRun 不应标记 revoked=true")
	}
	rowBefore, err := q.GetAiClient(ctx, "cli-mixed")
	if err != nil || !strings.Contains(rowBefore.ScopesJson, "device.apply") {
		t.Fatalf("DryRun 不应修改库行: %+v err=%v", rowBefore, err)
	}

	// 2. 执行清理（不撤销纯退役客户端）。
	applied, err := svc.CleanRetiredScopes(ctx, CleanRetiredScopesInput{DryRun: false, RevokeRetiredOnly: false})
	if err != nil {
		t.Fatalf("执行清理失败: %v", err)
	}
	if applied.DryRun || len(applied.Cleaned) != 1 || applied.Cleaned[0].ID != "cli-mixed" {
		t.Fatalf("清理结果异常: %+v", applied)
	}
	if len(applied.RetiredOnly) != 1 || applied.RetiredOnly[0].Revoked {
		t.Fatalf("未开启 RevokeRetiredOnly 时不应撤销纯退役客户端: %+v", applied.RetiredOnly)
	}
	rowAfter, err := q.GetAiClient(ctx, "cli-mixed")
	if err != nil || strings.Contains(rowAfter.ScopesJson, "device.apply") || !strings.Contains(rowAfter.ScopesJson, "author.write") {
		t.Fatalf("清理后 scopes_json 异常: %s err=%v", rowAfter.ScopesJson, err)
	}
	// 清理后混合客户端仍可正常鉴权且保留有效 scope。
	authed, ok := svc.Authenticate(ctx, mixedToken)
	if !ok || !authed.HasScope(ScopeRead) || !authed.HasScope(ScopeAuthorWrite) {
		t.Fatalf("清理后混合客户端鉴权失败: ok=%v client=%+v", ok, authed)
	}
	// 未知 scope 行保持 fail-closed 未被篡改且不可鉴权。
	if _, ok := svc.Authenticate(ctx, unknownToken); ok {
		t.Fatal("含未知 scope 的客户端必须继续 fail-closed 拒绝")
	}
	rowUnknown, _ := q.GetAiClient(ctx, "cli-unknown")
	if !strings.Contains(rowUnknown.ScopesJson, "bogus.scope") {
		t.Fatalf("未知 scope 行不应被修改: %s", rowUnknown.ScopesJson)
	}

	// 3. 开启 RevokeRetiredOnly 撤销纯退役客户端（绝不删行）。
	revokedRes, err := svc.CleanRetiredScopes(ctx, CleanRetiredScopesInput{DryRun: false, RevokeRetiredOnly: true})
	if err != nil {
		t.Fatalf("撤销纯退役客户端失败: %v", err)
	}
	if len(revokedRes.Cleaned) != 0 || len(revokedRes.RetiredOnly) != 1 || !revokedRes.RetiredOnly[0].Revoked {
		t.Fatalf("第二次执行应幂等且撤销纯退役客户端: %+v", revokedRes)
	}
	rowRetired, err := q.GetAiClient(ctx, "cli-retired")
	if err != nil || !rowRetired.RevokedAt.Valid {
		t.Fatalf("纯退役客户端应保留行并写入 revoked_at: %+v err=%v", rowRetired, err)
	}

	// 4. 清理掉混合客户端退役 scope 后，再次重载仅该客户端不再产生 WARN。
	logBuf.Reset()
	if err := svc.Reload(ctx); err != nil {
		t.Fatalf("Reload 失败: %v", err)
	}
	if strings.Contains(logBuf.String(), "cli-mixed") {
		t.Fatalf("已清理的混合客户端不应再触发 WARN: %s", logBuf.String())
	}

	// 5. 新建凭据仍严格拒绝退役 scope。
	if _, _, err := svc.CreateClient(ctx, CreateClientInput{
		Label:  "reject-retired",
		Scopes: []Scope{"read", "device.apply"},
	}); err == nil {
		t.Fatal("CreateClient 必须继续拒绝已退役 scope")
	}
}
