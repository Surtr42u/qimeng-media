//go:build windows

package filing

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

func TestIsFileBusyErrorWindows(t *testing.T) {
	if IsFileBusyError(nil) {
		t.Fatal("nil 不应判定为文件忙")
	}
	if IsFileBusyError(errors.New("unrelated")) {
		t.Fatal("无关错误不应判定为文件忙")
	}
	if IsFileBusyError(syscall.ENOENT) {
		t.Fatal("ENOENT 不应判定为文件忙")
	}
	if !IsFileBusyError(winErrorSharingViolation) {
		t.Fatal("ERROR_SHARING_VIOLATION (32) 应判定为文件忙")
	}
	if !IsFileBusyError(winErrorLockViolation) {
		t.Fatal("ERROR_LOCK_VIOLATION (33) 应判定为文件忙")
	}
	wrapped := fmt.Errorf("rename failed: %w", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: winErrorSharingViolation})
	if !IsFileBusyError(wrapped) {
		t.Fatal("包装后的 ERROR_SHARING_VIOLATION 应判定为文件忙")
	}
}
