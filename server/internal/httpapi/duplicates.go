// duplicates.go 适配同指纹重复体检只读分组与人工事务合并端点（Phase 4 D-11 / ADR-0059）。
// 业务校验、全表守恒、事件归并与回收站安全搬移全部下沉至 mediawrite。
package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

const (
	defaultDuplicatesLimit = 50
	maxDuplicatesLimit     = 200
)

// ListDuplicateGroups 返回启用库内按非空 content_sha256 分组的重复资产体检列表（只读，有界分页）。
func (s *Server) ListDuplicateGroups(w http.ResponseWriter, r *http.Request, params gen.ListDuplicateGroupsParams) {
	s.touchForeground()
	limit := defaultDuplicatesLimit
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 || limit > maxDuplicatesLimit {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "limit 须在 1–200 之间")
		return
	}
	offset := 0
	if params.Offset != nil {
		offset = *params.Offset
	}
	if offset < 0 {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "offset 不能为负")
		return
	}
	filter := mediawrite.DuplicateGroupFilter{Limit: limit, Offset: offset}
	if params.LibraryId != nil {
		filter.LibraryID = strings.TrimSpace(*params.LibraryId)
	}
	if params.Kind != nil {
		filter.Kind = string(*params.Kind)
	}

	res, err := s.writes.ListDuplicateGroups(r.Context(), filter)
	if err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, duplicateGroupListToGen(res))
}

// MergeDuplicateAssets 执行显式人工触发的同指纹重复资产合并（仅管理员会话；AI 默认 403）。
func (s *Server) MergeDuplicateAssets(w http.ResponseWriter, r *http.Request, params gen.MergeDuplicateAssetsParams) {
	var req gen.MergeDuplicatesRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	idemKey := ""
	if req.IdempotencyKey != nil {
		idemKey = strings.TrimSpace(*req.IdempotencyKey)
	}
	if idemKey == "" && params.IdempotencyKey != nil {
		idemKey = strings.TrimSpace(*params.IdempotencyKey)
	}

	res, err := s.writes.MergeDuplicates(r.Context(), mediawrite.MergeDuplicatesRequest{
		KeepAssetID:    req.KeepAssetId,
		MergeAssetIDs:  req.MergeAssetIds,
		IdempotencyKey: idemKey,
	})
	if err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, mergeDuplicatesResultToGen(res))
}

func duplicateGroupListToGen(src mediawrite.DuplicateGroupList) gen.DuplicateGroupList {
	groups := make([]gen.DuplicateGroup, 0, len(src.Groups))
	for _, g := range src.Groups {
		kinds := make([]gen.DuplicateLibraryKind, 0, len(g.LibraryKinds))
		for _, k := range g.LibraryKinds {
			kinds = append(kinds, gen.DuplicateLibraryKind(k))
		}
		items := make([]gen.DuplicateGroupItem, 0, len(g.Items))
		for _, it := range g.Items {
			items = append(items, gen.DuplicateGroupItem{
				AssetId:           it.AssetID,
				LibraryId:         it.LibraryID,
				LibraryName:       it.LibraryName,
				LibraryKind:       gen.DuplicateLibraryKind(it.LibraryKind),
				RelPath:           it.RelPath,
				FileName:          it.FileName,
				MediaType:         gen.MediaType(it.MediaType),
				SizeBytes:         it.SizeBytes,
				Mtime:             it.Mtime,
				ContentVersion:    it.ContentVersion,
				TagCount:          it.TagCount,
				AuthorNames:       it.AuthorNames,
				LikeCount:         it.LikeCount,
				Favorited:         it.Favorited,
				ViewCount:         it.ViewCount,
				PlayCount:         it.PlayCount,
				BrowseSeconds:     it.BrowseSeconds,
				SubtitleCount:     it.SubtitleCount,
				SubtitleLanguages: it.SubtitleLanguages,
			})
		}
		groups = append(groups, gen.DuplicateGroup{
			ContentSha256:    g.ContentSHA256,
			SizeBytes:        g.SizeBytes,
			ReclaimableBytes: g.ReclaimableBytes,
			LibraryKinds:     kinds,
			CrossKind:        g.CrossKind,
			Mergeable:        g.Mergeable,
			Items:            items,
		})
	}
	return gen.DuplicateGroupList{
		TotalGroups:      src.TotalGroups,
		ReclaimableBytes: src.ReclaimableBytes,
		Groups:           groups,
	}
}

func mergeDuplicatesResultToGen(src mediawrite.MergeDuplicatesResult) gen.MergeDuplicatesResult {
	trashed := make([]gen.MergedTrashItem, 0, len(src.TrashedItems))
	for _, item := range src.TrashedItems {
		trashed = append(trashed, gen.MergedTrashItem{
			AssetId:   item.AssetID,
			LibraryId: item.LibraryID,
			RelPath:   item.RelPath,
			TrashId:   item.TrashID,
		})
	}
	return gen.MergeDuplicatesResult{
		MergeId:           src.MergeID,
		KeepAssetId:       src.KeepAssetID,
		MergedAssetIds:    src.MergedAssetIDs,
		ContentSha256:     src.ContentSHA256,
		LibraryKind:       gen.DuplicateLibraryKind(src.LibraryKind),
		ReclaimedBytes:    src.ReclaimedBytes,
		TrashedItems:      trashed,
		MigratedSubtitles: src.MigratedSubtitles,
		Warnings:          src.Warnings,
		Replayed:          src.Replayed,
		CreatedAt:         src.CreatedAt,
	}
}

func (s *Server) writeDuplicateError(w http.ResponseWriter, err error) {
	var failure *mediawrite.Failure
	if !errors.As(err, &failure) {
		s.internalErr(w, "重复文件处理", err)
		return
	}
	switch failure.Kind {
	case mediawrite.InvalidMergeInput:
		writeErr(w, http.StatusBadRequest, codeInvalidParam, failure.Op)
	case mediawrite.AssetMissing:
		writeErr(w, http.StatusNotFound, codeNotFound, failure.Op)
	case mediawrite.CrossLibraryKindMergeForbidden:
		writeErr(w, http.StatusConflict, codeCrossLibraryKindMergeForbidden, "禁止跨库类型合并（normal 与 cos 必须隔离）")
	case mediawrite.ContentHashMismatch:
		writeErr(w, http.StatusConflict, codeContentHashMismatch, "待合并资产内容哈希缺失或不一致")
	case mediawrite.IdempotencyConflict:
		writeErr(w, http.StatusConflict, codeIdempotencyConflict, "idempotencyKey 已被不同参数的合并请求使用")
	case mediawrite.InvalidAssetPath, mediawrite.InvalidTrashPath:
		writeErr(w, http.StatusBadRequest, codePathEscape, "资产路径不合法")
	default:
		s.internalErr(w, failure.Op, failure.Err)
	}
}
