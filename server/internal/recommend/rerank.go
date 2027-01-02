package recommend

import (
	"math"
	"slices"
)

// 滑动窗口防连刷重排常量（ADR-0060）：
//   - antiClusterLookahead：每步贪心前瞻候选上限，将复杂度严格锁定为 O(N × 32) 防大库退化；
//   - antiClusterMaxPenaltyCap：单条候选最大防连刷扣分上限（严格低于 dailyPenaltyStep=0.8，
//     保证防连刷绝不会把今日已展示过的资产顶到未展示资产之前）。
const (
	antiClusterLookahead     = 32
	antiClusterMaxOverlap    = 2.0
	antiClusterMaxPenaltyCap = 0.45

	clusterKindAuthor uint8 = iota + 1
	clusterKindCosWork
	clusterKindCharacter
	clusterKindSource
)

type clusterKey struct {
	kind uint8
	val  string
}

// buildClusterIndex 为每条资产预编译聚类键整数 ID（作者 / COS 作品 / 角色 / 出处），
// 使重排热路径零字符串比较、零 map 分配。
func buildClusterIndex(items []Item) ([][]int32, int) {
	n := len(items)
	keysByItem := make([][]int32, n)
	keyToID := make(map[clusterKey]int32, n)
	allIDs := make([]int32, 0, n*2)

	for i := range items {
		it := &items[i]
		start := len(allIDs)
		add := func(kind uint8, val string) {
			if val == "" {
				return
			}
			k := clusterKey{kind: kind, val: val}
			id, ok := keyToID[k]
			if !ok {
				id = int32(len(keyToID))
				keyToID[k] = id
			}
			if slices.Contains(allIDs[start:], id) {
				return
			}
			allIDs = append(allIDs, id)
		}
		for _, au := range it.Authors {
			add(clusterKindAuthor, au.AuthorID)
		}
		add(clusterKindCosWork, it.CosWork)
		for _, ch := range it.Characters {
			add(clusterKindCharacter, ch)
		}
		add(clusterKindSource, it.Source)
		if len(allIDs) > start {
			keysByItem[i] = allIDs[start:len(allIDs):len(allIDs)]
		}
	}
	return keysByItem, len(keyToID)
}

// rerankAntiCluster 确定性贪心滑动窗口重排：
// 在前瞻池（最多 32 条）中挑出 score - clusterPenalty 最高的候选（同分保序），
// 对滑动窗口内近期出现过的同作者 / 同 COS 作品 / 同角色 / 同出处施加距离递减惩罚。
func rerankAntiCluster(scored []scoredItem, keysByItem [][]int32, keyCount int, window int, weight float64) []scoredItem {
	n := len(scored)
	if n <= 1 || keyCount == 0 || window <= 0 || weight <= 0 {
		return scored
	}

	lastSeen := make([]int, keyCount)
	for i := range lastSeen {
		lastSeen[i] = -1
	}

	lookahead := min(antiClusterLookahead, n)
	pool := make([]scoredItem, lookahead)
	copy(pool, scored[:lookahead])
	nextCursor := lookahead

	out := make([]scoredItem, 0, n)
	for pos := 0; pos < n; pos++ {
		bestIdx := 0
		bestAdjusted := math.Inf(-1)
		for j := range pool {
			cand := pool[j]
			overlap := 0.0
			for _, kid := range keysByItem[cand.index] {
				prev := lastSeen[kid]
				if prev < 0 {
					continue
				}
				dist := pos - prev
				if dist > 0 && dist <= window {
					overlap += float64(window+1-dist) / float64(window)
				}
			}
			if overlap > antiClusterMaxOverlap {
				overlap = antiClusterMaxOverlap
			}
			penalty := math.Min(weight*overlap, antiClusterMaxPenaltyCap)
			adjusted := cand.score - penalty
			if adjusted > bestAdjusted {
				bestAdjusted = adjusted
				bestIdx = j
			}
		}

		picked := pool[bestIdx]
		out = append(out, picked)
		for _, kid := range keysByItem[picked.index] {
			lastSeen[kid] = pos
		}

		// 保持前瞻池原有相对次序，确保同分时严格保序可复现。
		copy(pool[bestIdx:], pool[bestIdx+1:])
		if nextCursor < n {
			pool[len(pool)-1] = scored[nextCursor]
			nextCursor++
		} else {
			pool = pool[:len(pool)-1]
		}
	}
	return out
}
