package perceptualhash

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
)

const (
	// DefaultMaxCandidates 限制单次聚类最多扫描的候选资产数，保障内存与耗时严格有界。
	DefaultMaxCandidates = 50_000
	// DefaultMaxDhashDistance / DefaultMaxPhashDistance 为默认视觉相似汉明距离阈值（0..20）。
	DefaultMaxDhashDistance = 8
	DefaultMaxPhashDistance = 10
	// MaxAllowedDistance 是协议允许的最大汉明距离上界（防过宽阈值把整库聚成一团）。
	MaxAllowedDistance = 20
	// DefaultMaxGroupSize 限制单个视觉相似候选组的最大成员数，防止纯色/黑屏批量聚爆响应。
	DefaultMaxGroupSize = 50
)

// Candidate 是参与视觉相似聚类的单条资产指纹与启发式保留权重输入。
type Candidate struct {
	AssetID       string
	DHash64       uint64
	PHash64       uint64
	ContentSHA256 string
	Width         int64
	Height        int64
	SizeBytes     int64
	Favorited     bool
	LikeCount     int
	TagCount      int
	ViewCount     int
	PlayCount     int
	BrowseSeconds int64
}

// ClusterOptions 控制视觉相似聚类阈值、精确去重过滤与安全上限。
type ClusterOptions struct {
	MaxDhashDistance int
	MaxPhashDistance int
	ExcludeExact     bool
	MaxCandidates    int
	MaxGroupSize     int
	// IsPairIgnored 可选成对忽略谓词（无 IO 纯内存查表）；返回 true 时这对资产不建立相似邻接。
	IsPairIgnored func(assetIDA, assetIDB string) bool
}

// DefaultClusterOptions 返回生产默认的视觉相似聚类参数。
func DefaultClusterOptions() ClusterOptions {
	return ClusterOptions{
		MaxDhashDistance: DefaultMaxDhashDistance,
		MaxPhashDistance: DefaultMaxPhashDistance,
		ExcludeExact:     true,
		MaxCandidates:    DefaultMaxCandidates,
		MaxGroupSize:     DefaultMaxGroupSize,
	}
}

// GroupMember 表示单个视觉相似组内的成员及其相对推荐锚点的汉明距离。
type GroupMember struct {
	AssetID       string
	DHashDistance int
	PHashDistance int
}

// SimilarGroup 表示一个视觉相似候选组（锚点星型聚类，无链式漂移）。
// Min*/Max* 统计组内非锚点成员相对 RecommendedKeepAssetID 锚点的最小/最大汉明距离。
type SimilarGroup struct {
	GroupID                string
	MinDhashDistance       int
	MaxDhashDistance       int
	MinPhashDistance       int
	MaxPhashDistance       int
	RecommendedKeepAssetID string
	Members                []GroupMember
}

// ClusterResult 是视觉相似聚类的完整输出。
type ClusterResult struct {
	Groups        []SimilarGroup
	Truncated     bool
	ScannedAssets int
}

// mihBandSpec 定义 64 位哈希的鸽笼多索引分桶切分方案。
// 任意方案均满足 sum(widths) == 64 且 len(widths)*(maxBandErr+1) > radius，
// 由鸽笼原理保证与暴力全枚举 100% 一致的精确召回（零漏检）。
type mihBandSpec struct {
	shifts     []uint
	widths     []uint
	masks      []uint64
	maxBandErr int
}

func selectMIHBandSpec(radius int) mihBandSpec {
	var (
		widths []uint
		maxErr int
	)
	switch {
	case radius <= 3:
		widths = []uint{16, 16, 16, 16}
		maxErr = 0
	case radius <= 7:
		widths = []uint{16, 16, 16, 16}
		maxErr = 1
	case radius <= 9:
		widths = []uint{13, 13, 13, 13, 12}
		maxErr = 1
	case radius <= 11:
		widths = []uint{11, 11, 11, 11, 10, 10}
		maxErr = 1
	case radius <= 15:
		widths = []uint{8, 8, 8, 8, 8, 8, 8, 8}
		maxErr = 1
	default:
		// radius 16..20：7 段（6×9 + 1×10 = 64 位），7*(2+1)=21 > 20，精确无漏检。
		widths = []uint{9, 9, 9, 9, 9, 9, 10}
		maxErr = 2
	}
	shifts := make([]uint, len(widths))
	masks := make([]uint64, len(widths))
	var offset uint
	for i, w := range widths {
		shifts[i] = offset
		masks[i] = (uint64(1) << w) - 1
		offset += w
	}
	return mihBandSpec{shifts: shifts, widths: widths, masks: masks, maxBandErr: maxErr}
}

func (s mihBandSpec) bandKey(hash uint64, band int) uint16 {
	return uint16((hash >> s.shifts[band]) & s.masks[band])
}

// forEachNeighborKey 枚举与 key 汉明距离不超过 maxBandErr（0/1/2）的全部子段桶键。
func forEachNeighborKey(key uint16, width uint, maxErr int, visit func(uint16)) {
	visit(key)
	if maxErr < 1 {
		return
	}
	for b1 := uint(0); b1 < width; b1++ {
		k1 := key ^ (uint16(1) << b1)
		visit(k1)
		if maxErr >= 2 {
			for b2 := b1 + 1; b2 < width; b2++ {
				visit(k1 ^ (uint16(1) << b2))
			}
		}
	}
}

// PickRecommendedKeep 按确定性启发式从候选中挑选推荐保留资产 ID（仅作只读建议）：
// 分辨率 width*height 降序 → sizeBytes 降序 → 收藏优先 → 点赞/标签/浏览播放/停留时长降序 → assetId 升序。
func PickRecommendedKeep(candidates []Candidate) string {
	if len(candidates) == 0 {
		return ""
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if compareKeepPriority(c, best) < 0 {
			best = c
		}
	}
	return best.AssetID
}

// compareKeepPriority 返回负值表示 a 比 b 更值得保留（确定性全序）。
func compareKeepPriority(a, b Candidate) int {
	if c := cmp.Compare(pixelArea(&b), pixelArea(&a)); c != 0 {
		return c
	}
	if c := cmp.Compare(b.SizeBytes, a.SizeBytes); c != 0 {
		return c
	}
	if a.Favorited != b.Favorited {
		if a.Favorited {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(b.LikeCount, a.LikeCount); c != 0 {
		return c
	}
	if c := cmp.Compare(b.TagCount, a.TagCount); c != 0 {
		return c
	}
	if c := cmp.Compare(b.ViewCount+b.PlayCount, a.ViewCount+a.PlayCount); c != 0 {
		return c
	}
	if c := cmp.Compare(b.BrowseSeconds, a.BrowseSeconds); c != 0 {
		return c
	}
	return cmp.Compare(a.AssetID, b.AssetID)
}

func pixelArea(c *Candidate) int64 {
	if c.Width <= 0 || c.Height <= 0 {
		return 0
	}
	return c.Width * c.Height
}

func clampDistance(v int) int {
	if v < 0 {
		return 0
	}
	if v > MaxAllowedDistance {
		return MaxAllowedDistance
	}
	return v
}

// ClusterSimilar 执行有界、确定性、防链式漂移的视觉相似聚类。
//
// 聚类策略与确定性契约：
//  1. 按 AssetID 升序截断至 MaxCandidates（默认 50,000），超出时置 Truncated=true。
//  2. 按 compareKeepPriority 全序排列候选，高优先级资产优先作为星型锚点，
//     组内每个成员均直接满足 dhashDist<=maxD && phashDist<=maxP（彻底避免并查集 A~B~C~D 链式漂移），
//     且单组人数受 MaxGroupSize（默认 50）封顶，内存严格 O(N)。
//  3. 索引层使用鸽笼多索引分桶（MIH）在较紧的哈希维度上精确查表，结果与暴力扫描完全一致。
//  4. ExcludeExact=true 时，若组内全部成员共享同一非空 ContentSHA256 则跳过。
//  5. 输出组按「最小总距离升序 → 最大总距离升序 → 成员数降序 → 锚点 AssetID 升序」确定性排序。
func ClusterSimilar(candidates []Candidate, opts ClusterOptions) ClusterResult {
	maxCandidates := opts.MaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = DefaultMaxCandidates
	}
	maxGroupSize := opts.MaxGroupSize
	if maxGroupSize <= 0 {
		maxGroupSize = DefaultMaxGroupSize
	}
	if maxGroupSize < 2 {
		maxGroupSize = 2
	}
	maxD := clampDistance(opts.MaxDhashDistance)
	maxP := clampDistance(opts.MaxPhashDistance)

	work := slices.Clone(candidates)
	slices.SortFunc(work, func(a, b Candidate) int {
		return cmp.Compare(a.AssetID, b.AssetID)
	})
	truncated := false
	if len(work) > maxCandidates {
		work = work[:maxCandidates]
		truncated = true
	}
	if len(work) < 2 {
		return ClusterResult{Groups: []SimilarGroup{}, Truncated: truncated, ScannedAssets: len(work)}
	}

	// 按保留优先级全序排序，使每个锚点天然成为其星型组的推荐保留资产。
	slices.SortFunc(work, compareKeepPriority)

	indexByPHash := maxP < maxD
	radius := maxD
	if indexByPHash {
		radius = maxP
	}
	spec := selectMIHBandSpec(radius)
	buckets := buildMIHBuckets(work, spec, indexByPHash)

	assigned := make([]bool, len(work))
	seen := make([]uint32, len(work))
	groups := make([]SimilarGroup, 0)

	for i := range work {
		if assigned[i] {
			continue
		}
		matches := collectAnchorMatches(work, i, buckets, spec, indexByPHash, maxD, maxP, assigned, seen, opts.IsPairIgnored)
		assigned[i] = true
		if len(matches) == 0 {
			continue
		}
		if len(matches) > maxGroupSize-1 {
			matches = matches[:maxGroupSize-1]
		}
		for _, m := range matches {
			assigned[m.idx] = true
		}
		if opts.ExcludeExact && allShareExactSHA256(work, i, matches) {
			continue
		}
		groups = append(groups, buildSimilarGroup(work, i, matches))
	}

	sortSimilarGroups(groups)
	return ClusterResult{
		Groups:        groups,
		Truncated:     truncated,
		ScannedAssets: len(work),
	}
}

type anchorMatch struct {
	idx   int
	dDist int
	pDist int
}

func buildMIHBuckets(work []Candidate, spec mihBandSpec, indexByPHash bool) []map[uint16][]int {
	buckets := make([]map[uint16][]int, len(spec.widths))
	for b := range buckets {
		buckets[b] = make(map[uint16][]int)
	}
	for i, c := range work {
		h := c.DHash64
		if indexByPHash {
			h = c.PHash64
		}
		for b := range spec.widths {
			k := spec.bandKey(h, b)
			buckets[b][k] = append(buckets[b][k], i)
		}
	}
	return buckets
}

func collectAnchorMatches(
	work []Candidate,
	anchorIdx int,
	buckets []map[uint16][]int,
	spec mihBandSpec,
	indexByPHash bool,
	maxD, maxP int,
	assigned []bool,
	seen []uint32,
	isPairIgnored func(assetIDA, assetIDB string) bool,
) []anchorMatch {
	anchor := work[anchorIdx]
	anchorHash := anchor.DHash64
	if indexByPHash {
		anchorHash = anchor.PHash64
	}
	stamp := uint32(anchorIdx + 1)
	var matches []anchorMatch

	for b, w := range spec.widths {
		key := spec.bandKey(anchorHash, b)
		table := buckets[b]
		forEachNeighborKey(key, w, spec.maxBandErr, func(probe uint16) {
			for _, j := range table[probe] {
				if j <= anchorIdx || assigned[j] || seen[j] == stamp {
					continue
				}
				seen[j] = stamp
				dDist := HammingDistance(anchor.DHash64, work[j].DHash64)
				if dDist > maxD {
					continue
				}
				pDist := HammingDistance(anchor.PHash64, work[j].PHash64)
				if pDist > maxP {
					continue
				}
				if isPairIgnored != nil && isPairIgnored(anchor.AssetID, work[j].AssetID) {
					continue
				}
				matches = append(matches, anchorMatch{idx: j, dDist: dDist, pDist: pDist})
			}
		})
	}

	slices.SortFunc(matches, func(a, b anchorMatch) int {
		if c := cmp.Compare(a.dDist+a.pDist, b.dDist+b.pDist); c != 0 {
			return c
		}
		if c := cmp.Compare(a.dDist, b.dDist); c != 0 {
			return c
		}
		if c := cmp.Compare(a.pDist, b.pDist); c != 0 {
			return c
		}
		return cmp.Compare(work[a.idx].AssetID, work[b.idx].AssetID)
	})
	return matches
}

func allShareExactSHA256(work []Candidate, anchorIdx int, matches []anchorMatch) bool {
	sha := work[anchorIdx].ContentSHA256
	if sha == "" {
		return false
	}
	for _, m := range matches {
		if work[m.idx].ContentSHA256 != sha {
			return false
		}
	}
	return true
}

func buildSimilarGroup(work []Candidate, anchorIdx int, matches []anchorMatch) SimilarGroup {
	members := make([]GroupMember, 0, len(matches)+1)
	ids := make([]string, 0, len(matches)+1)
	anchorID := work[anchorIdx].AssetID
	members = append(members, GroupMember{AssetID: anchorID, DHashDistance: 0, PHashDistance: 0})
	ids = append(ids, anchorID)

	minD, maxD := matches[0].dDist, matches[0].dDist
	minP, maxP := matches[0].pDist, matches[0].pDist
	for _, m := range matches {
		id := work[m.idx].AssetID
		members = append(members, GroupMember{
			AssetID:       id,
			DHashDistance: m.dDist,
			PHashDistance: m.pDist,
		})
		ids = append(ids, id)
		if m.dDist < minD {
			minD = m.dDist
		}
		if m.dDist > maxD {
			maxD = m.dDist
		}
		if m.pDist < minP {
			minP = m.pDist
		}
		if m.pDist > maxP {
			maxP = m.pDist
		}
	}
	return SimilarGroup{
		GroupID:                ComputeGroupID(ids),
		MinDhashDistance:       minD,
		MaxDhashDistance:       maxD,
		MinPhashDistance:       minP,
		MaxPhashDistance:       maxP,
		RecommendedKeepAssetID: anchorID,
		Members:                members,
	}
}

// ComputeGroupID 为一组资产 ID 生成确定性 16 位 hex 组标识（与输入顺序无关）。
func ComputeGroupID(assetIDs []string) string {
	sorted := slices.Clone(assetIDs)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte("sim:" + AlgoVersion + ":" + strings.Join(sorted, ",")))
	return hex.EncodeToString(sum[:8])
}

func sortSimilarGroups(groups []SimilarGroup) {
	slices.SortFunc(groups, func(a, b SimilarGroup) int {
		if c := cmp.Compare(a.MinDhashDistance+a.MinPhashDistance, b.MinDhashDistance+b.MinPhashDistance); c != 0 {
			return c
		}
		if c := cmp.Compare(a.MaxDhashDistance+a.MaxPhashDistance, b.MaxDhashDistance+b.MaxPhashDistance); c != 0 {
			return c
		}
		if c := cmp.Compare(len(b.Members), len(a.Members)); c != 0 {
			return c
		}
		return cmp.Compare(a.RecommendedKeepAssetID, b.RecommendedKeepAssetID)
	})
}
