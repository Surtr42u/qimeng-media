package thumbnail

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestWorkerPoolAllTasksComplete 并发提交 100 个任务必须全部完成；
// 其中部分任务返回错误也不许中断池（坏文件不拖垮整批）。
func TestWorkerPoolAllTasksComplete(t *testing.T) {
	var count atomic.Int64
	pool := NewWorkerPool(context.Background(), 4, 128, func(_ context.Context, task Task) error {
		if task.AssetID == "bad" {
			return errors.New("模拟坏文件") // 必须被记录且被跳过，不影响其他任务
		}
		count.Add(1)
		return nil
	}, nil)

	for i := 0; i < 100; i++ {
		id := "ok"
		if i == 50 {
			id = "bad"
		}
		if err := pool.Submit(Task{AssetID: id}); err != nil {
			t.Fatalf("提交任务 %d 失败: %v", i, err)
		}
	}
	pool.Close()

	if got := count.Load(); got != 99 {
		t.Fatalf("期望 99 个正常任务全部完成（1 个坏任务被跳过），实际完成 %d", got)
	}
}

// TestWorkerPoolSubmitAfterClose 关闭后提交必须报 ErrPoolClosed，
// 且重复 Close 安全（不 panic）。
func TestWorkerPoolSubmitAfterClose(t *testing.T) {
	pool := NewWorkerPool(context.Background(), 1, 8, func(context.Context, Task) error {
		return nil
	}, nil)
	pool.Close()
	pool.Close() // 重复关闭必须安全

	if err := pool.Submit(Task{}); !errors.Is(err, ErrPoolClosed) {
		t.Fatalf("关闭后提交应返回 ErrPoolClosed，得到 %v", err)
	}
}

// TestWorkerPoolQueueFullDrops 队列满时 Submit 必须立即丢弃（ErrQueueFull）
// 且不阻塞：单 worker 卡住 + 容量 1 的队列下，第 3 个任务被丢弃、前两个最终完成。
func TestWorkerPoolQueueFullDrops(t *testing.T) {
	started := make(chan struct{})
	gate := make(chan struct{})
	var once sync.Once
	var done atomic.Int64

	pool := NewWorkerPool(context.Background(), 1, 1, func(_ context.Context, _ Task) error {
		once.Do(func() { close(started) }) // 通知测试：worker 已开始处理第 1 个任务
		<-gate                             // 人为卡住 worker，制造队列满条件
		done.Add(1)
		return nil
	}, nil)

	if err := pool.Submit(Task{AssetID: "1"}); err != nil {
		t.Fatalf("提交第 1 个任务失败: %v", err)
	}
	<-started // 等 worker 真正取走第 1 个（此刻队列已空），消除时序竞态

	if err := pool.Submit(Task{AssetID: "2"}); err != nil {
		t.Fatalf("提交第 2 个任务失败: %v", err) // 进入队列（容量 1）
	}

	begin := time.Now()
	if err := pool.Submit(Task{AssetID: "3"}); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("队列满应丢弃并返回 ErrQueueFull，得到 %v", err)
	}
	if elapsed := time.Since(begin); elapsed > time.Second {
		t.Fatalf("Submit 被阻塞了 %v，违背非阻塞红线", elapsed)
	}

	close(gate) // 放行 worker
	pool.Close()
	if got := done.Load(); got != 2 {
		t.Fatalf("期望 1、2 号任务完成、3 号被丢弃（完成 2 个），实际完成 %d", got)
	}
}

// TestWorkerPoolDefaultLowConcurrency 验证 workers<=0 解耦自 runtime.NumCPU()，
// 默认按机械盘友好的 DefaultWarmupConcurrency（2）限流，避免高核数主机打满磁盘 IO。
func TestWorkerPoolDefaultLowConcurrency(t *testing.T) {
	var cur, peak atomic.Int64
	entered := make(chan struct{}, 8)
	release := make(chan struct{})
	pool := NewWorkerPool(context.Background(), 0, 16, func(_ context.Context, _ Task) error {
		n := cur.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		entered <- struct{}{}
		<-release
		cur.Add(-1)
		return nil
	}, nil)
	for i := 0; i < 8; i++ {
		if err := pool.Submit(Task{AssetID: "bg"}); err != nil {
			t.Fatalf("提交任务 %d 失败: %v", i, err)
		}
	}
	// 等满 DefaultWarmupConcurrency 个 worker 进入阻塞，再短暂观测确认不再扩增。
	for i := 0; i < DefaultWarmupConcurrency; i++ {
		<-entered
	}
	time.Sleep(30 * time.Millisecond)
	close(release)
	pool.Close()
	if got := peak.Load(); got != DefaultWarmupConcurrency {
		t.Fatalf("默认后台预热并发峰值 = %d，期望 %d（不得跟随 CPU 核数）", got, DefaultWarmupConcurrency)
	}
}

// TestResolveWarmupConcurrency 锁定后台并发配置的优先级与边界收敛。
func TestResolveWarmupConcurrency(t *testing.T) {
	cases := []struct {
		name string
		opts Options
		want int
	}{
		{"默认机械盘友好值", Options{}, DefaultWarmupConcurrency},
		{"负数回落默认", Options{WarmupConcurrency: -2, Workers: -1}, DefaultWarmupConcurrency},
		{"兼容旧Workers", Options{Workers: 4}, 4},
		{"WarmupConcurrency优先于Workers", Options{Workers: 6, WarmupConcurrency: 1}, 1},
		{"超上限收敛", Options{WarmupConcurrency: 99}, MaxWarmupConcurrency},
		{"旧Workers超上限同样收敛", Options{Workers: 64}, MaxWarmupConcurrency},
	}
	for _, tc := range cases {
		if got := resolveWarmupConcurrency(tc.opts); got != tc.want {
			t.Errorf("%s: resolveWarmupConcurrency(%+v) = %d，期望 %d", tc.name, tc.opts, got, tc.want)
		}
	}
}
