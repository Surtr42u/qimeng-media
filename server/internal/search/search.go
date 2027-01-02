package search

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"qimeng-media/server/internal/store/db"
)

// RebuildIndex 全量重建 assets_fts（清空后按 asset_search_text 重灌）。
//
// 触发器的增量维护已覆盖全部写路径，此函数只在索引与主数据失配时使用
// （例如手工修库后、迁移器故障后自检）；数据量级为库内资产行数。
// Clear 与 Fill 必须同事务执行（2026-09-20 全库审查 F2 根修：此前两条
// 语句各自独立 autocommit，Clear 成功后 Fill 失败/进程被杀会留下空索引
// ——比"半套索引"更糟，全部搜索静默零结果；同事务下失败整体回滚，
// 索引要么旧要么新，不存在空窗态）。
func RebuildIndex(ctx context.Context, conn *sql.DB) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("search: 开启重建事务: %w", err)
	}
	defer func() {
		// Commit 之后的 Rollback 返回 ErrTxDone，是预期内的 no-op；真实回滚
		// 失败记录告警（Q6 忽略错误清理批），不覆盖已上抛的业务错误。
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.WarnContext(ctx, "search: 重建索引事务回滚失败", "error", err)
		}
	}()
	q := db.New(tx)
	if _, err := q.RebuildAssetsFtsClear(ctx); err != nil {
		return fmt.Errorf("search: 清空 FTS 索引: %w", err)
	}
	if _, err := q.RebuildAssetsFtsFill(ctx); err != nil {
		return fmt.Errorf("search: 重灌 FTS 索引: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("search: 提交重建事务: %w", err)
	}
	return nil
}

// ParseQuery 把搜索框原文 q 解析为关键词列表。
//
// 语义（DOMAIN_RULES §3，旧项目 applyFilter 口径）：按空格拆分、每个
// 非空词为一个关键词；多词为 AND 关系（每个词必须命中搜索维度的至少
// 一个）。关键词不做大小写归一或编号解析——匹配统一交给 SQL 侧共享函数
// qimeng_search_token（internal/store/searchtoken，ASCII 折叠 + 数字独立
// 数字段 + 组图页码），Go 侧再写一份会与该实现双写漂移。
// 返回子串为空时返回 nil（调用方以 NULL 语义跳过搜索条件）。
func ParseQuery(q string) []string {
	var out []string
	for _, tok := range strings.Fields(q) {
		if tok != "" {
			out = append(out, tok)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

const (
	ftsMinTrigramRunes   = 3
	ftsMinASCIIPrefixLen = 2
)

// ftsTechTokenBlacklist 与 internal/store/searchtoken.techTokenBlacklist 保持一致：
// 这些技术词在 qimeng_search_token 中不会按「前缀 + 尾数」拆词，因此整体作为字面短语预筛安全。
var ftsTechTokenBlacklist = map[string]struct{}{
	"mp4": {}, "mp3": {}, "h264": {}, "h265": {}, "x264": {}, "x265": {},
	"av1": {}, "vp8": {}, "vp9": {}, "m4a": {}, "m4v": {},
	"utf8": {}, "utf16": {}, "sha256": {}, "md5": {},
}

// BuildFTSMatch 从 ParseQuery 产物提取必然出现在 all_text 中的 ≥3 字符 FTS5 trigram
// 短语查询（隐式 AND 连接），用作 qimeng_search_token 的超集预筛，绝不产生漏召回：
//   - 括号页码（如 (2)/（123））因正文允许全半角括号互认，仅当内部数字 ≥3 位时提取数字；
//   - 可按 D-06 拆为「前缀 + 尾数」的词（如 守望先锋2 / 天使15），仅当非括号前缀 ≥3 字符
//     或尾数 ≥3 位时提取对应必要子串，防止「天使15」漏掉「天使 15」；
//   - 其余字面词 ≥3 字符直接以 FTS5 双引号短语转义（" -> ""）；
//   - 无任何合格短语时返回 ""，调用方传 NULL 跳过预筛。
func BuildFTSMatch(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	phrases := make([]string, 0, len(tokens))
	seen := make(map[string]struct{}, len(tokens))
	add := func(s string) {
		if utf8.RuneCountInString(s) < ftsMinTrigramRunes || hasASCIIControl(s) {
			return
		}
		quoted := `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
		if _, dup := seen[quoted]; dup {
			return
		}
		seen[quoted] = struct{}{}
		phrases = append(phrases, quoted)
	}
	for _, tok := range tokens {
		if tok == "" || hasASCIIControl(tok) {
			continue
		}
		if digits, ok := ftsPageTokenDigits(tok); ok {
			add(digits)
			continue
		}
		if ftsIsASCIIDigits(tok) {
			add(tok)
			continue
		}
		if prefix, digits, ok := ftsSplitTrailingDigits(tok); ok && ftsCanSplitTrailingDigits(tok, prefix) {
			if _, isPage := ftsPageTokenDigits(prefix); !isPage {
				add(prefix)
			}
			add(digits)
			continue
		}
		add(tok)
	}
	if len(phrases) == 0 {
		return ""
	}
	return strings.Join(phrases, " ")
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func ftsIsASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func ftsPageTokenDigits(tok string) (string, bool) {
	if len(tok) < 3 {
		return "", false
	}
	first, firstSize := utf8.DecodeRuneInString(tok)
	last, lastSize := utf8.DecodeLastRuneInString(tok)
	paired := (first == '(' && last == ')') ||
		(first == '（' && last == '）') ||
		(first == '[' && last == ']') ||
		(first == '【' && last == '】')
	if !paired {
		return "", false
	}
	inner := tok[firstSize : len(tok)-lastSize]
	if !ftsIsASCIIDigits(inner) {
		return "", false
	}
	return inner, true
}

func ftsSplitTrailingDigits(tok string) (prefix, digits string, ok bool) {
	splitAt := len(tok)
	for splitAt > 0 && tok[splitAt-1] >= '0' && tok[splitAt-1] <= '9' {
		splitAt--
	}
	if splitAt == 0 || splitAt == len(tok) {
		return "", "", false
	}
	prefix = tok[:splitAt]
	last, _ := utf8.DecodeLastRuneInString(prefix)
	if last == '(' || last == '（' || last == '[' || last == '【' {
		return "", "", false
	}
	return prefix, tok[splitAt:], true
}

func ftsCanSplitTrailingDigits(tok, prefix string) bool {
	hasLetter := false
	for i := 0; i < len(prefix); i++ {
		b := prefix[i]
		if b >= utf8.RuneSelf {
			return true
		}
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') {
			hasLetter = true
		}
	}
	if len(prefix) < ftsMinASCIIPrefixLen || !hasLetter {
		return false
	}
	_, blocked := ftsTechTokenBlacklist[strings.ToLower(tok)]
	return !blocked
}
