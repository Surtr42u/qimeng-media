package mediawrite

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func newSourceCharactersTestService(t *testing.T) (*Service, string, string) {
	t.Helper()
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	now := store.FormatTimestamp(time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC))
	normalLib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: "lib-normal", Name: "常规库", RootPath: filepath.Join(dir, "normal"),
		Kind: scanner.LibraryKindNormal, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("建常规库失败: %v", err)
	}
	cosLib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: "lib-cos", Name: "COS库", RootPath: filepath.Join(dir, "cos"),
		Kind: scanner.LibraryKindCos, CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("建 COS 库失败: %v", err)
	}
	cfg := &config.Config{DataDir: dir}
	bus := events.NewBus(nil, 0)
	t.Cleanup(bus.Close)
	svc := New(Options{
		Conn:    conn,
		Queries: q,
		Bus:     bus,
		Config:  cfg,
		Now:     func() time.Time { return time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) },
	})
	return svc, normalLib.ID, cosLib.ID
}

func TestUpdateSourceCharactersExplicitAndReset(t *testing.T) {
	ctx := context.Background()
	svc, normalLibID, cosLibID := newSourceCharactersTestService(t)
	now := store.FormatTimestamp(time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC))

	// 插入常规资产与 COS 资产。
	a, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-sc-1", LibraryID: normalLibID, RelPath: "守望先锋_天使 1.jpg",
		FileName: "守望先锋_天使 1.jpg", MediaType: "image", SizeBytes: 100,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插入常规资产失败: %v", err)
	}
	cosAsset, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "asset-sc-cos", LibraryID: cosLibID, RelPath: "作者/作品/1.jpg",
		FileName: "1.jpg", MediaType: "image", SizeBytes: 100,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插入 COS 资产失败: %v", err)
	}

	// 1) 显式标注：别名自动归一（ow -> 守望先锋，Dmon -> D.Mon）+ 跨出处同名角色共存。
	err = svc.UpdateSourceCharacters(ctx, a.AssetID, UpdateSourceCharactersRequest{
		Source:     "ow",
		Characters: []string{"Dmon"},
		CharacterEntries: []CharacterInput{
			{SourceName: "胜利女神", CharacterName: "红莲"},
			{SourceName: "崩坏", CharacterName: "红莲"},
		},
	})
	if err != nil {
		t.Fatalf("显式标注失败: %v", err)
	}
	got, err := svc.q.GetAsset(ctx, a.AssetID)
	if err != nil {
		t.Fatalf("GetAsset 失败: %v", err)
	}
	if got.SourceOrigin != store.SourceOriginExplicit || !got.Source.Valid || got.Source.String != "守望先锋" {
		t.Fatalf("显式标注后 source/origin = (%v, %q), want (守望先锋, explicit)", got.Source, got.SourceOrigin)
	}
	chars, err := svc.q.ListAssetCharacters(ctx, a.AssetID)
	if err != nil {
		t.Fatalf("ListAssetCharacters 失败: %v", err)
	}
	if len(chars) != 3 {
		t.Fatalf("期望 3 条角色（D.Mon + 跨出处双红莲），得到 %+v", chars)
	}
	for _, c := range chars {
		if c.Origin != store.OriginClient {
			t.Errorf("显式角色 origin = %q, want %q", c.Origin, store.OriginClient)
		}
	}

	// 2) 重置回 inferred：解除显式锁定并按文件名「守望先锋_天使 1.jpg」重新推断。
	if err := svc.UpdateSourceCharacters(ctx, a.AssetID, UpdateSourceCharactersRequest{ResetToInferred: true}); err != nil {
		t.Fatalf("重置 inferred 失败: %v", err)
	}
	got, err = svc.q.GetAsset(ctx, a.AssetID)
	if err != nil {
		t.Fatalf("重置后 GetAsset 失败: %v", err)
	}
	if got.SourceOrigin != store.SourceOriginInferred || !got.Source.Valid || got.Source.String != "守望先锋" {
		t.Fatalf("重置后 source/origin = (%v, %q), want (守望先锋, inferred)", got.Source, got.SourceOrigin)
	}
	chars, err = svc.q.ListAssetCharacters(ctx, a.AssetID)
	if err != nil {
		t.Fatalf("重置后 ListAssetCharacters 失败: %v", err)
	}
	if len(chars) != 1 || chars[0].SourceName != "守望先锋" || chars[0].CharacterName != "天使" || chars[0].Origin != store.OriginScanner {
		t.Fatalf("重置后角色 = %+v, want [{守望先锋 天使 scanner}]", chars)
	}

	// 3) 边界拒绝：COS 库资产 400、不存在资产 404、超长/乱码 400。
	assertFailureKind(t, svc.UpdateSourceCharacters(ctx, cosAsset.AssetID, UpdateSourceCharactersRequest{Source: "守望先锋"}), UnsupportedLibraryKind)
	assertFailureKind(t, svc.UpdateSourceCharacters(ctx, "no-such-asset", UpdateSourceCharactersRequest{Source: "守望先锋"}), AssetMissing)
	assertFailureKind(t, svc.UpdateSourceCharacters(ctx, a.AssetID, UpdateSourceCharactersRequest{Source: strings.Repeat("a", MaxSourceNameRunes+1)}), InvalidSourceCharacterInput)
	assertFailureKind(t, svc.UpdateSourceCharacters(ctx, a.AssetID, UpdateSourceCharactersRequest{Source: "bad\uFFFDname"}), InvalidSourceCharacterInput)
}

func assertFailureKind(t *testing.T, err error, want FailureKind) {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) || f.Kind != want {
		t.Fatalf("err = %v, want FailureKind(%d)", err, want)
	}
}
