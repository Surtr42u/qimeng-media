package bgbudget

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultWarmupForegroundWindow 是 P1 缩略图预热避让前台请求的活跃窗口（D-08：5s）。
	DefaultWarmupForegroundWindow = 5 * time.Second
	// DefaultBackfillForegroundWindow 是 P2 存量 SHA-256 补算避让前台请求的活跃窗口（D-08：10s）。
	DefaultBackfillForegroundWindow = 10 * time.Second
	// DefaultWarmupStepBackoff 是 P1 前台活跃窗内的初始步进退避时长。
	DefaultWarmupStepBackoff = 200 * time.Millisecond
	// DefaultWarmupMaxBackoff 是 P1 步进退避的封顶时长，避免长时间卡死预热推进。
	DefaultWarmupMaxBackoff = time.Second
	// DefaultBackfillYieldInterval 是 P2 检测到忙碌并暂停让路后的复检步长。
	DefaultBackfillYieldInterval = 500 * time.Millisecond

	// DefaultHashBackfillRateMBps 是 P2 存量 SHA-256 补算的默认流式读限速（单位：MiB/s，D-08）。
	// 与 config.DefaultHashBackfillRateMBps 同值互指，修改须双同步。
	DefaultHashBackfillRateMBps = 50
	// MinHashBackfillRateMBps 是 P2 流式读限速下限（单位：MiB/s）。
	MinHashBackfillRateMBps = 1
	// MaxHashBackfillRateMBps 是 P2 流式读限速上限（单位：MiB/s）。
	MaxHashBackfillRateMBps = 500
)

// Options 配置后台 I/O 让路调度器；零值使用 D-08 冻结默认窗口与步进参数。
type Options struct {
	Now                      func() time.Time
	Sleep                    func(context.Context, time.Duration) error
	WarmupForegroundWindow   time.Duration
	BackfillForegroundWindow time.Duration
	WarmupStepBackoff        time.Duration
	WarmupMaxBackoff         time.Duration
	BackfillYieldInterval    time.Duration
	IsScanning               func() bool
	IsThumbBusy              func() bool
}

// Budget 协调 P0 前台、P1 缩略图预热与 P2 存量 SHA-256 补算的进程内让路状态。
type Budget struct {
	lastForegroundNs atomic.Int64

	now                   func() time.Time
	sleep                 func(context.Context, time.Duration) error
	warmupWindow          time.Duration
	backfillWindow        time.Duration
	warmupStepBackoff     time.Duration
	warmupMaxBackoff      time.Duration
	backfillYieldInterval time.Duration

	probeMu     sync.RWMutex
	isScanning  func() bool
	isThumbBusy func() bool

	p1Mu      sync.Mutex
	p1Running int
	p1Changed chan struct{}
}

// New 构造三级让路调度器；未指定字段使用 D-08 默认值。
func New(opts Options) *Budget {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Sleep == nil {
		opts.Sleep = sleepContext
	}
	if opts.WarmupForegroundWindow <= 0 {
		opts.WarmupForegroundWindow = DefaultWarmupForegroundWindow
	}
	if opts.BackfillForegroundWindow <= 0 {
		opts.BackfillForegroundWindow = DefaultBackfillForegroundWindow
	}
	if opts.WarmupStepBackoff <= 0 {
		opts.WarmupStepBackoff = DefaultWarmupStepBackoff
	}
	if opts.WarmupMaxBackoff <= 0 {
		opts.WarmupMaxBackoff = DefaultWarmupMaxBackoff
	}
	if opts.WarmupMaxBackoff < opts.WarmupStepBackoff {
		opts.WarmupMaxBackoff = opts.WarmupStepBackoff
	}
	if opts.BackfillYieldInterval <= 0 {
		opts.BackfillYieldInterval = DefaultBackfillYieldInterval
	}
	return &Budget{
		now:                   opts.Now,
		sleep:                 opts.Sleep,
		warmupWindow:          opts.WarmupForegroundWindow,
		backfillWindow:        opts.BackfillForegroundWindow,
		warmupStepBackoff:     opts.WarmupStepBackoff,
		warmupMaxBackoff:      opts.WarmupMaxBackoff,
		backfillYieldInterval: opts.BackfillYieldInterval,
		isScanning:            opts.IsScanning,
		isThumbBusy:           opts.IsThumbBusy,
		p1Changed:             make(chan struct{}),
	}
}

// TouchForeground 以无锁原子写记录 P0 前台活跃时间戳，永不阻塞 HTTP 请求。
func (b *Budget) TouchForeground() {
	if b == nil {
		return
	}
	b.lastForegroundNs.Store(b.now().UnixNano())
}

// SetScanProbe 注册或更新扫描进行中只读探针，供组合根按装配顺序后置接线。
func (b *Budget) SetScanProbe(fn func() bool) {
	if b == nil {
		return
	}
	b.probeMu.Lock()
	b.isScanning = fn
	b.probeMu.Unlock()
}

// SetThumbProbe 注册或更新缩略图队列/生成忙碌只读探针。
func (b *Budget) SetThumbProbe(fn func() bool) {
	if b == nil {
		return
	}
	b.probeMu.Lock()
	b.isThumbBusy = fn
	b.probeMu.Unlock()
}

// ForegroundActive 判断当前是否处于指定长度的 P0 前台活跃窗口内。
func (b *Budget) ForegroundActive(window time.Duration) bool {
	if b == nil || window <= 0 {
		return false
	}
	last := b.lastForegroundNs.Load()
	if last <= 0 {
		return false
	}
	elapsed := b.now().UnixNano() - last
	if elapsed < 0 {
		return true
	}
	return elapsed < int64(window)
}

// WarmupThrottled 报告 P1 缩略图预热当前是否应受前台 5s 活跃窗节流。
func (b *Budget) WarmupThrottled() bool {
	if b == nil {
		return false
	}
	return b.ForegroundActive(b.warmupWindow)
}

// WarmupBackoff 计算 P1 在前台活跃窗内的步进退避时长（非活跃期返回 0）。
func (b *Budget) WarmupBackoff(streak int) time.Duration {
	if b == nil || !b.WarmupThrottled() {
		return 0
	}
	if streak < 0 {
		streak = 0
	}
	delay := b.warmupStepBackoff
	for i := 0; i < streak && delay < b.warmupMaxBackoff; i++ {
		delay *= 2
		if delay > b.warmupMaxBackoff {
			return b.warmupMaxBackoff
		}
	}
	return delay
}

// WaitWarmupPace 在 P1 投递循环中应用前台活跃期步进退避，支持 ctx 立即取消。
func (b *Budget) WaitWarmupPace(ctx context.Context, streak int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	delay := b.WarmupBackoff(streak)
	if delay <= 0 {
		return nil
	}
	return b.sleep(ctx, delay)
}

// AcquireWarmupExec 控制 P1 后台缩略图任务的执行并发：
// 前台 5s 活跃窗内限制为并发 1；非活跃期不额外限流（交由 WorkerPool 既有并发度控制）。
// 调用方必须通过返回的 release 函数释放占用，ctx 取消时立即返回错误。
func (b *Budget) AcquireWarmupExec(ctx context.Context) (func(), error) {
	if b == nil {
		return func() {}, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.p1Mu.Lock()
		if !b.WarmupThrottled() || b.p1Running < 1 {
			b.p1Running++
			b.p1Mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(b.releaseWarmupExec)
			}, nil
		}
		changed := b.p1Changed
		b.p1Mu.Unlock()

		if err := b.waitWarmupRetry(ctx, changed); err != nil {
			return nil, err
		}
	}
}

func (b *Budget) releaseWarmupExec() {
	b.p1Mu.Lock()
	b.p1Running--
	close(b.p1Changed)
	b.p1Changed = make(chan struct{})
	b.p1Mu.Unlock()
}

func (b *Budget) waitWarmupRetry(ctx context.Context, changed <-chan struct{}) error {
	timer := time.NewTimer(b.warmupStepBackoff)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-changed:
		return nil
	case <-timer.C:
		return nil
	}
}

// CanRunBackfill 判定 P2 存量 SHA-256 补算当前是否允许继续读盘，并给出暂停原因。
func (b *Budget) CanRunBackfill() (bool, string) {
	if b == nil {
		return true, ""
	}
	if b.ForegroundActive(b.backfillWindow) {
		return false, "foreground"
	}
	b.probeMu.RLock()
	scanFn := b.isScanning
	thumbFn := b.isThumbBusy
	b.probeMu.RUnlock()
	if scanFn != nil && scanFn() {
		return false, "scanning"
	}
	if thumbFn != nil && thumbFn() {
		return false, "thumbnail"
	}
	return true, ""
}

// Snapshot 是后台 I/O 让路调度器的只读状态快照（供运行内核诊断暴露，OBS-4）。
type Snapshot struct {
	ForegroundActive bool
	P1Running        int
	Scanning         bool
	ThumbBusy        bool
}

// Snapshot 返回调度器当前只读运行态快照；nil 接收器安全返回零值。
func (b *Budget) Snapshot() Snapshot {
	if b == nil {
		return Snapshot{}
	}
	b.p1Mu.Lock()
	p1Running := b.p1Running
	b.p1Mu.Unlock()
	b.probeMu.RLock()
	scanFn := b.isScanning
	thumbFn := b.isThumbBusy
	b.probeMu.RUnlock()
	return Snapshot{
		ForegroundActive: b.ForegroundActive(b.warmupWindow),
		P1Running:        p1Running,
		Scanning:         scanFn != nil && scanFn(),
		ThumbBusy:        thumbFn != nil && thumbFn(),
	}
}

// WaitBackfillReady 阻塞等待直至满足 P2 执行条件，或 ctx 取消立即返回。
func (b *Budget) WaitBackfillReady(ctx context.Context) error {
	if b == nil {
		return ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ok, _ := b.CanRunBackfill(); ok {
			return nil
		}
		if err := b.sleep(ctx, b.backfillYieldInterval); err != nil {
			return err
		}
	}
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
