package scanner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"

	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/thumbnail"
)

func TestCancelLibraryScanCancelsTargetOnly(t *testing.T) {
	ctx := context.Background()
	startedA := make(chan struct{})
	startedB := make(chan struct{})
	releaseB := make(chan struct{})
	var onceA, onceB sync.Once

	e := newTestEnv(t, func(probeCtx context.Context, path string) (*thumbnail.ProbeResult, error) {
		switch filepath.Base(path) {
		case "a.mp4":
			onceA.Do(func() { close(startedA) })
			<-probeCtx.Done()
			return nil, probeCtx.Err()
		case "b.mp4":
			onceB.Do(func() { close(startedB) })
			select {
			case <-releaseB:
				return &thumbnail.ProbeResult{Duration: time.Second, Width: 1280, Height: 720}, nil
			case <-probeCtx.Done():
				return nil, probeCtx.Err()
			}
		default:
			return &thumbnail.ProbeResult{Duration: time.Second, Width: 640, Height: 360}, nil
		}
	})

	if err := e.q.UpsertSetting(ctx, db.UpsertSettingParams{
		Key: "client_config", Value: `{"scan":{"workers":2}}`, UpdatedAt: e.lib.CreatedAt,
	}); err != nil {
		t.Fatal(err)
	}
	libB, err := e.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: "lib-cancel-b", Name: "正常库B", RootPath: t.TempDir(),
		Kind: LibraryKindNormal, CreatedAt: e.lib.CreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.writeFile(t, "a.mp4", 64)
	envB := *e
	envB.lib = libB
	envB.writeFile(t, "b.mp4", 64)

	errACh := make(chan error, 1)
	go func() {
		_, err := e.s.Scan(ctx, e.lib)
		errACh <- err
	}()
	type scanOut struct {
		res ScanResult
		err error
	}
	outBCh := make(chan scanOut, 1)
	go func() {
		res, err := e.s.Scan(ctx, libB)
		outBCh <- scanOut{res: res, err: err}
	}()

	waitSignal(t, startedA, "库A扫描未进入探测")
	waitSignal(t, startedB, "库B扫描未进入探测")

	// 幂等与空/未知库ID防御：绝不阻塞、不误伤其他库。
	e.s.CancelLibraryScan("")
	e.s.CancelLibraryScan("non-existent-library")
	e.s.CancelLibraryScan(e.lib.ID)
	e.s.CancelLibraryScan(e.lib.ID)

	select {
	case errA := <-errACh:
		if !errors.Is(errA, context.Canceled) {
			t.Fatalf("库A取消后期望 context.Canceled，实际: %v", errA)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("库A扫描未在取消后及时收尾")
	}

	select {
	case out := <-outBCh:
		t.Fatalf("库B不应受库A取消影响而提前退出: %+v", out)
	default:
	}

	close(releaseB)
	select {
	case out := <-outBCh:
		if out.err != nil {
			t.Fatalf("库B扫描期望成功，实际失败: %v", out.err)
		}
		if out.res.Added != 1 {
			t.Fatalf("库B期望新增 1 条资产，实际 %d", out.res.Added)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("库B扫描未在放行后完成")
	}
}

func TestCancelLibraryScanUnblocksAdmissionWait(t *testing.T) {
	ctx := context.Background()
	startedA := make(chan struct{})
	releaseA := make(chan struct{})
	var onceA sync.Once

	e := newTestEnv(t, func(probeCtx context.Context, _ string) (*thumbnail.ProbeResult, error) {
		onceA.Do(func() { close(startedA) })
		select {
		case <-releaseA:
			return &thumbnail.ProbeResult{Duration: time.Second, Width: 640, Height: 360}, nil
		case <-probeCtx.Done():
			return nil, probeCtx.Err()
		}
	})
	if err := e.q.UpsertSetting(ctx, db.UpsertSettingParams{
		Key: "client_config", Value: `{"scan":{"workers":1}}`, UpdatedAt: e.lib.CreatedAt,
	}); err != nil {
		t.Fatal(err)
	}
	libB, err := e.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: "lib-wait-b", Name: "排队库B", RootPath: t.TempDir(),
		Kind: LibraryKindNormal, CreatedAt: e.lib.CreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.writeFile(t, "a.mp4", 64)

	errACh := make(chan error, 1)
	go func() {
		_, err := e.s.Scan(ctx, e.lib)
		errACh <- err
	}()
	waitSignal(t, startedA, "库A未占用单扫描槽")

	errBCh := make(chan error, 1)
	go func() {
		_, err := e.s.Scan(ctx, libB)
		errBCh <- err
	}()

	eventually(t, 2*time.Second, "库B未登记在途扫描取消句柄", func() bool {
		v, ok := e.s.gates.Load(libB.ID)
		if !ok {
			return false
		}
		g := v.(*libraryGate)
		g.cancelMu.Lock()
		defer g.cancelMu.Unlock()
		return g.scanCancel != nil
	})

	e.s.CancelLibraryScan(libB.ID)
	select {
	case errB := <-errBCh:
		if !errors.Is(errB, context.Canceled) {
			t.Fatalf("排队中的库B取消后期望 context.Canceled，实际: %v", errB)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("排队中的库B未在取消后退出")
	}

	close(releaseA)
	select {
	case errA := <-errACh:
		if errA != nil {
			t.Fatalf("库A不应受库B取消影响，实际: %v", errA)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("库A放行后未完成")
	}
}

func TestDisabledLibrarySkippedByBackgroundAndCancelWatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	e := newTestEnv(t, newProbeStub(nil, nil).call)
	disabledLib, err := e.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: "lib-disabled-bg", Name: "已停用库", RootPath: t.TempDir(),
		Kind: LibraryKindNormal, CreatedAt: e.lib.CreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetLibraryEnabled(ctx, db.SetLibraryEnabledParams{Enabled: 0, ID: disabledLib.ID}); err != nil {
		t.Fatal(err)
	}
	disabledLib, err = e.q.GetLibrary(ctx, disabledLib.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.writeFile(t, "enabled.jpg", 32)
	disabledEnv := *e
	disabledEnv.lib = disabledLib
	disabledEnv.writeFile(t, "disabled.jpg", 32)

	if err := e.s.pollLibraries(ctx, []db.Library{e.lib, disabledLib}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: e.lib.ID, RelPath: "enabled.jpg"}); err != nil {
		t.Fatalf("启用库应完成轮询入库: %v", err)
	}
	if assets, err := e.q.ListAssetsByLibrary(ctx, disabledLib.ID); err != nil || len(assets) != 0 {
		t.Fatalf("停用库应跳过后台轮询，实际资产数=%d err=%v", len(assets), err)
	}

	workers, workerCtx := errgroup.WithContext(ctx)
	active := make(map[string]*activeWatch)
	t.Cleanup(func() {
		cancel()
		for _, w := range active {
			w.cancel()
		}
		_ = workers.Wait()
	})
	e.s.syncWatches(workerCtx, workers, active, []db.Library{e.lib, disabledLib}, newWatchHealth())
	if _, watched := active[disabledLib.ID]; watched {
		t.Fatal("停用库不应注册目录监听")
	}
	watchEnabled, ok := active[e.lib.ID]
	if !ok {
		t.Fatal("启用库应注册目录监听")
	}
	e.s.CancelLibraryScan(e.lib.ID)
	select {
	case <-watchEnabled.done:
	case <-time.After(3 * time.Second):
		t.Fatal("CancelLibraryScan 应立即终止目标库动态监听")
	}
}

func waitSignal(t *testing.T, ch <-chan struct{}, msg string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal(strings.TrimSpace(msg))
	}
}
