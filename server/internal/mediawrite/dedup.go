package mediawrite

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"sort"

	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/subtitle"
)

// DuplicateGroupFilter 控制同指纹重复体检列表的过滤与分页。
type DuplicateGroupFilter struct {
	LibraryID string
	Kind      string
	Limit     int
	Offset    int
}

// DuplicateGroupItem 是体检列表返回的单个资产条目（含关联、统计与外挂字幕摘要）。
type DuplicateGroupItem struct {
	AssetID           string
	LibraryID         string
	LibraryName       string
	LibraryKind       string
	RelPath           string
	FileName          string
	MediaType         string
	SizeBytes         int64
	Mtime             string
	ContentVersion    int64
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

// DuplicateGroup 表示同一非空 content_sha256 下的重复资产组。
type DuplicateGroup struct {
	ContentSHA256    string
	SizeBytes        int64
	ReclaimableBytes int64
	LibraryKinds     []string
	CrossKind        bool
	Mergeable        bool
	Items            []DuplicateGroupItem
}

// DuplicateGroupList 是同指纹重复体检分页响应。
type DuplicateGroupList struct {
	TotalGroups      int
	ReclaimableBytes int64
	Groups           []DuplicateGroup
}

// ListDuplicateGroups 列出启用库内按非空 content_sha256 分组的重复资产（每组 ≥ 2 条），
// 为视频资产补齐外挂字幕数量与语言列表，并计算 crossKind / mergeable 标记（Phase 4 D-11）；
// 同时按 BL-DUP-3 有效成对忽略记录剪枝已忽略边并重算 totalGroups 与 reclaimableBytes。
func (s *Service) ListDuplicateGroups(ctx context.Context, filter DuplicateGroupFilter) (DuplicateGroupList, error) {
	if filter.Kind != "" && filter.Kind != scanner.LibraryKindNormal && filter.Kind != scanner.LibraryKindCos {
		return DuplicateGroupList{}, fail(InvalidMergeInput, "kind 仅支持 normal 或 cos", nil)
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	ignoredPairs, err := store.ListActiveDuplicateIgnorePairs(ctx, s.conn, store.DuplicateIgnoreScopeExact)
	if err != nil {
		return DuplicateGroupList{}, fail(InternalFailure, "加载同指纹重复忽略集合", err)
	}

	var page store.DuplicateGroupPage
	if len(ignoredPairs) == 0 {
		page, err = store.ListDuplicateGroups(ctx, s.conn, store.DuplicateGroupFilter{
			LibraryID: filter.LibraryID,
			Kind:      filter.Kind,
			Limit:     filter.Limit,
			Offset:    filter.Offset,
		})
	} else {
		page, err = s.listDuplicateGroupsWithIgnores(ctx, filter, ignoredPairs)
	}
	if err != nil {
		return DuplicateGroupList{}, fail(InternalFailure, "查询同指纹重复分组", err)
	}

	return buildDuplicateGroupListResponse(page), nil
}

func (s *Service) listDuplicateGroupsWithIgnores(
	ctx context.Context,
	filter DuplicateGroupFilter,
	ignored map[store.DuplicateIgnorePair]struct{},
) (store.DuplicateGroupPage, error) {
	candidates, err := store.ListAllExactDuplicateCandidates(ctx, s.conn)
	if err != nil {
		return store.DuplicateGroupPage{}, err
	}

	var validGroups []prunedExactDuplicateGroup
	for start := 0; start < len(candidates); {
		sha := candidates[start].ContentSHA256
		end := start + 1
		for end < len(candidates) && candidates[end].ContentSHA256 == sha {
			end++
		}
		if pruned, ok := pruneExactDuplicateGroup(sha, candidates[start:end], ignored, filter); ok {
			validGroups = append(validGroups, pruned)
		}
		start = end
	}
	if len(validGroups) == 0 {
		return store.DuplicateGroupPage{}, nil
	}

	slices.SortFunc(validGroups, func(a, b prunedExactDuplicateGroup) int {
		if c := cmp.Compare(b.reclaimableBytes, a.reclaimableBytes); c != 0 {
			return c
		}
		return cmp.Compare(a.contentSHA256, b.contentSHA256)
	})

	var totalReclaimable int64
	for _, g := range validGroups {
		totalReclaimable += g.reclaimableBytes
	}
	page := store.DuplicateGroupPage{
		TotalGroups:      len(validGroups),
		ReclaimableBytes: totalReclaimable,
	}
	if filter.Offset >= len(validGroups) {
		return page, nil
	}
	sliceEnd := min(filter.Offset+filter.Limit, len(validGroups))
	pageGroups := validGroups[filter.Offset:sliceEnd]

	pageIDs := make([]string, 0, len(pageGroups)*2)
	for _, g := range pageGroups {
		pageIDs = append(pageIDs, g.assetIDs...)
	}
	hydrated, err := store.ListDuplicateItemsByIDs(ctx, s.conn, pageIDs)
	if err != nil {
		return store.DuplicateGroupPage{}, err
	}

	page.Groups = make([]store.DuplicateGroupRow, 0, len(pageGroups))
	for _, g := range pageGroups {
		items := make([]store.DuplicateItemRow, 0, len(g.assetIDs))
		for _, id := range g.assetIDs {
			if row, ok := hydrated[id]; ok {
				items = append(items, row)
			}
		}
		if len(items) < 2 {
			continue
		}
		page.Groups = append(page.Groups, store.DuplicateGroupRow{
			ContentSHA256:    g.contentSHA256,
			SizeBytes:        g.sizeBytes,
			ReclaimableBytes: g.reclaimableBytes,
			Items:            items,
		})
	}
	return page, nil
}

func buildDuplicateGroupListResponse(page store.DuplicateGroupPage) DuplicateGroupList {
	out := DuplicateGroupList{
		TotalGroups:      page.TotalGroups,
		ReclaimableBytes: page.ReclaimableBytes,
		Groups:           make([]DuplicateGroup, 0, len(page.Groups)),
	}
	subCache := subtitle.NewDirCache()
	for _, g := range page.Groups {
		kindCounts := make(map[string]int, 2)
		items := make([]DuplicateGroupItem, 0, len(g.Items))
		for _, it := range g.Items {
			kindCounts[it.LibraryKind]++
			subLangs := []string{}
			if it.MediaType == scanner.MediaTypeVideo {
				absPath := filepath.Join(it.RootPath, filepath.FromSlash(it.RelPath))
				if tracks, serr := subCache.Tracks(it.RootPath, absPath); serr == nil && len(tracks) > 0 {
					subLangs = make([]string, 0, len(tracks))
					for _, tr := range tracks {
						subLangs = append(subLangs, tr.Lang)
					}
				}
			}
			authors := it.AuthorNames
			if authors == nil {
				authors = []string{}
			}
			items = append(items, DuplicateGroupItem{
				AssetID:           it.AssetID,
				LibraryID:         it.LibraryID,
				LibraryName:       it.LibraryName,
				LibraryKind:       it.LibraryKind,
				RelPath:           it.RelPath,
				FileName:          it.FileName,
				MediaType:         it.MediaType,
				SizeBytes:         it.SizeBytes,
				Mtime:             it.Mtime,
				ContentVersion:    it.ContentVersion,
				TagCount:          it.TagCount,
				AuthorNames:       authors,
				LikeCount:         it.LikeCount,
				Favorited:         it.Favorited,
				ViewCount:         it.ViewCount,
				PlayCount:         it.PlayCount,
				BrowseSeconds:     it.BrowseSeconds,
				SubtitleCount:     len(subLangs),
				SubtitleLanguages: subLangs,
			})
		}
		kinds := make([]string, 0, len(kindCounts))
		mergeable := false
		for k, cnt := range kindCounts {
			kinds = append(kinds, k)
			if cnt >= 2 {
				mergeable = true
			}
		}
		sort.Strings(kinds)
		out.Groups = append(out.Groups, DuplicateGroup{
			ContentSHA256:    g.ContentSHA256,
			SizeBytes:        g.SizeBytes,
			ReclaimableBytes: g.ReclaimableBytes,
			LibraryKinds:     kinds,
			CrossKind:        len(kinds) > 1,
			Mergeable:        mergeable,
			Items:            items,
		})
	}
	return out
}
