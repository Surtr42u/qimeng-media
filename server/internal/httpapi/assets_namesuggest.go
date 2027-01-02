// assets_namesuggest.go：作品名序号联想端点（GET /assets/name-suggestions，
// ADR-0024 修订）。核心匹配与序号推进是 filing 包纯函数
// （SuggestSeriesNames，表驱动测试锁定），本文件只做 HTTP 接线、参数校验
// 与文件名取数（ADR-0019：编排不堆 httpapi 的同款分工）。
package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/sourcematcher"
)

// GetApiV1AssetsNameSuggestions 作品名序号联想（上传暂存作品名输入框）：
// 该库现存文件名按规范化前缀命中命名族，各族按既有编号风格强制优先返回
// 「最小未占用空号」（无空号时取最大序号 +1）的建议基名（不含扩展名，客户端
// 拼接锁定扩展名）。libraryId 必填（空 400、库不存在 404）；q 规范化后为
// 空或无命中 → 200 空列表。cos 库同样可用：文件名联想服务的是上传通道，
// 与作者挂靠的 normal-only 能力边界无关。
//
// 取数口径：只投影该库全部 file_name，不装载扫描对账所需的整行资产。
// 不做 SQL 粗过滤的理由：联想匹配是「去扩展名 + 空白折叠 + 移除空白前缀 +
// ASCII 大小写不敏感」，LIKE 无法表达（空白折叠与「少空格吸附」让任何
// LIKE 模式既不可靠也无收益，粗滤后仍须在 Go 全量判定）。
func (s *Server) GetApiV1AssetsNameSuggestions(w http.ResponseWriter, r *http.Request, params gen.GetApiV1AssetsNameSuggestionsParams) {
	if strings.TrimSpace(params.LibraryId) == "" {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "libraryId 必填")
		return
	}
	rq := s.readQueries()
	lib, err := rq.GetLibrary(r.Context(), params.LibraryId)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "库不存在")
		return
	}
	if err != nil {
		s.internalErr(w, "查询库", err)
		return
	}
	names, err := rq.ListFileNamesForSuggestions(r.Context(), lib.ID)
	if err != nil {
		s.internalErr(w, "载入库文件名", err)
		return
	}
	related := sourcematcher.FindBuiltinRelatedTerms(params.Q)
	extraTerms := append([]string{}, related.CharacterAliases...)
	extraTerms = append(extraTerms, related.SourceVariants...)

	writeJSON(w, http.StatusOK, gen.NameSuggestions{
		Suggestions: filing.SuggestSeriesNames(names, params.Q, extraTerms...),
	})
}
