package mediawrite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"path/filepath"
	"testing"

	"qimeng-media/server/internal/store"
)

type failingReader struct {
	prefix []byte
	sent   bool
}

func (r *failingReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.prefix)
		return n, nil
	}
	return 0, errors.New("simulated network reset")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeLargePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			idx := img.PixOffset(x, y)
			img.Pix[idx] = byte((x * 7) ^ (y * 13))
			img.Pix[idx+1] = byte((x + y*3) & 0xff)
			img.Pix[idx+2] = byte((x*5 + y) & 0xff)
			img.Pix[idx+3] = 255
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() <= 512 {
		t.Fatalf("测试 PNG 需大于 512B 以覆盖多段流式读取, got %d", buf.Len())
	}
	return buf.Bytes()
}

func TestDirectUploadPersistsStreamingSHA256(t *testing.T) {
	svc, library, _, smallPNG := uploadFixture(t)
	ctx := context.Background()

	// 1) 短文件（<=512B，仅 head 写入路径）。
	aSmall, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "small.png",
		ContentLength: int64(len(smallPNG)), Body: bytes.NewReader(smallPNG),
	})
	if err != nil {
		t.Fatalf("短文件直传失败: %v", err)
	}
	got, ok, err := store.GetAssetContentSHA256(ctx, svc.conn, aSmall.AssetID)
	if err != nil || !ok || got != sha256Hex(smallPNG) {
		t.Fatalf("短文件直传哈希不符: got=%q want=%q ok=%v err=%v", got, sha256Hex(smallPNG), ok, err)
	}

	// 2) 长文件（>512B，覆盖 head + io.Copy 流式 MultiWriter 路径）。
	largePNG := makeLargePNG(t)
	aLarge, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "large.png",
		ContentLength: int64(len(largePNG)), Body: bytes.NewReader(largePNG),
	})
	if err != nil {
		t.Fatalf("长文件直传失败: %v", err)
	}
	got, ok, err = store.GetAssetContentSHA256(ctx, svc.conn, aLarge.AssetID)
	if err != nil || !ok || got != sha256Hex(largePNG) {
		t.Fatalf("长文件直传哈希不符: got=%q want=%q ok=%v err=%v", got, sha256Hex(largePNG), ok, err)
	}
}

func TestChunkedUploadPersistsSHA256AcrossChunkRetryRollback(t *testing.T) {
	svc, library, _, _ := uploadFixture(t)
	ctx := context.Background()
	body := makeLargePNG(t)
	split := len(body) / 2

	snap, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "chunked.png", Size: int64(len(body)),
	})
	if err != nil {
		t.Fatalf("CreateUploadSession 失败: %v", err)
	}

	// 第 1 片正常写入。
	if _, err := svc.uploads.Append(snap.ID, 0, bytes.NewReader(body[:split])); err != nil {
		t.Fatalf("第 1 片 Append 失败: %v", err)
	}
	// 第 2 片先模拟读流中断 → 必须回滚哈希状态而不污染后续重试。
	if _, err := svc.uploads.Append(snap.ID, int64(split), &failingReader{prefix: []byte("corrupted-partial")}); err == nil {
		t.Fatal("预期模拟中断的 Append 失败")
	}
	// 再模拟超限溢出 → 同样回滚哈希状态。
	overflow := append(append([]byte{}, body[split:]...), 'X', 'Y')
	if _, err := svc.uploads.Append(snap.ID, int64(split), bytes.NewReader(overflow)); err == nil {
		t.Fatal("预期超限 Append 失败")
	}
	// 正常重试第 2 片并完成终结。
	if _, err := svc.uploads.Append(snap.ID, int64(split), bytes.NewReader(body[split:])); err != nil {
		t.Fatalf("重试第 2 片 Append 失败: %v", err)
	}
	asset, err := svc.CompleteUploadSession(ctx, snap.ID)
	if err != nil {
		t.Fatalf("CompleteUploadSession 失败: %v", err)
	}

	got, ok, err := store.GetAssetContentSHA256(ctx, svc.conn, asset.AssetID)
	if err != nil || !ok || got != sha256Hex(body) {
		t.Fatalf("分片上传落库哈希不符: got=%q want=%q ok=%v err=%v", got, sha256Hex(body), ok, err)
	}
}

func TestIngestLocalSizePrecheckFastPathAndCollisionHashing(t *testing.T) {
	svc, libID, _, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()

	// 1) 库内尚无同大小资产：同盘 rename 快路径不计算哈希，DB content_sha256 留 NULL。
	src1 := filepath.Join(sources, "first.png")
	body1 := writePNG(t, src1, 2)
	res1, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: src1, FileName: "first.png", Move: true,
	})
	if err != nil {
		t.Fatalf("首次 IngestLocal 失败: %v", err)
	}
	if res1.SHA256 != "" {
		t.Fatalf("未撞大小同盘快路径不应同步算哈希: got %q", res1.SHA256)
	}
	if _, ok, err := store.GetAssetContentSHA256(ctx, svc.conn, res1.AssetID); err != nil || ok {
		t.Fatalf("未撞大小同盘快路径 DB content_sha256 应留 NULL: ok=%v err=%v", ok, err)
	}

	// 2) 库内已存在同大小资产：撞大小触发同步算 SHA-256 并落库。
	src2 := filepath.Join(sources, "same-size.png")
	body2 := writePNG(t, src2, 2)
	if len(body2) != len(body1) {
		t.Fatalf("测试夹具需同大小: %d vs %d", len(body2), len(body1))
	}
	res2, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: src2, FileName: "same-size.png", Move: true,
	})
	if err != nil {
		t.Fatalf("撞大小 IngestLocal 失败: %v", err)
	}
	want2 := sha256Hex(body2)
	if res2.SHA256 != want2 {
		t.Fatalf("撞大小同盘移动应返回 SHA256: got=%q want=%q", res2.SHA256, want2)
	}
	got2, ok, err := store.GetAssetContentSHA256(ctx, svc.conn, res2.AssetID)
	if err != nil || !ok || got2 != want2 {
		t.Fatalf("撞大小同盘移动应落库 content_sha256: got=%q want=%q ok=%v err=%v", got2, want2, ok, err)
	}

	// 3) 跨盘移动（EXDEV）无论是否撞大小均顺路算并落库 content_sha256。
	exdev := errors.New("invalid cross-device link")
	svcXDev, libXDev, _, srcDirXDev := ingestLocalFixture(t, func(string, string) error { return exdev })
	src3 := filepath.Join(srcDirXDev, "cross.png")
	body3 := writePNG(t, src3, 3)
	res3, err := svcXDev.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libXDev, SourcePath: src3, FileName: "cross.png", Move: true,
	})
	if err != nil {
		t.Fatalf("跨盘 IngestLocal 失败: %v", err)
	}
	want3 := sha256Hex(body3)
	got3, ok, err := store.GetAssetContentSHA256(ctx, svcXDev.conn, res3.AssetID)
	if err != nil || !ok || got3 != want3 {
		t.Fatalf("跨盘拷贝应落库 content_sha256: got=%q want=%q ok=%v err=%v", got3, want3, ok, err)
	}
}
