package thumbnail

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func plantDatedFile(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	writeTestFile(t, path, content)
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("回拨文件时间失败 %s: %v", path, err)
	}
}

func TestReconcileOrphansDryRunZeroMutation(t *testing.T) {
	g := bareGenerator(t, int(SizeDefault))
	now := time.Now()
	old := now.Add(-20 * time.Minute)
	thumbsDir := filepath.Join(g.dataDir, thumbsDirName)

	validRel := g.StoredRelPath("asset-valid", 100, "2026-12-01T00:00:00.000Z")
	validPath := filepath.Join(thumbsDir, filepath.FromSlash(validRel))
	flatPath := filepath.Join(thumbsDir, "legacy-flat.webp")
	stalePath := filepath.Join(thumbsDir, "dead-asset-dir", "stale.webp")
	freshPath := filepath.Join(thumbsDir, "fresh-dir", "just-written.webp")

	plantDatedFile(t, validPath, "valid-v5", old)
	plantDatedFile(t, flatPath, "legacy-flat-bytes", old)
	plantDatedFile(t, stalePath, "stale-bytes", old)
	plantDatedFile(t, freshPath, "fresh-bytes", now.Add(-time.Minute))

	validSet := map[string]struct{}{validRel: {}}
	report, err := g.ReconcileOrphans(context.Background(), validSet, ReconcileOptions{
		DryRun:     true,
		SnapshotAt: now,
	})
	if err != nil {
		t.Fatalf("DryRun 对账失败: %v", err)
	}
	wantOrphanBytes := int64(len("legacy-flat-bytes") + len("stale-bytes"))
	if report.ScannedFiles != 4 || report.OrphanFiles != 2 || report.OrphanBytes != wantOrphanBytes ||
		report.LegacyFlatFiles != 1 || report.SkippedFreshFiles != 1 ||
		report.DeletedFiles != 0 || report.DeletedBytes != 0 || report.EmptyDirsRemoved != 0 {
		t.Fatalf("DryRun 报告不符: %+v", report)
	}
	// 只读估算绝不得删除任何文件。
	for _, p := range []string{validPath, flatPath, stalePath, freshPath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("DryRun 意外改动文件 %s: %v", p, err)
		}
	}
}

func TestReconcileOrphansCleansLegacyAndStaleKeepsValid(t *testing.T) {
	g := bareGenerator(t, int(SizeDefault))
	now := time.Now()
	old := now.Add(-30 * time.Minute)
	thumbsDir := filepath.Join(g.dataDir, thumbsDirName)

	validRel := g.StoredRelPath("asset-1", 42, "2026-12-01T00:00:00.000Z")
	validPath := filepath.Join(thumbsDir, filepath.FromSlash(validRel))
	validDir := filepath.Dir(validPath)

	flatWebP := filepath.Join(thumbsDir, "v1-flat.webp")
	flatJPG := filepath.Join(thumbsDir, "v1-flat.jpg")
	legacyShard := filepath.Join(thumbsDir, "ab", "ab123456.webp")
	staleInValidDir := filepath.Join(validDir, "old-version.webp")
	deletedAssetFile := filepath.Join(thumbsDir, "v4-deleted-asset", "old.webp")
	staleTmp := filepath.Join(thumbsDir, "v4-deleted-asset", ".qimeng-crash.webp")
	staleDotTmp := filepath.Join(validDir, "orphan.tmp")
	freshOrphan := filepath.Join(thumbsDir, "newly-ingested", "new.webp")
	oldEmptyDir := filepath.Join(thumbsDir, "old-empty")

	plantDatedFile(t, validPath, "keep-me", old)
	plantDatedFile(t, flatWebP, "flat1", old)
	plantDatedFile(t, flatJPG, "flat2", old)
	plantDatedFile(t, legacyShard, "shard", old)
	plantDatedFile(t, staleInValidDir, "stale-ver", old)
	plantDatedFile(t, deletedAssetFile, "deleted-asset", old)
	plantDatedFile(t, staleTmp, "crash-tmp", old)
	plantDatedFile(t, staleDotTmp, "dot-tmp", old)
	plantDatedFile(t, freshOrphan, "fresh", now.Add(-time.Minute))
	if err := os.MkdirAll(oldEmptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldEmptyDir, old, old); err != nil {
		t.Fatal(err)
	}

	report, err := g.ReconcileOrphans(context.Background(), map[string]struct{}{validRel: {}}, ReconcileOptions{
		DryRun:     false,
		SnapshotAt: now,
	})
	if err != nil {
		t.Fatalf("清理对账失败: %v", err)
	}
	if report.OrphanFiles != 7 || report.DeletedFiles != 7 || report.LegacyFlatFiles != 2 ||
		report.SkippedFreshFiles != 1 || report.EmptyDirsRemoved != 3 {
		t.Fatalf("清理报告不符: %+v", report)
	}
	// 有效 v5 缓存与宽限窗内新鲜文件必须 100% 保留。
	for _, keep := range []string{validPath, freshOrphan} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("有效或新鲜缓存被误删 %s: %v", keep, err)
		}
	}
	// 全部孤儿文件与变空孤儿目录必须移除。
	for _, gone := range []string{
		flatWebP, flatJPG, legacyShard, staleInValidDir, deletedAssetFile,
		staleTmp, staleDotTmp, filepath.Dir(legacyShard), filepath.Dir(deletedAssetFile), oldEmptyDir,
	} {
		if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("孤儿文件或空目录未清理 %s (err=%v)", gone, err)
		}
	}
}

func TestReconcileOrphansSkipsActiveLeaseAndConcurrentRace(t *testing.T) {
	g := bareGenerator(t, int(SizeDefault))
	g.initLifecycle()
	defer g.Close()

	now := time.Now()
	old := now.Add(-20 * time.Minute)
	activeDst := g.thumbDst("asset-active", SizeDefault, g.RepresentationVersion(10, "2026-12-01T00:00:00.000Z"))
	activeTmp := filepath.Join(filepath.Dir(activeDst), ".qimeng-inflight.webp")
	plantDatedFile(t, activeDst, "inflight-target", old)
	plantDatedFile(t, activeTmp, "inflight-tmp", old)

	// 持有在途租约时，即便 MinAge<0（零宽限窗）也必须保护在途目标及同目录临时写入件。
	lease, err := g.budget.acquire(context.Background(), []string{activeDst}, false)
	if err != nil {
		t.Fatal(err)
	}
	report, err := g.ReconcileOrphans(context.Background(), map[string]struct{}{}, ReconcileOptions{
		DryRun:     false,
		SnapshotAt: now,
		MinAge:     -1,
	})
	lease.release()
	if err != nil {
		t.Fatalf("在途租约避让对账失败: %v", err)
	}
	if report.SkippedActiveFiles != 2 || report.DeletedFiles != 0 {
		t.Fatalf("在途租约未生效: %+v", report)
	}
	for _, p := range []string{activeDst, activeTmp} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("在途目标或临时件被误删 %s: %v", p, err)
		}
	}

	// 并发竞态回归（-race）：生成侧持续申请租约并落盘新文件，对账侧持续扫描清理旧孤儿。
	const workers = 20
	var createdPaths sync.Map
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range workers {
			id := fmt.Sprintf("race-asset-%d", i)
			dst := g.thumbDst(id, SizeDefault, g.RepresentationVersion(int64(i+1), "2026-12-01T00:00:00.000Z"))
			l, err := g.budget.acquire(context.Background(), []string{dst}, true)
			if err != nil {
				t.Errorf("并发申请租约失败: %v", err)
				return
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				l.release()
				t.Errorf("建并发缓存目录失败: %v", err)
				return
			}
			if err := os.WriteFile(dst, []byte("fresh-generated"), 0o600); err != nil {
				l.release()
				t.Errorf("写并发缓存失败: %v", err)
				return
			}
			createdPaths.Store(dst, struct{}{})
			l.release()
		}
	}()
	go func() {
		defer wg.Done()
		thumbsDir := filepath.Join(g.dataDir, thumbsDirName)
		if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
			t.Errorf("建 thumbs 目录失败: %v", err)
			return
		}
		for i := range 10 {
			stale := filepath.Join(thumbsDir, fmt.Sprintf("orphan-%d.webp", i))
			if err := os.WriteFile(stale, []byte("old-orphan"), 0o600); err != nil {
				t.Errorf("写测试孤儿失败: %v", err)
				return
			}
			if err := os.Chtimes(stale, old, old); err != nil {
				t.Errorf("回拨测试孤儿时间失败: %v", err)
				return
			}
			if _, err := g.ReconcileOrphans(context.Background(), map[string]struct{}{}, ReconcileOptions{
				DryRun:     false,
				SnapshotAt: now,
			}); err != nil {
				t.Errorf("并发对账失败: %v", err)
				return
			}
		}
	}()
	wg.Wait()

	createdPaths.Range(func(key, _ any) bool {
		p := key.(string)
		if _, err := os.Stat(p); err != nil {
			t.Errorf("并发生成的新鲜缩略图被误删 %s: %v", p, err)
		}
		return true
	})
}

func TestReconcileOrphansIgnoresSymlinksOutsideRoot(t *testing.T) {
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "original-photo.jpg")
	outsideSubDir := filepath.Join(outsideDir, "album")
	outsideSubFile := filepath.Join(outsideSubDir, "keep.webp")
	old := time.Now().Add(-30 * time.Minute)
	plantDatedFile(t, outsideFile, "precious-original", old)
	plantDatedFile(t, outsideSubFile, "precious-sub", old)

	g := bareGenerator(t, int(SizeDefault))
	thumbsDir := filepath.Join(g.dataDir, thumbsDirName)
	if err := os.MkdirAll(thumbsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fileLink := filepath.Join(thumbsDir, "escape-file.webp")
	dirLink := filepath.Join(thumbsDir, "escape-dir")
	if err := os.Symlink(outsideFile, fileLink); err != nil {
		t.Skipf("当前环境不支持创建符号链接，跳过链接回归: %v", err)
	}
	if err := os.Symlink(outsideSubDir, dirLink); err != nil {
		t.Skipf("当前环境不支持创建目录符号链接，跳过链接回归: %v", err)
	}

	report, err := g.ReconcileOrphans(context.Background(), map[string]struct{}{}, ReconcileOptions{
		DryRun:     false,
		SnapshotAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("含符号链接的对账不应报错: %v", err)
	}
	if report.DeletedFiles != 0 {
		t.Fatalf("符号链接不应触发任何删除: %+v", report)
	}
	if raw, err := os.ReadFile(outsideFile); err != nil || string(raw) != "precious-original" {
		t.Fatalf("外部原件受损: %q err=%v", raw, err)
	}
	if raw, err := os.ReadFile(outsideSubFile); err != nil || string(raw) != "precious-sub" {
		t.Fatalf("外部子目录文件受损: %q err=%v", raw, err)
	}

	// thumbs 根本身为符号链接时必须直接拒绝且零触碰外部目录。
	badGen := bareGenerator(t, int(SizeDefault))
	if err := os.Symlink(outsideSubDir, filepath.Join(badGen.dataDir, thumbsDirName)); err != nil {
		t.Skipf("当前环境不支持创建目录符号链接: %v", err)
	}
	if _, err := badGen.ReconcileOrphans(context.Background(), map[string]struct{}{}, ReconcileOptions{}); err == nil {
		t.Fatal("thumbs 根为符号链接时必须拒绝")
	}
	if _, err := os.Stat(outsideSubFile); err != nil {
		t.Fatalf("拒绝符号链接根后外部文件受损: %v", err)
	}
}

func TestReconcileOrphansRespectsMaxDepth(t *testing.T) {
	g := bareGenerator(t, int(SizeDefault))
	now := time.Now()
	old := now.Add(-30 * time.Minute)
	thumbsDir := filepath.Join(g.dataDir, thumbsDirName)

	// 超出 reconcileMaxDepth(2) 的异常深层目录（d1/d2/d3/deep.webp）必须跳过并完整保留，
	// 而同目录下的合法 1 层孤儿文件仍被正常清理。
	deepFile := filepath.Join(thumbsDir, "d1", "d2", "d3", "deep.webp")
	shallowOrphan := filepath.Join(thumbsDir, "ab", "shallow.webp")
	plantDatedFile(t, deepFile, "unexpected-deep", old)
	plantDatedFile(t, shallowOrphan, "shallow-orphan", old)

	report, err := g.ReconcileOrphans(context.Background(), map[string]struct{}{}, ReconcileOptions{
		DryRun:     false,
		SnapshotAt: now,
	})
	if err != nil {
		t.Fatalf("超深目录保护对账失败: %v", err)
	}
	if report.DeletedFiles != 1 || report.EmptyDirsRemoved != 1 {
		t.Fatalf("期望仅删 1 个浅层孤儿与 1 个浅层空目录，实际: %+v", report)
	}
	if _, err := os.Stat(deepFile); err != nil {
		t.Fatalf("超深目录内文件被误删: %v", err)
	}
	if _, err := os.Stat(shallowOrphan); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("浅层孤儿未被清理: %v", err)
	}
}
