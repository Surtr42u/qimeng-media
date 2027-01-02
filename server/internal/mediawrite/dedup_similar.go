package mediawrite

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/subtitle"
)

const (
	defaultSimilarGroupLimit = 30
	maxSimilarGroupLimit     = 100
	similarClusterCacheTTL   = 60 * time.Second
	similarClusterCacheMax   = 8
)

// similarMaxCandidates 限制视觉相似单次 SQL 采样与聚类扫描的候选上限；
// 生产固定等于 perceptualhash.DefaultMaxCandidates，包内测试可临时覆写以验证截断契约。
var similarMaxCandidates = perceptualhash.DefaultMaxCandidates

// SimilarDuplicateFilter 控制视觉相似候选聚类与分页的查询条件。
type SimilarDuplicateFilter struct {
	LibraryID        string
	Kind             string
	MediaType        string
	Limit            int
	Offset           int
	MaxDhashDistance int
	MaxPhashDistance int
	IncludeExact     bool
}

// SimilarDuplicateGroupItem 是视觉相似候选组内的单条资产详情摘要（不含 HTTP 签名 URL，由 httpapi 补齐）。
type SimilarDuplicateGroupItem struct {
	AssetID           string
	LibraryID         string
	LibraryName       string
	LibraryKind       string
	RelPath           string
	FileName          string
	MediaType         string
	Width             *int
	Height            *int
	SizeBytes         int64
	Mtime             string
	ContentVersion    int64
	ContentSHA256     *string
	DHashDistance     int
	PHashDistance     int
	TagCount          int
	AuthorNames       []string
	LikeCount         int
	Favorited         bool
	ViewCount         int
	PlayCount         int
	BrowseSeconds     int64
	SubtitleCount     int
	SubtitleLanguages []string
}

// SimilarDuplicateGroup 表示一个只读视觉相似候选分组（锚点星型聚类，无链式漂移）。
type SimilarDuplicateGroup struct {
	GroupID                string
	MinDhashDistance       int
	MaxDhashDistance       int
	MinPhashDistance       int
	MaxPhashDistance       int
	LibraryKinds           []string
	CrossKind              bool
	RecommendedKeepAssetID string
	Items                  []SimilarDuplicateGroupItem
}

// SimilarDuplicateGroupList 是视觉相似候选分组分页响应（业务层）。
type SimilarDuplicateGroupList struct {
	TotalGroups   int
	Truncated     bool
	ScannedAssets int
	Groups        []SimilarDuplicateGroup
}

type similarCandidateMeta struct {
	libraryID   string
	libraryKind string
	dhash64     uint64
	phash64     uint64
}

type similarClusterCacheKey struct {
	conn              *sql.DB
	revision          int64
	phashCount        int64
	phashMaxComputed  string
	phashPathChecksum int64
	ignoreCount       int64
	ignoreMaxCreated  string
	ignoreChecksum    int64
	mediaType         string
	maxDhashDistance  int
	maxPhashDistance  int
	includeExact      bool
	maxCandidates     int
	hasThumbs         bool
}

type similarClusterSnapshot struct {
	clustered    perceptualhash.ClusterResult
	metaByID     map[string]similarCandidateMeta
	sqlTruncated bool
	ignoredPairs map[store.DuplicateIgnorePair]struct{}
	at           time.Time
	used         uint64
}

type similarClusterCache struct {
	mu      sync.Mutex
	entries map[similarClusterCacheKey]*similarClusterSnapshot
	seq     uint64
	sf      singleflight.Group
}

var sharedSimilarClusterCache = &similarClusterCache{
	entries: make(map[similarClusterCacheKey]*similarClusterSnapshot),
}

func (c *similarClusterCache) get(key similarClusterCacheKey, now time.Time) (*similarClusterSnapshot, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if now.Sub(snap.at) >= similarClusterCacheTTL {
		delete(c.entries, key)
		return nil, false
	}
	c.seq++
	snap.used = c.seq
	return snap, true
}

func (c *similarClusterCache) put(key similarClusterCacheKey, snap *similarClusterSnapshot, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if now.Sub(e.at) >= similarClusterCacheTTL {
			delete(c.entries, k)
		}
	}
	if _, exists := c.entries[key]; !exists && len(c.entries) >= similarClusterCacheMax {
		var oldestKey similarClusterCacheKey
		var oldestSeq uint64
		first := true
		for k, e := range c.entries {
			if first || e.used < oldestSeq {
				oldestKey, oldestSeq, first = k, e.used, false
			}
		}
		delete(c.entries, oldestKey)
	}
	c.seq++
	snap.at = now
	snap.used = c.seq
	c.entries[key] = snap
}

func (s *Service) similarClusterKey(ctx context.Context, filter SimilarDuplicateFilter, maxCandidates int) (similarClusterCacheKey, error) {
	key := similarClusterCacheKey{
		conn:             s.conn,
		mediaType:        filter.MediaType,
		maxDhashDistance: filter.MaxDhashDistance,
		maxPhashDistance: filter.MaxPhashDistance,
		includeExact:     filter.IncludeExact,
		maxCandidates:    maxCandidates,
		hasThumbs:        s.thumbs != nil,
	}
	if s.revision != nil {
		if rev, err := s.revision.Get(ctx); err == nil {
			key.revision = rev
		}
	}
	// 用两条轻量级整数聚合指纹捕获感知哈希补算、缩略图路径漂移与忽略表变更，
	// 确保翻页/切换库筛选命中缓存，同时任何底层变更立刻自然换键。
	if err := s.conn.QueryRowContext(ctx, `
SELECT CAST(COUNT(*) AS INTEGER),
       COALESCE(MAX(computed_at), ''),
       CAST(COALESCE(SUM(length(thumb_rel_path) * 131 + unicode(thumb_rel_path) * 17 + unicode(substr(thumb_rel_path, -1, 1))), 0) AS INTEGER)
FROM asset_perceptual_hashes
WHERE algo_version = ?`, perceptualhash.AlgoVersion).Scan(
		&key.phashCount, &key.phashMaxComputed, &key.phashPathChecksum,
	); err != nil {
		return similarClusterCacheKey{}, err
	}
	if err := s.conn.QueryRowContext(ctx, `
SELECT CAST(COUNT(*) AS INTEGER),
       COALESCE(MAX(created_at), ''),
       CAST(COALESCE(SUM(length(asset_id_a) * 31 + length(asset_id_b) * 17 + unicode(asset_id_a) + content_version_a + content_version_b), 0) AS INTEGER)
FROM duplicate_ignores
WHERE scope = ?`, store.DuplicateIgnoreScopeSimilar).Scan(
		&key.ignoreCount, &key.ignoreMaxCreated, &key.ignoreChecksum,
	); err != nil {
		return similarClusterCacheKey{}, err
	}
	return key, nil
}

func (s *Service) loadSimilarClusterSnapshot(ctx context.Context, filter SimilarDuplicateFilter, maxCandidates int) (*similarClusterSnapshot, error) {
	now := s.now()
	cacheKey, keyErr := s.similarClusterKey(ctx, filter, maxCandidates)
	if keyErr == nil {
		if snap, ok := sharedSimilarClusterCache.get(cacheKey, now); ok {
			return snap, nil
		}
		sfKey := fmt.Sprintf("%p|%d|%d|%s|%d|%d|%s|%d|%s|%d|%d|%t|%d|%t",
			cacheKey.conn, cacheKey.revision,
			cacheKey.phashCount, cacheKey.phashMaxComputed, cacheKey.phashPathChecksum,
			cacheKey.ignoreCount, cacheKey.ignoreMaxCreated, cacheKey.ignoreChecksum,
			cacheKey.mediaType, cacheKey.maxDhashDistance, cacheKey.maxPhashDistance,
			cacheKey.includeExact, cacheKey.maxCandidates, cacheKey.hasThumbs)
		v, err, _ := sharedSimilarClusterCache.sf.Do(sfKey, func() (any, error) {
			if snap, ok := sharedSimilarClusterCache.get(cacheKey, s.now()); ok {
				return snap, nil
			}
			snap, err := s.computeSimilarClusterSnapshot(ctx, filter, maxCandidates)
			if err != nil {
				return nil, err
			}
			sharedSimilarClusterCache.put(cacheKey, snap, s.now())
			return snap, nil
		})
		if err != nil {
			return nil, err
		}
		return v.(*similarClusterSnapshot), nil
	}
	return s.computeSimilarClusterSnapshot(ctx, filter, maxCandidates)
}

func (s *Service) computeSimilarClusterSnapshot(ctx context.Context, filter SimilarDuplicateFilter, maxCandidates int) (*similarClusterSnapshot, error) {
	rawRows, err := store.ListSimilarHashCandidates(ctx, s.conn, store.SimilarHashCandidateFilter{
		AlgoVersion: perceptualhash.AlgoVersion,
		MediaType:   filter.MediaType,
		Limit:       maxCandidates + 1,
	})
	if err != nil {
		return nil, fail(InternalFailure, "查询视觉相似候选", err)
	}
	// 在剔除陈旧 thumb_rel_path 之前先识别并执行 SQL 上限截断，避免过滤后候选数回落至上限内而漏报 Truncated。
	sqlTruncated := len(rawRows) > maxCandidates
	if sqlTruncated {
		rawRows = rawRows[:maxCandidates]
	}

	ignoredPairs, err := store.ListActiveDuplicateIgnorePairs(ctx, s.conn, store.DuplicateIgnoreScopeSimilar)
	if err != nil {
		return nil, fail(InternalFailure, "加载视觉相似忽略集合", err)
	}
	var isPairIgnored func(assetIDA, assetIDB string) bool
	if len(ignoredPairs) > 0 {
		isPairIgnored = func(a, b string) bool {
			return isPairIgnoredInSet(ignoredPairs, a, b)
		}
	}

	candidates, metaByID := s.filterFreshSimilarCandidates(rawRows)
	clustered := perceptualhash.ClusterSimilar(candidates, perceptualhash.ClusterOptions{
		MaxDhashDistance: filter.MaxDhashDistance,
		MaxPhashDistance: filter.MaxPhashDistance,
		ExcludeExact:     !filter.IncludeExact,
		MaxCandidates:    maxCandidates,
		MaxGroupSize:     perceptualhash.DefaultMaxGroupSize,
		IsPairIgnored:    isPairIgnored,
	})
	return &similarClusterSnapshot{
		clustered:    clustered,
		metaByID:     metaByID,
		sqlTruncated: sqlTruncated,
		ignoredPairs: ignoredPairs,
	}, nil
}

// ListSimilarDuplicateGroups 在启用库内按已算感知哈希（dHash64/pHash64）执行有界相似聚类并分页回填详情，
// 仅作只读审阅展示，严禁任何自动删除或放宽合并校验（Phase 6 D-13 / D-19）。
func (s *Service) ListSimilarDuplicateGroups(ctx context.Context, filter SimilarDuplicateFilter) (SimilarDuplicateGroupList, error) {
	if err := validateSimilarFilter(&filter); err != nil {
		return SimilarDuplicateGroupList{}, err
	}

	maxCandidates := similarMaxCandidates
	if maxCandidates <= 0 {
		maxCandidates = perceptualhash.DefaultMaxCandidates
	}
	snap, err := s.loadSimilarClusterSnapshot(ctx, filter, maxCandidates)
	if err != nil {
		return SimilarDuplicateGroupList{}, err
	}
	var isPairIgnored func(assetIDA, assetIDB string) bool
	if len(snap.ignoredPairs) > 0 {
		isPairIgnored = func(a, b string) bool {
			return isPairIgnoredInSet(snap.ignoredPairs, a, b)
		}
	}

	matchedGroups := filterSimilarGroupsByScope(snap.clustered.Groups, snap.metaByID, filter.LibraryID, filter.Kind)
	totalGroups := len(matchedGroups)
	out := SimilarDuplicateGroupList{
		TotalGroups:   totalGroups,
		Truncated:     snap.sqlTruncated || snap.clustered.Truncated,
		ScannedAssets: snap.clustered.ScannedAssets,
		Groups:        []SimilarDuplicateGroup{},
	}
	if filter.Offset >= totalGroups {
		return out, nil
	}
	end := min(filter.Offset+filter.Limit, totalGroups)
	pageGroups := matchedGroups[filter.Offset:end]

	pageIDs := collectSimilarPageAssetIDs(pageGroups)
	hydrated, err := store.ListDuplicateItemsByIDs(ctx, s.conn, pageIDs)
	if err != nil {
		return SimilarDuplicateGroupList{}, fail(InternalFailure, "批量回填视觉相似成员详情", err)
	}

	subCache := subtitle.NewDirCache()
	out.Groups = make([]SimilarDuplicateGroup, 0, len(pageGroups))
	for _, grp := range pageGroups {
		if assembled, ok := assembleSimilarGroupWithSubCache(grp, snap.metaByID, hydrated, filter.MaxDhashDistance, filter.MaxPhashDistance, isPairIgnored, subCache); ok {
			out.Groups = append(out.Groups, assembled)
		}
	}
	return out, nil
}

func validateSimilarFilter(filter *SimilarDuplicateFilter) error {
	if filter.Kind != "" && filter.Kind != scanner.LibraryKindNormal && filter.Kind != scanner.LibraryKindCos {
		return fail(InvalidMergeInput, "kind 仅支持 normal 或 cos", nil)
	}
	if filter.MediaType != "" &&
		filter.MediaType != scanner.MediaTypeImage &&
		filter.MediaType != scanner.MediaTypeAnimatedImage &&
		filter.MediaType != scanner.MediaTypeVideo {
		return fail(InvalidMergeInput, "mediaType 仅支持 image、animated_image 或 video", nil)
	}
	if filter.MaxDhashDistance < 0 || filter.MaxDhashDistance > perceptualhash.MaxAllowedDistance {
		return fail(InvalidMergeInput, "maxDhashDistance 须在 0–20 之间", nil)
	}
	if filter.MaxPhashDistance < 0 || filter.MaxPhashDistance > perceptualhash.MaxAllowedDistance {
		return fail(InvalidMergeInput, "maxPhashDistance 须在 0–20 之间", nil)
	}
	if filter.Limit <= 0 {
		filter.Limit = defaultSimilarGroupLimit
	}
	if filter.Limit > maxSimilarGroupLimit {
		filter.Limit = maxSimilarGroupLimit
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return nil
}

func (s *Service) filterFreshSimilarCandidates(rows []store.SimilarHashCandidateRow) ([]perceptualhash.Candidate, map[string]similarCandidateMeta) {
	candidates := make([]perceptualhash.Candidate, 0, len(rows))
	metaByID := make(map[string]similarCandidateMeta, len(rows))
	for _, r := range rows {
		if s.thumbs != nil {
			wantRel := s.thumbs.StoredRelPath(r.AssetID, r.SizeBytes, r.Mtime)
			if r.ThumbRelPath != wantRel {
				continue
			}
		}
		dhash := perceptualhash.Int64ToUint64(r.DHash64)
		phash := perceptualhash.Int64ToUint64(r.PHash64)
		var width, height int64
		if r.Width.Valid && r.Width.Int64 > 0 {
			width = r.Width.Int64
		}
		if r.Height.Valid && r.Height.Int64 > 0 {
			height = r.Height.Int64
		}
		candidates = append(candidates, perceptualhash.Candidate{
			AssetID:       r.AssetID,
			DHash64:       dhash,
			PHash64:       phash,
			ContentSHA256: r.ContentSHA256,
			Width:         width,
			Height:        height,
			SizeBytes:     r.SizeBytes,
		})
		metaByID[r.AssetID] = similarCandidateMeta{
			libraryID:   r.LibraryID,
			libraryKind: r.LibraryKind,
			dhash64:     dhash,
			phash64:     phash,
		}
	}
	return candidates, metaByID
}

func filterSimilarGroupsByScope(groups []perceptualhash.SimilarGroup, metaByID map[string]similarCandidateMeta, libraryID, kind string) []perceptualhash.SimilarGroup {
	if libraryID == "" && kind == "" {
		return groups
	}
	out := make([]perceptualhash.SimilarGroup, 0, len(groups))
	for _, g := range groups {
		hasLib := libraryID == ""
		hasKind := kind == ""
		for _, m := range g.Members {
			meta := metaByID[m.AssetID]
			if !hasLib && meta.libraryID == libraryID {
				hasLib = true
			}
			if !hasKind && meta.libraryKind == kind {
				hasKind = true
			}
			if hasLib && hasKind {
				break
			}
		}
		if hasLib && hasKind {
			out = append(out, g)
		}
	}
	return out
}

func collectSimilarPageAssetIDs(groups []perceptualhash.SimilarGroup) []string {
	seen := make(map[string]struct{})
	ids := make([]string, 0)
	for _, g := range groups {
		for _, m := range g.Members {
			if _, ok := seen[m.AssetID]; ok {
				continue
			}
			seen[m.AssetID] = struct{}{}
			ids = append(ids, m.AssetID)
		}
	}
	return ids
}

func assembleSimilarGroup(
	grp perceptualhash.SimilarGroup,
	metaByID map[string]similarCandidateMeta,
	hydrated map[string]store.DuplicateItemRow,
	maxDhashDist, maxPhashDist int,
	isPairIgnored func(assetIDA, assetIDB string) bool,
) (SimilarDuplicateGroup, bool) {
	return assembleSimilarGroupWithSubCache(grp, metaByID, hydrated, maxDhashDist, maxPhashDist, isPairIgnored, nil)
}

func assembleSimilarGroupWithSubCache(
	grp perceptualhash.SimilarGroup,
	metaByID map[string]similarCandidateMeta,
	hydrated map[string]store.DuplicateItemRow,
	maxDhashDist, maxPhashDist int,
	isPairIgnored func(assetIDA, assetIDB string) bool,
	subCache *subtitle.DirCache,
) (SimilarDuplicateGroup, bool) {
	liveRows, fullCands := collectLiveSimilarMembers(grp.Members, metaByID, hydrated)
	if len(liveRows) < 2 {
		return SimilarDuplicateGroup{}, false
	}

	// 回填完整收藏/点赞/标签/浏览权重后最终确定推荐保留锚点（分辨率→大小→互动→assetId），
	// 并守住所有成员相对最终锚点的星型汉明距离阈值上限与成对忽略约束。
	keepID, liveRows, ok := resolveSimilarGroupKeep(
		grp.RecommendedKeepAssetID, fullCands, liveRows, metaByID, hydrated, maxDhashDist, maxPhashDist, isPairIgnored,
	)
	if !ok {
		return SimilarDuplicateGroup{}, false
	}
	keepMeta := metaByID[keepID]

	kindSet := make(map[string]struct{}, 2)
	items := make([]SimilarDuplicateGroupItem, 0, len(liveRows))
	ids := make([]string, 0, len(liveRows))
	for i := range liveRows {
		row := &liveRows[i]
		kindSet[row.LibraryKind] = struct{}{}
		items = append(items, buildSimilarGroupItem(row, metaByID[row.AssetID], keepID, keepMeta, subCache))
		ids = append(ids, row.AssetID)
	}

	// 锚点置首，其余成员按相对锚点距离升序、assetId 字典序稳定排列。
	slices.SortFunc(items, func(a, b SimilarDuplicateGroupItem) int {
		if (a.AssetID == keepID) != (b.AssetID == keepID) {
			if a.AssetID == keepID {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.DHashDistance+a.PHashDistance, b.DHashDistance+b.PHashDistance); c != 0 {
			return c
		}
		if c := cmp.Compare(a.DHashDistance, b.DHashDistance); c != 0 {
			return c
		}
		if c := cmp.Compare(a.PHashDistance, b.PHashDistance); c != 0 {
			return c
		}
		return cmp.Compare(a.AssetID, b.AssetID)
	})

	minD, maxD, minP, maxP := groupDistanceBounds(items[1:])
	kinds := make([]string, 0, len(kindSet))
	for k := range kindSet {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)

	return SimilarDuplicateGroup{
		GroupID:                perceptualhash.ComputeGroupID(ids),
		MinDhashDistance:       minD,
		MaxDhashDistance:       maxD,
		MinPhashDistance:       minP,
		MaxPhashDistance:       maxP,
		LibraryKinds:           kinds,
		CrossKind:              len(kinds) > 1,
		RecommendedKeepAssetID: keepID,
		Items:                  items,
	}, true
}

func collectLiveSimilarMembers(
	members []perceptualhash.GroupMember,
	metaByID map[string]similarCandidateMeta,
	hydrated map[string]store.DuplicateItemRow,
) ([]store.DuplicateItemRow, []perceptualhash.Candidate) {
	liveRows := make([]store.DuplicateItemRow, 0, len(members))
	fullCands := make([]perceptualhash.Candidate, 0, len(members))
	for _, m := range members {
		row, ok := hydrated[m.AssetID]
		if !ok {
			continue
		}
		meta := metaByID[m.AssetID]
		liveRows = append(liveRows, row)
		var width, height int64
		if row.Width.Valid && row.Width.Int64 > 0 {
			width = row.Width.Int64
		}
		if row.Height.Valid && row.Height.Int64 > 0 {
			height = row.Height.Int64
		}
		fullCands = append(fullCands, perceptualhash.Candidate{
			AssetID:       row.AssetID,
			DHash64:       meta.dhash64,
			PHash64:       meta.phash64,
			ContentSHA256: row.ContentSHA256,
			Width:         width,
			Height:        height,
			SizeBytes:     row.SizeBytes,
			Favorited:     row.Favorited,
			LikeCount:     row.LikeCount,
			TagCount:      row.TagCount,
			ViewCount:     row.ViewCount,
			PlayCount:     row.PlayCount,
			BrowseSeconds: row.BrowseSeconds,
		})
	}
	return liveRows, fullCands
}

func resolveSimilarGroupKeep(
	origAnchorID string,
	fullCands []perceptualhash.Candidate,
	liveRows []store.DuplicateItemRow,
	metaByID map[string]similarCandidateMeta,
	hydrated map[string]store.DuplicateItemRow,
	maxD, maxP int,
	isPairIgnored func(assetIDA, assetIDB string) bool,
) (string, []store.DuplicateItemRow, bool) {
	keepID := perceptualhash.PickRecommendedKeep(fullCands)
	if keepID == origAnchorID || allWithinStarBounds(liveRows, metaByID, keepID, maxD, maxP, isPairIgnored) {
		return keepID, liveRows, true
	}
	if _, origAlive := hydrated[origAnchorID]; origAlive {
		return origAnchorID, liveRows, true
	}
	keepMeta := metaByID[keepID]
	filtered := make([]store.DuplicateItemRow, 0, len(liveRows))
	for i := range liveRows {
		id := liveRows[i].AssetID
		if id == keepID {
			filtered = append(filtered, liveRows[i])
			continue
		}
		if isPairIgnored != nil && isPairIgnored(keepID, id) {
			continue
		}
		meta := metaByID[id]
		if perceptualhash.HammingDistance(keepMeta.dhash64, meta.dhash64) <= maxD &&
			perceptualhash.HammingDistance(keepMeta.phash64, meta.phash64) <= maxP {
			filtered = append(filtered, liveRows[i])
		}
	}
	if len(filtered) < 2 {
		return "", nil, false
	}
	return keepID, filtered, true
}

func allWithinStarBounds(
	rows []store.DuplicateItemRow,
	metaByID map[string]similarCandidateMeta,
	anchorID string,
	maxD, maxP int,
	isPairIgnored func(assetIDA, assetIDB string) bool,
) bool {
	anchorMeta := metaByID[anchorID]
	for i := range rows {
		id := rows[i].AssetID
		if id == anchorID {
			continue
		}
		if isPairIgnored != nil && isPairIgnored(anchorID, id) {
			return false
		}
		meta := metaByID[id]
		if perceptualhash.HammingDistance(anchorMeta.dhash64, meta.dhash64) > maxD ||
			perceptualhash.HammingDistance(anchorMeta.phash64, meta.phash64) > maxP {
			return false
		}
	}
	return true
}

func buildSimilarGroupItem(row *store.DuplicateItemRow, meta similarCandidateMeta, keepID string, keepMeta similarCandidateMeta, subCache *subtitle.DirCache) SimilarDuplicateGroupItem {
	dDist, pDist := 0, 0
	if row.AssetID != keepID {
		dDist = perceptualhash.HammingDistance(keepMeta.dhash64, meta.dhash64)
		pDist = perceptualhash.HammingDistance(keepMeta.phash64, meta.phash64)
	}
	subLangs := []string{}
	if row.MediaType == scanner.MediaTypeVideo {
		absPath := filepath.Join(row.RootPath, filepath.FromSlash(row.RelPath))
		if tracks, serr := subCache.Tracks(row.RootPath, absPath); serr == nil && len(tracks) > 0 {
			subLangs = make([]string, 0, len(tracks))
			for _, tr := range tracks {
				subLangs = append(subLangs, tr.Lang)
			}
		}
	}
	authors := row.AuthorNames
	if authors == nil {
		authors = []string{}
	}
	var widthPtr, heightPtr *int
	if row.Width.Valid && row.Width.Int64 > 0 {
		w := int(row.Width.Int64)
		widthPtr = &w
	}
	if row.Height.Valid && row.Height.Int64 > 0 {
		h := int(row.Height.Int64)
		heightPtr = &h
	}
	var shaPtr *string
	if row.ContentSHA256 != "" {
		sha := row.ContentSHA256
		shaPtr = &sha
	}
	return SimilarDuplicateGroupItem{
		AssetID:           row.AssetID,
		LibraryID:         row.LibraryID,
		LibraryName:       row.LibraryName,
		LibraryKind:       row.LibraryKind,
		RelPath:           row.RelPath,
		FileName:          row.FileName,
		MediaType:         row.MediaType,
		Width:             widthPtr,
		Height:            heightPtr,
		SizeBytes:         row.SizeBytes,
		Mtime:             row.Mtime,
		ContentVersion:    row.ContentVersion,
		ContentSHA256:     shaPtr,
		DHashDistance:     dDist,
		PHashDistance:     pDist,
		TagCount:          row.TagCount,
		AuthorNames:       authors,
		LikeCount:         row.LikeCount,
		Favorited:         row.Favorited,
		ViewCount:         row.ViewCount,
		PlayCount:         row.PlayCount,
		BrowseSeconds:     row.BrowseSeconds,
		SubtitleCount:     len(subLangs),
		SubtitleLanguages: subLangs,
	}
}

func groupDistanceBounds(nonAnchor []SimilarDuplicateGroupItem) (minD, maxD, minP, maxP int) {
	minD, maxD = nonAnchor[0].DHashDistance, nonAnchor[0].DHashDistance
	minP, maxP = nonAnchor[0].PHashDistance, nonAnchor[0].PHashDistance
	for _, it := range nonAnchor[1:] {
		if it.DHashDistance < minD {
			minD = it.DHashDistance
		}
		if it.DHashDistance > maxD {
			maxD = it.DHashDistance
		}
		if it.PHashDistance < minP {
			minP = it.PHashDistance
		}
		if it.PHashDistance > maxP {
			maxP = it.PHashDistance
		}
	}
	return minD, maxD, minP, maxP
}
