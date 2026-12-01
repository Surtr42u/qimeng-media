package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHashBackfillConfigDefaultsAndYAML(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("默认加载失败: %v", err)
	}
	if cfg.HashBackfill.RateMBps != DefaultHashBackfillRateMBps {
		t.Fatalf("默认 rate_mbps = %d, want %d", cfg.HashBackfill.RateMBps, DefaultHashBackfillRateMBps)
	}

	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(yamlPath, []byte("hash_backfill:\n  rate_mbps: 120\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(yamlPath)
	if err != nil {
		t.Fatalf("YAML 加载失败: %v", err)
	}
	if cfg.HashBackfill.RateMBps != 120 {
		t.Fatalf("YAML rate_mbps = %d, want 120", cfg.HashBackfill.RateMBps)
	}

	// YAML <=0 回落默认，超上限收敛到 500。
	if err := os.WriteFile(yamlPath, []byte("hash_backfill:\n  rate_mbps: 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(yamlPath)
	if err != nil || cfg.HashBackfill.RateMBps != DefaultHashBackfillRateMBps {
		t.Fatalf("YAML 0 应回落默认: rate=%d err=%v", cfg.HashBackfill.RateMBps, err)
	}

	if err := os.WriteFile(yamlPath, []byte("hash_backfill:\n  rate_mbps: 999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(yamlPath)
	if err != nil || cfg.HashBackfill.RateMBps != MaxHashBackfillRateMBps {
		t.Fatalf("YAML 超上限应收敛到 %d: rate=%d err=%v", MaxHashBackfillRateMBps, cfg.HashBackfill.RateMBps, err)
	}
}

func TestHashBackfillEnvOverrideAndValidation(t *testing.T) {
	t.Run("valid env overrides yaml", func(t *testing.T) {
		dir := t.TempDir()
		yamlPath := filepath.Join(dir, "config.yaml")
		if err := os.WriteFile(yamlPath, []byte("hash_backfill:\n  rate_mbps: 80\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("QIMENG_HASH_BACKFILL_MBPS", "200")
		cfg, err := Load(yamlPath)
		if err != nil {
			t.Fatalf("合法 env 应通过: %v", err)
		}
		if cfg.HashBackfill.RateMBps != 200 {
			t.Fatalf("env rate_mbps = %d, want 200", cfg.HashBackfill.RateMBps)
		}
	})

	for _, bad := range []string{"0", "-10", "501", "abc", "50.5"} {
		t.Run("invalid_"+bad, func(t *testing.T) {
			t.Setenv("QIMENG_HASH_BACKFILL_MBPS", bad)
			if _, err := Load(""); err == nil {
				t.Fatalf("非法环境变量 QIMENG_HASH_BACKFILL_MBPS=%q 必须拒绝启动", bad)
			}
		})
	}
}
