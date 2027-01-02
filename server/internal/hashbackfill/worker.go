package hashbackfill

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
)

const (
	// pageSize 是单次游标查询上限（与 thumbnailwarmup 同口径，有界内存）。
	pageSize = 256
	// defaultReconcileInterval 是周期兜底间隔，覆盖外部变更或先前暂不可用文件的重算。
	defaultReconcileInterval = 15 * time.Minute
	// defaultChangeDebounce 合并突发 library.changed 唤醒，避免高频触发空扫。
	defaultChangeDebounce = 5 * time.Second

	// 损坏/不可读文件隔离退避参数：按 (assetID, sizeBytes, mtime) 指数退避（30m→24h），
	// 避免永久坏文件每 15 分钟唤醒机械盘；文件被替换或修改后自动脱离隔离。
	maxFailureQuarantineEntries = 4096
	initialFailureBackoff       = 30 * time.Minute
	maxFailureBackoff           = 24 * time.Hour
)

type failureKey struct {
	assetID   string
	sizeBytes int64
	mtime     string
}

type failureState struct {
	failures  int
	nextRetry time.Time
}

type failureQuarantine struct {
	mu      sync.Mutex
	entries map[failureKey]failureState
}

func newFailureQuarantine() *failureQuarantine {
	return &failureQuarantine{entries: make(map[failureKey]failureState)}
}

func (q *failureQuarantine) isQuarantined(key failureKey, now time.Time) bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	st, ok := q.entries[key]
	if !ok {
		return false
	}
	return now.Before(st.nextRetry)
}

func (q *failureQuarantine) recordFailure(key failureKey, now time.Time) {
	if q == nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	st := q.entries[key]
	st.failures++
	backoff := initialFailureBackoff
	for i := 1; i < st.failures && backoff < maxFailureBackoff; i++ {
		backoff *= 2
	}
	if backoff > maxFailureBackoff {
		backoff = maxFailureBackoff
	}
	st.nextRetry = now.Add(backoff)
	if _, exists := q.entries[key]; !exists && len(q.entries) >= maxFailureQuarantineEntries {
		for k, v := range q.entries {
			if !now.Before(v.nextRetry) {
				delete(q.entries, k)
			}
		}
		if len(q.entries) >= maxFailureQuarantineEntries {
			var oldestKey failureKey
			var oldestTime time.Time
			first := true
			for k, v := range q.entries {
				if first || v.nextRetry.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.nextRetry
					first = false
				}
			}
			delete(q.entries, oldestKey)
		}
	}
	q.entries[key] = st
}

func (q *failureQuarantine) clear(key failureKey) {
	if q == nil {
		return
	}
	q.mu.Lock()
	delete(q.entries, key)
	q.mu.Unlock()
}

// Options 配置存量 SHA-256 补算 Worker。
type Options struct {
	Conn              *sql.DB
	Budget            *bgbudget.Budget
	RateMBps          int
	BootDelay         time.Duration
	ReconcileInterval time.Duration
	ChangeDebounce    time.Duration
	// DisableDebounce 仅用于单测显式关闭变更防抖；生产默认保持 false，
	// 使 ChangeDebounce 零值自动回落 defaultChangeDebounce（5s）。
	DisableDebounce bool
	// ProgressCacheTTL 控制 Progress 查询的内存短缓存 TTL；0 表示每次实时查询（默认与测试用）。
	ProgressCacheTTL time.Duration
	Now              func() time.Time
	Logger           *slog.Logger
}

// Stats 汇总单轮补算的处理计数。
type Stats struct {
	Scanned int
	Updated int
	Skipped int
}

// Progress 汇总存量内容指纹（SHA-256）后台补算的实时进度（Phase 5 P5-3）。
type Progress struct {
	TotalAssets     int64
	HashedAssets    int64
	PendingAssets   int64
	ProgressPercent float64
	Running         bool
	RateMBps        int
}

type cachedProgress struct {
	value Progress
	at    time.Time
}

// Worker 执行 P2 单并发限速 SHA-256 补算；经 New 构造，由组合根启动一次并在停机时 Wait 收敛。
type Worker struct {
	conn              *sql.DB
	budget            *bgbudget.Budget
	rateMBps          int
	rateBytesPerSec   int64
	bootDelay         time.Duration
	reconcileInterval time.Duration
	changeDebounce    time.Duration
	progressCacheTTL  time.Duration
	now               func() time.Time
	logger            *slog.Logger
	failures          *failureQuarantine

	running atomic.Bool
	runMu   sync.Mutex
	cacheMu sync.Mutex
	cache   *cachedProgress
	wake    chan struct{}
	done    chan struct{}
}

// New 构造存量 SHA-256 补算 Worker。
func New(opts Options) *Worker {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ReconcileInterval <= 0 {
		opts.ReconcileInterval = defaultReconcileInterval
	}
	debounce := opts.ChangeDebounce
	if opts.DisableDebounce {
		debounce = 0
	} else if debounce <= 0 {
		debounce = defaultChangeDebounce
	}
	rateMBps := opts.RateMBps
	if rateMBps < 0 {
		rateMBps = 0
	}
	return &Worker{
		conn:              opts.Conn,
		budget:            opts.Budget,
		rateMBps:          rateMBps,
		rateBytesPerSec:   bgbudget.RateBytesPerSec(rateMBps),
		bootDelay:         opts.BootDelay,
		reconcileInterval: opts.ReconcileInterval,
		changeDebounce:    debounce,
		progressCacheTTL:  opts.ProgressCacheTTL,
		now:               opts.Now,
		logger:            opts.Logger,
		failures:          newFailureQuarantine(),
		wake:              make(chan struct{}, 1),
		done:              make(chan struct{}),
	}
}

// Notify 唤醒补算循环处理新增或重置的缺哈希资产（非阻塞、合并突发），并失效进度缓存。
func (w *Worker) Notify() {
	if w == nil {
		return
	}
	w.invalidateProgressCache()
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run 启动单并发后台补算循环，直至 ctx 取消并干净退出。
func (w *Worker) Run(ctx context.Context) {
	defer close(w.done)
	if w.conn == nil {
		return
	}
	if !waitContext(ctx, w.bootDelay) {
		return
	}
	w.drainWake()
	w.runRound(ctx)

	timer := time.NewTimer(w.reconcileInterval)
	defer timer.Stop()
	for {
		full := false
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
			if !waitContext(ctx, w.changeDebounce) {
				return
			}
		case <-timer.C:
			full = true
		}
		w.drainWake()
		w.runRound(ctx)
		if full {
			timer.Reset(w.reconcileInterval)
		}
	}
}

// Wait 在进程停机取消 ctx 后等待补算循环退出，避免关库后仍在写数据库。
func (w *Worker) Wait(ctx context.Context) error {
	if w == nil {
		return nil
	}
	select {
	case <-w.done:
		return nil
	default:
	}
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *Worker) runRound(ctx context.Context) {
	start := time.Now()
	stats, err := w.RunOnce(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.logger.Warn("存量 SHA-256 补算失败，将在下轮重试", "err", err)
		}
		return
	}
	if stats.Updated > 0 {
		w.logger.Info("存量 SHA-256 补算完成",
			"scanned", stats.Scanned, "updated", stats.Updated,
			"skipped", stats.Skipped, "elapsedMs", time.Since(start).Milliseconds())
	}
}

// RunOnce 执行一轮完整的游标分页补算（严格单并发），供调度循环与测试直接调用。
func (w *Worker) RunOnce(ctx context.Context) (Stats, error) {
	if w.conn == nil {
		return Stats{}, errors.New("hashbackfill: 数据库连接为空")
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.running.Store(true)
	defer func() {
		w.running.Store(false)
		w.invalidateProgressCache()
	}()

	var stats Stats
	var copyBuf []byte
	afterID := ""
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		rows, err := store.ListAssetsMissingContentHashPage(ctx, w.conn, afterID, pageSize)
		if err != nil {
			return stats, err
		}
		if len(rows) > 0 && copyBuf == nil {
			// 单并发循环内惰性分配并复用 256 KiB 拷贝缓冲，消除逐文件大块堆分配。
			copyBuf = make([]byte, bgbudget.DefaultLimiterChunkBytes)
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return stats, err
			}
			fkey := failureKey{assetID: row.AssetID, sizeBytes: row.SizeBytes, mtime: row.Mtime}
			if w.failures.isQuarantined(fkey, w.now()) {
				stats.Skipped++
				continue
			}
			if w.budget != nil {
				if err := w.budget.WaitBackfillReady(ctx); err != nil {
					return stats, err
				}
			}
			stats.Scanned++
			updated, err := w.processCandidate(ctx, row, copyBuf)
			if err != nil {
				if ctx.Err() != nil {
					return stats, ctx.Err()
				}
				w.failures.recordFailure(fkey, w.now())
				stats.Skipped++
				w.logger.Warn("跳过存量 SHA-256 补算资产", "assetId", row.AssetID, "relPath", row.RelPath, "err", err)
				continue
			}
			if updated {
				w.failures.clear(fkey)
				stats.Updated++
			} else {
				stats.Skipped++
			}
		}
		if len(rows) < pageSize {
			return stats, nil
		}
		afterID = rows[len(rows)-1].AssetID
	}
}

func (w *Worker) processCandidate(ctx context.Context, row store.ContentHashCandidate, copyBuf []byte) (bool, error) {
	relOS := filepath.FromSlash(row.RelPath)
	if !filing.PathWithinRoot(row.RootPath, filepath.Join(row.RootPath, relOS)) {
		return false, filing.ErrPathEscape
	}
	root, err := os.OpenRoot(row.RootPath)
	if err != nil {
		return false, fmt.Errorf("打开库根: %w", err)
	}
	defer filing.CloseRoot(root)

	digest, ok, err := w.hashRegularInRoot(ctx, root, relOS, row.SizeBytes, row.Mtime, copyBuf)
	if err != nil || !ok {
		return false, err
	}
	affected, err := store.UpdateAssetContentSHA256IfMatch(ctx, w.conn, store.ContentHashUpdateParams{
		AssetID:       row.AssetID,
		LibraryID:     row.LibraryID,
		RootPath:      row.RootPath,
		RelPath:       row.RelPath,
		SizeBytes:     row.SizeBytes,
		Mtime:         row.Mtime,
		UpdatedAt:     row.UpdatedAt,
		ContentSHA256: digest,
	})
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// hashRegularInRoot 在 os.Root 边界内校验普通文件（拒绝符号链接/目录等），
// 按 P2 限速流式计算 SHA-256，并在返回前二次复核文件身份与 size+mtime 未变化。
func (w *Worker) hashRegularInRoot(ctx context.Context, root *os.Root, relOS string, wantSize int64, wantMtime string, copyBuf []byte) (string, bool, error) {
	linfo, err := root.Lstat(relOS)
	if err != nil {
		return "", false, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return "", false, filing.ErrSourceNotRegular
	}
	if linfo.Size() != wantSize || store.FormatTimestamp(linfo.ModTime()) != wantMtime {
		return "", false, nil
	}

	f, err := root.Open(relOS)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return "", false, filing.ErrSourceNotRegular
	}
	if finfo.Size() != wantSize || store.FormatTimestamp(finfo.ModTime()) != wantMtime {
		return "", false, nil
	}

	var pauseCheck func(context.Context) error
	if w.budget != nil {
		pauseCheck = w.budget.WaitBackfillReady
	}
	reader := bgbudget.NewRateLimitedReader(ctx, f, w.rateBytesPerSec, pauseCheck)
	hasher := sha256.New()
	buf := copyBuf
	if len(buf) == 0 {
		buf = make([]byte, bgbudget.DefaultLimiterChunkBytes)
	}
	written, err := io.CopyBuffer(hasher, reader, buf)
	if err != nil {
		return "", false, err
	}
	if written != wantSize {
		return "", false, nil
	}

	// 写回前二次复核：确保哈希期间目标路径未被替换或原地改写。
	afterLstat, err := root.Lstat(relOS)
	if err != nil {
		return "", false, err
	}
	if afterLstat.Mode()&os.ModeSymlink != 0 || !afterLstat.Mode().IsRegular() || !os.SameFile(finfo, afterLstat) {
		return "", false, nil
	}
	if afterLstat.Size() != wantSize || store.FormatTimestamp(afterLstat.ModTime()) != wantMtime {
		return "", false, nil
	}
	afterFinfo, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	if !afterFinfo.Mode().IsRegular() || !os.SameFile(finfo, afterFinfo) {
		return "", false, nil
	}
	if afterFinfo.Size() != wantSize || store.FormatTimestamp(afterFinfo.ModTime()) != wantMtime {
		return "", false, nil
	}
	return hex.EncodeToString(hasher.Sum(nil)), true, nil
}

// Progress 返回当前 Worker 的实时补算进度与运行态；只读无副作用。
func (w *Worker) Progress(ctx context.Context) (Progress, error) {
	if w == nil || w.conn == nil {
		return Progress{}, errors.New("hashbackfill: Worker 或数据库连接为空")
	}
	if w.progressCacheTTL > 0 {
		w.cacheMu.Lock()
		if w.cache != nil && w.now().Sub(w.cache.at) < w.progressCacheTTL {
			out := w.cache.value
			w.cacheMu.Unlock()
			out.Running = w.running.Load()
			return out, nil
		}
		w.cacheMu.Unlock()
	}
	prog, err := QueryProgress(ctx, w.conn, w.rateMBps, w.running.Load())
	if err != nil {
		return Progress{}, err
	}
	if w.progressCacheTTL > 0 {
		w.cacheMu.Lock()
		w.cache = &cachedProgress{value: prog, at: w.now()}
		w.cacheMu.Unlock()
	}
	return prog, nil
}

func (w *Worker) invalidateProgressCache() {
	w.cacheMu.Lock()
	w.cache = nil
	w.cacheMu.Unlock()
}

// QueryProgress 直接查询启用媒体库内容指纹补算进度（供未装配 Worker 时的兜底与测试复用）。
func QueryProgress(ctx context.Context, conn *sql.DB, rateMBps int, running bool) (Progress, error) {
	if rateMBps < 0 {
		rateMBps = 0
	}
	counts, err := store.CountContentHashProgress(ctx, conn)
	if err != nil {
		return Progress{}, err
	}
	pct := 100.0
	if counts.TotalAssets > 0 {
		pct = math.Round(float64(counts.HashedAssets)*10000/float64(counts.TotalAssets)) / 100
		if pct > 100 {
			pct = 100
		}
	}
	return Progress{
		TotalAssets:     counts.TotalAssets,
		HashedAssets:    counts.HashedAssets,
		PendingAssets:   counts.PendingAssets,
		ProgressPercent: pct,
		Running:         running,
		RateMBps:        rateMBps,
	}, nil
}

func (w *Worker) drainWake() {
	select {
	case <-w.wake:
	default:
	}
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
