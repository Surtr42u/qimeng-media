package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/store/db"
)

// openTestDB 在临时目录建库并完成迁移，返回带清理钩子的连接与查询对象。
// 每个测试独享一个库文件（t.TempDir 互不污染）。
func openTestDB(t testing.TB) (*sql.DB, *db.Queries) {
	t.Helper()
	conn, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	return conn, db.New(conn)
}

// latestMigrationVersion 返回当前库已应用的最新迁移版本；回退步数按最新版本
// 动态计算，新增 migration 后无需再手改固定步数（只允许改期望版本断言）。
func latestMigrationVersion(t testing.TB, conn *sql.DB) int64 {
	t.Helper()
	var version int64
	if err := conn.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&version); err != nil {
		t.Fatalf("读取迁移版本失败: %v", err)
	}
	return version
}

// migrateDownTo 回退到 targetVersion（不含）：按最新版本动态计算步数。
func migrateDownTo(t testing.TB, conn *sql.DB, targetVersion int64) {
	t.Helper()
	steps := int(latestMigrationVersion(t, conn) - targetVersion)
	if steps <= 0 {
		t.Fatalf("当前版本不高于目标版本 %d，无需回退", targetVersion)
	}
	if err := MigrateDown(conn, steps); err != nil {
		t.Fatalf("回退到 %d（%d 步）失败: %v", targetVersion, steps, err)
	}
}

// newLibrary 建一个测试库并返回 id。
func newLibrary(t *testing.T, q *db.Queries) string {
	t.Helper()
	lib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID:        uuid.NewString(),
		Name:      "测试库",
		RootPath:  "/media/test",
		Kind:      "normal",
		CreatedAt: FormatTimestamp(time.Now()),
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	return lib.ID
}

// businessTables 是 0001 migration 应建出的全部业务表（schema_migrations
// 由 golang-migrate 管理，不计入）。
var businessTables = []string{
	"libraries", "users", "assets", "asset_characters", "tags", "asset_tags",
	"authors", "asset_authors", "view_events", "likes", "favorites",
	"timeline_tags", "trash_items", "daily_shown",
}

func tableExists(t *testing.T, conn *sql.DB, table string) bool {
	t.Helper()
	var n int
	err := conn.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table,
	).Scan(&n)
	if err != nil {
		t.Fatalf("查询 sqlite_master 失败: %v", err)
	}
	return n > 0
}

// searchObjects 是 0002 migration 创建的对象（FTS 表/聚合视图/同步触发器）。
type schemaObj struct {
	typ  string
	name string
}

var searchObjects = []schemaObj{
	{"trigger", "assets_fts_ai"}, {"trigger", "assets_fts_au"}, {"trigger", "assets_fts_ad"},
	{"trigger", "asset_tags_fts_ai"}, {"trigger", "asset_tags_fts_ad"}, {"trigger", "tags_fts_u"},
	{"trigger", "asset_characters_fts_ai"}, {"trigger", "asset_characters_fts_ad"},
	{"trigger", "asset_authors_fts_ai"}, {"trigger", "asset_authors_fts_ad"}, {"trigger", "authors_fts_u"},
	{"table", "assets_fts"}, {"view", "asset_search_text"},
}

func objExists(t *testing.T, conn *sql.DB, typ, name string) bool {
	t.Helper()
	var n int
	err := conn.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = ? AND name = ?", typ, name,
	).Scan(&n)
	if err != nil {
		t.Fatalf("查询 sqlite_master 失败: %v", err)
	}
	return n > 0
}

func TestOpenAndMigrateCreatesAllTables(t *testing.T) {
	conn, _ := openTestDB(t)
	for _, table := range businessTables {
		if !tableExists(t, conn, table) {
			t.Errorf("迁移后缺少表 %s", table)
		}
	}
}

// perfIndexes 是 0018 migration 建立的性能索引（2026-10-17 索引补齐批）。
var perfIndexes = []string{
	"idx_asset_authors_author", "idx_asset_tags_tag",
	"idx_likes_day", "idx_assets_mtime",
}

// TestMigration0018CreatesPerfIndexes：0018 必须建出四个索引——作者/标签
// 反查、周期榜单窗口聚合与默认浏览排序（mtime）的性能基础；漏建不会报错、
// 只会静默退化为全表扫描，所以用 sqlite_master 显式锁定。
func TestMigration0018CreatesPerfIndexes(t *testing.T) {
	conn, _ := openTestDB(t)
	for _, idx := range perfIndexes {
		if !objExists(t, conn, "index", idx) {
			t.Errorf("0018 迁移后缺少索引 %s", idx)
		}
	}
}

// TestUpsertKeepsIdentity：adr/0004 核心语义——同路径再入库时身份（asset_id）
// 与首次入库时间保持不变，只有元数据属性被刷新。
func TestUpsertKeepsIdentity(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	libID := newLibrary(t, q)

	firstAt := FormatTimestamp(time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC))
	secondAt := FormatTimestamp(time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC))

	// 第一次入库：身份 aaaa...
	a, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-identity-A", LibraryID: libID, RelPath: "dir/one.jpg",
		FileName: "one.jpg", MediaType: "image", SizeBytes: 100,
		Mtime: firstAt, CreatedAt: firstAt, UpdatedAt: firstAt,
	})
	if err != nil {
		t.Fatalf("首次 UpsertAsset 失败: %v", err)
	}
	if a.AssetID != "asset-identity-A" {
		t.Fatalf("首次入库身份 = %q, 期望 asset-identity-A", a.AssetID)
	}

	// 第二次入库：同路径但携带「新身份 + 新元数据」（模拟扫描器重新探测）。
	// 期望：走 DO UPDATE，返回身份仍是 A，size/updated_at 刷新，created_at 冻结。
	b, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-identity-B-should-be-ignored", LibraryID: libID, RelPath: "dir/one.jpg",
		FileName: "one.jpg", MediaType: "image", SizeBytes: 200,
		Mtime: secondAt, CreatedAt: secondAt, UpdatedAt: secondAt,
	})
	if err != nil {
		t.Fatalf("二次 UpsertAsset 失败: %v", err)
	}
	if b.AssetID != "asset-identity-A" {
		t.Errorf("身份被覆盖: got %q, want asset-identity-A（adr/0004：身份终身不变）", b.AssetID)
	}
	if b.SizeBytes != 200 {
		t.Errorf("元数据未刷新: SizeBytes = %d, want 200", b.SizeBytes)
	}
	if b.CreatedAt != firstAt {
		t.Errorf("created_at 被覆盖: got %q, want %q（入库时间冻结保 freshness 口径）", b.CreatedAt, firstAt)
	}

	// 按路径查应返回同一身份。
	got, err := q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: libID, RelPath: "dir/one.jpg"})
	if err != nil {
		t.Fatalf("GetAssetByPath 失败: %v", err)
	}
	if got.AssetID != "asset-identity-A" || got.SizeBytes != 200 {
		t.Errorf("按路径查询结果异常: %+v", got)
	}
}

// TestKeysetPagination：13 条资产、created_at 只有 4 个不同毫秒值（同毫秒多条，
// 考验 asset_id 决胜键），LIMIT 5 翻页必须不重不漏、顺序稳定。
func TestKeysetPagination(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	libID := newLibrary(t, q)

	// id 用受控递减命名，与 (created_at, asset_id) 复合排序的期望顺序对应。
	// 时间戳分 4 组（3+3+3+4 条），组内同毫秒。
	base := time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)
	total := 13
	for i := 0; i < total; i++ {
		ts := FormatTimestamp(base.Add(time.Duration(i/3) * time.Millisecond))
		_, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID:   idForIndex(i), // a12..a00，字典序与入库序一致，便于断言
			LibraryID: libID,
			RelPath:   "f/file-" + idForIndex(i) + ".jpg",
			FileName:  idForIndex(i) + ".jpg",
			MediaType: "image", SizeBytes: int64(1000 + i),
			Mtime: ts, CreatedAt: ts, UpdatedAt: ts,
		})
		if err != nil {
			t.Fatalf("插入第 %d 条资产失败: %v", i, err)
		}
	}

	// 期望全集 = 按 (created_at DESC, asset_id DESC) 的顺序。
	wantOrder := make([]string, 0, total)
	for i := total - 1; i >= 0; i-- {
		wantOrder = append(wantOrder, idForIndex(i))
	}

	// 翻页：首页 → cursor 翻页，直到取空。
	const pageSize = 5
	var gotOrder []string
	page, err := q.ListAssetsFirstPage(ctx, pageSize)
	if err != nil {
		t.Fatalf("ListAssetsFirstPage 失败: %v", err)
	}
	seen := map[string]bool{}
	for {
		if len(page) == 0 {
			break
		}
		for _, a := range page {
			if seen[a.AssetID] {
				t.Fatalf("翻页出现重复资产 %s（cursor 推进错误）", a.AssetID)
			}
			seen[a.AssetID] = true
			gotOrder = append(gotOrder, a.AssetID)
		}
		last := page[len(page)-1]
		page, err = q.ListAssetsAfterCursor(ctx, db.ListAssetsAfterCursorParams{
			CreatedAt:   last.CreatedAt,
			CreatedAt_2: last.CreatedAt,
			AssetID:     last.AssetID,
			Limit:       pageSize,
		})
		if err != nil {
			t.Fatalf("ListAssetsAfterCursor 失败: %v", err)
		}
	}

	if len(gotOrder) != total {
		t.Fatalf("翻页收集到 %d 条, 期望 %d（发生了丢页）", len(gotOrder), total)
	}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("第 %d 条顺序错误: got %s, want %s（同毫秒决胜键失效或 cursor 排序不稳定）",
				i, gotOrder[i], wantOrder[i])
		}
	}
}

// idForIndex 生成受控 asset_id：i=0 → "a00"…i=12 → "a12"。
func idForIndex(i int) string {
	return "a" + string(rune('0'+i/10)) + string(rune('0'+i%10))
}

// TestMigrateDownThenUp：down migration 必须可执行（生产禁用，测试与灾备依赖），
// 且 down 后能再次 up（幂等重建）。migration 演进后回退步数随之变化：
// 新增迁移在链首插入对应验证步——首步验证 0018 down（四个性能索引删除、
// 0017 数据清理无结构产物、0016 对象保留），
// 次步验证 0017 down（旧项目别名空壳清理，纯数据删除无结构回退、0016 对象保留），
// 次步验证 0016 down（关联溯源双列删除、
// 0015 对象保留），
// 次步验证 0015 down（观看历史覆盖索引
// 删除、0014 对象保留），
// 次步验证 0014 down（会话去重 day 列与
// 部分唯一索引删除、0013 索引保留），
// 又次验证 0013 down（stats 族复合索引删除、
// 既有索引保留），
// 又次验证 0012 down（标签组时间列删除、0011 对象保留），
// 第零步验证 0011 down（auth_sessions 表删除、0010 对象保留），
// 又次验证 0010 down（客户端幂等键列+唯一索引删除、0009 对象保留），
// 再下验证 0009 down（时间轴标签颜色列删除、0008 对象保留），
// 又次验证 0008 down（COS 作品列删除、0007 对象保留），
// 第二步验证 0007 down（库开关列删除、0006 对象保留），
// 第三步验证 0006 down（播放进度/编码列删除、0005 对象保留），
// 第四步验证 0005 down（物化表/关注列/COS 库列删除、0004 对象保留），
// 第五步验证 0004 down（asset_tags.created_at 删除、0003 对象保留），
// 第六步验证 0003 down（kv_settings 删除、0002 对象保留），
// 第七步验证 0002 down（FTS 对象删除、业务表保留），
// 第八步验证 0001 down（业务表全删）。
func TestMigrateDownThenUp(t *testing.T) {
	conn, _ := openTestDB(t) // 已 up
	perf0033 := []string{
		"idx_timeline_tags_asset",
		"idx_assets_source",
		"idx_authors_id_type",
		"idx_assets_content_sha256_cover",
	}
	for _, idx := range perf0033 {
		if !objExists(t, conn, "index", idx) {
			t.Fatalf("0033 索引 %s 缺失", idx)
		}
	}
	// 先验证 0033 down 可逆且不影响 0032 索引。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0033) 失败: %v", err)
	}
	for _, idx := range perf0033 {
		if objExists(t, conn, "index", idx) {
			t.Fatalf("0033 down 后索引 %s 未回退", idx)
		}
	}
	if !objExists(t, conn, "index", "idx_view_events_recommend_cover") {
		t.Fatal("0032 索引 idx_view_events_recommend_cover 缺失")
	}
	// 先验证 0032 down 可逆且不影响 0031 列/索引与既有 0015 索引。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0032) 失败: %v", err)
	}
	if objExists(t, conn, "index", "idx_view_events_recommend_cover") {
		t.Fatal("0032 down 后索引 idx_view_events_recommend_cover 未回退")
	}
	if !objExists(t, conn, "index", "idx_view_events_asset_kind_started") {
		t.Fatal("0032 down 误删了 0015 索引 idx_view_events_asset_kind_started")
	}
	if !columnExists(t, conn, "tags", "scope") || !columnExists(t, conn, "tags", "parent_id") || !columnExists(t, conn, "tags", "hidden") {
		t.Fatal("0031 tags.scope/parent_id/hidden 列缺失")
	}
	if !objExists(t, conn, "index", "idx_tags_scope_parent") {
		t.Fatal("0031 索引 idx_tags_scope_parent 缺失")
	}
	// 先验证 0031 down 可逆且不影响 0030 表/索引。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0031) 失败: %v", err)
	}
	if columnExists(t, conn, "tags", "scope") || columnExists(t, conn, "tags", "parent_id") || columnExists(t, conn, "tags", "hidden") {
		t.Fatal("0031 down 后 tags 扩展列未回退")
	}
	if objExists(t, conn, "index", "idx_tags_scope_parent") {
		t.Fatal("0031 down 后索引 idx_tags_scope_parent 未回退")
	}
	if !tableExists(t, conn, "duplicate_ignores") {
		t.Fatal("0030 duplicate_ignores 表缺失")
	}
	for _, idx := range []string{"idx_duplicate_ignores_scope", "idx_duplicate_ignores_b"} {
		if !objExists(t, conn, "index", idx) {
			t.Fatalf("0030 索引 %s 缺失", idx)
		}
	}
	// 先验证 0030 down 可逆且不影响 0029 表/索引。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0030) 失败: %v", err)
	}
	if tableExists(t, conn, "duplicate_ignores") {
		t.Fatal("0030 down 后 duplicate_ignores 表未回退")
	}
	for _, idx := range []string{"idx_duplicate_ignores_scope", "idx_duplicate_ignores_b"} {
		if objExists(t, conn, "index", idx) {
			t.Fatalf("0030 down 后索引 %s 未回退", idx)
		}
	}
	if !tableExists(t, conn, "asset_perceptual_hashes") {
		t.Fatal("0029 asset_perceptual_hashes 表缺失")
	}
	if !objExists(t, conn, "index", "idx_asset_phash_algo_asset") {
		t.Fatal("0029 索引 idx_asset_phash_algo_asset 缺失")
	}
	// 先验证 0029 down 可逆且不影响 0028 列/索引/触发器。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0029) 失败: %v", err)
	}
	if tableExists(t, conn, "asset_perceptual_hashes") {
		t.Fatal("0029 down 后 asset_perceptual_hashes 表未回退")
	}
	if objExists(t, conn, "index", "idx_asset_phash_algo_asset") {
		t.Fatal("0029 down 后索引 idx_asset_phash_algo_asset 未回退")
	}
	if !columnExists(t, conn, "assets", "source_origin") {
		t.Fatal("0028 assets.source_origin 列缺失")
	}
	if !columnExists(t, conn, "asset_characters", "source_name") {
		t.Fatal("0028 asset_characters.source_name 列缺失")
	}
	if !columnExists(t, conn, "libraries", "allowed_media_types") {
		t.Fatal("0028 libraries.allowed_media_types 列缺失")
	}
	for _, idx := range []string{"idx_asset_characters_source_char_asset", "idx_asset_characters_char_source_asset"} {
		if !objExists(t, conn, "index", idx) {
			t.Fatalf("0028 索引 %s 缺失", idx)
		}
	}
	for _, trg := range []string{"asset_characters_fts_ai", "asset_characters_fts_ad"} {
		if !objExists(t, conn, "trigger", trg) {
			t.Fatalf("0028 重建 FTS 触发器 %s 缺失", trg)
		}
	}
	// 先验证 0028 down 可逆且不影响 0027 对象与 FTS 触发器。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0028) 失败: %v", err)
	}
	if columnExists(t, conn, "assets", "source_origin") ||
		columnExists(t, conn, "asset_characters", "source_name") ||
		columnExists(t, conn, "libraries", "allowed_media_types") {
		t.Fatal("0028 down 后新增列未回退")
	}
	for _, idx := range []string{"idx_asset_characters_source_char_asset", "idx_asset_characters_char_source_asset"} {
		if objExists(t, conn, "index", idx) {
			t.Fatalf("0028 down 后索引 %s 未回退", idx)
		}
	}
	for _, trg := range []string{"asset_characters_fts_ai", "asset_characters_fts_ad"} {
		if !objExists(t, conn, "trigger", trg) {
			t.Fatalf("0028 down 后 FTS 触发器 %s 未恢复", trg)
		}
	}
	if !columnExists(t, conn, "assets", "content_sha256") || !columnExists(t, conn, "assets", "content_version") {
		t.Fatal("0027 content_sha256/content_version 列缺失")
	}
	if !tableExists(t, conn, "file_intents") || !tableExists(t, conn, "asset_merges") {
		t.Fatal("0027 file_intents/asset_merges 表缺失")
	}
	for _, idx := range []string{"idx_assets_content_sha256", "idx_assets_size_bytes", "idx_file_intents_created_at"} {
		if !objExists(t, conn, "index", idx) {
			t.Fatalf("0027 索引 %s 缺失", idx)
		}
	}
	// 先验证 0027 down 可逆且不影响 0026 对象。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0027) 失败: %v", err)
	}
	if columnExists(t, conn, "assets", "content_sha256") || columnExists(t, conn, "assets", "content_version") {
		t.Fatal("0027 down 后 assets 新增列未回退")
	}
	if tableExists(t, conn, "file_intents") || tableExists(t, conn, "asset_merges") {
		t.Fatal("0027 down 后新增表未回退")
	}
	for _, idx := range []string{"idx_assets_content_sha256", "idx_assets_size_bytes", "idx_file_intents_created_at"} {
		if objExists(t, conn, "index", idx) {
			t.Fatalf("0027 down 后索引 %s 未回退", idx)
		}
	}
	if !columnExists(t, conn, "device_apply_tasks", "verification_json") {
		t.Fatal("0027 down 误删了 0026 对象")
	}
	if !objExists(t, conn, "trigger", "creator_profile_revision_deleted") {
		t.Fatal("0022 version floor trigger missing")
	}
	// 再回退到 0021（新增 migration 时步数随最新版本变化）。
	migrateDownTo(t, conn, 21)
	if objExists(t, conn, "trigger", "creator_profile_revision_deleted") {
		t.Fatal("0022 trigger not rolled back")
	}
	if !objExists(t, conn, "trigger", "creator_profile_author_deleted") {
		t.Fatal("0021 档案清理触发器未创建")
	}
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatal(err)
	}
	if objExists(t, conn, "trigger", "creator_profile_author_deleted") {
		t.Fatal("0021 未回退")
	}
	if !objExists(t, conn, "table", "upload_receipts") {
		t.Fatal("0020 完成凭据表未创建")
	}
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatal(err)
	}
	if objExists(t, conn, "table", "upload_receipts") || !objExists(t, conn, "table", "portable_event_identity") {
		t.Fatal("0020 回退范围错误")
	}
	// 0019 仅添加无键事件身份旁表和触发器；回退不得影响事件原文及既有索引。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatal(err)
	}
	if objExists(t, conn, "table", "portable_event_identity") || objExists(t, conn, "trigger", "portable_event_identity_insert") {
		t.Fatal("0019 对象未回退")
	}
	if !objExists(t, conn, "index", "idx_assets_mtime") {
		t.Fatal("0019 回退影响既有索引")
	}
	// 首步：0018 down（性能索引删除；0016 对象保留即证只回退了一个版本）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown(0018) 失败: %v", err)
	}
	for _, idx := range perfIndexes {
		if objExists(t, conn, "index", idx) {
			t.Errorf("0018 down 后索引 %s 仍存在（0018 down 缺 DROP INDEX）", idx)
		}
	}
	if !columnExists(t, conn, "asset_authors", "origin") {
		t.Error("0018 down 后 asset_authors.origin 应保留（0016 对象不随 0018 回退）")
	}
	// 次步：0017 down（旧项目别名空壳清理——纯数据删除，无结构产物可断言；
	// 0016 对象保留即证只回退了一个版本）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	for _, col := range []struct{ table, col string }{
		{"asset_authors", "created_at"}, {"asset_authors", "origin"},
		{"authors", "origin"},
	} {
		if !columnExists(t, conn, col.table, col.col) {
			t.Errorf("0017 down 后 %s.%s 应保留（0017 是数据清理迁移，无结构回退）", col.table, col.col)
		}
	}
	// 次步：0016 down（关联/作者溯源双列删除；0015 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	for _, col := range []struct{ table, col string }{
		{"asset_authors", "created_at"}, {"asset_authors", "origin"},
		{"asset_tags", "origin"}, {"asset_characters", "created_at"},
		{"asset_characters", "origin"}, {"authors", "origin"},
	} {
		if columnExists(t, conn, col.table, col.col) {
			t.Errorf("0016 down 后 %s.%s 仍存在（0016 down 缺 DROP COLUMN）", col.table, col.col)
		}
	}
	if !columnExists(t, conn, "asset_tags", "created_at") {
		t.Error("0016 down 后 asset_tags.created_at 应保留（0004 建立的既有列，只回退了一个版本）")
	}
	if !columnExists(t, conn, "authors", "created_at") {
		t.Error("0016 down 后 authors.created_at 应保留（0001 既有列）")
	}
	if !objExists(t, conn, "index", "idx_view_events_asset_kind_started") {
		t.Error("0016 down 后 0015 的 idx_view_events_asset_kind_started 应保留（只回退了一个版本）")
	}
	// 次步：0015 down（观看历史覆盖索引删除；0014 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if objExists(t, conn, "index", "idx_view_events_asset_kind_started") {
		t.Error("0015 down 后 idx_view_events_asset_kind_started 仍存在（0015 down 缺 DROP INDEX）")
	}
	if !columnExists(t, conn, "view_events", "day") {
		t.Error("0015 down 后 view_events.day 应保留（只回退了一个版本）")
	}
	if !objExists(t, conn, "index", "idx_view_events_session_day") {
		t.Error("0015 down 后 idx_view_events_session_day 应保留（只回退了一个版本）")
	}
	// 次步：0014 down（会话去重 day 列 + 部分唯一索引删除；0013 索引保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "view_events", "day") {
		t.Error("0014 down 后 view_events.day 仍存在（0014 down 缺 DROP COLUMN）")
	}
	if objExists(t, conn, "index", "idx_view_events_session_day") {
		t.Error("0014 down 后 idx_view_events_session_day 仍存在（0014 down 缺 DROP INDEX）")
	}
	if !objExists(t, conn, "index", "idx_view_events_kind_started") {
		t.Error("0014 down 后 0013 的 idx_view_events_kind_started 应保留（只回退了一个版本）")
	}
	// 次步：0013 down（stats 族复合索引删除；view_events 表与既有索引保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if objExists(t, conn, "index", "idx_view_events_kind_started") {
		t.Error("0013 down 后 idx_view_events_kind_started 仍存在（0013 down 缺 DROP INDEX）")
	}
	if !objExists(t, conn, "index", "idx_view_events_asset") {
		t.Error("0013 down 后既有索引 idx_view_events_asset 应保留（只回退了一个版本）")
	}
	// 次步：0012 down（标签组时间列删除、0011 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "assets", "tag_set_updated_at") {
		t.Error("0012 down 后 assets.tag_set_updated_at 仍存在（0012 down 缺 DROP COLUMN）")
	}
	if !objExists(t, conn, "table", "auth_sessions") {
		t.Error("0012 down 后 auth_sessions 应保留（只回退了一个版本）")
	}
	// 第零步：0011 down（会话表删除、0010 的幂等键列保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if objExists(t, conn, "table", "auth_sessions") {
		t.Error("0011 down 后 auth_sessions 仍存在（down.sql 缺 DROP TABLE）")
	}
	if !columnExists(t, conn, "view_events", "client_event_id") {
		t.Error("0011 down 后 view_events.client_event_id 应保留（只回退了一个版本）")
	}
	// 次步：0010 down（客户端幂等键列+唯一索引删除、0009 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "view_events", "client_event_id") {
		t.Error("0010 down 后 view_events.client_event_id 仍存在（0010 down 缺 DROP COLUMN）")
	}
	if objExists(t, conn, "index", "idx_view_events_client_event_id") {
		t.Error("0010 down 后幂等键唯一索引仍存在（0010 down 缺 DROP INDEX）")
	}
	if !columnExists(t, conn, "timeline_tags", "color") {
		t.Error("0010 down 后 timeline_tags.color 应保留（只回退了一个版本）")
	}
	// 次步：0009 down（时间轴标签颜色列删除、0008 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "timeline_tags", "color") {
		t.Error("0009 down 后 timeline_tags.color 仍存在（0009 down 缺 DROP COLUMN）")
	}
	if !columnExists(t, conn, "assets", "cos_work") {
		t.Error("0009 down 后 assets.cos_work 应保留（只回退了一个版本）")
	}
	// 第一步：0008 down（COS 作品列删除、0007 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "assets", "cos_work") {
		t.Error("0008 down 后 assets.cos_work 仍存在（0008 down 缺 DROP COLUMN）")
	}
	if !columnExists(t, conn, "libraries", "enabled") {
		t.Error("0008 down 后 libraries.enabled 应保留（只回退了一个版本）")
	}
	// 第二步：0007 down（库开关列删除、0006 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 失败: %v", err)
	}
	if columnExists(t, conn, "libraries", "enabled") {
		t.Error("0007 down 后 libraries.enabled 仍存在（0007 down 缺 DROP COLUMN）")
	}
	if !columnExists(t, conn, "assets", "last_position_seconds") {
		t.Error("0007 down 后 assets.last_position_seconds 应保留（只回退了一个版本）")
	}
	// 第三步：0006 down（播放端列删除、0005 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第三次失败: %v", err)
	}
	if columnExists(t, conn, "assets", "last_position_seconds") {
		t.Error("0006 down 后 assets.last_position_seconds 仍存在（0006 down 缺 DROP COLUMN）")
	}
	if columnExists(t, conn, "assets", "video_codec") {
		t.Error("0006 down 后 assets.video_codec 仍存在（0006 down 缺 DROP COLUMN）")
	}
	if columnExists(t, conn, "assets", "audio_codec") {
		t.Error("0006 down 后 assets.audio_codec 仍存在（0006 down 缺 DROP COLUMN）")
	}
	if !tableExists(t, conn, "asset_daily_stats") {
		t.Error("0006 down 后 asset_daily_stats 应保留（只回退了一个版本）")
	}
	// 第二步：0005 down（物化表/关注列/COS 库列删除、0004 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第二次失败: %v", err)
	}
	if tableExists(t, conn, "asset_daily_stats") {
		t.Error("0005 down 后 asset_daily_stats 仍存在（0005 down 缺 DROP）")
	}
	if columnExists(t, conn, "authors", "followed") {
		t.Error("0005 down 后 authors.followed 仍存在（0005 down 缺 DROP COLUMN）")
	}
	if columnExists(t, conn, "libraries", "kind") {
		t.Error("0005 down 后 libraries.kind 仍存在（0005 down 缺 DROP COLUMN）")
	}
	if !columnExists(t, conn, "asset_tags", "created_at") {
		t.Error("0005 down 后 asset_tags.created_at 应保留（只回退了两个版本）")
	}
	// 第二步：0004 down（asset_tags.created_at 删除、0003 对象保留）
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第二次失败: %v", err)
	}
	if columnExists(t, conn, "asset_tags", "created_at") {
		t.Error("0004 down 后 asset_tags.created_at 仍存在（0004 down 缺 DROP COLUMN）")
	}
	if !tableExists(t, conn, "kv_settings") {
		t.Error("0004 down 后 kv_settings 应保留（只回退了两个版本）")
	}
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第三次失败: %v", err)
	}
	if tableExists(t, conn, "kv_settings") {
		t.Error("0003 down 后 kv_settings 仍存在（0003 down 缺 DROP）")
	}
	for _, obj := range searchObjects {
		if !objExists(t, conn, obj.typ, obj.name) {
			t.Errorf("0003 down 后 0002 对象 %s %s 应保留（只回退了三个版本）", obj.typ, obj.name)
		}
	}
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第四次失败: %v", err)
	}
	for _, obj := range searchObjects {
		if objExists(t, conn, obj.typ, obj.name) {
			t.Errorf("down 后 0002 对象 %s %s 仍存在（down.sql 缺 DROP）", obj.typ, obj.name)
		}
	}
	for _, table := range businessTables {
		if !tableExists(t, conn, table) {
			t.Errorf("0002 down 后业务表 %s 应保留（0001 未回滚）", table)
		}
	}
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("MigrateDown 第八次失败: %v", err)
	}
	for _, table := range businessTables {
		if tableExists(t, conn, table) {
			t.Errorf("down 后表 %s 仍存在（down.sql 缺 DROP）", table)
		}
	}
	if err := Migrate(conn); err != nil {
		t.Fatalf("down 后再次 Migrate 失败: %v", err)
	}
	for _, table := range businessTables {
		if !tableExists(t, conn, table) {
			t.Errorf("二次迁移后缺少表 %s", table)
		}
	}
	if !tableExists(t, conn, "kv_settings") {
		t.Error("二次迁移后缺少表 kv_settings")
	}
	if !columnExists(t, conn, "asset_tags", "created_at") {
		t.Error("二次迁移后缺少 asset_tags.created_at（0004 未应用）")
	}
	if !columnExists(t, conn, "assets", "content_sha256") || !tableExists(t, conn, "file_intents") || !tableExists(t, conn, "asset_merges") {
		t.Error("二次迁移后缺少 0027 表/列")
	}
	if !objExists(t, conn, "index", "idx_assets_content_sha256") || !objExists(t, conn, "index", "idx_assets_size_bytes") {
		t.Error("二次迁移后缺少 0027 索引")
	}
	if !tableExists(t, conn, "asset_perceptual_hashes") || !objExists(t, conn, "index", "idx_asset_phash_algo_asset") {
		t.Error("二次迁移后缺少 0029 表/索引")
	}
	if !tableExists(t, conn, "duplicate_ignores") ||
		!objExists(t, conn, "index", "idx_duplicate_ignores_scope") ||
		!objExists(t, conn, "index", "idx_duplicate_ignores_b") {
		t.Error("二次迁移后缺少 0030 表/索引")
	}
	if !objExists(t, conn, "index", "idx_view_events_recommend_cover") {
		t.Error("二次迁移后缺少 0032 索引 idx_view_events_recommend_cover")
	}
	for _, idx := range perf0033 {
		if !objExists(t, conn, "index", idx) {
			t.Errorf("二次迁移后缺少 0033 索引 %s", idx)
		}
	}
}

// columnExists 查 PRAGMA table_info 判断表是否含指定列（0004 列增删验证用）。
func columnExists(t *testing.T, conn *sql.DB, table, col string) bool {
	t.Helper()
	rows, err := conn.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		t.Fatalf("查询 %s 列信息失败: %v", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("扫描列信息失败: %v", err)
		}
		if name == col {
			return true
		}
	}
	return false
}

// assertUniqueViolation 断言错误是 UNIQUE 约束拒绝（约束存在性用例的公共断言）。
func assertUniqueViolation(t *testing.T, table, label string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: %s 唯一约束未生效（第二次插入竟然成功）", table, label)
		return
	}
	if !strings.Contains(err.Error(), "UNIQUE constraint failed") {
		t.Errorf("%s: %s 期望 UNIQUE 约束错误, 实际: %v", table, label, err)
	}
}

// TestLegacyAliasAuthorPrune：0017 清理旧项目迁移遗留的重复别名空壳作者行。
// 三重守卫口径（白名单 + origin='import' + 零关联）——两个子用例各自独立建库：
// 全空壳场景（6 行全删）与守卫场景（有关联/来源非 import/白名单外的行一律不动）。
func TestLegacyAliasAuthorPrune(t *testing.T) {
	legacyIDs := []string{"dude017", "fgnilin", "kassioppiava", "ryan_reos", "skrevenant", "therealzoh"}
	insertAuthor := func(t *testing.T, conn *sql.DB, id, origin, now string) {
		t.Helper()
		if _, err := conn.Exec(
			"INSERT INTO authors (id, display_name, type, created_at, origin) VALUES (?,?, 'regular', ?, ?)",
			id, id, now, origin,
		); err != nil {
			t.Fatalf("插入作者 %s 失败: %v", id, err)
		}
	}
	authorExists := func(t *testing.T, conn *sql.DB, id string) bool {
		t.Helper()
		var n int
		if err := conn.QueryRow("SELECT COUNT(*) FROM authors WHERE id = ?", id).Scan(&n); err != nil {
			t.Fatalf("查询作者 %s 失败: %v", id, err)
		}
		return n > 0
	}

	t.Run("空壳行全删", func(t *testing.T) {
		conn, _ := openTestDB(t)
		// 回退 0021+0020+0019+0018+0017 复现升级前形态（0018 是纯索引迁移，回退只删索引；
		// 再 up 会把 0017 的 DELETE 重新执行一遍），再种入 6 个历史空壳
		// （无关联 + origin=import）。
		migrateDownTo(t, conn, 16)
		now := FormatTimestamp(time.Now())
		for _, id := range legacyIDs {
			insertAuthor(t, conn, id, "import", now)
		}
		if err := Migrate(conn); err != nil {
			t.Fatalf("重新 up（执行 0017）失败: %v", err)
		}
		for _, id := range legacyIDs {
			if authorExists(t, conn, id) {
				t.Errorf("0017 后 %s 仍存在（该 id 是零关联的历史空壳，应被删除）", id)
			}
		}
	})

	t.Run("三重守卫不误伤", func(t *testing.T) {
		conn, q := openTestDB(t)
		ctx := context.Background()
		libID := newLibrary(t, q)
		now := FormatTimestamp(time.Now())
		if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: "asset-prune-guard", LibraryID: libID, RelPath: "g/one.jpg",
			FileName: "one.jpg", MediaType: "image", SizeBytes: 1,
			Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertAsset 失败: %v", err)
		}
		migrateDownTo(t, conn, 16)
		// 白名单 id 但仍有文件关联 → 保留（重建后零关联作者行的既有形态，
		// 与 DELETE /authors/import-txt 的「作者行保留」语义一致）。
		insertAuthor(t, conn, "therealzoh", "import", now)
		if _, err := conn.Exec(
			"INSERT INTO asset_authors (asset_id, author_id, created_at, origin) VALUES ('asset-prune-guard', 'therealzoh', ?, 'txt')",
			now,
		); err != nil {
			t.Fatalf("插入关联失败: %v", err)
		}
		// 白名单 id 但来源是用户手建（client）→ 保留（按名新建的合法身份）。
		insertAuthor(t, conn, "dude017", "client", now)
		// 白名单外的零关联行 → 保留（TXT 格式 C / 按名新建的既有形态，非清理对象）。
		insertAuthor(t, conn, "some_other_author", "import", now)
		// 其余 4 个历史空壳 → 删除。
		for _, id := range []string{"fgnilin", "kassioppiava", "ryan_reos", "skrevenant"} {
			insertAuthor(t, conn, id, "import", now)
		}
		if err := Migrate(conn); err != nil {
			t.Fatalf("重新 up（执行 0017）失败: %v", err)
		}
		for _, id := range []string{"therealzoh", "dude017", "some_other_author"} {
			if !authorExists(t, conn, id) {
				t.Errorf("0017 误删 %s（三重守卫应保留：有关联 / origin=client / 白名单外）", id)
			}
		}
		for _, id := range []string{"fgnilin", "kassioppiava", "ryan_reos", "skrevenant"} {
			if authorExists(t, conn, id) {
				t.Errorf("0017 后 %s 仍存在（零关联历史空壳应被删除）", id)
			}
		}
	})
}

// TestUniqueConstraints：关键唯一约束存在性——用「故意违反」的行为验证
// （比查 schema 文本更可靠：约束必须在运行时真的挡得住）。
func TestUniqueConstraints(t *testing.T) {
	conn, q := openTestDB(t)
	ctx := context.Background()
	libID := newLibrary(t, q)
	now := FormatTimestamp(time.Now())

	// 1) users.name 全局唯一（多用户设计的安全底线，SECURITY.md）。
	_, err := conn.Exec("INSERT INTO users (id, name, password_hash, role, token_hash, created_at) VALUES ('u1','admin','h','admin','t',?)", now)
	if err != nil {
		t.Fatalf("插入首个用户失败: %v", err)
	}
	_, err = conn.Exec("INSERT INTO users (id, name, password_hash, role, token_hash, created_at) VALUES ('u2','admin','h','admin','t',?)", now)
	assertUniqueViolation(t, "users", "name", err)

	// 2) assets 路径唯一（adr/0004：UNIQUE(library_id, rel_path)）。
	insertAsset := func(id, path string) error {
		_, err := conn.Exec(
			"INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at) VALUES (?,?,?,?,'image',1,?,?,?)",
			id, libID, path, path+"-name.jpg", now, now, now)
		return err
	}
	if err := insertAsset("dup-a", "same/path.jpg"); err != nil {
		t.Fatalf("插入首条资产失败: %v", err)
	}
	assertUniqueViolation(t, "assets", "(library_id, rel_path)", insertAsset("dup-b", "same/path.jpg"))
	// 不同路径不受影响。
	if err := insertAsset("dup-c", "other/path.jpg"); err != nil {
		t.Errorf("不同路径插入不应被拒: %v", err)
	}

	// 3) tags.name 全局唯一（标签池平铺命名空间）。
	_, err = conn.Exec("INSERT INTO tags (id, name, created_at) VALUES ('t1','标签A',?)", now)
	if err != nil {
		t.Fatalf("插入首个标签失败: %v", err)
	}
	_, err = conn.Exec("INSERT INTO tags (id, name, created_at) VALUES ('t2','标签A',?)", now)
	assertUniqueViolation(t, "tags", "name", err)

	// 4) asset_tags 同资产同标签只挂一次（复合主键）。
	if _, err := conn.Exec("INSERT INTO asset_tags (asset_id, tag_id) VALUES ('dup-a','t1')"); err != nil {
		t.Fatalf("插入首个 asset_tag 失败: %v", err)
	}
	_, err = conn.Exec("INSERT INTO asset_tags (asset_id, tag_id) VALUES ('dup-a','t1')")
	assertUniqueViolation(t, "asset_tags", "(asset_id, tag_id)", err)

	// 5) likes 每资产每日一次（DOMAIN_RULES §5 的数据库层兜底）。
	// R10（2026-09-20）后业务写入走 OR IGNORE 变体：约束表达从「报错」
	// 变为「输家 0 行」，主键本身不变——次日可再赞。
	today := FormatDay(time.Now())
	if n, err := q.AddLikeOnDayIdempotent(ctx, db.AddLikeOnDayIdempotentParams{AssetID: "dup-a", Day: today, CreatedAt: now}); err != nil || n != 1 {
		t.Fatalf("当日首次点赞应写 1 行, got %d, err %v", n, err)
	}
	if n, err := q.AddLikeOnDayIdempotent(ctx, db.AddLikeOnDayIdempotentParams{AssetID: "dup-a", Day: today, CreatedAt: now}); err != nil || n != 0 {
		t.Fatalf("当日二赞应被 (asset_id, day) 主键拦成 0 行, got %d, err %v", n, err)
	}
	// 次日可再赞。
	tomorrow := FormatDay(time.Now().AddDate(0, 0, 1))
	if n, err := q.AddLikeOnDayIdempotent(ctx, db.AddLikeOnDayIdempotentParams{AssetID: "dup-a", Day: tomorrow, CreatedAt: now}); err != nil || n != 1 {
		t.Errorf("次日点赞不应被拦, got %d, err %v", n, err)
	}
}

// TestForeignKeysEnforced：验证 Open() 的 foreign_keys PRAGMA 真实生效
// （SQLite 默认关闭外键，靠 DSN 逐连接开启）。
func TestForeignKeysEnforced(t *testing.T) {
	conn, _ := openTestDB(t)
	now := FormatTimestamp(time.Now())
	// library_id 指向不存在的库 → 必须被 FK 拒绝。
	_, err := conn.Exec(
		"INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at) VALUES ('fk-1','no-such-library','x.jpg','x.jpg','image',1,?,?,?)",
		now, now, now)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Errorf("外键约束未生效（PRAGMA foreign_keys 失效?）: err = %v", err)
	}
}

// TestViewEventAggregation：open/play 从事件流聚合、dwell 不计入计数
// （DOMAIN_RULES §5 口径）。
func TestViewEventAggregation(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	libID := newLibrary(t, q)
	now := FormatTimestamp(time.Now())

	_, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "agg-1", LibraryID: libID, RelPath: "v/agg-1.mp4",
		FileName: "agg-1.mp4", MediaType: "video", SizeBytes: 1,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插入资产失败: %v", err)
	}

	// 两次 open（不同会话，各计一次）+ 一次 play（另一会话）+ 一次 dwell。
	events := []db.InsertViewEventParams{
		{AssetID: "agg-1", Kind: "open", SessionID: "s1", StartedAt: now},
		{AssetID: "agg-1", Kind: "open", SessionID: "s2", StartedAt: now},
		{AssetID: "agg-1", Kind: "play", SessionID: "s1", StartedAt: now},
		{AssetID: "agg-1", Kind: "dwell", SessionID: "s1", StartedAt: now, Seconds: sqlInt64(12)},
	}
	for _, e := range events {
		if err := q.InsertViewEvent(ctx, e); err != nil {
			t.Fatalf("插入事件 %+v 失败: %v", e, err)
		}
	}

	rows, err := q.CountAssetEvents(ctx, "agg-1")
	if err != nil {
		t.Fatalf("CountAssetEvents 失败: %v", err)
	}
	counts := map[string]int64{}
	for _, r := range rows {
		counts[r.Kind] = r.Cnt
	}
	if counts["open"] != 2 || counts["play"] != 1 {
		t.Errorf("聚合结果错误: open=%d want 2, play=%d want 1（dwell 应不计入）",
			counts["open"], counts["play"])
	}
	if _, has := counts["dwell"]; has {
		t.Errorf("dwell 不应出现在计数聚合里: %v", counts)
	}

	all, err := q.AggregateAllEventCounts(ctx)
	if err != nil {
		t.Fatalf("AggregateAllEventCounts 失败: %v", err)
	}
	var found bool
	for _, r := range all {
		if r.AssetID == "agg-1" && r.Kind == "open" && r.Cnt == 2 {
			found = true
		}
	}
	if !found {
		t.Errorf("全库聚合未包含 agg-1 的 open=2: %+v", all)
	}
}

func sqlInt64(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }

// TestLikesDailyStateAndFavoritesToggle：当日点赞状态查询 + 收藏切换组合
// （RemoveFavorite rows==0 → AddFavorite，见 favorites.sql 约定）。
func TestLikesDailyStateAndFavoritesToggle(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	libID := newLibrary(t, q)
	now := FormatTimestamp(time.Now())
	today := FormatDay(time.Now())

	_, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "like-1", LibraryID: libID, RelPath: "l/1.jpg",
		FileName: "1.jpg", MediaType: "image", SizeBytes: 1,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插入资产失败: %v", err)
	}

	// 点赞当日状态：未赞 → 点赞 → 已赞。
	if n, err := q.HasLikedOnDay(ctx, db.HasLikedOnDayParams{AssetID: "like-1", Day: today}); err != nil || n != 0 {
		t.Fatalf("初始当日状态应为 0: n=%d err=%v", n, err)
	}
	if _, err := q.AddLikeOnDayIdempotent(ctx, db.AddLikeOnDayIdempotentParams{AssetID: "like-1", Day: today, CreatedAt: now}); err != nil {
		t.Fatalf("点赞失败: %v", err)
	}
	if n, err := q.HasLikedOnDay(ctx, db.HasLikedOnDayParams{AssetID: "like-1", Day: today}); err != nil || n != 1 {
		t.Fatalf("点赞后当日状态应为 1: n=%d err=%v", n, err)
	}
	if n, err := q.CountAssetLikes(ctx, "like-1"); err != nil || n != 1 {
		t.Fatalf("累计点赞应为 1: n=%d err=%v", n, err)
	}

	// 收藏切换：未收藏 → Remove(0) + Add(1) → IsFavorite=1；
	// 再切回：Remove(1) → IsFavorite=0。
	if rows, err := q.RemoveFavorite(ctx, "like-1"); err != nil || rows != 0 {
		t.Fatalf("未收藏时 RemoveFavorite 应影响 0 行: rows=%d err=%v", rows, err)
	}
	if rows, err := q.AddFavorite(ctx, db.AddFavoriteParams{AssetID: "like-1", CreatedAt: now}); err != nil || rows != 1 {
		t.Fatalf("AddFavorite 应影响 1 行: rows=%d err=%v", rows, err)
	}
	if n, err := q.IsFavorite(ctx, "like-1"); err != nil || n != 1 {
		t.Fatalf("收藏后 IsFavorite 应为 1: n=%d err=%v", n, err)
	}
	// 幂等：重复 AddFavorite 0 行、状态不变。
	if rows, err := q.AddFavorite(ctx, db.AddFavoriteParams{AssetID: "like-1", CreatedAt: now}); err != nil || rows != 0 {
		t.Fatalf("重复 AddFavorite 应影响 0 行: rows=%d err=%v", rows, err)
	}
	if rows, err := q.RemoveFavorite(ctx, "like-1"); err != nil || rows != 1 {
		t.Fatalf("取消收藏应影响 1 行: rows=%d err=%v", rows, err)
	}
	if n, err := q.IsFavorite(ctx, "like-1"); err != nil || n != 0 {
		t.Fatalf("取消后 IsFavorite 应为 0: n=%d err=%v", n, err)
	}
}

// TestTimestampFormats：锁死全库时间戳格式约定（keyset 排序正确性的根基，
// 误改这里会被本测试立刻抓住）。
func TestTimestampFormats(t *testing.T) {
	got := FormatTimestamp(time.Date(2026, 8, 22, 10, 30, 5, 123456789, time.UTC))
	if got != "2026-08-22T10:30:05.123Z" {
		t.Errorf("FormatTimestamp = %q, 与全库约定不符（migrations/0001 文件头）", got)
	}
	// 字典序 == 时间序的前提自检：相邻毫秒的字符串比较方向正确。
	older := FormatTimestamp(time.Date(2026, 8, 22, 10, 30, 5, 0, time.UTC))
	if !(older < got) {
		t.Errorf("时间戳字符串字典序与时间序不一致: %q 应小于 %q", older, got)
	}
	zone := time.FixedZone("CST", 8*3600)
	if d := FormatDay(time.Date(2026, 8, 22, 23, 30, 0, 0, zone)); d != "2026-08-22" {
		t.Errorf("FormatDay = %q, want 2026-08-22（本地时区日界）", d)
	}
}

// TestOpenTightensDBPermissions 验证 Open 跳过内存库路径，且在 POSIX 平台下将主库文件与
// 已存在的 -wal/-shm 伴生文件收紧为 0600。
func TestOpenTightensDBPermissions(t *testing.T) {
	// 跨平台行为：内存库路径跳过 chmod 且正常可用。
	memConn, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:) 失败: %v", err)
	}
	defer func() { _ = memConn.Close() }()
	var one int
	if err := memConn.QueryRow("SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("内存库查询失败: one=%d err=%v", one, err)
	}

	dbPath := filepath.Join(t.TempDir(), "qimeng.db")
	conn1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("首次 Open 文件库失败: %v", err)
	}
	defer func() { _ = conn1.Close() }()
	// 执行一次真实写入以触发 WAL/SHM 伴生文件创建。
	if _, err := conn1.Exec("CREATE TABLE perm_check (id INTEGER PRIMARY KEY); INSERT INTO perm_check(id) VALUES (1);"); err != nil {
		t.Fatalf("初始化测试表失败: %v", err)
	}

	if runtime.GOOS == "windows" {
		t.Skip("Windows 不使用 POSIX 文件权限位，已验证跨平台打开与写入行为")
	}

	assertMode := func(path string) {
		t.Helper()
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatalf("Stat(%s) 失败: %v", path, statErr)
		}
		if got := info.Mode().Perm(); got != dbFileMode {
			t.Fatalf("文件 %s 权限 = %#o, want %#o", path, got, dbFileMode)
		}
	}

	// 新建主库及已产生的伴生文件应为 0600。
	assertMode(dbPath)
	for _, sidecar := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if _, statErr := os.Stat(sidecar); statErr == nil {
			assertMode(sidecar)
		}
	}

	// 模拟存量宽权限（0644）库及已存在的 WAL/SHM，重新 Open 必须全部收紧回 0600。
	targets := []string{dbPath}
	for _, sidecar := range []string{dbPath + "-wal", dbPath + "-shm"} {
		if _, statErr := os.Stat(sidecar); statErr == nil {
			targets = append(targets, sidecar)
		}
	}
	for _, p := range targets {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatalf("放宽测试文件 %s 权限失败: %v", p, err)
		}
	}
	conn2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("二次 Open 文件库失败: %v", err)
	}
	defer func() { _ = conn2.Close() }()

	for _, p := range targets {
		assertMode(p)
	}

	// 确定性锁定三文件（主库 + -wal + -shm）全覆盖收紧契约。
	dummyBase := filepath.Join(t.TempDir(), "dummy.db")
	dummyTargets := []string{dummyBase, dummyBase + "-wal", dummyBase + "-shm"}
	for _, p := range dummyTargets {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatalf("创建模拟文件 %s 失败: %v", p, err)
		}
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatalf("放宽模拟文件 %s 权限失败: %v", p, err)
		}
	}
	tightenDBPermissions(dummyBase)
	for _, p := range dummyTargets {
		assertMode(p)
	}
}

func TestIsInMemoryDBPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"", true},
		{"   ", true},
		{":memory:", true},
		{":memory:?cache=shared", true},
		{"file::memory:", true},
		{"file::memory:?cache=shared", true},
		{"file:memdb1?mode=memory&cache=shared", true},
		{"file:memdb1?cache=shared&mode=memory", true},
		{"file:memdb1?mode=memory#frag", true},
		{"memdb1?mode=memory", true},
		{"/data/qimeng.db", false},
		{"/data/mode=memory.db", false},
		{"/data/mode=memory/qimeng.db", false},
		{"/data/mode=memory/qimeng.db?cache=shared", false},
		{"file:/data/qimeng.db?xmode=memory", false},
		{"file:/data/qimeng.db?mode=memory2", false},
		{"file:/data/qimeng.db?mode=rwc", false},
		{":memory:backup.db", false},
		{"file::memory:backup.db", false},
	}
	for _, tc := range cases {
		if got := isInMemoryDBPath(tc.path); got != tc.want {
			t.Errorf("isInMemoryDBPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

// TestOpenAppliesConnectionPragmas 锁定落盘库连接级 PRAGMA 与连接池契约：
// 持久性/外键/忙等待红线不削弱，同时生效面向 8GiB+ NAS/PC 的页缓存、连接池与 WAL 上限。
func TestOpenAppliesConnectionPragmas(t *testing.T) {
	conn, _ := openTestDB(t)

	if got := conn.Stats().MaxOpenConnections; got != maxOpenConns {
		t.Errorf("MaxOpenConnections = %d, want %d", got, maxOpenConns)
	}
	if pageCacheKiB != 32000 || maxOpenConns != 8 || maxIdleConns != 4 || connMaxIdleTime != 10*time.Minute {
		t.Errorf("连接池/页缓存默认值偏离预期: cache=%dKiB open=%d idle=%d idleTime=%v",
			pageCacheKiB, maxOpenConns, maxIdleConns, connMaxIdleTime)
	}

	var journalMode string
	if err := conn.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("查询 journal_mode 失败: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("journal_mode = %q, want wal", journalMode)
	}

	var syncMode int
	if err := conn.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil {
		t.Fatalf("查询 synchronous 失败: %v", err)
	}
	if syncMode != 2 {
		t.Errorf("synchronous = %d, want 2 (FULL)", syncMode)
	}

	var busyTimeout int
	if err := conn.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
		t.Fatalf("查询 busy_timeout 失败: %v", err)
	}
	if busyTimeout != busyTimeoutMS {
		t.Errorf("busy_timeout = %d, want %d", busyTimeout, busyTimeoutMS)
	}

	var foreignKeys int
	if err := conn.QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("查询 foreign_keys 失败: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("foreign_keys = %d, want 1", foreignKeys)
	}

	var cacheSize int
	if err := conn.QueryRow("PRAGMA cache_size").Scan(&cacheSize); err != nil {
		t.Fatalf("查询 cache_size 失败: %v", err)
	}
	if cacheSize != -pageCacheKiB {
		t.Errorf("cache_size = %d, want %d", cacheSize, -pageCacheKiB)
	}

	var journalLimit int64
	if err := conn.QueryRow("PRAGMA journal_size_limit").Scan(&journalLimit); err != nil {
		t.Fatalf("查询 journal_size_limit 失败: %v", err)
	}
	if journalLimit != journalSizeLimitBytes {
		t.Errorf("journal_size_limit = %d, want %d", journalLimit, journalSizeLimitBytes)
	}

	var tempStore int
	if err := conn.QueryRow("PRAGMA temp_store").Scan(&tempStore); err != nil {
		t.Fatalf("查询 temp_store 失败: %v", err)
	}
	if tempStore != 2 {
		t.Errorf("temp_store = %d, want 2 (MEMORY)", tempStore)
	}
}

// TestOpenReadOnly 验证只读连接池跳过内存库、在落盘 WAL 库上应用 PRAGMA 与只读约束。
func TestOpenReadOnly(t *testing.T) {
	memRO, err := OpenReadOnly(":memory:")
	if err != nil || memRO != nil {
		t.Fatalf("OpenReadOnly(:memory:) = (%v, %v), want (nil, nil)", memRO, err)
	}

	dbPath := filepath.Join(t.TempDir(), "ro.db")
	rw, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = rw.Close() })
	if err := Migrate(rw); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}

	ro, err := OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("OpenReadOnly 失败: %v", err)
	}
	if ro == nil {
		t.Fatal("OpenReadOnly 对落盘库返回 nil")
	}
	t.Cleanup(func() { _ = ro.Close() })

	if got := ro.Stats().MaxOpenConnections; got != readMaxOpenConns {
		t.Errorf("MaxOpenConnections = %d, want %d", got, readMaxOpenConns)
	}
	var tempStore, queryOnly, cacheSize, busyTimeout int
	if err := ro.QueryRow("PRAGMA temp_store").Scan(&tempStore); err != nil || tempStore != 2 {
		t.Errorf("ro temp_store = %d (err=%v), want 2 (MEMORY)", tempStore, err)
	}
	if err := ro.QueryRow("PRAGMA query_only").Scan(&queryOnly); err != nil || queryOnly != 1 {
		t.Errorf("ro query_only = %d (err=%v), want 1", queryOnly, err)
	}
	if err := ro.QueryRow("PRAGMA cache_size").Scan(&cacheSize); err != nil || cacheSize != -pageCacheKiB {
		t.Errorf("ro cache_size = %d (err=%v), want %d", cacheSize, err, -pageCacheKiB)
	}
	if err := ro.QueryRow("PRAGMA busy_timeout").Scan(&busyTimeout); err != nil || busyTimeout != busyTimeoutMS {
		t.Errorf("ro busy_timeout = %d (err=%v), want %d", busyTimeout, err, busyTimeoutMS)
	}

	var cnt int
	if err := ro.QueryRow("SELECT COUNT(*) FROM libraries").Scan(&cnt); err != nil || cnt != 0 {
		t.Errorf("只读池 SELECT 失败: cnt=%d err=%v", cnt, err)
	}
	if _, err := ro.Exec("INSERT INTO kv_settings (key, value, updated_at) VALUES ('k', 'v', '2026-01-01T00:00:00.000Z')"); err == nil {
		t.Error("只读池必须拒绝写操作，实际却执行成功")
	}
}
