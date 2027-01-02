package phashbackfill

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/store"
)

const (
	// pageSize 是单次游标查询上限（与 hashbackfill / thumbnailwarmup 同口径，严格有界内存）。
	pageSize = 256
	// defaultReconcileInterval 是周期兜底间隔，覆盖新生成缩略图或先前跳过项的补算。
	defaultReconcileInterval = 15 * time.Minute
	// defaultChangeDebounce 合并突发 library.changed / 缩略图就绪通知，避免高频空扫。
	defaultChangeDebounce = 5 * time.Second
	// thumbsDirName 与 thumbnail.Generator 保持同一目录约定（dataDir/thumbs）。
	thumbsDirName = "thumbs"
)

// ThumbPathResolver 解析资产当前元数据对应的规范 1024px 缩略图相对路径（dataDir/thumbs 下 POSIX 路径）；
// 生产注入 *thumbnail.Generator，单测可注入轻量桩而不依赖 ffmpeg。
type ThumbPathResolver interface {
	StoredRelPath(assetID string, sizeBytes int64, mtime string) string
}

// Options 配置感知哈希后台补算 Worker。
type Options struct {
	Conn              *sql.DB
	DataDir           string
	Thumbs            ThumbPathResolver
	Budget            *bgbudget.Budget
	RateMBps          int
	BootDelay         time.Duration
	ReconcileInterval time.Duration
	ChangeDebounce    time.Duration
	// DisableDebounce 仅用于单测显式关闭防抖；生产默认保持 false（回落 5s）。
	DisableDebounce bool
	// ProgressCacheTTL 控制 Progress 查询的内存短缓存 TTL；0 表示每次实时查询（默认与测试用）。
	ProgressCacheTTL time.Duration
	Now              func() time.Time
	Logger           *slog.Logger
}

// Stats 汇总单轮感知哈希补算的处理计数。
type Stats struct {
	Scanned      int
	Updated      int
	MissingThumb int
	Skipped      int
}

// Progress 汇总感知哈希（dHash/pHash）后台补算的实时进度（Phase 6 P6-1）。
type Progress struct {
	TotalAssets        int64
	HashedAssets       int64
	PendingAssets      int64
	MissingThumbAssets int64
	ProgressPercent    float64
	Running            bool
	AlgoVersion        string
}

type cachedProgress struct {
	value Progress
	at    time.Time
}

// Worker 执行 P2 单并发限速感知哈希补算；经 New 构造，由组合根启动一次并在停机时 Wait 收敛。
type Worker struct {
	conn              *sql.DB
	dataDir           string
	thumbs            ThumbPathResolver
	budget            *bgbudget.Budget
	rateBytesPerSec   int64
	bootDelay         time.Duration
	reconcileInterval time.Duration
	changeDebounce    time.Duration
	progressCacheTTL  time.Duration
	now               func() time.Time
	logger            *slog.Logger

	running atomic.Bool
	runMu   sync.Mutex
	cacheMu sync.Mutex
	cache   *cachedProgress
	wake    chan struct{}
	done    chan struct{}
}

// New 构造感知哈希后台补算 Worker。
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
		dataDir:           opts.DataDir,
		thumbs:            opts.Thumbs,
		budget:            opts.Budget,
		rateBytesPerSec:   bgbudget.RateBytesPerSec(rateMBps),
		bootDelay:         opts.BootDelay,
		reconcileInterval: opts.ReconcileInterval,
		changeDebounce:    debounce,
		progressCacheTTL:  opts.ProgressCacheTTL,
		now:               opts.Now,
		logger:            opts.Logger,
		wake:              make(chan struct{}, 1),
		done:              make(chan struct{}),
	}
}

// Notify 唤醒补算循环处理新增或缩略图已就绪的资产（非阻塞、合并突发），并失效进度缓存。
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
	if w.conn == nil || w.thumbs == nil || strings.TrimSpace(w.dataDir) == "" {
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
			w.logger.Warn("感知哈希后台补算失败，将在下轮重试", "err", err)
		}
		return
	}
	if stats.Updated > 0 {
		w.logger.Info("感知哈希后台补算完成",
			"scanned", stats.Scanned, "updated", stats.Updated,
			"missingThumb", stats.MissingThumb, "skipped", stats.Skipped,
			"elapsedMs", time.Since(start).Milliseconds())
	}
}

// RunOnce 执行一轮完整的游标分页感知哈希补算（严格单并发），供调度循环与测试直接调用。
func (w *Worker) RunOnce(ctx context.Context) (Stats, error) {
	if w.conn == nil || w.thumbs == nil {
		return Stats{}, errors.New("phashbackfill: 数据库连接或缩略图路径解析器为空")
	}
	if strings.TrimSpace(w.dataDir) == "" {
		return Stats{}, errors.New("phashbackfill: dataDir 为空")
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.running.Store(true)
	defer func() {
		w.running.Store(false)
		w.invalidateProgressCache()
	}()

	configDrifted, err := hasThumbRepresentationDrift(ctx, w.conn, w.thumbs)
	if err != nil {
		return Stats{}, err
	}

	var (
		stats       Stats
		thumbsRoot  *os.Root
		thumbsReady bool
	)
	defer func() {
		if thumbsRoot != nil {
			filing.CloseRoot(thumbsRoot)
		}
	}()

	afterID := ""
	for {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		var rows []store.PerceptualHashBackfillRow
		if configDrifted {
			rows, err = store.ListPerceptualHashBackfillPage(ctx, w.conn, afterID, pageSize)
		} else {
			rows, err = store.ListPendingPerceptualHashBackfillPage(ctx, w.conn, perceptualhash.AlgoVersion, afterID, pageSize)
		}
		if err != nil {
			return stats, err
		}
		if len(rows) > 0 && !thumbsReady {
			thumbsRoot, err = openThumbsRoot(w.dataDir)
			if err != nil {
				return stats, err
			}
			thumbsReady = true
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return stats, err
			}
			wantRel, validRel := cleanThumbRelPath(w.thumbs.StoredRelPath(row.AssetID, row.SizeBytes, row.Mtime))
			if !validRel {
				stats.Skipped++
				continue
			}
			if row.AlgoVersion == perceptualhash.AlgoVersion && row.ThumbRelPath == wantRel {
				continue
			}
			stats.Scanned++
			if thumbsRoot == nil {
				stats.MissingThumb++
				continue
			}
			if w.budget != nil {
				if err := w.budget.WaitBackfillReady(ctx); err != nil {
					return stats, err
				}
			}
			outcome, err := w.processCandidate(ctx, thumbsRoot, row, wantRel)
			if err != nil {
				if ctx.Err() != nil {
					return stats, ctx.Err()
				}
				stats.Skipped++
				w.logger.Warn("跳过感知哈希补算资产", "assetId", row.AssetID, "err", err)
				continue
			}
			switch outcome {
			case outcomeUpdated:
				stats.Updated++
			case outcomeMissingThumb:
				stats.MissingThumb++
			default:
				stats.Skipped++
			}
		}
		if len(rows) < pageSize {
			return stats, nil
		}
		afterID = rows[len(rows)-1].AssetID
	}
}

// hasThumbRepresentationDrift 抽样检查最早一条时间新鲜的感知哈希记录是否与当前缩略图配置
// （long_side / StillFormat / 策略版本）一致；不一致时返回 true 以触发全量回退比对。
func hasThumbRepresentationDrift(ctx context.Context, conn *sql.DB, thumbs ThumbPathResolver) (bool, error) {
	sample, ok, err := store.SampleOldestFreshPerceptualHash(ctx, conn, perceptualhash.AlgoVersion)
	if err != nil || !ok {
		return false, err
	}
	wantRel, validRel := cleanThumbRelPath(thumbs.StoredRelPath(sample.AssetID, sample.SizeBytes, sample.Mtime))
	return !validRel || sample.ThumbRelPath != wantRel, nil
}

type candidateOutcome uint8

const (
	outcomeSkipped candidateOutcome = iota
	outcomeUpdated
	outcomeMissingThumb
)

func (w *Worker) processCandidate(ctx context.Context, thumbsRoot *os.Root, row store.PerceptualHashBackfillRow, wantRel string) (candidateOutcome, error) {
	relOS := filepath.FromSlash(wantRel)
	linfo, err := thumbsRoot.Lstat(relOS)
	if errors.Is(err, fs.ErrNotExist) {
		return outcomeMissingThumb, nil
	}
	if err != nil {
		return outcomeSkipped, fmt.Errorf("检查缩略图状态: %w", err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return outcomeSkipped, filing.ErrSourceNotRegular
	}

	f, err := thumbsRoot.Open(relOS)
	if errors.Is(err, fs.ErrNotExist) {
		return outcomeMissingThumb, nil
	}
	if err != nil {
		return outcomeSkipped, fmt.Errorf("打开缩略图文件: %w", err)
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return outcomeSkipped, fmt.Errorf("读取缩略图文件信息: %w", err)
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return outcomeSkipped, filing.ErrSourceNotRegular
	}

	var reader io.Reader = f
	var pauseCheck func(context.Context) error
	if w.budget != nil {
		pauseCheck = w.budget.WaitBackfillReady
	}
	if w.rateBytesPerSec > 0 || pauseCheck != nil {
		reader = bgbudget.NewRateLimitedReader(ctx, f, w.rateBytesPerSec, pauseCheck)
	}

	img, err := perceptualhash.DecodeThumbnail(reader)
	if err != nil {
		return outcomeSkipped, err
	}
	dhash, phash := perceptualhash.Compute(img)

	affected, err := store.UpsertAssetPerceptualHashIfMatch(ctx, w.conn, store.PerceptualHashUpsertParams{
		AssetID:      row.AssetID,
		LibraryID:    row.LibraryID,
		SizeBytes:    row.SizeBytes,
		Mtime:        row.Mtime,
		UpdatedAt:    row.UpdatedAt,
		ThumbRelPath: wantRel,
		DHash64:      perceptualhash.Uint64ToInt64(dhash),
		PHash64:      perceptualhash.Uint64ToInt64(phash),
		AlgoVersion:  perceptualhash.AlgoVersion,
		ComputedAt:   store.FormatTimestamp(w.now()),
	})
	if err != nil {
		return outcomeSkipped, err
	}
	if affected == 0 {
		return outcomeSkipped, nil
	}
	return outcomeUpdated, nil
}

// Progress 返回当前 Worker 的感知哈希补算实时进度与运行态；只读无副作用。
func (w *Worker) Progress(ctx context.Context) (Progress, error) {
	if w == nil || w.conn == nil || w.thumbs == nil {
		return Progress{}, errors.New("phashbackfill: Worker、数据库连接或缩略图路径解析器为空")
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

	prog, err := QueryProgress(ctx, w.conn, w.dataDir, w.thumbs, w.running.Load())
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

// QueryProgress 直接统计启用库的感知哈希覆盖进度与缺失缩略图数量（供未装配 Worker 时兜底与测试复用）。
func QueryProgress(ctx context.Context, conn *sql.DB, dataDir string, thumbs ThumbPathResolver, running bool) (Progress, error) {
	if conn == nil || thumbs == nil {
		return Progress{}, errors.New("phashbackfill: 数据库连接或缩略图路径解析器为空")
	}
	// 先做 O(1) 缩略图表示配置漂移抽样检查：若用户改动 thumbnail.long_side 或 StillFormat
	// 导致期望 thumb_rel_path 变化，必须回退全量分页逐条核对，避免误报 100% 新鲜。
	configDrifted, err := hasThumbRepresentationDrift(ctx, conn, thumbs)
	if err != nil {
		return Progress{}, err
	}

	var hashed int64
	if !configDrifted {
		// 配置未漂移时先用单条 SQL 聚合总资产数与已确定新鲜的感知哈希数；全库已完成时直接返回，
		// 避免维护页轮询反复拉取全表并计算 3× SHA-256。
		summary, err := store.CountPerceptualHashSummary(ctx, conn, perceptualhash.AlgoVersion)
		if err != nil {
			return Progress{}, err
		}
		if summary.TotalAssets == summary.FreshHashedAssets {
			return Progress{
				TotalAssets:        summary.TotalAssets,
				HashedAssets:       summary.FreshHashedAssets,
				PendingAssets:      0,
				MissingThumbAssets: 0,
				ProgressPercent:    100.0,
				Running:            running,
				AlgoVersion:        perceptualhash.AlgoVersion,
			}, nil
		}
		hashed = summary.FreshHashedAssets
	}

	thumbsRoot, err := openThumbsRoot(dataDir)
	if err != nil {
		return Progress{}, err
	}
	if thumbsRoot != nil {
		defer filing.CloseRoot(thumbsRoot)
	}

	var pending, missingThumb int64
	afterID := ""
	for {
		if err := ctx.Err(); err != nil {
			return Progress{}, err
		}
		var rows []store.PerceptualHashBackfillRow
		if configDrifted {
			rows, err = store.ListPerceptualHashBackfillPage(ctx, conn, afterID, pageSize)
		} else {
			rows, err = store.ListPendingPerceptualHashBackfillPage(ctx, conn, perceptualhash.AlgoVersion, afterID, pageSize)
		}
		if err != nil {
			return Progress{}, err
		}
		for _, row := range rows {
			wantRel, validRel := cleanThumbRelPath(thumbs.StoredRelPath(row.AssetID, row.SizeBytes, row.Mtime))
			if validRel && row.AlgoVersion == perceptualhash.AlgoVersion && row.ThumbRelPath == wantRel {
				hashed++
				continue
			}
			pending++
			if !validRel || thumbsRoot == nil || !hasRegularThumb(thumbsRoot, wantRel) {
				missingThumb++
			}
		}
		if len(rows) < pageSize {
			break
		}
		afterID = rows[len(rows)-1].AssetID
	}

	total := hashed + pending
	pct := 100.0
	if total > 0 {
		pct = math.Round(float64(hashed)*10000/float64(total)) / 100
		if pct > 100 {
			pct = 100
		}
	}
	return Progress{
		TotalAssets:        total,
		HashedAssets:       hashed,
		PendingAssets:      pending,
		MissingThumbAssets: missingThumb,
		ProgressPercent:    pct,
		Running:            running,
		AlgoVersion:        perceptualhash.AlgoVersion,
	}, nil
}

// openThumbsRoot 打开 dataDir/thumbs 作为 os.Root 只读安全根；目录尚不存在时返回 (nil, nil)，
// 若目标被替换为符号链接或非目录则返回错误，绝不越界访问或跟随符号链接。
func openThumbsRoot(dataDir string) (*os.Root, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, nil
	}
	thumbsDir := filepath.Clean(filepath.Join(dataDir, thumbsDirName))
	fi, err := os.Lstat(thumbsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("phashbackfill: 检查缩略图目录: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, errors.New("phashbackfill: thumbs 目录不可为符号链接或非目录")
	}
	root, err := os.OpenRoot(thumbsDir)
	if err != nil {
		return nil, fmt.Errorf("phashbackfill: 打开缩略图安全根: %w", err)
	}
	return root, nil
}

func hasRegularThumb(root *os.Root, relPOSIX string) bool {
	linfo, err := root.Lstat(filepath.FromSlash(relPOSIX))
	if err != nil {
		return false
	}
	return linfo.Mode()&os.ModeSymlink == 0 && linfo.Mode().IsRegular()
}

func cleanThumbRelPath(raw string) (string, bool) {
	cleaned := path.Clean(strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "/"))
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return "", false
	}
	return cleaned, true
}

func (w *Worker) invalidateProgressCache() {
	w.cacheMu.Lock()
	w.cache = nil
	w.cacheMu.Unlock()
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
