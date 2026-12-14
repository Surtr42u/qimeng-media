//go:build !windows

package filing

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

func TestIsFileBusyErrorUnix(t *testing.T) {
	if IsFileBusyError(nil) {
		t.Fatal("nil 不应判定为文件忙")
	}
	if IsFileBusyError(errors.New("unrelated")) {
		t.Fatal("无关错误不应判定为文件忙")
	}
	if IsFileBusyError(syscall.ENOENT) {
		t.Fatal("ENOENT 不应判定为文件忙")
	}
	if !IsFileBusyError(syscall.ETXTBSY) {
		t.Fatal("ETXTBSY 应判定为文件忙")
	}
	if !IsFileBusyError(syscall.EBUSY) {
		t.Fatal("EBUSY 应判定为文件忙")
	}
	wrapped := fmt.Errorf("rename failed: %w", &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EBUSY})
	if !IsFileBusyError(wrapped) {
		t.Fatal("包装后的 EBUSY 应判定为文件忙")
	}
}
