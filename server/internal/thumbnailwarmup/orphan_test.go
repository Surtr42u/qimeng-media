package thumbnailwarmup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/thumbnail"
)

func plantAgedThumb(t *testing.T, path, data string, mod time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func TestEstimateAndReconcileOrphansPaginatesFullLibrary(t *testing.T) {
	const total = pageSize + 5 // 跨越 2 页游标，确保不漏枚举任何一页的有效缓存
	dataDir := t.TempDir()
	gen := thumbnail.NewGenerator(dataDir, nil, thumbnail.Options{Workers: 1})
	t.Cleanup(gen.Close)

	now := time.Now()
	old := now.Add(-30 * time.Minute)
	thumbsDir := filepath.Join(dataDir, "thumbs")

	// 为首尾各建有效缓存，再放一份历史孤儿文件。
	firstRel := gen.StoredRelPath("000001", 101, "2026-12-01T00:00:00.000Z")
	lastID := fmt.Sprintf("%06d", total)
	lastRel := gen.StoredRelPath(lastID, int64(100+total), "2026-12-01T00:00:00.000Z")
	firstPath := filepath.Join(thumbsDir, filepath.FromSlash(firstRel))
	lastPath := filepath.Join(thumbsDir, filepath.FromSlash(lastRel))
	orphanPath := filepath.Join(thumbsDir, "legacy-v4.webp")

	plantAgedThumb(t, firstPath, "keep-first", old)
	plantAgedThumb(t, lastPath, "keep-last", old)
	plantAgedThumb(t, orphanPath, "reclaim-me", old)

	q := candidateFunc(func(_ context.Context, p db.ListThumbnailWarmupPageParams) ([]db.ListThumbnailWarmupPageRow, error) {
		start := 0
		if p.AfterID != "" {
			var err error
			start, err = strconv.Atoi(p.AfterID)
			if err != nil {
				t.Fatal(err)
			}
		}
		var rows []db.ListThumbnailWarmupPageRow
		for i := start + 1; i <= total && len(rows) < int(p.PageSize); i++ {
			rows = append(rows, db.ListThumbnailWarmupPageRow{
				AssetID:   fmt.Sprintf("%06d", i),
				SizeBytes: int64(100 + i),
				Mtime:     "2026-12-01T00:00:00.000Z",
			})
		}
		return rows, nil
	})
	svc := New(q, gen, nil, time.Time{}, nil)
	svc.clock = func() time.Time { return now }

	est, err := svc.EstimateOrphans(context.Background())
	if err != nil {
		t.Fatalf("EstimateOrphans 失败: %v", err)
	}
	if est.OrphanFiles != 1 || est.DeletedFiles != 0 || est.LegacyFlatFiles != 1 {
		t.Fatalf("只读估算结果不符: %+v", est)
	}
	if _, err := os.Stat(orphanPath); err != nil {
		t.Fatalf("EstimateOrphans 不应删文件: %v", err)
	}

	clean, err := svc.ReconcileOrphans(context.Background(), false)
	if err != nil {
		t.Fatalf("ReconcileOrphans 失败: %v", err)
	}
	if clean.DeletedFiles != 1 || clean.DeletedBytes != int64(len("reclaim-me")) {
		t.Fatalf("清理结果不符: %+v", clean)
	}
	for _, keep := range []string{firstPath, lastPath} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("分页有效缓存被误删 %s: %v", keep, err)
		}
	}
	if _, err := os.Stat(orphanPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("孤儿文件未清理: %v", err)
	}
}

func TestReconcileOrphansAbortsOnDBErrorOrCancelZeroDeletion(t *testing.T) {
	for _, mode := range []string{"db-error", "ctx-cancel"} {
		t.Run(mode, func(t *testing.T) {
			dataDir := t.TempDir()
			gen := thumbnail.NewGenerator(dataDir, nil, thumbnail.Options{Workers: 1})
			t.Cleanup(gen.Close)

			old := time.Now().Add(-30 * time.Minute)
			orphanPath := filepath.Join(dataDir, "thumbs", "must-stay-on-error.webp")
			plantAgedThumb(t, orphanPath, "orphan", old)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pages := 0
			q := candidateFunc(func(_ context.Context, _ db.ListThumbnailWarmupPageParams) ([]db.ListThumbnailWarmupPageRow, error) {
				pages++
				if pages == 1 {
					rows := make([]db.ListThumbnailWarmupPageRow, pageSize)
					for i := range rows {
						rows[i] = db.ListThumbnailWarmupPageRow{AssetID: fmt.Sprintf("%06d", i+1), SizeBytes: 1, Mtime: "m"}
					}
					if mode == "ctx-cancel" {
						cancel()
					}
					return rows, nil
				}
				return nil, errors.New("synthetic sqlite error")
			})

			svc := New(q, gen, nil, time.Time{}, nil)
			if _, err := svc.ReconcileOrphans(ctx, false); err == nil {
				t.Fatalf("%s 应返回错误", mode)
			}
			if _, err := os.Stat(orphanPath); err != nil {
				t.Fatalf("%s 中止后严禁删除任何缓存: %v", mode, err)
			}
		})
	}
}

type fakeOrphanThumbs struct {
	fakeThumbs
	calls atomic.Int32
}

func (f *fakeOrphanThumbs) StoredRelPath(id string, sizeBytes int64, mtime string) string {
	return fmt.Sprintf("%s/%d-%s.webp", id, sizeBytes, mtime)
}

func (f *fakeOrphanThumbs) ReconcileOrphans(ctx context.Context, _ map[string]struct{}, _ thumbnail.ReconcileOptions) (thumbnail.ReconcileReport, error) {
	if err := ctx.Err(); err != nil {
		return thumbnail.ReconcileReport{}, err
	}
	f.calls.Add(1)
	return thumbnail.ReconcileReport{}, nil
}

func TestPeriodicOrphanReconcileCooldownAndCleanClose(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	thumbs := &fakeOrphanThumbs{
		fakeThumbs: fakeThumbs{
			has:    func(string, int64, string) bool { return true },
			submit: func(thumbnail.Task) error { return nil },
		},
	}
	q := candidateFunc(func(_ context.Context, _ db.ListThumbnailWarmupPageParams) ([]db.ListThumbnailWarmupPageRow, error) {
		return nil, nil
	})
	svc := New(q, thumbs, nil, time.Time{}, nil)
	svc.orphanInterval = time.Hour
	svc.clock = func() time.Time { return now }

	// 首次全量回填完成立即触发一次孤儿对账（适配 v4→v5 升级回收）。
	svc.reconcile(context.Background())
	if got := thumbs.calls.Load(); got != 1 {
		t.Fatalf("首次全量回填后应触发 1 次孤儿对账，得到 %d", got)
	}
	// 冷却期内再次全量回填不重复扫盘。
	now = now.Add(30 * time.Minute)
	svc.reconcile(context.Background())
	if got := thumbs.calls.Load(); got != 1 {
		t.Fatalf("冷却期内不应重复孤儿对账，得到 %d", got)
	}
	// 越过冷却期但库与缓存均无任何变更：空闲跳过，避免每小时空转扫描 thumbs/。
	now = now.Add(31 * time.Minute)
	svc.reconcile(context.Background())
	if got := thumbs.calls.Load(); got != 1 {
		t.Fatalf("空闲无变更时应跳过孤儿对账，得到 %d", got)
	}
	// 库变更推进 epoch 后越过冷却期即触发第二次对账。
	svc.Notify()
	svc.reconcile(context.Background())
	if got := thumbs.calls.Load(); got != 2 {
		t.Fatalf("库变更且越过冷却期后应触发第 2 次孤儿对账，得到 %d", got)
	}

	// 验证 Run/Wait 随 ctx 取消干净收齐。
	ctx, cancel := context.WithCancel(context.Background())
	go svc.Run(ctx)
	cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), time.Second)
	defer waitCancel()
	if err := svc.Wait(waitCtx); err != nil {
		t.Fatalf("主管未随停机干净退出: %v", err)
	}
}
