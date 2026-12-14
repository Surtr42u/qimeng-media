//go:build windows

package mediawrite

import "syscall"

func platformFileBusyErr() error {
	// Win32 ERROR_SHARING_VIOLATION (32)
	return syscall.Errno(32)
}
