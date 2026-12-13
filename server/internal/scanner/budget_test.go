package scanner

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"qimeng-media/server/internal/bgbudget"
)

// TestScannerBudgetYieldsWhenForegroundActive 验证扫描器接线 bgbudget 后：
// 1) 未接线（nil）或前台空闲时零退避；
// 2) 前台活跃窗内按步进退避温和让路，且扫描入库结果完整准确；
// 3) 退避期间收到 ctx 取消即立刻中止返回。
func TestScannerBudgetYieldsWhenForegroundActive(t *testing.T) {
	env := newTestEnv(t, nil)
	env.writeFile(t, "a.jpg", 128)
	env.writeFile(t, "b.jpg", 256)

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var sleeps []time.Duration
	budget := bgbudget.New(bgbudget.Options{
		Now: func() time.Time { return now },
		Sleep: func(ctx context.Context, d time.Duration) error {
			mu.Lock()
			sleeps = append(sleeps, d)
			mu.Unlock()
			return ctx.Err()
		},
	})
	env.s.SetBudget(budget)

	readSleeps := func() []time.Duration {
		mu.Lock()
		defer mu.Unlock()
		return append([]time.Duration(nil), sleeps...)
	}

	// 前台空闲：0 次退避
	res1, err := env.s.Scan(context.Background(), env.lib)
	if err != nil {
		t.Fatalf("前台空闲扫描失败: %v", err)
	}
	if res1.Added != 2 || len(readSleeps()) != 0 {
		t.Fatalf("前台空闲期望 added=2 且 0 次让路，实际 added=%d sleeps=%v", res1.Added, readSleeps())
	}

	// 前台活跃：新增两个文件应触发步进让路（200ms, 400ms）且不丢入库
	budget.TouchForeground()
	env.writeFile(t, "c.jpg", 300)
	env.writeFile(t, "d.jpg", 400)
	res2, err := env.s.Scan(context.Background(), env.lib)
	if err != nil {
		t.Fatalf("前台活跃扫描失败: %v", err)
	}
	if res2.Added != 2 {
		t.Fatalf("前台活跃扫描新增计数不符: got %d want 2", res2.Added)
	}
	wantSleeps := []time.Duration{bgbudget.DefaultWarmupStepBackoff, 2 * bgbudget.DefaultWarmupStepBackoff}
	gotSleeps := readSleeps()
	if len(gotSleeps) != len(wantSleeps) || gotSleeps[0] != wantSleeps[0] || gotSleeps[1] != wantSleeps[1] {
		t.Fatalf("让路退避序列 = %v, want %v", gotSleeps, wantSleeps)
	}

	// 退避期间 ctx 取消：立即停止并返回 context.Canceled
	ctx, cancel := context.WithCancel(context.Background())
	cancelBudget := bgbudget.New(bgbudget.Options{
		Now: func() time.Time { return now },
		Sleep: func(ctx context.Context, _ time.Duration) error {
			cancel()
			return ctx.Err()
		},
	})
	cancelBudget.TouchForeground()
	env.s.SetBudget(cancelBudget)
	env.writeFile(t, "e.jpg", 500)
	if _, err := env.s.Scan(ctx, env.lib); !errors.Is(err, context.Canceled) {
		t.Fatalf("让路期间取消期望 context.Canceled，得到 %v", err)
	}
}
