package mediawrite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
	"qimeng-media/server/internal/thumbnail"
)

func seedPerceptualHashForAsset(t *testing.T, svc *Service, assetID string, dhash, phash uint64) {
	t.Helper()
	ctx := context.Background()
	row, err := svc.q.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("GetAsset(%s) 失败: %v", assetID, err)
	}
	var rel string
	if svc.thumbs != nil {
		rel = svc.thumbs.StoredRelPath(row.AssetID, row.SizeBytes, row.Mtime)
	}
	affected, err := store.UpsertAssetPerceptualHashIfMatch(ctx, svc.conn, store.PerceptualHashUpsertParams{
		AssetID:      row.AssetID,
		LibraryID:    row.LibraryID,
		SizeBytes:    row.SizeBytes,
		Mtime:        row.Mtime,
		UpdatedAt:    row.UpdatedAt,
		ThumbRelPath: rel,
		DHash64:      perceptualhash.Uint64ToInt64(dhash),
		PHash64:      perceptualhash.Uint64ToInt64(phash),
		AlgoVersion:  perceptualhash.AlgoVersion,
		ComputedAt:   store.FormatTimestamp(time.Now()),
	})
	if err != nil || affected != 1 {
		t.Fatalf("预置感知哈希失败: affected=%d err=%v", affected, err)
	}
}

func TestListSimilarDuplicateGroupsFiltersCrossKindAndSubtitles(t *testing.T) {
	svc, normalLib, normalRoot, smallPNG := uploadFixture(t)
	svc.thumbs = thumbnail.NewGenerator(svc.cfg.DataDir, nil, thumbnail.Options{})
	t.Cleanup(svc.thumbs.Close)
	ctx := context.Background()
	cosLib, _ := createExtraLibrary(t, svc, "coslib", "cos")
	largePNG := makeLargePNG(t)

	// 1) 同 SHA-256 精确重复对（默认 includeExact=false 应跳过）。
	ex1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "exact1.png", ContentLength: int64(len(smallPNG)), Body: bytes.NewReader(smallPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	ex2, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "exact2.png", ContentLength: int64(len(smallPNG)), Body: bytes.NewReader(smallPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	seedPerceptualHashForAsset(t, svc, ex1.AssetID, 0x0101010101010101, 0x0202020202020202)
	seedPerceptualHashForAsset(t, svc, ex2.AssetID, 0x0101010101010101, 0x0202020202020202)

	// 2) 视觉相似但不同 SHA-256（跨 normal 与 cos），largePNG 体积更大应成为 recommendedKeepAssetId。
	simKeep, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "sim_hi.png", ContentLength: int64(len(largePNG)), Body: bytes.NewReader(largePNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	simCos, err := svc.Direct(ctx, DirectUpload{
		LibraryID: cosLib, Directory: "CoserA/Set1", Filename: "sim_lo.png", ContentLength: int64(len(smallPNG)), Body: bytes.NewReader(smallPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	// 设置不同宽高验证分辨率优先。
	_, _ = svc.conn.ExecContext(ctx, `UPDATE assets SET width = 1920, height = 1080 WHERE asset_id = ?`, simKeep.AssetID)
	_, _ = svc.conn.ExecContext(ctx, `UPDATE assets SET width = 960, height = 540 WHERE asset_id = ?`, simCos.AssetID)
	seedPerceptualHashForAsset(t, svc, simKeep.AssetID, 0xaaaa000000000000, 0xbbbb000000000000)
	seedPerceptualHashForAsset(t, svc, simCos.AssetID, 0xaaaa000000000003, 0xbbbb000000000007) // d=2, p=3

	// 3) 视频视觉相似对，校验 D-19 外挂字幕摘要（<父>/5  字幕/<库名>/...）。
	now := store.FormatTimestamp(time.Now())
	vid1ID := uuid.NewString()
	vid2ID := uuid.NewString()
	_, err = svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: vid1ID, LibraryID: normalLib, RelPath: "clips/v1.mp4", FileName: "v1.mp4",
		MediaType: "video", SizeBytes: 8000, Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: vid2ID, LibraryID: normalLib, RelPath: "clips/v2.mp4", FileName: "v2.mp4",
		MediaType: "video", SizeBytes: 4000, Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	seedPerceptualHashForAsset(t, svc, vid1ID, 0x5555000000000000, 0x6666000000000000)
	seedPerceptualHashForAsset(t, svc, vid2ID, 0x5555000000000001, 0x6666000000000001) // d=1, p=1

	subDir, err := subtitle.Dir(normalRoot, filepath.Join(normalRoot, "clips", "v1.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "v1.zh.srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 默认查询（includeExact=false）：返回 2 组（视频组 d=1,p=1 在前，跨 kind 图片组 d=2,p=3 在后）。
	res, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 30, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil {
		t.Fatalf("ListSimilarDuplicateGroups 失败: %v", err)
	}
	if res.TotalGroups != 2 || len(res.Groups) != 2 || res.Truncated || res.ScannedAssets != 6 {
		t.Fatalf("默认相似聚类结果异常: %+v", res)
	}
	if res.Groups[0].RecommendedKeepAssetID != vid1ID || res.Groups[0].Items[0].SubtitleCount != 1 {
		t.Fatalf("视频相似组推荐或字幕摘要异常: %+v", res.Groups[0])
	}
	if !res.Groups[1].CrossKind || res.Groups[1].RecommendedKeepAssetID != simKeep.AssetID {
		t.Fatalf("跨 kind 图片相似组标记或推荐异常: %+v", res.Groups[1])
	}
	if res.Groups[1].Items[0].Width == nil || *res.Groups[1].Items[0].Width != 1920 {
		t.Fatalf("图片分辨率未回填: %+v", res.Groups[1].Items[0])
	}

	// includeExact=true 时应包含精确同指纹组，总数=3。
	resAll, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 30, MaxDhashDistance: 8, MaxPhashDistance: 10, IncludeExact: true,
	})
	if err != nil || resAll.TotalGroups != 3 {
		t.Fatalf("includeExact=true 期望 3 组，got %+v err=%v", resAll, err)
	}

	// mediaType=video 仅返回视频组。
	resVid, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 30, MediaType: "video", MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil || resVid.TotalGroups != 1 || resVid.Groups[0].RecommendedKeepAssetID != vid1ID {
		t.Fatalf("mediaType=video 筛选异常: %+v err=%v", resVid, err)
	}

	// 严禁放宽同指纹合并红线（ADR-0059）：视觉相似但不同 SHA-256 仍必须返回 ContentHashMismatch。
	_, err = svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
		KeepAssetID:   simKeep.AssetID,
		MergeAssetIDs: []string{ex1.AssetID},
	})
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != ContentHashMismatch {
		t.Fatalf("视觉相似但不同 SHA-256 仍须被 MergeDuplicates 拒绝为 ContentHashMismatch, got %v", err)
	}

	// 过期 thumb_rel_path（缩略图表示版本漂移）须被 filterFreshSimilarCandidates 自动剔除。
	if _, err := svc.conn.ExecContext(ctx,
		`UPDATE asset_perceptual_hashes SET thumb_rel_path = 'stale/old-thumb.webp' WHERE asset_id = ?`,
		simCos.AssetID,
	); err != nil {
		t.Fatalf("模拟过期 thumb_rel_path 失败: %v", err)
	}
	resStale, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 30, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil {
		t.Fatalf("过期 thumb_rel_path 后 ListSimilarDuplicateGroups 失败: %v", err)
	}
	if resStale.TotalGroups != 1 || len(resStale.Groups) != 1 || resStale.ScannedAssets != 5 || resStale.Groups[0].RecommendedKeepAssetID != vid1ID {
		t.Fatalf("过期 thumb_rel_path 未被过滤: %+v", resStale)
	}
}

func TestListSimilarDuplicateGroupsSQLTruncatedAfterStaleFilter(t *testing.T) {
	svc, normalLib, _, _ := uploadFixture(t)
	svc.thumbs = thumbnail.NewGenerator(svc.cfg.DataDir, nil, thumbnail.Options{})
	t.Cleanup(svc.thumbs.Close)
	ctx := context.Background()

	prevCap := similarMaxCandidates
	similarMaxCandidates = 4
	t.Cleanup(func() { similarMaxCandidates = prevCap })

	now := store.FormatTimestamp(time.Now())
	seeds := []struct {
		id    string
		name  string
		size  int64
		dhash uint64
		phash uint64
		stale bool
	}{
		{"00000000-0000-0000-0000-000000000001", "c1.jpg", 5000, 0x1111000000000000, 0x2222000000000000, false},
		{"00000000-0000-0000-0000-000000000002", "c2.jpg", 4000, 0x1111000000000001, 0x2222000000000001, false},
		{"00000000-0000-0000-0000-000000000003", "c3.jpg", 3000, 0x3333000000000000, 0x4444000000000000, true},
		{"00000000-0000-0000-0000-000000000004", "c4.jpg", 2000, 0x5555000000000000, 0x6666000000000000, false},
		// 第 5 条超出上限 4，应在陈旧过滤前被截断，不得与 c4 成组且须上报 Truncated=true。
		{"00000000-0000-0000-0000-000000000005", "c5.jpg", 1000, 0x5555000000000001, 0x6666000000000001, false},
	}
	for _, s := range seeds {
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: s.id, LibraryID: normalLib, RelPath: s.name, FileName: s.name,
			MediaType: "image", SizeBytes: s.size, Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		seedPerceptualHashForAsset(t, svc, s.id, s.dhash, s.phash)
		if s.stale {
			if _, err := svc.conn.ExecContext(ctx,
				`UPDATE asset_perceptual_hashes SET thumb_rel_path = 'stale/old-thumb.webp' WHERE asset_id = ?`, s.id,
			); err != nil {
				t.Fatal(err)
			}
		}
	}

	res, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 30, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil {
		t.Fatalf("ListSimilarDuplicateGroups 失败: %v", err)
	}
	if !res.Truncated {
		t.Fatalf("SQL 超上限后经陈旧过滤即使候选 ≤ maxCandidates 仍须返回 Truncated=true: %+v", res)
	}
	if res.ScannedAssets != 3 || res.TotalGroups != 1 || len(res.Groups) != 1 || res.Groups[0].RecommendedKeepAssetID != seeds[0].id {
		t.Fatalf("截断与过滤结果不符预期: %+v", res)
	}
}

func TestListSimilarDuplicateGroupsKeepSwitchRespectsStarBounds(t *testing.T) {
	const (
		anchorID = "00000000-0000-0000-0000-000000000001"
		favID    = "00000000-0000-0000-0000-000000000002"
		peerID   = "00000000-0000-0000-0000-000000000003"
	)

	seedThreeEqualSpec := func(t *testing.T, favDHash, peerDHash uint64) (*Service, context.Context) {
		t.Helper()
		svc, normalLib, _, _ := uploadFixture(t)
		svc.thumbs = thumbnail.NewGenerator(svc.cfg.DataDir, nil, thumbnail.Options{})
		t.Cleanup(svc.thumbs.Close)
		ctx := context.Background()
		now := store.FormatTimestamp(time.Now())
		items := []struct {
			id    string
			name  string
			dhash uint64
		}{
			{anchorID, "a1.jpg", 0x0000000000000000},
			{favID, "a2.jpg", favDHash},
			{peerID, "a3.jpg", peerDHash},
		}
		for _, it := range items {
			if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
				AssetID: it.id, LibraryID: normalLib, RelPath: it.name, FileName: it.name,
				MediaType: "image", SizeBytes: 5000, Mtime: now, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := svc.conn.ExecContext(ctx, `UPDATE assets SET width = 1000, height = 1000 WHERE asset_id = ?`, it.id); err != nil {
				t.Fatal(err)
			}
			seedPerceptualHashForAsset(t, svc, it.id, it.dhash, 0x0000000000000000)
		}
		if _, err := svc.conn.ExecContext(ctx, `INSERT INTO favorites (asset_id, created_at) VALUES (?, ?)`, favID, now); err != nil {
			t.Fatal(err)
		}
		return svc, ctx
	}

	t.Run("超阈值时回退一阶段原锚点守住星型距离上限", func(t *testing.T) {
		// anchor(0x00) 到 fav(0x0f) 与 peer(0xf0) 均 d=4，但 d(fav, peer)=8 > 4。
		svc, ctx := seedThreeEqualSpec(t, 0x000000000000000f, 0x00000000000000f0)
		res, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
			Limit: 30, MaxDhashDistance: 4, MaxPhashDistance: 4,
		})
		if err != nil {
			t.Fatalf("ListSimilarDuplicateGroups 失败: %v", err)
		}
		if res.TotalGroups != 1 || len(res.Groups) != 1 {
			t.Fatalf("期望 1 组，实际 %+v", res)
		}
		g := res.Groups[0]
		if g.RecommendedKeepAssetID != anchorID || len(g.Items) != 3 || g.MaxDhashDistance != 4 {
			t.Fatalf("切换至收藏项将超出阈值，应回退原锚点 %s 且最大距离 ≤ 4: %+v", anchorID, g)
		}
		for i := range g.Items {
			if g.Items[i].DHashDistance > 4 || g.Items[i].PHashDistance > 4 {
				t.Fatalf("成员距离越界: %+v", g.Items[i])
			}
		}
	})

	t.Run("未超阈值时允许切换至二阶段收藏项", func(t *testing.T) {
		// anchor(0x00) 到 fav(0x03) 与 peer(0x0c) 均 d=2，且 d(fav, peer)=4 ≤ 4。
		svc, ctx := seedThreeEqualSpec(t, 0x0000000000000003, 0x000000000000000c)
		res, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
			Limit: 30, MaxDhashDistance: 4, MaxPhashDistance: 4,
		})
		if err != nil {
			t.Fatalf("ListSimilarDuplicateGroups 失败: %v", err)
		}
		if res.TotalGroups != 1 || len(res.Groups) != 1 {
			t.Fatalf("期望 1 组，实际 %+v", res)
		}
		g := res.Groups[0]
		if g.RecommendedKeepAssetID != favID || len(g.Items) != 3 || g.Items[0].AssetID != favID {
			t.Fatalf("未超阈值时应切换推荐锚点至收藏项 %s: %+v", favID, g)
		}
		if g.MinDhashDistance != 2 || g.MaxDhashDistance != 4 {
			t.Fatalf("切换后组内距离统计异常: %+v", g)
		}
	})
}

func TestAssembleSimilarGroupVanishedAnchorFiltering(t *testing.T) {
	const (
		anchorID = "00000000-0000-0000-0000-000000000001"
		favID    = "00000000-0000-0000-0000-000000000002"
		peerID   = "00000000-0000-0000-0000-000000000003"
		closeID  = "00000000-0000-0000-0000-000000000004"
	)
	metaByID := map[string]similarCandidateMeta{
		anchorID: {libraryID: "lib1", libraryKind: "normal", dhash64: 0x00},
		favID:    {libraryID: "lib1", libraryKind: "normal", dhash64: 0x0f},
		peerID:   {libraryID: "lib1", libraryKind: "normal", dhash64: 0xf0},
		closeID:  {libraryID: "lib1", libraryKind: "normal", dhash64: 0x0e},
	}
	makeRow := func(id string, fav bool) store.DuplicateItemRow {
		return store.DuplicateItemRow{
			AssetID: id, LibraryID: "lib1", LibraryName: "normal", LibraryKind: "normal",
			RelPath: id + ".jpg", FileName: id + ".jpg", MediaType: "image", SizeBytes: 5000, Favorited: fav,
		}
	}

	// 剩余两项 d(fav, peer)=8 > 4，裁剪后不足 2 项须丢弃该组。
	grpDrop := perceptualhash.SimilarGroup{
		RecommendedKeepAssetID: anchorID,
		Members:                []perceptualhash.GroupMember{{AssetID: anchorID}, {AssetID: favID}, {AssetID: peerID}},
	}
	if _, ok := assembleSimilarGroup(grpDrop, metaByID, map[string]store.DuplicateItemRow{
		favID:  makeRow(favID, true),
		peerID: makeRow(peerID, false),
	}, 4, 4, nil); ok {
		t.Fatalf("原锚点消失且剩余成员超阈值后不足 2 项，应返回 ok=false")
	}

	// 剩余三项中 close(d=1) 保留、peer(d=8) 被裁剪。
	grpTrim := perceptualhash.SimilarGroup{
		RecommendedKeepAssetID: anchorID,
		Members:                []perceptualhash.GroupMember{{AssetID: anchorID}, {AssetID: favID}, {AssetID: peerID}, {AssetID: closeID}},
	}
	got, ok := assembleSimilarGroup(grpTrim, metaByID, map[string]store.DuplicateItemRow{
		favID:   makeRow(favID, true),
		peerID:  makeRow(peerID, false),
		closeID: makeRow(closeID, false),
	}, 4, 4, nil)
	if !ok || got.RecommendedKeepAssetID != favID || len(got.Items) != 2 || got.MaxDhashDistance != 1 {
		t.Fatalf("原锚点消失后应保留合规子集 {fav, close}: ok=%v got=%+v", ok, got)
	}
}
