// sequence_gaps.go：同作品/角色/目录编号序列与缺号分析纯函数（Phase 5 D-18）。
//
// 严格复用 workname.go / namesuggest.go 既有编号解析器（parseWorkName / parseSuggestSuffix），
// 禁止另造第二套文件名编号语法；无 IO、无数据库依赖。
package filing

import (
	"sort"
	"strings"
)

const (
	// MaxSequenceGapEntries 是单次返回的缺号列表上限，防止极大编号导致响应膨胀。
	MaxSequenceGapEntries = 200
	// MaxSequenceNumberForGaps 排除时间戳/站点 ID 类超大数字（如 20260401）污染缺号枚举。
	MaxSequenceNumberForGaps = 100000
)

// SequenceFileInput 是编号分析的一条输入资产摘要。
type SequenceFileInput struct {
	AssetID   string
	FileName  string
	RelPath   string
	MediaType string
}

// SequenceFileParsed 是单条资产解析出的主作品编号与可选组图页码。
type SequenceFileParsed struct {
	AssetID        string
	FileName       string
	RelPath        string
	MediaType      string
	SequenceNumber *int
	PageNumber     *int
}

// SequenceGapAnalysis 是同筛选切片内的编号占用、缺号与下一建议编号汇总。
type SequenceGapAnalysis struct {
	Existing      []int
	Gaps          []int
	GapsTruncated bool
	Next          int
	TotalScanned  int
	Items         []SequenceFileParsed
}

// NormalizeNamingPrefix 规范化命名前缀（空白折叠 + ASCII 小写，不做去扩展名，
// 避免「守望先锋 D.Va」这类含点号角色名被误截断），用于编号家族精确匹配。
func NormalizeNamingPrefix(prefix string) string {
	return asciiLower(strings.Join(strings.Fields(prefix), " "))
}

// ParseFamilySequence 从文件名提取规范化家族前缀与主作品编号（无编号返回 "", 0, false）。
// 复用 workname.go / namesuggest.go 既有解析器，避免批量整理以裸 strings.HasPrefix 误撞子前缀
// （如「原神 甘雨特写 1.mp4」不得污染「原神 甘雨」的编号占用）。
func ParseFamilySequence(fileName string) (normPrefix string, seqNum int, ok bool) {
	base := stripExt(fileName)
	if base == "" || isPureDigits(base) {
		return "", 0, false
	}
	if w, parsed := parseWorkName(base); parsed && w.workNumber > 0 {
		return NormalizeNamingPrefix(w.familyPrefix), w.workNumber, true
	}
	if s, parsed := parseSuggestSuffix(base); parsed && s.num > 0 {
		return NormalizeNamingPrefix(s.prefix), s.num, true
	}
	return "", 0, false
}

// ParseSequenceNumber 从文件名提取主作品编号与组图页码（无编号返回 nil, nil）。
// 组图页 `{基名} N (M).ext` 返回主编号 N 与页码 M；独立作品返回主编号 N 与 nil。
func ParseSequenceNumber(fileName string) (seqNum *int, pageNum *int) {
	base := stripExt(fileName)
	if base == "" || isPureDigits(base) {
		return nil, nil
	}
	if w, ok := parseWorkName(base); ok && w.workNumber > 0 {
		s := w.workNumber
		seqNum = &s
		if w.hasPage && w.pageNumber > 0 {
			p := w.pageNumber
			pageNum = &p
		}
		return seqNum, pageNum
	}
	if s, ok := parseSuggestSuffix(base); ok && s.num > 0 {
		n := s.num
		return &n, nil
	}
	return nil, nil
}

// AnalyzeSequenceGaps 对一批文件做编号占用与缺号分析：
//   - 全量 files 参与 existing / gaps / next 统计；
//   - itemLimit > 0 时仅保留前 itemLimit 条明细，保持响应有界；
//   - 超出 MaxSequenceNumberForGaps 的异常大号不进入缺号枚举，避免误报数十万缺号；
//   - next 强制优先返回最小缺号（gaps[0]），无缺号时返回 maxNormal + 1。
func AnalyzeSequenceGaps(files []SequenceFileInput, itemLimit int) SequenceGapAnalysis {
	out := SequenceGapAnalysis{
		Existing:     []int{},
		Gaps:         []int{},
		Next:         1,
		TotalScanned: len(files),
	}
	capItems := len(files)
	if itemLimit > 0 && itemLimit < capItems {
		capItems = itemLimit
	}
	out.Items = make([]SequenceFileParsed, 0, capItems)

	seen := make(map[int]struct{})
	maxNormal := 0
	for i, f := range files {
		seq, page := ParseSequenceNumber(f.FileName)
		if seq != nil && *seq > 0 && *seq <= MaxSequenceNumberForGaps {
			seen[*seq] = struct{}{}
			if *seq > maxNormal {
				maxNormal = *seq
			}
		}
		if i < capItems {
			out.Items = append(out.Items, SequenceFileParsed{
				AssetID:        f.AssetID,
				FileName:       f.FileName,
				RelPath:        f.RelPath,
				MediaType:      f.MediaType,
				SequenceNumber: seq,
				PageNumber:     page,
			})
		}
	}

	if len(seen) == 0 {
		return out
	}
	out.Existing = make([]int, 0, len(seen))
	for n := range seen {
		out.Existing = append(out.Existing, n)
	}
	sort.Ints(out.Existing)

	for n := 1; n < maxNormal; n++ {
		if _, ok := seen[n]; ok {
			continue
		}
		if len(out.Gaps) >= MaxSequenceGapEntries {
			out.GapsTruncated = true
			break
		}
		out.Gaps = append(out.Gaps, n)
	}
	if len(out.Gaps) > 0 {
		out.Next = out.Gaps[0]
	} else {
		out.Next = maxNormal + 1
	}
	return out
}

// NextGapOrIncrement 按占用集合分配下一个可用正整数编号：
//   - fillGaps=true：优先取最小未占用正整数（填补缺号，缺号用完自动顺延）；
//   - fillGaps=false：从 *cursor 起向后顺延寻找下一个未占用编号。
//
// 分配后立即写入 occupied，保证同批多个文件不会分配到同一编号。
func NextGapOrIncrement(occupied map[int]bool, fillGaps bool, cursor *int) int {
	n := 1
	if !fillGaps && cursor != nil && *cursor > 1 {
		n = *cursor
	}
	for occupied[n] {
		n++
	}
	occupied[n] = true
	if cursor != nil && n+1 > *cursor {
		*cursor = n + 1
	}
	return n
}
