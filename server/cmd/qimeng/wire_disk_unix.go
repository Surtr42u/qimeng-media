//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// mountIdentityKey 返回路径所在文件系统设备标识，用于在 /system/status 采集磁盘容量前
// 按底层卷/设备去重，避免同盘多个媒体库重复触发 statfs(2) 并在前端累加同一块盘的容量。
func mountIdentityKey(p string) string {
	clean := filepath.Clean(p)
	if fi, err := os.Stat(clean); err == nil {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("dev:%d", st.Dev)
		}
	}
	return "path:" + clean
}
