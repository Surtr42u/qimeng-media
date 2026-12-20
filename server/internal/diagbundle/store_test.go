package diagbundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func strPtr(s string) *string { return &s }

func TestStoreSaveIdempotencyRedactionAndReload(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "diagnostics", "bundles")
	now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	st, err := NewStore(Options{
		Dir: dir,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}

	fakeBearer := "demo" + strings.Repeat("x", 12)
	fakeSerial := "SN" + strings.Repeat("8", 8)
	input := Bundle{
		BundleID:      "bundle_001-a",
		Trigger:       "jank",
		TriggeredAtMs: now.UnixMilli(),
		Summary:       `滑动掉帧 Authorization: Bearer ` + fakeBearer + ` C:\Users\alice\clip.mp4`,
		DeviceModel:   strPtr("Pixel-Test serialNumber=" + fakeSerial),
		Page:          strPtr("/detail?token=demo_secret_token_99"),
		Events: []Event{
			{
				TsMs:   now.UnixMilli() - 100,
				Kind:   "frame",
				Name:   "jank_spike",
				Detail: strPtr("sig=deadbeef1234 /home/alice/private/a.mp4"),
				Page:   strPtr("/app/home"),
			},
		},
	}

	res1, err := st.Save(input)
	if err != nil {
		t.Fatalf("首次 Save 失败: %v", err)
	}
	if res1.Deduplicated || res1.BundleID != input.BundleID || res1.ReceivedAt == "" {
		t.Fatalf("首次 Save 结果异常: %+v", res1)
	}

	// 幂等重复上报不重写、返回 Deduplicated=true 且 receivedAt 保持一致。
	now = now.Add(5 * time.Minute)
	res2, err := st.Save(input)
	if err != nil {
		t.Fatalf("重复 Save 失败: %v", err)
	}
	if !res2.Deduplicated || res2.ReceivedAt != res1.ReceivedAt {
		t.Fatalf("幂等去重结果异常: first=%+v second=%+v", res1, res2)
	}

	// 读取并校验全字段脱敏（落盘文件也不含明文敏感信息）。
	diskRaw, err := os.ReadFile(filepath.Join(dir, "bundle_001-a.json"))
	if err != nil {
		t.Fatalf("读取落盘诊断包失败: %v", err)
	}
	for _, secret := range []string{fakeBearer, fakeSerial, "C:\\Users\\alice", "/home/alice", "demo_secret_token_99", "deadbeef1234"} {
		if strings.Contains(string(diskRaw), secret) {
			t.Fatalf("落盘诊断包泄露敏感信息 %q: %s", secret, string(diskRaw))
		}
	}

	got, err := st.Get("bundle_001-a")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if got.EventCount != 1 || got.SizeBytes != int64(len(diskRaw)) {
		t.Fatalf("Get 计数或大小异常: %+v", got)
	}

	// 模拟重启重新加载磁盘索引。
	reloaded, err := NewStore(Options{Dir: dir})
	if err != nil {
		t.Fatalf("重启 NewStore 失败: %v", err)
	}
	list := reloaded.List(ListFilter{})
	if list.TotalStored != 1 || list.TotalBytes != int64(len(diskRaw)) || len(list.Items) != 1 {
		t.Fatalf("重启后 List 异常: %+v", list)
	}
}

func TestStoreEvictionByCountAndTotalBytes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bundles")
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	step := 0
	st, err := NewStore(Options{
		Dir:        dir,
		MaxBundles: 3,
		Now: func() time.Time {
			step++
			return base.Add(time.Duration(step) * time.Second)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 5; i++ {
		_, err := st.Save(Bundle{
			BundleID:      fmt.Sprintf("b-%d", i),
			Trigger:       "player_stall",
			TriggeredAtMs: base.UnixMilli() + int64(i*1000),
			Summary:       fmt.Sprintf("stall %d", i),
			Events:        []Event{{TsMs: base.UnixMilli(), Kind: "player", Name: "buffer_wait"}},
		})
		if err != nil {
			t.Fatalf("Save b-%d 失败: %v", i, err)
		}
	}
	list := st.List(ListFilter{Limit: 10})
	if list.TotalStored != 3 || len(list.Items) != 3 {
		t.Fatalf("按份数淘汰后应仅保留 3 份: %+v", list)
	}
	if list.Items[0].BundleID != "b-5" || list.Items[2].BundleID != "b-3" {
		t.Fatalf("应按时间保留最新 3 份 (b-5..b-3), got=%v", []string{list.Items[0].BundleID, list.Items[1].BundleID, list.Items[2].BundleID})
	}
	if _, err := st.Get("b-1"); !errors.Is(err, ErrBundleNotFound) {
		t.Fatalf("已淘汰的 b-1 应返回 ErrBundleNotFound, got=%v", err)
	}

	// 再测按总字节上限淘汰。
	stBytes, err := NewStore(Options{
		Dir:           filepath.Join(t.TempDir(), "bytes"),
		MaxBundles:    100,
		MaxTotalBytes: 900,
		Now: func() time.Time {
			step++
			return base.Add(time.Duration(step) * time.Second)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	detail := strings.Repeat("d", 300)
	for i := 1; i <= 4; i++ {
		if _, err := stBytes.Save(Bundle{
			BundleID:      fmt.Sprintf("sz-%d", i),
			Trigger:       "slow_image",
			TriggeredAtMs: base.UnixMilli() + int64(i*1000),
			Summary:       "slow decode",
			Events:        []Event{{TsMs: base.UnixMilli(), Kind: "image", Name: "decode", Detail: &detail}},
		}); err != nil {
			t.Fatalf("Save sz-%d 失败: %v", i, err)
		}
	}
	resBytes := stBytes.List(ListFilter{Limit: 10})
	if resBytes.TotalBytes > 900 || resBytes.TotalStored >= 4 {
		t.Fatalf("按总字节淘汰后应收敛至 <=900B: totalStored=%d totalBytes=%d", resBytes.TotalStored, resBytes.TotalBytes)
	}
}

func TestStoreValidationPathTraversalAndOversize(t *testing.T) {
	st, err := NewStore(Options{Dir: filepath.Join(t.TempDir(), "val")})
	if err != nil {
		t.Fatal(err)
	}
	for _, badID := range []string{"", "../etc", `..\win`, "a/b", "a.b", "space id", strings.Repeat("a", MaxBundleIDLen+1)} {
		if _, err := st.Get(badID); !errors.Is(err, ErrInvalidBundleID) {
			t.Errorf("Get(%q) 应拦截并返回 ErrInvalidBundleID, got=%v", badID, err)
		}
		if _, err := st.Save(Bundle{
			BundleID:      badID,
			Trigger:       "jank",
			TriggeredAtMs: 1000,
			Summary:       "s",
			Events:        []Event{{TsMs: 1000, Kind: "k", Name: "n"}},
		}); !errors.Is(err, ErrInvalidBundleID) {
			t.Errorf("Save(%q) 应拦截并返回 ErrInvalidBundleID, got=%v", badID, err)
		}
	}

	// 超 256 KiB 的单包应返回 ErrBundleTooLarge。
	bigDetail := strings.Repeat("x", MaxEventDetailRunes)
	events := make([]Event, 0, 150)
	for i := 0; i < 150; i++ {
		events = append(events, Event{TsMs: int64(1000 + i), Kind: "frame", Name: "big", Detail: &bigDetail})
	}
	if _, err := st.Save(Bundle{
		BundleID:      "oversize-1",
		Trigger:       "watchdog",
		TriggeredAtMs: 2000,
		Summary:       "too big",
		Events:        events,
	}); !errors.Is(err, ErrBundleTooLarge) {
		t.Fatalf("超 256 KiB 应返回 ErrBundleTooLarge, got=%v", err)
	}
}
