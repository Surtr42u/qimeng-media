package hashbackfill

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func openBackfillTestEnv(t *testing.T) (*sql.DB, *db.Queries, db.Library) {
	t.Helper()
	conn, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	root := t.TempDir()
	lib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: uuid.NewString(), Name: "补算测试库", RootPath: root,
		Kind: "normal", CreatedAt: store.FormatTimestamp(time.Now()),
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	return conn, q, lib
}

func writeAssetFile(t *testing.T, q *db.Queries, lib db.Library, assetID, rel string, content []byte) (string, os.FileInfo) {
	t.Helper()
	abs := filepath.Join(lib.RootPath, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, content, 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		t.Fatal(err)
	}
	now := store.FormatTimestamp(time.Now())
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: assetID, LibraryID: lib.ID, RelPath: rel, FileName: filepath.Base(rel),
		MediaType: "image", SizeBytes: fi.Size(), Mtime: store.FormatTimestamp(fi.ModTime()),
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), fi
}

func TestWorkerBackfillsMultiplePagesAndSkipsAlreadyHashed(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	ctx := context.Background()

	// 制造 >256（pageSize）条缺失资产验证游标分页完整覆盖。
	const total = 262
	want := make(map[string]string, total)
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("bf-%04d", i)
		rel := fmt.Sprintf("dir/file-%04d.png", i)
		payload := []byte(fmt.Sprintf("payload-%04d", i))
		want[id], _ = writeAssetFile(t, q, lib, id, rel, payload)
	}
	// 预先写入其中一条已有哈希，验证不会被覆盖。
	preset := strings.Repeat("e", 64)
	if err := store.SetAssetContentSHA256(ctx, conn, "bf-0005", preset); err != nil {
		t.Fatal(err)
	}

	w := New(Options{Conn: conn, RateMBps: 500})
	stats, err := w.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce 失败: %v", err)
	}
	if stats.Updated != total-1 || stats.Scanned != total-1 {
		t.Fatalf("补算计数异常: %+v, want updated=%d", stats, total-1)
	}

	gotPreset, ok, err := store.GetAssetContentSHA256(ctx, conn, "bf-0005")
	if err != nil || !ok || gotPreset != preset {
		t.Fatalf("已有哈希被意外覆盖: got=%q ok=%v err=%v", gotPreset, ok, err)
	}
	for _, sampleID := range []string{"bf-0000", "bf-0128", "bf-0255", "bf-0261"} {
		got, ok, err := store.GetAssetContentSHA256(ctx, conn, sampleID)
		if err != nil || !ok || got != want[sampleID] {
			t.Fatalf("资产 %s 哈希不符: got=%q want=%q ok=%v err=%v", sampleID, got, want[sampleID], ok, err)
		}
	}
}

func TestWorkerRejectsStaleDiskVersionAndSymlink(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	ctx := context.Background()

	// 1) 磁盘文件 size 与库内快照不一致 → 必须跳过且不写旧值。
	_, _ = writeAssetFile(t, q, lib, "stale-1", "stale.jpg", []byte("original-data"))
	if err := os.WriteFile(filepath.Join(lib.RootPath, "stale.jpg"), []byte("modified-longer-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2) 符号链接必须拒绝读取（即使指向库内普通文件）。
	targetFile := filepath.Join(lib.RootPath, "real.jpg")
	if err := os.WriteFile(targetFile, []byte("real-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(lib.RootPath, "link.jpg")
	symlinkCreated := false
	if err := os.Symlink(targetFile, linkFile); err == nil {
		symlinkCreated = true
		fi, statErr := os.Stat(targetFile)
		if statErr != nil {
			t.Fatal(statErr)
		}
		now := store.FormatTimestamp(time.Now())
		if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: "sym-1", LibraryID: lib.ID, RelPath: "link.jpg", FileName: "link.jpg",
			MediaType: "image", SizeBytes: fi.Size(), Mtime: store.FormatTimestamp(fi.ModTime()),
			CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("创建符号链接失败: %v", err)
	}

	w := New(Options{Conn: conn, RateMBps: 500})
	stats, err := w.RunOnce(ctx)
	if err != nil {
		t.Fatalf("RunOnce 失败: %v", err)
	}
	if stats.Updated != 0 {
		t.Fatalf("过期文件/符号链接不应写入哈希: %+v", stats)
	}
	if _, ok, err := store.GetAssetContentSHA256(ctx, conn, "stale-1"); err != nil || ok {
		t.Fatalf("stale-1 不应落库哈希: ok=%v err=%v", ok, err)
	}
	if symlinkCreated {
		if _, ok, err := store.GetAssetContentSHA256(ctx, conn, "sym-1"); err != nil || ok {
			t.Fatalf("符号链接资产不应落库哈希: ok=%v err=%v", ok, err)
		}
	}
}

func TestWorkerYieldsToBudgetAndStopsCleanly(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	wantHash, _ := writeAssetFile(t, q, lib, "yield-1", "yield.png", []byte("yield-test-payload"))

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
		Budget:            budget,
		RateMBps:          100,
		BootDelay:         0,
		ReconcileInterval: time.Hour,
		DisableDebounce:   true,
	})
	go w.Run(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, ok, err := store.GetAssetContentSHA256(context.Background(), conn, "yield-1")
		if err == nil && ok && got == wantHash {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got, ok, err := store.GetAssetContentSHA256(context.Background(), conn, "yield-1")
	if err != nil || !ok || got != wantHash {
		cancel()
		t.Fatalf("让路结束后应完成补算: got=%q want=%q ok=%v err=%v", got, wantHash, ok, err)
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

func TestWorkerCancelsImmediatelyWhileYielding(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	_, _ = writeAssetFile(t, q, lib, "cancel-1", "cancel.png", []byte("cancel-payload"))

	budget := bgbudget.New(bgbudget.Options{
		BackfillYieldInterval: 5 * time.Second,
		IsThumbBusy:           func() bool { return true },
	})
	w := New(Options{Conn: conn, Budget: budget, RateMBps: 50})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(25 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err := w.RunOnce(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("让路中取消应立即返回 Canceled, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("取消响应过慢: %v", time.Since(start))
	}
}

func TestWorkerDefaultChangeDebounceApplied(t *testing.T) {
	w := New(Options{})
	if w.changeDebounce != defaultChangeDebounce {
		t.Fatalf("生产默认 ChangeDebounce 应回落 %v, got %v", defaultChangeDebounce, w.changeDebounce)
	}
	wOff := New(Options{DisableDebounce: true})
	if wOff.changeDebounce != 0 {
		t.Fatalf("显式 DisableDebounce 应为 0, got %v", wOff.changeDebounce)
	}
}

func TestWorkerProgressReportsCountsAndPercent(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	ctx := context.Background()
	w := New(Options{Conn: conn, RateMBps: 20, DisableDebounce: true})

	empty, err := w.Progress(ctx)
	if err != nil || empty.TotalAssets != 0 || empty.ProgressPercent != 100 || empty.RateMBps != 20 || empty.Running {
		t.Fatalf("空库进度异常: %+v err=%v", empty, err)
	}

	writeAssetFile(t, q, lib, "p-1", "a.jpg", []byte("alpha"))
	writeAssetFile(t, q, lib, "p-2", "b.jpg", []byte("beta"))
	if err := store.SetAssetContentSHA256(ctx, conn, "p-1", "1111111111111111111111111111111111111111111111111111111111111111"); err != nil {
		t.Fatal(err)
	}
	mid, err := w.Progress(ctx)
	if err != nil || mid.TotalAssets != 2 || mid.HashedAssets != 1 || mid.PendingAssets != 1 || mid.ProgressPercent != 50 {
		t.Fatalf("半程进度异常: %+v err=%v", mid, err)
	}
	if _, err := w.RunOnce(ctx); err != nil {
		t.Fatalf("RunOnce 失败: %v", err)
	}
	done, err := w.Progress(ctx)
	if err != nil || done.HashedAssets != 2 || done.PendingAssets != 0 || done.ProgressPercent != 100 || done.Running {
		t.Fatalf("完成进度异常: %+v err=%v", done, err)
	}
}

func TestWorkerProgressCacheTTLAndInvalidation(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := New(Options{
		Conn:             conn,
		RateMBps:         50,
		DisableDebounce:  true,
		ProgressCacheTTL: 15 * time.Second,
		Now:              func() time.Time { return now },
	})

	writeAssetFile(t, q, lib, "pc-1", "pc1.jpg", []byte("one"))
	first, err := w.Progress(ctx)
	if err != nil || first.TotalAssets != 1 || first.PendingAssets != 1 {
		t.Fatalf("首次进度异常: %+v err=%v", first, err)
	}

	// TTL 内数据库新增资产，但未到期且未 Notify，应命中缓存返回旧快照。
	writeAssetFile(t, q, lib, "pc-2", "pc2.jpg", []byte("two"))
	now = now.Add(5 * time.Second)
	cached, err := w.Progress(ctx)
	if err != nil || cached.TotalAssets != 1 {
		t.Fatalf("TTL 内应命中缓存，实际: %+v err=%v", cached, err)
	}

	// Notify 立即失效缓存。
	w.Notify()
	refreshed, err := w.Progress(ctx)
	if err != nil || refreshed.TotalAssets != 2 {
		t.Fatalf("Notify 后应刷新进度，实际: %+v err=%v", refreshed, err)
	}

	// 超过 TTL 后自动刷新。
	writeAssetFile(t, q, lib, "pc-3", "pc3.jpg", []byte("three"))
	now = now.Add(16 * time.Second)
	expired, err := w.Progress(ctx)
	if err != nil || expired.TotalAssets != 3 {
		t.Fatalf("TTL 过期后应刷新进度，实际: %+v err=%v", expired, err)
	}
}

func TestWorkerFailureQuarantineBackoffAndRecovery(t *testing.T) {
	conn, q, lib := openBackfillTestEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	// 注册一个磁盘缺失的资产，首次 RunOnce 触发打开失败并进入退避隔离。
	nowStr := store.FormatTimestamp(now)
	if _, err := q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "missing-1", LibraryID: lib.ID, RelPath: "missing.jpg", FileName: "missing.jpg",
		MediaType: "image", SizeBytes: 12, Mtime: nowStr, CreatedAt: nowStr, UpdatedAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}

	w := New(Options{
		Conn:            conn,
		RateMBps:        100,
		DisableDebounce: true,
		Now:             func() time.Time { return now },
	})
	st1, err := w.RunOnce(ctx)
	if err != nil || st1.Scanned != 1 || st1.Skipped != 1 {
		t.Fatalf("首次失败应扫描并跳过: %+v err=%v", st1, err)
	}
	// 退避窗口内再次 RunOnce：直接跳过，不再触碰磁盘（Scanned==0）。
	now = now.Add(15 * time.Minute)
	st2, err := w.RunOnce(ctx)
	if err != nil || st2.Scanned != 0 || st2.Skipped != 1 {
		t.Fatalf("退避期内应零触盘跳过: %+v err=%v", st2, err)
	}
	// 越过初始 30m 退避窗口后重新尝试；若此时文件已修复则成功补算。
	wantHash, _ := writeAssetFile(t, q, lib, "missing-1", "missing.jpg", []byte("repaired-bytes"))
	now = now.Add(20 * time.Minute)
	st3, err := w.RunOnce(ctx)
	if err != nil || st3.Updated != 1 {
		t.Fatalf("文件修复后应成功补算: %+v err=%v", st3, err)
	}
	got, ok, err := store.GetAssetContentSHA256(ctx, conn, "missing-1")
	if err != nil || !ok || got != wantHash {
		t.Fatalf("修复后哈希不符: got=%q want=%q ok=%v err=%v", got, wantHash, ok, err)
	}
}
