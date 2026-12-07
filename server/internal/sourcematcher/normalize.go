// normalize.go：出处/角色别名自动归一与带出处归属的匹配入口（Phase 5 D-12）。
//
// 词表定位（D-12）：
//   - 显式标注路径（人工/AI）：词表降级为「别名自动归一」——命中已知出处变体或
//     角色别名时自动归并到规范名，未命中时原样保留用户显式填写的新出处/新角色，
//     不再强迫先改词表才能标注。
//   - 扫描推断路径：保留既有「前缀/别名表 + 命名规约兜底」推断，同时通过
//     MatchAllEntries 为每条角色保留其真实归属的 source_name（对应 Migration 0028
//     asset_characters 复合主键）。
//
// 本文件仅依赖标准内存包，严格守住 internal/architecture/purity_test.go 零 IO 边界。
package sourcematcher

import (
	"sort"
	"strings"
)

// CharacterMatch 是携带出处归属的角色匹配结果（供 scanner 写入
// asset_characters(asset_id, source_name, character_name)）。
type CharacterMatch struct {
	SourceName    string
	CharacterName string
}

// NormalizeSource 将显式填写的出处名按当前词表（内置 + 自定义层）做精确别名归一：
// 去除首尾空白后在折叠域精确命中已知出处变体则返回其 canonical；未命中则原样保留
// 去除首尾空白后的输入（空串返回 ""）。不做前缀模糊匹配，避免误伤新作品名。
func (m *Matcher) NormalizeSource(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	folded := collapse(trimmed)
	if folded == "" {
		return trimmed
	}
	ix := m.snap.Load()
	for i := range ix.variants {
		if ix.variants[i].collapsed == folded {
			return ix.variants[i].canonical
		}
	}
	return trimmed
}

// NormalizeCharacter 将显式填写的角色名按其所属出处做精确别名归一：
// 先将 source 归一到规范出处名，再查该出处的角色精确别名表（ix.exactAlias），
// 命中返回角色 canonical；出处未知或角色未收录时原样保留去除首尾空白后的角色名。
func (m *Matcher) NormalizeCharacter(source, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	normSrc := m.NormalizeSource(source)
	if normSrc == "" {
		return trimmed
	}
	if canon, ok := m.snap.Load().exactAlias(normSrc, trimmed); ok {
		return canon
	}
	return trimmed
}

// MatchAllEntries 与 MatchAll 共享同一套出处与角色推断口径，但保留每条角色所属的
// 规范出处名（多出处 "+" 文件名中每个角色归属各自命中的出处）。
// 返回的切片按 (CharacterName, SourceName) 升序去重，保证落库确定性。
func (m *Matcher) MatchAllEntries(fileName string) (string, []CharacterMatch) {
	ix := m.snap.Load()
	base := stripExtension(fileName)
	if !strings.Contains(base, "+") {
		s := ix.matchSource(base)
		if s == "" {
			return "", nil
		}
		chars := ix.matchAllCharacters(base, s)
		if len(chars) == 0 {
			return s, nil
		}
		entries := make([]CharacterMatch, 0, len(chars))
		for _, c := range chars {
			entries = append(entries, CharacterMatch{SourceName: s, CharacterName: c})
		}
		return s, entries
	}
	return matchMultiSourceEntries(ix, base)
}

func matchMultiSourceEntries(ix *index, base string) (string, []CharacterMatch) {
	segs := strings.Split(base, "+")
	var sources []string
	seenSrc := make(map[string]bool, len(segs))
	for _, seg := range segs {
		if s := ix.matchSource(seg); s != "" && !seenSrc[s] {
			seenSrc[s] = true
			sources = append(sources, s)
		}
	}
	if len(sources) == 0 {
		return "", nil
	}
	seen := make(map[CharacterMatch]bool)
	var entries []CharacterMatch
	add := func(src, ch string) {
		key := CharacterMatch{SourceName: src, CharacterName: ch}
		if ch == "" || seen[key] {
			return
		}
		seen[key] = true
		entries = append(entries, key)
	}
	for _, s := range sources {
		if cs := ix.matchCharacters(base, s); len(cs) > 0 {
			for _, c := range cs {
				add(s, c)
			}
			continue
		}
		for _, seg := range segs {
			owner := ix.matchSource(seg)
			if owner != "" && owner != s {
				continue
			}
			rest := seg
			if owner == s {
				stripped, ok := trimSourcePrefixFold(seg, ix.stripRaw[s])
				if !ok {
					continue
				}
				rest = stripped
			}
			for _, c := range ix.extractTokens(rest, s) {
				add(s, c)
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CharacterName != entries[j].CharacterName {
			return entries[i].CharacterName < entries[j].CharacterName
		}
		return entries[i].SourceName < entries[j].SourceName
	})
	return strings.Join(sources, "+"), entries
}
