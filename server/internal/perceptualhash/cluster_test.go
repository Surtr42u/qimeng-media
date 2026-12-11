package perceptualhash

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// clusterBruteForce 使用 O(N^2) 暴力全扫描执行与 ClusterSimilar 相同的锚点星型聚类，
// 用于对拍验证鸽笼多索引分桶（MIH）在全部阈值档位 0..20 下 100% 精确无漏检。
func clusterBruteForce(candidates []Candidate, opts ClusterOptions) ClusterResult {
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
	slices.SortFunc(work, compareKeepPriority)

	assigned := make([]bool, len(work))
	groups := make([]SimilarGroup, 0)
	for i := range work {
		if assigned[i] {
			continue
		}
		var matches []anchorMatch
		for j := i + 1; j < len(work); j++ {
			if assigned[j] {
				continue
			}
			dDist := HammingDistance(work[i].DHash64, work[j].DHash64)
			if dDist > maxD {
				continue
			}
			pDist := HammingDistance(work[i].PHash64, work[j].PHash64)
			if pDist > maxP {
				continue
			}
			matches = append(matches, anchorMatch{idx: j, dDist: dDist, pDist: pDist})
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
	return ClusterResult{Groups: groups, Truncated: truncated, ScannedAssets: len(work)}
}

func flipRandomBits(rng *rand.Rand, h uint64, flips int) uint64 {
	if flips <= 0 {
		return h
	}
	perm := rng.Perm(64)
	for i := 0; i < flips && i < 64; i++ {
		h ^= uint64(1) << uint(perm[i])
	}
	return h
}

func TestClusterSimilarMIHMatchesBruteForceAllThresholds(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 20261207))
	// 构造 240 条含多聚类团与随机噪声的候选，覆盖所有 6 档 MIH 分桶配置（0..3, 4..7, 8..9, 10..11, 12..15, 16..20）。
	candidates := make([]Candidate, 0, 240)
	for cluster := 0; cluster < 30; cluster++ {
		baseD := rng.Uint64()
		baseP := rng.Uint64()
		for k := 0; k < 5; k++ {
			flipsD := rng.IntN(21)
			flipsP := rng.IntN(21)
			candidates = append(candidates, Candidate{
				AssetID:       fmt.Sprintf("c-%02d-%d", cluster, k),
				DHash64:       flipRandomBits(rng, baseD, flipsD),
				PHash64:       flipRandomBits(rng, baseP, flipsP),
				ContentSHA256: fmt.Sprintf("sha-%02d-%d", cluster, k),
				Width:         int64(1000 + rng.IntN(2000)),
				Height:        int64(800 + rng.IntN(1600)),
				SizeBytes:     int64(100_000 + rng.IntN(500_000)),
			})
		}
	}
	for i := 0; i < 90; i++ {
		candidates = append(candidates, Candidate{
			AssetID:   fmt.Sprintf("noise-%03d", i),
			DHash64:   rng.Uint64(),
			PHash64:   rng.Uint64(),
			SizeBytes: int64(50_000 + i),
		})
	}

	thresholdPairs := [][2]int{
		{0, 0},
		{2, 3},
		{5, 7},
		{8, 10},
		{10, 8}, // 测试 pHash 阈值更紧时的维度切换
		{11, 11},
		{14, 15},
		{18, 20},
		{20, 17},
	}
	for _, pair := range thresholdPairs {
		opts := ClusterOptions{
			MaxDhashDistance: pair[0],
			MaxPhashDistance: pair[1],
			ExcludeExact:     true,
			MaxGroupSize:     10,
		}
		got := ClusterSimilar(candidates, opts)
		want := clusterBruteForce(candidates, opts)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("阈值 (%d,%d) MIH 与暴力扫描结果不一致:\ngot=%+v\nwant=%+v", pair[0], pair[1], got, want)
		}
	}
}

func TestClusterSimilarPreventsChainingDrift(t *testing.T) {
	// 构造链式序列 A -> B -> C -> D，每相邻对距离 6（<=8），但 A 与 C 距 12、A 与 D 距 18（均 >8）。
	// 锚点星型聚类必须保证组内每个成员相对锚点直接满足距离 <= 8，绝不把 D 链式拖入 A 组。
	cA := Candidate{AssetID: "a", DHash64: 0x0000000000000000, PHash64: 0x0000000000000000, Width: 2000, Height: 2000, SizeBytes: 4000}
	cB := Candidate{AssetID: "b", DHash64: 0x000000000000003f, PHash64: 0x000000000000003f, Width: 1800, Height: 1800, SizeBytes: 3000}
	cC := Candidate{AssetID: "c", DHash64: 0x0000000000000fff, PHash64: 0x0000000000000fff, Width: 1600, Height: 1600, SizeBytes: 2000}
	cD := Candidate{AssetID: "d", DHash64: 0x000000000003ffff, PHash64: 0x000000000003ffff, Width: 1400, Height: 1400, SizeBytes: 1000}

	res := ClusterSimilar([]Candidate{cD, cB, cA, cC}, DefaultClusterOptions())
	if len(res.Groups) != 2 {
		t.Fatalf("应拆成 {a,b} 与 {c,d} 两组以防链式漂移，实际得到 %d 组: %+v", len(res.Groups), res.Groups)
	}
	for _, g := range res.Groups {
		if g.MaxDhashDistance > DefaultMaxDhashDistance || g.MaxPhashDistance > DefaultMaxPhashDistance {
			t.Fatalf("组内存在超出阈值的链式漂移成员: %+v", g)
		}
		if len(g.Members) != 2 {
			t.Fatalf("每组应仅 2 成员: %+v", g)
		}
	}
}

func TestClusterSimilarExcludeExactAndKeepHeuristic(t *testing.T) {
	// 1. 纯同 SHA-256 组：ExcludeExact=true 跳过，ExcludeExact=false 保留。
	exactA := Candidate{AssetID: "exact-a", DHash64: 0x1111, PHash64: 0x2222, ContentSHA256: "same-sha", SizeBytes: 100}
	exactB := Candidate{AssetID: "exact-b", DHash64: 0x1111, PHash64: 0x2222, ContentSHA256: "same-sha", SizeBytes: 100}
	// 2. 未算完 SHA-256（空串）即使完全同视觉指纹也须保留。
	unhashedA := Candidate{AssetID: "unhashed-a", DHash64: 0xaaaa000000000000, PHash64: 0xbbbb000000000000, SizeBytes: 200, Favorited: true}
	unhashedB := Candidate{AssetID: "unhashed-b", DHash64: 0xaaaa000000000000, PHash64: 0xbbbb000000000000, SizeBytes: 200}
	// 3. 不同 SHA-256 的相似图：验证分辨率/大小/收藏推荐保留优先级。
	simHiRes := Candidate{AssetID: "sim-hires", DHash64: 0x0f0f0f0f0f0f0f0f, PHash64: 0x123456789abcdef0, ContentSHA256: "sha-hi", Width: 1920, Height: 1080, SizeBytes: 500}
	simLoRes := Candidate{AssetID: "sim-lores", DHash64: 0x0f0f0f0f0f0f0f0e, PHash64: 0x123456789abcdef1, ContentSHA256: "sha-lo", Width: 1280, Height: 720, SizeBytes: 900, Favorited: true}

	input := []Candidate{exactB, simLoRes, unhashedB, exactA, simHiRes, unhashedA}

	optsExcl := DefaultClusterOptions()
	resExcl := ClusterSimilar(input, optsExcl)
	if len(resExcl.Groups) != 2 {
		t.Fatalf("ExcludeExact=true 应跳过纯同 SHA 组并保留其余 2 组，got %d: %+v", len(resExcl.Groups), resExcl.Groups)
	}

	optsIncl := DefaultClusterOptions()
	optsIncl.ExcludeExact = false
	resIncl := ClusterSimilar(input, optsIncl)
	if len(resIncl.Groups) != 3 {
		t.Fatalf("ExcludeExact=false 应保留全部 3 组，got %d", len(resIncl.Groups))
	}

	// 验证分辨率大优先于 sizeBytes/favorited，且同分辨率同大小时收藏优先。
	foundHiRes := false
	foundFav := false
	for _, g := range resExcl.Groups {
		if g.RecommendedKeepAssetID == "sim-hires" {
			foundHiRes = true
		}
		if g.RecommendedKeepAssetID == "unhashed-a" {
			foundFav = true
		}
	}
	if !foundHiRes || !foundFav {
		t.Fatalf("推荐保留启发式未生效: %+v", resExcl.Groups)
	}
}

func TestClusterSimilarDeterministicOrderAndTruncation(t *testing.T) {
	items := []Candidate{
		{AssetID: "id-5", DHash64: 0x01, PHash64: 0x01, ContentSHA256: "s5", Width: 100, Height: 100},
		{AssetID: "id-1", DHash64: 0x01, PHash64: 0x01, ContentSHA256: "s1", Width: 200, Height: 200},
		{AssetID: "id-3", DHash64: 0x01, PHash64: 0x03, ContentSHA256: "s3", Width: 150, Height: 150},
		{AssetID: "id-2", DHash64: 0x01, PHash64: 0x01, ContentSHA256: "s2", Width: 180, Height: 180},
		{AssetID: "id-4", DHash64: 0x01, PHash64: 0x01, ContentSHA256: "s4", Width: 120, Height: 120},
	}
	reversed := slices.Clone(items)
	slices.Reverse(reversed)

	opts := ClusterOptions{
		MaxDhashDistance: 8,
		MaxPhashDistance: 10,
		ExcludeExact:     true,
		MaxCandidates:    4, // 截断到前 4 个按 AssetID 排序的候选（id-1..id-4）
		MaxGroupSize:     3, // 单组封顶 3
	}
	r1 := ClusterSimilar(items, opts)
	r2 := ClusterSimilar(reversed, opts)
	if !reflect.DeepEqual(r1, r2) {
		t.Fatalf("不同输入顺序产生不同聚类输出:\nr1=%+v\nr2=%+v", r1, r2)
	}
	if !r1.Truncated || r1.ScannedAssets != 4 {
		t.Fatalf("截断标志或扫描数异常: truncated=%v scanned=%d", r1.Truncated, r1.ScannedAssets)
	}
	if len(r1.Groups) != 1 || len(r1.Groups[0].Members) != 3 {
		t.Fatalf("MaxGroupSize=3 应封顶成员数为 3: %+v", r1.Groups)
	}
}
