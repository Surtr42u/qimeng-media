package recommend

import "slices"

// randomMask 与 randomDivisor 是 randomFactor 的确定性哈希换算参数
// （取 16bit / 65535 × maxRandom，跨平台确定性可复现）。
const (
	randomMask    = 0xFFFF
	randomDivisor = 65535
)

// dailyPenaltyStep 是每日去重惩罚的每展示一次扣分（−0.8×n，n=今日已展示次数）。
const dailyPenaltyStep = 0.8

// scoredItem 只携带输入下标和总分；排序/打散/防连刷重排不反复搬运完整 Item，
// 最终输出时才复制命中的条目。输入及其嵌套切片在算法内始终只读。
type scoredItem struct {
	index int
	score float64
}

// Recommend 动态自适应智能推荐 v2 入口（纯函数，无 IO，ADR-0060）。
//
// 流程：空输入短路 → 显式信号密度门控 + 分类型 P90 log1p + 双层时间兴趣画像 →
// 分池 TF-IDF 层级标签与多特征统一亲和 → 冷却回温 + 发现 + 新鲜度 →
// FNV-1a 确定性扰动 − 每日展示惩罚 → 降序 → seed>0 同分桶打散 →
// 滑动窗口防连刷重排 → 视频/图片自然比例交错 → 截断 Limit。
//
// 确定性承诺：同 (items, now, mode, seed) 输出严格逐位可复现；常规流与 COS 流
// 通过独立候选输入实现 100% 物理隔离。
func Recommend(items []Item, p Params) []Item {
	return Prepare(items, p).Items(p.Seed, p.Limit)
}

// RecommendIDs 共享同一评分/重排/混合核心，直接装配完整或限量 ID，不复制 Item。
func RecommendIDs(items []Item, p Params) []string {
	return Prepare(items, p).IDs(p.Seed, p.Limit)
}

// Prepared 仅由调用者在本轮固定输入/模式/时刻中复用。输入及切片保持只读；
// 每个 seed 独立叠加确定性扰动、排序、同分桶打散、防连刷重排与视频/图片混合。
type Prepared struct {
	items           []Item
	weights         effectiveWeights
	baseScores      []float64 // 与 seed 无关的确定性基础分（不含 randomFactor 与 dailyPenalty）
	clusterKeys     [][]int32
	clusterKeyCount int
}

// Prepare 只做与 seed 无关的准备；空输入不分配，模式与有效权重立即固定。
func Prepare(items []Item, p Params) *Prepared {
	if len(items) == 0 {
		return &Prepared{}
	}

	mode := resolveParamsMode(p)
	profile := profileForMode(mode)
	signals, explicitActiveCount := buildItemSignals(items, p.Now)
	w := resolveEffectiveWeights(profile, explicitActiveCount)
	affinities := computeAffinityScores(items, signals)
	clusterKeys, clusterKeyCount := buildClusterIndex(items)

	baseScores := make([]float64, len(items))
	for i := range items {
		it := &items[i]
		sig := signals[i]
		rewarm := rewarmScore(it.Stats.ViewCount, it.Stats.LastViewedAt, sig.itemLove, p.Now)
		disc := discoveryScore(it.Stats.ViewCount)
		fresh := freshnessScore(it.CreatedAt, p.Now)

		baseScores[i] = sig.explicitScore*w.explicit +
			sig.implicitScore*w.implicit +
			affinities[i]*w.affinity +
			rewarm*w.rewarm +
			disc*w.discovery +
			fresh*w.freshness
	}

	return &Prepared{
		items:           items,
		weights:         w,
		baseScores:      baseScores,
		clusterKeys:     clusterKeys,
		clusterKeyCount: clusterKeyCount,
	}
}

func (r *Prepared) order(seed int) []scoredItem {
	n := len(r.items)
	scored := make([]scoredItem, n)
	for i := range r.items {
		penalty := 0.0
		if r.items[i].ShownToday > 0 {
			penalty = -dailyPenaltyStep * float64(r.items[i].ShownToday)
		}
		randBoost := randomFactorOf(r.items[i].AssetID, seed) * r.weights.maxRandom
		scored[i] = scoredItem{
			index: i,
			score: r.baseScores[i] + randBoost + penalty,
		}
	}

	slices.SortStableFunc(scored, func(a, b scoredItem) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		default:
			return 0
		}
	})

	if seed > 0 {
		shuffleBuckets(scored, seed)
	}
	return rerankAntiCluster(scored, r.clusterKeys, r.clusterKeyCount, r.weights.antiClusterWindow, r.weights.antiClusterWeight)
}

// Items 保留原 Recommend 的完整字段及 Limit 语义。
func (r *Prepared) Items(seed, limit int) []Item {
	if len(r.items) == 0 {
		return nil
	}
	return balanceOrder(r.items, r.order(seed), seed, limit, func(index int) Item { return r.items[index] })
}

// IDs 与 Items 使用唯一排序、重排与混合实现，仅最终装配类型不同。
func (r *Prepared) IDs(seed, limit int) []string {
	if len(r.items) == 0 {
		return nil
	}
	return balanceOrder(r.items, r.order(seed), seed, limit, func(index int) string { return r.items[index].AssetID })
}

// randomFactorOf 确定性随机扰动：FNV-1a32(AssetID) xor seed 取低 16 位
// 归一化到 [0,1]。禁止真随机（同 seed 必须可复现）。
func randomFactorOf(assetID string, seed int) float64 {
	h := fnv1a32(assetID) ^ uint32(seed)
	return float64(h&randomMask) / randomDivisor
}

// fnv1a32 是 FNV-1a 32bit 哈希（32 位素数为种子，标准 FNV 参数）。
func fnv1a32(s string) uint32 {
	var h uint32 = 2166136261
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
