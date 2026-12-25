package recommend

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// TestV2ExplicitSignalAdaptiveGating 锁定不变量 ③：
// 无显式信号时显式槽位自动零浪费归并给隐式与亲和（权重总和守恒）；
// 随着收藏/点赞/关注资产增多，显式权重平滑激活并拉高显式喜爱资产。
func TestV2ExplicitSignalAdaptiveGating(t *testing.T) {
	prof := profileForMode(ModeSmart)
	baseSum := prof.explicitWeight + prof.implicitWeight + prof.affinityWeight +
		prof.rewarmWeight + prof.discoveryWeight + prof.freshnessWeight

	zero := resolveEffectiveWeights(prof, 0)
	if zero.explicit != 0 {
		t.Fatalf("0 显式信号时 explicit 权重应为 0，得到 %v", zero.explicit)
	}
	zeroSum := zero.explicit + zero.implicit + zero.affinity + zero.rewarm + zero.discovery + zero.freshness
	if math.Abs(zeroSum-baseSum) > 1e-12 {
		t.Fatalf("权重归并应守恒: got=%v want=%v", zeroSum, baseSum)
	}
	if zero.implicit <= prof.implicitWeight || zero.affinity <= prof.affinityWeight {
		t.Fatalf("0 显式信号时隐式与亲和权重均应吸收归并槽位: %+v", zero)
	}

	mid := resolveEffectiveWeights(prof, 10)
	full := resolveEffectiveWeights(prof, 25)
	if !(zero.explicit < mid.explicit && mid.explicit < full.explicit) {
		t.Fatalf("显式权重应随活跃数平滑递增: 0=%v 10=%v 25=%v", zero.explicit, mid.explicit, full.explicit)
	}
	if math.Abs(full.explicit-prof.explicitWeight) > 1e-12 {
		t.Fatalf("达到 K 后显式权重应满额激活: got=%v want=%v", full.explicit, prof.explicitWeight)
	}

	// 端到端验证：当库内存在充足显式信号时，带收藏+点赞+关注作者的资产基础分显著高于无显式信号对照资产。
	items := make([]Item, 25)
	for i := range items {
		items[i] = makeItem(fmt.Sprintf("exp-%02d", i), "image", fixedNow)
		if i < 20 {
			items[i].IsFavorite = true
			items[i].LikeCount = 3
			items[i].Authors = []AuthorRef{{AuthorID: "au-fav", AuthorType: "regular", Followed: true}}
		}
	}
	p := Prepare(items, Params{Now: fixedNow, Mode: ModeSmart})
	if p.baseScores[0] <= p.baseScores[24] {
		t.Fatalf("显式激活后收藏+点赞+关注资产基础分应显著高于无显式对照: fav=%v plain=%v", p.baseScores[0], p.baseScores[24])
	}
}

// TestV2PerMediaTypeP90ResistsOutlier 锁定不变量 ④：
// 分 media_type 计算 P90 log1p 软上限，彻底根治单条 18,262s 视频极值压扁其余 90% 资产与图片的问题。
func TestV2PerMediaTypeP90ResistsOutlier(t *testing.T) {
	items := make([]Item, 0, 14)
	// 9 条正常视频（30s..110s）+ 1 条 18,262s 极值视频
	for i := 0; i < 9; i++ {
		it := makeItem(fmt.Sprintf("v-norm-%d", i), "video", fixedNow)
		it.Stats = Stats{ViewCount: 1, BrowseSeconds: int64(30 + i*10)}
		items = append(items, it)
	}
	outlier := makeItem("v-outlier", "video", fixedNow)
	outlier.Stats = Stats{ViewCount: 1, BrowseSeconds: 18262}
	items = append(items, outlier)

	// 4 条图片（停留 4s..10s），应落入独立 image P90 桶而不受视频时长污染
	for i := 0; i < 4; i++ {
		it := makeItem(fmt.Sprintf("img-%d", i), "image", fixedNow)
		it.Stats = Stats{ViewCount: 1, BrowseSeconds: int64(4 + i*2)}
		items = append(items, it)
	}

	sigs, _ := buildItemSignals(items, fixedNow)
	// 正常 60s 视频（索引 3）的 implicitScore 应远高于旧版线性被压扁的 60/18262 ≈ 0.003
	if sigs[3].implicitScore < 0.70 {
		t.Fatalf("P90 log1p 抗极值失效，60s 正常视频被 18262s 极值压扁: got=%v", sigs[3].implicitScore)
	}
	// 图片 10s（索引 13）在图片桶内应接近满分，不被视频桶 18262s 压扁
	if sigs[13].implicitScore < 0.90 {
		t.Fatalf("图片桶未独立归一化，10s 图片分过低: got=%v", sigs[13].implicitScore)
	}
}

// TestV2DualLayerTemporalProfile 锁定不变量 ⑤：
// 近期带日事件按 30 天半衰期衰减，远期带日事件与 legacy 无日事件保留 0.35 底色。
func TestV2DualLayerTemporalProfile(t *testing.T) {
	nowDate := time.Date(fixedNow.Year(), fixedNow.Month(), fixedNow.Day(), 0, 0, 0, 0, time.UTC)

	recentItem := makeItem("recent", "video", fixedNow)
	recentItem.Stats = Stats{ViewCount: 4, BrowseSeconds: 120}
	recentItem.DatedEvents = []DatedEvent{{Day: fixedNow.Format("2006-01-02"), ViewCount: 4, BrowseSeconds: 120}}

	midItem := makeItem("mid-30d", "video", fixedNow)
	midItem.Stats = Stats{ViewCount: 4, BrowseSeconds: 120}
	midItem.DatedEvents = []DatedEvent{{Day: fixedNow.AddDate(0, 0, -30).Format("2006-01-02"), ViewCount: 4, BrowseSeconds: 120}}

	ancientDated := makeItem("old-120d", "video", fixedNow)
	ancientDated.Stats = Stats{ViewCount: 4, BrowseSeconds: 120}
	ancientDated.DatedEvents = []DatedEvent{{Day: fixedNow.AddDate(0, 0, -120).Format("2006-01-02"), ViewCount: 4, BrowseSeconds: 120}}

	legacyOnly := makeItem("legacy", "video", fixedNow)
	legacyOnly.Stats = Stats{ViewCount: 4, BrowseSeconds: 120} // DatedEvents 为空 → 全量归 legacy 0.35

	engRecent, _ := temporalWeightedActivity(&recentItem, nowDate, 1.2)
	engMid, _ := temporalWeightedActivity(&midItem, nowDate, 1.2)
	engAncient, _ := temporalWeightedActivity(&ancientDated, nowDate, 1.2)
	engLegacy, _ := temporalWeightedActivity(&legacyOnly, nowDate, 1.2)

	if !(engRecent > engMid && engMid > engAncient) {
		t.Fatalf("双层衰减单调性失效: recent=%v mid=%v ancient=%v", engRecent, engMid, engAncient)
	}
	if math.Abs(engAncient-engLegacy) > 1e-9 {
		t.Fatalf("远期带日事件应与 legacy 同享 0.35 底色: ancient=%v legacy=%v", engAncient, engLegacy)
	}
	if math.Abs(engLegacy-4.0*legacyInterestFloor) > 1e-9 {
		t.Fatalf("legacy 有效权重应为 0.35×4=%v，得到 %v", 4.0*legacyInterestFloor, engLegacy)
	}
}

// TestV2ScopedTFIDFAndParentChildDiscount 锁定不变量 ⑥：
// 分池 TF-IDF 自动压低高频泛标签并突出细分子集；同资产同时带父子标签时父标签权重温和折减防重复双计。
func TestV2ScopedTFIDFAndParentChildDiscount(t *testing.T) {
	// 构造 20 张图：所有 20 张都挂泛标签「单人」；其中 3 张挂「高跟鞋(父)+过膝靴(子)」且有 2 张被高喜爱；
	// 另有 2 张挂「高跟鞋(父)+凉鞋(子)」未看过；其余未看过。
	// 目标验证：未看过的「过膝靴」候选亲和分显著高于未看过的「凉鞋」候选与仅挂「单人」候选。
	items := make([]Item, 20)
	for i := range items {
		items[i] = makeItem(fmt.Sprintf("img-%02d", i), "image", fixedNow)
		tags := []TagDetail{{TagID: "t-solo", Scope: "image", Name: "单人"}}
		switch {
		case i < 3:
			tags = append(tags,
				TagDetail{TagID: "t-heel", Scope: "image", Name: "高跟鞋"},
				TagDetail{TagID: "t-boot", Scope: "image", Name: "过膝靴", ParentID: "t-heel"},
			)
			if i < 2 {
				items[i].Stats = Stats{ViewCount: 5, BrowseSeconds: 90}
			}
		case i < 5:
			tags = append(tags,
				TagDetail{TagID: "t-heel", Scope: "image", Name: "高跟鞋"},
				TagDetail{TagID: "t-sandal", Scope: "image", Name: "凉鞋", ParentID: "t-heel"},
			)
		}
		items[i].TagDetails = tags
	}

	sigs, _ := buildItemSignals(items, fixedNow)
	aff := computeAffinityScores(items, sigs)
	unseenBoot := aff[2]
	unseenSandal := aff[3]
	unseenSolo := aff[10]

	if !(unseenBoot > unseenSandal && unseenSandal > unseenSolo) {
		t.Fatalf("分池 TF-IDF + 父子折减排序不符预期: boot=%v sandal=%v solo=%v", unseenBoot, unseenSandal, unseenSolo)
	}

	// 验证父子折减直接生效：含子标签时父标签权重乘以 parentTagDiscount (0.45)。
	idf := map[string]float64{
		scopedTagKey("image", "t-heel"): 2.0,
		scopedTagKey("image", "t-boot"): 3.0,
	}
	wt := weightedTagsForItem([]TagDetail{
		{TagID: "t-heel", Scope: "image", Name: "高跟鞋"},
		{TagID: "t-boot", Scope: "image", Name: "过膝靴", ParentID: "t-heel"},
	}, idf)
	if len(wt) != 2 || math.Abs(wt[0].weight-2.0*parentTagDiscount) > 1e-12 || math.Abs(wt[1].weight-3.0) > 1e-12 {
		t.Fatalf("父子折减系数不符: %+v", wt)
	}
}

// TestV2CooldownAndRewarmCurve 锁定不变量 ⑦：
// <12h 刚打开过轻度冷却；3–30 天高喜爱度内容进入回温峰值窗口自然浮现重温；从未看过保持中性基线。
func TestV2CooldownAndRewarmCurve(t *testing.T) {
	justOpened := fixedNow.Add(-2 * time.Hour)
	rewarmWindow := fixedNow.Add(-10 * 24 * time.Hour)
	nostalgia := fixedNow.Add(-90 * 24 * time.Hour)

	cool := rewarmScore(3, &justOpened, 0.9, fixedNow)
	never := rewarmScore(0, nil, 0.0, fixedNow)
	warmHigh := rewarmScore(3, &rewarmWindow, 0.9, fixedNow)
	warmLow := rewarmScore(1, &rewarmWindow, 0.1, fixedNow)
	oldHigh := rewarmScore(3, &nostalgia, 0.9, fixedNow)

	if !(cool < never && never < warmHigh) {
		t.Fatalf("冷却/未看/回温相对关系不符: cool=%v never=%v warmHigh=%v", cool, never, warmHigh)
	}
	if warmHigh <= warmLow {
		t.Fatalf("回温窗口内高喜爱度应高于低喜爱度: high=%v low=%v", warmHigh, warmLow)
	}
	if oldHigh <= cool {
		t.Fatalf("超过 30 天的高喜爱度老内容仍应保留正怀旧分而非跌零: old=%v cool=%v", oldHigh, cool)
	}
}

// TestV2SlidingWindowAntiClustering 锁定不变量 ⑧：
// 滑动窗口重排打破头部作者/COS 作品的连续刷屏，同时保持确定性可复现。
func TestV2SlidingWindowAntiClustering(t *testing.T) {
	// 12 张图：前 6 张属于头部作者 head（分稍高），后 6 张分属 6 位不同作者（分略低但差值在窗口惩罚内）。
	items := make([]Item, 12)
	scored := make([]scoredItem, 12)
	for i := 0; i < 6; i++ {
		items[i] = makeItem(fmt.Sprintf("head-%d", i), "image", fixedNow)
		items[i].Authors = []AuthorRef{{AuthorID: "au-head", AuthorType: "regular"}}
		scored[i] = scoredItem{index: i, score: 0.90 - float64(i)*0.005}
	}
	for i := 0; i < 6; i++ {
		idx := 6 + i
		items[idx] = makeItem(fmt.Sprintf("alt-%d", i), "image", fixedNow)
		items[idx].Authors = []AuthorRef{{AuthorID: fmt.Sprintf("au-alt-%d", i), AuthorType: "regular"}}
		scored[idx] = scoredItem{index: idx, score: 0.85 - float64(i)*0.005}
	}

	keys, keyCount := buildClusterIndex(items)
	reranked := rerankAntiCluster(scored, keys, keyCount, 7, 0.18)
	if len(reranked) != 12 {
		t.Fatalf("重排丢失候选: got=%d", len(reranked))
	}
	// 首项保持最高分 head-0，但第 2 项不应仍是同作者连刷（应切入 alt 作者）。
	if items[reranked[0].index].Authors[0].AuthorID != "au-head" {
		t.Fatalf("首项应保持最高分头部资产，得到 %s", items[reranked[0].index].AssetID)
	}
	if items[reranked[1].index].Authors[0].AuthorID == "au-head" {
		t.Fatalf("防连刷未生效：前两项仍连续同作者 %s / %s", items[reranked[0].index].AssetID, items[reranked[1].index].AssetID)
	}
	// 确定性复现
	again := rerankAntiCluster(scored, keys, keyCount, 7, 0.18)
	for i := range reranked {
		if reranked[i] != again[i] {
			t.Fatalf("防连刷重排不满足确定性复现: pos=%d", i)
		}
	}
}

// TestV2CosAndRegularPoolPhysicalIsolation 锁定不变量 ②：
// 常规流候选池与 COS 独立池各自运行 P90/特征画像/重排，COS 流的 cosAuthor/cosWork 亲和独立生效，
// 与常规流完全零交叉污染。
func TestV2CosAndRegularPoolPhysicalIsolation(t *testing.T) {
	cosItems := []Item{
		{
			AssetID: "cos-loved-1", MediaType: "image", CreatedAt: fixedNow.Add(-2 * time.Hour),
			CosWork: "作品甲", Authors: []AuthorRef{{AuthorID: "cos_a", AuthorType: "cos"}},
			Stats: Stats{ViewCount: 6, BrowseSeconds: 80},
		},
		{
			AssetID: "cos-loved-2", MediaType: "image", CreatedAt: fixedNow.Add(-2 * time.Hour),
			CosWork: "作品甲", Authors: []AuthorRef{{AuthorID: "cos_a", AuthorType: "cos"}},
			Stats: Stats{ViewCount: 5, BrowseSeconds: 70},
		},
		{
			AssetID: "cos-unseen-match", MediaType: "image", CreatedAt: fixedNow.Add(-2 * time.Hour),
			CosWork: "作品甲", Authors: []AuthorRef{{AuthorID: "cos_a", AuthorType: "cos"}},
		},
		{
			AssetID: "cos-unseen-other", MediaType: "image", CreatedAt: fixedNow.Add(-2 * time.Hour),
			CosWork: "作品乙", Authors: []AuthorRef{{AuthorID: "cos_b", AuthorType: "cos"}},
		},
		{
			AssetID: "cos-other-peer", MediaType: "image", CreatedAt: fixedNow.Add(-2 * time.Hour),
			CosWork: "作品乙", Authors: []AuthorRef{{AuthorID: "cos_b", AuthorType: "cos"}},
		},
	}

	p := Prepare(cosItems, Params{Now: fixedNow, Mode: ModeFocused})
	// 未看过的同 COS 作者+作品候选应凭 COS 亲和高于无关未看 COS 候选
	if p.baseScores[2] <= p.baseScores[3] {
		t.Fatalf("COS 独立池应由 cosAuthor+cosWork 亲和驱动: match=%v other=%v", p.baseScores[2], p.baseScores[3])
	}
}

// TestV2LegacyWeightsMappingAndModes 锁定不变量 ⑨ 与 3 模式差异：
// 旧 9 权重 JSON 平滑映射至 smart/focused/explore；explore 更偏好未看新资产，focused 更偏好已高喜爱同类资产。
func TestV2LegacyWeightsMappingAndModes(t *testing.T) {
	if got := MapLegacyWeightsToMode(Weights{Discovery: 0.30}); got != ModeExplore {
		t.Fatalf("高 discovery 应映射 explore，得到 %s", got)
	}
	if got := MapLegacyWeightsToMode(Weights{MaxRandom: 0.40}); got != ModeExplore {
		t.Fatalf("高 maxRandom 应映射 explore，得到 %s", got)
	}
	if got := MapLegacyWeightsToMode(Weights{Engagement: 0.20}); got != ModeFocused {
		t.Fatalf("高 engagement 应映射 focused，得到 %s", got)
	}
	if got := MapLegacyWeightsToMode(Weights{Recency: 0.25}); got != ModeFocused {
		t.Fatalf("高 recency 应映射 focused，得到 %s", got)
	}
	if got := MapLegacyWeightsToMode(DefaultWeights()); got != ModeSmart {
		t.Fatalf("默认旧权重应映射 smart，得到 %s", got)
	}
	// 三种模式通过 WeightsForMode 往返映射到自身
	for _, m := range []Mode{ModeSmart, ModeFocused, ModeExplore} {
		w := WeightsForMode(m)
		w.Mode = "" // 模拟旧客户端剥离 mode 仅保留 9 数值
		if got := MapLegacyWeightsToMode(w); got != m {
			t.Fatalf("模式 %s 代表性旧权重回映失败: got=%s", m, got)
		}
	}

	// 模式语义差异：未看新入库 vs 已常看老资产
	oldLoved := makeItem("old-loved", "image", fixedNow)
	oldLoved.CreatedAt = fixedNow.AddDate(0, 0, -60)
	oldLoved.Stats = Stats{ViewCount: 8, BrowseSeconds: 100}
	unseenFresh := makeItem("unseen-fresh", "image", fixedNow)
	unseenFresh.CreatedAt = fixedNow.Add(-time.Hour)

	pFocused := Prepare([]Item{oldLoved, unseenFresh}, Params{Now: fixedNow, Mode: ModeFocused})
	pExplore := Prepare([]Item{oldLoved, unseenFresh}, Params{Now: fixedNow, Mode: ModeExplore})
	focusedGap := pFocused.baseScores[1] - pFocused.baseScores[0]
	exploreGap := pExplore.baseScores[1] - pExplore.baseScores[0]
	if exploreGap <= focusedGap {
		t.Fatalf("explore 模式对未看新资产的相对倾向应高于 focused: exploreGap=%v focusedGap=%v", exploreGap, focusedGap)
	}
}
