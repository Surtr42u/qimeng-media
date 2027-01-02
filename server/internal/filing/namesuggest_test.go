package filing

// namesuggest_test.go：作品名序号联想纯函数的表驱动回归（铁律 3：纯函数
// 行为由单元测试锁定）。覆盖端点描述的口径：规范化匹配（去扩展名/空白折叠/
// ASCII 大小写不敏感/少空格吸附/包含与分词匹配）、多种序号风格（裸/括号/全角
// 括号/方括号/前缀标记）、多角色多样性轮转防独占、无序号族智能推荐、cap 8、
// 前导零位宽保留等。

import (
	"reflect"
	"testing"
)

func TestSuggestSeriesNames(t *testing.T) {
	exampleNames := []string{"守望先锋 DVA 1.png", "守望先锋 DVA 2.mp4", "守望先锋 DVA（特写）.png"}

	cases := []struct {
		name  string
		names []string
		q     string
		want  []string
	}{
		{"协议示例：连续裸序号推进+跨扩展名+全角括号修饰同族跳过", exampleNames, "守望先锋dva", []string{"守望先锋 DVA 3"}},
		{"括号序号推进", []string{"旅行 (1).jpg", "旅行 (2).jpg"}, "旅行", []string{"旅行 (3)"}},
		{"全角括号序号推进（无空号）", []string{"名（1）.png", "名（2）.png"}, "名", []string{"名（3）"}},
		{"全角方括号与前导零保留", []string{"名【01】.png", "名【02】.png"}, "名", []string{"名【03】"}},
		{"前导零跨进位保留位宽（01..09 连续推进至 10）", []string{
			"名 01.jpg", "名 02.jpg", "名 03.jpg", "名 04.jpg", "名 05.jpg",
			"名 06.jpg", "名 07.jpg", "名 08.jpg", "名 09.jpg",
		}, "名", []string{"名 10"}},
		{"常见标记前缀序号", []string{"作品 No.01.mp4"}, "作品", []string{"作品 No.02"}},
		{"混合风格同族：最大序号成员的风格胜出并优先补最小空号", []string{"名 12.png", "名 (2).jpg"}, "名", []string{"名 1"}},
		{"序号平局取裸风格（连续 1..2）", []string{"x 1.png", "x (2).png", "x 2.jpg"}, "x", []string{"x 3"}},
		{"大写输入吸附库内小写写法", []string{"守望先锋 dva 1.png"}, "守望先锋DVA", []string{"守望先锋 dva 2"}},
		{"小写输入吸附库内大写写法", exampleNames, "守望先锋DVA", []string{"守望先锋 DVA 3"}},
		{"输入带尾随空格折叠命中", exampleNames, "  守望先锋 dva  ", []string{"守望先锋 DVA 3"}},
		{"输入多空格折叠命中", []string{"守望先锋 DVA 1.png"}, "守望先锋   DVA", []string{"守望先锋 DVA 2"}},
		{"建议保留库内多空格原样", []string{"组图  (1).jpg", "组图  (2).jpg"}, "组图", []string{"组图  (3)"}},
		{"扩展名去重前缀命中", []string{"海景 1.png", "海景.backup.jpg"}, "海景", []string{"海景 2"}},
		{"q 带扩展名同命中", exampleNames, "守望先锋dva.png", []string{"守望先锋 DVA 3"}},
		{"法环多角色共存：各角色主体优先曝光，玛丽卡不霸占全部槽位", []string{
			"法环 玛丽卡 01.mp4", "法环 玛丽卡 02.mp4",
			"法环 玛丽卡 特写 01.mp4", "法环 玛丽卡 礼服 01.mp4",
			"法环 菈妮 01.mp4",
			"法环 梅琳娜.mp4", // 无序号单文件
			"法环 瑟濂 01.mp4",
		}, "法环", []string{
			"法环 玛丽卡 03",
			"法环 梅琳娜 2",
			"法环 瑟濂 02",
			"法环 菈妮 02",
			"法环 玛丽卡 特写 02",
			"法环 玛丽卡 礼服 02",
		}},
		{"中段角色名匹配：搜菈妮命中法环系列", []string{"法环 菈妮 01.mp4", "法环 玛丽卡 01.mp4"}, "菈妮", []string{"法环 菈妮 02"}},
		{"中段作品名匹配：搜法环命中艾尔登法环全称", []string{"艾尔登法环 菈妮 01.mp4"}, "法环", []string{"艾尔登法环 菈妮 02"}},
		{"多族排序与 cap 8 上限截断", []string{
			"p a 1.png", "p b 1.png", "p c 1.png", "p d 1.png",
			"p e 1.png", "p f 1.png", "p g 1.png", "p h 1.png",
			"p i 1.png", "p j 1.png",
		}, "p", []string{
			"p a 2", "p b 2", "p c 2", "p d 2",
			"p e 2", "p f 2", "p g 2", "p h 2",
		}},
		{"无边界词不产生伪系列", []string{"夕阳（特写）.png", "夕阳风景.jpg"}, "夕阳", []string{}},
		{"序号族与无独立子实体单词命中并存：只出序号族且补最小空号", []string{"名 3.png", "名单.jpg"}, "名", []string{"名 1"}},
		{"整名纯数字无名字部分不构成系列", []string{"12.png"}, "1", []string{}},
		{"无空白紧贴数字不算序号", []string{"v2.png"}, "v", []string{}},
		{"括号内容非数字不算序号", []string{"名 (特写).png"}, "名", []string{}},
		{"空 q → 空列表", exampleNames, "", []string{}},
		{"纯空白 q → 空列表", exampleNames, "   ", []string{}},
		{"无命中 → 空列表", exampleNames, "不存在", []string{}},
		{"dva 模糊匹配包含点的 D.Va No.01", []string{"守望先锋 D.Va No.01.mp4"}, "dva", []string{"守望先锋 D.Va No.02"}},
		{"玛莲妮亚真名直接检索下一序号", []string{"艾尔登法环 玛莲妮亚 01.mp4"}, "玛莲妮亚", []string{"艾尔登法环 玛莲妮亚 02"}},
		{"点文件按无扩展名处理", []string{".gitignore"}, ".gitigno", []string{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SuggestSeriesNames(c.names, c.q)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("SuggestSeriesNames(%q)=%#v, want %#v", c.q, got, c.want)
			}
		})
	}

	t.Run("女武神别名扩展检索命中玛莲妮亚文件", func(t *testing.T) {
		names := []string{"艾尔登法环 玛莲妮亚 01.mp4", "艾尔登法环 玛丽卡 01.mp4"}
		got := SuggestSeriesNames(names, "女武神", "玛莲妮亚", "Malenia")
		want := []string{"艾尔登法环 玛莲妮亚 02"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("期望 %#v，实际 %#v", want, got)
		}
	})
}

// TestSuggestSeriesNamesMandatorySmallestGap 锁定强制补最小空号核心语义：
// 删号留空、合集覆盖删 1/2 留 3..7、组图跨号空缺、真前导零与非前导零两位数隔离、无空号顺延。
func TestSuggestSeriesNamesMandatorySmallestGap(t *testing.T) {
	cases := []struct {
		name  string
		names []string
		q     string
		want  []string
	}{
		{"{1,3} 强制补 2", []string{"名 1.mp4", "名 3.mp4"}, "名", []string{"名 2"}},
		{"{3..7} 删 1/2 后强制占 1", []string{"名 3.mp4", "名 4.mp4", "名 5.mp4", "名 6.mp4", "名 7.mp4"}, "名", []string{"名 1"}},
		{"{1 (1), 3 (1)} 组图间空号强制补 2", []string{"名 1 (1).png", "名 3 (1).png"}, "名", []string{"名 2"}},
		{"{01, 03} 真实前导零补 02", []string{"名 01.jpg", "名 03.jpg"}, "名", []string{"名 02"}},
		{"{10, 11} 两位数无前导零补 1（不误变 01）", []string{"名 10.jpg", "名 11.jpg"}, "名", []string{"名 1"}},
		{"{007} 三位真前导零补 001", []string{"名 007.jpg"}, "名", []string{"名 001"}},
		{"{1, 2, 3} 无空号顺延 4", []string{"名 1.mp4", "名 2.mp4", "名 3.mp4"}, "名", []string{"名 4"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := SuggestSeriesNames(c.names, c.q); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("SuggestSeriesNames(%q)=%#v, want %#v", c.q, got, c.want)
			}
		})
	}
}

// TestSuggestSeriesNamesDeterministic：相同输入不同顺序 → 相同建议
// （族排序与成员平局判定都不得依赖输入顺序）。
func TestSuggestSeriesNamesDeterministic(t *testing.T) {
	a := []string{"名 (2).jpg", "名 12.png", "名（特写）.png"}
	b := []string{"名（特写）.png", "名 12.png", "名 (2).jpg"}
	want := []string{"名 1"}
	if got := SuggestSeriesNames(a, "名"); !reflect.DeepEqual(got, want) {
		t.Fatalf("顺序一=%#v, want %#v", got, want)
	}
	if got := SuggestSeriesNames(b, "名"); !reflect.DeepEqual(got, want) {
		t.Fatalf("顺序二=%#v, want %#v", got, want)
	}
}
