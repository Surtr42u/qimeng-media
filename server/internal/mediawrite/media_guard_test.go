package mediawrite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/filing"
)

func minimalTruncatedMP4Bytes() []byte {
	// 合法 ftyp 头 + 声明超长但被截断的 mdat（无 moov），复现 TG 下载器 1% 抢跑入库形态。
	return []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
		0x00, 0x10, 0x00, 0x00, 'm', 'd', 'a', 't', 0x01, 0x02, 0x03, 0x04,
	}
}

func TestIngestLocalRejectsPartialSuffixAndIncompleteMedia(t *testing.T) {
	svc, libID, media, sources := ingestLocalFixture(t, nil)
	svc.ingestStabilityProbeDelay = 10 * time.Millisecond
	ctx := context.Background()

	// 1) 未完成下载临时后缀（.tdl/.part）即使内容合法也必须拒收，且源保留。
	tdlSrc := filepath.Join(sources, "clip.mp4.tdl")
	writeMinimalMP4(t, tdlSrc)
	_, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: tdlSrc, FileName: "clip.mp4", Move: true,
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf(".tdl 临时后缀应返回 ErrIncompleteMedia, got %v", err)
	}
	if _, statErr := os.Stat(tdlSrc); statErr != nil {
		t.Fatalf("拒收后源文件不应被移动: %v", statErr)
	}

	// 2) 0 字节空文件 → ErrIncompleteMedia。
	emptySrc := filepath.Join(sources, "empty.mp4")
	if err := os.WriteFile(emptySrc, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: emptySrc, FileName: "empty.mp4", Move: true,
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("0 字节文件应返回 ErrIncompleteMedia, got %v", err)
	}

	// 3) TG 半截 MP4（有 ftyp 无 moov、mdat 截断）→ ErrIncompleteMedia 且库内无落盘。
	truncMP4 := filepath.Join(sources, "tg_partial.mp4")
	if err := os.WriteFile(truncMP4, minimalTruncatedMP4Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: truncMP4, FileName: "tg_partial.mp4", Move: true,
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("半截 MP4 应返回 ErrIncompleteMedia, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(media, "tg_partial.mp4")); !os.IsNotExist(statErr) {
		t.Fatalf("半截 MP4 不得进入正式库: err=%v", statErr)
	}
	if _, statErr := os.Stat(truncMP4); statErr != nil {
		t.Fatalf("半截 MP4 源文件必须保留: %v", statErr)
	}

	// 4) 截断 PNG（缺少 IEND）→ ErrIncompleteMedia。
	validPNGPath := filepath.Join(sources, "full.png")
	fullPNG := writePNG(t, validPNGPath, 8)
	truncPNG := filepath.Join(sources, "half.png")
	if err := os.WriteFile(truncPNG, fullPNG[:len(fullPNG)-4], 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: truncPNG, FileName: "half.png", Move: true,
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("截断 PNG 应返回 ErrIncompleteMedia, got %v", err)
	}
}

func TestIngestLocalRejectsBusyWritingSource(t *testing.T) {
	svc, libID, media, sources := ingestLocalFixture(t, nil)
	svc.ingestStabilityFreshWindow = 5 * time.Second
	svc.ingestStabilityProbeDelay = 120 * time.Millisecond
	ctx := context.Background()

	src := filepath.Join(sources, "growing.mp4")
	writeMinimalMP4(t, src)

	stopWrite := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopWrite:
				return
			case <-ticker.C:
				f, err := os.OpenFile(src, os.O_WRONLY|os.O_APPEND, 0o600)
				if err != nil {
					continue
				}
				_, _ = f.Write([]byte{0x00, 0x00, 0x00, 0x08, 'f', 'r', 'e', 'e'})
				_ = f.Close()
			}
		}
	}()

	_, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: src, FileName: "growing.mp4", Move: true,
	})
	close(stopWrite)
	<-done
	if !errors.Is(err, filing.ErrSourceBusy) {
		t.Fatalf("写入中变化的源文件应返回 ErrSourceBusy, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(media, "growing.mp4")); !os.IsNotExist(statErr) {
		t.Fatalf("写入中文件不得进入库: err=%v", statErr)
	}
	if _, statErr := os.Stat(src); statErr != nil {
		t.Fatalf("写入中源文件必须留在原位: %v", statErr)
	}
}

func TestIngestLocalRenameSizeDriftRollsBack(t *testing.T) {
	// 模拟 rename 期间源文件被并发追加字节，落位大小与初始 srcInfo.Size() 不一致 → 回滚并报 ErrSourceBusy。
	injected := false
	svc, libID, media, sources := ingestLocalFixture(t, func(from, to string) error {
		if err := os.Rename(from, to); err != nil {
			return err
		}
		if injected {
			return nil
		}
		injected = true
		f, err := os.OpenFile(to, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		_, _ = f.Write([]byte{0x00})
		return f.Close()
	})
	svc.ingestStabilityProbeDelay = 10 * time.Millisecond

	srcPath := filepath.Join(sources, "drift.mp4")
	writeMinimalMP4(t, srcPath)

	_, err := svc.IngestLocal(context.Background(), IngestLocalRequest{
		LibraryID: libID, SourcePath: srcPath, FileName: "drift.mp4", Move: true,
	})
	if !errors.Is(err, filing.ErrSourceBusy) {
		t.Fatalf("落位大小漂移应回滚并返回 ErrSourceBusy, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(media, "drift.mp4")); !os.IsNotExist(statErr) {
		t.Fatalf("回滚后库内不应残留文件: err=%v", statErr)
	}
	if _, statErr := os.Stat(srcPath); statErr != nil {
		t.Fatalf("回滚后源文件应恢复原位: %v", statErr)
	}
}

func TestIngestLocalVideoProbeHookAndBatchIsolation(t *testing.T) {
	svc, libID, _, sources := ingestLocalFixture(t, nil)
	svc.ingestStabilityProbeDelay = 10 * time.Millisecond
	ctx := context.Background()

	// 1) VideoProbe 返回不完整错误时拦住视频入库。
	svc.videoProbe = func(context.Context, string) error {
		return &filing.IncompleteMediaError{Format: "video", Reason: "模拟 ffprobe 检测到截断视频"}
	}
	mp4Src := filepath.Join(sources, "probed.mp4")
	writeMinimalMP4(t, mp4Src)
	_, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: mp4Src, FileName: "probed.mp4", Move: true,
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("VideoProbe 拒收时应返回 ErrIncompleteMedia, got %v", err)
	}

	// 2) 批量入库中单项失败（截断视频 / 临时后缀）不中断其他完整图片入库。
	svc.videoProbe = nil
	okPNG := filepath.Join(sources, "good.png")
	writePNG(t, okPNG, 4)
	badMP4 := filepath.Join(sources, "broken.mp4")
	if err := os.WriteFile(badMP4, minimalTruncatedMP4Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	tdlFile := filepath.Join(sources, "downloading.mp4.part")
	writeMinimalMP4(t, tdlFile)

	batchRes, err := svc.IngestLocalBatch(ctx, IngestLocalBatchRequest{
		LibraryID: libID,
		Items: []IngestLocalBatchItem{
			{SourcePath: okPNG, FileName: "good.png"},
			{SourcePath: badMP4, FileName: "broken.mp4"},
			{SourcePath: tdlFile, FileName: "downloading.mp4"},
		},
	})
	if err != nil {
		t.Fatalf("IngestLocalBatch 顶层不应失败: %v", err)
	}
	if batchRes.Total != 3 || batchRes.Ingested != 1 || batchRes.Failed != 2 {
		t.Fatalf("批量汇总异常: %+v", batchRes)
	}
	for _, idx := range []int{1, 2} {
		if batchRes.Items[idx].ErrorCode != "INCOMPLETE_MEDIA" || !strings.Contains(batchRes.Items[idx].ErrorMessage, "请等待下载完成后重试") {
			t.Fatalf("第 %d 项错误映射异常: %+v", idx, batchRes.Items[idx])
		}
	}
}

func TestDirectChunkedAndReplaceRejectTruncatedMedia(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()
	truncPNG := origPNG[:len(origPNG)-4]

	// 1) 直传截断 PNG → ErrIncompleteMedia 且不留暂存文件。
	_, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "trunc_direct.png",
		ContentLength: int64(len(truncPNG)), Body: bytes.NewReader(truncPNG),
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("直传截断 PNG 应返回 ErrIncompleteMedia, got %v", err)
	}
	assertNoUploadStaging(t, root)

	// 2) 分片上传 complete 截断 PNG → ErrIncompleteMedia 且不落库。
	snap, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "trunc_chunked.png", Size: int64(len(truncPNG)),
	})
	if err != nil {
		t.Fatalf("CreateUploadSession 失败: %v", err)
	}
	if _, err := svc.uploads.Append(snap.ID, 0, bytes.NewReader(truncPNG)); err != nil {
		t.Fatalf("Append 失败: %v", err)
	}
	_, err = svc.CompleteUploadSessionWithResult(ctx, snap.ID, "")
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("分片 complete 截断 PNG 应返回 ErrIncompleteMedia, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "trunc_chunked.png")); !os.IsNotExist(statErr) {
		t.Fatalf("截断分片成品不得落盘: err=%v", statErr)
	}

	// 3) 原件无损替换截断 PNG → ErrIncompleteMedia，旧原件与回收站不受影响。
	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "orig_ok.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置完整资产失败: %v", err)
	}
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		ContentLength:          int64(len(truncPNG)),
		Body:                   bytes.NewReader(truncPNG),
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("替换截断 PNG 应返回 ErrIncompleteMedia, got %v", err)
	}
	gotDisk, err := os.ReadFile(filepath.Join(root, "orig_ok.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("拒收截断替换后原件受损: err=%v", err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("拒收截断替换不应产生回收站条目: len=%d err=%v", len(entries), err)
	}
	assertNoUploadStaging(t, root)
}

func TestIngestLocalRenameFileBusyMapsToSourceBusy(t *testing.T) {
	busyErr := platformFileBusyErr()
	svc, libID, media, sources := ingestLocalFixture(t, func(_, _ string) error {
		return &os.LinkError{Op: "rename", Old: "src", New: "dst", Err: busyErr}
	})
	svc.ingestStabilityFreshWindow = -1

	src := filepath.Join(sources, "locked.png")
	writePNG(t, src, 2)

	_, err := svc.IngestLocal(context.Background(), IngestLocalRequest{
		LibraryID: libID, SourcePath: src, FileName: "locked.png", Move: true,
	})
	if !errors.Is(err, filing.ErrSourceBusy) {
		t.Fatalf("文件忙错误应映射为 filing.ErrSourceBusy，got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(media, "locked.png")); !os.IsNotExist(statErr) {
		t.Fatalf("文件忙拒收后不应落入库内: err=%v", statErr)
	}
	if _, statErr := os.Stat(src); statErr != nil {
		t.Fatalf("文件忙拒收后源文件应保留: %v", statErr)
	}
}

func TestUploadAndReplaceVideoProbeGate(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	// 合法极简 MKV（满足纯 Go EBML 头部校验，用于验证深度 videoProbe 介入）。
	mkvBytes := append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}, bytes.Repeat([]byte{0x42}, 48)...)
	probeCalls := 0
	svc.videoProbe = func(_ context.Context, absPath string) error {
		probeCalls++
		if !filepath.IsAbs(absPath) {
			t.Errorf("videoProbe 收到非绝对路径: %q", absPath)
		}
		return errors.New("mock ffprobe: 截断视频流")
	}

	// 1) 直传视频触发 videoProbe 失败 -> ErrIncompleteMedia，且不留暂存文件。
	_, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "clip_direct.mkv",
		ContentLength: int64(len(mkvBytes)), Body: bytes.NewReader(mkvBytes),
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("直传视频 videoProbe 失败应返回 ErrIncompleteMedia, got %v", err)
	}
	assertNoUploadStaging(t, root)

	// 2) 分片上传 complete 触发 videoProbe 失败 -> ErrIncompleteMedia，不落盘。
	snap, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "clip_chunked.mkv", Size: int64(len(mkvBytes)),
	})
	if err != nil {
		t.Fatalf("CreateUploadSession 失败: %v", err)
	}
	if _, err := svc.uploads.Append(snap.ID, 0, bytes.NewReader(mkvBytes)); err != nil {
		t.Fatalf("Append 失败: %v", err)
	}
	_, err = svc.CompleteUploadSessionWithResult(ctx, snap.ID, "")
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("分片上传视频 videoProbe 失败应返回 ErrIncompleteMedia, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "clip_chunked.mkv")); !os.IsNotExist(statErr) {
		t.Fatalf("videoProbe 拒收后分片视频不应落盘: err=%v", statErr)
	}

	// 3) 原件替换为视频触发 videoProbe 失败 -> ErrIncompleteMedia，旧原件与回收站不受影响。
	// 图片上传不触发 videoProbe。
	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "keep.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatalf("预置图片资产失败: %v", err)
	}
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                asset.AssetID,
		ExpectedContentVersion: 1,
		Filename:               "keep.mkv",
		ContentLength:          int64(len(mkvBytes)),
		Body:                   bytes.NewReader(mkvBytes),
	})
	if !errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("替换视频 videoProbe 失败应返回 ErrIncompleteMedia, got %v", err)
	}
	if probeCalls != 3 {
		t.Fatalf("预期直传/分片/替换共调用 3 次 videoProbe（图片不调用），got=%d", probeCalls)
	}
	gotDisk, err := os.ReadFile(filepath.Join(root, "keep.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("videoProbe 拒收替换后原件不应受损: err=%v", err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("videoProbe 拒收替换不应产生回收站条目: len=%d err=%v", len(entries), err)
	}
	assertNoUploadStaging(t, root)
}

func TestVideoProbeTimeoutPropagatesDistinctError(t *testing.T) {
	svc, library, root, origPNG := uploadFixture(t)
	ctx := context.Background()

	readRoot := t.TempDir()
	svc.cfg.IngestLocal.ReadRoots = []string{readRoot}
	mkvBytes := append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}, bytes.Repeat([]byte{0x42}, 48)...)
	srcVideo := filepath.Join(readRoot, "timeout_clip.mkv")
	if err := os.WriteFile(srcVideo, mkvBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	svc.videoProbe = func(_ context.Context, _ string) error {
		return &filing.VideoProbeTimeoutError{Attempts: 2, Reason: "探测超时"}
	}

	// 1) 直传返回 ErrVideoProbeTimeout 且不匹配 ErrIncompleteMedia。
	_, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "timeout_direct.mkv",
		ContentLength: int64(len(mkvBytes)), Body: bytes.NewReader(mkvBytes),
	})
	if !errors.Is(err, filing.ErrVideoProbeTimeout) || errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("直传探测超时应返回 ErrVideoProbeTimeout 而非 ErrIncompleteMedia, got %v", err)
	}

	// 2) 分片 complete 返回 ErrVideoProbeTimeout。
	snap, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "timeout_chunked.mkv", Size: int64(len(mkvBytes)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.uploads.Append(snap.ID, 0, bytes.NewReader(mkvBytes)); err != nil {
		t.Fatal(err)
	}
	_, err = svc.CompleteUploadSessionWithResult(ctx, snap.ID, "")
	if !errors.Is(err, filing.ErrVideoProbeTimeout) || errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("分片探测超时应返回 ErrVideoProbeTimeout, got %v", err)
	}

	// 3) 原件替换返回 ErrVideoProbeTimeout。
	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "timeout_keep.png",
		ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID: asset.AssetID, ExpectedContentVersion: 1,
		Filename: "timeout_keep.mkv", ContentLength: int64(len(mkvBytes)),
		Body: bytes.NewReader(mkvBytes),
	})
	if !errors.Is(err, filing.ErrVideoProbeTimeout) || errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("替换探测超时应返回 ErrVideoProbeTimeout, got %v", err)
	}

	// 4) 本机直接入库与批量入库单项返回 VIDEO_PROBE_TIMEOUT。
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: library, SourcePath: srcVideo, FileName: "timeout_local.mkv", Move: false,
	})
	if !errors.Is(err, filing.ErrVideoProbeTimeout) || errors.Is(err, filing.ErrIncompleteMedia) {
		t.Fatalf("本机入库探测超时应返回 ErrVideoProbeTimeout, got %v", err)
	}
	batchRes, err := svc.IngestLocalBatch(ctx, IngestLocalBatchRequest{
		LibraryID: library,
		Items:     []IngestLocalBatchItem{{SourcePath: srcVideo, FileName: "timeout_batch.mkv"}},
	})
	if err != nil {
		t.Fatalf("批量入库单项超时不应中止整批: %v", err)
	}
	if batchRes.Failed != 1 || len(batchRes.Items) != 1 || batchRes.Items[0].ErrorCode != "VIDEO_PROBE_TIMEOUT" {
		t.Fatalf("批量入库单项超时应报 VIDEO_PROBE_TIMEOUT, got %+v", batchRes)
	}
	assertNoUploadStaging(t, root)
}
