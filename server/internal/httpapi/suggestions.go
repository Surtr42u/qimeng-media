// suggestions.go：搜索框补全与空态推荐端点（GET /api/v1/search/suggestions，T-05 / ADR-0060）。
//
// 两种形态：
//   - 输入补全（q 非空，recommend 忽略）：6 维候选（source/character/cosAuthor/cosWork/author/tag，
//     标签跨 video/image 同名合并去重且含隐标签）经三阶相关度排序（精确 > 前缀 > 子串 →
//     log1p(assetCount) 热度 → 名称短优先 + 字典序）；若精确/前缀命中带子集的父标签则
//     按资产数补入 2–4 个高频子集（附 parentName）；仍未满 limit 再走内置别名表补齐。
//   - 空态推荐（q 为空且 recommend=true）：从 6 维加权候选池按「70% 偏好与热度加权 +
//     30% 冷门探索」抽样，并在默认 10 条中稳定混入 2–3 条高区分度可见标签/子集。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/sourcematcher"
	"qimeng-media/server/internal/store/db"
)

// 补全端点的 limit 语义（openapi limit default=10 / maximum=50）。
const (
	defaultSuggestionLimit = 10
	maxSuggestionLimit     = 50

	// 父→子联动展开条数约束：默认补入最多 4 个高频子集；若已满 limit 且精确命中父标签，
	// 至多置换尾部 2 个低优先级子串槽位供快速收窄。
	maxChildTagExpansion      = 4
	maxTailChildTagReserve    = 2
	minLimitForTailReserve    = 3
	emptyHotSampleRatio       = 0.70
	emptyTagQuotaRatio        = 0.25
	emptyTagQuotaMinDefault   = 2
	emptyTagQuotaMaxDefault   = 3
	genericRootAssetRatio     = 0.50
	genericRootHotPenalty     = 0.25
	genericRootColdPenalty    = 0.30
	childTagHotBoost          = 1.45
	parentWithChildTagBoost   = 1.20
	nonTagOpenWeightFactor    = 2.0
	nonTagColdAssetFactor     = 0.35
	tagColdAssetFactor        = 0.50
	minMaxAssetsForGenericPen = 4
)

type suggestionMatchRank int

const (
	matchRankSubstring suggestionMatchRank = 1
	matchRankPrefix    suggestionMatchRank = 2
	matchRankExact     suggestionMatchRank = 3
)

type rankedSuggestion struct {
	suggestionType gen.SearchSuggestionType
	name           string
	parentName     string
	matchRank      suggestionMatchRank
	popularity     float64
	runeLen        int
}

type weightedCandidate struct {
	suggestionType gen.SearchSuggestionType
	name           string
	parentName     string
	hidden         bool
	hotWeight      float64
	coldWeight     float64
}

// GetApiV1SearchSuggestions 搜索框补全：q 非空走 6 维三阶补全 + 父→子展开；
// q 为空且 recommend=true 走 70%/30% 加权推荐，否则返回空列表。
func (s *Server) GetApiV1SearchSuggestions(w http.ResponseWriter, r *http.Request, params gen.GetApiV1SearchSuggestionsParams) {
	limit := defaultSuggestionLimit
	if params.Limit != nil {
		if *params.Limit < 1 || *params.Limit > maxSuggestionLimit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam,
				fmt.Sprintf("limit 取值范围 1..%d", maxSuggestionLimit))
			return
		}
		limit = *params.Limit
	}

	q := strings.TrimSpace(params.Q)
	if q == "" {
		if params.Recommend != nil && *params.Recommend {
			s.writeWeightedEmptySuggestions(w, r, limit)
			return
		}
		writeJSON(w, http.StatusOK, gen.SearchSuggestions{Items: []gen.SearchSuggestion{}})
		return
	}

	rows, err := s.q.ListSearchSuggestionCandidates(r.Context(), q)
	if err != nil {
		s.internalErr(w, "聚合搜索建议", err)
		return
	}

	ranked := rankSuggestionCandidates(rows, q)
	take := min(limit, len(ranked))

	items := make([]gen.SearchSuggestion, 0, limit)
	itemRanks := make([]suggestionMatchRank, 0, limit)
	seenItems := make(map[string]bool, limit+maxChildTagExpansion)

	var matchedParentNames []string
	seenParents := make(map[string]bool)
	hasExactParentTag := false

	for i := 0; i < take; i++ {
		c := ranked[i]
		key := suggestionKey(c.suggestionType, c.name)
		if seenItems[key] {
			continue
		}
		seenItems[key] = true
		items = append(items, gen.SearchSuggestion{
			Type:       c.suggestionType,
			Name:       c.name,
			ParentName: optionalParentName(c.parentName),
		})
		itemRanks = append(itemRanks, c.matchRank)

		if c.suggestionType == gen.SearchSuggestionTypeTag && c.matchRank >= matchRankPrefix {
			if !seenParents[c.name] {
				seenParents[c.name] = true
				matchedParentNames = append(matchedParentNames, c.name)
			}
			if c.matchRank == matchRankExact {
				hasExactParentTag = true
			}
		}
	}

	// 父→子联动展开：当输入精确或前缀命中父标签名时补入 2–4 个高频子集。
	if len(matchedParentNames) > 0 {
		items, err = s.appendChildTagSuggestions(r.Context(), matchedParentNames, hasExactParentTag, limit, items, itemRanks, seenItems)
		if err != nil {
			s.internalErr(w, "展开子标签建议", err)
			return
		}
	}

	// 仍未满 limit 时延续既有内置出处/角色别名表补齐（仅限已启用库的现存数据）。
	if len(items) < limit {
		items = s.appendBuiltinRelatedSuggestions(r.Context(), q, limit, items, seenItems)
	}

	writeJSON(w, http.StatusOK, gen.SearchSuggestions{Items: items})
}

func (s *Server) appendChildTagSuggestions(
	ctx context.Context,
	parentNames []string,
	hasExactParentTag bool,
	limit int,
	items []gen.SearchSuggestion,
	itemRanks []suggestionMatchRank,
	seenItems map[string]bool,
) ([]gen.SearchSuggestion, error) {
	payload, err := json.Marshal(parentNames)
	if err != nil {
		return items, err
	}
	children, err := s.q.ListChildTagSuggestions(ctx, string(payload))
	if err != nil {
		return items, err
	}
	if len(children) == 0 {
		return items, nil
	}

	fresh := make([]gen.SearchSuggestion, 0, min(maxChildTagExpansion, len(children)))
	for _, ch := range children {
		if ch.Name == "" {
			continue
		}
		key := suggestionKey(gen.SearchSuggestionTypeTag, ch.Name)
		if seenItems[key] {
			continue
		}
		seenItems[key] = true
		fresh = append(fresh, gen.SearchSuggestion{
			Type:       gen.SearchSuggestionTypeTag,
			Name:       ch.Name,
			ParentName: optionalParentName(ch.ParentName),
		})
		if len(fresh) >= maxChildTagExpansion {
			break
		}
	}
	if len(fresh) == 0 {
		return items, nil
	}

	if len(items) < limit {
		allow := min(len(fresh), limit-len(items))
		items = append(items, fresh[:allow]...)
		return items, nil
	}

	// 已满 limit 但精确命中父标签：仅置换尾部低优先级子串匹配槽位（至多 2 条），不挤掉精确/前缀命中。
	if hasExactParentTag && limit >= minLimitForTailReserve {
		tailSubstrings := 0
		for i := len(itemRanks) - 1; i >= 0 && itemRanks[i] == matchRankSubstring; i-- {
			tailSubstrings++
		}
		reserve := min(maxTailChildTagReserve, tailSubstrings, len(fresh))
		if reserve > 0 {
			keep := len(items) - reserve
			items = append(items[:keep], fresh[:reserve]...)
		}
	}
	return items, nil
}

func (s *Server) appendBuiltinRelatedSuggestions(
	ctx context.Context,
	q string,
	limit int,
	items []gen.SearchSuggestion,
	seenItems map[string]bool,
) []gen.SearchSuggestion {
	related := sourcematcher.FindBuiltinRelatedTerms(q)
	for _, char := range related.CanonicalCharacters {
		if len(items) >= limit {
			break
		}
		key := suggestionKey(gen.SearchSuggestionTypeCharacter, char)
		if seenItems[key] {
			continue
		}
		var exists int
		err := s.conn.QueryRowContext(ctx,
			`SELECT 1 FROM asset_characters ac
			 JOIN assets a ON a.asset_id = ac.asset_id
			 JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
			 WHERE ac.character_name = ? LIMIT 1`, char).Scan(&exists)
		if err == nil && exists == 1 {
			seenItems[key] = true
			items = append(items, gen.SearchSuggestion{
				Type: gen.SearchSuggestionTypeCharacter,
				Name: char,
			})
		}
	}

	for _, src := range related.CanonicalSources {
		if len(items) >= limit {
			break
		}
		key := suggestionKey(gen.SearchSuggestionTypeSource, src)
		if seenItems[key] {
			continue
		}
		var exists int
		err := s.conn.QueryRowContext(ctx,
			`SELECT 1 FROM assets a
			 JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
			 WHERE a.source = ? LIMIT 1`, src).Scan(&exists)
		if err == nil && exists == 1 {
			seenItems[key] = true
			items = append(items, gen.SearchSuggestion{
				Type: gen.SearchSuggestionTypeSource,
				Name: src,
			})
		}
	}
	return items
}

// rankSuggestionCandidates 对 6 维补全候选执行三阶相关度排序（纯函数）：
//  1. 匹配等级：精确匹配 > 前缀匹配 > 子串匹配（大小写不敏感）；
//  2. 有效热度：math.Log1p(assetCount) 降序；
//  3. 名称字符数升序 + 名称字典序 + 维度字典序。
func rankSuggestionCandidates(rows []db.ListSearchSuggestionCandidatesRow, q string) []rankedSuggestion {
	qLower := strings.ToLower(strings.TrimSpace(q))
	out := make([]rankedSuggestion, 0, len(rows))
	for _, row := range rows {
		if row.Name == "" {
			continue
		}
		rank := classifySuggestionMatch(row.Name, qLower)
		cnt := max(int64(0), row.AssetCount)
		out = append(out, rankedSuggestion{
			suggestionType: gen.SearchSuggestionType(row.SuggestionType),
			name:           row.Name,
			parentName:     row.ParentName,
			matchRank:      rank,
			popularity:     math.Log1p(float64(cnt)),
			runeLen:        utf8.RuneCountInString(row.Name),
		})
	}
	slices.SortStableFunc(out, func(a, b rankedSuggestion) int {
		if a.matchRank != b.matchRank {
			if a.matchRank > b.matchRank {
				return -1
			}
			return 1
		}
		if a.popularity != b.popularity {
			if a.popularity > b.popularity {
				return -1
			}
			return 1
		}
		if a.runeLen != b.runeLen {
			if a.runeLen < b.runeLen {
				return -1
			}
			return 1
		}
		if a.name != b.name {
			return strings.Compare(a.name, b.name)
		}
		return strings.Compare(string(a.suggestionType), string(b.suggestionType))
	})
	return out
}

func classifySuggestionMatch(name, qLower string) suggestionMatchRank {
	nameLower := strings.ToLower(name)
	switch {
	case nameLower == qLower:
		return matchRankExact
	case strings.HasPrefix(nameLower, qLower):
		return matchRankPrefix
	default:
		return matchRankSubstring
	}
}

func (s *Server) writeWeightedEmptySuggestions(w http.ResponseWriter, r *http.Request, limit int) {
	nonTagPools, tagPool, err := s.fetchWeightedSuggestionPools(r.Context())
	if err != nil {
		s.internalErr(w, "空态推荐搜索词", err)
		return
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	items := selectWeightedEmptySuggestions(nonTagPools, tagPool, limit, rng)
	writeJSON(w, http.StatusOK, gen.SearchSuggestions{Items: items})
}

func (s *Server) fetchWeightedSuggestionPools(ctx context.Context) ([][]weightedCandidate, []weightedCandidate, error) {
	sources, err := s.q.ListWeightedSourceSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}
	characters, err := s.q.ListWeightedCharacterSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}
	cosAuthors, err := s.q.ListWeightedCosAuthorSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}
	cosWorks, err := s.q.ListWeightedCosWorkSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}
	authors, err := s.q.ListWeightedAuthorSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}
	tags, err := s.q.ListWeightedTagSuggestionPool(ctx)
	if err != nil {
		return nil, nil, err
	}

	nonTagPools := [][]weightedCandidate{
		buildNonTagPool(gen.SearchSuggestionTypeSource, sources),
		buildNonTagPool(gen.SearchSuggestionTypeCharacter, characters),
		buildNonTagPool(gen.SearchSuggestionTypeCosAuthor, cosAuthors),
		buildNonTagPool(gen.SearchSuggestionTypeCosWork, cosWorks),
		buildNonTagPool(gen.SearchSuggestionTypeAuthor, authors),
	}
	tagPool := buildTagPool(tags)
	return nonTagPools, tagPool, nil
}

func buildNonTagPool[T db.ListWeightedSourceSuggestionPoolRow |
	db.ListWeightedCharacterSuggestionPoolRow |
	db.ListWeightedCosAuthorSuggestionPoolRow |
	db.ListWeightedCosWorkSuggestionPoolRow |
	db.ListWeightedAuthorSuggestionPoolRow](dim gen.SearchSuggestionType, rows []T) []weightedCandidate {
	out := make([]weightedCandidate, 0, len(rows))
	for _, raw := range rows {
		r := db.ListWeightedSourceSuggestionPoolRow(raw)
		if r.Name == "" {
			continue
		}
		opens := float64(max(int64(0), r.OpenCount))
		assets := float64(max(int64(0), r.AssetCount))
		hot := 1.0 + nonTagOpenWeightFactor*math.Log1p(opens) + math.Log1p(assets)
		cold := 1.0 / (1.0 + math.Log1p(opens) + nonTagColdAssetFactor*math.Log1p(assets))
		out = append(out, weightedCandidate{
			suggestionType: dim,
			name:           r.Name,
			parentName:     r.ParentName,
			hotWeight:      hot,
			coldWeight:     cold,
		})
	}
	return out
}

func buildTagPool(rows []db.ListWeightedTagSuggestionPoolRow) []weightedCandidate {
	maxAssets := int64(1)
	for _, r := range rows {
		if r.AssetCount > maxAssets {
			maxAssets = r.AssetCount
		}
	}
	out := make([]weightedCandidate, 0, len(rows))
	for _, r := range rows {
		if r.Name == "" {
			continue
		}
		opens := float64(max(int64(0), r.OpenCount))
		assets := float64(max(int64(0), r.AssetCount))
		hot := 1.0 + nonTagOpenWeightFactor*math.Log1p(opens) + math.Log1p(assets)
		cold := 1.0 / (1.0 + math.Log1p(opens) + tagColdAssetFactor*math.Log1p(assets))

		hasChildren := r.HasChildren != 0
		isChild := r.ParentName != ""
		switch {
		case isChild:
			hot *= childTagHotBoost
		case hasChildren:
			hot *= parentWithChildTagBoost
		}

		// 压低占全库过半的泛化顶层标签，避免「单人/室内」类宽词长期占坑。
		if !isChild && maxAssets >= minMaxAssetsForGenericPen && float64(r.AssetCount)/float64(maxAssets) > genericRootAssetRatio {
			hot *= genericRootHotPenalty
			cold *= genericRootColdPenalty
		}

		out = append(out, weightedCandidate{
			suggestionType: gen.SearchSuggestionTypeTag,
			name:           r.Name,
			parentName:     r.ParentName,
			hidden:         r.Hidden != 0,
			hotWeight:      hot,
			coldWeight:     cold,
		})
	}
	return out
}

// selectWeightedEmptySuggestions 纯函数：执行空态 70% 偏好/热度加权 + 30% 冷门探索抽样，
// 并按 limit 动态控比标签/子集（默认 10 条混入 2–3 条，优先非隐标签）。
func selectWeightedEmptySuggestions(nonTagPools [][]weightedCandidate, tagPool []weightedCandidate, limit int, rng *rand.Rand) []gen.SearchSuggestion {
	if limit <= 0 {
		return []gen.SearchSuggestion{}
	}
	nonTagTotal := 0
	for _, p := range nonTagPools {
		nonTagTotal += len(p)
	}

	visibleTags := make([]weightedCandidate, 0, len(tagPool))
	hiddenTags := make([]weightedCandidate, 0)
	for _, t := range tagPool {
		if t.hidden {
			hiddenTags = append(hiddenTags, t)
		} else {
			visibleTags = append(visibleTags, t)
		}
	}

	tagTarget := computeEmptyTagQuota(limit)
	// 先按可见标签配额；仅当总候选不足 limit 时才允许可见标签/隐标签顺延补齐。
	tagCount := min(tagTarget, len(visibleTags))
	nonTagCount := min(limit-tagCount, nonTagTotal)
	// 若非标签池不够，先由剩余可见标签补，再由隐标签补。
	if rem := limit - tagCount - nonTagCount; rem > 0 {
		extraVis := min(rem, len(visibleTags)-tagCount)
		tagCount += extraVis
	}
	hiddenCount := 0
	if rem := limit - tagCount - nonTagCount; rem > 0 && len(hiddenTags) > 0 {
		hiddenCount = min(rem, len(hiddenTags))
	}

	chosenTags := samplePoolHotCold(visibleTags, tagCount, rng)
	if hiddenCount > 0 {
		chosenTags = append(chosenTags, samplePoolHotCold(hiddenTags, hiddenCount, rng)...)
	}
	chosenNonTags := sampleMultiPoolsHotCold(nonTagPools, nonTagCount, rng)

	return interleaveTagsAndNonTags(chosenNonTags, chosenTags)
}

func computeEmptyTagQuota(limit int) int {
	switch {
	case limit <= 1:
		return 0
	case limit <= 4:
		return 1
	case limit >= 8 && limit <= 12:
		q := int(math.Round(float64(limit) * emptyTagQuotaRatio))
		return max(emptyTagQuotaMinDefault, min(emptyTagQuotaMaxDefault, q))
	default:
		return max(1, int(math.Round(float64(limit)*emptyTagQuotaRatio)))
	}
}

func samplePoolHotCold(pool []weightedCandidate, want int, rng *rand.Rand) []weightedCandidate {
	if want <= 0 || len(pool) == 0 {
		return nil
	}
	if want > len(pool) {
		want = len(pool)
	}
	remaining := slices.Clone(pool)
	hotWant := int(math.Round(float64(want) * emptyHotSampleRatio))
	coldWant := want - hotWant

	out := make([]weightedCandidate, 0, want)
	for i := 0; i < hotWant && len(remaining) > 0; i++ {
		idx := weightedDrawIndex(remaining, true, rng)
		out = append(out, remaining[idx])
		remaining = removeSwapUnordered(remaining, idx)
	}
	for i := 0; i < coldWant && len(remaining) > 0; i++ {
		idx := weightedDrawIndex(remaining, false, rng)
		out = append(out, remaining[idx])
		remaining = removeSwapUnordered(remaining, idx)
	}
	return out
}

func sampleMultiPoolsHotCold(pools [][]weightedCandidate, want int, rng *rand.Rand) []weightedCandidate {
	if want <= 0 {
		return nil
	}
	working := make([][]weightedCandidate, len(pools))
	for i := range pools {
		working[i] = slices.Clone(pools[i])
	}

	hotWant := int(math.Round(float64(want) * emptyHotSampleRatio))
	out := make([]weightedCandidate, 0, want)
	cursor := 0
	for len(out) < want {
		picked := false
		for step := 0; step < len(working); step++ {
			dimIdx := (cursor + step) % len(working)
			if len(working[dimIdx]) == 0 {
				continue
			}
			useHot := len(out) < hotWant
			idx := weightedDrawIndex(working[dimIdx], useHot, rng)
			out = append(out, working[dimIdx][idx])
			working[dimIdx] = removeSwapUnordered(working[dimIdx], idx)
			cursor = (dimIdx + 1) % len(working)
			picked = true
			break
		}
		if !picked {
			break
		}
	}
	return out
}

func weightedDrawIndex(items []weightedCandidate, useHot bool, rng *rand.Rand) int {
	total := 0.0
	for i := range items {
		w := items[i].coldWeight
		if useHot {
			w = items[i].hotWeight
		}
		if w > 0 {
			total += w
		}
	}
	if total <= 0 {
		return rng.Intn(len(items))
	}
	target := rng.Float64() * total
	acc := 0.0
	for i := range items {
		w := items[i].coldWeight
		if useHot {
			w = items[i].hotWeight
		}
		if w > 0 {
			acc += w
		}
		if target < acc {
			return i
		}
	}
	return len(items) - 1
}

func removeSwapUnordered(items []weightedCandidate, idx int) []weightedCandidate {
	last := len(items) - 1
	items[idx] = items[last]
	return items[:last]
}

// interleaveTagsAndNonTags 将抽出的标签/子集均匀穿插在其余维度推荐词之间。
func interleaveTagsAndNonTags(nonTags, tags []weightedCandidate) []gen.SearchSuggestion {
	total := len(nonTags) + len(tags)
	out := make([]gen.SearchSuggestion, 0, total)
	if len(tags) == 0 {
		for i := range nonTags {
			out = append(out, toSearchSuggestion(&nonTags[i]))
		}
		return out
	}
	if len(nonTags) == 0 {
		for i := range tags {
			out = append(out, toSearchSuggestion(&tags[i]))
		}
		return out
	}

	step := float64(total) / float64(len(tags)+1)
	nextTagSlot := int(math.Round(step))
	if nextTagSlot < 1 {
		nextTagSlot = 1
	}
	ti, ni := 0, 0
	for len(out) < total {
		if ti < len(tags) && (ni >= len(nonTags) || len(out) >= nextTagSlot) {
			out = append(out, toSearchSuggestion(&tags[ti]))
			ti++
			nextTagSlot = int(math.Round(step * float64(ti+1)))
		} else {
			out = append(out, toSearchSuggestion(&nonTags[ni]))
			ni++
		}
	}
	return out
}

func toSearchSuggestion(c *weightedCandidate) gen.SearchSuggestion {
	return gen.SearchSuggestion{
		Type:       c.suggestionType,
		Name:       c.name,
		ParentName: optionalParentName(c.parentName),
	}
}

func suggestionKey(t gen.SearchSuggestionType, name string) string {
	return string(t) + ":" + name
}

func optionalParentName(raw string) *string {
	if raw == "" {
		return nil
	}
	s := raw
	return &s
}
