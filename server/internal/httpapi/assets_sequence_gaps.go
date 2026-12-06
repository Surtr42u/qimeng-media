// assets_sequence_gaps.go：同作品/角色/目录编号序列与缺号分析端点
// （GET /api/v1/assets/sequence-gaps，Phase 5 D-18 / D-19）。
//
// 纯编号解析与缺号计算归 internal/filing.AnalyzeSequenceGaps；视频外挂字幕探测
// 严格沿用 internal/subtitle.Tracks（`<父>/5  字幕/<库文件夹名>/...`）。
package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

const (
	defaultSequenceGapItemLimit = 100
	maxSequenceGapItemLimit     = 200
	// maxSequenceGapScanRows 限制单次编号分析最多扫描行数，保持数据库查询有界。
	maxSequenceGapScanRows = 10000
)

// GetApiV1AssetsSequenceGaps 返回指定库（及可选出处/角色/目录/类型筛选）的编号序列与缺号。
func (s *Server) GetApiV1AssetsSequenceGaps(w http.ResponseWriter, r *http.Request, params gen.GetApiV1AssetsSequenceGapsParams) {
	if strings.TrimSpace(params.LibraryId) == "" {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "libraryId 必填")
		return
	}
	limit := defaultSequenceGapItemLimit
	if params.Limit != nil {
		if *params.Limit < 1 || *params.Limit > maxSequenceGapItemLimit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "limit 须在 1..200 之间")
			return
		}
		limit = *params.Limit
	}
	dir, ok := normalizeDirectoryParam(w, params.Directory)
	if !ok {
		return
	}
	lib, err := s.q.GetLibrary(r.Context(), params.LibraryId)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "库不存在")
		return
	}
	if err != nil {
		s.internalErr(w, "查询库", err)
		return
	}

	qParams := db.ListAssetsForSequenceGapsParams{
		LibraryID: lib.ID,
		RowLimit:  maxSequenceGapScanRows,
	}
	if params.Source != nil {
		qParams.Source = nullStr(strings.TrimSpace(*params.Source))
	}
	if params.Character != nil {
		qParams.Character = nullStr(strings.TrimSpace(*params.Character))
	}
	if params.MediaType != nil {
		qParams.MediaType = nullStr(string(*params.MediaType))
	}
	if dir != nil {
		qParams.Directory = sql.NullString{String: *dir, Valid: true}
	}

	rows, err := s.q.ListAssetsForSequenceGaps(r.Context(), qParams)
	if err != nil {
		s.internalErr(w, "查询编号序列资产", err)
		return
	}
	inputs := make([]filing.SequenceFileInput, 0, len(rows))
	for _, row := range rows {
		inputs = append(inputs, filing.SequenceFileInput{
			AssetID:   row.AssetID,
			FileName:  row.FileName,
			RelPath:   row.RelPath,
			MediaType: row.MediaType,
		})
	}
	analysis := filing.AnalyzeSequenceGaps(inputs, limit)
	items := make([]gen.SequenceGapEntry, 0, len(analysis.Items))
	for _, item := range analysis.Items {
		subCount, subLangs := s.sequenceItemSubtitles(lib.RootPath, item)
		items = append(items, gen.SequenceGapEntry{
			AssetId:        item.AssetID,
			FileName:       item.FileName,
			RelPath:        item.RelPath,
			MediaType:      gen.MediaType(item.MediaType),
			SequenceNumber: item.SequenceNumber,
			PageNumber:     item.PageNumber,
			SubtitleCount:  subCount,
			SubtitleLangs:  subLangs,
		})
	}
	writeJSON(w, http.StatusOK, gen.SequenceGapsResponse{
		LibraryId:     lib.ID,
		Existing:      analysis.Existing,
		Gaps:          analysis.Gaps,
		GapsTruncated: analysis.GapsTruncated,
		Next:          analysis.Next,
		TotalScanned:  analysis.TotalScanned,
		Items:         items,
	})
}

func (s *Server) sequenceItemSubtitles(libraryRoot string, item filing.SequenceFileParsed) (int, []string) {
	if item.MediaType != scanner.MediaTypeVideo {
		return 0, []string{}
	}
	abs := filepath.Join(libraryRoot, filepath.FromSlash(item.RelPath))
	tracks, err := subtitle.Tracks(libraryRoot, abs)
	if err != nil {
		s.logger.Warn("序列分析探测外挂字幕失败", "assetId", item.AssetID, "err", err)
		return 0, []string{}
	}
	if len(tracks) == 0 {
		return 0, []string{}
	}
	langs := make([]string, 0, len(tracks))
	for _, t := range tracks {
		langs = append(langs, t.Lang)
	}
	return len(tracks), langs
}
