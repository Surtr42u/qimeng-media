package store

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
)

func TestEnsureInstanceIDPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "instance.db")

	conn1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if err := Migrate(conn1); err != nil {
		_ = conn1.Close()
		t.Fatalf("Migrate 失败: %v", err)
	}

	id1, err := EnsureInstanceID(ctx, conn1)
	if err != nil {
		_ = conn1.Close()
		t.Fatalf("首次 EnsureInstanceID 失败: %v", err)
	}
	parsed, err := uuid.Parse(id1)
	if err != nil {
		_ = conn1.Close()
		t.Fatalf("instanceId 不是合法 UUID: %q (%v)", id1, err)
	}
	if parsed.Version() != 4 {
		_ = conn1.Close()
		t.Fatalf("instanceId 期望 UUID v4，实际 v%d (%q)", parsed.Version(), id1)
	}

	id2, err := EnsureInstanceID(ctx, conn1)
	if err != nil {
		_ = conn1.Close()
		t.Fatalf("二次 EnsureInstanceID 失败: %v", err)
	}
	if id2 != id1 {
		_ = conn1.Close()
		t.Fatalf("同连接二次调用不一致: %q != %q", id2, id1)
	}
	if err := conn1.Close(); err != nil {
		t.Fatalf("关闭首次连接失败: %v", err)
	}

	conn2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("重开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn2.Close() })

	id3, err := EnsureInstanceID(ctx, conn2)
	if err != nil {
		t.Fatalf("重开后 EnsureInstanceID 失败: %v", err)
	}
	if id3 != id1 {
		t.Fatalf("重启后 instanceId 漂移: %q != %q", id3, id1)
	}

	var stored string
	if err := conn2.QueryRowContext(ctx, `SELECT value FROM kv_settings WHERE key = ?`, InstanceIDSettingKey).Scan(&stored); err != nil {
		t.Fatalf("读取 kv_settings 失败: %v", err)
	}
	if stored != id1 {
		t.Fatalf("kv_settings 持久化值不匹配: %q != %q", stored, id1)
	}
}

func TestEnsureInstanceIDConcurrentIdempotent(t *testing.T) {
	ctx := context.Background()
	conn, _ := openTestDB(t)

	const workers = 24
	start := make(chan struct{})
	results := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = EnsureInstanceID(ctx, conn)
		}(i)
	}
	close(start)
	wg.Wait()

	var first string
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("并发协程 %d 失败: %v", i, errs[i])
		}
		if results[i] == "" {
			t.Fatalf("并发协程 %d 返回空 instanceId", i)
		}
		if first == "" {
			first = results[i]
		} else if results[i] != first {
			t.Fatalf("并发初始化返回不同值: [%d]=%q != %q", i, results[i], first)
		}
	}
	if parsed, err := uuid.Parse(first); err != nil || parsed.Version() != 4 {
		t.Fatalf("并发初始化结果不是合法 UUID v4: %q (%v)", first, err)
	}
}

func TestEnsureInstanceIDNilConn(t *testing.T) {
	if _, err := EnsureInstanceID(context.Background(), nil); err == nil {
		t.Fatal("nil 连接应返回错误")
	}
}
