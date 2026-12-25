package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

// maxJSONBody 是 JSON 请求体上限（1MB，SECURITY 红线 6：请求体滥用防御）。
// 本包所有 JSON 解析一律先过它；大载荷端点的例外见 decodeJSONWithLimit。
const maxJSONBody = 1 << 20

// 协议错误码常量（writeErr 的 code 参数唯一合法来源）。
// 同步责任：这些值与 api/openapi.yaml（components.Error.code 的 description
// 与各端点 4xx 响应 description）双写联动——新增/改名错误码必须同步协议侧
// 与三端消费点，反之亦然；字符串一致性靠此单一来源保证，禁止在调用点
// 手写字面量（代码卫生约束 3）。
const (
	codeInternal           = "INTERNAL"
	codeInvalidParam       = "INVALID_PARAM"
	codeNotFound           = "NOT_FOUND"
	codeUploadTooLarge     = "UPLOAD_TOO_LARGE"
	codeUnauthorized       = "UNAUTHORIZED"
	codePathEscape         = "PATH_ESCAPE"
	codeInvalidFilename    = "INVALID_FILENAME"
	codeInvalidBody        = "INVALID_BODY"
	codeTargetExists       = "TARGET_EXISTS"
	codeSysmonUnavailable  = "SYSMON_UNAVAILABLE"
	codeSignatureInvalid   = "SIGNATURE_INVALID"
	codeScannerUnavailable = "SCANNER_UNAVAILABLE"
	codeInvalidExtension   = "INVALID_EXTENSION"
	codeInvalidCursor      = "INVALID_CURSOR"
	codeFileMissing        = "FILE_MISSING"
	codeAlreadySetup       = "ALREADY_SETUP"
	codeWeakPassword       = "WEAK_PASSWORD"
	codeUploadDisabled     = "UPLOAD_DISABLED"
	codeTooLarge           = "TOO_LARGE"
	codeThumbnailFailed    = "THUMBNAIL_FAILED"
	codeTagExists          = "TAG_EXISTS"
	codeTagHasChildren     = "TAG_HAS_CHILDREN"
	codeSignatureMissing   = "SIGNATURE_MISSING"
	codeScanInProgress     = "SCAN_IN_PROGRESS"
	codePathNotFound       = "PATH_NOT_FOUND"
	codeMimeMismatch       = "MIME_MISMATCH"
	codeLibraryNotFound    = "LIBRARY_NOT_FOUND"
	codeInvalidMeta        = "INVALID_META"
	codeDevDisabled        = "DEV_DISABLED"
	codeDbUnreachable      = "DB_UNREACHABLE"
	codeDataDirConflict    = "DATA_DIR_CONFLICT"
	codeConflict           = "CONFLICT"
	codeUploadIDConflict   = "UPLOAD_ID_CONFLICT" // OpenAPI 上传任务 ID 冲突，与协议同批维护。
	codeUploadAssetGone    = "UPLOAD_ASSET_GONE"
	codeUploadCapacity     = "UPLOAD_CAPACITY"
	codeStorageUnavailable = "STORAGE_UNAVAILABLE"
	codeBadRequest         = "BAD_REQUEST"
	codeRateLimited        = "RATE_LIMITED"
	codeBackupInProgress   = "BACKUP_IN_PROGRESS"
	codeBackupUnavailable  = "BACKUP_UNAVAILABLE"
	// 研究流水线（ADR-0053）：RESEARCH_DISABLED=整体关闭；sidecar 三类分别
	// 对应未配置/不可达（503）、超时（504）、异常响应（502）。
	codeResearchDisabled           = "RESEARCH_DISABLED"
	codeResearchSidecarDisabled    = "RESEARCH_SIDECAR_DISABLED"
	codeResearchSidecarUnavailable = "RESEARCH_SIDECAR_UNAVAILABLE"
	codeResearchSidecarTimeout     = "RESEARCH_SIDECAR_TIMEOUT"
	codeResearchSidecarError       = "RESEARCH_SIDECAR_ERROR"
	// 持久维护任务账本（ADR-0054）：非法状态迁移/终态不可变更。
	codeStateConflict = "STATE_CONFLICT"
	// 独立 AI 客户端凭据（ADR-0057 P1）：身份有效但缺少目标动作所需 scope，
	// 或动作尚未向 AI 开放（需管理员会话）。2026-11-08 起已纳入 OpenAPI
	// （Forbidden 响应）；语义细节见 SECURITY「独立 AI 客户端凭据」节。
	codeForbiddenScope = "FORBIDDEN_SCOPE"
	// Phase 4 P4-3b/P4-3c/P4-4：同内容指纹防重、无损替换乐观锁与重复合并冲突错误码。
	codeDuplicateAsset                 = "DUPLICATE_ASSET"
	codeContentVersionConflict         = "CONTENT_VERSION_CONFLICT"
	codeCrossLibraryKindMergeForbidden = "CROSS_LIBRARY_KIND_MERGE_FORBIDDEN"
	codeContentHashMismatch            = "CONTENT_HASH_MISMATCH"
	codeIdempotencyConflict            = "IDEMPOTENCY_CONFLICT"
	// Phase 5 D-18：库级允许媒体类型白名单拦截错误码。
	codeLibraryMediaTypeDisallowed = "LIBRARY_MEDIA_TYPE_DISALLOWED"
	// 防写入中抢跑与媒体容器完整性硬门禁：
	codeSourceBusy        = "SOURCE_BUSY"
	codeIncompleteMedia   = "INCOMPLETE_MEDIA"
	codeVideoProbeTimeout = "VIDEO_PROBE_TIMEOUT"
)

const videoProbeTimeoutMessage = "视频容器探测超时（磁盘或系统繁忙，文件本身未必损坏，请稍后重试，勿删除或重新下载）"

// contentTypeJSON 全部 JSON 响应的 Content-Type 唯一取值（charset 显式
// 声明 UTF-8；探针/鉴权等手写响应与 writeJSON 统一走它，包内第二处
// 手抄即违例——代码卫生约束 2）。
const contentTypeJSON = "application/json; charset=utf-8"

// writeJSON 输出统一 JSON 响应。编码/写失败只记录，不重复响应或重试业务。
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Warn("编码或写出 JSON 响应失败", "error", err)
	}
}

// writeErr 输出与 openapi components.Error 一致的错误响应。
// message 必须是人类可读文案且不含内部路径/堆栈（SECURITY 红线 7）。
func writeErr(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

// writeErrWithDetails 输出携带结构化 details 的 Error 响应（如 DUPLICATE_ASSET 附 duplicates）。
func writeErrWithDetails(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	writeJSON(w, status, map[string]any{
		"code":    code,
		"message": message,
		"details": details,
	})
}

// incompleteMediaMessage 从结构化 IncompleteMediaError 装配人类可读中文提示，不含内部路径或底层错误。
func incompleteMediaMessage(err error) string {
	var inc *filing.IncompleteMediaError
	if errors.As(err, &inc) && inc.Reason != "" {
		return fmt.Sprintf("媒体文件不完整或已截断：%s；请等待下载完成后重试", inc.Reason)
	}
	return "媒体文件不完整或已截断；请等待下载完成后重试"
}

// writeLibraryMediaTypeDisallowed 输出库级媒体类型白名单拦截 400 响应及建议目标库列表（Phase 5 D-18）。
func writeLibraryMediaTypeDisallowed(w http.ResponseWriter, disallowed *mediawrite.LibraryMediaTypeDisallowedError) {
	writeErrWithDetails(w, http.StatusBadRequest, codeLibraryMediaTypeDisallowed, "目标媒体库不允许此文件类型", map[string]any{
		"libraryId":          disallowed.LibraryID,
		"detectedMediaType":  disallowed.DetectedMediaType,
		"allowedMediaTypes":  disallowed.AllowedMediaTypes,
		"suggestedLibraries": suggestedLibrariesToGen(disallowed.SuggestedLibraries),
	})
}

func suggestedLibrariesToGen(items []mediawrite.SuggestedLibrary) []gen.SuggestedLibrarySummary {
	out := make([]gen.SuggestedLibrarySummary, 0, len(items))
	for _, item := range items {
		s := gen.SuggestedLibrarySummary{
			Id:   item.ID,
			Name: item.Name,
			Kind: gen.SuggestedLibraryKind(item.Kind),
		}
		if len(item.AllowedMediaTypes) > 0 {
			types := mediaTypesToGen(item.AllowedMediaTypes)
			s.AllowedMediaTypes = &types
		}
		out = append(out, s)
	}
	return out
}

func mediaTypesToGen(raw []string) []gen.MediaType {
	out := make([]gen.MediaType, 0, len(raw))
	for _, item := range raw {
		out = append(out, gen.MediaType(item))
	}
	return out
}

// internalErr 记录服务端内部错误并输出统一 500 响应：what 是失败阶段名
// （日志拼成"<what>失败"，让内部错误可定位到具体查询），err 原样进日志
// 但不进响应（SECURITY 红线 7：错误响应不泄露内部信息）。包内各端点的
// 查询/写库失败兜底统一走它。
func (s *Server) internalErr(w http.ResponseWriter, what string, err error) {
	s.logger.Error(what+"失败", "err", err)
	writeErr(w, http.StatusInternalServerError, codeInternal, "内部错误")
}

// isSQLiteConstraint 报告 err 是否为 modernc SQLite 驱动返回的指定约束类
// 错误：errors.As 到驱动官方错误类型 sqlite.Error 后按 Code()（SQLite
// 结果码）判定，约束码直接引用驱动自带 C 常量表导出的 SQLITE_CONSTRAINT_*
// （modernc.org/sqlite/lib），禁止手写魔数码。本 helper 是本包约束冲突
// 判定的单一来源（libraries.go 的 UNIQUE 冲突判定）——文本是驱动的展示层
// 产物、随版本可变，错误码才是稳定契约。
func isSQLiteConstraint(err error, code int) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == code
}

// 本包判定的约束码（SQLite 官方扩展结果码，值由 modernc.org/sqlite/lib
// 常量表单一来源保证）。
const (
	// sqliteCodeConstraintUnique：UNIQUE 索引冲突（如 libraries.root_path）。
	// 边界记档（2026-10-04 审查）：INTEGER PRIMARY KEY 冲突返回的是
	// SQLITE_CONSTRAINT_PRIMARYKEY(1555) 而非本码 2067（错误文本同为
	// "UNIQUE constraint failed"，旧文本匹配反而两者都兜得住）——未来对
	// 主键表判 409 时须并判 1555；本仓现有判定点均为 TEXT UNIQUE 列，不受影响。
	sqliteCodeConstraintUnique = sqlite3.SQLITE_CONSTRAINT_UNIQUE
)

// notImplemented 机制（M1 未接线端点统一 501 + NOT_IMPLEMENTED）已随
// openapi 全部端点接线完毕而移除；如未来新增未接线端点，从 git 历史恢复
// 此函数并在 stubs.go 挂占位方法（语义说明见 stubs.go 注释）。

// decodeJSON 读取限制大小后的 JSON body。返回 false 时响应已写完。
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeJSONWithLimit(w, r, v, maxJSONBody)
}

// requireJSONContentType 校验请求体 Content-Type 必须为 application/json
// （charset 等参数由 mime.ParseMediaType 允许并忽略）。
//
// 为什么必须显式校验（2026-10-17 加固，SECURITY「请求体滥用/鉴权」）：
// 浏览器跨站的"简单请求"（fetch mode:'no-cors' + text/plain 等 safelisted
// Content-Type）不需要 CORS preflight 即可打到内网地址；本服务无 CORS 输出、
// 但这是"读响应"的门禁，不拦"发请求"。若解码不校验 Content-Type，任意网页
// 就能向免鉴权的 POST /auth/setup 投递 JSON 抢注管理员密码（未初始化窗口内
// 的锁定 DoS），也能持续消耗 auth 限速配额。强制 application/json 后，跨域
// 请求会触发 preflight 并被无 CORS 的服务端拒绝，非浏览器客户端（SDK）本就
// 声明 application/json，零行为变化。
func requireJSONContentType(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeErr(w, http.StatusBadRequest, codeInvalidBody,
			"请求体必须为 application/json")
		return false
	}
	return true
}

// decodeJSONWithLimit per-route 上限版本；普通端点统一经 decodeJSON 走 maxJSONBody 红线。
// 超限返回 413 TOO_LARGE（区别于格式错误的 400）；Content-Type 非
// application/json → 400 INVALID_BODY（跨站简单请求防线，见
// requireJSONContentType 注释）。
func decodeJSONWithLimit(w http.ResponseWriter, r *http.Request, v any, maxBytes int64) bool {
	if !requireJSONContentType(w, r) {
		return false
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes)).Decode(v)
	if err == nil {
		return true
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		writeErr(w, http.StatusRequestEntityTooLarge, codeTooLarge,
			fmt.Sprintf("请求体超过 %d MB 上限", maxBytes>>20))
		return false
	}
	writeErr(w, http.StatusBadRequest, codeInvalidBody, "请求体不是合法 JSON")
	return false
}
