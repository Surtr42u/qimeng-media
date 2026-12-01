package bgbudget

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func TestForegroundWindowsAndP1Backoff(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	var slept []time.Duration
	b := New(Options{
		Now: clk.Now,
		Sleep: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			slept = append(slept, d)
			return nil
		},
	})

	if b.WarmupThrottled() {
		t.Fatal("未触发前台请求前不应节流 P1")
	}
	if ok, _ := b.CanRunBackfill(); !ok {
		t.Fatal("空闲态应允许 P2 运行")
	}

	b.TouchForeground()
	if !b.WarmupThrottled() {
		t.Fatal("触发前台后 5s 窗内应节流 P1")
	}
	if ok, reason := b.CanRunBackfill(); ok || reason != "foreground" {
		t.Fatalf("触发前台后 10s 窗内应暂停 P2: ok=%v reason=%q", ok, reason)
	}

	// 验证步进退避：200ms -> 400ms -> 800ms -> 1s（封顶）。
	for streak, want := range []time.Duration{
		200 * time.Millisecond,
		400 * time.Millisecond,
		800 * time.Millisecond,
		time.Second,
		time.Second,
	} {
		if err := b.WaitWarmupPace(context.Background(), streak); err != nil {
			t.Fatalf("WaitWarmupPace(%d) 失败: %v", streak, err)
		}
		if got := slept[len(slept)-1]; got != want {
			t.Fatalf("streak=%d 退避 = %v, want %v", streak, got, want)
		}
	}

	// 经过 5s：P1 解除节流，P2 仍处于 10s 避让窗内。
	clk.Advance(5 * time.Second)
	if b.WarmupThrottled() {
		t.Fatal("5s 后 P1 应解除节流")
	}
	if ok, reason := b.CanRunBackfill(); ok || reason != "foreground" {
		t.Fatalf("5s 时 P2 仍应避让前台: ok=%v reason=%q", ok, reason)
	}

	// 再经过 5s（共 10s）：P2 恢复运行。
	clk.Advance(5 * time.Second)
	if ok, reason := b.CanRunBackfill(); !ok {
		t.Fatalf("10s 后 P2 应恢复运行: reason=%q", reason)
	}
}

func TestP1ConcurrencyDropsToOneDuringForegroundWindow(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	b := New(Options{
		Now:               clk.Now,
		WarmupStepBackoff: 10 * time.Millisecond,
	})
	b.TouchForeground()

	rel1, err := b.AcquireWarmupExec(context.Background())
	if err != nil {
		t.Fatalf("首个 P1 槽获取失败: %v", err)
	}

	acquiredSecond := make(chan func(), 1)
	go func() {
		rel2, err := b.AcquireWarmupExec(context.Background())
		if err == nil {
			acquiredSecond <- rel2
		}
	}()

	select {
	case <-acquiredSecond:
		t.Fatal("前台 5s 活跃窗内 P1 不应并发执行第 2 个任务")
	case <-time.After(40 * time.Millisecond):
	}

	rel1()
	select {
	case rel2 := <-acquiredSecond:
		rel2()
	case <-time.After(time.Second):
		t.Fatal("释放首个 P1 槽后等待方应立即获得执行权")
	}

	// 前台窗结束后允许并发 > 1。
	clk.Advance(6 * time.Second)
	r1, err := b.AcquireWarmupExec(context.Background())
	if err != nil {
		t.Fatalf("空闲态获取第 1 个槽失败: %v", err)
	}
	defer r1()
	r2, err := b.AcquireWarmupExec(context.Background())
	if err != nil {
		t.Fatalf("空闲态获取第 2 个槽失败: %v", err)
	}
	defer r2()
}

func TestP2YieldsToScannerThumbnailsAndCancels(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	var scanning atomic.Bool
	var thumbBusy atomic.Bool
	var waitCount atomic.Int32

	b := New(Options{
		Now:                   clk.Now,
		BackfillYieldInterval: 5 * time.Millisecond,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			if waitCount.Add(1) == 1 {
				scanning.Store(false)
			}
			return ctx.Err()
		},
	})
	b.SetScanProbe(scanning.Load)
	b.SetThumbProbe(thumbBusy.Load)

	scanning.Store(true)
	if ok, reason := b.CanRunBackfill(); ok || reason != "scanning" {
		t.Fatalf("扫描进行中应暂停 P2: ok=%v reason=%q", ok, reason)
	}
	if err := b.WaitBackfillReady(context.Background()); err != nil {
		t.Fatalf("扫描结束后应恢复 P2: %v", err)
	}
	if waitCount.Load() != 1 {
		t.Fatalf("等待让路次数 = %d, want 1", waitCount.Load())
	}

	thumbBusy.Store(true)
	if ok, reason := b.CanRunBackfill(); ok || reason != "thumbnail" {
		t.Fatalf("缩略图忙碌时应暂停 P2: ok=%v reason=%q", ok, reason)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.WaitBackfillReady(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("ctx 取消应立即返回 Canceled, got %v", err)
	}
}

func TestRateLimitedReaderThrottlesAndChecksPause(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	var totalSleep time.Duration
	var pauseChecks int

	data := bytes.Repeat([]byte("a"), 1024*1024) // 1 MiB
	reader := newRateLimitedReaderWithHooks(
		context.Background(),
		bytes.NewReader(data),
		512*1024, // 512 KiB/s
		128*1024, // 128 KiB/chunk
		func(ctx context.Context) error {
			pauseChecks++
			return ctx.Err()
		},
		clk.Now,
		func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			totalSleep += d
			clk.Advance(d)
			return nil
		},
	)

	got, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll 失败: %v", err)
	}
	if len(got) != len(data) {
		t.Fatalf("读取长度 = %d, want %d", len(got), len(data))
	}
	if pauseChecks < 8 {
		t.Fatalf("分块让路检查次数过少: got %d, want >= 8", pauseChecks)
	}
	// 1 MiB @ 512 KiB/s，初始 burst=128 KiB，预期总睡眠约 1.75s。
	if totalSleep < 1500*time.Millisecond || totalSleep > 2100*time.Millisecond {
		t.Fatalf("限速睡眠时长异常: got %v, want ~1.75s", totalSleep)
	}
}

func TestRateLimitedReaderRespectsContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := NewRateLimitedReader(ctx, bytes.NewReader([]byte("hello")), RateBytesPerSec(50), nil)
	buf := make([]byte, 16)
	_, err := r.Read(buf)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后 Read 应返回 context.Canceled, got %v", err)
	}
}
