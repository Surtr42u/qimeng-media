// batch_organize.go：批量移动/重命名/跨库整理端点适配
// （POST /api/v1/assets/batch-organize，Phase 5 D-18 / D-19）。
//
// 预演规划、库锁排序、文件与字幕搬迁及单事务提交全部下沉 mediawrite.BatchOrganize。
package httpapi

import (
	"errors"
	"net/http"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

// PostApiV1AssetsBatchOrganize 批量移动/重命名/跨库整理（支持 dryRun 预演）。
func (s *Server) PostApiV1AssetsBatchOrganize(w http.ResponseWriter, r *http.Request) {
	var body gen.BatchOrganizeRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	req := mediawrite.BatchOrganizeRequest{
		DryRun: body.DryRun != nil && *body.DryRun,
		Items:  make([]mediawrite.BatchOrganizeItem, 0, len(body.Items)),
	}
	for _, it := range body.Items {
		item := mediawrite.BatchOrganizeItem{
			AssetID:         it.AssetId.String(),
			TargetLibraryID: it.TargetLibraryId,
			TargetDirectory: it.TargetDirectory,
			NewName:         it.NewName,
			// 使用 namingPrefix 时服务端强制优先填补目标库最小空号（缺号用完后顺延）。
			FillGaps: true,
		}
		if it.NamingPrefix != nil {
			item.NamingPrefix = *it.NamingPrefix
		}
		req.Items = append(req.Items, item)
	}
	res, err := s.writes.BatchOrganize(r.Context(), req)
	if err != nil {
		var failure *mediawrite.Failure
		if errors.As(err, &failure) && failure.Kind == mediawrite.InvalidBatchOrganizeInput {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, failure.Op)
			return
		}
		s.internalErr(w, "批量整理资产", err)
		return
	}
	writeJSON(w, http.StatusOK, batchOrganizeResultToGen(res))
}

func batchOrganizeResultToGen(res mediawrite.BatchOrganizeResult) gen.BatchOrganizeResult {
	items := make([]gen.BatchOrganizeItemResult, 0, len(res.Items))
	for _, it := range res.Items {
		entry := gen.BatchOrganizeItemResult{
			AssetId:        it.AssetID,
			Status:         gen.BatchOrganizeItemStatus(it.Status),
			FromLibraryId:  it.FromLibraryID,
			ToLibraryId:    it.ToLibraryID,
			FromRelPath:    it.FromRelPath,
			ToRelPath:      it.ToRelPath,
			SubtitlesMoved: it.SubtitlesMoved,
		}
		if len(it.Warnings) > 0 {
			w := append([]string(nil), it.Warnings...)
			entry.Warnings = &w
		}
		if it.ErrorCode != "" {
			entry.ErrorCode = ptr(it.ErrorCode)
			entry.ErrorMessage = ptr(it.ErrorMessage)
		}
		if it.DetectedMediaType != "" {
			dt := gen.MediaType(it.DetectedMediaType)
			entry.DetectedMediaType = &dt
		}
		if len(it.AllowedMediaTypes) > 0 {
			allowed := mediaTypesToGen(it.AllowedMediaTypes)
			entry.AllowedMediaTypes = &allowed
		}
		if len(it.SuggestedLibraries) > 0 {
			suggested := suggestedLibrariesToGen(it.SuggestedLibraries)
			entry.SuggestedLibraries = &suggested
		}
		items = append(items, entry)
	}
	return gen.BatchOrganizeResult{
		DryRun:  res.DryRun,
		Applied: res.Applied,
		Skipped: res.Skipped,
		Failed:  res.Failed,
		Items:   items,
	}
}
