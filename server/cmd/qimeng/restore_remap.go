// restore_remap.go：restore-snapshot 子命令的 --remap-root 解析、跨平台路径匹配、
// 冲突校验与目标目录检查辅助函数。
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"qimeng-media/server/internal/store"
)

// rootRemapRule 表示单条 --remap-root <old>=<new> 映射规则。
type rootRemapRule struct {
	Old     string
	New     string
	NormOld string
}

// libraryRemapPreview 描述单条媒体库在恢复前后的根路径变化。
type libraryRemapPreview struct {
	Library store.LibrarySummary
	NewRoot string
	Matched bool
	Changed bool
}

// parseRootRemapRules 解析并校验 --remap-root 参数列表，拒绝空侧或重复源路径。
func parseRootRemapRules(raw []string) ([]rootRemapRule, error) {
	rules := make([]rootRemapRule, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		oldRaw, newRaw, ok := strings.Cut(item, "=")
		oldVal := strings.TrimSpace(oldRaw)
		newVal := strings.TrimSpace(newRaw)
		if !ok || oldVal == "" || newVal == "" {
			return nil, fmt.Errorf("--remap-root=%q 格式非法，须为 <old>=<new> 且两侧非空", item)
		}
		normOld := normalizeRemapPath(oldVal)
		if _, dup := seen[normOld]; dup {
			return nil, fmt.Errorf("--remap-root 存在重复源路径 %q", oldVal)
		}
		seen[normOld] = struct{}{}
		rules = append(rules, rootRemapRule{Old: oldVal, New: newVal, NormOld: normOld})
	}
	return rules, nil
}

// planLibraryRootRemaps 计算每条媒体库的重映射目标，校验全部 --remap-root 均有
// 命中且重映射后的最终 root_path 无 UNIQUE 冲突。
func planLibraryRootRemaps(libs []store.LibrarySummary, rules []rootRemapRule) ([]libraryRemapPreview, map[string]string, error) {
	used := make([]bool, len(rules))
	previews := make([]libraryRemapPreview, 0, len(libs))
	updates := make(map[string]string)
	owners := make(map[string]string, len(libs))

	for _, lib := range libs {
		ruleIdx, newRoot, matched := matchRemapRule(lib.RootPath, rules)
		finalRoot := lib.RootPath
		if matched {
			used[ruleIdx] = true
			finalRoot = newRoot
		}
		if prevOwner, conflict := owners[finalRoot]; conflict {
			return nil, nil, fmt.Errorf("重映射后存在重复库根路径 %q（库 %q 与 %q 冲突）", finalRoot, prevOwner, lib.Name)
		}
		owners[finalRoot] = lib.Name
		changed := finalRoot != lib.RootPath
		if changed {
			updates[lib.ID] = finalRoot
		}
		previews = append(previews, libraryRemapPreview{
			Library: lib,
			NewRoot: finalRoot,
			Matched: matched,
			Changed: changed,
		})
	}

	for i, hit := range used {
		if !hit {
			return nil, nil, fmt.Errorf("--remap-root 源路径 %q 未匹配快照中的任何媒体库", rules[i].Old)
		}
	}
	return previews, updates, nil
}

// matchRemapRule 按「精确匹配优先、其次最长目录边界前缀」匹配单条库的 root_path。
// 支持跨平台分隔符（例如在 Linux NAS 上把 Windows 快照的 D:\Media 映射到 /media）。
func matchRemapRule(libRoot string, rules []rootRemapRule) (int, string, bool) {
	normLib := normalizeRemapPath(libRoot)
	for i, rule := range rules {
		if libRoot == rule.Old || normLib == rule.NormOld {
			return i, filepath.Clean(rule.New), true
		}
	}

	bestIdx := -1
	bestLen := -1
	bestRel := ""
	for i, rule := range rules {
		rel, ok := trimPathPrefixBoundary(normLib, rule.NormOld)
		if !ok {
			continue
		}
		if len(rule.NormOld) > bestLen {
			bestIdx = i
			bestLen = len(rule.NormOld)
			bestRel = rel
		}
	}
	if bestIdx < 0 {
		return -1, "", false
	}
	parts := append([]string{rules[bestIdx].New}, strings.Split(bestRel, "/")...)
	return bestIdx, filepath.Join(parts...), true
}

// trimPathPrefixBoundary 按目录边界剥离标准化前缀，避免 /media 误匹配 /media2。
func trimPathPrefixBoundary(normPath, normPrefix string) (string, bool) {
	if strings.HasSuffix(normPrefix, "/") {
		if !strings.HasPrefix(normPath, normPrefix) || len(normPath) <= len(normPrefix) {
			return "", false
		}
		return strings.TrimPrefix(normPath, normPrefix), true
	}
	prefixWithSlash := normPrefix + "/"
	if !strings.HasPrefix(normPath, prefixWithSlash) {
		return "", false
	}
	return strings.TrimPrefix(normPath, prefixWithSlash), true
}

// normalizeRemapPath 统一分隔符为 '/' 并去除末尾冗余分隔符（保留 '/' 与 'X:/' 盘符根）。
func normalizeRemapPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for len(s) > 1 && strings.HasSuffix(s, "/") {
		if len(s) == 3 && s[1] == ':' {
			break
		}
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

// validateRemappedTargetDirs 在正式写入前校验每个被重映射的目标根路径存在且为目录。
func validateRemappedTargetDirs(remaps []libraryRemapPreview) error {
	for _, item := range remaps {
		if !item.Matched {
			continue
		}
		st, err := os.Stat(item.NewRoot)
		if err != nil {
			return fmt.Errorf("重映射目标根路径不可访问（库 %q → %s）: %w", item.Library.Name, item.NewRoot, err)
		}
		if !st.IsDir() {
			return fmt.Errorf("重映射目标根路径不是目录（库 %q → %s）", item.Library.Name, item.NewRoot)
		}
	}
	return nil
}
