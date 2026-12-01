package scanner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func writeBytesWithTime(t *testing.T, path string, data []byte, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写测试文件失败: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("设置测试文件时间失败: %v", err)
	}
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// TestReconcileHashPreservesIdentityAcrossRenameAndMtimeChange 验证 P4-3a：
// 旧资产已有 content_sha256 时，即使搬家改名且 mtime 改变，仍按哈希精确续接原 asset_id，
// 保留历史关联、保留哈希并同步更新 mtime，使二次扫描 100% 命中 size+mtime 快路径。
func TestReconcileHashPreservesIdentityAcrossRenameAndMtimeChange(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	payload := bytes.Repeat([]byte("hash-move-identity-payload-"), 64)
	t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	oldAbs := filepath.Join(env.lib.RootPath, "dirA", "origin.jpg")
	writeBytesWithTime(t, oldAbs, payload, t1)

	res1, err := env.s.Scan(ctx, env.lib)
	if err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	if res1.Added != 1 {
		t.Fatalf("首次扫描 Added = %d, want 1", res1.Added)
	}
	orig, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "dirA/origin.jpg"})
	if err != nil {
		t.Fatalf("查询原资产失败: %v", err)
	}
	wantHash := sha256HexBytes(payload)
	if err := store.SetAssetContentSHA256(ctx, env.conn, orig.AssetID, wantHash); err != nil {
		t.Fatalf("写入原资产哈希失败: %v", err)
	}
	// 挂载收藏记录验证搬家后关联不丢失。
	if _, err := env.q.AddFavorite(ctx, db.AddFavoriteParams{AssetID: orig.AssetID, CreatedAt: store.FormatTimestamp(t1)}); err != nil {
		t.Fatalf("写入收藏失败: %v", err)
	}

	// 模拟跨目录搬家 + 改名 + mtime 改变（旧逻辑 size+mtime 会丢失身份）。
	if err := os.Remove(oldAbs); err != nil {
		t.Fatalf("删除旧路径失败: %v", err)
	}
	t2 := t1.Add(2 * time.Hour)
	newAbs := filepath.Join(env.lib.RootPath, "dirB", "moved_renamed.jpg")
	writeBytesWithTime(t, newAbs, payload, t2)

	res2, err := env.s.Scan(ctx, env.lib)
	if err != nil {
		t.Fatalf("搬家后扫描失败: %v", err)
	}
	if res2.Moved != 1 || res2.Added != 0 || res2.Removed != 0 {
		t.Fatalf("搬家后计数异常: %+v, want Moved=1 Added=0 Removed=0", res2)
	}

	moved, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "dirB/moved_renamed.jpg"})
	if err != nil {
		t.Fatalf("按新路径查询资产失败: %v", err)
	}
	if moved.AssetID != orig.AssetID {
		t.Fatalf("搬家后 asset_id 丢失: got %s, want %s", moved.AssetID, orig.AssetID)
	}
	if !moved.ContentSha256.Valid || moved.ContentSha256.String != wantHash {
		t.Fatalf("搬家后 content_sha256 异常: %+v, want %s", moved.ContentSha256, wantHash)
	}
	if moved.Mtime != store.FormatTimestamp(t2) {
		t.Fatalf("搬家后 mtime 未同步: got %s, want %s", moved.Mtime, store.FormatTimestamp(t2))
	}
	fav, err := env.q.IsFavorite(ctx, orig.AssetID)
	if err != nil || fav != 1 {
		t.Fatalf("搬家后收藏关联丢失: fav=%d err=%v", fav, err)
	}

	// 再次扫描应 100% 命中 size+mtime 零读盘快路径，零变更且保留哈希。
	res3, err := env.s.Scan(ctx, env.lib)
	if err != nil {
		t.Fatalf("复扫失败: %v", err)
	}
	if res3.Added != 0 || res3.Updated != 0 || res3.Moved != 0 || res3.Removed != 0 {
		t.Fatalf("复扫未命中快路径: %+v", res3)
	}
}

// TestReconcileSameSizeDifferentHashRefusesIdentityMerge 验证 P4-3a 红线：
// 旧资产已有 content_sha256 时，同大小甚至同 mtime 但哈希不同的新文件绝不误续接身份。
func TestReconcileSameSizeDifferentHashRefusesIdentityMerge(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	sameTime := time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC)
	dataA := bytes.Repeat([]byte("A"), 512)
	dataB := bytes.Repeat([]byte("B"), 512)
	oldAbs := filepath.Join(env.lib.RootPath, "a.jpg")
	writeBytesWithTime(t, oldAbs, dataA, sameTime)

	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	orig, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "a.jpg"})
	if err != nil {
		t.Fatalf("查询原资产失败: %v", err)
	}
	if err := store.SetAssetContentSHA256(ctx, env.conn, orig.AssetID, sha256HexBytes(dataA)); err != nil {
		t.Fatalf("写入原资产哈希失败: %v", err)
	}

	// 删除 a.jpg，写入同大小同 mtime 但不同内容的 b.jpg。
	if err := os.Remove(oldAbs); err != nil {
		t.Fatalf("删除旧文件失败: %v", err)
	}
	writeBytesWithTime(t, filepath.Join(env.lib.RootPath, "b.jpg"), dataB, sameTime)

	res, err := env.s.Scan(ctx, env.lib)
	if err != nil {
		t.Fatalf("二次扫描失败: %v", err)
	}
	if res.Moved != 0 || res.Removed != 1 || res.Added != 1 {
		t.Fatalf("同大小异哈希不应触发移动合并: got %+v, want Moved=0 Removed=1 Added=1", res)
	}
	fresh, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "b.jpg"})
	if err != nil {
		t.Fatalf("查询新资产失败: %v", err)
	}
	if fresh.AssetID == orig.AssetID {
		t.Fatalf("同大小异哈希误续接了旧 asset_id: %s", fresh.AssetID)
	}
}

// TestReconcileNullHashFallsBackToSizeMtime 验证 P4-3a 兼容边界：
// 存量旧资产 content_sha256 为 NULL 时，优雅回落既有 size+mtime 匹配逻辑。
func TestReconcileNullHashFallsBackToSizeMtime(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	sameTime := time.Date(2026, 6, 3, 8, 30, 0, 0, time.UTC)
	payload := bytes.Repeat([]byte("legacy-no-hash-"), 32)
	oldAbs := filepath.Join(env.lib.RootPath, "legacy.jpg")
	writeBytesWithTime(t, oldAbs, payload, sameTime)

	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	orig, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "legacy.jpg"})
	if err != nil {
		t.Fatalf("查询原资产失败: %v", err)
	}
	if orig.ContentSha256.Valid && orig.ContentSha256.String != "" {
		t.Fatalf("前置条件应为 NULL 哈希, got %+v", orig.ContentSha256)
	}

	if err := os.Remove(oldAbs); err != nil {
		t.Fatalf("删除旧文件失败: %v", err)
	}
	writeBytesWithTime(t, filepath.Join(env.lib.RootPath, "sub", "legacy_moved.jpg"), payload, sameTime)

	res, err := env.s.Scan(ctx, env.lib)
	if err != nil {
		t.Fatalf("搬家后扫描失败: %v", err)
	}
	if res.Moved != 1 || res.Added != 0 || res.Removed != 0 {
		t.Fatalf("空哈希回落 size+mtime 失败: %+v", res)
	}
	moved, err := env.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: env.lib.ID, RelPath: "sub/legacy_moved.jpg"})
	if err != nil {
		t.Fatalf("按新路径查询失败: %v", err)
	}
	if moved.AssetID != orig.AssetID {
		t.Fatalf("空哈希回落未保留 asset_id: got %s, want %s", moved.AssetID, orig.AssetID)
	}
}
