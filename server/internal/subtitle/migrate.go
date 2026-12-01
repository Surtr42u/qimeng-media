package subtitle

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MigrateSidecars 在同一库内资产重命名、替换扩展名/主干或移动后安全迁移同茎外挂字幕（Phase 4 D-11/P4-3c）。
func MigrateSidecars(libraryRoot, oldAbsAsset, newAbsAsset string) (moved []string, warnings []string) {
	return MigrateSidecarsAcrossRoots(libraryRoot, oldAbsAsset, libraryRoot, newAbsAsset)
}

// MigrateSidecarsAcrossRoots 支持同库或跨库（同 kind 重复合并，P4-4）安全迁移同茎外挂字幕。
// 约束：仅操作「5  字幕」镜像目录下的普通字幕文件，跳过符号链接/非常规条目并写入 warnings；
// 目标字幕已存在时绝不覆盖，保留原字幕并在 warnings 中明确提示，绝不静默丢字幕。
func MigrateSidecarsAcrossRoots(oldLibRoot, oldAbsAsset, newLibRoot, newAbsAsset string) (moved []string, warnings []string) {
	moved, _, warnings = MigrateSidecarsWithPairs(oldLibRoot, oldAbsAsset, newLibRoot, newAbsAsset)
	return moved, warnings
}

// MigratedPair 记录单条已迁移外挂字幕的源/目标绝对路径，供事务失败时精确回滚。
type MigratedPair struct {
	OldPath string
	NewPath string
	NewName string
}

// MigrateSidecarsWithPairs 执行外挂字幕迁移并返回精确的源/目标路径对以便调用方回滚。
func MigrateSidecarsWithPairs(oldLibRoot, oldAbsAsset, newLibRoot, newAbsAsset string) (moved []string, pairs []MigratedPair, warnings []string) {
	oldDir, err := Dir(oldLibRoot, oldAbsAsset)
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("无法推导旧外挂字幕目录，请人工核对字幕：%v", err)}
	}
	newDir, err := Dir(newLibRoot, newAbsAsset)
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("无法推导新外挂字幕目录，请人工核对字幕：%v", err)}
	}
	oldStem := strings.TrimSuffix(filepath.Base(oldAbsAsset), filepath.Ext(oldAbsAsset))
	newStem := strings.TrimSuffix(filepath.Base(newAbsAsset), filepath.Ext(newAbsAsset))
	sameDir := filepath.Clean(oldDir) == filepath.Clean(newDir)
	if sameDir && oldStem == newStem {
		return nil, nil, nil
	}

	entries, err := os.ReadDir(oldDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, []string{fmt.Sprintf("读取外挂字幕目录失败，请人工核对字幕：%v", err)}
	}

	type pendingMove struct {
		oldName string
		newName string
	}
	var candidates []pendingMove
	for _, entry := range entries {
		name := entry.Name()
		if _, _, ok := parseName(name, oldStem); !ok {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
			warnings = append(warnings, fmt.Sprintf("跳过非常规或符号链接外挂字幕：%s", name))
			continue
		}
		suffix := strings.TrimPrefix(name, oldStem)
		candidates = append(candidates, pendingMove{oldName: name, newName: newStem + suffix})
	}
	if len(candidates) == 0 {
		return nil, nil, warnings
	}

	srcRoot, err := os.OpenRoot(oldDir)
	if err != nil {
		return nil, nil, append(warnings, fmt.Sprintf("打开旧外挂字幕目录失败：%v", err))
	}
	defer func() { _ = srcRoot.Close() }()

	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return nil, nil, append(warnings, fmt.Sprintf("创建目标外挂字幕目录失败：%v", err))
	}
	dstRoot, err := os.OpenRoot(newDir)
	if err != nil {
		return nil, nil, append(warnings, fmt.Sprintf("打开目标外挂字幕目录失败：%v", err))
	}
	defer func() { _ = dstRoot.Close() }()

	for _, item := range candidates {
		if warn := moveOneSidecar(srcRoot, dstRoot, oldDir, newDir, sameDir, item.oldName, item.newName); warn != "" {
			warnings = append(warnings, warn)
			continue
		}
		moved = append(moved, item.newName)
		pairs = append(pairs, MigratedPair{
			OldPath: filepath.Join(oldDir, item.oldName),
			NewPath: filepath.Join(newDir, item.newName),
			NewName: item.newName,
		})
	}
	return moved, pairs, warnings
}

// RollbackMigratedPairs 在事务失败或启动意图恢复时，倒序把已迁移外挂字幕安全回迁至原位置。
// 复用双 os.Root 校验、// #nosec G703 同盘改名与跨盘复制回退，避免裸 os.Rename 的安全告警与 EXDEV 失败。
func RollbackMigratedPairs(pairs []MigratedPair) []error {
	var errs []error
	for i := len(pairs) - 1; i >= 0; i-- {
		p := pairs[i]
		if p.NewPath == "" || p.OldPath == "" || p.NewPath == p.OldPath {
			continue
		}
		if err := rollbackOneSidecarPair(p); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func rollbackOneSidecarPair(p MigratedPair) error {
	srcDir, srcName := filepath.Dir(p.NewPath), filepath.Base(p.NewPath)
	dstDir, dstName := filepath.Dir(p.OldPath), filepath.Base(p.OldPath)
	srcRoot, err := os.OpenRoot(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("打开字幕回滚源目录(%s): %w", srcDir, err)
	}
	defer func() { _ = srcRoot.Close() }()

	if _, err := srcRoot.Lstat(srcName); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return fmt.Errorf("准备字幕回滚目标目录(%s): %w", dstDir, err)
	}
	dstRoot, err := os.OpenRoot(dstDir)
	if err != nil {
		return fmt.Errorf("打开字幕回滚目标目录(%s): %w", dstDir, err)
	}
	defer func() { _ = dstRoot.Close() }()

	sameDir := filepath.Clean(srcDir) == filepath.Clean(dstDir)
	if warn := moveOneSidecar(srcRoot, dstRoot, srcDir, dstDir, sameDir, srcName, dstName); warn != "" {
		return errors.New(warn)
	}
	return nil
}

func moveOneSidecar(srcRoot, dstRoot *os.Root, oldDir, newDir string, sameDir bool, oldName, newName string) string {
	srcInfo, err := srcRoot.Lstat(oldName)
	if err != nil {
		return fmt.Sprintf("外挂字幕状态异常，未迁移：%s（%v）", oldName, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
		return fmt.Sprintf("跳过非常规或符号链接外挂字幕：%s", oldName)
	}
	caseOnlySame := false
	if dstInfo, statErr := dstRoot.Lstat(newName); statErr == nil {
		if sameDir && os.SameFile(srcInfo, dstInfo) && strings.EqualFold(oldName, newName) && oldName != newName {
			caseOnlySame = true
		} else {
			return fmt.Sprintf("目标外挂字幕已存在，未覆盖：%s（原字幕保留于 %s）", newName, oldName)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Sprintf("检查目标外挂字幕冲突失败：%s（%v）", newName, statErr)
	}

	if sameDir {
		return renameSameDirSidecar(srcRoot, oldName, newName, caseOnlySame)
	}
	return moveCrossDirSidecar(srcRoot, dstRoot, oldDir, newDir, oldName, newName)
}

func renameSameDirSidecar(root *os.Root, oldName, newName string, caseOnlySame bool) string {
	if !caseOnlySame {
		if err := root.Rename(oldName, newName); err != nil {
			return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
		}
		return ""
	}
	tmpName, err := uniqueSidecarTempName(root)
	if err != nil {
		return fmt.Sprintf("迁移外挂字幕生成临时名失败（%s → %s）：%v", oldName, newName, err)
	}
	if err := root.Rename(oldName, tmpName); err != nil {
		return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
	}
	if err := root.Rename(tmpName, newName); err != nil {
		_ = root.Rename(tmpName, oldName)
		return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
	}
	return ""
}

func moveCrossDirSidecar(srcRoot, dstRoot *os.Root, oldDir, newDir, oldName, newName string) string {
	oldAbs := filepath.Join(oldDir, oldName)
	newAbs := filepath.Join(newDir, newName)
	// #nosec G703 -- oldDir/newDir 经 Dir() 锚定在镜像字幕根下，且 oldName/newName 已由双 os.Root Lstat 校验为单段普通字幕文件名。
	if err := os.Rename(oldAbs, newAbs); err == nil {
		return ""
	}
	// 跨分区回退：双 os.Root 安全复制落盘后再删除源字幕。
	srcFile, err := srcRoot.Open(oldName)
	if err != nil {
		return fmt.Sprintf("跨目录打开源外挂字幕失败（%s）：%v", oldName, err)
	}
	defer func() { _ = srcFile.Close() }()
	dstFile, err := dstRoot.OpenFile(newName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Sprintf("跨目录创建目标外挂字幕失败（%s）：%v", newName, err)
	}
	if _, err := io.Copy(dstFile, srcFile); err != nil {
		_ = dstFile.Close()
		_ = dstRoot.Remove(newName)
		return fmt.Sprintf("跨目录复制外挂字幕失败（%s → %s）：%v", oldName, newName, err)
	}
	if err := dstFile.Close(); err != nil {
		_ = dstRoot.Remove(newName)
		return fmt.Sprintf("跨目录落盘外挂字幕失败（%s → %s）：%v", oldName, newName, err)
	}
	if err := srcRoot.Remove(oldName); err != nil {
		return fmt.Sprintf("外挂字幕已复制到 %s，但清理旧字幕 %s 失败：%v", newName, oldName, err)
	}
	return ""
}

func uniqueSidecarTempName(root *os.Root) (string, error) {
	for i := 0; i < 8; i++ {
		var buf [6]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		name := ".qm-sub-rename-" + hex.EncodeToString(buf[:]) + ".tmp"
		if _, err := root.Lstat(name); errors.Is(err, os.ErrNotExist) {
			return name, nil
		}
	}
	return "", errors.New("无法生成唯一临时字幕名")
}
