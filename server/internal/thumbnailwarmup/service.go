// Package thumbnailwarmup 编排有界回填及覆盖统计；HTTP 仅负责生命周期与响应映射。
// 复用扫描元数据和真实缓存文件，定时对账修复外部缓存删除，无持久化旁表。
package thumbnailwarmup

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/thumbnail"
)

const (
	// 候选与缺图任务只保留一页，历史回填仍覆盖全部启用库。
	pageSize = 256
	// 保留外部删除缓存后的兜底期限；投递由队列背压与生成侧优先准入限流。
	reconcileInterval = 10 * time.Minute
	// 连续上传/扫描通知不能把整库缓存检查变成高频轮询。
	changeInterval = 30 * time.Second
	retryPause     = 250 * time.Millisecond
	progressTTL    = 30 * time.Second

	// 失败隔离退避参数：持续损坏或离线不可读的原件按 (assetID, sizeBytes, mtime) 指数退避，
	// 避免每 10 分钟重复唤醒机械盘；一旦文件 size/mtime 变化自动脱离隔离。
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
	if !now.Before(st.nextRetry) {
		return false
	}
	return true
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

type Candidates interface {
	ListThumbnailWarmupPage(context.Context, db.ListThumbnailWarmupPageParams) ([]db.ListThumbnailWarmupPageRow, error)
	UpdateAssetImageDimensions(context.Context, db.UpdateAssetImageDimensionsParams) (int64, error)
}

type Thumbnails interface {
	HasStoredThumbnail(string, thumbnail.Size, int64, string) bool
	Submit(thumbnail.Task) error
	ReadImageDimensions(context.Context, string, string, int64, string) (int, int, error)
}

type Snapshot struct {
	dimensionsUpdated int
	Covered           int
	Total             int
	at                time.Time
	epoch             uint64
}

type Service struct {
	q         Candidates
	bus       *events.Bus
	thumbs    Thumbnails
	bgBudget  *bgbudget.Budget
	logger    *slog.Logger
	readyAt   time.Time
	wake      chan struct{}
	pendingMu sync.Mutex
	pending   changeScope
	epoch     atomic.Uint64
	// 回填和统计各自有界，慢速投递期间不锁住进度请求。
	progressGate           chan struct{}
	orphanGate             chan struct{}
	orphanMu               sync.Mutex
	lastOrphanAt           time.Time
	lastOrphanEpoch        uint64
	lastOrphanNeedFollowup bool
	// orphanInterval / orphanMinAge / clock 供测试注入覆盖，生产零值走默认常量与 time.Now。
	orphanInterval time.Duration
	orphanMinAge   time.Duration
	clock          func() time.Time
	// 损坏/不可读原件按 (assetID, sizeBytes, mtime) 分别对尺寸补齐与缩略图投递做有界退避隔离。
	dimFailures   *failureQuarantine
	thumbFailures *failureQuarantine
	cacheMu       sync.Mutex
	cache         *Snapshot
	done          chan struct{}
}

func New(q Candidates, thumbs Thumbnails, logger *slog.Logger, readyAt time.Time, bus *events.Bus) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		q:              q,
		bus:            bus,
		thumbs:         thumbs,
		logger:         logger,
		readyAt:        readyAt,
		wake:           make(chan struct{}, 1),
		progressGate:   make(chan struct{}, 1),
		orphanGate:     make(chan struct{}, 1),
		orphanInterval: orphanReconcileInterval,
		dimFailures:    newFailureQuarantine(),
		thumbFailures:  newFailureQuarantine(),
		done:           make(chan struct{}),
	}
}

func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// SetBudget 绑定后台 I/O 让路调度器（启动前装配）；nil 时保持既有无节流行为。
func (s *Service) SetBudget(b *bgbudget.Budget) {
	s.bgBudget = b
}

// Notify 合并突发变更；当前回填期间的通知保留为下一轮，补游标前的新行。
func (s *Service) Notify() { s.notifyScope(changeScope{all: true}) }

// Run 由组合根仅启动一次，等待、SQL 与队列背压均随停机取消。
func (s *Service) Run(ctx context.Context) {
	defer close(s.done)
	s.run(ctx, changeInterval)
}

// Wait 在停机取消后等待主管退出，不能关库后仍发布尺寸元数据。
func (s *Service) Wait(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	default:
	}
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) run(ctx context.Context, changeDelay time.Duration) {
	if !wait(ctx, time.Until(s.readyAt)) {
		return
	}
	s.takePending()
	s.reconcile(ctx)
	// 独立全量兜底时钟；局部变更不能不断延期十分钟的外删缓存修复。
	timer := time.NewTimer(reconcileInterval)
	defer timer.Stop()
	s.runLoop(ctx, changeDelay, timer.C, func() { timer.Reset(reconcileInterval) })
}

func (s *Service) runLoop(ctx context.Context, changeDelay time.Duration, fullTick <-chan time.Time, resetFull func()) {
	lastStart := time.Now()
	for {
		full := false
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-fullTick:
			full = true
		}
		if !wait(ctx, time.Until(lastStart.Add(changeDelay))) {
			return
		}
		scope := s.takePending()
		if full {
			scope = changeScope{all: true}
		}
		lastStart = time.Now()
		s.reconcileScope(ctx, scope)
		if full {
			resetFull()
		}
	}
}

func (s *Service) drainWake() {
	select {
	case <-s.wake:
	default:
	}
}

func (s *Service) reconcile(ctx context.Context) { s.reconcileScope(ctx, changeScope{all: true}) }

func (s *Service) reconcileScope(ctx context.Context, scope changeScope) {
	if _, ok := s.q.(ScopedCandidates); !ok {
		scope = changeScope{all: true}
	}
	start := time.Now()
	metadataChanged := false
	defer func() {
		if metadataChanged && s.bus != nil && ctx.Err() == nil {
			if err := s.bus.Publish(events.Event{Topic: events.TopicLibraryChanged, LibraryChange: &events.LibraryChangeScope{MetadataOnly: true}}); err != nil && !errors.Is(err, events.ErrBusClosed) {
				s.logger.Warn("广播图片尺寸补齐失败", "error", err)
			}
		}
	}()
	candidates, submitted := 0, 0
	for _, work := range scope.work() {
		snap, n, err := s.inspectScope(ctx, true, work)
		metadataChanged = metadataChanged || snap.dimensionsUpdated > 0
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, thumbnail.ErrPoolClosed) {
				s.logger.Warn("缩略图回填失败（保留范围待办）", "err", err)
				s.retryScope(scope)
			}
			return
		}
		candidates += snap.Total
		submitted += n
		if scope.all {
			s.publish(snap)
		} // 局部数不能冒充全库覆盖快照。
	}
	if submitted > 0 {
		s.logger.Info("缩略图预热投递完成", "candidates", candidates, "submitted", submitted, "full", scope.all, "elapsedMs", time.Since(start).Milliseconds())
	}
	if scope.all && ctx.Err() == nil {
		s.maybeReconcileOrphans(ctx, submitted > 0 || metadataChanged)
	}
}

func (s *Service) Progress(ctx context.Context) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if snap, ok := s.fresh(); ok {
		return snap, nil
	}
	select {
	case s.progressGate <- struct{}{}:
		defer func() { <-s.progressGate }()
	case <-ctx.Done():
		return Snapshot{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if snap, ok := s.fresh(); ok {
		return snap, nil
	}
	snap, _, err := s.inspect(ctx, false)
	if err == nil {
		s.publish(snap)
	}
	return snap, err
}

func (s *Service) fresh() (Snapshot, bool) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.cache == nil || s.cache.epoch != s.epoch.Load() || time.Since(s.cache.at) >= progressTTL {
		return Snapshot{}, false
	}
	return *s.cache, true
}

func (s *Service) publish(snap Snapshot) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	// 较慢的回填不能覆盖较新的进度；统计年龄从开始取数算起。
	if snap.epoch == s.epoch.Load() && (s.cache == nil || snap.at.After(s.cache.at)) {
		s.cache = &snap
	}
}

func (s *Service) inspect(ctx context.Context, submit bool) (Snapshot, int, error) {
	return s.inspectScope(ctx, submit, workScope{})
}

func (s *Service) inspectScope(ctx context.Context, submit bool, scope workScope) (Snapshot, int, error) {
	snap := Snapshot{at: time.Now(), epoch: s.epoch.Load()}
	after := ""
	submitted := 0
	throttleStreak := 0
	metadataFailed := 0
	var firstMetadataErr error
	defer func() {
		if metadataFailed > 0 && ctx.Err() == nil {
			s.logger.Warn("图片尺寸后台补齐部分失败，后续对账重试", "failed", metadataFailed, "error", firstMetadataErr)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return snap, submitted, err
		}
		rows, err := s.rowsInScope(ctx, scope, after)
		if err != nil {
			return snap, submitted, err
		}
		if err := ctx.Err(); err != nil {
			return snap, submitted, err
		}
		for _, r := range rows {
			if err := ctx.Err(); err != nil {
				return snap, submitted, err
			}
			snap.Total++
			fkey := failureKey{assetID: r.AssetID, sizeBytes: r.SizeBytes, mtime: r.Mtime}
			// 仅后台回填缺失项；覆盖进度请求保持只读，已知尺寸不再打开原件。
			if submit && (r.MediaType == "image" || r.MediaType == "animated_image") &&
				(!r.Width.Valid || r.Width.Int64 <= 0 || !r.Height.Valid || r.Height.Int64 <= 0) &&
				!s.dimFailures.isQuarantined(fkey, s.now()) {
				width, height, readErr := s.thumbs.ReadImageDimensions(ctx, r.RootPath, r.RelPath, r.SizeBytes, r.Mtime)
				if ctx.Err() != nil {
					return snap, submitted, ctx.Err()
				}
				if readErr != nil {
					s.dimFailures.recordFailure(fkey, s.now())
					metadataFailed++
					if firstMetadataErr == nil {
						firstMetadataErr = readErr
					}
				} else if updated, err := s.q.UpdateAssetImageDimensions(ctx, db.UpdateAssetImageDimensionsParams{
					Width: sql.NullInt64{Int64: int64(width), Valid: true}, Height: sql.NullInt64{Int64: int64(height), Valid: true},
					AssetID: r.AssetID, LibraryID: r.LibraryID, RootPath: r.RootPath, RelPath: r.RelPath,
					SizeBytes: r.SizeBytes, Mtime: r.Mtime, UpdatedAt: r.UpdatedAt,
				}); err != nil {
					return snap, submitted, err
				} else {
					s.dimFailures.clear(fkey)
					snap.dimensionsUpdated += int(updated)
				}
			}
			// 命中只触碰缓存，不逐个 Stat 原件或检查祖先目录。
			if s.thumbs.HasStoredThumbnail(r.AssetID, thumbnail.SizeDefault, r.SizeBytes, r.Mtime) {
				s.thumbFailures.clear(fkey)
				snap.Covered++
				continue
			}
			if !submit {
				continue
			}
			if s.thumbFailures.isQuarantined(fkey, s.now()) {
				continue
			}
			// P1 前台 5s 活跃窗内按步进退避放缓投递节奏，不阻塞只读 Progress 统计。
			if s.bgBudget != nil {
				if s.bgBudget.WarmupThrottled() {
					if err := s.bgBudget.WaitWarmupPace(ctx, throttleStreak); err != nil {
						return snap, submitted, err
					}
					throttleStreak++
				} else {
					throttleStreak = 0
				}
			}
			src := filepath.Join(r.RootPath, filepath.FromSlash(r.RelPath))
			if !filing.PathWithinRoot(r.RootPath, src) {
				continue
			}
			task := thumbnail.Task{AssetID: r.AssetID, SourcePath: src, Kind: thumbnail.Kind(r.MediaType), Sizes: []thumbnail.Size{thumbnail.SizeDefault}}
			if err := s.submit(ctx, task); err != nil {
				if errors.Is(err, thumbnail.ErrSourceUnavailable) {
					// 删除/离线挂载等单资产失败按 (assetID, sizeBytes, mtime) 退避隔离，避免每 10m 唤醒机械盘。
					s.thumbFailures.recordFailure(fkey, s.now())
					s.logger.Warn("缩略图原件暂不可用，跳过本轮", "assetId", r.AssetID, "err", err)
					continue
				}
				return snap, submitted, err
			}
			s.thumbFailures.clear(fkey)
			submitted++
		}
		if len(rows) < pageSize {
			return snap, submitted, nil
		}
		after = rows[len(rows)-1].AssetID
	}
}

func (s *Service) submit(ctx context.Context, task thumbnail.Task) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.thumbs.Submit(task)
		if err == nil {
			return nil
		}
		if !errors.Is(err, thumbnail.ErrQueueFull) {
			return err
		}
		if !wait(ctx, retryPause) {
			return ctx.Err()
		}
	}
}

func wait(ctx context.Context, delay time.Duration) bool {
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
