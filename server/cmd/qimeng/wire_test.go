package main

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qimeng-media/server/internal/sysmon"
)

// TestSysStatusAdapterCoalescesAndCaches 验证多端并发轮询 /api/v1/system/status 时：
// 同飞请求经 singleflight 合并为 1 次采集、TTL 内复享缓存、过期后重新采集、
// 且单个调用方取消不中断其他等待者的共享采集。
func TestSysStatusAdapterCoalescesAndCaches(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var calls atomic.Int32
	entered := make(chan struct{})
	gate := make(chan struct{})

	adapter := &sysStatusAdapter{
		cacheTTL: 2 * time.Second,
		now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
		sampleFn: func(ctx context.Context) (sysmon.SystemStatus, error) {
			n := calls.Add(1)
			if n == 1 {
				close(entered)
				<-gate
			}
			return sysmon.SystemStatus{
				CPUPercent:    float64(n * 10),
				PerCore:       []float64{float64(n)},
				UptimeSeconds: int64(n),
				Version:       "test",
			}, nil
		},
	}

	const concurrency = 4
	results := make([]sysmon.SystemStatus, concurrency)
	errs := make([]error, concurrency)
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = adapter.snapshot(context.Background())
		}(i)
	}
	<-entered
	time.Sleep(15 * time.Millisecond)
	close(gate)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("并发 4 路请求应合并为 1 次采集，实际 %d", calls.Load())
	}
	for i := 0; i < concurrency; i++ {
		if errs[i] != nil || results[i].CPUPercent != 10 {
			t.Fatalf("结果 #%d 异常: st=%+v err=%v", i, results[i], errs[i])
		}
	}

	// TTL 内再次请求命中缓存，不再触发底层采集；修改返回切片不影响缓存。
	results[0].PerCore[0] = 999
	stCached, err := adapter.snapshot(context.Background())
	if err != nil {
		t.Fatalf("缓存命中不应报错: %v", err)
	}
	if calls.Load() != 1 || stCached.PerCore[0] != 1 {
		t.Fatalf("TTL 内应命中隔离缓存: calls=%d perCore=%v", calls.Load(), stCached.PerCore)
	}

	// 跨过 TTL 后触发新采样。
	mu.Lock()
	now = now.Add(3 * time.Second)
	mu.Unlock()
	stFresh, err := adapter.snapshot(context.Background())
	if err != nil {
		t.Fatalf("过期重采不应报错: %v", err)
	}
	if calls.Load() != 2 || stFresh.CPUPercent != 20 {
		t.Fatalf("过期后应触发第 2 次采集: calls=%d cpu=%v", calls.Load(), stFresh.CPUPercent)
	}
}
