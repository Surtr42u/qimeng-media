package recommendfeed

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"qimeng-media/server/internal/recommend"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func TestLoadItemsPopulatesV2FieldsAndIsolatesCos(t *testing.T) {
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatal(err)
	}
	q := db.New(conn)
	ctx := context.Background()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	ts := store.FormatTimestamp(now)

	lib, err := q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: "lib-1", Name: "测试库", RootPath: filepath.Join(dir, "media"), Kind: "normal", CreatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []db.UpsertAssetParams{
		{
			AssetID: "reg-1", LibraryID: lib.ID, RelPath: "reg-1.jpg", FileName: "reg-1.jpg",
			MediaType: "image", SizeBytes: 100, Mtime: ts,
			Source:    sql.NullString{String: "原神", Valid: true},
			CreatedAt: ts, UpdatedAt: ts,
		},
		{
			AssetID: "cos-1", LibraryID: lib.ID, RelPath: "cos-1.jpg", FileName: "cos-1.jpg",
			MediaType: "image", SizeBytes: 100, Mtime: ts,
			CosWork:   sql.NullString{String: "限定套图", Valid: true},
			CreatedAt: ts, UpdatedAt: ts,
		},
	} {
		if _, err := q.UpsertAsset(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO favorites(asset_id, created_at) VALUES('reg-1', ?);
		INSERT INTO tags(id, scope, name, parent_id, hidden, created_at) VALUES
			('t-root', 'image', '丝袜', NULL, 0, ?),
			('t-child', 'image', '黑丝', 't-root', 0, ?);
		INSERT INTO asset_tags(asset_id, tag_id, created_at) VALUES
			('reg-1', 't-root', ?), ('reg-1', 't-child', ?);
		INSERT INTO asset_characters(asset_id, source_name, character_name) VALUES('reg-1', '原神', '甘雨');
		INSERT INTO authors(id, display_name, type, followed, created_at) VALUES
			('au_r1', '画师甲', 'regular', 1, ?),
			('cos_c1', 'COS乙', 'cos', 0, ?);
		INSERT INTO asset_authors(asset_id, author_id) VALUES('reg-1', 'au_r1'), ('cos-1', 'cos_c1');
		INSERT INTO view_events(asset_id, kind, session_id, started_at, seconds, day) VALUES
			('reg-1', 'open', 's1', ?, NULL, '2026-12-19'),
			('reg-1', 'dwell', 's1', ?, 40, '2026-12-19'),
			('cos-1', 'open', 's2', ?, NULL, '2026-12-19');
	`, ts, ts, ts, ts, ts, ts, ts, ts, ts, ts); err != nil {
		t.Fatal(err)
	}

	regItems, err := loadItems(ctx, q, Key{Day: "2026-12-20", CosOnly: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(regItems) != 1 || regItems[0].AssetID != "reg-1" {
		t.Fatalf("常规流候选应仅含 reg-1，得到 %+v", regItems)
	}
	it := regItems[0]
	if !it.IsFavorite || it.Source != "原神" || it.CosWork != "" {
		t.Fatalf("常规流基础字段不符: %+v", it)
	}
	if len(it.TagDetails) != 2 || !slices.Equal(it.Characters, []string{"甘雨"}) {
		t.Fatalf("常规流标签或角色字段缺失: tags=%+v chars=%+v", it.TagDetails, it.Characters)
	}
	if len(it.Authors) != 1 || it.Authors[0].AuthorID != "au_r1" || !it.Authors[0].Followed {
		t.Fatalf("常规流作者字段不符: %+v", it.Authors)
	}
	if len(it.DatedEvents) != 1 || it.DatedEvents[0].Day != "2026-12-19" || it.DatedEvents[0].BrowseSeconds != 40 {
		t.Fatalf("常规流带日事件不符: %+v", it.DatedEvents)
	}

	cosItems, err := loadItems(ctx, q, Key{Day: "2026-12-20", CosOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(cosItems) != 1 || cosItems[0].AssetID != "cos-1" || cosItems[0].CosWork != "限定套图" {
		t.Fatalf("COS 流候选或 CosWork 不符: %+v", cosItems)
	}
	if len(cosItems[0].Authors) != 1 || cosItems[0].Authors[0].AuthorType != "cos" {
		t.Fatalf("COS 流作者不符: %+v", cosItems[0].Authors)
	}

	// 验证同 Cache 下 CosOnly=false 与 CosOnly=true 缓存键完全隔离，LoadPage 零交叉。
	cache := NewCache()
	t.Cleanup(cache.Close)
	smart := recommend.WeightsForMode(recommend.ModeSmart)
	regPage, _, err := cache.LoadPage(ctx, q, Key{Day: "2026-12-20", Seed: 1, CosOnly: false, Prefs: "smart"}, &smart, now, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	cosPage, _, err := cache.LoadPage(ctx, q, Key{Day: "2026-12-20", Seed: 1, CosOnly: true, Prefs: "smart"}, &smart, now, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(regPage) != 1 || regPage[0].AssetID != "reg-1" {
		t.Fatalf("常规分页泄露 COS 资产: %+v", regPage)
	}
	if len(cosPage) != 1 || cosPage[0].AssetID != "cos-1" {
		t.Fatalf("COS 分页泄露常规资产: %+v", cosPage)
	}
}

func TestParseTimeFastPathMatchesStdlib(t *testing.T) {
	cases := []string{
		"2026-12-26T09:45:44.123Z",
		"2026-01-01T00:00:00.000Z",
		"2024-02-29T23:59:59.999Z",
		"2026-12-26T09:45:44.123+08:00",
		"2026-02-30T10:00:00.000Z",
		"2026-13-01T10:00:00.000Z",
		"invalid",
		"",
	}
	for _, raw := range cases {
		got := parseTime(raw)
		want, err := time.Parse(store.TimestampLayout, raw)
		if err != nil {
			want = time.Time{}
		}
		if !got.Equal(want) {
			t.Errorf("parseTime(%q) = %v, want %v", raw, got, want)
		}
	}
}
