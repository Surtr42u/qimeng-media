// duplicates.go 适配同指纹重复体检只读分组与人工事务合并端点（Phase 4 D-11 / ADR-0059）。
// 业务校验、全表守恒、事件归并与回收站安全搬移全部下沉至 mediawrite。
package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/phashbackfill"
)

const (
	defaultDuplicatesLimit        = 50
	maxDuplicatesLimit            = 200
	defaultSimilarDuplicatesLimit = 30
	maxSimilarDuplicatesLimit     = 100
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

// ListSimilarDuplicateGroups 返回启用库内基于 1024px 缩略图感知哈希（dHash/pHash）的视觉相似候选列表（只读）。
func (s *Server) ListSimilarDuplicateGroups(w http.ResponseWriter, r *http.Request, params gen.ListSimilarDuplicateGroupsParams) {
	s.touchForeground()
	filter, ok := parseSimilarDuplicatesParams(w, params)
	if !ok {
		return
	}
	res, err := s.writes.ListSimilarDuplicateGroups(r.Context(), filter)
	if err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	progress, err := s.queryPhashBackfillProgress(r.Context())
	if err != nil {
		s.internalErr(w, "查询感知哈希补算进度", err)
		return
	}
	writeJSON(w, http.StatusOK, s.similarDuplicateGroupListToGen(res, progress))
}

func parseSimilarDuplicatesParams(w http.ResponseWriter, params gen.ListSimilarDuplicateGroupsParams) (mediawrite.SimilarDuplicateFilter, bool) {
	limit := defaultSimilarDuplicatesLimit
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 || limit > maxSimilarDuplicatesLimit {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "limit 须在 1–100 之间")
		return mediawrite.SimilarDuplicateFilter{}, false
	}
	offset := 0
	if params.Offset != nil {
		offset = *params.Offset
	}
	if offset < 0 {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "offset 不能为负")
		return mediawrite.SimilarDuplicateFilter{}, false
	}
	maxDhash := perceptualhash.DefaultMaxDhashDistance
	if params.MaxDhashDistance != nil {
		maxDhash = *params.MaxDhashDistance
	}
	if maxDhash < 0 || maxDhash > perceptualhash.MaxAllowedDistance {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "maxDhashDistance 须在 0–20 之间")
		return mediawrite.SimilarDuplicateFilter{}, false
	}
	maxPhash := perceptualhash.DefaultMaxPhashDistance
	if params.MaxPhashDistance != nil {
		maxPhash = *params.MaxPhashDistance
	}
	if maxPhash < 0 || maxPhash > perceptualhash.MaxAllowedDistance {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "maxPhashDistance 须在 0–20 之间")
		return mediawrite.SimilarDuplicateFilter{}, false
	}
	filter := mediawrite.SimilarDuplicateFilter{
		Limit:            limit,
		Offset:           offset,
		MaxDhashDistance: maxDhash,
		MaxPhashDistance: maxPhash,
		IncludeExact:     params.IncludeExact != nil && *params.IncludeExact,
	}
	if params.LibraryId != nil {
		filter.LibraryID = strings.TrimSpace(*params.LibraryId)
	}
	if params.Kind != nil {
		filter.Kind = string(*params.Kind)
	}
	if params.MediaType != nil {
		filter.MediaType = string(*params.MediaType)
	}
	return filter, true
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

// ListDuplicateIgnores 分页返回当前仍有效的重复/相似成对忽略记录（只读，AI read scope 可访问）。
func (s *Server) ListDuplicateIgnores(w http.ResponseWriter, r *http.Request, params gen.ListDuplicateIgnoresParams) {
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
	filter := mediawrite.DuplicateIgnoreListFilter{
		Limit:  limit,
		Offset: offset,
	}
	if params.Scope != nil {
		filter.Scope = strings.TrimSpace(string(*params.Scope))
	}

	res, err := s.writes.ListDuplicateIgnores(r.Context(), filter)
	if err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.duplicateIgnoreListToGen(res))
}

// CreateDuplicateIgnores 批量创建或刷新规范有序资产对忽略记录（仅管理员会话；AI 默认 403）。
func (s *Server) CreateDuplicateIgnores(w http.ResponseWriter, r *http.Request) {
	var req gen.DuplicateIgnoreCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	in := mediawrite.CreateDuplicateIgnoresRequest{
		Scope: strings.TrimSpace(string(req.Scope)),
	}
	if req.AssetIds != nil {
		in.AssetIDs = *req.AssetIds
	}
	if req.Pairs != nil {
		in.Pairs = make([]mediawrite.DuplicateIgnorePairInput, 0, len(*req.Pairs))
		for _, p := range *req.Pairs {
			in.Pairs = append(in.Pairs, mediawrite.DuplicateIgnorePairInput{
				AssetIDA: p.AssetIdA,
				AssetIDB: p.AssetIdB,
			})
		}
	}

	res, err := s.writes.CreateDuplicateIgnores(r.Context(), in)
	if err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.DuplicateIgnoreCreateResponse{
		Scope:            gen.DuplicateIgnoreScope(res.Scope),
		CreatedOrUpdated: res.CreatedOrUpdated,
	})
}

// DeleteDuplicateIgnore 幂等撤销单条重复/相似成对忽略记录（仅管理员会话；AI 默认 403）。
func (s *Server) DeleteDuplicateIgnore(w http.ResponseWriter, r *http.Request, params gen.DeleteDuplicateIgnoreParams) {
	if err := s.writes.DeleteDuplicateIgnore(
		r.Context(),
		strings.TrimSpace(string(params.Scope)),
		params.AssetIdA,
		params.AssetIdB,
	); err != nil {
		s.writeDuplicateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) duplicateIgnoreListToGen(src mediawrite.DuplicateIgnoreListResult) gen.DuplicateIgnoreList {
	items := make([]gen.DuplicateIgnoreItem, 0, len(src.Items))
	for _, it := range src.Items {
		items = append(items, gen.DuplicateIgnoreItem{
			Scope:     gen.DuplicateIgnoreScope(it.Scope),
			CreatedAt: it.CreatedAt,
			AssetA:    s.duplicateIgnoreAssetToGen(it.AssetA),
			AssetB:    s.duplicateIgnoreAssetToGen(it.AssetB),
		})
	}
	return gen.DuplicateIgnoreList{
		Total: src.Total,
		Items: items,
	}
}

func (s *Server) duplicateIgnoreAssetToGen(it mediawrite.DuplicateIgnoreAssetSummary) gen.DuplicateIgnoreAssetSummary {
	thumb := s.thumbURL(it.AssetID, canonicalThumbQuerySize, s.thumbs.RepresentationVersion(it.SizeBytes, it.Mtime))
	return gen.DuplicateIgnoreAssetSummary{
		AssetId:        it.AssetID,
		LibraryId:      it.LibraryID,
		LibraryName:    it.LibraryName,
		LibraryKind:    gen.DuplicateLibraryKind(it.LibraryKind),
		RelPath:        it.RelPath,
		FileName:       it.FileName,
		MediaType:      gen.MediaType(it.MediaType),
		SizeBytes:      it.SizeBytes,
		ContentVersion: it.ContentVersion,
		ThumbUrl:       thumb,
	}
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

func (s *Server) similarDuplicateGroupListToGen(src mediawrite.SimilarDuplicateGroupList, progress phashbackfill.Progress) gen.SimilarDuplicateGroupList {
	groups := make([]gen.SimilarDuplicateGroup, 0, len(src.Groups))
	for _, g := range src.Groups {
		kinds := make([]gen.DuplicateLibraryKind, 0, len(g.LibraryKinds))
		for _, k := range g.LibraryKinds {
			kinds = append(kinds, gen.DuplicateLibraryKind(k))
		}
		items := make([]gen.SimilarDuplicateGroupItem, 0, len(g.Items))
		for _, it := range g.Items {
			thumb := s.thumbURL(it.AssetID, canonicalThumbQuerySize, s.thumbs.RepresentationVersion(it.SizeBytes, it.Mtime))
			items = append(items, gen.SimilarDuplicateGroupItem{
				AssetId:           it.AssetID,
				LibraryId:         it.LibraryID,
				LibraryName:       it.LibraryName,
				LibraryKind:       gen.DuplicateLibraryKind(it.LibraryKind),
				RelPath:           it.RelPath,
				FileName:          it.FileName,
				MediaType:         gen.MediaType(it.MediaType),
				Width:             it.Width,
				Height:            it.Height,
				SizeBytes:         it.SizeBytes,
				Mtime:             it.Mtime,
				ContentVersion:    it.ContentVersion,
				ContentSha256:     it.ContentSHA256,
				ThumbUrl:          thumb,
				DhashDistance:     it.DHashDistance,
				PhashDistance:     it.PHashDistance,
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
		groups = append(groups, gen.SimilarDuplicateGroup{
			GroupId:                g.GroupID,
			MinDhashDistance:       g.MinDhashDistance,
			MaxDhashDistance:       g.MaxDhashDistance,
			MinPhashDistance:       g.MinPhashDistance,
			MaxPhashDistance:       g.MaxPhashDistance,
			LibraryKinds:           kinds,
			CrossKind:              g.CrossKind,
			RecommendedKeepAssetId: g.RecommendedKeepAssetID,
			Items:                  items,
		})
	}
	return gen.SimilarDuplicateGroupList{
		TotalGroups:   src.TotalGroups,
		Truncated:     src.Truncated,
		ScannedAssets: src.ScannedAssets,
		Progress:      toGenPerceptualHashProgress(progress),
		Groups:        groups,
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
