package mediawrite

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func makeJPEGBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("编码测试 JPEG 失败: %v", err)
	}
	return buf.Bytes()
}

func TestReplaceAssetContentSuccessAndTrashPreserved(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Directory: "album", Filename: "hero.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置资产失败: %v", err)
	}

	newPNG := makeLargePNG(t)
	res, err := svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		ContentLength:          int64(len(newPNG)),
		Body:                   bytes.NewReader(newPNG),
	})
	if err != nil {
		t.Fatalf("原件无损替换失败: %v", err)
	}
	if res.AssetID != asset.AssetID || res.Path != "album/hero.png" || res.ContentVersion != 2 {
		t.Fatalf("替换结果字段异常: %+v", res)
	}
	wantNewHash := sha256Hex(newPNG)
	if res.ContentSHA256 != wantNewHash || res.PreviousTrashID == "" {
		t.Fatalf("替换哈希或回收站 ID 异常: %+v", res)
	}

	// 磁盘新文件应已落位为新内容。
	gotDisk, err := os.ReadFile(filepath.Join(root, "album", "hero.png"))
	if err != nil || !bytes.Equal(gotDisk, newPNG) {
		t.Fatalf("磁盘原件未更新为新内容: len=%d err=%v", len(gotDisk), err)
	}

	// 旧原件必须安然进入回收站且内容完整。
	trashEntries, err := svc.ListTrash()
	if err != nil || len(trashEntries) != 1 || trashEntries[0].ID != res.PreviousTrashID {
		t.Fatalf("旧原件未进入回收站: entries=%+v wantID=%s err=%v", trashEntries, res.PreviousTrashID, err)
	}
	gotTrash, err := os.ReadFile(trashEntries[0].File)
	if err != nil || !bytes.Equal(gotTrash, origPNG) {
		t.Fatalf("回收站旧原件内容不符: len=%d err=%v", len(gotTrash), err)
	}

	// DB 元数据与版本递增，file_intents 必须清空。
	gotHash, hasHash, gotVer, err := store.GetAssetContentMeta(ctx, svc.conn, asset.AssetID)
	if err != nil || !hasHash || gotHash != wantNewHash || gotVer != 2 {
		t.Fatalf("DB 内容哈希/版本异常: hash=%q ok=%v ver=%d err=%v", gotHash, hasHash, gotVer, err)
	}
	if cnt, err := store.CountFileIntents(ctx, svc.conn); err != nil || cnt != 0 {
		t.Fatalf("替换提交后 file_intents 应为空表: cnt=%d err=%v", cnt, err)
	}
	assertNoUploadStaging(t, filepath.Join(root, "album"))
}

func TestReplaceAssetContentVersionConflict(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "ver.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置资产失败: %v", err)
	}

	newPNG := makeLargePNG(t)
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 99,
		ContentLength:          int64(len(newPNG)),
		Body:                   bytes.NewReader(newPNG),
	})
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != ContentVersionConflict {
		t.Fatalf("版本冲突应返回 ContentVersionConflict, got %v", err)
	}

	// 旧原件未受影响，回收站为空，无暂存残留，file_intents 为空。
	gotDisk, err := os.ReadFile(filepath.Join(root, "ver.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("版本冲突不应改动磁盘原件: err=%v", err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("版本冲突不应产生回收站条目: entries=%d err=%v", len(entries), err)
	}
	if cnt, err := store.CountFileIntents(ctx, svc.conn); err != nil || cnt != 0 {
		t.Fatalf("版本冲突后 file_intents 应为空: cnt=%d err=%v", cnt, err)
	}
	assertNoUploadStaging(t, root)
}

func TestReplaceAssetContentExtensionChangeSyncsWorksAndSubtitles(t *testing.T) {
	svc, library, root, _ := uploadFixture(t)
	ctx := context.Background()

	origJPG := makeJPEGBytes(t, 16, 16)
	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Directory: "works", Filename: "piece_v1.jpg",
		ContentLength: int64(len(origJPG)), Body: bytes.NewReader(origJPG),
	})
	if err != nil {
		t.Fatalf("预置 JPG 资产失败: %v", err)
	}

	// 绑定常规作者并生成作者 TXT 作品行，用于验证改名/换扩展名联动同步。
	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	tx, err := svc.conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	qtx := svc.q.WithTx(tx)
	if _, err := (&authorattach.Service{}).Apply(ctx, qtx, now, authorattach.AttachRequest{
		AssetID:    asset.AssetID,
		FinalName:  "piece_v1.jpg",
		AuthorName: "画师甲",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("绑定测试作者失败: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// 准备两条外挂字幕：zh.ass 正常迁移，en.srt 与目标已存在文件冲突需保留并报 warning。
	oldAbs := filepath.Join(root, "works", "piece_v1.jpg")
	subDir, err := subtitle.Dir(root, oldAbs)
	if err != nil {
		t.Fatalf("推导字幕目录失败: %v", err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "piece_v1.zh.ass"), []byte("zh-track"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "piece_v1.en.srt"), []byte("en-old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "piece_v2.en.srt"), []byte("en-conflict"), 0o644); err != nil {
		t.Fatal(err)
	}

	newPNG := makeLargePNG(t)
	res, err := svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		Filename:               "piece_v2.png",
		ContentLength:          int64(len(newPNG)),
		Body:                   bytes.NewReader(newPNG),
	})
	if err != nil {
		t.Fatalf("换扩展名替换失败: %v", err)
	}
	if res.Path != "works/piece_v2.png" || res.FileName != "piece_v2.png" || res.ContentVersion != 2 {
		t.Fatalf("换扩展名替换结果异常: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "works", "piece_v2.png")); err != nil {
		t.Fatalf("新路径文件未落位: %v", err)
	}
	if _, err := os.Stat(oldAbs); !os.IsNotExist(err) {
		t.Fatalf("旧路径文件应已移入回收站: err=%v", err)
	}

	// 验证作者 TXT 作品行已从 piece_v1.jpg 同步为 piece_v2.png。
	sources, err := authorattach.LoadSources(ctx, svc.q)
	if err != nil {
		t.Fatalf("读取作者 TXT 片段失败: %v", err)
	}
	var mergedTXT strings.Builder
	for _, src := range sources {
		mergedTXT.WriteString(src.Content)
	}
	if strings.Contains(mergedTXT.String(), "piece_v1.jpg") || !strings.Contains(mergedTXT.String(), "piece_v2.png") {
		t.Fatalf("作者 TXT 作品行未正确同步: %s", mergedTXT.String())
	}

	// 验证不冲突字幕已迁移、冲突字幕未覆盖且响应含 warning。
	if _, err := os.Stat(filepath.Join(subDir, "piece_v2.zh.ass")); err != nil {
		t.Fatalf("正常外挂字幕未迁移: %v", err)
	}
	gotConflict, err := os.ReadFile(filepath.Join(subDir, "piece_v2.en.srt"))
	if err != nil || string(gotConflict) != "en-conflict" {
		t.Fatalf("冲突外挂字幕被意外覆盖: got=%q err=%v", string(gotConflict), err)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "piece_v2.en.srt") {
		t.Fatalf("冲突外挂字幕未在 warnings 中提示: %+v", res.Warnings)
	}

	// 验证永久删除回收站旧版本时不会误删活资产的 TXT 作品行。
	if err := svc.PurgeTrash(res.PreviousTrashID); err != nil {
		t.Fatalf("永久删除旧版本回收站条目失败: %v", err)
	}
	sourcesAfter, err := authorattach.LoadSources(ctx, svc.q)
	if err != nil {
		t.Fatal(err)
	}
	var mergedAfter strings.Builder
	for _, src := range sourcesAfter {
		mergedAfter.WriteString(src.Content)
	}
	if !strings.Contains(mergedAfter.String(), "piece_v2.png") {
		t.Fatalf("清理旧版本回收站条目误删了活资产作品行: %s", mergedAfter.String())
	}
	updatedAsset, err := svc.q.GetAsset(ctx, asset.AssetID)
	if err != nil || updatedAsset.RelPath != "works/piece_v2.png" {
		t.Fatalf("资产记录异常: %+v err=%v", updatedAsset, err)
	}
}

func TestReplaceAssetContentRejectsInvalidFileType(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "safe.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置资产失败: %v", err)
	}

	// 1) 非法扩展名拒绝。
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		Filename:               "evil.exe",
		ContentLength:          int64(len(origPNG)),
		Body:                   bytes.NewReader(origPNG),
	})
	if !errors.Is(err, filing.ErrUploadExtension) {
		t.Fatalf("非法扩展名应返回 ErrUploadExtension, got %v", err)
	}

	// 2) 内容魔数与扩展名不符拒绝。
	fake := []byte("not a real png image payload at all 0123456789")
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		ContentLength:          int64(len(fake)),
		Body:                   bytes.NewReader(fake),
	})
	if !errors.Is(err, filing.ErrUploadMimeMismatch) {
		t.Fatalf("伪造魔数应返回 ErrUploadMimeMismatch, got %v", err)
	}

	// 确认旧原件、版本、回收站与暂存全部干净。
	gotDisk, err := os.ReadFile(filepath.Join(root, "safe.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("非法替换拒绝后原件受损: err=%v", err)
	}
	if _, _, ver, err := store.GetAssetContentMeta(ctx, svc.conn, asset.AssetID); err != nil || ver != 1 {
		t.Fatalf("非法替换不应递增版本: ver=%d err=%v", ver, err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("非法替换不应入回收站: entries=%d err=%v", len(entries), err)
	}
	assertNoUploadStaging(t, root)
}

func TestReplaceAssetContentAllowedMediaTypes(t *testing.T) {
	svc, imgLibID, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	// 限制当前库只允许静图，同时建一个允许视频的候选库用于返回建议。
	if _, err := svc.q.UpdateLibraryAllowedMediaTypes(ctx, db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["image"]`,
		ID:                imgLibID,
	}); err != nil {
		t.Fatal(err)
	}
	vidLibID := uuid.NewString()
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: vidLibID, Name: "视频库", RootPath: t.TempDir(), Kind: "normal",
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

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: imgLibID, Filename: "orig.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置资产失败: %v", err)
	}

	mp4Bytes := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
		0x00, 0x00, 0x00, 0x08, 'm', 'o', 'o', 'v',
	}
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		Filename:               "clip.mp4",
		ContentLength:          int64(len(mp4Bytes)),
		Body:                   bytes.NewReader(mp4Bytes),
	})
	var disallowed *LibraryMediaTypeDisallowedError
	if !errors.As(err, &disallowed) {
		t.Fatalf("用 MP4 替换纯图片库资产应返回 LibraryMediaTypeDisallowedError, got %v", err)
	}
	if disallowed.DetectedMediaType != filing.MediaCategoryVideo ||
		len(disallowed.SuggestedLibraries) != 1 || disallowed.SuggestedLibraries[0].ID != vidLibID {
		t.Fatalf("白名单拦截详情异常: %+v", disallowed)
	}
	gotDisk, err := os.ReadFile(filepath.Join(root, "orig.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("白名单拦截后原件受损: err=%v", err)
	}
	if _, _, ver, err := store.GetAssetContentMeta(ctx, svc.conn, asset.AssetID); err != nil || ver != 1 {
		t.Fatalf("白名单拦截后版本不应变更: ver=%d err=%v", ver, err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("白名单拦截不应移入回收站: entries=%d err=%v", len(entries), err)
	}
	assertNoUploadStaging(t, root)
}
