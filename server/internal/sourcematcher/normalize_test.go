package sourcematcher

import (
	"reflect"
	"testing"
)

func TestNormalizeSourceAndCharacter(t *testing.T) {
	m := New(0)
	m.UpdateCustomGroups([]SourceGroup{
		{
			Canonical: "胜利女神",
			Variants:  []string{"nikke"},
			Characters: []CharEntry{
				{Canonical: "红莲", Aliases: []string{"scarlet", "红莲"}},
			},
		},
		{
			Canonical: "崩坏",
			Variants:  []string{"honkai"},
			Characters: []CharEntry{
				{Canonical: "红莲", Aliases: []string{"crimson", "红莲"}},
			},
		},
	})

	// 1. 出处变体精确归一（含内置版本合并与自定义变体），未命中或前缀扩展词原样保留。
	sourceCases := []struct {
		raw  string
		want string
	}{
		{"  ", ""},
		{"ow", "守望先锋"},
		{" 铁拳8 ", "铁拳"},
		{"NIKKE", "胜利女神"},
		{"铁拳外传", "铁拳外传"}, // 不可误前缀归一为「铁拳」
		{"全新独立作品", "全新独立作品"},
	}
	for _, tc := range sourceCases {
		if got := m.NormalizeSource(tc.raw); got != tc.want {
			t.Errorf("NormalizeSource(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	// 2. 角色按出处精确别名归一；不同出处同名角色互不串扰；未收录角色原样保留。
	charCases := []struct {
		source string
		raw    string
		want   string
	}{
		{"ow", "Dmon", "D.Mon"},
		{"守望先锋", " 天使 ", "天使"},
		{"nikke", "scarlet", "红莲"},
		{"honkai", "crimson", "红莲"},
		{"nikke", "crimson", "crimson"}, // 归属不同出处，不跨出处误归一
		{"全新独立作品", "新角色A", "新角色A"},
		{"", "  裸角色  ", "裸角色"},
	}
	for _, tc := range charCases {
		if got := m.NormalizeCharacter(tc.source, tc.raw); got != tc.want {
			t.Errorf("NormalizeCharacter(%q, %q) = %q, want %q", tc.source, tc.raw, got, tc.want)
		}
	}
}

func TestMatchAllEntries(t *testing.T) {
	m := New(0)

	// 单出处携带规范出处名。
	src, entries := m.MatchAllEntries("守望先锋_天使 4.jpg")
	if src != "守望先锋" {
		t.Fatalf("单出处 src = %q, want 守望先锋", src)
	}
	wantSingle := []CharacterMatch{{SourceName: "守望先锋", CharacterName: "天使"}}
	if !reflect.DeepEqual(entries, wantSingle) {
		t.Fatalf("单出处 entries = %+v, want %+v", entries, wantSingle)
	}

	// 多出处 "+" 各自携带归属出处名。
	m.UpdateCustomGroups([]SourceGroup{
		{Canonical: "甲作", Characters: []CharEntry{{Canonical: "小雪", Aliases: []string{"小雪"}}}},
		{Canonical: "乙作", Characters: []CharEntry{{Canonical: "小雪", Aliases: []string{"小雪"}}}},
	})
	src, entries = m.MatchAllEntries("甲作+乙作 小雪 1.png")
	if src != "甲作+乙作" {
		t.Fatalf("多出处 src = %q, want 甲作+乙作", src)
	}
	// matchMultiSourceEntries 按 (CharacterName, SourceName) 字典序输出：'乙'(U+4E59) < '甲'(U+7532)。
	wantMulti := []CharacterMatch{
		{SourceName: "乙作", CharacterName: "小雪"},
		{SourceName: "甲作", CharacterName: "小雪"},
	}
	if !reflect.DeepEqual(entries, wantMulti) {
		t.Fatalf("多出处 entries = %+v, want %+v", entries, wantMulti)
	}

	// 未命中出处返回空切片。
	src, entries = m.MatchAllEntries("random_unknown.jpg")
	if src != "" || len(entries) != 0 {
		t.Fatalf("未命中 src=%q entries=%+v, want empty", src, entries)
	}
}
