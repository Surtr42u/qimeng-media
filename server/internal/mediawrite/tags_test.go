package mediawrite

import (
	"context"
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

func TestReplaceAssetTags_SuccessDedupeAndClear(t *testing.T) {
	ctx := context.Background()
	current := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	svc, libID := newTagsTestService(t, func() time.Time { return current })
	seedStamp := store.FormatTimestamp(current.Add(-time.Hour))

	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-t1", LibraryID: libID, RelPath: "1.jpg", FileName: "1.jpg",
		MediaType: "image", SizeBytes: 100, Mtime: seedStamp, CreatedAt: seedStamp, UpdatedAt: seedStamp,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	for _, spec := range []struct{ id, name string }{
		{"tag-a", "风景"},
		{"tag-b", "人像"},
		{"tag-c", "夜景"},
	} {
		if _, err := svc.q.CreateTag(ctx, db.CreateTagParams{
			ID: spec.id, Name: spec.name, CreatedAt: seedStamp,
		}); err != nil {
			t.Fatalf("CreateTag(%s) 失败: %v", spec.id, err)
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
		MediaType: "image", SizeBytes: 100, Mtime: stamp, CreatedAt: stamp, UpdatedAt: stamp,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	if _, err := svc.q.CreateTag(ctx, db.CreateTagParams{ID: "tag-keep", Name: "保留", CreatedAt: stamp}); err != nil {
		t.Fatalf("CreateTag 失败: %v", err)
	}
	if err := svc.ReplaceAssetTags(ctx, "asset-t2", []string{"tag-keep"}); err != nil {
		t.Fatalf("预置标签失败: %v", err)
	}

	err := svc.ReplaceAssetTags(ctx, "asset-t2", []string{"tag-keep", "tag-missing"})
	var notFound *TagNotFoundError
	if !errors.As(err, &notFound) || notFound.TagID != "tag-missing" {
		t.Fatalf("期望 *TagNotFoundError{TagID: tag-missing}，得到: %v", err)
	}
	rows, err := svc.q.ListAllAssetTags(ctx)
	if err != nil || len(rows) != 1 || rows[0].Name != "保留" {
		t.Fatalf("失败路径破坏了既有标签绑定: rows=%+v err=%v", rows, err)
	}
}
