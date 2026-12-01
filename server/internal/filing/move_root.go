package filing

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const (
	// caseRenameTmpPrefix / caseRenameTmpSuffix 用于 Windows / 不区分大小写文件系统上
	// 仅大小写改名（abc.png -> ABC.png）的两步中转名；以 '.' 开头且后缀 .tmp 均在扫描白名单外。
	caseRenameTmpPrefix = ".qimeng-case-rename-"
	caseRenameTmpSuffix = ".tmp"
)

// rootRename 是包内可注入的根内改名原语（生产恒为 (*os.Root).Rename），
// 供单测确定性模拟两步大小写改名的第二步失败并验证自动回滚。
var rootRename = func(root *os.Root, oldname, newname string) error {
	return root.Rename(oldname, newname)
}

// isCaseOnlyPathPair 判断两个规范相对路径是否位于同一目录且仅文件名大小写不同。
func isCaseOnlyPathPair(source, target string) bool {
	if source == target {
		return false
	}
	return filepath.Dir(source) == filepath.Dir(target) &&
		strings.EqualFold(filepath.Base(source), filepath.Base(target))
}

// IsCaseOnlySameFileInRoot 判断 source 与 target 在已打开的 os.Root 内是否为同目录、
// 仅文件名大小写不同且指向同一物理文件（Windows/macOS 不区分大小写文件系统场景）。
// 跨目录或指向不同物理文件一律返回 false，严守防覆写红线。
func IsCaseOnlySameFileInRoot(root *os.Root, source, target string) (bool, error) {
	if root == nil || !isCaseOnlyPathPair(source, target) {
		return false, nil
	}
	srcInfo, err := root.Lstat(source)
	if err != nil {
		return false, err
	}
	dstInfo, err := root.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(srcInfo, dstInfo), nil
}

// RenameInRoot 在已授权根内改名，显式拒绝已存在目标（含悬空链接）。
// 调用方持库锁并负责业务路径校验；回滚也必须走相同保护，不能覆盖新投放原件。
// 当 source 与 target 位于同目录、仅大小写不同且经 os.SameFile 确认为同一物理文件时
// （Windows / 不区分大小写文件系统），执行可恢复两步改名（source -> 临时名 -> target），
// 第二步失败自动回滚回原名；跨目录或非同一文件仍严守防覆盖拒绝。
// Lstat→Rename 仍不是跨进程原子 no-replace，外部并发写入边界见 SECURITY/ADR-0038。
func RenameInRoot(root *os.Root, source, target string) error {
	dstInfo, err := root.Lstat(target)
	if err == nil {
		if isCaseOnlyPathPair(source, target) {
			srcInfo, srcErr := root.Lstat(source)
			if srcErr == nil && os.SameFile(srcInfo, dstInfo) {
				return caseOnlyTwoStepRename(root, source, target)
			}
		}
		return ErrMoveTargetExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: 检查根内目标: %w", ErrMoveDidNotCreateTarget, err)
	}
	if err := rootRename(root, source, target); err != nil {
		return fmt.Errorf("%w: 根内改名: %w", ErrMoveDidNotCreateTarget, err)
	}
	return nil
}

// caseOnlyTwoStepRename 在同卷同目录内通过唯一临时名完成可恢复两步大小写改名。
func caseOnlyTwoStepRename(root *os.Root, source, target string) error {
	tmpRel := caseRenameTempRel(source)
	if _, err := root.Lstat(tmpRel); err == nil {
		return fmt.Errorf("%w: 大小写改名临时名冲突: %s", ErrMoveDidNotCreateTarget, tmpRel)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: 检查大小写改名临时名: %w", ErrMoveDidNotCreateTarget, err)
	}
	if err := rootRename(root, source, tmpRel); err != nil {
		return fmt.Errorf("%w: 大小写改名暂存: %w", ErrMoveDidNotCreateTarget, err)
	}
	// 第一步移走 source 后复核 target 是否仍存在：防御 Linux 同 inode 硬链接或极端并发抢名覆写。
	if _, err := root.Lstat(target); err == nil {
		if rbErr := rootRename(root, tmpRel, source); rbErr != nil {
			return errors.Join(
				ErrMoveTargetExists,
				fmt.Errorf("大小写改名回滚原名失败（临时文件保留在 %s）: %w", tmpRel, rbErr),
			)
		}
		return ErrMoveTargetExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		if rbErr := rootRename(root, tmpRel, source); rbErr != nil {
			return errors.Join(
				fmt.Errorf("大小写改名复核目标失败: %w", err),
				fmt.Errorf("大小写改名回滚原名失败（临时文件保留在 %s）: %w", tmpRel, rbErr),
			)
		}
		return fmt.Errorf("%w: 复核大小写改名目标: %w", ErrMoveDidNotCreateTarget, err)
	}
	if err := rootRename(root, tmpRel, target); err != nil {
		if rbErr := rootRename(root, tmpRel, source); rbErr != nil {
			return errors.Join(
				fmt.Errorf("大小写改名落位失败: %w", err),
				fmt.Errorf("大小写改名回滚原名失败（临时文件保留在 %s）: %w", tmpRel, rbErr),
			)
		}
		return fmt.Errorf("%w: 大小写改名落位（已回滚原名）: %w", ErrMoveDidNotCreateTarget, err)
	}
	return nil
}

func caseRenameTempRel(source string) string {
	name := caseRenameTmpPrefix + uuid.NewString() + caseRenameTmpSuffix
	dir := filepath.Dir(source)
	if dir == "." || dir == "" {
		return name
	}
	return filepath.Join(dir, name)
}
