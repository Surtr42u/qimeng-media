package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultScannerPollInterval 网络盘可能静默漏事件，零配置仍保持 5 分钟兜底。
const DefaultScannerPollInterval = 5 * time.Minute

// ScannerConfig 扫描调度配置，启动生效；不改变手动扫描或上传即时入库。
type ScannerConfig struct {
	// PollInterval 定期兜底全量扫描周期。默认 DefaultScannerPollInterval（5m）；
	// 设为 0（或环境变量 QIMENG_SCANNER_POLL_INTERVAL=off/0）且 WatchEnabled=true 时
	// 关闭定期全盘轮询以支持本地 NAS 机械盘休眠（监听异常时仍按默认 5m 自动兜底）。
	PollInterval time.Duration `yaml:"poll_interval"`
	WatchEnabled bool          `yaml:"watch_enabled"`
}

func applyScannerEnv(cfg *Config) error {
	if value := strings.TrimSpace(os.Getenv("QIMENG_SCANNER_POLL_INTERVAL")); value != "" {
		if strings.EqualFold(value, "off") || value == "0" {
			cfg.Scanner.PollInterval = 0
		} else {
			interval, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("环境变量 QIMENG_SCANNER_POLL_INTERVAL 不是合法时长（如 5m、1h 或 off/0）: %w", err)
			}
			cfg.Scanner.PollInterval = interval
		}
	}
	if value := os.Getenv("QIMENG_SCANNER_WATCH_ENABLED"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return fmt.Errorf("环境变量 QIMENG_SCANNER_WATCH_ENABLED 不是合法布尔值: %w", err)
		}
		cfg.Scanner.WatchEnabled = enabled
	}
	return nil
}
