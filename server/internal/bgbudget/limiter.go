package bgbudget

import (
	"context"
	"io"
	"time"
)

// DefaultLimiterChunkBytes 限制单次底层 Read 的分块大小（256 KiB）：
// 既保持顺序读效率，又确保大文件计算期间每个分块都能及时响应让路信号与 ctx 取消。
// 导出供 hashbackfill 使用 io.CopyBuffer 对齐分块大小，避免 io.Copy 默认 32 KiB 频繁触发短睡。
const DefaultLimiterChunkBytes = 256 << 10

// RateBytesPerSec 将 MiB/s 速率配置收敛到 [MinHashBackfillRateMBps, MaxHashBackfillRateMBps]
// 并换算为字节/秒；<=0 时回落 DefaultHashBackfillRateMBps。
func RateBytesPerSec(rateMBps int) int64 {
	if rateMBps <= 0 {
		rateMBps = DefaultHashBackfillRateMBps
	}
	if rateMBps < MinHashBackfillRateMBps {
		rateMBps = MinHashBackfillRateMBps
	}
	if rateMBps > MaxHashBackfillRateMBps {
		rateMBps = MaxHashBackfillRateMBps
	}
	return int64(rateMBps) << 20
}

// RateLimitedReader 为 P2 后台流式读盘提供令牌桶限速、分块让路检查与 ctx 取消。
type RateLimitedReader struct {
	ctx         context.Context
	src         io.Reader
	bytesPerSec int64
	maxChunk    int
	pauseCheck  func(context.Context) error
	now         func() time.Time
	sleep       func(context.Context, time.Duration) error

	initialized bool
	lastRefill  time.Time
	tokens      float64
	burst       float64
}

// NewRateLimitedReader 包装底层 reader：bytesPerSec<=0 时按默认速率限速；
// pauseCheck 可为 nil（通常传 budget.WaitBackfillReady 实现分块级让路）。
func NewRateLimitedReader(ctx context.Context, src io.Reader, bytesPerSec int64, pauseCheck func(context.Context) error) *RateLimitedReader {
	if ctx == nil {
		ctx = context.Background()
	}
	if bytesPerSec <= 0 {
		bytesPerSec = RateBytesPerSec(DefaultHashBackfillRateMBps)
	}
	return newRateLimitedReaderWithHooks(ctx, src, bytesPerSec, DefaultLimiterChunkBytes, pauseCheck, time.Now, sleepContext)
}

func newRateLimitedReaderWithHooks(
	ctx context.Context,
	src io.Reader,
	bytesPerSec int64,
	maxChunk int,
	pauseCheck func(context.Context) error,
	now func() time.Time,
	sleep func(context.Context, time.Duration) error,
) *RateLimitedReader {
	if maxChunk <= 0 {
		maxChunk = DefaultLimiterChunkBytes
	}
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepContext
	}
	// 突发额度上限控制在 0.1s 速率且不小于单块上限，既不阻碍单次 Read 又避免长突发打满机械盘。
	burst := float64(bytesPerSec) / 10
	if minBurst := float64(maxChunk); burst < minBurst {
		burst = minBurst
	}
	if maxBurst := float64(4 << 20); burst > maxBurst {
		burst = maxBurst
	}
	return &RateLimitedReader{
		ctx:         ctx,
		src:         src,
		bytesPerSec: bytesPerSec,
		maxChunk:    maxChunk,
		pauseCheck:  pauseCheck,
		now:         now,
		sleep:       sleep,
		tokens:      burst,
		burst:       burst,
	}
}

// Read 在每次读盘前执行 ctx 取消检查与让路检查，并按字节/秒速率消耗令牌。
func (r *RateLimitedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.pauseCheck != nil {
		before := r.now()
		if err := r.pauseCheck(r.ctx); err != nil {
			return 0, err
		}
		after := r.now()
		if r.initialized && after.After(before) {
			// 仅向后平移 pauseCheck 实际耗时：
			// - 真正让路暂停期间不累计突发令牌；
			// - 无让路时仅平移极短探测耗时，保留两次 Read 之间 SHA-256 计算的合法时间。
			r.lastRefill = r.lastRefill.Add(after.Sub(before))
		}
	}
	if len(p) == 0 {
		return 0, nil
	}
	buf := p
	if len(buf) > r.maxChunk {
		buf = buf[:r.maxChunk]
	}
	n, readErr := r.src.Read(buf)
	if n > 0 {
		if err := r.consume(n); err != nil {
			return n, err
		}
	}
	return n, readErr
}

func (r *RateLimitedReader) consume(n int) error {
	now := r.now()
	if !r.initialized {
		r.initialized = true
		r.lastRefill = now
	} else if elapsed := now.Sub(r.lastRefill); elapsed > 0 {
		r.tokens += elapsed.Seconds() * float64(r.bytesPerSec)
		if r.tokens > r.burst {
			r.tokens = r.burst
		}
		r.lastRefill = now
	}
	r.tokens -= float64(n)
	if r.tokens >= 0 {
		return nil
	}
	waitSeconds := (-r.tokens) / float64(r.bytesPerSec)
	waitDur := time.Duration(waitSeconds * float64(time.Second))
	if waitDur <= 0 {
		return nil
	}
	if err := r.sleep(r.ctx, waitDur); err != nil {
		return err
	}
	// 按真实睡醒时间差补充令牌（上限 r.burst），不硬清零：
	// Windows 默认 ~15.6ms 定时器粒度下 sleep 可能超睡，保留超睡额度可保证长期平均速率贴合配置。
	afterSleep := r.now()
	if elapsed := afterSleep.Sub(r.lastRefill); elapsed > 0 {
		r.tokens += elapsed.Seconds() * float64(r.bytesPerSec)
		if r.tokens > r.burst {
			r.tokens = r.burst
		}
		r.lastRefill = afterSleep
	}
	return nil
}
