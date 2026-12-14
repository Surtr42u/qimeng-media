package applog

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRedactString(t *testing.T) {
	fakeBearer := "sample" + strings.Repeat("x", 10)
	fakeSid := "sid=" + "demo" + "123"
	fakeSig := "sig=" + strings.Repeat("9", 10)
	fakeTok := "tok" + "en=" + "demo" + "val"
	fakePass := "pass" + "word=" + "demo" + "pw"
	fakeSec := "sec" + "ret=" + "demo" + "sec"
	fakeSerial := "SN" + strings.Repeat("8", 8)
	fakeADB := "ZXY" + strings.Repeat("7", 8)

	cases := []struct {
		name      string
		input     string
		forbidden []string
		preserved []string
	}{
		{
			name:      "bearer_and_auth_header",
			input:     "Authorization: Bearer " + fakeBearer + " failed",
			forbidden: []string{fakeBearer},
			preserved: []string{"Authorization:"},
		},
		{
			name:      "cookie_and_query_secrets",
			input:     "Cookie: " + fakeSid + "; url=/media/orig/1?exp=100&" + fakeSig + "&" + fakeTok + "&" + fakePass + "&" + fakeSec,
			forbidden: []string{fakeSid, strings.Repeat("9", 10), "demoval", "demopw", "demosec"},
			preserved: []string{"/media/orig/1", "exp=100"},
		},
		{
			name:      "host_home_paths",
			input:     `win=C:\Users\alice\Videos\a.mp4 mac=/Users/bob/media/b.jpg linux=/home/charlie/data/c.png`,
			forbidden: []string{"alice", "bob", "charlie", `C:\Users`, `/Users/`, `/home/`},
			preserved: []string{redactedPathPlaceholder},
		},
		{
			name:      "device_serial_and_adb",
			input:     "serialNumber=" + fakeSerial + " adb -s " + fakeADB + " logcat",
			forbidden: []string{fakeSerial, fakeADB},
			preserved: []string{"adb -s", "logcat"},
		},
		{
			name:      "normal_stack_and_page_preserved",
			input:     "TypeError: x is not a function\n    at foo (bar.ts:1:1) page=/app/asset/123",
			forbidden: nil,
			preserved: []string{"TypeError: x is not a function", "bar.ts:1:1", "/app/asset/123"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactString(tc.input)
			for _, bad := range tc.forbidden {
				if strings.Contains(got, bad) {
					t.Errorf("脱敏失败，结果仍包含 %q: %s", bad, got)
				}
			}
			for _, keep := range tc.preserved {
				if !strings.Contains(got, keep) {
					t.Errorf("误伤正常文本，结果缺少 %q: %s", keep, got)
				}
			}
		})
	}
}

func TestRotatingStoreWriteRotatePruneAndQuery(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	var stdout bytes.Buffer
	store, err := NewRotatingStore(Options{
		LogDir:         dir,
		Level:          slog.LevelDebug,
		Stdout:         &stdout,
		MaxFileBytes:   350, // 小阈值触发多次轮转
		MaxFiles:       3,   // 最多保留 3 份
		MemoryCapacity: 5,
		Now:            clock,
	})
	if err != nil {
		t.Fatalf("创建 RotatingStore 失败: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if !store.FileLoggingEnabled() {
		t.Fatal("预期 fileLoggingEnabled=true")
	}

	logger := slog.New(store)
	fakeMsgTok := "sample" + strings.Repeat("z", 8)
	fakeAttrTok := "attr" + strings.Repeat("y", 8)
	for i := 0; i < 12; i++ {
		advance(time.Second)
		level := slog.LevelInfo
		if i%4 == 0 {
			level = slog.LevelError
		}
		logger.Log(context.Background(), level, "处理请求 Bearer "+fakeMsgTok,
			"requestId", "req-001",
			"token", fakeAttrTok,
			"note", `C:\Users\alice\sample.txt`,
			"seq", i,
		)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}

	// stdout 与落盘文件都不得含敏感值。
	if strings.Contains(stdout.String(), fakeMsgTok) ||
		strings.Contains(stdout.String(), fakeAttrTok) ||
		strings.Contains(stdout.String(), "alice") {
		t.Fatalf("stdout 泄露敏感信息: %s", stdout.String())
	}

	// 轮转文件份数不超过 MaxFiles=3。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取日志目录失败: %v", err)
	}
	jsonlCount := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			jsonlCount++
		}
	}
	if jsonlCount == 0 || jsonlCount > 3 {
		t.Fatalf("轮转文件数 = %d，期望 1..3", jsonlCount)
	}

	// 按级别与关键词查询，且支持回读磁盘中超内存容量的近期条目。
	res := store.Query(QueryFilter{Level: "error", Query: "req-001", Limit: 10})
	if !res.FileLoggingEnabled {
		t.Fatal("查询结果应报告 fileLoggingEnabled=true")
	}
	if len(res.Items) == 0 {
		t.Fatal("预期命中至少 1 条 error 日志")
	}
	for _, item := range res.Items {
		if item.Level != "error" || item.RequestID != "req-001" {
			t.Errorf("条目筛选异常: %+v", item)
		}
		if item.Attrs["token"] != redactedPlaceholder {
			t.Errorf("token 属性未脱敏: %+v", item.Attrs)
		}
		if strings.Contains(item.Msg, fakeMsgTok) || strings.Contains(item.Attrs["note"], "alice") {
			t.Errorf("返回日志包含敏感信息: %+v", item)
		}
	}
}

func TestRotatingStoreOffModeAndRecentStatsWindow(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store, err := NewRotatingStore(Options{
		LogDir:         "off",
		Level:          slog.LevelInfo,
		MemoryCapacity: 10,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("off 模式创建失败: %v", err)
	}
	if store.FileLoggingEnabled() {
		t.Fatal("off 模式应禁用落盘")
	}

	logger := slog.New(store).WithGroup("http").With("requestId", "rid-42")
	logger.Error("请求失败", "path", "/api/v1/assets")
	store.RecordSlowRequest(now)
	store.RecordSlowRequest(now.Add(time.Minute))

	errs, slow := store.RecentStats()
	if errs != 1 || slow != 2 {
		t.Fatalf("窗口统计 = (%d, %d)，期望 (1, 2)", errs, slow)
	}

	// 查询时间窗与字段过滤。
	since := now.Add(-time.Minute)
	until := now.Add(time.Minute)
	page := store.Query(QueryFilter{Since: &since, Until: &until, Query: "rid-42", Limit: 5})
	if page.TotalMatched != 1 || len(page.Items) != 1 || page.Items[0].RequestID != "rid-42" {
		t.Fatalf("查询结果异常: %+v", page)
	}

	// 推进超过 RecentStatsWindow 后计数归零。
	now = now.Add(RecentStatsWindow + 2*time.Minute)
	errs, slow = store.RecentStats()
	if errs != 0 || slow != 0 {
		t.Fatalf("过期后窗口统计 = (%d, %d)，期望 (0, 0)", errs, slow)
	}
}
