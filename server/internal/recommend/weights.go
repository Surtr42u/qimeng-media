package recommend

import "math"

// 显式信号密度门控常量（ADR-0060）：
//   - explicitGateK：当候选池中带显式信号（收藏/点赞/关注作者）的资产数达到 K 时，
//     显式槽位 100% 激活；不足 K 时按 activeCount/K 线性平滑激活，未激活权重按
//     reclaimedImplicitRatio / reclaimedAffinityRatio 无感归并给隐式行为与特征亲和。
const (
	explicitGateK          = 20.0
	reclaimedImplicitRatio = 0.40
	reclaimedAffinityRatio = 0.60
)

// 旧 9 字段偏好映射至 v2 模式的兼容阈值（ADR-0060 过渡兼容）。
const (
	legacyExploreDiscoveryThreshold = 0.25
	legacyExploreRandomThreshold    = 0.35
	legacyFocusedEngageThreshold    = 0.16
	legacyFocusedRecencyThreshold   = 0.20
)

// modeProfile 是单个语义模式对应的内部具名参数表（非人工调参滑块）。
type modeProfile struct {
	explicitWeight    float64 // 显式信号最大槽位权重（经 gate 缩放）
	implicitWeight    float64 // 双层时间隐式行为基础权重
	affinityWeight    float64 // 多特征统一亲和基础权重
	rewarmWeight      float64 // 冷却回温曲线权重
	discoveryWeight   float64 // 未看探索发现权重
	freshnessWeight   float64 // 新入库新鲜度权重
	maxRandom         float64 // 确定性 FNV-1a 扰动幅值
	antiClusterWeight float64 // 滑动窗口防连刷单次重叠惩罚强度
	antiClusterWindow int     // 滑动窗口长度（6–8）
}

// effectiveWeights 是经显式信号密度门控重分配后的当次有效权重。
type effectiveWeights struct {
	explicit          float64
	implicit          float64
	affinity          float64
	rewarm            float64
	discovery         float64
	freshness         float64
	maxRandom         float64
	antiClusterWeight float64
	antiClusterWindow int
}

// DefaultMode 返回推荐 v2 的默认模式（smart）。
func DefaultMode() Mode { return ModeSmart }

// DefaultWeights 返回默认模式（smart）的兼容权重对象（供 httpapi 复用，单一真相源）。
func DefaultWeights() Weights { return WeightsForMode(ModeSmart) }

// WeightsForMode 返回指定模式的兼容权重对象（携带 Mode 以及供旧客户端反序列化使用的
// 安全代表性数值，且这些数值通过 MapLegacyWeightsToMode 可无损回映至原模式）。
func WeightsForMode(mode Mode) Weights {
	switch mode {
	case ModeFocused:
		return Weights{
			Mode:          ModeFocused,
			TagRelevance:  0.30,
			TagCollection: 0.18,
			Engagement:    0.18,
			Recency:       0.22,
			LikeScore:     0.06,
			Discovery:     0.08,
			Freshness:     0.04,
			BrowseDepth:   0.08,
			MaxRandom:     0.15,
		}
	case ModeExplore:
		return Weights{
			Mode:          ModeExplore,
			TagRelevance:  0.15,
			TagCollection: 0.10,
			Engagement:    0.04,
			Recency:       0.06,
			LikeScore:     0.03,
			Discovery:     0.38,
			Freshness:     0.12,
			BrowseDepth:   0.02,
			MaxRandom:     0.42,
		}
	default:
		return Weights{
			Mode:          ModeSmart,
			TagRelevance:  0.22,
			TagCollection: 0.15,
			Engagement:    0.10,
			Recency:       0.15,
			LikeScore:     0.05,
			Discovery:     0.20,
			Freshness:     0.05,
			BrowseDepth:   0.03,
			MaxRandom:     0.30,
		}
	}
}

// MapLegacyWeightsToMode 把旧版 9 维权重平滑映射到最接近的 v2 模式；若 Mode 已合法则直接采用。
func MapLegacyWeightsToMode(w Weights) Mode {
	if w.Mode.Valid() {
		return w.Mode
	}
	switch {
	case w.Discovery >= legacyExploreDiscoveryThreshold || w.MaxRandom >= legacyExploreRandomThreshold:
		return ModeExplore
	case w.Engagement >= legacyFocusedEngageThreshold || w.Recency >= legacyFocusedRecencyThreshold:
		return ModeFocused
	default:
		return ModeSmart
	}
}

// ResolveMode 从可选 Weights 指针解析生效的 v2 模式（nil 回落 ModeSmart）。
func ResolveMode(w *Weights) Mode {
	if w == nil {
		return ModeSmart
	}
	return MapLegacyWeightsToMode(*w)
}

func resolveParamsMode(p Params) Mode {
	if p.Mode.Valid() {
		return p.Mode
	}
	return ResolveMode(p.Prefs)
}

func profileForMode(mode Mode) modeProfile {
	switch mode {
	case ModeFocused:
		return modeProfile{
			explicitWeight:    0.22,
			implicitWeight:    0.26,
			affinityWeight:    0.34,
			rewarmWeight:      0.10,
			discoveryWeight:   0.05,
			freshnessWeight:   0.03,
			maxRandom:         0.08,
			antiClusterWeight: 0.12,
			antiClusterWindow: 6,
		}
	case ModeExplore:
		return modeProfile{
			explicitWeight:    0.10,
			implicitWeight:    0.06,
			affinityWeight:    0.20,
			rewarmWeight:      0.12,
			discoveryWeight:   0.36,
			freshnessWeight:   0.16,
			maxRandom:         0.28,
			antiClusterWeight: 0.24,
			antiClusterWindow: 8,
		}
	default:
		return modeProfile{
			explicitWeight:    0.18,
			implicitWeight:    0.20,
			affinityWeight:    0.28,
			rewarmWeight:      0.14,
			discoveryWeight:   0.14,
			freshnessWeight:   0.06,
			maxRandom:         0.18,
			antiClusterWeight: 0.18,
			antiClusterWindow: 7,
		}
	}
}

// explicitGate 根据候选池显式信号活跃资产数计算平滑激活门控系数（[0, 1]）。
func explicitGate(explicitActiveCount int) float64 {
	if explicitActiveCount <= 0 {
		return 0
	}
	return math.Min(1.0, float64(explicitActiveCount)/explicitGateK)
}

// resolveEffectiveWeights 按当前候选池显式信号活跃密度执行平滑门控与零浪费权重归并。
func resolveEffectiveWeights(profile modeProfile, explicitActiveCount int) effectiveWeights {
	gate := explicitGate(explicitActiveCount)
	effExplicit := profile.explicitWeight * gate
	reclaimed := profile.explicitWeight * (1.0 - gate)
	return effectiveWeights{
		explicit:          effExplicit,
		implicit:          profile.implicitWeight + reclaimed*reclaimedImplicitRatio,
		affinity:          profile.affinityWeight + reclaimed*reclaimedAffinityRatio,
		rewarm:            profile.rewarmWeight,
		discovery:         profile.discoveryWeight,
		freshness:         profile.freshnessWeight,
		maxRandom:         profile.maxRandom,
		antiClusterWeight: profile.antiClusterWeight,
		antiClusterWindow: profile.antiClusterWindow,
	}
}
