//go:build windows

package filing

import (
	"errors"
	"syscall"
)

const (
	// winErrorSharingViolation 是 Win32 ERROR_SHARING_VIOLATION（MSDN 系统错误码 32）：
	// 另一进程（如下载器）仍持有文件句柄导致打开/重命名被拒。
	winErrorSharingViolation syscall.Errno = 32
	// winErrorLockViolation 是 Win32 ERROR_LOCK_VIOLATION（MSDN 系统错误码 33）：
	// 另一进程锁定了文件字节区间导致读写被拒。
	winErrorLockViolation syscall.Errno = 33
)

// IsFileBusyError 报告 err 是否表示目标文件正被其他进程占用或锁定。
func IsFileBusyError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, winErrorSharingViolation) || errors.Is(err, winErrorLockViolation)
}
