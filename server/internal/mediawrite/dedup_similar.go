package mediawrite

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"sort"

	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/subtitle"
)

const (
	defaultSimilarGroupLimit = 30
	maxSimilarGroupLimit     = 100
)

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

// ListSimilarDuplicateGroups 在启用库内按已算感知哈希（dHash64/pHash64）执行有界相似聚类并分页回填详情，
// 仅作只读审阅展示，严禁任何自动删除或放宽合并校验（Phase 6 D-13 / D-19）。
func (s *Service) ListSimilarDuplicateGroups(ctx context.Context, filter SimilarDuplicateFilter) (SimilarDuplicateGroupList, error) {
	if err := validateSimilarFilter(&filter); err != nil {
		return SimilarDuplicateGroupList{}, err
	}

	rawRows, err := store.ListSimilarHashCandidates(ctx, s.conn, store.SimilarHashCandidateFilter{
		AlgoVersion: perceptualhash.AlgoVersion,
		MediaType:   filter.MediaType,
		Limit:       perceptualhash.DefaultMaxCandidates + 1,
	})
	if err != nil {
		return SimilarDuplicateGroupList{}, fail(InternalFailure, "查询视觉相似候选", err)
	}

	candidates, metaByID := s.filterFreshSimilarCandidates(rawRows)
	clustered := perceptualhash.ClusterSimilar(candidates, perceptualhash.ClusterOptions{
		MaxDhashDistance: filter.MaxDhashDistance,
		MaxPhashDistance: filter.MaxPhashDistance,
		ExcludeExact:     !filter.IncludeExact,
		MaxCandidates:    perceptualhash.DefaultMaxCandidates,
		MaxGroupSize:     perceptualhash.DefaultMaxGroupSize,
	})

	matchedGroups := filterSimilarGroupsByScope(clustered.Groups, metaByID, filter.LibraryID, filter.Kind)
	totalGroups := len(matchedGroups)
	out := SimilarDuplicateGroupList{
		TotalGroups:   totalGroups,
		Truncated:     clustered.Truncated,
		ScannedAssets: clustered.ScannedAssets,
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

	out.Groups = make([]SimilarDuplicateGroup, 0, len(pageGroups))
	for _, grp := range pageGroups {
		if assembled, ok := assembleSimilarGroup(grp, metaByID, hydrated); ok {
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
) (SimilarDuplicateGroup, bool) {
	liveRows := make([]store.DuplicateItemRow, 0, len(grp.Members))
	fullCands := make([]perceptualhash.Candidate, 0, len(grp.Members))
	for _, m := range grp.Members {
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
	if len(liveRows) < 2 {
		return SimilarDuplicateGroup{}, false
	}

	// 回填完整收藏/点赞/标签/浏览权重后最终确定推荐保留锚点（分辨率→大小→互动→assetId）。
	keepID := perceptualhash.PickRecommendedKeep(fullCands)
	keepMeta := metaByID[keepID]

	kindSet := make(map[string]struct{}, 2)
	items := make([]SimilarDuplicateGroupItem, 0, len(liveRows))
	ids := make([]string, 0, len(liveRows))
	for i := range liveRows {
		row := &liveRows[i]
		kindSet[row.LibraryKind] = struct{}{}
		items = append(items, buildSimilarGroupItem(row, metaByID[row.AssetID], keepID, keepMeta))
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

func buildSimilarGroupItem(row *store.DuplicateItemRow, meta similarCandidateMeta, keepID string, keepMeta similarCandidateMeta) SimilarDuplicateGroupItem {
	dDist, pDist := 0, 0
	if row.AssetID != keepID {
		dDist = perceptualhash.HammingDistance(keepMeta.dhash64, meta.dhash64)
		pDist = perceptualhash.HammingDistance(keepMeta.phash64, meta.phash64)
	}
	subLangs := []string{}
	if row.MediaType == scanner.MediaTypeVideo {
		absPath := filepath.Join(row.RootPath, filepath.FromSlash(row.RelPath))
		if tracks, serr := subtitle.Tracks(row.RootPath, absPath); serr == nil && len(tracks) > 0 {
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
