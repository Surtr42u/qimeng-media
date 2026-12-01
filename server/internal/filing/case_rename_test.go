package filing

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenameInRootCaseOnlyRename 验证同目录仅大小写改名（abc.png -> ABC.png）：
// 在 Windows / 不区分大小写文件系统上走两步可恢复改名，在 Linux 区分大小写文件系统上直接改名；
// 两侧均经 ReadDir 校验磁盘真实目录项精确等于 "ABC.png" 且无残留临时文件。
func TestRenameInRootCaseOnlyRename(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "nested")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("case-only-rename-content")
	if err := os.WriteFile(filepath.Join(sub, "abc.png"), payload, 0o600); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(root)

	srcRel := filepath.Join("nested", "abc.png")
	dstRel := filepath.Join("nested", "ABC.png")
	if err := RenameInRoot(root, srcRel, dstRel); err != nil {
		t.Fatalf("仅大小写改名失败: %v", err)
	}

	entries, err := os.ReadDir(sub)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "ABC.png" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("磁盘目录项应精确为 [ABC.png], got %v", names)
	}
	got, err := os.ReadFile(filepath.Join(sub, "ABC.png"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("改名后文件内容损坏: got=%q err=%v", string(got), err)
	}
}

// TestCaseOnlyTwoStepRenameRollbackOnSecondStepFailure 锁定两步大小写改名第二步失败时
// 自动回滚回原名、原文件内容完整且无残留临时文件。
func TestCaseOnlyTwoStepRenameRollbackOnSecondStepFailure(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("rollback-keep-original")
	if err := os.WriteFile(filepath.Join(dir, "abc.png"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(root)

	origRename := rootRename
	calls := 0
	rootRename = func(r *os.Root, oldname, newname string) error {
		calls++
		if calls == 2 {
			return errors.New("simulated step2 rename failure")
		}
		return origRename(r, oldname, newname)
	}
	t.Cleanup(func() { rootRename = origRename })

	err = caseOnlyTwoStepRename(root, "abc.png", "ABC.png")
	if !errors.Is(err, ErrMoveDidNotCreateTarget) {
		t.Fatalf("第二步失败应返回 ErrMoveDidNotCreateTarget, got %v", err)
	}
	if calls != 3 {
		t.Fatalf("应依次执行 暂存→失败→回滚 共 3 次 rename, got %d", calls)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "abc.png" {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("回滚后目录项应恢复为 [abc.png], got %v", names)
	}
	got, err := os.ReadFile(filepath.Join(dir, "abc.png"))
	if err != nil || string(got) != string(payload) {
		t.Fatalf("回滚后原内容受损: got=%q err=%v", string(got), err)
	}
}

// TestRenameInRootCaseOnlyRejectsCrossDirAndDistinctFiles 验证跨目录大小写冲突
// 或区分大小写系统上的不同物理文件仍严格拒绝覆盖。
func TestRenameInRootCaseOnlyRejectsCrossDirAndDistinctFiles(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"dirA", "dirB"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "dirA", "abc.png"), []byte("from-A"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dirB", "ABC.png"), []byte("existing-B"), 0o600); err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(root)

	// 跨目录同名（仅大小写不同）必须是独立文件冲突，严禁覆盖。
	if err := RenameInRoot(root, filepath.Join("dirA", "abc.png"), filepath.Join("dirB", "ABC.png")); !errors.Is(err, ErrMoveTargetExists) {
		t.Fatalf("跨目录大小写冲突应返回 ErrMoveTargetExists, got %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "dirB", "ABC.png")); err != nil || string(got) != "existing-B" {
		t.Fatalf("跨目录已有目标被破坏: got=%q err=%v", string(got), err)
	}

	// 同目录区分大小写文件系统上若两个物理文件各自存在，也必须拒绝覆盖。
	upperPath := filepath.Join(dir, "dirA", "ABC.png")
	if _, err := os.Lstat(upperPath); errors.Is(err, os.ErrNotExist) {
		// 区分大小写文件系统（如 Linux）：创建第二个独立文件验证不覆盖。
		if err := os.WriteFile(upperPath, []byte("distinct-upper"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := RenameInRoot(root, filepath.Join("dirA", "abc.png"), filepath.Join("dirA", "ABC.png")); !errors.Is(err, ErrMoveTargetExists) {
			t.Fatalf("同目录不同物理文件应返回 ErrMoveTargetExists, got %v", err)
		}
		if got, err := os.ReadFile(upperPath); err != nil || !strings.EqualFold(string(got), "distinct-upper") {
			t.Fatalf("已有独立文件被覆盖: got=%q err=%v", string(got), err)
		}
	}
}

// TestCaseOnlyTwoStepRenameRejectsHardLinkTarget 覆盖 P3-1 回归：
// 区分大小写文件系统上若 source 与 target 为同 inode 硬链接，第一步移走 source 后 target 仍存在，
// 必须自动回滚 source 并返回 ErrMoveTargetExists，绝不覆写硬链接目标。
func TestCaseOnlyTwoStepRenameRejectsHardLinkTarget(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "link.png")
	dstPath := filepath.Join(dir, "LINK.png")
	if err := os.WriteFile(srcPath, []byte("hardlink-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dstPath); err == nil {
		// 不区分大小写文件系统上两者本身是同一目录项而非双硬链接，无需重复创建。
		t.Skip("当前文件系统不区分大小写，跳过区分大小写硬链接碰撞回归")
	}
	if err := os.Link(srcPath, dstPath); err != nil {
		t.Skipf("当前环境不支持硬链接: %v", err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseRoot(root)

	if err := RenameInRoot(root, "link.png", "LINK.png"); !errors.Is(err, ErrMoveTargetExists) {
		t.Fatalf("同 inode 硬链接碰撞应返回 ErrMoveTargetExists, got %v", err)
	}
	if _, err := os.Lstat(srcPath); err != nil {
		t.Fatalf("回滚后源硬链接 link.png 应保持完整: %v", err)
	}
	if _, err := os.Lstat(dstPath); err != nil {
		t.Fatalf("目标硬链接 LINK.png 不应被破坏: %v", err)
	}
}
