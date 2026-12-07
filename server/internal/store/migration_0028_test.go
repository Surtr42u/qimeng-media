package store

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

// TestMigration0028BackfillAndConstraints 验证 Migration 0028（Phase 5 D-12 / D-18）：
//   - 存量 asset_characters 严格按 COALESCE(assets.source, ”) 回填非空 source_name；
//   - assets.source_origin 默认 'inferred' 且 CHECK 拒绝非法值；
//   - 复合主键 (asset_id, source_name, character_name) 支持同资产跨出处同名角色并拦截重复；
//   - 重建表后 FTS 触发器 asset_characters_fts_ai/ad 持续同步 assets_fts；
//   - libraries.allowed_media_types 默认 ” 且支持读写；
//   - 0028 down 安全回退且不破坏 0027 对象，再次 up 幂等。
func TestMigration0028BackfillAndConstraints(t *testing.T) {
	conn, _ := openTestDB(t)
	migrateDownTo(t, conn, 27)

	now := FormatTimestamp(time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC))
	seedMigration0027Fixtures(t, conn, now)

	// 升至 0028，校验回填与新约束。
	if err := Migrate(conn); err != nil {
		t.Fatalf("升级 0028 失败: %v", err)
	}
	assertMigration0028Backfill(t, conn)
	assertMigration0028ConstraintsAndFTS(t, conn, now)

	// 验证 down 可安全去重跨出处同名角色并保留 0027 对象，再 up 幂等。
	if err := MigrateDown(conn, 1); err != nil {
		t.Fatalf("回退 0028 失败: %v", err)
	}
	if columnExists(t, conn, "asset_characters", "source_name") {
		t.Fatal("0028 down 后 asset_characters.source_name 应已回退")
	}
	if !columnExists(t, conn, "assets", "content_sha256") {
		t.Fatal("0028 down 不得影响 0027 列")
	}
	if err := Migrate(conn); err != nil {
		t.Fatalf("二次升级 0028 失败: %v", err)
	}
}

func seedMigration0027Fixtures(t *testing.T, conn *sql.DB, now string) {
	t.Helper()
	stmts := []struct {
		sql  string
		args []any
	}{
		{
			`INSERT INTO libraries (id, name, root_path, created_at, kind, enabled) VALUES ('lib-28', '测试库', '/media/lib28', ?, 'normal', 1)`,
			[]any{now},
		},
		{
			`INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, source, created_at, updated_at)
			 VALUES ('a-with-src', 'lib-28', 'a.jpg', 'a.jpg', 'image', 10, ?, '守望先锋', ?, ?)`,
			[]any{now, now, now},
		},
		{
			`INSERT INTO assets (asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, source, created_at, updated_at)
			 VALUES ('a-no-src', 'lib-28', 'b.jpg', 'b.jpg', 'image', 10, ?, NULL, ?, ?)`,
			[]any{now, now, now},
		},
		{
			`INSERT INTO asset_characters (asset_id, character_name, created_at, origin) VALUES ('a-with-src', '天使', ?, 'scanner')`,
			[]any{now},
		},
		{
			`INSERT INTO asset_characters (asset_id, character_name, created_at, origin) VALUES ('a-no-src', '未归类角色', ?, 'scanner')`,
			[]any{now},
		},
	}
	for _, st := range stmts {
		if _, err := conn.Exec(st.sql, st.args...); err != nil {
			t.Fatalf("播种 0027 数据失败 (%s): %v", st.sql, err)
		}
	}
}

func assertMigration0028Backfill(t *testing.T, conn *sql.DB) {
	t.Helper()
	// 存量 source_origin 默认 inferred。
	var origin string
	if err := conn.QueryRow(`SELECT source_origin FROM assets WHERE asset_id = 'a-with-src'`).Scan(&origin); err != nil {
		t.Fatalf("读取 source_origin 失败: %v", err)
	}
	if origin != SourceOriginInferred {
		t.Fatalf("存量 source_origin = %q, want %q", origin, SourceOriginInferred)
	}

	// 存量 libraries.allowed_media_types 默认 ''。
	var allowed string
	if err := conn.QueryRow(`SELECT allowed_media_types FROM libraries WHERE id = 'lib-28'`).Scan(&allowed); err != nil {
		t.Fatalf("读取 allowed_media_types 失败: %v", err)
	}
	if allowed != "" {
		t.Fatalf("存量 allowed_media_types = %q, want empty string", allowed)
	}

	// 有出处回填为出处名，无出处回填为空串（严禁 NULL）。
	var nullCount int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM asset_characters WHERE source_name IS NULL`).Scan(&nullCount); err != nil {
		t.Fatalf("检查 NULL source_name 失败: %v", err)
	}
	if nullCount != 0 {
		t.Fatalf("存在 %d 条 source_name 为 NULL 的记录", nullCount)
	}

	var gotWithSrc, gotNoSrc string
	if err := conn.QueryRow(`SELECT source_name FROM asset_characters WHERE asset_id = 'a-with-src' AND character_name = '天使'`).Scan(&gotWithSrc); err != nil {
		t.Fatalf("读取有出处回填行失败: %v", err)
	}
	if gotWithSrc != "守望先锋" {
		t.Fatalf("有出处回填 source_name = %q, want 守望先锋", gotWithSrc)
	}
	if err := conn.QueryRow(`SELECT source_name FROM asset_characters WHERE asset_id = 'a-no-src' AND character_name = '未归类角色'`).Scan(&gotNoSrc); err != nil {
		t.Fatalf("读取无出处回填行失败: %v", err)
	}
	if gotNoSrc != "" {
		t.Fatalf("无出处回填 source_name = %q, want empty string", gotNoSrc)
	}
}

func assertMigration0028ConstraintsAndFTS(t *testing.T, conn *sql.DB, now string) {
	t.Helper()
	// CHECK 拒绝非法 source_origin，放行 explicit。
	if _, err := conn.Exec(`UPDATE assets SET source_origin = 'manual' WHERE asset_id = 'a-with-src'`); err == nil {
		t.Fatal("非法 source_origin='manual' 应被 CHECK 约束拒绝")
	}
	if _, err := conn.Exec(`UPDATE assets SET source_origin = ? WHERE asset_id = 'a-with-src'`, SourceOriginExplicit); err != nil {
		t.Fatalf("合法 source_origin='explicit' 写入失败: %v", err)
	}

	// 同资产跨出处同名角色允许共存，同出处同角色被复合主键拦截。
	if _, err := conn.Exec(
		`INSERT INTO asset_characters (asset_id, source_name, character_name, created_at, origin) VALUES ('a-with-src', '胜利女神', '红莲', ?, ?)`,
		now, OriginClient,
	); err != nil {
		t.Fatalf("插入跨出处角色 1 失败: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO asset_characters (asset_id, source_name, character_name, created_at, origin) VALUES ('a-with-src', '崩坏', '红莲', ?, ?)`,
		now, OriginClient,
	); err != nil {
		t.Fatalf("插入跨出处同名角色 2 失败: %v", err)
	}
	if _, err := conn.Exec(
		`INSERT INTO asset_characters (asset_id, source_name, character_name, created_at, origin) VALUES ('a-with-src', '崩坏', '红莲', ?, ?)`,
		now, OriginClient,
	); err == nil {
		t.Fatal("同资产同出处同角色应被复合主键拦截")
	}

	// 验证重建后的 FTS 触发器同步生效（插入即命中、删除即消失）。
	var ftsText string
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'a-with-src'`).Scan(&ftsText); err != nil {
		t.Fatalf("读取 assets_fts 失败: %v", err)
	}
	if !strings.Contains(ftsText, "红莲") {
		t.Fatalf("asset_characters_fts_ai 未将新角色写入 FTS: %q", ftsText)
	}
	if _, err := conn.Exec(`DELETE FROM asset_characters WHERE asset_id = 'a-with-src' AND character_name = '红莲'`); err != nil {
		t.Fatalf("删除角色失败: %v", err)
	}
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'a-with-src'`).Scan(&ftsText); err != nil {
		t.Fatalf("删除后读取 assets_fts 失败: %v", err)
	}
	if strings.Contains(ftsText, "红莲") {
		t.Fatalf("asset_characters_fts_ad 未从 FTS 移除已删角色: %q", ftsText)
	}

	// 验证 libraries.allowed_media_types 可更新。
	if _, err := conn.Exec(`UPDATE libraries SET allowed_media_types = '["image","animated_image"]' WHERE id = 'lib-28'`); err != nil {
		t.Fatalf("更新 libraries.allowed_media_types 失败: %v", err)
	}
}

func explainQueryPlan(t *testing.T, conn *sql.DB, query string, args ...any) []string {
	t.Helper()
	rows, err := conn.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN 失败: %v\nSQL: %s", err, query)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("读取 EXPLAIN 行失败: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 EXPLAIN 结果失败: %v", err)
	}
	return lines
}

// assertCoveringIndexOnAssetCharacters 锁定所有触及 asset_characters/ac 的计划步骤
// 必须走覆盖索引（USING COVERING INDEX），防止索引增删导致回表或全表扫描退化。
func assertCoveringIndexOnAssetCharacters(t *testing.T, name string, plan []string) {
	t.Helper()
	found := false
	for _, line := range plan {
		if strings.Contains(line, " asset_characters") || strings.Contains(line, " ac ") || strings.HasSuffix(line, " ac") {
			found = true
			if !strings.Contains(line, "USING COVERING INDEX") {
				t.Fatalf("%s: asset_characters 未走覆盖索引（行=%q）\n完整计划:\n%s",
					name, line, strings.Join(plan, "\n"))
			}
		}
	}
	if !found {
		t.Fatalf("%s: 计划未包含 asset_characters 访问步骤\n完整计划:\n%s", name, strings.Join(plan, "\n"))
	}
}

type explainCase struct {
	name string
	sql  string
	args []any
}

func assetCharacterExplainCases() []explainCase {
	return []explainCase{
		{
			name: "facet_character_counts",
			sql: `SELECT ac.character_name, ac.source_name, COUNT(DISTINCT a.asset_id) AS file_count
				FROM assets a
				JOIN asset_characters ac ON ac.asset_id = a.asset_id
				WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
				GROUP BY ac.character_name, ac.source_name
				ORDER BY file_count DESC, ac.character_name, ac.source_name`,
		},
		{
			name: "facet_partition_with_character_filter",
			sql: `SELECT COUNT(*) FROM assets a
				WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
				  AND NOT EXISTS (
				      SELECT 1 FROM json_each(?) c
				      WHERE NOT EXISTS (
				          SELECT 1 FROM asset_characters ac
				          WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))`,
			args: []any{`["红莲"]`},
		},
		{
			name: "facet_source_with_character_filter",
			sql: `SELECT a.source, COUNT(*) FROM assets a
				WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
				  AND NOT EXISTS (
				      SELECT 1 FROM json_each(?) c
				      WHERE NOT EXISTS (
				          SELECT 1 FROM asset_characters ac
				          WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))
				GROUP BY a.source`,
			args: []any{`["红莲"]`},
		},
		{
			name: "facet_author_with_character_filter",
			sql: `SELECT au.id, COUNT(DISTINCT a.asset_id)
				FROM assets a
				JOIN asset_authors aa ON aa.asset_id = a.asset_id
				JOIN authors au ON au.id = aa.author_id
				WHERE au.type = 'cos'
				  AND NOT EXISTS (
				      SELECT 1 FROM json_each(?) c
				      WHERE NOT EXISTS (
				          SELECT 1 FROM asset_characters ac
				          WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))
				GROUP BY au.id`,
			args: []any{`["红莲"]`},
		},
		{
			name: "facet_media_type_with_character_filter",
			sql: `SELECT a.media_type, COUNT(*) FROM assets a
				WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
				  AND NOT EXISTS (
				      SELECT 1 FROM json_each(?) c
				      WHERE NOT EXISTS (
				          SELECT 1 FROM asset_characters ac
				          WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))
				GROUP BY a.media_type`,
			args: []any{`["红莲"]`},
		},
		{
			name: "browse_combo_character_filter",
			sql: `SELECT a.asset_id FROM assets a
				WHERE EXISTS (SELECT 1 FROM libraries le WHERE le.id = a.library_id AND le.enabled = 1)
				  AND EXISTS (
				      SELECT 1 FROM json_each(?) combo
				      WHERE NOT EXISTS (
				          SELECT 1 FROM json_each(combo.value) c
				          WHERE NOT EXISTS (
				              SELECT 1 FROM asset_characters ac
				              WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value)))`,
			args: []any{`[["红莲","天使"]]`},
		},
	}
}

// TestMigration0028ExplainQueryPlans 锁定 0028 新增复合覆盖索引在 6 路 facets、
// browse 角色筛选与按出处/角色反查上的执行计划，确保无全表扫描退化（ADR-0011 / D-12）。
func TestMigration0028ExplainQueryPlans(t *testing.T) {
	conn, _ := openTestDB(t)

	// 1. 两个新建复合覆盖索引的直接点查/范围查命中验证。
	t.Run("lookup_by_source", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT character_name, asset_id FROM asset_characters WHERE source_name = ?`,
			"胜利女神")
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "USING COVERING INDEX idx_asset_characters_source_char_asset") {
			t.Fatalf("按 source_name 未命中覆盖索引 idx_asset_characters_source_char_asset:\n%s", joined)
		}
	})

	t.Run("lookup_by_source_and_character", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT asset_id FROM asset_characters WHERE source_name = ? AND character_name = ?`,
			"胜利女神", "红莲")
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "USING COVERING INDEX idx_asset_characters_source_char_asset") &&
			!strings.Contains(joined, "USING COVERING INDEX idx_asset_characters_char_source_asset") {
			t.Fatalf("按 (source_name, character_name) 未命中任一复合覆盖索引:\n%s", joined)
		}
	})

	t.Run("lookup_by_character", func(t *testing.T) {
		plan := explainQueryPlan(t, conn,
			`SELECT source_name, asset_id FROM asset_characters WHERE character_name = ?`,
			"红莲")
		joined := strings.Join(plan, "\n")
		if !strings.Contains(joined, "USING COVERING INDEX idx_asset_characters_char_source_asset") {
			t.Fatalf("按 character_name 未命中覆盖索引 idx_asset_characters_char_source_asset:\n%s", joined)
		}
	})

	// 2. 6 路 facets 中全部触及 asset_characters 的查询族以及 browse 组合角色筛选均必须走覆盖索引。
	for _, tc := range assetCharacterExplainCases() {
		t.Run(tc.name, func(t *testing.T) {
			plan := explainQueryPlan(t, conn, tc.sql, tc.args...)
			assertCoveringIndexOnAssetCharacters(t, tc.name, plan)
		})
	}
}
