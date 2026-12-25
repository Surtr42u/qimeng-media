package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func newTagsTestService(t *testing.T, clock func() time.Time) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "tags.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	now := store.FormatTimestamp(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC))
	lib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: "lib-tags", Name: "常规库", RootPath: filepath.Join(dir, "media"),
		Kind: scanner.LibraryKindNormal, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	bus := events.NewBus(nil, 0)
	t.Cleanup(bus.Close)
	svc := New(Options{
		Conn:    conn,
		Queries: q,
		Bus:     bus,
		Config:  &config.Config{DataDir: dir},
		Now:     clock,
	})
	return svc, lib.ID
}

func TestTagScopeForMediaType(t *testing.T) {
	cases := []struct {
		mediaType string
		want      string
	}{
		{scanner.MediaTypeVideo, TagScopeVideo},
		{scanner.MediaTypeImage, TagScopeImage},
		{scanner.MediaTypeAnimatedImage, TagScopeImage},
		{"unknown", ""},
	}
	for _, tc := range cases {
		if got := TagScopeForMediaType(tc.mediaType); got != tc.want {
			t.Fatalf("TagScopeForMediaType(%q) = %q, want %q", tc.mediaType, got, tc.want)
		}
	}
}

func TestReplaceAssetTags_SuccessDedupeAndClear(t *testing.T) {
	ctx := context.Background()
	current := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, libID := newTagsTestService(t, func() time.Time { return current })
	seedStamp := store.FormatTimestamp(current.Add(-time.Hour))

	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-t1", LibraryID: libID, RelPath: "1.jpg", FileName: "1.jpg",
		MediaType: scanner.MediaTypeImage, SizeBytes: 100, Mtime: seedStamp, CreatedAt: seedStamp, UpdatedAt: seedStamp,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	for _, spec := range []struct{ id, name string }{
		{"tag-a", "风景"},
		{"tag-b", "人像"},
		{"tag-c", "夜景"},
	} {
		if _, err := svc.q.CreateScopedTag(ctx, db.CreateScopedTagParams{
			ID: spec.id, Scope: TagScopeImage, Name: spec.name, CreatedAt: seedStamp,
		}); err != nil {
			t.Fatalf("CreateScopedTag(%s) 失败: %v", spec.id, err)
		}
	}

	// 去重与空串过滤 + 写入 OriginClient + 更新 tag_set_updated_at。
	if err := svc.ReplaceAssetTags(ctx, "asset-t1", []string{"", "tag-a", "tag-b", "tag-a"}); err != nil {
		t.Fatalf("ReplaceAssetTags 失败: %v", err)
	}
	rows, err := svc.q.ListAllAssetTags(ctx)
	if err != nil {
		t.Fatalf("ListAllAssetTags 失败: %v", err)
	}
	var gotNames []string
	for _, r := range rows {
		if r.AssetID == "asset-t1" {
			gotNames = append(gotNames, r.Name)
		}
	}
	if !slices.Equal(gotNames, []string{"人像", "风景"}) {
		t.Fatalf("替换后标签不符: got=%v", gotNames)
	}
	var originCount int
	if err := svc.conn.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM asset_tags WHERE asset_id = ? AND origin = ?`,
		"asset-t1", store.OriginClient,
	).Scan(&originCount); err != nil || originCount != 2 {
		t.Fatalf("origin 未标记为 client: count=%d err=%v", originCount, err)
	}
	asset, err := svc.q.GetAsset(ctx, "asset-t1")
	if err != nil {
		t.Fatalf("GetAsset 失败: %v", err)
	}
	if asset.TagSetUpdatedAt != store.FormatTimestamp(current) {
		t.Fatalf("tag_set_updated_at 未随动: got=%q want=%q", asset.TagSetUpdatedAt, store.FormatTimestamp(current))
	}

	// 传空列表应清空全部绑定并推进 tag_set_updated_at。
	current = current.Add(5 * time.Minute)
	if err := svc.ReplaceAssetTags(ctx, "asset-t1", nil); err != nil {
		t.Fatalf("清空标签失败: %v", err)
	}
	rows, err = svc.q.ListAllAssetTags(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatalf("清空后仍有残留绑定: len=%d err=%v", len(rows), err)
	}
	asset, err = svc.q.GetAsset(ctx, "asset-t1")
	if err != nil || asset.TagSetUpdatedAt != store.FormatTimestamp(current) {
		t.Fatalf("清空后 tag_set_updated_at 未推进: got=%q err=%v", asset.TagSetUpdatedAt, err)
	}
}

func TestReplaceAssetTags_ErrorsPreserveExistingBindings(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	svc, libID := newTagsTestService(t, func() time.Time { return now })
	stamp := store.FormatTimestamp(now)

	// 1. 资产不存在 → ErrAssetNotFound。
	if err := svc.ReplaceAssetTags(ctx, "missing-asset", []string{"tag-x"}); !errors.Is(err, ErrAssetNotFound) {
		t.Fatalf("期望 ErrAssetNotFound，得到: %v", err)
	}

	// 2. 存在既有绑定时，传入不存在的标签 → *TagNotFoundError 且旧绑定完好无损。
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-t2", LibraryID: libID, RelPath: "2.jpg", FileName: "2.jpg",
		MediaType: scanner.MediaTypeImage, SizeBytes: 100, Mtime: stamp, CreatedAt: stamp, UpdatedAt: stamp,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	if _, err := svc.q.CreateScopedTag(ctx, db.CreateScopedTagParams{
		ID: "tag-keep", Scope: TagScopeImage, Name: "保留", CreatedAt: stamp,
	}); err != nil {
		t.Fatalf("CreateScopedTag 失败: %v", err)
	}
	if _, err := svc.q.CreateScopedTag(ctx, db.CreateScopedTagParams{
		ID: "tag-video-only", Scope: TagScopeVideo, Name: "仅视频", CreatedAt: stamp,
	}); err != nil {
		t.Fatalf("CreateScopedTag(video) 失败: %v", err)
	}
	if err := svc.ReplaceAssetTags(ctx, "asset-t2", []string{"tag-keep"}); err != nil {
		t.Fatalf("预置标签失败: %v", err)
	}

	err := svc.ReplaceAssetTags(ctx, "asset-t2", []string{"tag-keep", "tag-missing"})
	var notFound *TagNotFoundError
	if !errors.As(err, &notFound) || notFound.TagID != "tag-missing" {
		t.Fatalf("期望 *TagNotFoundError{TagID: tag-missing}，得到: %v", err)
	}

	// 3. 跨作用域绑定（图片资产挂 video 标签）→ *TagValidationError 且旧绑定完好无损。
	err = svc.ReplaceAssetTags(ctx, "asset-t2", []string{"tag-keep", "tag-video-only"})
	var valErr *TagValidationError
	if !errors.As(err, &valErr) {
		t.Fatalf("跨作用域绑定应返回 *TagValidationError，得到: %v", err)
	}

	rows, err := svc.q.ListAllAssetTags(ctx)
	if err != nil || len(rows) != 1 || rows[0].Name != "保留" {
		t.Fatalf("失败路径破坏了既有标签绑定: rows=%+v err=%v", rows, err)
	}
}

func TestHierarchicalTags_TreeRulesAncestorsUnbindAndDeletePolicies(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	svc, libID := newTagsTestService(t, func() time.Time { return now })
	stamp := store.FormatTimestamp(now)

	// 准备图片、动图、视频资产各一。
	for _, a := range []struct{ id, rel, mt string }{
		{"asset-img", "img.jpg", scanner.MediaTypeImage},
		{"asset-gif", "anim.gif", scanner.MediaTypeAnimatedImage},
		{"asset-vid", "vid.mp4", scanner.MediaTypeVideo},
	} {
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: a.id, LibraryID: libID, RelPath: a.rel, FileName: a.rel,
			MediaType: a.mt, SizeBytes: 100, Mtime: stamp, CreatedAt: stamp, UpdatedAt: stamp,
		}); err != nil {
			t.Fatalf("UpsertAsset(%s) 失败: %v", a.id, err)
		}
	}

	// 1. 建 3 级图集标签树：高跟鞋 → 长靴 → 过膝靴；尝试第 4 级被拒绝。
	root, err := svc.CreateTag(ctx, CreateTagInput{Name: "高跟鞋", Scope: TagScopeImage})
	if err != nil {
		t.Fatalf("创建根标签失败: %v", err)
	}
	child, err := svc.CreateTag(ctx, CreateTagInput{Name: "长靴", Scope: TagScopeImage, ParentID: &root.ID})
	if err != nil {
		t.Fatalf("创建二级标签失败: %v", err)
	}
	grand, err := svc.CreateTag(ctx, CreateTagInput{Name: "过膝靴", Scope: TagScopeImage, ParentID: &child.ID})
	if err != nil {
		t.Fatalf("创建三级标签失败: %v", err)
	}
	if _, err := svc.CreateTag(ctx, CreateTagInput{Name: "漆皮过膝靴", Scope: TagScopeImage, ParentID: &grand.ID}); err == nil {
		t.Fatal("第 4 级子标签应被拒绝")
	}

	// 同名跨作用域允许共存，但不能跨作用域设父。
	vidRoot, err := svc.CreateTag(ctx, CreateTagInput{Name: "高跟鞋", Scope: TagScopeVideo})
	if err != nil {
		t.Fatalf("跨池同名标签创建失败: %v", err)
	}
	if _, err := svc.CreateTag(ctx, CreateTagInput{Name: "跨池子", Scope: TagScopeVideo, ParentID: &root.ID}); err == nil {
		t.Fatal("跨作用域设父应被拒绝")
	}

	// 2. 写时补祖先：给动图资产只传「过膝靴」→ 自动补齐「长靴」+「高跟鞋」。
	if err := svc.ReplaceAssetTags(ctx, "asset-gif", []string{grand.ID}); err != nil {
		t.Fatalf("动图绑定三级标签失败: %v", err)
	}
	gifTags, err := svc.q.ListAssetTagRefs(ctx, "asset-gif")
	if err != nil {
		t.Fatalf("ListAssetTagRefs 失败: %v", err)
	}
	var gotNames []string
	for _, r := range gifTags {
		gotNames = append(gotNames, r.Name)
	}
	slices.Sort(gotNames)
	if !slices.Equal(gotNames, []string{"过膝靴", "长靴", "高跟鞋"}) {
		t.Fatalf("写时补祖先结果异常: got=%v", gotNames)
	}

	// 3. 删父联删子孙：解绑「长靴」应同时解绑「长靴」与「过膝靴」，保留「高跟鞋」。
	removed, err := svc.UnbindAssetTag(ctx, "asset-gif", "长靴")
	if err != nil || !removed {
		t.Fatalf("解绑父标签失败: removed=%v err=%v", removed, err)
	}
	gifTags, _ = svc.q.ListAssetTagRefs(ctx, "asset-gif")
	if len(gifTags) != 1 || gifTags[0].Name != "高跟鞋" {
		t.Fatalf("删父联删子孙后应仅剩高跟鞋，got=%+v", gifTags)
	}

	// 4. UpdateTag 成环校验、深度超限校验与升级顶级。
	if _, err := svc.UpdateTag(ctx, UpdateTagInput{TagID: root.ID, HasParentChange: true, NewParentID: &grand.ID}); err == nil {
		t.Fatal("将根节点挂到孙节点应报成环错误")
	}
	otherRoot, err := svc.CreateTag(ctx, CreateTagInput{Name: "鞋履", Scope: TagScopeImage})
	if err != nil {
		t.Fatalf("创建另一根标签失败: %v", err)
	}
	// root 子树高 2（根→子→孙），挂到 otherRoot(深度 1) 后总深 4 → 拒绝。
	if _, err := svc.UpdateTag(ctx, UpdateTagInput{TagID: root.ID, HasParentChange: true, NewParentID: &otherRoot.ID}); err == nil {
		t.Fatal("子树整体挂接后深度 4 应被拒绝")
	}
	// 把 grand 升级为顶级（NewParentID=nil）成功，且深度变为 1。
	updRes, err := svc.UpdateTag(ctx, UpdateTagInput{TagID: grand.ID, HasParentChange: true, NewParentID: nil})
	if err != nil || updRes.Tag.ParentID.Valid {
		t.Fatalf("升级顶级失败: res=%+v err=%v", updRes, err)
	}
	// 挂回 child 下以便测试删除策略。
	if _, err := svc.UpdateTag(ctx, UpdateTagInput{TagID: grand.ID, HasParentChange: true, NewParentID: &child.ID}); err != nil {
		t.Fatalf("挂回 child 失败: %v", err)
	}

	// 5. 删除有子标签的父标签：无 childPolicy → 409 TagHasChildrenError。
	if err := svc.ReplaceAssetTags(ctx, "asset-img", []string{grand.ID}); err != nil {
		t.Fatalf("给 asset-img 绑定过膝靴失败: %v", err)
	}
	err = svc.DeleteTag(ctx, root.ID, "")
	var hasChildren *TagHasChildrenError
	if !errors.As(err, &hasChildren) {
		t.Fatalf("删父未传策略应返回 *TagHasChildrenError，got=%v", err)
	}
	if hasChildren.ChildCount != 2 || hasChildren.DirectChildCount != 1 || hasChildren.AffectedAssetCount != 2 {
		t.Fatalf("TagHasChildrenError 计数异常: %+v", hasChildren)
	}

	// promote 策略：删 child（「长靴」），grand（「过膝靴」）应升级挂到 root（「高跟鞋」）。
	if err := svc.DeleteTag(ctx, child.ID, TagDeletePolicyPromote); err != nil {
		t.Fatalf("promote 删除失败: %v", err)
	}
	gotGrand, err := svc.q.GetTag(ctx, grand.ID)
	if err != nil || !gotGrand.ParentID.Valid || gotGrand.ParentID.String != root.ID {
		t.Fatalf("promote 后过膝靴应改挂高跟鞋: got=%+v err=%v", gotGrand, err)
	}

	// cascade 策略：删 root（「高跟鞋」），连同 grand（「过膝靴」）一并删除且清理资产绑定。
	if err := svc.DeleteTag(ctx, root.ID, TagDeletePolicyCascade); err != nil {
		t.Fatalf("cascade 删除失败: %v", err)
	}
	if _, err := svc.q.GetTag(ctx, grand.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("cascade 删除后子孙应已不存在: err=%v", err)
	}
	if _, err := svc.q.GetTag(ctx, vidRoot.ID); err != nil {
		t.Fatalf("删除图集标签不应影响视频池同名标签: err=%v", err)
	}
}
