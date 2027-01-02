// suggestions.go：搜索框补全与空态推荐端点（GET /api/v1/search/suggestions，T-05 / ADR-0060）。
//
// 两种形态：
//   - 输入补全（q 非空，recommend 忽略）：6 维候选（source/character/cosAuthor/cosWork/author/tag，
//     标签跨 video/image 同名合并去重且含隐标签）经三阶相关度排序（精确 > 前缀 > 子串 →
//     log1p(assetCount) 热度 → 名称短优先 + 字典序）；若精确/前缀命中带子集的父标签则
//     按资产数补入 2–4 个高频子集（附 parentName）；仍未满 limit 再走内置别名表补齐。
//   - 空态推荐（q 为空且 recommend=true）：从 6 维加权候选池按「70% 多信号个人偏好
//     （近 30 天互动 + 收藏/点赞 + 历史热度与资产厚度）+ 30% 质量冷启动探索」抽样，
//     跨维大小写不敏感去重、标签同父家族至多 2 条、随机起始维度轮询，并动态控比可见标签/子集。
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
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/sourcematcher"
	"qimeng-media/server/internal/store"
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
	recentSuggestionWindowDay = 30
	emptyHotSampleRatio       = 0.70
	emptyTagQuotaRatio        = 0.27
	emptyTagQuotaMinDefault   = 2
	emptyTagQuotaMaxDefault   = 3
	emptyTagQuotaMinLarge     = 4
	emptyTagQuotaMaxLarge     = 5
	maxTagsPerParentFamily    = 2
	genericRootAssetRatio     = 0.50
	genericRootHotPenalty     = 0.25
	genericRootColdPenalty    = 0.30
	childTagHotBoost          = 1.45
	parentWithChildTagBoost   = 1.20
	allTimeOpenWeightFactor   = 1.20
	recentEngageWeightFactor  = 3.20
	favoriteAffinityFactor    = 3.00
	likeAffinityFactor        = 2.20
	assetRichnessWeightFactor = 1.00
	coldRecentPenaltyFactor   = 1.50
	coldExplicitPenaltyFactor = 0.80
	coldZeroAssetQuality      = 0.55
	coldSingleAssetQuality    = 0.85
	coldRichAssetFactor       = 0.45
	coldQualityAssetCap       = 25.0
	minMaxAssetsForGenericPen = 4

	suggestionPoolConcurrency   = 6
	weightedSuggestionsCacheTTL = 45 * time.Second
)

type weightedSuggestionsSnapshot struct {
	nonTagPools [][]weightedCandidate
	tagPool     []weightedCandidate
	day         string
	rev         int64
	at          time.Time
}

type weightedSuggestionsCache struct {
	mu   sync.Mutex
	snap *weightedSuggestionsSnapshot
	gen  uint64
	now  func() time.Time
	sf   singleflight.Group
}

func newWeightedSuggestionsCache(now func() time.Time) *weightedSuggestionsCache {
	if now == nil {
		now = time.Now
	}
	return &weightedSuggestionsCache{now: now}
}

func (c *weightedSuggestionsCache) get(day string, rev int64) ([][]weightedCandidate, []weightedCandidate, bool) {
	if c == nil {
		return nil, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snap == nil || c.snap.day != day || c.snap.rev != rev {
		return nil, nil, false
	}
	if c.now().Sub(c.snap.at) >= weightedSuggestionsCacheTTL {
		c.snap = nil
		return nil, nil, false
	}
	return c.snap.nonTagPools, c.snap.tagPool, true
}

func (c *weightedSuggestionsCache) generation() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *weightedSuggestionsCache) put(day string, rev int64, gen uint64, nonTagPools [][]weightedCandidate, tagPool []weightedCandidate) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	c.snap = &weightedSuggestionsSnapshot{
		nonTagPools: nonTagPools,
		tagPool:     tagPool,
		day:         day,
		rev:         rev,
		at:          c.now(),
	}
}

func (c *weightedSuggestionsCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.snap = nil
	c.gen++
}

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
	s.touchForeground()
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

	rows, err := s.readQueries().ListSearchSuggestionCandidates(r.Context(), q)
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
	children, err := s.readQueries().ListChildTagSuggestions(ctx, string(payload))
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
	if len(items) < limit && len(related.CanonicalCharacters) > 0 {
		candidates := make([]string, 0, len(related.CanonicalCharacters))
		for _, char := range related.CanonicalCharacters {
			if !seenItems[suggestionKey(gen.SearchSuggestionTypeCharacter, char)] {
				candidates = append(candidates, char)
			}
		}
		if len(candidates) > 0 {
			existing := s.queryExistingCharacterNames(ctx, candidates)
			for _, char := range candidates {
				if len(items) >= limit {
					break
				}
				if _, ok := existing[char]; !ok {
					continue
				}
				key := suggestionKey(gen.SearchSuggestionTypeCharacter, char)
				if seenItems[key] {
					continue
				}
				seenItems[key] = true
				items = append(items, gen.SearchSuggestion{
					Type: gen.SearchSuggestionTypeCharacter,
					Name: char,
				})
			}
		}
	}

	if len(items) < limit && len(related.CanonicalSources) > 0 {
		candidates := make([]string, 0, len(related.CanonicalSources))
		for _, src := range related.CanonicalSources {
			if !seenItems[suggestionKey(gen.SearchSuggestionTypeSource, src)] {
				candidates = append(candidates, src)
			}
		}
		if len(candidates) > 0 {
			existing := s.queryExistingSourceNames(ctx, candidates)
			for _, src := range candidates {
				if len(items) >= limit {
					break
				}
				if _, ok := existing[src]; !ok {
					continue
				}
				key := suggestionKey(gen.SearchSuggestionTypeSource, src)
				if seenItems[key] {
					continue
				}
				seenItems[key] = true
				items = append(items, gen.SearchSuggestion{
					Type: gen.SearchSuggestionTypeSource,
					Name: src,
				})
			}
		}
	}
	return items
}

func (s *Server) queryExistingCharacterNames(ctx context.Context, names []string) map[string]struct{} {
	payload, err := json.Marshal(names)
	if err != nil {
		return nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
SELECT DISTINCT ac.character_name
FROM asset_characters ac
JOIN assets a ON a.asset_id = ac.asset_id
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
WHERE ac.character_name IN (SELECT value FROM json_each(?))`, string(payload))
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]struct{}, len(names))
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr == nil {
			out[name] = struct{}{}
		}
	}
	return out
}

func (s *Server) queryExistingSourceNames(ctx context.Context, names []string) map[string]struct{} {
	payload, err := json.Marshal(names)
	if err != nil {
		return nil
	}
	rows, err := s.readDB().QueryContext(ctx, `
SELECT DISTINCT a.source
FROM assets a
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
WHERE a.source IS NOT NULL
  AND a.source IN (SELECT value FROM json_each(?))`, string(payload))
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]struct{}, len(names))
	for rows.Next() {
		var name string
		if scanErr := rows.Scan(&name); scanErr == nil {
			out[name] = struct{}{}
		}
	}
	return out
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
	now := s.now()
	day := store.FormatDay(now)
	var rev int64
	if s.rev != nil {
		if r, err := s.rev.Get(ctx); err == nil {
			rev = r
		}
	}
	if s.suggestionsCache != nil {
		if nonTagPools, tagPool, ok := s.suggestionsCache.get(day, rev); ok {
			return nonTagPools, tagPool, nil
		}
		gen := s.suggestionsCache.generation()
		sfKey := fmt.Sprintf("%d|%s|%d", gen, day, rev)
		v, err, _ := s.suggestionsCache.sf.Do(sfKey, func() (any, error) {
			if nonTagPools, tagPool, ok := s.suggestionsCache.get(day, rev); ok {
				return weightedSuggestionsSnapshot{nonTagPools: nonTagPools, tagPool: tagPool}, nil
			}
			nonTagPools, tagPool, err := s.queryWeightedSuggestionPools(ctx, now)
			if err != nil {
				return weightedSuggestionsSnapshot{}, err
			}
			s.suggestionsCache.put(day, rev, gen, nonTagPools, tagPool)
			return weightedSuggestionsSnapshot{nonTagPools: nonTagPools, tagPool: tagPool}, nil
		})
		if err != nil {
			return nil, nil, err
		}
		snap := v.(weightedSuggestionsSnapshot)
		return snap.nonTagPools, snap.tagPool, nil
	}
	return s.queryWeightedSuggestionPools(ctx, now)
}

func (s *Server) queryWeightedSuggestionPools(ctx context.Context, now time.Time) ([][]weightedCandidate, []weightedCandidate, error) {
	recentSince := store.FormatTimestamp(now.AddDate(0, 0, -recentSuggestionWindowDay))
	rq := s.readQueries()

	var (
		sources    []db.ListWeightedSourceSuggestionPoolRow
		characters []db.ListWeightedCharacterSuggestionPoolRow
		cosAuthors []db.ListWeightedCosAuthorSuggestionPoolRow
		cosWorks   []db.ListWeightedCosWorkSuggestionPoolRow
		authors    []db.ListWeightedAuthorSuggestionPoolRow
		tags       []db.ListWeightedTagSuggestionPoolRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(suggestionPoolConcurrency)
	g.Go(func() error {
		v, err := rq.ListWeightedSourceSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		sources = v
		return nil
	})
	g.Go(func() error {
		v, err := rq.ListWeightedCharacterSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		characters = v
		return nil
	})
	g.Go(func() error {
		v, err := rq.ListWeightedCosAuthorSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		cosAuthors = v
		return nil
	})
	g.Go(func() error {
		v, err := rq.ListWeightedCosWorkSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		cosWorks = v
		return nil
	})
	g.Go(func() error {
		v, err := rq.ListWeightedAuthorSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		authors = v
		return nil
	})
	g.Go(func() error {
		v, err := rq.ListWeightedTagSuggestionPool(gctx, recentSince)
		if err != nil {
			return err
		}
		tags = v
		return nil
	})
	if err := g.Wait(); err != nil {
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

func computeCandidateWeights(assetCount, openCount, recentOpenCount, favCount, likeCount int64) (hot, cold float64) {
	assets := float64(max(int64(0), assetCount))
	opens := float64(max(int64(0), openCount))
	recent := float64(max(int64(0), recentOpenCount))
	favs := float64(max(int64(0), favCount))
	likes := float64(max(int64(0), likeCount))

	hot = 1.0 +
		allTimeOpenWeightFactor*math.Log1p(opens) +
		recentEngageWeightFactor*math.Log1p(recent) +
		favoriteAffinityFactor*math.Log1p(favs) +
		likeAffinityFactor*math.Log1p(likes) +
		assetRichnessWeightFactor*math.Log1p(assets)

	familiarity := math.Log1p(opens) +
		coldRecentPenaltyFactor*math.Log1p(recent) +
		coldExplicitPenaltyFactor*math.Log1p(favs+likes)
	novelty := 1.0 / (1.0 + familiarity)

	var quality float64
	switch {
	case assetCount <= 0:
		quality = coldZeroAssetQuality
	case assetCount == 1:
		quality = coldSingleAssetQuality
	default:
		capped := min(assets, coldQualityAssetCap)
		quality = 1.0 + coldRichAssetFactor*math.Log1p(capped)
	}
	cold = novelty * quality
	return hot, cold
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
		hot, cold := computeCandidateWeights(r.AssetCount, r.OpenCount, r.RecentOpenCount, r.FavCount, r.LikeCount)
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
		hot, cold := computeCandidateWeights(r.AssetCount, r.OpenCount, r.RecentOpenCount, r.FavCount, r.LikeCount)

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

// selectWeightedEmptySuggestions 纯函数：执行空态 70% 多信号偏好加权 + 30% 质量冷启动探索抽样，
// 执行跨维大小写不敏感去重、标签同父家族至多 2 条多样性上限与随机维度起始轮询，
// 并按 limit 动态控比可见标签/子集（默认 10 条混入 2–3 条，16 条混入 4–5 条）。
func selectWeightedEmptySuggestions(nonTagPools [][]weightedCandidate, tagPool []weightedCandidate, limit int, rng *rand.Rand) []gen.SearchSuggestion {
	if limit <= 0 {
		return []gen.SearchSuggestion{}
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

	usedNames := make(map[string]bool, limit)
	familyCounts := make(map[string]int, limit)

	tagTarget := computeEmptyTagQuota(limit)
	chosenTags, remainingVisible := sampleTagPoolHotCold(visibleTags, tagTarget, usedNames, familyCounts, rng)

	nonTagWant := limit - len(chosenTags)
	chosenNonTags := sampleMultiPoolsHotCold(nonTagPools, nonTagWant, usedNames, rng)

	// 若非标签池不足以填满 limit，先由剩余可见标签补齐，再由隐标签补齐（仍守跨维去重与家族上限）。
	if rem := limit - len(chosenTags) - len(chosenNonTags); rem > 0 && len(remainingVisible) > 0 {
		extraVis, _ := sampleTagPoolHotCold(remainingVisible, rem, usedNames, familyCounts, rng)
		chosenTags = append(chosenTags, extraVis...)
	}
	if rem := limit - len(chosenTags) - len(chosenNonTags); rem > 0 && len(hiddenTags) > 0 {
		extraHidden, _ := sampleTagPoolHotCold(hiddenTags, rem, usedNames, familyCounts, rng)
		chosenTags = append(chosenTags, extraHidden...)
	}

	return interleaveTagsAndNonTags(chosenNonTags, chosenTags, rng)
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
	case limit >= 14 && limit <= 18:
		q := int(math.Round(float64(limit) * emptyTagQuotaRatio))
		return max(emptyTagQuotaMinLarge, min(emptyTagQuotaMaxLarge, q))
	default:
		return max(1, int(math.Round(float64(limit)*emptyTagQuotaRatio)))
	}
}

func normalizeSuggestionName(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func tagFamilyKey(c weightedCandidate) string {
	if c.parentName != "" {
		return normalizeSuggestionName(c.parentName)
	}
	return normalizeSuggestionName(c.name)
}

func sampleTagPoolHotCold(
	pool []weightedCandidate,
	want int,
	usedNames map[string]bool,
	familyCounts map[string]int,
	rng *rand.Rand,
) ([]weightedCandidate, []weightedCandidate) {
	if want <= 0 || len(pool) == 0 {
		return nil, pool
	}
	remaining := slices.Clone(pool)
	hotWant := int(math.Round(float64(want) * emptyHotSampleRatio))
	out := make([]weightedCandidate, 0, min(want, len(remaining)))

	drawEligible := func(useHot bool) bool {
		eligible := make([]int, 0, len(remaining))
		for i := range remaining {
			c := remaining[i]
			if usedNames[normalizeSuggestionName(c.name)] {
				continue
			}
			if familyCounts[tagFamilyKey(c)] >= maxTagsPerParentFamily {
				continue
			}
			eligible = append(eligible, i)
		}
		if len(eligible) == 0 {
			return false
		}
		idx := weightedDrawFilteredIndex(remaining, eligible, useHot, rng)
		picked := remaining[idx]
		usedNames[normalizeSuggestionName(picked.name)] = true
		familyCounts[tagFamilyKey(picked)]++
		out = append(out, picked)
		remaining = removeSwapUnordered(remaining, idx)
		return true
	}

	for len(out) < hotWant {
		if !drawEligible(true) {
			break
		}
	}
	for len(out) < want {
		if !drawEligible(false) {
			break
		}
	}
	return out, remaining
}

func sampleMultiPoolsHotCold(pools [][]weightedCandidate, want int, usedNames map[string]bool, rng *rand.Rand) []weightedCandidate {
	if want <= 0 || len(pools) == 0 {
		return nil
	}
	working := make([][]weightedCandidate, len(pools))
	for i := range pools {
		working[i] = slices.Clone(pools[i])
	}

	// 随机打乱非标签维度顺序并随机选起始游标，避免每次「换一批」总由同一维度领衔。
	dimOrder := rng.Perm(len(working))
	cursor := rng.Intn(len(dimOrder))

	hotWant := int(math.Round(float64(want) * emptyHotSampleRatio))
	out := make([]weightedCandidate, 0, want)
	for len(out) < want {
		picked := false
		for step := 0; step < len(dimOrder); step++ {
			dimIdx := dimOrder[(cursor+step)%len(dimOrder)]
			pool := working[dimIdx]
			if len(pool) == 0 {
				continue
			}
			eligible := make([]int, 0, len(pool))
			for i := range pool {
				if !usedNames[normalizeSuggestionName(pool[i].name)] {
					eligible = append(eligible, i)
				}
			}
			if len(eligible) == 0 {
				working[dimIdx] = nil
				continue
			}
			useHot := len(out) < hotWant
			idx := weightedDrawFilteredIndex(pool, eligible, useHot, rng)
			cand := pool[idx]
			usedNames[normalizeSuggestionName(cand.name)] = true
			out = append(out, cand)
			working[dimIdx] = removeSwapUnordered(pool, idx)
			cursor = (cursor + step + 1) % len(dimOrder)
			picked = true
			break
		}
		if !picked {
			break
		}
	}
	return out
}

func weightedDrawFilteredIndex(items []weightedCandidate, eligible []int, useHot bool, rng *rand.Rand) int {
	total := 0.0
	for _, idx := range eligible {
		w := items[idx].coldWeight
		if useHot {
			w = items[idx].hotWeight
		}
		if w > 0 {
			total += w
		}
	}
	if total <= 0 {
		return eligible[rng.Intn(len(eligible))]
	}
	target := rng.Float64() * total
	acc := 0.0
	for _, idx := range eligible {
		w := items[idx].coldWeight
		if useHot {
			w = items[idx].hotWeight
		}
		if w > 0 {
			acc += w
		}
		if target < acc {
			return idx
		}
	}
	return eligible[len(eligible)-1]
}

func removeSwapUnordered(items []weightedCandidate, idx int) []weightedCandidate {
	last := len(items) - 1
	items[idx] = items[last]
	return items[:last]
}

// interleaveTagsAndNonTags 将抽出的标签/子集均匀穿插在其余维度推荐词之间，并引入轻微随机相位。
func interleaveTagsAndNonTags(nonTags, tags []weightedCandidate, rng *rand.Rand) []gen.SearchSuggestion {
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

	step := float64(total) / float64(len(tags))
	phase := rng.Float64() * step
	nextTagSlot := int(math.Floor(phase))
	ti, ni := 0, 0
	for len(out) < total {
		if ti < len(tags) && (ni >= len(nonTags) || len(out) >= nextTagSlot) {
			out = append(out, toSearchSuggestion(&tags[ti]))
			ti++
			nextTagSlot = int(math.Floor(phase + step*float64(ti)))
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
