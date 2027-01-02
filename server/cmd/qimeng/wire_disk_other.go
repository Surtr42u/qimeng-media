//go:build windows

package main

import (
	"path/filepath"
	"strings"
)

// mountIdentityKey 在 Windows 上按卷标/UNC 根（大小写不敏感）归并同盘路径，
// 避免同盘多个媒体库重复触发磁盘容量查询并重复累加容量。
func mountIdentityKey(p string) string {
	clean := filepath.Clean(p)
	if vol := strings.ToLower(filepath.VolumeName(clean)); vol != "" {
		return "vol:" + vol
	}
	return "path:" + strings.ToLower(clean)
}
