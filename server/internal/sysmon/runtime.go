package sysmon

import (
	"os"
	"runtime"
	"runtime/metrics"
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
// 使用无 STW 的 runtime/metrics 替代 runtime.ReadMemStats，避免 3s 面板轮询
// 周期性触发 Stop-The-World 抖动；栈上定长采样数组零堆分配。
// dbPath 为空或文件不存在时对应字节数返回 0，不报错。
func CollectRuntimeStats(dbPath string) RuntimeStats {
	// 与 runtime.MemStats 口径对齐：
	//   - HeapAlloc = /memory/classes/heap/objects:bytes
	//   - HeapSys   = objects + unused + free + released
	//   - NumGC     = /gc/cycles/total:gc-cycles
	samples := [5]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
	}
	metrics.Read(samples[:])

	heapAlloc := sampleUint64(samples[0])
	heapSys := heapAlloc + sampleUint64(samples[1]) + sampleUint64(samples[2]) + sampleUint64(samples[3])
	stats := RuntimeStats{
		Goroutines:     runtime.NumGoroutine(),
		HeapAllocBytes: int64(heapAlloc),
		HeapSysBytes:   int64(heapSys),
		NumGC:          int64(sampleUint64(samples[4])),
	}
	path := strings.TrimSpace(dbPath)
	if path == "" || path == ":memory:" {
		return stats
	}
	stats.DBBytes = statFileSize(path)
	stats.WALBytes = statFileSize(path + "-wal")
	return stats
}

func sampleUint64(s metrics.Sample) uint64 {
	if s.Value.Kind() == metrics.KindUint64 {
		return s.Value.Uint64()
	}
	return 0
}

func statFileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}
