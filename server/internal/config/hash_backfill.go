package config

import (
	"fmt"
	"os"
	"strconv"
)

const (
	// DefaultHashBackfillRateMBps 是存量 SHA-256 后台补算的默认流式读限速（单位：MiB/s，D-08）。
	// 与 bgbudget.DefaultHashBackfillRateMBps 同值互指（config 不反向依赖业务包，改须双同步）。
	DefaultHashBackfillRateMBps = 50
	// MinHashBackfillRateMBps 是补算限速下限（单位：MiB/s）。
	MinHashBackfillRateMBps = 1
	// MaxHashBackfillRateMBps 是补算限速上限（单位：MiB/s）。
	MaxHashBackfillRateMBps = 500
)

// HashBackfillConfig 是 P2 存量 SHA-256 后台限速补算配置（Phase 4 D-08）。
type HashBackfillConfig struct {
	// RateMBps 是单并发后台补算流式读限速（单位：MiB/s）。
	// YAML <=0 回落 DefaultHashBackfillRateMBps（50），>500 收敛至 500；
	// 环境变量 QIMENG_HASH_BACKFILL_MBPS 须为 1–500 的合法整数，非法值拒绝启动。
	RateMBps int `yaml:"rate_mbps"`
}

func applyHashBackfillEnv(cfg *Config) error {
	if v := os.Getenv("QIMENG_HASH_BACKFILL_MBPS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("环境变量 QIMENG_HASH_BACKFILL_MBPS=%q 不是合法整数: %w", v, err)
		}
		if n < MinHashBackfillRateMBps || n > MaxHashBackfillRateMBps {
			return fmt.Errorf("环境变量 QIMENG_HASH_BACKFILL_MBPS=%q 须为 %d–%d 的正整数", v, MinHashBackfillRateMBps, MaxHashBackfillRateMBps)
		}
		cfg.HashBackfill.RateMBps = n
	}
	return nil
}

func normalizeHashBackfillConfig(cfg *HashBackfillConfig) {
	if cfg.RateMBps <= 0 {
		cfg.RateMBps = DefaultHashBackfillRateMBps
	}
	if cfg.RateMBps > MaxHashBackfillRateMBps {
		cfg.RateMBps = MaxHashBackfillRateMBps
	}
}
