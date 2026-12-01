package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/store/db"
)

func TestMigration0027SchemaAndIndexes(t *testing.T) {
	conn, q := openTestDB(t)
	ctx := context.Background()

	if !columnExists(t, conn, "assets", "content_sha256") {
		t.Fatal("0027 缺少 assets.content_sha256 列")
	}
	if !columnExists(t, conn, "assets", "content_version") {
		t.Fatal("0027 缺少 assets.content_version 列")
	}
	for _, idx := range []string{"idx_assets_content_sha256", "idx_assets_size_bytes", "idx_file_intents_created_at"} {
		if !objExists(t, conn, "index", idx) {
			t.Errorf("0027 缺少索引 %s", idx)
		}
	}
	for _, tbl := range []string{"file_intents", "asset_merges"} {
		if !tableExists(t, conn, tbl) {
			t.Errorf("0027 缺少表 %s", tbl)
		}
	}

	// 验证 content_version 默认值 1 与 content_sha256 默认 NULL。
	libID := newLibrary(t, q)
	now := FormatTimestamp(time.Now())
	if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "m0027-a1", LibraryID: libID, RelPath: "p/a.jpg",
		FileName: "a.jpg", MediaType: "image", SizeBytes: 4096,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	var version int64
	if err := conn.QueryRow(`SELECT content_version FROM assets WHERE asset_id = 'm0027-a1'`).Scan(&version); err != nil {
		t.Fatalf("读取 content_version 失败: %v", err)
	}
	if version != 1 {
		t.Fatalf("content_version 默认值 = %d, want 1", version)
	}
	if _, ok, err := GetAssetContentSHA256(ctx, conn, "m0027-a1"); err != nil || ok {
		t.Fatalf("content_sha256 应默认为空: ok=%v err=%v", ok, err)
	}

	// 验证 asset_merges.idempotency_key 唯一约束。
	_, err := conn.Exec(`
INSERT INTO asset_merges (merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json, content_sha256, library_kind, result_json, created_at)
VALUES ('m1', 'idem-1', 'm0027-a1', '["m0027-a2"]', ?, 'normal', '{}', ?)`,
		strings.Repeat("a", 64), now)
	if err != nil {
		t.Fatalf("首次插入 asset_merges 失败: %v", err)
	}
	_, err = conn.Exec(`
INSERT INTO asset_merges (merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json, content_sha256, library_kind, result_json, created_at)
VALUES ('m2', 'idem-1', 'm0027-a1', '["m0027-a2"]', ?, 'normal', '{}', ?)`,
		strings.Repeat("a", 64), now)
	assertUniqueViolation(t, "asset_merges", "idempotency_key", err)
}

func TestContentHashQueriesAndConditionalWriteback(t *testing.T) {
	conn, q := openTestDB(t)
	ctx := context.Background()

	enabledLib := newLibrary(t, q)
	disabledLib, err := q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: uuid.NewString(), Name: "禁用库", RootPath: "/media/disabled",
		Kind: "normal", CreatedAt: FormatTimestamp(time.Now()),
	})
	if err != nil {
		t.Fatalf("CreateLibrary(disabled) 失败: %v", err)
	}
	if _, err := conn.Exec(`UPDATE libraries SET enabled = 0 WHERE id = ?`, disabledLib.ID); err != nil {
		t.Fatalf("禁用库失败: %v", err)
	}

	now := FormatTimestamp(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "hash-a1", LibraryID: enabledLib, RelPath: "dir/one.png",
		FileName: "one.png", MediaType: "image", SizeBytes: 12345,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset(enabled) 失败: %v", err)
	}
	if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "hash-disabled", LibraryID: disabledLib.ID, RelPath: "dir/off.png",
		FileName: "off.png", MediaType: "image", SizeBytes: 99999,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset(disabled) 失败: %v", err)
	}

	// 同大小预检只命中启用库。
	hit, err := HasEnabledAssetBySize(ctx, conn, 12345)
	if err != nil || !hit {
		t.Fatalf("启用库同大小预检应命中: hit=%v err=%v", hit, err)
	}
	hit, err = HasEnabledAssetBySize(ctx, conn, 99999)
	if err != nil || hit {
		t.Fatalf("禁用库大小不应命中预检: hit=%v err=%v", hit, err)
	}
	hit, err = HasEnabledAssetBySize(ctx, conn, 54321)
	if err != nil || hit {
		t.Fatalf("不存在的大小不应命中: hit=%v err=%v", hit, err)
	}

	// 缺哈希分页只返回启用库资产。
	page, err := ListAssetsMissingContentHashPage(ctx, conn, "", 10)
	if err != nil {
		t.Fatalf("ListAssetsMissingContentHashPage 失败: %v", err)
	}
	if len(page) != 1 || page[0].AssetID != "hash-a1" {
		t.Fatalf("缺哈希分页结果异常: %+v", page)
	}

	digest1 := strings.Repeat("1", 64)
	digest2 := strings.Repeat("2", 64)

	// 条件不匹配（size/mtime/updated_at/root_path 任一偏差）必须拒绝写回。
	badCases := []ContentHashUpdateParams{
		{AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/other", RelPath: "dir/one.png", SizeBytes: 12345, Mtime: now, UpdatedAt: now, ContentSHA256: digest1},
		{AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/test", RelPath: "dir/two.png", SizeBytes: 12345, Mtime: now, UpdatedAt: now, ContentSHA256: digest1},
		{AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/test", RelPath: "dir/one.png", SizeBytes: 12346, Mtime: now, UpdatedAt: now, ContentSHA256: digest1},
		{AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/test", RelPath: "dir/one.png", SizeBytes: 12345, Mtime: "2026-12-01T11:00:00.000Z", UpdatedAt: now, ContentSHA256: digest1},
		{AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/test", RelPath: "dir/one.png", SizeBytes: 12345, Mtime: now, UpdatedAt: "2026-12-01T11:00:00.000Z", ContentSHA256: digest1},
	}
	for i, tc := range badCases {
		affected, err := UpdateAssetContentSHA256IfMatch(ctx, conn, tc)
		if err != nil {
			t.Fatalf("用例 %d 执行失败: %v", i, err)
		}
		if affected != 0 {
			t.Fatalf("用例 %d 条件不匹配却写回了 %d 行", i, affected)
		}
	}

	// 条件完全匹配时首次写回成功。
	okParams := ContentHashUpdateParams{
		AssetID: "hash-a1", LibraryID: enabledLib, RootPath: "/media/test",
		RelPath: "dir/one.png", SizeBytes: 12345, Mtime: now, UpdatedAt: now,
		ContentSHA256: digest1,
	}
	affected, err := UpdateAssetContentSHA256IfMatch(ctx, conn, okParams)
	if err != nil || affected != 1 {
		t.Fatalf("条件匹配应写回 1 行: affected=%d err=%v", affected, err)
	}
	got, valid, err := GetAssetContentSHA256(ctx, conn, "hash-a1")
	if err != nil || !valid || got != digest1 {
		t.Fatalf("回读哈希不符: got=%q valid=%v err=%v", got, valid, err)
	}

	// 已有哈希时再次条件写回不能覆盖。
	okParams.ContentSHA256 = digest2
	affected, err = UpdateAssetContentSHA256IfMatch(ctx, conn, okParams)
	if err != nil || affected != 0 {
		t.Fatalf("已有哈希不应被覆盖: affected=%d err=%v", affected, err)
	}

	// 清空哈希后重新出现在缺哈希分页中。
	if err := ClearAssetContentSHA256(ctx, conn, "hash-a1"); err != nil {
		t.Fatalf("ClearAssetContentSHA256 失败: %v", err)
	}
	page, err = ListAssetsMissingContentHashPage(ctx, conn, "", 10)
	if err != nil || len(page) != 1 || page[0].AssetID != "hash-a1" {
		t.Fatalf("清空后应重现于缺哈希分页: page=%+v err=%v", page, err)
	}
}
