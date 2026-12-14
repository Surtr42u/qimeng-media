package sysmon

import (
	"os"
	"runtime"
	"strings"
)

// RuntimeStats 是 Go 运行时内存/协程与 SQLite 库文件体积的只读诊断快照（OBS-4）。
// 仅做 os.Stat 读取文件字节数，绝不向上游返回宿主机文件系统路径。
type RuntimeStats struct {
	Goroutines     int
	HeapAllocBytes int64
	HeapSysBytes   int64
	NumGC          int64
	DBBytes        int64
	WALBytes       int64
}

// CollectRuntimeStats 采集进程内 Go 运行时与 SQLite 主库/WAL 字节数。
// dbPath 为空或文件不存在时对应字节数返回 0，不报错。
func CollectRuntimeStats(dbPath string) RuntimeStats {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	stats := RuntimeStats{
		Goroutines:     runtime.NumGoroutine(),
		HeapAllocBytes: int64(memStats.HeapAlloc),
		HeapSysBytes:   int64(memStats.HeapSys),
		NumGC:          int64(memStats.NumGC),
	}
	path := strings.TrimSpace(dbPath)
	if path == "" || path == ":memory:" {
		return stats
	}
	stats.DBBytes = statFileSize(path)
	stats.WALBytes = statFileSize(path + "-wal")
	return stats
}

func statFileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}
