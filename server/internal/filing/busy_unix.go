//go:build !windows

package filing

import (
	"errors"
	"syscall"
)

// IsFileBusyError 报告 err 是否表示目标文件正被其他进程占用或锁定。
func IsFileBusyError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ETXTBSY) || errors.Is(err, syscall.EBUSY)
}
