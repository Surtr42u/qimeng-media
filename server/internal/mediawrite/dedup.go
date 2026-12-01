package mediawrite

import (
	"context"
	"path/filepath"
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
// 为视频资产补齐外挂字幕数量与语言列表，并计算 crossKind / mergeable 标记（Phase 4 D-11）。
func (s *Service) ListDuplicateGroups(ctx context.Context, filter DuplicateGroupFilter) (DuplicateGroupList, error) {
	if filter.Kind != "" && filter.Kind != scanner.LibraryKindNormal && filter.Kind != scanner.LibraryKindCos {
		return DuplicateGroupList{}, fail(InvalidMergeInput, "kind 仅支持 normal 或 cos", nil)
	}
	page, err := store.ListDuplicateGroups(ctx, s.conn, store.DuplicateGroupFilter{
		LibraryID: filter.LibraryID,
		Kind:      filter.Kind,
		Limit:     filter.Limit,
		Offset:    filter.Offset,
	})
	if err != nil {
		return DuplicateGroupList{}, fail(InternalFailure, "查询同指纹重复分组", err)
	}

	out := DuplicateGroupList{
		TotalGroups:      page.TotalGroups,
		ReclaimableBytes: page.ReclaimableBytes,
		Groups:           make([]DuplicateGroup, 0, len(page.Groups)),
	}
	for _, g := range page.Groups {
		kindCounts := make(map[string]int, 2)
		items := make([]DuplicateGroupItem, 0, len(g.Items))
		for _, it := range g.Items {
			kindCounts[it.LibraryKind]++
			subLangs := []string{}
			if it.MediaType == scanner.MediaTypeVideo {
				absPath := filepath.Join(it.RootPath, filepath.FromSlash(it.RelPath))
				if tracks, serr := subtitle.Tracks(it.RootPath, absPath); serr == nil && len(tracks) > 0 {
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
	return out, nil
}
