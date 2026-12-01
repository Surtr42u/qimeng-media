package scanner

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/thumbnail"
)

func TestScanClearsContentHashOnlyWhenFileChanges(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	env.writeFile(t, "a.jpg", 128)
	env.writeFile(t, "b.jpg", 256)
	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	a := env.assetByPath(t, "a.jpg")
	b := env.assetByPath(t, "b.jpg")
	hashA := strings.Repeat("a", 64)
	hashB := strings.Repeat("b", 64)
	if err := store.SetAssetContentSHA256(ctx, env.conn, a.AssetID, hashA); err != nil {
		t.Fatal(err)
	}
	if err := store.SetAssetContentSHA256(ctx, env.conn, b.AssetID, hashB); err != nil {
		t.Fatal(err)
	}

	// 仅改写 a.jpg（大小改变），b.jpg 保持不变。
	env.writeFile(t, "a.jpg", 512)
	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("二次扫描失败: %v", err)
	}

	if _, ok, err := store.GetAssetContentSHA256(ctx, env.conn, a.AssetID); err != nil || ok {
		t.Fatalf("变更文件的 content_sha256 应被置空: ok=%v err=%v", ok, err)
	}
	gotB, ok, err := store.GetAssetContentSHA256(ctx, env.conn, b.AssetID)
	if err != nil || !ok || gotB != hashB {
		t.Fatalf("未变更文件的 content_sha256 不应被清空: got=%q ok=%v err=%v", gotB, ok, err)
	}

	// 仅改 mtime（大小不变）也必须置空 content_sha256。
	future := time.Now().Add(2 * time.Minute)
	if err := os.Chtimes(env.abs("b.jpg"), future, future); err != nil {
		t.Fatal(err)
	}
	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("mtime 变更扫描失败: %v", err)
	}
	if _, ok, err := store.GetAssetContentSHA256(ctx, env.conn, b.AssetID); err != nil || ok {
		t.Fatalf("mtime 变更文件的 content_sha256 应被置空: ok=%v err=%v", ok, err)
	}
}

func TestIsScanningTracksActiveScanLifecycle(t *testing.T) {
	probe := newProbeStub(&thumbnail.ProbeResult{Duration: time.Second, Width: 100, Height: 100}, nil)
	probe.block = make(chan struct{})
	env := newTestEnv(t, probe.call)
	env.writeFile(t, "clip.mp4", 64)

	if env.s.IsScanning() {
		t.Fatal("扫描前 IsScanning 应为 false")
	}

	done := make(chan error, 1)
	go func() {
		_, err := env.s.Scan(context.Background(), env.lib)
		done <- err
	}()

	select {
	case <-probe.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("扫描未进入视频探测")
	}
	if !env.s.IsScanning() {
		close(probe.block)
		t.Fatal("扫描进行中 IsScanning 应为 true")
	}
	close(probe.block)
	if err := <-done; err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if env.s.IsScanning() {
		t.Fatal("扫描结束后 IsScanning 应恢复 false")
	}
}

// TestIngestFilePreservesContentHashWhenSizeAndMtimeUnchanged 覆盖 P2-3 回归：
// 若直传/分片/ingest-local 刚并发落库有效 content_sha256，扫描以相同 size+mtime
// 重走 UpsertAsset（ON CONFLICT DO UPDATE）时必须保留已有 content_sha256。
func TestIngestFilePreservesContentHashWhenSizeAndMtimeUnchanged(t *testing.T) {
	env := newTestEnv(t, nil)
	ctx := context.Background()

	env.writeFile(t, "uploaded.jpg", 200)
	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("首次扫描失败: %v", err)
	}
	existing := env.assetByPath(t, "uploaded.jpg")
	wantHash := strings.Repeat("c", 64)
	if err := store.SetAssetContentSHA256(ctx, env.conn, existing.AssetID, wantHash); err != nil {
		t.Fatal(err)
	}

	fi, err := os.Stat(env.abs("uploaded.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	// 模拟扫描快照未包含该刚上传路径，直接对同路径同 size+mtime 执行 ingestFile。
	asset, inserted, err := env.s.ingestFile(ctx, env.lib, env.abs("uploaded.jpg"), "uploaded.jpg", MediaTypeImage, fi)
	if err != nil {
		t.Fatalf("同 size+mtime 重入库失败: %v", err)
	}
	if inserted || asset.AssetID != existing.AssetID {
		t.Fatalf("应保持原有身份: inserted=%v got=%s want=%s", inserted, asset.AssetID, existing.AssetID)
	}
	got, ok, err := store.GetAssetContentSHA256(ctx, env.conn, existing.AssetID)
	if err != nil || !ok || got != wantHash {
		t.Fatalf("相同 size+mtime 重入库不应清空已有 content_sha256: got=%q ok=%v err=%v", got, ok, err)
	}
}
