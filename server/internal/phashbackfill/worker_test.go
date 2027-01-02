package phashbackfill

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// sampleLossyWebPHex 是 32x32 合成纹理图的标准有损 VP8 WebP 字节（纯 Go 解码测试用）。
const sampleLossyWebPHex = "5249464692010000574542505650382086010000100b009d012a200020003e51208c4423a221180400380504b6004e9942381bcaff06bf23b9f3e26e481f204c1aff9cea01e25ffa4bc119d401cf8dfb1df059fb23e85b8001eb53330bde319b02efa0246a3150bfc891959af590aecff5fbdc5c0000fefffe2f383f817fa014b841a2ab3f7cb4b11379e64e1a6ec9826597c51d4d21b0bddf1fed4ac2cd02b21633b47d089fff740bb77ae15f928941d89e74ac7e0ccac6fdf0d71c15dba67dd90956f8cd5118fe4e59537a15f9175a764de0c06741d6d08e6a3683fbab0dd6aaa35cb2c8c0f90f29d8c41d03ba1c18974b0a79e1baa3277292cfe43a808087465c969dad012913a8d1b078a0d9beff69b40240b328396c1594e73ca75f09ce64ebe2aeaf35f18b613bc980e0c8db3797c6f20c2d19158601d749ceb048d5df34806eb53c45b6421d6e5f40bd1818b34b3ed2109e6e289aa757f6e2b72c23d4f89990180d139bd91f213c42a7181506d7da174adf92894c0f747a5a5f8332b1bf7c35c70fa8b6737fdf7a23a28ac9765a1461f54c3ce6000000"

type stubThumbResolver struct {
	ext string
}

func (s stubThumbResolver) StoredRelPath(assetID string, sizeBytes int64, mtime string) string {
	ext := s.ext
	if ext == "" {
		ext = ".webp"
	}
	return fmt.Sprintf("bucket/%s_%d_%s%s", assetID, sizeBytes, sanitizeForPath(mtime), ext)
}

func sanitizeForPath(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			out = append(out, c)
		} else {
			out = append(out, '_')
		}
	}
	return string(out)
}

func openTestEnv(t *testing.T) (*sql.DB, *db.Queries, db.Library, string) {
	t.Helper()
	dataDir := t.TempDir()
	conn, err := store.Open(filepath.Join(dataDir, "test.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	// 故意将库根设为不存在目录，验证感知哈希补算绝不读取原件磁盘路径（D-13）。
	missingRoot := filepath.Join(t.TempDir(), "nonexistent-originals")
	lib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: uuid.NewString(), Name: "phash测试库", RootPath: missingRoot,
		Kind: "normal", CreatedAt: store.FormatTimestamp(time.Now()),
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	return conn, q, lib, dataDir
}

func insertAsset(t *testing.T, q *db.Queries, lib db.Library, assetID, fileName string, sizeBytes int64, mtime string) {
	t.Helper()
	now := store.FormatTimestamp(time.Now())
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: assetID, LibraryID: lib.ID, RelPath: fileName, FileName: fileName,
		MediaType: "image", SizeBytes: sizeBytes, Mtime: mtime, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
}

func writeThumb(t *testing.T, dataDir, relPOSIX string, payload []byte) {
	t.Helper()
	abs := filepath.Join(dataDir, thumbsDirName, filepath.FromSlash(relPOSIX))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

func encodeTestImage(t *testing.T, format string, seed uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*4 + int(seed)) % 256),
				G: uint8((y*4 + int(seed)*3) % 256),
				B: uint8(((x + y) * 2) % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	switch format {
	case "jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			t.Fatal(err)
		}
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("未知测试编码格式: %s", format)
	}
	return buf.Bytes()
}

func TestWorkerComputesWebPJPEGPNGAndTracksMissingThumbs(t *testing.T) {
	conn, q, lib, dataDir := openTestEnv(t)
	ctx := context.Background()
	mtime := "2026-12-07T00:00:00.000Z"

	// 1. WebP、JPEG、PNG 三类缩略图均不读原件即可算完，缺缩略图资产温和跳过并计入 missingThumbAssets。
	insertAsset(t, q, lib, "a-webp", "1.webp", 1001, mtime)
	insertAsset(t, q, lib, "a-jpeg", "2.jpg", 1002, mtime)
	insertAsset(t, q, lib, "a-png", "3.png", 1003, mtime)
	insertAsset(t, q, lib, "a-miss", "4.mp4", 1004, mtime)

	resolver := stubThumbResolver{ext: ".webp"}
	webpBytes, err := hex.DecodeString(sampleLossyWebPHex)
	if err != nil {
		t.Fatal(err)
	}
	writeThumb(t, dataDir, resolver.StoredRelPath("a-webp", 1001, mtime), webpBytes)
	writeThumb(t, dataDir, resolver.StoredRelPath("a-jpeg", 1002, mtime), encodeTestImage(t, "jpeg", 11))
	writeThumb(t, dataDir, resolver.StoredRelPath("a-png", 1003, mtime), encodeTestImage(t, "png", 29))

	w := New(Options{Conn: conn, DataDir: dataDir, Thumbs: resolver, DisableDebounce: true})
	before, err := w.Progress(ctx)
	if err != nil {
		t.Fatalf("补算前 Progress 失败: %v", err)
	}
	if before.TotalAssets != 4 || before.HashedAssets != 0 || before.PendingAssets != 4 || before.MissingThumbAssets != 1 {
		t.Fatalf("补算前进度不符: %+v", before)
	}

	stats, err := w.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce 失败: %v", err)
	}
	if stats.Updated != 3 || stats.MissingThumb != 1 || stats.Skipped != 0 {
		t.Fatalf("补算计数异常: %+v", stats)
	}

	after, err := w.Progress(ctx)
	if err != nil {
		t.Fatalf("补算后 Progress 失败: %v", err)
	}
	if after.TotalAssets != 4 || after.HashedAssets != 3 || after.PendingAssets != 1 || after.MissingThumbAssets != 1 || after.ProgressPercent != 75 || after.AlgoVersion != perceptualhash.AlgoVersion {
		t.Fatalf("补算后进度不符: %+v", after)
	}

	// 验证落库哈希与直接调用 perceptualhash.Compute 完全一致。
	rec, ok, err := store.GetAssetPerceptualHash(ctx, conn, "a-webp")
	if err != nil || !ok {
		t.Fatalf("未读取到 a-webp 感知哈希: ok=%v err=%v", ok, err)
	}
	wantImg, err := perceptualhash.DecodeThumbnail(bytes.NewReader(webpBytes))
	if err != nil {
		t.Fatal(err)
	}
	wantD, wantP := perceptualhash.Compute(wantImg)
	if perceptualhash.Int64ToUint64(rec.DHash64) != wantD || perceptualhash.Int64ToUint64(rec.PHash64) != wantP {
		t.Fatalf("落库哈希与纯计算不符: rec=(%d,%d) want=(%d,%d)", rec.DHash64, rec.PHash64, wantD, wantP)
	}
}

func TestWorkerRecomputesWhenSizeOrMtimeChanges(t *testing.T) {
	conn, q, lib, dataDir := openTestEnv(t)
	ctx := context.Background()
	resolver := stubThumbResolver{ext: ".jpg"}

	oldMtime := "2026-12-01T00:00:00.000Z"
	newMtime := "2026-12-07T00:00:00.000Z"
	insertAsset(t, q, lib, "a-ver", "photo.jpg", 2000, oldMtime)
	writeThumb(t, dataDir, resolver.StoredRelPath("a-ver", 2000, oldMtime), encodeTestImage(t, "jpeg", 5))

	w := New(Options{Conn: conn, DataDir: dataDir, Thumbs: resolver, DisableDebounce: true})
	if stats, err := w.RunOnce(ctx); err != nil || stats.Updated != 1 {
		t.Fatalf("首轮补算失败: stats=%+v err=%v", stats, err)
	}
	firstRec, ok, err := store.GetAssetPerceptualHash(ctx, conn, "a-ver")
	if err != nil || !ok {
		t.Fatalf("首轮未写入: ok=%v err=%v", ok, err)
	}

	// 资产文件变更（size + mtime 刷新）后，旧 thumb_rel_path 自动被识别为过期并重算。
	insertAsset(t, q, lib, "a-ver", "photo.jpg", 2500, newMtime)
	newThumbRel := resolver.StoredRelPath("a-ver", 2500, newMtime)
	writeThumb(t, dataDir, newThumbRel, encodeTestImage(t, "png", 120))

	staleProg, err := w.Progress(ctx)
	if err != nil || staleProg.HashedAssets != 0 || staleProg.PendingAssets != 1 || staleProg.MissingThumbAssets != 0 {
		t.Fatalf("变更后应识别为过期重算: %+v err=%v", staleProg, err)
	}
	if stats, err := w.RunOnce(ctx); err != nil || stats.Updated != 1 {
		t.Fatalf("过期重算失败: stats=%+v err=%v", stats, err)
	}
	secondRec, ok, err := store.GetAssetPerceptualHash(ctx, conn, "a-ver")
	if err != nil || !ok || secondRec.ThumbRelPath != newThumbRel || secondRec.ThumbRelPath == firstRec.ThumbRelPath {
		t.Fatalf("重算后 thumb_rel_path 未更新: first=%+v second=%+v", firstRec, secondRec)
	}
}

func TestWorkerDetectsThumbConfigChangeWithoutAssetUpdate(t *testing.T) {
	conn, q, lib, dataDir := openTestEnv(t)
	ctx := context.Background()
	oldResolver := stubThumbResolver{ext: ".jpg"}
	newResolver := stubThumbResolver{ext: ".png"}

	mtime := "2026-12-01T00:00:00.000Z"
	insertAsset(t, q, lib, "a-cfg", "photo.jpg", 2000, mtime)
	writeThumb(t, dataDir, oldResolver.StoredRelPath("a-cfg", 2000, mtime), encodeTestImage(t, "jpeg", 15))

	// 用晚于 updated_at 的时钟落库，模拟日常稳态（a.updated_at < p.computed_at）。
	t1 := time.Now().UTC().Add(time.Minute)
	wOld := New(Options{Conn: conn, DataDir: dataDir, Thumbs: oldResolver, Now: func() time.Time { return t1 }, DisableDebounce: true})
	if stats, err := wOld.RunOnce(ctx); err != nil || stats.Updated != 1 {
		t.Fatalf("旧配置首轮补算失败: stats=%+v err=%v", stats, err)
	}

	// 模拟重启后缩略图格式/尺寸配置变化（assets.updated_at 不变，仅期望 thumb_rel_path 改变）。
	newRel := newResolver.StoredRelPath("a-cfg", 2000, mtime)
	writeThumb(t, dataDir, newRel, encodeTestImage(t, "png", 95))
	t2 := t1.Add(time.Minute)
	wNew := New(Options{Conn: conn, DataDir: dataDir, Thumbs: newResolver, Now: func() time.Time { return t2 }, DisableDebounce: true})

	prog, err := wNew.Progress(ctx)
	if err != nil || prog.HashedAssets != 0 || prog.PendingAssets != 1 || prog.MissingThumbAssets != 0 {
		t.Fatalf("缩略图配置变化后 Progress 必须识别待重算: %+v err=%v", prog, err)
	}
	if stats, err := wNew.RunOnce(ctx); err != nil || stats.Updated != 1 {
		t.Fatalf("缩略图配置变化后 RunOnce 必须重算: stats=%+v err=%v", stats, err)
	}
	rec, ok, err := store.GetAssetPerceptualHash(ctx, conn, "a-cfg")
	if err != nil || !ok || rec.ThumbRelPath != newRel {
		t.Fatalf("重算后 thumb_rel_path 应更新为新配置路径: got=%+v want=%q err=%v", rec, newRel, err)
	}
	progAfter, err := wNew.Progress(ctx)
	if err != nil || progAfter.HashedAssets != 1 || progAfter.PendingAssets != 0 {
		t.Fatalf("重算完成后 Progress 应恢复 100%% 新鲜: %+v err=%v", progAfter, err)
	}
}

func TestWorkerRejectsSymlinkInThumbsRoot(t *testing.T) {
	conn, q, lib, dataDir := openTestEnv(t)
	ctx := context.Background()
	resolver := stubThumbResolver{ext: ".png"}
	mtime := "2026-12-07T00:00:00.000Z"
	insertAsset(t, q, lib, "a-sym", "sym.png", 3000, mtime)

	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, encodeTestImage(t, "png", 7), 0o600); err != nil {
		t.Fatal(err)
	}
	rel := resolver.StoredRelPath("a-sym", 3000, mtime)
	linkPath := filepath.Join(dataDir, thumbsDirName, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, linkPath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("Windows 环境无符号链接创建权限: %v", err)
		}
		t.Fatalf("创建符号链接失败: %v", err)
	}

	w := New(Options{Conn: conn, DataDir: dataDir, Thumbs: resolver, DisableDebounce: true})
	stats, err := w.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce 失败: %v", err)
	}
	if stats.Updated != 0 || stats.Skipped != 1 {
		t.Fatalf("符号链接缩略图必须被拒绝跳过: %+v", stats)
	}
	if _, ok, err := store.GetAssetPerceptualHash(ctx, conn, "a-sym"); err != nil || ok {
		t.Fatalf("符号链接资产不应落库哈希: ok=%v err=%v", ok, err)
	}
}

func TestWorkerYieldsToBudgetAndStopsCleanly(t *testing.T) {
	conn, q, lib, dataDir := openTestEnv(t)
	resolver := stubThumbResolver{ext: ".png"}
	mtime := "2026-12-07T00:00:00.000Z"
	insertAsset(t, q, lib, "a-yield", "yield.png", 4000, mtime)
	writeThumb(t, dataDir, resolver.StoredRelPath("a-yield", 4000, mtime), encodeTestImage(t, "png", 42))

	var scanning atomic.Bool
	scanning.Store(true)
	var yieldTicks atomic.Int32
	budget := bgbudget.New(bgbudget.Options{
		BackfillYieldInterval: 5 * time.Millisecond,
		IsScanning:            scanning.Load,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			if yieldTicks.Add(1) >= 2 {
				scanning.Store(false)
			}
			return ctx.Err()
		},
	})

	ctx, cancel := context.WithCancel(context.Background())
	w := New(Options{
		Conn:              conn,
		DataDir:           dataDir,
		Thumbs:            resolver,
		Budget:            budget,
		RateMBps:          100,
		BootDelay:         0,
		ReconcileInterval: time.Hour,
		DisableDebounce:   true,
	})
	go w.Run(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok, err := store.GetAssetPerceptualHash(context.Background(), conn, "a-yield"); err == nil && ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok, err := store.GetAssetPerceptualHash(context.Background(), conn, "a-yield"); err != nil || !ok {
		cancel()
		t.Fatalf("让路结束后应完成补算: ok=%v err=%v", ok, err)
	}
	if yieldTicks.Load() < 2 {
		cancel()
		t.Fatalf("扫描期间应发生让路等待: yieldTicks=%d", yieldTicks.Load())
	}

	cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), time.Second)
	defer waitCancel()
	if err := w.Wait(waitCtx); err != nil {
		t.Fatalf("停机 Wait 应干净退出: %v", err)
	}
}
