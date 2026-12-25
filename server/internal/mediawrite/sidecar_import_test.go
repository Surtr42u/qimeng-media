package mediawrite

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func createSyntheticSidecarDB(t *testing.T, path, bindingTable string, edges [][2]string, bindings [][2]string) {
	t.Helper()
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("打开合成 sidecar 库失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	stmts := []string{
		`CREATE TABLE tag_hierarchy (parent TEXT NOT NULL, child TEXT NOT NULL)`,
		`CREATE TABLE ` + bindingTable + ` (asset_id TEXT NOT NULL, tag TEXT NOT NULL)`,
	}
	for _, s := range stmts {
		if _, err := conn.Exec(s); err != nil {
			t.Fatalf("建表失败 (%s): %v", s, err)
		}
	}
	for _, e := range edges {
		if _, err := conn.Exec(`INSERT INTO tag_hierarchy (parent, child) VALUES (?, ?)`, e[0], e[1]); err != nil {
			t.Fatalf("插层级边失败: %v", err)
		}
	}
	for _, b := range bindings {
		if _, err := conn.Exec(`INSERT INTO `+bindingTable+` (asset_id, tag) VALUES (?, ?)`, b[0], b[1]); err != nil {
			t.Fatalf("插绑定失败: %v", err)
		}
	}
}

func TestImportTagSidecars_DryRunApplyRenamesAncestorsAndIdempotent(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	stamp := store.FormatTimestamp(now.Add(-time.Hour))

	conn, err := store.Open(filepath.Join(dir, "main.db"))
	if err != nil {
		t.Fatalf("Open main.db 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	if _, err := q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: "lib-sc", Name: "合成库", RootPath: filepath.Join(dir, "media"),
		Kind: scanner.LibraryKindNormal, CreatedAt: stamp,
	}); err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	for _, a := range []struct{ id, rel, mt string }{
		{"img-1", "p1.jpg", scanner.MediaTypeImage},
		{"gif-1", "g1.gif", scanner.MediaTypeAnimatedImage},
		{"vid-1", "v1.mp4", scanner.MediaTypeVideo},
	} {
		if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: a.id, LibraryID: "lib-sc", RelPath: a.rel, FileName: a.rel,
			MediaType: a.mt, SizeBytes: 100, Mtime: stamp, CreatedAt: stamp, UpdatedAt: stamp,
		}); err != nil {
			t.Fatalf("UpsertAsset(%s) 失败: %v", a.id, err)
		}
	}
	// 主库已有视频标签「丝袜」，验证复用不重造。
	if _, err := q.CreateScopedTag(ctx, db.CreateScopedTagParams{
		ID: "existing-vid-stockings", Scope: TagScopeVideo, Name: "丝袜", CreatedAt: stamp,
	}); err != nil {
		t.Fatalf("预置视频标签失败: %v", err)
	}

	imageDB := filepath.Join(dir, "image-sidecar.db")
	createSyntheticSidecarDB(t, imageDB, "annotation_tags",
		[][2]string{
			{"高跟鞋", "长靴"},
			{"长靴", "过膝靴"},
			{"丝袜", "黑丝"},
			{"玩法", "束缚"}, // 图集侧「束缚」应归一为「拘束」
		},
		[][2]string{
			{"img-1", "过膝靴"},
			{"img-1", "后入"},   // 图集侧「后入」应归一为「后入式」
			{"gif-1", "束缚"},   // 动图归 image 池，且自动补齐祖先「玩法」
			{"vid-1", "黑丝"},   // 跨类视频资产 → skippedWrongScope
			{"missing", "黑丝"}, // 不存在资产 → skippedMissingAsset
		},
	)

	videoDB := filepath.Join(dir, "video-sidecar.db")
	createSyntheticSidecarDB(t, videoDB, "video_tags",
		[][2]string{
			{"丝袜", "黑丝"},
			{"丝袜", "连体丝袜"}, // 0 资产命中也必须建入视频池
		},
		[][2]string{
			{"vid-1", "黑丝"},
			{"img-1", "黑丝"}, // 跨类图片资产 → skippedWrongScope
		},
	)

	// 1. Dry-run：零写入但输出完整准确摘要。
	dryRes, err := ImportTagSidecars(ctx, conn, SidecarImportOptions{
		ImageDBPath: imageDB,
		VideoDBPath: videoDB,
		Apply:       false,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("DryRun 失败: %v", err)
	}
	if !dryRes.DryRun || len(dryRes.Scopes) != 2 {
		t.Fatalf("DryRun 摘要异常: %+v", dryRes)
	}
	imgSum, vidSum := dryRes.Scopes[0], dryRes.Scopes[1]
	if imgSum.RenamedTags != 2 || imgSum.SkippedMissingAsset != 1 || imgSum.SkippedWrongScope != 1 {
		t.Fatalf("图集 dry-run 摘要异常: %+v", imgSum)
	}
	if imgSum.BindingsAdded != 3 || imgSum.AncestorBindingsAdded != 3 || imgSum.AffectedAssets != 2 {
		t.Fatalf("图集绑定计数异常: %+v", imgSum)
	}
	if vidSum.TagsExisting != 1 || vidSum.TagsCreated != 2 || vidSum.SkippedWrongScope != 1 || vidSum.BindingsAdded != 1 || vidSum.AncestorBindingsAdded != 1 {
		t.Fatalf("视频 dry-run 摘要异常: %+v", vidSum)
	}
	allBefore, _ := q.ListAllTags(ctx)
	if len(allBefore) != 1 {
		t.Fatalf("DryRun 不得写入任何新标签，实际 %d", len(allBefore))
	}

	// 2. Apply：单事务植入，核对命名归一、0 资产子集、祖先补齐、tag_set_updated_at 与 FTS。
	applyRes, err := ImportTagSidecars(ctx, conn, SidecarImportOptions{
		ImageDBPath: imageDB,
		VideoDBPath: videoDB,
		Apply:       true,
		Now:         func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Apply 失败: %v", err)
	}
	if applyRes.DryRun {
		t.Fatalf("Apply 不应标记 DryRun=true")
	}

	// 验证图片 img-1 拥有「过膝靴」「长靴」「高跟鞋」「后入式」（无「后入」）。
	imgRefs, _ := q.ListAssetTagRefs(ctx, "img-1")
	var imgNames []string
	for _, r := range imgRefs {
		imgNames = append(imgNames, r.Name)
	}
	slices.Sort(imgNames)
	if !slices.Equal(imgNames, []string{"后入式", "过膝靴", "长靴", "高跟鞋"}) {
		t.Fatalf("img-1 导入标签异常: %v", imgNames)
	}

	// 验证动图 gif-1 拥有「拘束」「玩法」（无「束缚」）。
	gifRefs, _ := q.ListAssetTagRefs(ctx, "gif-1")
	var gifNames []string
	for _, r := range gifRefs {
		gifNames = append(gifNames, r.Name)
	}
	slices.Sort(gifNames)
	if !slices.Equal(gifNames, []string{"拘束", "玩法"}) {
		t.Fatalf("gif-1 导入标签异常: %v", gifNames)
	}

	// 验证视频池包含 0 资产命中的「连体丝袜」，且挂在既有「丝袜」下。
	vidTag, err := q.GetTagByScopeAndName(ctx, db.GetTagByScopeAndNameParams{Scope: TagScopeVideo, Name: "连体丝袜"})
	if err != nil || !vidTag.ParentID.Valid || vidTag.ParentID.String != "existing-vid-stockings" {
		t.Fatalf("视频 0 资产子集「连体丝袜」未正确挂在丝袜下: tag=%+v err=%v", vidTag, err)
	}

	// 验证 FTS 触发器同步生效，搜「过膝靴」和「黑丝」均可命中。
	var ftsImg, ftsVid string
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'img-1'`).Scan(&ftsImg); err != nil {
		t.Fatalf("读取 img-1 FTS 失败: %v", err)
	}
	if err := conn.QueryRow(`SELECT all_text FROM assets_fts WHERE asset_id = 'vid-1'`).Scan(&ftsVid); err != nil {
		t.Fatalf("读取 vid-1 FTS 失败: %v", err)
	}
	if !strings.Contains(ftsImg, "过膝靴") || !strings.Contains(ftsImg, "后入式") || !strings.Contains(ftsVid, "黑丝") || !strings.Contains(ftsVid, "丝袜") {
		t.Fatalf("导入后 FTS 触发器未同步: img=%q vid=%q", ftsImg, ftsVid)
	}

	// 验证 tag_set_updated_at 更新。
	assetImg, _ := q.GetAsset(ctx, "img-1")
	if assetImg.TagSetUpdatedAt != store.FormatTimestamp(now) {
		t.Fatalf("img-1 tag_set_updated_at 未更新: got=%q", assetImg.TagSetUpdatedAt)
	}

	// 3. 再次 Apply 完全幂等：0 新建、0 新增绑定、0 受影响资产。
	secondRes, err := ImportTagSidecars(ctx, conn, SidecarImportOptions{
		ImageDBPath: imageDB,
		VideoDBPath: videoDB,
		Apply:       true,
		Now:         func() time.Time { return now.Add(time.Minute) },
	})
	if err != nil {
		t.Fatalf("二次幂等 Apply 失败: %v", err)
	}
	for _, sc := range secondRes.Scopes {
		if sc.TagsCreated != 0 || sc.HierarchyEdgesSet != 0 || sc.BindingsAdded != 0 || sc.AncestorBindingsAdded != 0 || sc.AffectedAssets != 0 {
			t.Fatalf("二次导入未保持幂等: %+v", sc)
		}
	}
}

func TestImportTagSidecars_RejectsDepthOverflowAndCycle(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "main.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}

	deepDB := filepath.Join(dir, "deep.db")
	createSyntheticSidecarDB(t, deepDB, "annotation_tags",
		[][2]string{{"L1", "L2"}, {"L2", "L3"}, {"L3", "L4"}}, nil)
	if _, err := ImportTagSidecars(ctx, conn, SidecarImportOptions{ImageDBPath: deepDB, Apply: true}); err == nil {
		t.Fatal("超过 3 级深度的 sidecar 应被拒绝")
	}

	cycleDB := filepath.Join(dir, "cycle.db")
	createSyntheticSidecarDB(t, cycleDB, "video_tags",
		[][2]string{{"A", "B"}, {"B", "A"}}, nil)
	if _, err := ImportTagSidecars(ctx, conn, SidecarImportOptions{VideoDBPath: cycleDB, Apply: true}); err == nil {
		t.Fatal("包含环的 sidecar 应被拒绝")
	}
}
