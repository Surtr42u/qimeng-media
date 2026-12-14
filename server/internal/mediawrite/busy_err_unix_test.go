//go:build !windows

package mediawrite

import "syscall"

func platformFileBusyErr() error {
	return syscall.EBUSY
}
