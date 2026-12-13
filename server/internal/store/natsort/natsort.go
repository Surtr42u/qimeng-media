// Package natsort 提供媒体库全链路共享的文件名自然排序实现，并以 SQLite
// 确定性标量函数 qimeng_natural_sort_key(text) 暴露给 SQL（Phase 6.5 D-21 #2）。
//
// 为什么独立成包：
//   - browse.sql（GET /api/v1/assets?sort=name）、authors.sql（ExportListAssets）、
//     name_suggestions.sql（ListAssetsForSequenceGaps）与内存目录树/TXT 列表必须
//     共用完全一致的自然序口径；
//   - modernc.org/sqlite 的自定义函数是驱动级全局状态，注册必须早于任意连接打开——
//     store 包与 store/db 测试包通过 blank import 触发本包 init()。
//
// 排序与键编码契约（Compare(a, b) 与 strings.Compare(Key(a), Key(b)) 严格同序）：
//  1. 主比较段：连续 ASCII 数字串按无前导零的任意精度非负整数自然比较
//     （支持任意位数不溢出 uint64），非数字字符仅做 ASCII A-Z -> a-z 折叠
//     （中文/Unicode 保持原样 UTF-8 字节序，零拼音重依赖）；
//  2. 前缀无关编码：数字段以 '0'（值为 0）或 '1'..'8'（1..8 位长度前缀）或
//     '9' + 递归长度编码（>=9 位）开头，全部落入非数字段绝不出现的 '0'..'9'
//     字节区间，天然隔离数字段与文本段且杜绝跨段串扰；
//  3. 确定性次级 tie-break：主比较段以非 NUL 控制符 \x01 收尾（主段内 <= \x02
//     的罕见控制字节经 \x02 逃逸，确保主段恒 >= \x02 且全键零 NUL 字节），
//     后接原始字符串（仅逃逸 \x00/\x01），保证不同原名永不产生相同 Key，与
//     SQLite TEXT / JSON base64 Keyset 游标 (sort_key, asset_id) 完整往返安全。
package natsort

import (
	"cmp"
	"database/sql/driver"
	"fmt"
	"strconv"
	"strings"

	"modernc.org/sqlite"
)

// FunctionName 是 SQL 查询使用的自然排序键标量函数名。
// 改名前必须同步 browse.sql / authors.sql / name_suggestions.sql 并经 sqlc 重新生成 store/db。
const FunctionName = "qimeng_natural_sort_key"

// nArgs 固定单参数：待计算自然排序键的文本（文件名或相对路径）。
const nArgs = 1

const (
	// keySep 是主比较段与次级 tie-break 段之间的分隔字节（非 NUL，避免任何 C-string 截断风险）。
	keySep byte = 0x01
	// primaryEsc 用于逃逸主比较段中罕见的 0x00..0x02 控制字节，保证主段所有字节均 >= 0x02
	// 且严格大于段尾分隔符 keySep（从而较短主段恒排在较长主段之前）。
	primaryEsc byte = 0x02
	// tieEsc 用于逃逸 tie-break 段中的 0x00/0x01，保持原串字节序且杜绝 NUL 字节。
	tieEsc byte = 0x01

	// maxInlineDigitsLen 是单字节长度前缀 '1'..'8' 可直接表示的最大有效数字位数；
	// 达到 9 位及以上时使用 '9' 作为递归长度前缀标记。
	maxInlineDigitsLen = 8
)

// init 在任何连接打开前把确定性标量函数登记到 modernc 驱动。
//
// 注册失败会导致所有带 sort=name 及作者/序列查询报 "no such function"，
// 启动期直接 panic 暴露问题，避免静默回退到字节序。
func init() {
	if err := sqlite.RegisterDeterministicScalarFunction(FunctionName, nArgs, scalar); err != nil {
		panic(fmt.Sprintf("natsort: 注册 %s 失败: %v", FunctionName, err))
	}
}

// scalar 是 SQLite 标量函数入口：NULL 透传 NULL，文本/字节切片返回自然排序键。
func scalar(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	if len(args) != nArgs {
		return nil, fmt.Errorf("natsort: %s 需要 %d 个参数，实际 %d", FunctionName, nArgs, len(args))
	}
	switch typed := args[0].(type) {
	case nil:
		return nil, nil
	case string:
		return Key(typed), nil
	case []byte:
		return Key(string(typed)), nil
	default:
		return Key(fmt.Sprint(typed)), nil
	}
}

// Key 生成字符串 s 的自然排序归一化键。
//
// 对任意字符串 a、b，均满足 strings.Compare(Key(a), Key(b)) == Compare(a, b)，
// 且输出为非空、不含 NUL（0x00）字节的合法 UTF-8（假设输入为合法 UTF-8），
// 可直接用于 SQLite TEXT 排序与 JSON/base64 Keyset 游标往返。
func Key(s string) string {
	var b strings.Builder
	// 主段（约 len(s) + 若干位数前缀）+ 分隔符 + 原始串 tie-break。
	b.Grow(len(s)*2 + 8)

	for i := 0; i < len(s); {
		if isASCIIDigit(s[i]) {
			end := scanDigitsEnd(s, i)
			writeNumberKey(&b, trimLeadingZeros(s[i:end]))
			i = end
			continue
		}
		writePrimaryByte(&b, foldASCII(s[i]))
		i++
	}

	b.WriteByte(keySep)
	writeTieBreak(&b, s)
	return b.String()
}

// Compare 按自然序比较两个字符串，返回值语义同 strings.Compare（-1 / 0 / +1）。
//
// 零堆分配流式比较，与 strings.Compare(Key(a), Key(b)) 在全输入空间严格等价：
// 主阶段按数字自然序 + ASCII 大小写不敏感比较，主阶段完全相等时按原串字节序做确定性 tie-break。
func Compare(a, b string) int {
	if a == b {
		return 0
	}
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		ca, cb := a[ia], b[ib]
		da, db := isASCIIDigit(ca), isASCIIDigit(cb)
		if da && db {
			ea := scanDigitsEnd(a, ia)
			eb := scanDigitsEnd(b, ib)
			if diff := compareDigitRuns(a[ia:ea], b[ib:eb]); diff != 0 {
				return diff
			}
			ia, ib = ea, eb
			continue
		}
		fa, fb := foldASCII(ca), foldASCII(cb)
		if fa != fb {
			return cmp.Compare(fa, fb)
		}
		ia++
		ib++
	}
	if ia < len(a) {
		return 1
	}
	if ib < len(b) {
		return -1
	}
	return strings.Compare(a, b)
}

// compareDigitRuns 比较两段连续 ASCII 数字的无前导零数值大小（支持任意长度）。
func compareDigitRuns(a, b string) int {
	sa := trimLeadingZeros(a)
	sb := trimLeadingZeros(b)
	if len(sa) != len(sb) {
		return cmp.Compare(len(sa), len(sb))
	}
	return strings.Compare(sa, sb)
}

// writeNumberKey 把去除了前导零的数字串（空串表示数值 0）编码为前缀无关且保序的 ASCII 数字串。
func writeNumberKey(b *strings.Builder, digits string) {
	if digits == "" {
		b.WriteByte('0')
		return
	}
	writePosIntKey(b, digits)
}

// writePosIntKey 对非空正整数十进制串执行分层长度前缀编码：
//   - 1..8 位：'1'..'8' + digits
//   - >=9 位：'9' + writePosIntKey(strconv.Itoa(len(digits))) + digits
func writePosIntKey(b *strings.Builder, digits string) {
	n := len(digits)
	if n <= maxInlineDigitsLen {
		b.WriteByte(byte('0' + n))
		b.WriteString(digits)
		return
	}
	b.WriteByte('9')
	writePosIntKey(b, strconv.Itoa(n))
	b.WriteString(digits)
}

// writePrimaryByte 写入主比较段非数字字节；0x00..0x02 经 primaryEsc 逃逸，
// 保持字节序的同时确保主段不含 0x00 且不与段尾分隔符 keySep(0x01) 冲突。
func writePrimaryByte(b *strings.Builder, c byte) {
	if c <= primaryEsc {
		b.WriteByte(primaryEsc)
		b.WriteByte('0' + c)
		return
	}
	b.WriteByte(c)
}

// writeTieBreak 写入原始串作为次级 tie-break，仅逃逸 0x00/0x01 以杜绝 NUL 字节并严格保序。
func writeTieBreak(b *strings.Builder, s string) {
	if strings.IndexByte(s, 0) < 0 && strings.IndexByte(s, tieEsc) < 0 {
		b.WriteString(s)
		return
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case 0:
			b.WriteByte(tieEsc)
			b.WriteByte(0x01)
		case tieEsc:
			b.WriteByte(tieEsc)
			b.WriteByte(0x02)
		default:
			b.WriteByte(s[i])
		}
	}
}

func scanDigitsEnd(s string, start int) int {
	end := start + 1
	for end < len(s) && isASCIIDigit(s[end]) {
		end++
	}
	return end
}

func trimLeadingZeros(digits string) string {
	i := 0
	for i < len(digits) && digits[i] == '0' {
		i++
	}
	return digits[i:]
}

func isASCIIDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

func foldASCII(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
