package recommend

import (
	"math"
	"slices"
	"time"
)

// 动态自适应评分常量（ADR-0060）：所有核心系数集中具名管理。
const (
	// dayDuration 是一天的时长，用于时间间隔折算。
	dayDuration = 24 * time.Hour
	// dayLayout 与 store.DayLayout 保持一致（纯包不依赖 store）。
	dayLayout = "2006-01-02"

	// 双层时间兴趣画像常量：
	//   - interestHalfLifeDays：近期带日行为 30 天指数半衰期；
	//   - legacyInterestFloor：远期与 day IS NULL 历史迁入行为长期底色下限；
	//   - shortTermMaxBoost：当近期带日行为占比趋近 100% 时，近期超额兴趣的平滑增益上限。
	interestHalfLifeDays = 30.0
	legacyInterestFloor  = 0.35
	shortTermMaxBoost    = 0.50

	// 分 media_type P90 log1p 归一化常量：
	//   - percentileRankP90：P90 顺序统计分位；
	//   - minP90Floor：最小正分位下限（0.1，低于 0.35 历史底色避免压扁存量单次行为桶，且 log1p(0.1)>0 绝不除零）；
	//   - 桶内无正值样本时的安全正兜底值。
	percentileRankP90       = 0.90
	minP90Floor             = 0.10
	fallbackP90Engage       = 1.0
	fallbackP90DwellVideo   = 60.0
	fallbackP90DwellImage   = 15.0
	fallbackP90DwellAnim    = 20.0
	implicitEngageShare     = 0.60
	implicitDwellShare      = 0.40
	explicitFavShare        = 0.55
	explicitLikeShare       = 0.35
	explicitFollowShare     = 0.35
	itemLoveExplicitBase    = 0.25
	itemLoveExplicitGateAdd = 0.35

	// 冷却回温曲线常量：
	//   - rewarmCooldownHours：刚打开过（<12h）轻度冷却窗口；
	//   - rewarmStartDays / rewarmEndDays：3d–30d 经典回温窗口；
	//   - rewarmNostalgiaHalfLifeDays：超过 30 天后高喜爱度内容的缓衰减半衰期。
	rewarmNeverViewed           = 0.45
	rewarmCooldownHours         = 12.0
	rewarmCooldownFloor         = 0.05
	rewarmCooldownCeiling       = 0.20
	rewarmStartDays             = 3.0
	rewarmEndDays               = 30.0
	rewarmPeakBase              = 0.45
	rewarmPeakLoveScale         = 0.55
	rewarmNostalgiaBase         = 0.40
	rewarmNostalgiaLoveScale    = 0.35
	rewarmNostalgiaHalfLifeDays = 90.0

	// 发现与新鲜度常量：
	//   - discoveryDivisor：观看次数达 5 次后未看发现分归零；
	//   - freshnessHalfLifeDays：首次入库新鲜度 14 天平滑半衰期。
	discoveryDivisor      = 5.0
	freshnessHalfLifeDays = 14.0
)

// mediaBucketNorms 保存某一 media_type 桶的实时 P90 软上限。
type mediaBucketNorms struct {
	p90Engage float64
	p90Dwell  float64
	hasDwell  bool
}

// itemSignals 是单条资产在 Prepare 阶段预计算的与 seed 无关的行为信号。
type itemSignals struct {
	effectiveEngage float64
	effectiveDwell  float64
	implicitScore   float64
	explicitScore   float64
	itemLove        float64
}

// buildItemSignals 计算全候选池的双层时间衰减行为、分媒体类型 P90 log1p 归一化、
// 显式信号密度统计与单资产综合喜爱度（itemLove）。
func buildItemSignals(items []Item, now time.Time) ([]itemSignals, int) {
	n := len(items)
	signals := make([]itemSignals, n)
	if n == 0 {
		return signals, 0
	}

	// 第 1 遍：统计全池近期带日事件占比（recentRatio），用于平滑调节短期画像比重。
	nowDate := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var totalDatedOps, totalLegacyOps float64
	for i := range items {
		it := &items[i]
		datedV, datedP := 0, 0
		for _, ev := range it.DatedEvents {
			datedV += ev.ViewCount
			datedP += ev.PlayCount
		}
		legacyV := max(0, it.Stats.ViewCount-datedV)
		legacyP := max(0, it.Stats.PlayCount-datedP)
		totalDatedOps += float64(datedV + datedP)
		totalLegacyOps += float64(legacyV + legacyP)
	}
	recentRatio := 0.0
	if totalOps := totalDatedOps + totalLegacyOps; totalOps > 0 {
		recentRatio = totalDatedOps / totalOps
	}
	shortBoost := 1.0 + shortTermMaxBoost*recentRatio

	// 第 2 遍：按双层时间画像计算每条资产的 effectiveEngage/effectiveDwell，
	// 并收集分 media_type 桶的正值样本与显式点赞正值样本。
	var engageByBucket [mediaBucketCount][]float64
	var dwellByBucket [mediaBucketCount][]float64
	positiveLikes := make([]float64, 0, n/8)
	explicitActiveCount := 0
	decayCache := make(map[string]float64, 64)

	for i := range items {
		it := &items[i]
		eng, dwl := temporalWeightedActivityCached(it, nowDate, shortBoost, decayCache)
		signals[i].effectiveEngage = eng
		signals[i].effectiveDwell = dwl

		bucket := mediaBucketIndex(it.MediaType)
		if eng > 0 {
			engageByBucket[bucket] = append(engageByBucket[bucket], eng)
		}
		if dwl > 0 {
			dwellByBucket[bucket] = append(dwellByBucket[bucket], dwl)
		}
		if it.LikeCount > 0 {
			positiveLikes = append(positiveLikes, float64(it.LikeCount))
		}
		if hasExplicitSignal(it) {
			explicitActiveCount++
		}
	}

	// 计算各 media_type 桶的 P90 软上限与显式点赞 P90。
	var normsByBucket [mediaBucketCount]mediaBucketNorms
	bucketFallbacks := [mediaBucketCount]float64{fallbackP90DwellImage, fallbackP90DwellAnim, fallbackP90DwellVideo}
	for b := 0; b < mediaBucketCount; b++ {
		normsByBucket[b] = mediaBucketNorms{
			p90Engage: percentile90(engageByBucket[b], fallbackP90Engage),
			p90Dwell:  percentile90(dwellByBucket[b], bucketFallbacks[b]),
			hasDwell:  len(dwellByBucket[b]) > 0,
		}
	}
	p90Likes := percentile90(positiveLikes, 1.0)
	gate := explicitGate(explicitActiveCount)

	// 第 3 遍：计算归一化后的 implicitScore、explicitScore 与综合喜爱度 itemLove。
	for i := range items {
		it := &items[i]
		bn := normsByBucket[mediaBucketIndex(it.MediaType)]
		engNorm := log1pNorm(signals[i].effectiveEngage, bn.p90Engage)
		dwlNorm := log1pNorm(signals[i].effectiveDwell, bn.p90Dwell)
		if bn.hasDwell {
			signals[i].implicitScore = implicitEngageShare*engNorm + implicitDwellShare*dwlNorm
		} else {
			signals[i].implicitScore = engNorm
		}
		expScore := explicitSignalScore(it, p90Likes)
		signals[i].explicitScore = expScore
		signals[i].itemLove = math.Min(1.0, signals[i].implicitScore+expScore*(itemLoveExplicitBase+itemLoveExplicitGateAdd*gate))
	}
	return signals, explicitActiveCount
}

const (
	mediaBucketImage = iota
	mediaBucketAnimatedImage
	mediaBucketVideo
	mediaBucketCount
)

func mediaBucketIndex(mediaType string) int {
	switch mediaType {
	case mediaTypeVideo:
		return mediaBucketVideo
	case mediaTypeAnimatedImage:
		return mediaBucketAnimatedImage
	default:
		return mediaBucketImage
	}
}

// temporalWeightedActivity 按「30 天半衰期近期衰减 + 0.35 历史底色」汇总单资产有效行为量。
func temporalWeightedActivity(it *Item, nowDate time.Time, shortBoost float64) (float64, float64) {
	return temporalWeightedActivityCached(it, nowDate, shortBoost, nil)
}

func temporalWeightedActivityCached(it *Item, nowDate time.Time, shortBoost float64, decayCache map[string]float64) (float64, float64) {
	var datedViews, datedPlays int
	var datedDwell int64
	var weightedEngage, weightedDwell float64

	for _, ev := range it.DatedEvents {
		datedViews += ev.ViewCount
		datedPlays += ev.PlayCount
		datedDwell += ev.BrowseSeconds

		var decay float64
		if decayCache != nil {
			var ok bool
			if decay, ok = decayCache[ev.Day]; !ok {
				decay = temporalDecayWeight(ev.Day, nowDate, shortBoost)
				decayCache[ev.Day] = decay
			}
		} else {
			decay = temporalDecayWeight(ev.Day, nowDate, shortBoost)
		}
		if ops := ev.ViewCount + ev.PlayCount; ops > 0 {
			weightedEngage += float64(ops) * decay
		}
		if ev.BrowseSeconds > 0 {
			weightedDwell += float64(ev.BrowseSeconds) * decay
		}
	}

	legacyViews := max(0, it.Stats.ViewCount-datedViews)
	legacyPlays := max(0, it.Stats.PlayCount-datedPlays)
	legacyDwell := max(int64(0), it.Stats.BrowseSeconds-datedDwell)
	if ops := legacyViews + legacyPlays; ops > 0 {
		weightedEngage += float64(ops) * legacyInterestFloor
	}
	if legacyDwell > 0 {
		weightedDwell += float64(legacyDwell) * legacyInterestFloor
	}
	return weightedEngage, weightedDwell
}

func temporalDecayWeight(day string, nowDate time.Time, shortBoost float64) float64 {
	evDate, err := time.Parse(dayLayout, day)
	if err != nil {
		return legacyInterestFloor
	}
	age := nowDate.Sub(evDate).Hours() / 24.0
	if age < 0 {
		age = 0
	}
	decay := math.Exp(-math.Ln2 * age / interestHalfLifeDays)
	if decay <= legacyInterestFloor {
		return legacyInterestFloor
	}
	return legacyInterestFloor + (decay-legacyInterestFloor)*shortBoost
}

// percentile90 返回升序样本的 P90 顺序统计量（下取整索引，天然抗单条极值污染）。
func percentile90(vals []float64, fallback float64) float64 {
	if len(vals) == 0 {
		return math.Max(fallback, minP90Floor)
	}
	slices.Sort(vals)
	idx := int(float64(len(vals)-1) * percentileRankP90)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(vals) {
		idx = len(vals) - 1
	}
	return math.Max(vals[idx], minP90Floor)
}

func log1pNorm(x, p90 float64) float64 {
	if x <= 0 {
		return 0
	}
	if p90 < minP90Floor {
		p90 = minP90Floor
	}
	v := math.Log1p(x) / math.Log1p(p90)
	if v > 1.0 {
		return 1.0
	}
	return v
}

func hasExplicitSignal(it *Item) bool {
	if it.IsFavorite || it.LikeCount > 0 {
		return true
	}
	for _, au := range it.Authors {
		if au.Followed {
			return true
		}
	}
	return false
}

func explicitSignalScore(it *Item, p90Likes float64) float64 {
	score := 0.0
	if it.IsFavorite {
		score += explicitFavShare
	}
	if it.LikeCount > 0 {
		score += explicitLikeShare * log1pNorm(float64(it.LikeCount), p90Likes)
	}
	for _, au := range it.Authors {
		if au.Followed {
			score += explicitFollowShare
			break
		}
	}
	if score > 1.0 {
		return 1.0
	}
	return score
}

// rewarmScore 冷却回温曲线：
//   - 从未看过：中性基础分 0.45（配合高 discovery 与特征亲和自然推荐）；
//   - <12h 刚打开过：轻度冷却（0.05..0.20）避免刚看完立刻重推；
//   - 12h–3d：平滑过渡至中性基线；
//   - 3d–30d：高喜爱度内容进入回温峰值窗口自然浮现重温；
//   - >30d：怀旧缓衰减，高喜爱度经典维持正基线而非跌零。
func rewarmScore(viewCount int, lastViewed *time.Time, itemLove float64, now time.Time) float64 {
	if viewCount <= 0 || lastViewed == nil || lastViewed.IsZero() {
		return rewarmNeverViewed
	}
	age := now.Sub(*lastViewed)
	if age < 0 {
		age = 0
	}
	ageHours := age.Hours()
	ageDays := ageHours / 24.0

	switch {
	case ageHours < rewarmCooldownHours:
		ratio := ageHours / rewarmCooldownHours
		return rewarmCooldownFloor + (rewarmCooldownCeiling-rewarmCooldownFloor)*ratio
	case ageDays < rewarmStartDays:
		spanHours := rewarmStartDays*24.0 - rewarmCooldownHours
		ratio := (ageHours - rewarmCooldownHours) / spanHours
		return rewarmCooldownCeiling + (rewarmNeverViewed-rewarmCooldownCeiling)*ratio
	case ageDays <= rewarmEndDays:
		return math.Min(1.0, rewarmPeakBase+rewarmPeakLoveScale*itemLove)
	default:
		decay := math.Exp(-math.Ln2 * (ageDays - rewarmEndDays) / rewarmNostalgiaHalfLifeDays)
		return rewarmNostalgiaBase + rewarmNostalgiaLoveScale*itemLove*decay
	}
}

func discoveryScore(viewCount int) float64 {
	if viewCount <= 0 {
		return 1.0
	}
	v := 1.0 - math.Min(float64(viewCount)/discoveryDivisor, 1.0)
	if v < 0 {
		return 0
	}
	return v
}

// freshnessScore 新鲜度：按首次入库时间 14 天半衰期平滑衰减；零值时间返回 0。
func freshnessScore(createdAt, now time.Time) float64 {
	if createdAt.IsZero() || now.IsZero() {
		return 0
	}
	age := float64(now.Sub(createdAt)) / float64(dayDuration)
	if age < 0 {
		age = 0
	}
	return math.Exp(-math.Ln2 * age / freshnessHalfLifeDays)
}
