// wire.go 是组装层的适配器集合：把业务包的同步实现适配到 httpapi
// 依赖注入的最小接口上。语义差（同步/异步、装配参数）在这一处消化，
// 两边的包互不感知（依赖倒置，见 httpapi.Scanner 注释）。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/hashbackfill"
	"qimeng-media/server/internal/httpapi"
	"qimeng-media/server/internal/phashbackfill"
	"qimeng-media/server/internal/safego"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/sourcematcher"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
)

// activeLibraryScan 记录某库当前异步手动扫描的取消句柄（指针身份用于精确释放）。
type activeLibraryScan struct {
	cancel context.CancelFunc
}

// scannerAdapter 实现 httpapi.Scanner。
type scannerAdapter struct {
	sc  *scanner.Scanner
	q   *db.Queries
	srv *httpapi.Server // FinishScan 终态回调
	log *slog.Logger

	// running 防止同一库并发触发（CAS 集合），同时持有每库手动扫描的 cancel 句柄，
	// 覆盖从 Scan 返回 202 到 scanner.Scan 挂闸门之间的完整窗口。
	mu      sync.Mutex
	running map[string]*activeLibraryScan
}

func newScannerAdapter(sc *scanner.Scanner, q *db.Queries, srv *httpapi.Server, log *slog.Logger) *scannerAdapter {
	return &scannerAdapter{sc: sc, q: q, srv: srv, log: log, running: make(map[string]*activeLibraryScan)}
}

// Scan 触发一次异步全量扫描，立即返回。
func (a *scannerAdapter) Scan(_ context.Context, libraryID string) error {
	scanCtx, cancel := context.WithCancel(context.Background())
	entry := &activeLibraryScan{cancel: cancel}
	a.mu.Lock()
	if _, busy := a.running[libraryID]; busy {
		a.mu.Unlock()
		cancel()
		return httpapi.ErrScanAlreadyRunning
	}
	a.running[libraryID] = entry
	a.mu.Unlock()

	lib, err := a.q.GetLibrary(scanCtx, libraryID)
	if err != nil {
		a.release(libraryID, entry)
		cancel()
		return err
	}

	// 独立 context：请求 ctx 在 202 返回后即取消，扫描必须比请求活得久；
	// 删库/停用库时经 CancelLibraryScan 主动 cancel 提前收尾。
	// safego 兜底 panic：扫描中的意外崩溃不能终止整个服务进程（2026-10-17）。
	safego.Go(a.log, "全量扫描", func() {
		defer cancel()
		_, err := a.sc.Scan(scanCtx, lib)
		a.release(libraryID, entry)
		if errors.Is(err, context.Canceled) {
			a.log.Info("全量扫描已取消", "libraryId", libraryID)
			a.srv.FinishScan(libraryID, false)
			return
		}
		if err != nil {
			a.log.Error("全量扫描失败", "libraryId", libraryID, "err", err)
		}
		a.srv.FinishScan(libraryID, err != nil)
	})
	return nil
}

// CancelLibraryScan 主动取消指定库的在途手动扫描与后台扫描/监听（非阻塞、幂等）。
func (a *scannerAdapter) CancelLibraryScan(libraryID string) {
	a.mu.Lock()
	entry := a.running[libraryID]
	a.mu.Unlock()
	if entry != nil {
		entry.cancel()
	}
	a.sc.CancelLibraryScan(libraryID)
}

func (a *scannerAdapter) release(libraryID string, entry *activeLibraryScan) {
	a.mu.Lock()
	if a.running[libraryID] == entry {
		delete(a.running, libraryID)
	}
	a.mu.Unlock()
}

// EnrichAsset 单资产重富化（同步）：移动/重命名写入路径的伴随调用，
// 快速纯计算+少量写，无需异步化。
func (a *scannerAdapter) EnrichAsset(ctx context.Context, libraryID, assetID string) error {
	return a.sc.EnrichAsset(ctx, libraryID, assetID)
}

// UpdateCustomSources 运行期替换自定义出处（同步，纯内存操作）。
func (a *scannerAdapter) UpdateCustomSources(ctx context.Context, names []string) error {
	a.sc.UpdateCustomSources(ctx, names)
	return nil
}

// UpdateCustomGroups 运行期替换自定义出处组（同步，纯内存操作，ADR-0033）。
func (a *scannerAdapter) UpdateCustomGroups(ctx context.Context, groups []sourcematcher.SourceGroup) error {
	a.sc.UpdateCustomGroups(ctx, groups)
	return nil
}

// UpdateStopWords 运行期替换停用词追加层（同步，纯内存操作，ADR-0033）。
func (a *scannerAdapter) UpdateStopWords(ctx context.Context, words []string) error {
	a.sc.UpdateStopWords(ctx, words)
	return nil
}

// RecomputeEnrichment 单库存量富化重算（同步调用、扫描器内部并发跑）：
// PUT /sources/custom 的伴随任务，由 httpapi 侧起 goroutine 逐库调用。
func (a *scannerAdapter) RecomputeEnrichment(ctx context.Context, libraryID string) error {
	return a.sc.RecomputeEnrichment(ctx, libraryID)
}

// sysStatusAdapter 把 sysmon.Collector 适配成 httpapi.Deps.SysStatus 闭包。
//
// 挂载点每次快照现查库表（DataDir + 全部库根）：库增删后磁盘面板自动
// 跟随，无需重启或注册回调；快照频率 = 面板轮询频率（秒级），单表查询
// 无性能顾虑。查库失败降级为只报 DataDir、错误并入聚合返回——面板部分
// 可用优于整体 500（与 sysmon.Snapshot 同一错误哲学）。
type sysStatusAdapter struct {
	collector *sysmon.Collector
	q         *db.Queries
	dataDir   string
	version   string
}

func newSysStatusAdapter(c *sysmon.Collector, q *db.Queries, dataDir, version string) *sysStatusAdapter {
	return &sysStatusAdapter{collector: c, q: q, dataDir: dataDir, version: version}
}

// snapshot 采集一次系统快照。CPUInterval=0：与上次调用差分（面板 3s
// 轮询即得 3s 窗口均值），首调返回 0 由前端渲染"采样中"。
func (a *sysStatusAdapter) snapshot(ctx context.Context) (sysmon.SystemStatus, error) {
	mounts := []string{a.dataDir}
	var libsErr error
	if libs, err := a.q.ListLibraries(ctx); err != nil {
		libsErr = fmt.Errorf("查询库挂载点: %w", err)
	} else {
		for _, l := range libs {
			mounts = append(mounts, l.RootPath)
		}
	}
	st, snapErr := a.collector.Snapshot(ctx, sysmon.Options{
		Mounts:  mounts,
		Version: a.version,
	})
	return st, errors.Join(libsErr, snapErr)
}

// subscribeHashBackfillWake 监听库变更事件并唤醒存量 SHA-256 补算 Worker（忽略纯元数据补齐），
// 总线关闭时协程自动退出。
func subscribeHashBackfillWake(bus *events.Bus, worker *hashbackfill.Worker, logger *slog.Logger) {
	if bus == nil || worker == nil {
		return
	}
	sub, err := bus.Subscribe(events.TopicLibraryChanged)
	if err != nil {
		logger.Warn("订阅存量 SHA-256 补算唤醒事件失败（仅依赖周期兜底）", "err", err)
		return
	}
	safego.Go(logger, "SHA-256 补算唤醒订阅", func() {
		for event := range sub.C {
			if event.LibraryChange != nil && event.LibraryChange.MetadataOnly {
				continue
			}
			worker.Notify()
		}
	})
}

// subscribePhashBackfillWake 监听库变更与缩略图进度事件并防抖唤醒感知哈希补算 Worker
// （忽略纯尺寸补齐事件），总线关闭时协程自动退出。
func subscribePhashBackfillWake(bus *events.Bus, worker *phashbackfill.Worker, logger *slog.Logger) {
	if bus == nil || worker == nil {
		return
	}
	sub, err := bus.Subscribe(events.TopicLibraryChanged, events.TopicThumbnailProgress)
	if err != nil {
		logger.Warn("订阅感知哈希补算唤醒事件失败（仅依赖周期兜底）", "err", err)
		return
	}
	safego.Go(logger, "感知哈希补算唤醒订阅", func() {
		for event := range sub.C {
			if event.Topic == events.TopicLibraryChanged && event.LibraryChange != nil && event.LibraryChange.MetadataOnly {
				continue
			}
			worker.Notify()
		}
	})
}
