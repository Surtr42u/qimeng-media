package scanner

import (
	"context"
	"sync"
	"sync/atomic"
)

// libraryGate 单库的并发闸门（ARCHITECTURE §5「扫描器独立后台任务」的落地件）。
// 两个入口共用一把互斥锁，但对全量扫描提供 CAS 非阻塞入口：
//
//   - Scan（全量）：busy.CAS(idle→scanning) 抢不到立刻 ErrAlreadyScanning
//     （防重入是任务规格：同一库扫描进行中再触发必须立刻返回，不能排队——
//     轮询 ticker 与 Watch 触发若排队会积压出一串无用扫描）；
//   - updateKnownFile（Watch 增量单文件）：TryLock 失败即转入可取消的整库
//     对账；不让监听关闭/换根阻塞在手动扫描持有的 Mutex 上（watch_update.go）。
//
// 二者互斥的根因：移动合并依赖"扫描周期差集"的完整视野，增量 upsert 与
// 全量扫描并发写库会让差集计算看到中间态（如合并中途的新旧双记录）。
type libraryGate struct {
	busy atomic.Bool // 全量扫描非阻塞入口
	mu   sync.Mutex  // 全量扫描与增量处理的互斥（含等待语义）

	// cancelMu 仅保护在途取消句柄的指针读写（纳秒级，绝不跨越 I/O），
	// 使 CancelLibraryScan 不必等待 mu 即可立即取消该库在途扫描/监听。
	cancelMu    sync.Mutex
	scanGen     uint64
	scanCancel  context.CancelFunc
	watchGen    uint64
	watchCancel context.CancelFunc
}

// gate 取（或建）某库的闸门。sync.Map 而非锁+map：Scan 是热路径上的
// 只读访问，LoadOrStore 无锁快路径。
func (s *Scanner) gate(libraryID string) *libraryGate {
	v, _ := s.gates.LoadOrStore(libraryID, &libraryGate{})
	return v.(*libraryGate)
}

// beginScan 全量扫描的非阻塞入口：抢不到返回 false（→ ErrAlreadyScanning）。
func (g *libraryGate) beginScan() bool {
	if !g.busy.CompareAndSwap(false, true) {
		return false
	}
	g.mu.Lock()
	return true
}

// endScan 释放闸门（必须与成功 beginScan 配对，defer 调用）。
func (g *libraryGate) endScan() {
	g.mu.Unlock()
	g.busy.Store(false)
}

// CancelLibraryScan 主动取消指定库的在途全量扫描与动态监听（删库或停用库时调用）。
//
// 线程安全、幂等、立即返回且绝不获取 libraryGate.mu（不阻塞 HTTP 请求），
// 仅作用于目标 libraryID，不影响其他正常库的在途扫描或监听。
func (s *Scanner) CancelLibraryScan(libraryID string) {
	if libraryID == "" {
		return
	}
	v, ok := s.gates.Load(libraryID)
	if !ok {
		return
	}
	v.(*libraryGate).cancelActive()
}

func (g *libraryGate) setScanCancel(cancel context.CancelFunc) uint64 {
	g.cancelMu.Lock()
	defer g.cancelMu.Unlock()
	g.scanGen++
	g.scanCancel = cancel
	return g.scanGen
}

func (g *libraryGate) clearScanCancel(gen uint64) {
	g.cancelMu.Lock()
	defer g.cancelMu.Unlock()
	if g.scanGen == gen {
		g.scanCancel = nil
	}
}

func (g *libraryGate) setWatchCancel(cancel context.CancelFunc) uint64 {
	g.cancelMu.Lock()
	defer g.cancelMu.Unlock()
	g.watchGen++
	g.watchCancel = cancel
	return g.watchGen
}

func (g *libraryGate) clearWatchCancel(gen uint64) {
	g.cancelMu.Lock()
	defer g.cancelMu.Unlock()
	if g.watchGen == gen {
		g.watchCancel = nil
	}
}

func (g *libraryGate) cancelActive() {
	g.cancelMu.Lock()
	scanCancel := g.scanCancel
	watchCancel := g.watchCancel
	g.cancelMu.Unlock()
	if scanCancel != nil {
		scanCancel()
	}
	if watchCancel != nil {
		watchCancel()
	}
}
