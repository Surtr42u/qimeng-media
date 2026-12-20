// ingest_local.go 只做协议适配；文件移动/复制、摘要复核与建索引由
// mediawrite.IngestLocal 编排（2026-11-28 本机直接入库批）。
package httpapi

import (
	"errors"
	"net/http"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

// PostApiV1LibrariesLibraryIdIngestLocal 本机/局域网直接入库。
//
// 与 POST /assets/upload 的分工：本端点要求源文件已在本机（读根内），服务端
// 直接移动/复制并建索引，毫秒级完成；外网/手机/跨设备仍走流式 upload。
// 鉴权与其它管理端点一致（Bearer / AI 客户端 scope），不额外开免鉴权口。
func (s *Server) PostApiV1LibrariesLibraryIdIngestLocal(w http.ResponseWriter, r *http.Request, libraryID gen.LibraryId) {
	var req gen.PostApiV1LibrariesLibraryIdIngestLocalJSONRequestBody
	if !decodeJSON(w, r, &req) {
		return
	}
	// move 缺省 true（本机入库语义 = 移动）；显式 false 才保留源。
	move := true
	if req.Move != nil {
		move = *req.Move
	}
	dir := ""
	if req.Directory != nil {
		dir = *req.Directory
	}
	var dupPolicy mediawrite.DuplicatePolicy
	if req.DuplicatePolicy != nil {
		dupPolicy = mediawrite.DuplicatePolicy(*req.DuplicatePolicy)
	}
	result, err := s.writes.IngestLocal(r.Context(), mediawrite.IngestLocalRequest{
		LibraryID:       libraryID,
		SourcePath:      req.SourcePath,
		FileName:        req.FileName,
		Directory:       dir,
		Move:            move,
		DuplicatePolicy: dupPolicy,
		InitialMetadata: ingestInitialMetadataFromGen(req.Source, req.Characters, req.CharacterEntries, req.Tags, req.AuthorIds, req.NewAuthorNames),
	})
	if err != nil {
		s.writeIngestLocalError(w, result, err)
		return
	}
	status := http.StatusCreated
	if result.Status == mediawrite.IngestLocalStatusPresent || result.Status == mediawrite.IngestLocalStatusDuplicateSkipped {
		status = http.StatusOK
	}
	payload := gen.IngestLocalResult{
		Status:     gen.IngestLocalResultStatus(result.Status),
		AssetId:    result.AssetID,
		LibraryId:  result.LibraryID,
		RelPath:    result.RelPath,
		FileName:   result.FileName,
		MediaType:  gen.IngestLocalResultMediaType(result.MediaType),
		SizeBytes:  result.SizeBytes,
		Sha256:     optionalString(result.SHA256),
		SourceKept: result.SourceKept,
	}
	if result.DuplicateSkipped {
		payload.DuplicateSkipped = ptr(true)
	}
	if len(result.DuplicateMatches) > 0 {
		matches := duplicateAssetsToGen(result.DuplicateMatches)
		payload.DuplicateMatches = &matches
	}
	writeJSON(w, status, payload)
}

// PostApiV1LibrariesLibraryIdIngestLocalBatch 批量本机/局域网直接入库（Phase 5 D-18）。
func (s *Server) PostApiV1LibrariesLibraryIdIngestLocalBatch(w http.ResponseWriter, r *http.Request, libraryID gen.LibraryId) {
	var req gen.IngestLocalBatchRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	batchReq := mediawrite.IngestLocalBatchRequest{
		LibraryID: libraryID,
		Move:      req.Move,
		Items:     make([]mediawrite.IngestLocalBatchItem, 0, len(req.Items)),
	}
	if req.DuplicatePolicy != nil {
		batchReq.DuplicatePolicy = mediawrite.DuplicatePolicy(*req.DuplicatePolicy)
	}
	if req.Defaults != nil {
		d := &mediawrite.IngestLocalBatchDefaults{
			Move:     req.Defaults.Move,
			Metadata: ingestInitialMetadataFromGen(req.Defaults.Source, req.Defaults.Characters, req.Defaults.CharacterEntries, req.Defaults.Tags, req.Defaults.AuthorIds, req.Defaults.NewAuthorNames),
		}
		if req.Defaults.Directory != nil {
			d.Directory = *req.Defaults.Directory
		}
		if req.Defaults.DuplicatePolicy != nil {
			d.DuplicatePolicy = mediawrite.DuplicatePolicy(*req.Defaults.DuplicatePolicy)
		}
		batchReq.Defaults = d
	}
	for _, it := range req.Items {
		item := mediawrite.IngestLocalBatchItem{
			SourcePath: it.SourcePath,
			FileName:   it.FileName,
			Directory:  it.Directory,
			Move:       it.Move,
			Metadata:   ingestInitialMetadataFromGen(it.Source, it.Characters, it.CharacterEntries, it.Tags, it.AuthorIds, it.NewAuthorNames),
		}
		if it.DuplicatePolicy != nil {
			dp := mediawrite.DuplicatePolicy(*it.DuplicatePolicy)
			item.DuplicatePolicy = &dp
		}
		batchReq.Items = append(batchReq.Items, item)
	}
	res, err := s.writes.IngestLocalBatch(r.Context(), batchReq)
	if err != nil {
		s.writeIngestLocalError(w, mediawrite.IngestLocalResult{}, err)
		return
	}
	writeJSON(w, http.StatusOK, ingestLocalBatchResultToGen(res))
}

func ingestInitialMetadataFromGen(
	source *string,
	characters *[]string,
	characterEntries *[]gen.AssetCharacterEntry,
	tags *[]string,
	authorIDs *[]string,
	newAuthorNames *[]string,
) *mediawrite.IngestInitialMetadata {
	hasAny := source != nil ||
		(characters != nil && len(*characters) > 0) ||
		(characterEntries != nil && len(*characterEntries) > 0) ||
		(tags != nil && len(*tags) > 0) ||
		(authorIDs != nil && len(*authorIDs) > 0) ||
		(newAuthorNames != nil && len(*newAuthorNames) > 0)
	if !hasAny {
		return nil
	}
	meta := &mediawrite.IngestInitialMetadata{Source: source}
	if characters != nil {
		meta.Characters = *characters
	}
	if characterEntries != nil {
		meta.CharacterEntries = make([]mediawrite.CharacterInput, 0, len(*characterEntries))
		for _, entry := range *characterEntries {
			in := mediawrite.CharacterInput{CharacterName: entry.CharacterName}
			if entry.SourceName != nil {
				in.SourceName = *entry.SourceName
			}
			meta.CharacterEntries = append(meta.CharacterEntries, in)
		}
	}
	if tags != nil {
		meta.Tags = *tags
	}
	if authorIDs != nil {
		meta.AuthorIDs = *authorIDs
	}
	if newAuthorNames != nil {
		meta.NewAuthorNames = *newAuthorNames
	}
	return meta
}

func ingestLocalBatchResultToGen(res mediawrite.IngestLocalBatchResult) gen.IngestLocalBatchResult {
	items := make([]gen.IngestLocalBatchItemResult, 0, len(res.Items))
	for _, it := range res.Items {
		item := gen.IngestLocalBatchItemResult{
			Index:      it.Index,
			SourcePath: it.SourcePath,
			FileName:   it.FileName,
			Status:     gen.IngestLocalBatchItemStatus(it.Status),
			SourceKept: it.SourceKept,
		}
		if it.AssetID != "" {
			item.AssetId = ptr(it.AssetID)
		}
		if it.LibraryID != "" {
			item.LibraryId = ptr(it.LibraryID)
		}
		if it.RelPath != "" {
			item.RelPath = ptr(it.RelPath)
		}
		if it.MediaType != "" {
			mt := gen.MediaType(it.MediaType)
			item.MediaType = &mt
		}
		if it.SizeBytes > 0 {
			item.SizeBytes = ptr(it.SizeBytes)
		}
		if it.SHA256 != "" {
			item.Sha256 = ptr(it.SHA256)
		}
		if it.DuplicateSkipped {
			item.DuplicateSkipped = ptr(true)
		}
		if len(it.DuplicateMatches) > 0 {
			matches := duplicateAssetsToGen(it.DuplicateMatches)
			item.DuplicateMatches = &matches
		}
		if it.ErrorCode != "" {
			item.ErrorCode = ptr(it.ErrorCode)
			item.ErrorMessage = ptr(it.ErrorMessage)
		}
		if it.DetectedMediaType != "" {
			dt := gen.MediaType(it.DetectedMediaType)
			item.DetectedMediaType = &dt
		}
		if len(it.AllowedMediaTypes) > 0 {
			allowed := mediaTypesToGen(it.AllowedMediaTypes)
			item.AllowedMediaTypes = &allowed
		}
		if len(it.SuggestedLibraries) > 0 {
			suggested := suggestedLibrariesToGen(it.SuggestedLibraries)
			item.SuggestedLibraries = &suggested
		}
		items = append(items, item)
	}
	return gen.IngestLocalBatchResult{
		Total:            res.Total,
		Ingested:         res.Ingested,
		AlreadyPresent:   res.AlreadyPresent,
		DuplicateSkipped: res.DuplicateSkipped,
		Failed:           res.Failed,
		Items:            items,
	}
}

// writeIngestLocalError 把本机入库的服务层错误映射为协议响应；内部路径与
// 底层错误只进日志（SECURITY 红线 7 信息泄露）。若文件已落盘/入库但后置元数据
// 绑定失败，附带真实 assetId 与 sourceKept，绝不谎报源文件未动。
func (s *Server) writeIngestLocalError(w http.ResponseWriter, partial mediawrite.IngestLocalResult, err error) {
	if partial.AssetID != "" || partial.LibraryID != "" {
		s.writeIngestLocalPostPlacementError(w, partial, err)
		return
	}
	var disallowed *mediawrite.LibraryMediaTypeDisallowedError
	if errors.As(err, &disallowed) {
		writeLibraryMediaTypeDisallowed(w, disallowed)
		return
	}
	var dupErr *mediawrite.DuplicateAssetError
	if errors.As(err, &dupErr) {
		writeErrWithDetails(w, http.StatusConflict, codeDuplicateAsset, "库内已存在同内容指纹资产", map[string]any{
			"duplicates": duplicateAssetsToGen(dupErr.Duplicates),
		})
		return
	}
	switch {
	case errors.Is(err, mediawrite.ErrInvalidDuplicatePolicy):
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "duplicatePolicy 仅支持 allow、skip 或 reject")
		return
	case errors.Is(err, mediawrite.ErrIngestLocalDisabled):
		writeErr(w, http.StatusForbidden, codePathEscape, "服务端未配置本机入库读根（ingest_local.read_roots）")
		return
	case errors.Is(err, mediawrite.ErrIngestSourceOutsideRoots):
		writeErr(w, http.StatusForbidden, codePathEscape, "源路径不在授权读根内")
		return
	case errors.Is(err, mediawrite.ErrIngestSourceMissing):
		writeErr(w, http.StatusNotFound, codeFileMissing, "源文件不存在")
		return
	case errors.Is(err, mediawrite.ErrIngestSourceNotRegular):
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "源必须是普通文件（不接受目录/符号链接）")
		return
	case errors.Is(err, mediawrite.ErrIngestTargetExists),
		errors.Is(err, filing.ErrMoveTargetExists):
		writeErr(w, http.StatusConflict, codeConflict, "目标已存在且内容不同，未覆盖（请改名或先处理既有文件）")
		return
	case errors.Is(err, mediawrite.ErrTargetEscape):
		writeErr(w, http.StatusBadRequest, codePathEscape, "目标路径不合法")
		return
	case errors.Is(err, filing.ErrSourceBusy):
		writeErr(w, http.StatusConflict, codeSourceBusy, "源文件正在写入中或尚未释放，请等待下载完成后重试")
		return
	case errors.Is(err, filing.ErrVideoProbeTimeout):
		writeErr(w, http.StatusServiceUnavailable, codeVideoProbeTimeout, videoProbeTimeoutMessage)
		return
	case errors.Is(err, filing.ErrIncompleteMedia):
		writeErr(w, http.StatusUnprocessableEntity, codeIncompleteMedia, incompleteMediaMessage(err))
		return
	case errors.Is(err, filing.ErrUploadTooLarge):
		writeErr(w, http.StatusRequestEntityTooLarge, codeUploadTooLarge, "文件超过大小上限")
		return
	case errors.Is(err, filing.ErrUploadExtension):
		writeErr(w, http.StatusBadRequest, codeInvalidExtension, "扩展名不在白名单")
		return
	case errors.Is(err, filing.ErrUploadMimeMismatch):
		writeErr(w, http.StatusBadRequest, codeMimeMismatch, "文件内容与扩展名不符")
		return
	case errors.Is(err, filing.ErrUploadFilename):
		writeErr(w, http.StatusBadRequest, codeInvalidFilename, "文件名不合法")
		return
	}
	var failure *mediawrite.Failure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case mediawrite.InvalidLibrary:
			writeErr(w, http.StatusNotFound, codeLibraryNotFound, "libraryId 须指向已注册库")
			return
		case mediawrite.InvalidDirectory:
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "目标目录不合法")
			return
		case mediawrite.InvalidIngestMetadata, mediawrite.UnsupportedLibraryKind:
			writeErr(w, http.StatusBadRequest, codeInvalidParam, failure.Op)
			return
		case mediawrite.StorageUnavailable:
			writeErr(w, http.StatusInsufficientStorage, codeStorageUnavailable, "存储目录不可用或剩余空间不足，请检查存储后重试")
			return
		}
	}
	s.internalErr(w, "本机直接入库", err)
}

func (s *Server) writeIngestLocalPostPlacementError(w http.ResponseWriter, partial mediawrite.IngestLocalResult, err error) {
	details := map[string]any{
		"sourceKept": partial.SourceKept,
	}
	if partial.AssetID != "" {
		details["assetId"] = partial.AssetID
	}
	if partial.LibraryID != "" {
		details["libraryId"] = partial.LibraryID
	}
	if partial.RelPath != "" {
		details["relPath"] = partial.RelPath
	}
	var failure *mediawrite.Failure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case mediawrite.InvalidIngestMetadata, mediawrite.UnsupportedLibraryKind:
			writeErrWithDetails(w, http.StatusBadRequest, codeInvalidParam, failure.Op, details)
			return
		}
	}
	s.logger.Error("本机直接入库后置处理失败", "assetId", partial.AssetID, "libraryId", partial.LibraryID, "sourceKept", partial.SourceKept, "err", err)
	writeErrWithDetails(w, http.StatusInternalServerError, codeInternal, "内部错误", details)
}

// optionalString 空串 → nil（协议可选字段缺省，避免下发空 sha256）。
func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
