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

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func writeMinimalMP4(t *testing.T, absPath string) []byte {
	t.Helper()
	// 合法 ISOBMFF MP4 文件头（ftyp + isom），满足 SniffMagic 与 ValidateUpload。
	data := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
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
