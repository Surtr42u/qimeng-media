// replace.go 只做原件无损替换的流式 multipart 协议适配；校验、回收站保护与事务提交归 mediawrite。
package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

const maxReplaceFormFieldBytes = 4 << 10

// ReplaceAssetContent 原件无损替换端点（POST /api/v1/assets/{assetId}/replace，Phase 4 P4-3c）。
// 采用 MultipartReader 流式读取，支持任意表单字段顺序、无单文件业务大小上限且零 /tmp 二次落盘。
func (s *Server) ReplaceAssetContent(w http.ResponseWriter, r *http.Request, assetId gen.AssetId) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "请求体必须为 multipart/form-data")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "multipart 请求体不合法")
		return
	}

	var (
		staged         *mediawrite.StagedReplace
		expectedVerStr string
		hasExpectedVer bool
		filename       string
	)
	defer func() {
		if staged != nil {
			staged.Cleanup()
		}
	}()

	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			writeErr(w, http.StatusBadRequest, codeInvalidBody, "读取 multipart 表单失败")
			return
		}
		switch part.FormName() {
		case "expectedContentVersion":
			val, ok := readSmallFormField(part)
			_ = part.Close()
			if !ok {
				writeErr(w, http.StatusBadRequest, codeInvalidParam, "expectedContentVersion 字段过长或读取失败")
				return
			}
			expectedVerStr = strings.TrimSpace(val)
			hasExpectedVer = true
		case "filename":
			val, ok := readSmallFormField(part)
			_ = part.Close()
			if !ok {
				writeErr(w, http.StatusBadRequest, codeInvalidParam, "filename 字段过长或读取失败")
				return
			}
			filename = strings.TrimSpace(val)
		case "file":
			if staged != nil {
				_ = part.Close()
				writeErr(w, http.StatusBadRequest, codeInvalidParam, "仅允许上传单个 file 字段")
				return
			}
			staged, err = s.writes.StageReplaceFile(r.Context(), assetId.String(), -1, part)
			_ = part.Close()
			if err != nil {
				s.writeReplaceError(w, err)
				return
			}
		default:
			_ = part.Close()
		}
	}

	if staged == nil {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "缺少 file 字段")
		return
	}
	if !hasExpectedVer {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "缺少 expectedContentVersion 字段")
		return
	}
	expectedVersion, err := strconv.ParseInt(expectedVerStr, 10, 64)
	if err != nil || expectedVersion < 1 {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "expectedContentVersion 须为正整数")
		return
	}

	result, err := s.writes.CommitStagedReplace(r.Context(), staged, expectedVersion, filename)
	if err != nil {
		s.writeReplaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.ReplaceAssetResult{
		AssetId:         result.AssetID,
		Path:            result.Path,
		FileName:        result.FileName,
		MediaType:       gen.MediaType(result.MediaType),
		SizeBytes:       result.SizeBytes,
		ContentSha256:   result.ContentSHA256,
		ContentVersion:  result.ContentVersion,
		PreviousTrashId: result.PreviousTrashID,
		Warnings:        result.Warnings,
	})
}

func readSmallFormField(r io.Reader) (string, bool) {
	data, err := io.ReadAll(io.LimitReader(r, maxReplaceFormFieldBytes+1))
	if err != nil || len(data) > maxReplaceFormFieldBytes {
		return "", false
	}
	return string(data), true
}

func (s *Server) writeReplaceError(w http.ResponseWriter, err error) {
	var disallowed *mediawrite.LibraryMediaTypeDisallowedError
	if errors.As(err, &disallowed) {
		writeLibraryMediaTypeDisallowed(w, disallowed)
		return
	}
	switch {
	case errors.Is(err, mediawrite.ErrTargetEscape):
		writeErr(w, http.StatusBadRequest, codePathEscape, "目标路径不合法")
		return
	case errors.Is(err, filing.ErrVideoProbeTimeout):
		writeErr(w, http.StatusServiceUnavailable, codeVideoProbeTimeout, videoProbeTimeoutMessage)
		return
	case errors.Is(err, filing.ErrIncompleteMedia):
		writeErr(w, http.StatusUnprocessableEntity, codeIncompleteMedia, incompleteMediaMessage(err))
		return
	case errors.Is(err, filing.ErrUploadTooLarge), errors.Is(err, filing.ErrUploadExtension),
		errors.Is(err, filing.ErrUploadMimeMismatch), errors.Is(err, filing.ErrUploadFilename):
		writeUploadValidationError(w, err)
		return
	}
	var failure *mediawrite.Failure
	if !errors.As(err, &failure) {
		s.internalErr(w, "原件替换", err)
		return
	}
	switch failure.Kind {
	case mediawrite.AssetMissing:
		writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
	case mediawrite.LibraryGone:
		writeErr(w, http.StatusNotFound, codeLibraryNotFound, "媒体库不存在")
	case mediawrite.MediaFileMissing:
		writeErr(w, http.StatusNotFound, codeFileMissing, "库内原件文件不存在")
	case mediawrite.ContentVersionConflict:
		writeErr(w, http.StatusConflict, codeContentVersionConflict, "资产内容版本已变更，请刷新后重试")
	case mediawrite.MoveFileConflict:
		writeErr(w, http.StatusConflict, codeTargetExists, "目标位置已有同名文件")
	case mediawrite.MoveRecordConflict:
		writeErr(w, http.StatusConflict, codeConflict, "目标位置或资产状态已变化，请刷新后重试")
	case mediawrite.InvalidFilename:
		writeErr(w, http.StatusBadRequest, codeInvalidFilename, "文件名不合法")
	case mediawrite.InvalidReplaceInput:
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "替换请求参数不合法")
	case mediawrite.InvalidAssetPath, mediawrite.InvalidTrashPath:
		writeErr(w, http.StatusBadRequest, codePathEscape, "资产路径不合法")
	case mediawrite.StorageUnavailable:
		writeErr(w, http.StatusInsufficientStorage, codeStorageUnavailable, "存储目录不可用或剩余空间不足，请检查存储后重试")
	case mediawrite.ReadStreamFailure:
		writeUploadErr(w, failure.Err)
	default:
		s.internalErr(w, failure.Op, failure.Err)
	}
}
