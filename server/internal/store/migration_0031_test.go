package store

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// TestMigration0031BackfillConstraintsAndFTS 验证 Migration 0031（ADR-0060 / T-01）：
//   - 存量 0030 标签全量无损归入 scope='video'、parent_id=NULL、hidden=0，asset_tags 四列完好；
//   - CHECK 约束拒绝非法 scope 与 hidden 值；
//   - UNIQUE(scope, name) 允许跨 video/image 同名共存并拦截同 scope 重复；
//   - parent_id 外键 ON DELETE SET NULL 在删父标签后将子标签 parent_id 置空；
//   - 重建表后 FTS 触发器 asset_tags_fts_ai / asset_tags_fts_ad / tags_fts_u 持续同步，
//     同名标签与隐标签在 assets_fts 中跨视频与图集同时可搜；
//   - 0031 down 安全回退（跨池同名优先保留 video 行、外键无悬空），再次 up 幂等且 integrity_check=ok。
func TestMigration0031BackfillConstraintsAndFTS(t *testing.T) {
	conn, _ := openTestDB(t)
	migrateDownTo(t, conn, 30)

	now := FormatTimestamp(time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC))
	seedMigration0030Fixtures(t, conn, now)

	// 升至 0031，验证完整性、外键、回填、约束与 FTS 触发器。
	if err := Migrate(conn); err != nil {
		t.Fatalf("升级 0031 失败: %v", err)
	}
	assertSQLiteHealth(t, conn, "up-0031")
	assertMigration0031Backfill(t, conn, now)
	assertMigration0031ConstraintsAndFTS(t, conn, now)

	// 验证 down 可安全去重跨池同名标签、保持外键完整并回退新列，再 up 幂等。
	migrateDownTo(t, conn, 30)
	assertSQLiteHealth(t, conn, "down-0030")
	if columnExists(t, conn, "tags", "scope") || columnExists(t, conn, "tags", "parent_id") || columnExists(t, conn, "tags", "hidden") {
		t.Fatal("0031 down 后 tags.scope/parent_id/hidden 应已回退")
	}
	var keptID string
	if err := conn.QueryRow(`SELECT id FROM tags WHERE name = '丝袜'`).Scan(&keptID); err != nil {
		t.Fatalf("down 后读取保留的同名标签失败: %v", err)
	}
	if keptID != "tag-video-stockings" {
		t.Fatalf("down 遇到跨池同名应优先保留 video 行，got=%q", keptID)
	}

	if err := Migrate(conn); err != nil {
		t.Fatalf("二次升级 0031 失败: %v", err)
	}
	assertSQLiteHealth(t, conn, "re-up-0031")
}

func seedMigration0030Fixtures(t *testing.T, conn *sql.DB, now string) {
	t.Helper()
	stmts := []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO libraries (id, name, root_path, created_at, kind, enabled)
			 VALUES ('lib-31', '测试库', '/media/lib31', ?, 'normal', 1)`,
			[]any{now},
		},
		{
			`INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at)
			 VALUES ('asset-v1', 'lib-31', 'v1.mp4', 'v1.mp4', 'video', 100, ?, ?, ?)`,
			[]any{now, now, now},
		},
		{
			`INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at)
			 VALUES ('asset-i1', 'lib-31', 'i1.jpg', 'i1.jpg', 'image', 100, ?, ?, ?)`,
			[]any{now, now, now},
		},
		{
			`INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at)
			 VALUES ('asset-g1', 'lib-31', 'g1.gif', 'g1.gif', 'animated_image', 100, ?, ?, ?)`,
			[]any{now, now, now},
		},
		{
			`INSERT INTO tags (id, name, created_at) VALUES ('tag-video-stockings', '丝袜', ?)`,
			[]any{now},
		},
		{
			`INSERT INTO tags (id, name, created_at) VALUES ('tag-video-heels', '高跟鞋', ?)`,
			[]any{now},
		},
		{
			`INSERT INTO asset_tags (asset_id, tag_id, created_at, origin)
			 VALUES ('asset-v1', 'tag-video-stockings', ?, ?)`,
			[]any{now, OriginClient},
		},
	}
	for _, st := range stmts {
		if _, err := conn.Exec(st.sql, st.args...); err != nil {
			t.Fatalf("播种 0030 数据失败 (%s): %v", st.sql, err)
		}
	}
}

func assertSQLiteHealth(t *testing.T, conn *sql.DB, stage string) {
	t.Helper()
	var integrity string
	if err := conn.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil {
		t.Fatalf("%s: PRAGMA integrity_check 失败: %v", stage, err)
	}
	if integrity != "ok" {
		t.Fatalf("%s: PRAGMA integrity_check = %q, want ok", stage, integrity)
	}
	rows, err := conn.Query(`PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("%s: PRAGMA foreign_key_check 失败: %v", stage, err)
	}
	defer rows.Close()
	if rows.Next() {
		var tbl, parent string
		var rowid, fkid int64
		_ = rows.Scan(&tbl, &rowid, &parent, &fkid)
		t.Fatalf("%s: 存在外键违例 table=%s rowid=%d parent=%s fkid=%d", stage, tbl, rowid, parent, fkid)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("%s: 遍历 foreign_key_check 失败: %v", stage, err)
	}
}

func assertMigration0031Backfill(t *testing.T, conn *sql.DB, now string) {
	t.Helper()
	var scope, name, createdAt string
	var parentID sql.NullString
	var hidden int64
	if err := conn.QueryRow(
		`SELECT scope, name, parent_id, hidden, created_at FROM tags WHERE id = 'tag-video-stockings'`,
	).Scan(&scope, &name, &parentID, &hidden, &createdAt); err != nil {
		t.Fatalf("读取回填标签失败: %v", err)
	}
	if scope != "video" || name != "丝袜" || parentID.Valid || hidden != 0 || createdAt != now {
		t.Fatalf("存量标签回填异常: scope=%q name=%q parent=%+v hidden=%d created=%q",
			scope, name, parentID, hidden, createdAt)
	}

	var atCreated, atOrigin string
	if err := conn.QueryRow(
		`SELECT created_at, origin FROM asset_tags WHERE asset_id = 'asset-v1' AND tag_id = 'tag-video-stockings'`,
	).Scan(&atCreated, &atOrigin); err != nil {
		t.Fatalf("读取回填 asset_tags 失败: %v", err)
	}
	if atCreated != now || atOrigin != OriginClient {
		t.Fatalf("asset_tags 溯源列丢失: created=%q origin=%q", atCreated, atOrigin)
	}
}

func assertMigration0031ConstraintsAndFTS(t *testing.T, conn *sql.DB, now string) {
	t.Helper()
	// CHECK 拒绝非法 scope 与 hidden。
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, created_at) VALUES ('bad-scope', 'audio', '坏域', ?)`, now,
	); err == nil {
		t.Fatal("非法 scope='audio' 应被 CHECK 拒绝")
	}
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, hidden, created_at) VALUES ('bad-hidden', 'image', '坏隐藏', 2, ?)`, now,
	); err == nil {
		t.Fatal("非法 hidden=2 应被 CHECK 拒绝")
	}

	// UNIQUE(scope, name)：跨池同名放行，同池重名拦截。
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, hidden, created_at) VALUES ('tag-image-stockings', 'image', '丝袜', 0, ?)`, now,
	); err != nil {
		t.Fatalf("跨池同名标签应允许共存: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, hidden, created_at) VALUES ('tag-dup-video', 'video', '丝袜', 0, ?)`, now,
	); err == nil {
		t.Fatal("同 scope 重名标签应被 UNIQUE(scope, name) 拦截")
	}

	// 隐标签与层级子标签 + ON DELETE SET NULL 验证。
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, parent_id, hidden, created_at) VALUES ('tag-image-hidden', 'image', '隐秘标签', 'tag-image-stockings', 1, ?)`, now,
	); err != nil {
		t.Fatalf("插入子隐标签失败: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, parent_id, hidden, created_at) VALUES ('tag-tmp-parent', 'image', '临时父', NULL, 0, ?)`, now,
	); err != nil {
		t.Fatalf("插入临时父标签失败: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO tags (id, scope, name, parent_id, hidden, created_at) VALUES ('tag-tmp-child', 'image', '临时子', 'tag-tmp-parent', 0, ?)`, now,
	); err != nil {
		t.Fatalf("插入临时子标签失败: %v", err)
	}
	if _, err := conn.Exec(`DELETE FROM tags WHERE id = 'tag-tmp-parent'`); err != nil {
		t.Fatalf("删除临时父标签失败: %v", err)
	}
	var promotedParent sql.NullString
	if err := conn.QueryRow(`SELECT parent_id FROM tags WHERE id = 'tag-tmp-child'`).Scan(&promotedParent); err != nil {
		t.Fatalf("读取删除父后子标签 parent_id 失败: %v", err)
	}
	if promotedParent.Valid {
		t.Fatalf("ON DELETE SET NULL 应将子标签 parent_id 置 NULL，got=%q", promotedParent.String)
	}

	// FTS 触发器同步：图集挂同名「丝袜」与隐标签「隐秘标签」，视频与图集应同时被搜到。
	for _, tid := range []string{"tag-image-stockings", "tag-image-hidden"} {
		if _, err := conn.Exec(
			`INSERT INTO asset_tags (asset_id, tag_id, created_at, origin) VALUES ('asset-i1', ?, ?, ?)`,
			tid, now, OriginClient,
		); err != nil {
			t.Fatalf("绑定图集标签 %s 失败: %v", tid, err)
		}
	}
	var vText, iText string
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'asset-v1'`).Scan(&vText); err != nil {
		t.Fatalf("读取视频 assets_fts 失败: %v", err)
	}
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'asset-i1'`).Scan(&iText); err != nil {
		t.Fatalf("读取图集 assets_fts 失败: %v", err)
	}
	if !strings.Contains(vText, "丝袜") || !strings.Contains(iText, "丝袜") {
		t.Fatalf("跨池同名标签未同时进入视频/图集 FTS: v=%q i=%q", vText, iText)
	}
	if !strings.Contains(iText, "隐秘标签") {
		t.Fatalf("隐标签未进入 FTS: %q", iText)
	}

	// tags_fts_u：改图集子标签名后 FTS 同步刷新。
	if _, err := conn.Exec(`UPDATE tags SET name = '隐秘已改名' WHERE id = 'tag-image-hidden'`); err != nil {
		t.Fatalf("重命名标签失败: %v", err)
	}
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'asset-i1'`).Scan(&iText); err != nil {
		t.Fatalf("改名后读取 assets_fts 失败: %v", err)
	}
	if strings.Contains(iText, "隐秘标签") || !strings.Contains(iText, "隐秘已改名") {
		t.Fatalf("tags_fts_u 未同步改名结果: %q", iText)
	}

	// asset_tags_fts_ad：解绑后从 FTS 移除。
	if _, err := conn.Exec(`DELETE FROM asset_tags WHERE asset_id = 'asset-i1' AND tag_id = 'tag-image-hidden'`); err != nil {
		t.Fatalf("解绑标签失败: %v", err)
	}
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'asset-i1'`).Scan(&iText); err != nil {
		t.Fatalf("解绑后读取 assets_fts 失败: %v", err)
	}
	if strings.Contains(iText, "隐秘已改名") {
		t.Fatalf("asset_tags_fts_ad 未移除已解绑标签: %q", iText)
	}
}

// TestMigration0031ExplainQueryPlans 锁定 0031 重建与新增索引在标签池作用域查询、
// 反查关联资产及 browse 嵌套子树筛选上的执行计划，防止全表扫描退化（ADR-0011）。
func TestMigration0031ExplainQueryPlans(t *testing.T) {
	conn, _ := openTestDB(t)

	t.Run("tags_by_scope_and_parent", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT id, name FROM tags WHERE scope = ? AND parent_id = ? ORDER BY name`,
			"image", "root-1")
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "idx_tags_scope_parent") {
			t.Fatalf("按 (scope, parent_id) 未命中 idx_tags_scope_parent:\n%s", joined)
		}
	})

	t.Run("tags_by_scope_and_name", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT id, scope, name, parent_id, hidden, created_at FROM tags WHERE scope = ? AND name = ?`,
			"image", "丝袜")
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "USING INDEX sqlite_autoindex_tags_") {
			t.Fatalf("按 (scope, name) 未命中唯一索引:\n%s", joined)
		}
	})

	t.Run("asset_ids_by_tag_id", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT DISTINCT asset_id FROM asset_tags WHERE tag_id IN (SELECT value FROM json_each(?))`,
			`["t1","t2"]`)
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "idx_asset_tags_tag") {
			t.Fatalf("按 tag_id 批量反查资产未命中 idx_asset_tags_tag:\n%s", joined)
		}
	})

	t.Run("browse_nested_tag_subtree_filter", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT a.asset_id FROM assets a
			 WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
			   AND NOT EXISTS (
			       SELECT 1 FROM json_each(?) grp
			       WHERE NOT EXISTS (
			           SELECT 1 FROM json_each(grp.value) jt
			           WHERE EXISTS (
			               SELECT 1 FROM asset_tags at2
			               WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))`,
			`[["root","child1"],["tag2"]]`)
		joined := strings.Join(plan, "\n")
		if strings.Contains(joined, "SCAN asset_tags") || strings.Contains(joined, "SCAN at2") {
			t.Fatalf("browse 标签子树筛选退化为 asset_tags 全表扫描:\n%s", joined)
		}
	})
}
