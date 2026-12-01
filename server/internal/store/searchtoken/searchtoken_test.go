package searchtoken

import "testing"

// TestMatchNumberToken 锁定数字 token 的独立数字段语义（2026-11-07 修复点）。
func TestMatchNumberToken(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		token string
		want  bool
	}{
		{"独立数字命中", "朱诺 11.png", "11", true},
		{"前接数字不命中", "朱诺 110.png", "11", false},
		{"后接数字不命中", "朱诺 110.png", "110", true},
		{"年份不命中短数字", "朱诺 2011.png", "11", false},
		{"年份完整命中", "朱诺 2011.png", "2011", true},
		{"分辨率命中数字段", "朱诺 1080p.png", "1080", true},
		{"短数字不命中分辨率", "朱诺 1080p.png", "10", false},
		{"文件开头数字段", "11.png", "11", true},
		{"文件末尾数字段", "朱诺11", "11", true},
		{"中文紧邻数字段", "朱诺11号.png", "11", true},
		{"小数整体不拆", "1.5倍速.mp4", "1", true}, // 数字段定义只看前后 ASCII 数字
		{"小数内部不命中", "11.5.mp4", "1", false},
		{"空 token 不命中", "朱诺 11.png", "", false},
		{"无数字不命中", "朱诺.png", "11", false},
	}
	for _, c := range cases {
		if got := Match(c.text, c.token); got != c.want {
			t.Errorf("%s: Match(%q, %q) = %v，期望 %v", c.name, c.text, c.token, got, c.want)
		}
	}
}

// TestMatchPageToken 锁定括号页码 token 与裸数字的互斥关系。
func TestMatchPageToken(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		token string
		want  bool
	}{
		{"半角页命中", "朱诺 11 (2).png", "2", false}, // 裸数字不命中页码
		{"半角页 token", "朱诺 11 (2).png", "(2)", true},
		{"全角页 token", "朱诺 11（2）.png", "(2)", true}, // 全半角互认
		{"全角 token 半角正文", "朱诺 11 (2).png", "（2）", true},
		{"方括号页 token", "套图 [3].jpg", "[3]", true},
		{"直角引号页 token", "套图【4】.jpg", "【4】", true},
		{"页号被更长数字包裹不命中", "朱诺 2011.png", "(2)", false},
		{"括号内非纯数字不按页匹配", "朱诺 (a2).png", "(2)", false},
		{"空括号回退子串", "字面(2)示例.png", "(2)", true}, // 括号页 token 命中；正文无独立数字也无妨
		{"页码相邻数字分隔", "朱诺 112(2).png", "(2)", true},
	}
	for _, c := range cases {
		if got := Match(c.text, c.token); got != c.want {
			t.Errorf("%s: Match(%q, %q) = %v，期望 %v", c.name, c.text, c.token, got, c.want)
		}
	}
}

// TestMatchNonDigitToken 锁定旧子串语义未回归。
func TestMatchNonDigitToken(t *testing.T) {
	cases := []struct {
		text  string
		token string
		want  bool
	}{
		{"赛博朋克 2077", "赛博朋克", true},
		{"赛博朋克 2077", "2077", true}, // 独立数字段命中（混合语料回归）
		{"赛博朋克 2077", "赛博", true},
		{"DVA", "dva", true}, // ASCII 大小写折叠（两侧都折叠）
		{"dva", "DVA", true},
		{"100%完结", "100%", true}, // % 字面匹配，无 LIKE 魔法
		{"abc_def", "c_d", true}, // _ 字面匹配
		{"1080p", "1080P", true}, // 混合 token 仍走子串 + 折叠
		{"1080p", "1080p", true},
		{"1080p", "1080", true}, // 数字 token 命中分辨率数字段
		{"朱诺", "露西", false},
	}
	for _, c := range cases {
		if got := Match(c.text, c.token); got != c.want {
			t.Errorf("Match(%q, %q) = %v，期望 %v", c.text, c.token, got, c.want)
		}
	}
}

// TestMatchTrailingDigitsFallback 锁定 Phase 3 D-06「无空格名称+编号」降级拆分与边界反例。
func TestMatchTrailingDigitsFallback(t *testing.T) {
	cases := []struct {
		name  string
		text  string
		token string
		want  bool
	}{
		// CJK / 假名等非 ASCII 前缀：原词直命 + 空格分离降级命中
		{"CJK原词直命", "天使15.png", "天使15", true},
		{"CJK降级命中空格分隔", "天使 15.png", "天使15", true},
		{"CJK单字前缀降级命中", "凛 15.png", "凛15", true},
		{"CJK朱诺19命中空格分隔", "朱诺 19 (2).png", "朱诺19", true},
		{"CJK朱诺19原词直命", "朱诺19.png", "朱诺19", true},
		{"假名前缀降级命中", "セイバー 15.png", "セイバー15", true},

		// CJK 防误命中：数字边界与组图页码互斥不放松
		{"天使15不命中150", "天使 150.png", "天使15", false},
		{"天使15不命中2015", "天使 2015.png", "天使15", false},
		{"天使15不命中括号页码", "天使 (15).png", "天使15", false},
		{"天使15不命中全角页码", "天使（15）.png", "天使15", false},
		{"朱诺19不命中190", "朱诺 190.png", "朱诺19", false},
		{"前缀未命中时不误判", "恶魔 15.png", "天使15", false},

		// 纯 ASCII 前缀（长度 >= 2、含字母且非技术词黑名单）
		{"DVA34降级命中空格分隔", "DVA 34.png", "DVA34", true},
		{"DVA34大小写折叠降级命中", "dva 34.png", "DVA34", true},
		{"DVA34原词直命", "DVA34.mp4", "DVA34", true},
		{"DVA34不命中340", "DVA 340.png", "DVA34", false},
		{"DVA34不命中括号页码", "DVA (34).png", "DVA34", false},

		// ASCII 边界反例：非尾数词 / 单字母前缀 / 无字母前缀 / 技术词黑名单
		{"2B原词直命", "尼尔 2B.png", "2B", true},
		{"2B不拆词误命中", "尼尔 2 B.png", "2B", false},
		{"9S原词直命", "尼尔 9S.png", "9S", true},
		{"9S不拆词误命中", "尼尔 9 S.png", "9S", false},
		{"单ASCII字母前缀不拆词", "a 15.png", "a15", false},
		{"单ASCII字母前缀原词直命", "a15.png", "a15", true},
		{"纯符号ASCII前缀不拆词", "-- 15.png", "--15", false},
		{"数字加符号无字母前缀不拆词", "1- 15.png", "1-15", false},
		{"MP4原词直命", "clip.mp4", "MP4", true},
		{"MP4黑名单不拆词误命中", "mp 4.jpg", "MP4", false},
		{"H264原词直命", "video_h264.mkv", "H264", true},
		{"H264黑名单不拆词误命中", "h 264.jpg", "H264", false},
		{"H265原词直命", "video_H265.mkv", "H265", true},
		{"H265黑名单不拆词误命中", "h 265.jpg", "H265", false},
		{"X264黑名单不拆词误命中", "x 264.jpg", "x264", false},
		{"X265黑名单不拆词误命中", "x 265.jpg", "x265", false},
		{"AV1黑名单不拆词误命中", "av 1.jpg", "AV1", false},
		{"VP9黑名单不拆词误命中", "vp 9.jpg", "VP9", false},
		{"M4A原词直命", "track.m4a", "M4A", true},
		{"UTF8黑名单不拆词误命中", "utf 8.txt", "UTF8", false},

		// 独立数字与括号页码回归
		{"纯数字150命中150", "天使 150.png", "150", true},
		{"纯数字150不命中15", "天使 15.png", "150", false},
		{"半角页码(15)命中", "天使 1 (15).png", "(15)", true},
		{"全角页码（15）命中", "天使 1 (15).png", "（15）", true},
		{"全角页码（15）不命中裸数字", "天使 15.png", "（15）", false},

		// 开括号结尾前缀不拆词
		{"半角开括号前缀不拆词", "天使( 15.png", "天使(15", false},
		{"全角开括号前缀不拆词", "天使（ 15.png", "天使（15", false},
		{"方括号开括号前缀不拆词", "天使[ 15.png", "天使[15", false},
		{"直角开括号前缀不拆词", "天使【 15.png", "天使【15", false},
	}
	for _, c := range cases {
		if got := Match(c.text, c.token); got != c.want {
			t.Errorf("%s: Match(%q, %q) = %v，期望 %v", c.name, c.text, c.token, got, c.want)
		}
	}

	// 多词 AND 对照：「天使 15」与单 token「天使15」对常规空格命名一致，均不命中 150。
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"天使 15.png", true},
		{"天使15.png", true},
		{"天使 150.png", false},
		{"天使 (15).png", false},
	} {
		multi := Match(tc.text, "天使") && Match(tc.text, "15")
		single := Match(tc.text, "天使15")
		if multi != tc.want || single != tc.want {
			t.Errorf("text=%q: 多词=%v 单token=%v，期望=%v", tc.text, multi, single, tc.want)
		}
	}
}

// TestASCIILowerKeepsNonASCII 保证折叠不改变非 ASCII 内容与字节长度。
func TestASCIILowerKeepsNonASCII(t *testing.T) {
	input := "Fate/Grand Order 命运-冠位指定"
	want := "fate/grand order 命运-冠位指定"
	if got := asciiLower(input); got != want {
		t.Fatalf("asciiLower(%q) = %q，期望 %q", input, got, want)
	}
	if len(asciiLower(input)) != len(input) {
		t.Fatalf("asciiLower 改变了字节长度")
	}
}
