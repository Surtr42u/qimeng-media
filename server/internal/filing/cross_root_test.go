package filing

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCrossRootMoveAndVerifiedCopy(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	payload := []byte("dual-os-root-payload-1234567890")
	if err := os.WriteFile(filepath.Join(srcDir, "a.bin"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	srcRoot, err := os.OpenRoot(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(srcRoot)
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(dstRoot)

	// 1) 双 os.Root 校验复制。
	digest, err := CopyFileVerifiedBetweenRoots(srcRoot, "a.bin", dstRoot, "copy.bin")
	if err != nil {
		t.Fatalf("CopyFileVerifiedBetweenRoots 失败: %v", err)
	}
	sum := sha256.Sum256(payload)
	if digest.Size != int64(len(payload)) || digest.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("摘要不符: %+v", digest)
	}
	// 目标已存在拒绝覆盖。
	if _, err := CopyFileVerifiedBetweenRoots(srcRoot, "a.bin", dstRoot, "copy.bin"); !errors.Is(err, ErrMoveTargetExists) {
		t.Fatalf("重复目标应拒绝覆盖: %v", err)
	}

	// 2) 跨卷回退双 os.Root 复制 + 删源。
	exdev := errors.New("invalid cross-device link")
	if err := MoveFileBetweenRoots(srcRoot, "a.bin", dstRoot, "moved.bin", func(string, string) error { return exdev }); err != nil {
		t.Fatalf("跨卷 MoveFileBetweenRoots 失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(srcDir, "a.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("跨卷移动后源应已删除: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "moved.bin"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("跨卷移动目标内容不符: err=%v", err)
	}

	// 3) 越界与符号链接必须拒绝。
	if err := MoveFileBetweenRoots(dstRoot, "moved.bin", srcRoot, "../escape.bin", nil); !errors.Is(err, ErrMoveDidNotCreateTarget) {
		t.Fatalf("越界目标应拒绝: %v", err)
	}
	linkPath := filepath.Join(dstDir, "sym.bin")
	if err := os.Symlink(filepath.Join(dstDir, "moved.bin"), linkPath); err == nil {
		if _, err := CopyFileVerifiedBetweenRoots(dstRoot, "sym.bin", srcRoot, "out.bin"); !errors.Is(err, ErrSourceNotRegular) {
			t.Fatalf("符号链接源应拒绝复制: %v", err)
		}
		if err := MoveFileBetweenRoots(dstRoot, "sym.bin", srcRoot, "out2.bin", nil); !errors.Is(err, ErrSourceNotRegular) {
			t.Fatalf("符号链接源应拒绝移动: %v", err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("创建符号链接失败: %v", err)
	}
}
