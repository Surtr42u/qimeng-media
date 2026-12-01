package subtitle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MigrateSidecars 在资产重命名、替换扩展名/主干或移动后，安全迁移同茎外挂字幕（Phase 4 D-11/P4-3c）。
//
// 约束：
//   - 仅操作「5  字幕」镜像目录下的普通字幕文件，跳过符号链接或非常规条目并写入 warnings；
//   - 同目录且主干（stem）未变时（如 .mp4 → .mkv），外挂字幕天然继续匹配，直接 no-op；
//   - 目标字幕已存在时绝不覆盖，保留原字幕并在 warnings 中明确提示，绝不静默丢字幕。
func MigrateSidecars(libraryRoot, oldAbsAsset, newAbsAsset string) (moved []string, warnings []string) {
	oldDir, err := Dir(libraryRoot, oldAbsAsset)
	if err != nil {
		return nil, []string{fmt.Sprintf("无法推导旧外挂字幕目录，请人工核对字幕：%v", err)}
	}
	newDir, err := Dir(libraryRoot, newAbsAsset)
	if err != nil {
		return nil, []string{fmt.Sprintf("无法推导新外挂字幕目录，请人工核对字幕：%v", err)}
	}
	oldStem := strings.TrimSuffix(filepath.Base(oldAbsAsset), filepath.Ext(oldAbsAsset))
	newStem := strings.TrimSuffix(filepath.Base(newAbsAsset), filepath.Ext(newAbsAsset))
	sameDir := filepath.Clean(oldDir) == filepath.Clean(newDir)
	if sameDir && oldStem == newStem {
		return nil, nil
	}

	entries, err := os.ReadDir(oldDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{fmt.Sprintf("读取外挂字幕目录失败，请人工核对字幕：%v", err)}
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
		return nil, warnings
	}

	srcRoot, err := os.OpenRoot(oldDir)
	if err != nil {
		return nil, append(warnings, fmt.Sprintf("打开旧外挂字幕目录失败：%v", err))
	}
	defer func() { _ = srcRoot.Close() }()

	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return nil, append(warnings, fmt.Sprintf("创建目标外挂字幕目录失败：%v", err))
	}
	dstRoot, err := os.OpenRoot(newDir)
	if err != nil {
		return nil, append(warnings, fmt.Sprintf("打开目标外挂字幕目录失败：%v", err))
	}
	defer func() { _ = dstRoot.Close() }()

	for _, item := range candidates {
		if warn := moveOneSidecar(srcRoot, dstRoot, oldDir, newDir, sameDir, item.oldName, item.newName); warn != "" {
			warnings = append(warnings, warn)
			continue
		}
		moved = append(moved, item.newName)
	}
	return moved, warnings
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
		if sameDir && os.SameFile(srcInfo, dstInfo) && !strings.EqualFold(oldName, newName) {
			// 不同名但硬链接同一文件，仍视为冲突不覆盖。
			return fmt.Sprintf("目标外挂字幕已存在，未覆盖：%s（原字幕保留于 %s）", newName, oldName)
		}
		if sameDir && os.SameFile(srcInfo, dstInfo) && strings.EqualFold(oldName, newName) && oldName != newName {
			caseOnlySame = true
		} else {
			return fmt.Sprintf("目标外挂字幕已存在，未覆盖：%s（原字幕保留于 %s）", newName, oldName)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Sprintf("检查目标外挂字幕冲突失败：%s（%v）", newName, statErr)
	}

	if sameDir {
		if caseOnlySame {
			tmpName := ".qm-sub-rename-" + oldName + ".tmp"
			if err := srcRoot.Rename(oldName, tmpName); err != nil {
				return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
			}
			if err := srcRoot.Rename(tmpName, newName); err != nil {
				_ = srcRoot.Rename(tmpName, oldName)
				return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
			}
			return ""
		}
		if err := srcRoot.Rename(oldName, newName); err != nil {
			return fmt.Sprintf("迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
		}
		return ""
	}
	if err := os.Rename(filepath.Join(oldDir, oldName), filepath.Join(newDir, newName)); err != nil {
		return fmt.Sprintf("跨目录迁移外挂字幕失败（%s → %s）：%v", oldName, newName, err)
	}
	return ""
}
