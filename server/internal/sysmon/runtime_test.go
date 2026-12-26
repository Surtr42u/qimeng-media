package sysmon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCollectRuntimeStats(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "qimeng.db")
	if err := os.WriteFile(dbPath, make([]byte, 1234), 0o600); err != nil {
		t.Fatalf("写主库测试文件失败: %v", err)
	}
	if err := os.WriteFile(dbPath+"-wal", make([]byte, 567), 0o600); err != nil {
		t.Fatalf("写 WAL 测试文件失败: %v", err)
	}

	got := CollectRuntimeStats(dbPath)
	if got.Goroutines <= 0 || got.HeapAllocBytes <= 0 || got.HeapSysBytes < got.HeapAllocBytes || got.NumGC < 0 {
		t.Errorf("运行时采样异常: %+v", got)
	}
	if got.DBBytes != 1234 || got.WALBytes != 567 {
		t.Errorf("文件字节数 = (%d, %d)，期望 (1234, 567)", got.DBBytes, got.WALBytes)
	}

	missing := CollectRuntimeStats(filepath.Join(dir, "missing.db"))
	if missing.DBBytes != 0 || missing.WALBytes != 0 {
		t.Errorf("不存在文件应返回 0，得到 (%d, %d)", missing.DBBytes, missing.WALBytes)
	}
}
