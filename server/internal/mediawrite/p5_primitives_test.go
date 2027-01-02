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

	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func writeMinimalMP4(t *testing.T, absPath string) []byte {
	t.Helper()
	// 合法 ISOBMFF MP4 极简完整容器（ftyp + moov），同时满足 SniffMagic、ValidateUpload 与 ValidateMediaCompleteness。
	data := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
		0x00, 0x00, 0x00, 0x08, 'm', 'o', 'o', 'v',
	}
	if err := os.WriteFile(absPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLibraryAllowedMediaTypesPolicyAndSuggestions(t *testing.T) {
	svc, imgLibID, _, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()

	// 配置默认库只允许静图/动图，新建视频库允许 video。
	if _, err := svc.q.UpdateLibraryAllowedMediaTypes(ctx, db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["image","animated_image"]`,
		ID:                imgLibID,
	}); err != nil {
		t.Fatal(err)
	}
	vidRoot := t.TempDir()
	vidLibID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: vidLibID, Name: "视频库", RootPath: vidRoot, Kind: "normal",
		CreatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpdateLibraryAllowedMediaTypes(ctx, db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["video"]`,
		ID:                vidLibID,
	}); err != nil {
		t.Fatal(err)
	}

	mp4Src := filepath.Join(sources, "clip.mp4")
	mp4Bytes := writeMinimalMP4(t, mp4Src)

	// 1) 直传 MP4 到纯图片库必须被魔数白名单拒绝并返回视频库建议。
	_, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: imgLibID, Filename: "clip.mp4",
		ContentLength: int64(len(mp4Bytes)), Body: bytes.NewReader(mp4Bytes),
	})
	var disallowed *LibraryMediaTypeDisallowedError
	if !errors.As(err, &disallowed) {
		t.Fatalf("直传 MP4 到图片库 err = %v, want LibraryMediaTypeDisallowedError", err)
	}
	if disallowed.DetectedMediaType != filing.MediaCategoryVideo || len(disallowed.SuggestedLibraries) != 1 || disallowed.SuggestedLibraries[0].ID != vidLibID {
		t.Fatalf("白名单拒绝详情异常: %+v", disallowed)
	}

	// 2) 本机入库同样触发魔数拦截且保留源文件。
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: imgLibID, SourcePath: mp4Src, FileName: "clip.mp4", Move: true,
	})
	if !errors.As(err, &disallowed) {
		t.Fatalf("本机入库 MP4 到图片库 err = %v, want LibraryMediaTypeDisallowedError", err)
	}
	if _, statErr := os.Stat(mp4Src); statErr != nil {
		t.Fatalf("被拦截后源文件不应被移除: %v", statErr)
	}
}

func TestBatchOrganizeDryRunCrossLibraryAndSubtitles(t *testing.T) {
	svc, lib1ID, lib1Root, _ := ingestLocalFixture(t, nil)
	ctx := context.Background()

	// 同级目录构造库 2，以便验证 `<parent>/5  字幕/<libDir>/...` 外挂字幕随迁（D-19）。
	parentDir := filepath.Dir(lib1Root)
	lib2Root := filepath.Join(parentDir, "videos")
	if err := os.MkdirAll(lib2Root, 0o700); err != nil {
		t.Fatal(err)
	}
	lib2ID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: lib2ID, Name: "视频库", RootPath: lib2Root, Kind: "normal",
		CreatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpdateLibraryAllowedMediaTypes(ctx, db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["video"]`,
		ID:                lib2ID,
	}); err != nil {
		t.Fatal(err)
	}

	vidPath := filepath.Join(lib1Root, "raw_clip.mp4")
	writeMinimalMP4(t, vidPath)
	subDir := filepath.Join(parentDir, subtitle.DirName, filepath.Base(lib1Root))
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "raw_clip.zh.ass"), []byte("[Script Info]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := store.FormatTimestamp(time.Now())
	vidID := uuid.NewString()
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: vidID, LibraryID: lib1ID, RelPath: "raw_clip.mp4", FileName: "raw_clip.mp4",
		MediaType: filing.MediaCategoryVideo, SizeBytes: 24, Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	// 在库 2 预置 1 和 3，测试 namingPrefix + fillGaps 自动补 2 号。
	for _, fn := range []string{"原神 甘雨 1.mp4", "原神 甘雨 3.mp4"} {
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: uuid.NewString(), LibraryID: lib2ID, RelPath: fn, FileName: fn,
			MediaType: filing.MediaCategoryVideo, SizeBytes: 24, Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	req := BatchOrganizeRequest{
		DryRun: true,
		Items: []BatchOrganizeItem{{
			AssetID: vidID, TargetLibraryID: &lib2ID, NamingPrefix: "原神 甘雨", FillGaps: true,
		}},
	}
	dryRes, err := svc.BatchOrganize(ctx, req)
	if err != nil || dryRes.Applied != 1 || dryRes.Items[0].ToRelPath != "原神 甘雨 2.mp4" {
		t.Fatalf("dryRun 结果异常: res=%+v err=%v", dryRes, err)
	}
	if _, err := os.Stat(vidPath); err != nil {
		t.Fatalf("dryRun 不得移动磁盘文件: %v", err)
	}

	req.DryRun = false
	res, err := svc.BatchOrganize(ctx, req)
	if err != nil || res.Applied != 1 || res.Items[0].Status != BatchOrganizeMoved || res.Items[0].SubtitlesMoved != 1 {
		t.Fatalf("批量跨库整理失败: res=%+v err=%v", res, err)
	}
	dstSub := filepath.Join(parentDir, subtitle.DirName, filepath.Base(lib2Root), "原神 甘雨 2.zh.ass")
	if _, err := os.Stat(dstSub); err != nil {
		t.Fatalf("外挂字幕未随迁到镜像目录 %s: %v", dstSub, err)
	}
}

func TestIngestLocalBatchAndInitialMetadata(t *testing.T) {
	svc, libID, _, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()
	if _, err := svc.q.UpdateLibraryAllowedMediaTypes(ctx, db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["image"]`,
		ID:                libID,
	}); err != nil {
		t.Fatal(err)
	}

	imgSrc := filepath.Join(sources, "pic.png")
	writePNG(t, imgSrc, 4)
	mp4Src := filepath.Join(sources, "bad.mp4")
	writeMinimalMP4(t, mp4Src)

	srcName := "守望先锋"
	moveFalse := false
	res, err := svc.IngestLocalBatch(ctx, IngestLocalBatchRequest{
		LibraryID: libID,
		Move:      &moveFalse,
		Defaults: &IngestLocalBatchDefaults{
			Metadata: &IngestInitialMetadata{
				Source:     &srcName,
				Characters: []string{"天使"},
				Tags:       []string{"精选"},
			},
		},
		Items: []IngestLocalBatchItem{
			{SourcePath: imgSrc, FileName: "pic.png"},
			{SourcePath: mp4Src, FileName: "bad.mp4"},
		},
	})
	if err != nil {
		t.Fatalf("IngestLocalBatch 失败: %v", err)
	}
	if res.Total != 2 || res.Ingested != 1 || res.Failed != 1 {
		t.Fatalf("批量汇总异常: %+v", res)
	}
	if res.Items[1].ErrorCode != "LIBRARY_MEDIA_TYPE_DISALLOWED" {
		t.Fatalf("第二项应命中白名单拦截: %+v", res.Items[1])
	}
	asset, err := svc.q.GetAsset(ctx, res.Items[0].AssetID)
	if err != nil || asset.SourceOrigin != store.SourceOriginExplicit || !asset.Source.Valid || asset.Source.String != "守望先锋" {
		t.Fatalf("初始显式出处未落库: asset=%+v err=%v", asset, err)
	}
}

func TestBatchOrganizeRejectsDisabledAndCrossKind(t *testing.T) {
	svc, normal1ID, normal1Root, _ := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	normal2Root := t.TempDir()
	normal2ID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: normal2ID, Name: "常规库2", RootPath: normal2Root, Kind: scanner.LibraryKindNormal, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	disabledRoot := t.TempDir()
	disabledID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: disabledID, Name: "禁用库", RootPath: disabledRoot, Kind: scanner.LibraryKindNormal, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.q.SetLibraryEnabled(ctx, db.SetLibraryEnabledParams{Enabled: 0, ID: disabledID}); err != nil {
		t.Fatal(err)
	}
	cosRoot := t.TempDir()
	cosID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: cosID, Name: "COS库", RootPath: cosRoot, Kind: scanner.LibraryKindCos, CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	seedAsset := func(libID, root, rel string) string {
		t.Helper()
		body := writePNG(t, filepath.Join(root, rel), 4)
		id := uuid.NewString()
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: id, LibraryID: libID, RelPath: rel, FileName: rel,
			MediaType: filing.MediaCategoryImage, SizeBytes: int64(len(body)),
			Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	aToDisabled := seedAsset(normal1ID, normal1Root, "to_disabled.png")
	aToCos := seedAsset(normal1ID, normal1Root, "to_cos.png")
	aCosToNormal := seedAsset(cosID, cosRoot, "cos_to_normal.png")
	aAllowed := seedAsset(normal1ID, normal1Root, "allowed.png")

	res, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: false,
		Items: []BatchOrganizeItem{
			{AssetID: aToDisabled, TargetLibraryID: &disabledID},
			{AssetID: aToCos, TargetLibraryID: &cosID},
			{AssetID: aCosToNormal, TargetLibraryID: &normal1ID},
			{AssetID: aAllowed, TargetLibraryID: &normal2ID},
		},
	})
	if err != nil {
		t.Fatalf("BatchOrganize 返回顶层错误: %v", err)
	}
	if res.Applied != 1 || res.Failed != 3 {
		t.Fatalf("汇总统计异常: %+v", res)
	}
	if res.Items[0].Status != BatchOrganizeFailed || res.Items[0].ErrorCode != "LIBRARY_DISABLED" {
		t.Fatalf("禁用目标库未拦截: %+v", res.Items[0])
	}
	if res.Items[1].Status != BatchOrganizeFailed || res.Items[1].ErrorCode != "CROSS_LIBRARY_KIND_FORBIDDEN" {
		t.Fatalf("normal->cos 未拦截: %+v", res.Items[1])
	}
	if res.Items[2].Status != BatchOrganizeFailed || res.Items[2].ErrorCode != "CROSS_LIBRARY_KIND_FORBIDDEN" {
		t.Fatalf("cos->normal 未拦截: %+v", res.Items[2])
	}
	if res.Items[3].Status != BatchOrganizeMoved {
		t.Fatalf("同 kind 启用库迁移应成功: %+v", res.Items[3])
	}
	if _, err := os.Stat(filepath.Join(normal1Root, "to_disabled.png")); err != nil {
		t.Fatalf("禁用库拦截项源文件不应移动: %v", err)
	}
	if _, err := os.Stat(filepath.Join(normal1Root, "to_cos.png")); err != nil {
		t.Fatalf("跨 kind 拦截项源文件不应移动: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cosRoot, "cos_to_normal.png")); err != nil {
		t.Fatalf("COS 跨 kind 拦截项源文件不应移动: %v", err)
	}
	if _, err := os.Stat(filepath.Join(normal2Root, "allowed.png")); err != nil {
		t.Fatalf("合法同 kind 目标文件未落位: %v", err)
	}
}

func TestBatchOrganizeTOCTOUConflictUnderLock(t *testing.T) {
	svc, libID, libRoot, _ := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	driftBody := writePNG(t, filepath.Join(libRoot, "drift.png"), 4)
	goneBody := writePNG(t, filepath.Join(libRoot, "gone.png"), 4)
	driftID := uuid.NewString()
	goneID := uuid.NewString()
	for _, seed := range []struct {
		id, name string
		size     int64
	}{
		{driftID, "drift.png", int64(len(driftBody))},
		{goneID, "gone.png", int64(len(goneBody))},
	} {
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: seed.id, LibraryID: libID, RelPath: seed.name, FileName: seed.name,
			MediaType: filing.MediaCategoryImage, SizeBytes: seed.size,
			Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}

	libs, err := svc.q.ListLibraries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	libsByID := make(map[string]db.Library, len(libs))
	for _, l := range libs {
		libsByID[l.ID] = l
	}
	newName1, newName2 := "drift_moved.png", "gone_moved.png"
	results, plans := svc.planBatchOrganize(ctx, []BatchOrganizeItem{
		{AssetID: driftID, NewName: &newName1},
		{AssetID: goneID, NewName: &newName2},
	}, libsByID)
	if len(plans) != 2 {
		t.Fatalf("规划条数 = %d, want 2", len(plans))
	}

	// 模拟规划与持锁执行之间并发发生路径漂移与资产删除。
	if _, err := svc.q.MoveAssetPath(ctx, db.MoveAssetPathParams{
		RelPath: "elsewhere.png", FileName: "elsewhere.png", UpdatedAt: now, AssetID: driftID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.conn.ExecContext(ctx, `DELETE FROM assets WHERE asset_id = ?`, goneID); err != nil {
		t.Fatal(err)
	}

	if err := svc.executeBatchOrganize(ctx, plans, results); err != nil {
		t.Fatalf("executeBatchOrganize 返回错误: %v", err)
	}
	for i, wantID := range []string{driftID, goneID} {
		if results[i].AssetID != wantID || results[i].Status != BatchOrganizeFailed || results[i].ErrorCode != "CONFLICT" {
			t.Fatalf("TOCTOU 第 %d 项应标 CONFLICT: %+v", i, results[i])
		}
	}
	if _, err := os.Stat(filepath.Join(libRoot, "drift.png")); err != nil {
		t.Fatalf("TOCTOU 跳过后原文件不应被移动: %v", err)
	}
	if _, err := os.Stat(filepath.Join(libRoot, newName1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("TOCTOU 跳过后不应生成目标文件 %s: err=%v", newName1, err)
	}
	assertZeroFileIntents(t, svc, "BatchOrganize(TOCTOU)")
}

func TestIngestLocalInitialMetadataPrecheckAndPostFailureTruth(t *testing.T) {
	svc, libID, libRoot, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	// 预置一名 COS 作者，验证 newAuthorNames 撞名在前置阶段即拦截。
	cosAuthorID := authoring.GenerateAuthorID("coser_dup")
	if err := svc.q.UpsertAuthor(ctx, db.UpsertAuthorParams{
		ID: cosAuthorID, DisplayName: "coser_dup", Type: authoring.AuthorTypeCos,
		CreatedAt: now, Origin: store.OriginScanner,
	}); err != nil {
		t.Fatal(err)
	}

	srcBad := filepath.Join(sources, "precheck.png")
	writePNG(t, srcBad, 4)

	// 1) 非法 newAuthorNames（空串、控制字符、与 COS 作者冲突）均在触盘前拦截，源留在原地。
	for _, badNames := range [][]string{{""}, {"bad\nname"}, {"coser_dup"}} {
		_, err := svc.IngestLocal(ctx, IngestLocalRequest{
			LibraryID: libID, SourcePath: srcBad, FileName: "precheck.png", Move: true,
			InitialMetadata: &IngestInitialMetadata{NewAuthorNames: badNames},
		})
		if err == nil {
			t.Fatalf("非法 newAuthorNames=%v 应在前置校验拦截", badNames)
		}
		if _, statErr := os.Stat(srcBad); statErr != nil {
			t.Fatalf("前置拦截后源文件不应被移动(names=%v): %v", badNames, statErr)
		}
	}

	// 2) attachAuthors 未装配时，合法 newAuthorNames 亦须在触盘前拦截。
	_, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: srcBad, FileName: "precheck.png", Move: true,
		InitialMetadata: &IngestInitialMetadata{NewAuthorNames: []string{"新画师甲"}},
	})
	if err == nil {
		t.Fatal("attachAuthors=nil 时应在前置阶段拦截")
	}
	if _, statErr := os.Stat(srcBad); statErr != nil {
		t.Fatalf("attachAuthors=nil 前置拦截后源文件不应被移动: %v", statErr)
	}

	// 3) 若文件已 Move 入库后 attachAuthors 运行期失败：单条与批量均须如实返回 assetId 且 SourceKept=false。
	svc.attachAuthors = func(context.Context, string, []string, []string) error {
		return errors.New("simulated attach failure")
	}
	resSingle, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: srcBad, FileName: "moved_then_fail.png", Move: true,
		InitialMetadata: &IngestInitialMetadata{NewAuthorNames: []string{"新画师乙"}},
	})
	if err == nil {
		t.Fatal("attachAuthors 失败时 IngestLocal 应返回错误")
	}
	if resSingle.AssetID == "" || resSingle.SourceKept {
		t.Fatalf("后置失败不得丢失 assetId 或谎报 SourceKept=true: %+v", resSingle)
	}
	if _, statErr := os.Stat(filepath.Join(libRoot, "moved_then_fail.png")); statErr != nil {
		t.Fatalf("已移动文件应存在于库根: %v", statErr)
	}

	srcBatch := filepath.Join(sources, "batch_post_fail.png")
	writePNG(t, srcBatch, 4)
	moveTrue := true
	batchRes, err := svc.IngestLocalBatch(ctx, IngestLocalBatchRequest{
		LibraryID: libID,
		Move:      &moveTrue,
		Items: []IngestLocalBatchItem{{
			SourcePath: srcBatch,
			FileName:   "batch_post_fail.png",
			Metadata:   &IngestInitialMetadata{NewAuthorNames: []string{"新画师丙"}},
		}},
	})
	if err != nil {
		t.Fatalf("IngestLocalBatch 顶层不应失败: %v", err)
	}
	if batchRes.Failed != 1 || len(batchRes.Items) != 1 {
		t.Fatalf("批量汇总异常: %+v", batchRes)
	}
	item := batchRes.Items[0]
	if item.Status != IngestLocalStatusFailed || item.AssetID == "" || item.SourceKept {
		t.Fatalf("批量后置失败必须如实回报 assetId 且 SourceKept=false: %+v", item)
	}
}

func TestBatchOrganizeMandatorySmallestGapAndBackfill(t *testing.T) {
	svc, libID, libRoot, _ := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	seedVideo := func(fn string) string {
		t.Helper()
		body := writeMinimalMP4(t, filepath.Join(libRoot, fn))
		id := uuid.NewString()
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: id, LibraryID: libID, RelPath: fn, FileName: fn,
			MediaType: filing.MediaCategoryVideo, SizeBytes: int64(len(body)),
			Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seedImage := func(fn string) string {
		t.Helper()
		body := writePNG(t, filepath.Join(libRoot, fn), 4)
		id := uuid.NewString()
		if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: id, LibraryID: libID, RelPath: fn, FileName: fn,
			MediaType: filing.MediaCategoryImage, SizeBytes: int64(len(body)),
			Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}

	// 1) 省略 FillGaps（零值 false）仍强制补最小空号 2，且同名子前缀与图片桶均不干扰视频编号。
	seedVideo("原神 甘雨 1.mp4")
	seedVideo("原神 甘雨 3.mp4")
	seedVideo("原神 甘雨特写 2.mp4")
	seedImage("原神 甘雨 2.png")
	rawForGap2 := seedVideo("incoming_a.mp4")
	res1, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: false,
		Items:  []BatchOrganizeItem{{AssetID: rawForGap2, NamingPrefix: "原神 甘雨"}}, // FillGaps 省略（默认 false）
	})
	if err != nil || res1.Applied != 1 || res1.Items[0].ToRelPath != "原神 甘雨 2.mp4" {
		t.Fatalf("省略 FillGaps 应强制补 2 且不被子前缀/图片桶干扰: res=%+v err=%v", res1, err)
	}

	// 2) {1, 2, 3} 对 2.mp4 重跑 BatchOrganize(NamingPrefix) 保持 unchanged，绝不误升为 4。
	resUnchanged, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: false,
		Items:  []BatchOrganizeItem{{AssetID: rawForGap2, NamingPrefix: "原神 甘雨"}},
	})
	if err != nil || resUnchanged.Skipped != 1 || resUnchanged.Items[0].Status != BatchOrganizeUnchanged ||
		resUnchanged.Items[0].ToRelPath != "原神 甘雨 2.mp4" {
		t.Fatalf("无更小空号重跑整理应保持 unchanged: res=%+v err=%v", resUnchanged, err)
	}

	// 3) {3..7} 新合并版视频强制占 1（而非最大号 8），且图片桶已有 1.png 不干扰视频 1.mp4。
	seedImage("星铁 流萤 1.png")
	seedVideo("星铁 流萤特写 1.mp4")
	for _, fn := range []string{"星铁 流萤 3.mp4", "星铁 流萤 4.mp4", "星铁 流萤 5.mp4", "星铁 流萤 6.mp4", "星铁 流萤 7.mp4"} {
		seedVideo(fn)
	}
	mergedNew := seedVideo("merged_download.mp4")
	resMerged, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: true,
		Items:  []BatchOrganizeItem{{AssetID: mergedNew, NamingPrefix: "星铁 流萤"}},
	})
	if err != nil || resMerged.Applied != 1 || resMerged.Items[0].ToRelPath != "星铁 流萤 1.mp4" {
		t.Fatalf("{3..7} 新合并版应强制占 1: res=%+v err=%v", resMerged, err)
	}

	// 4) {3..7, 8} 已先落库为高号 8.mp4，调用 BatchOrganize(NamingPrefix) 强制回填为 1.mp4。
	highEight := seedVideo("星铁 流萤 8.mp4")
	resBackfill, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: false,
		Items:  []BatchOrganizeItem{{AssetID: highEight, NamingPrefix: "星铁 流萤"}},
	})
	if err != nil || resBackfill.Applied != 1 || resBackfill.Items[0].Status != BatchOrganizeMoved ||
		resBackfill.Items[0].ToRelPath != "星铁 流萤 1.mp4" {
		t.Fatalf("{3..7, 8} 对 8.mp4 整理应强制回填 1.mp4: res=%+v err=%v", resBackfill, err)
	}

	// 5) 单批多件同家族整理：{2.mp4, 3.mp4}（仅缺 1）同批传入 [2.mp4, 3.mp4]：
	//    2→1 moved，3 因原 2.mp4 在规划期仍在磁盘上不得误撞 TARGET_EXISTS，保持 unchanged 且 Failed=0。
	v2 := seedVideo("绝区零 雅 2.mp4")
	v3 := seedVideo("绝区零 雅 3.mp4")
	resMulti, err := svc.BatchOrganize(ctx, BatchOrganizeRequest{
		DryRun: false,
		Items: []BatchOrganizeItem{
			{AssetID: v2, NamingPrefix: "绝区零 雅"},
			{AssetID: v3, NamingPrefix: "绝区零 雅"},
		},
	})
	if err != nil || resMulti.Failed != 0 || resMulti.Applied != 1 || resMulti.Skipped != 1 ||
		resMulti.Items[0].Status != BatchOrganizeMoved || resMulti.Items[0].ToRelPath != "绝区零 雅 1.mp4" ||
		resMulti.Items[1].Status != BatchOrganizeUnchanged || resMulti.Items[1].ToRelPath != "绝区零 雅 3.mp4" {
		t.Fatalf("同批多件回填不应误报 TARGET_EXISTS: res=%+v err=%v", resMulti, err)
	}
}
