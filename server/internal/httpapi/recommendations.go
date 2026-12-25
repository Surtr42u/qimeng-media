// recommendations.go：推荐流协议适配；输入/顺序快照/分页装载由 recommendfeed 编排。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/recommend"
	"qimeng-media/server/internal/recommendfeed"
	"qimeng-media/server/internal/store"
)

// GetApiV1Recommendations 推荐流：动态自适应推荐 v2 + 同分桶打散 +
// 滑动窗口防连刷 + 视频图片混合（参数语义见 openapi：seed 0=基础序 / >0=刷新打散）。
func (s *Server) GetApiV1Recommendations(w http.ResponseWriter, r *http.Request, params gen.GetApiV1RecommendationsParams) {
	limit, ok := resolvePageLimit(w, params.Limit)
	if !ok {
		return
	}
	offset, ok := resolvePageOffset(w, params.Offset)
	if !ok {
		return
	}
	seed := 0
	if params.Seed != nil {
		seed = int(*params.Seed)
	}
	mediaType := sql.NullString{}
	if params.MediaType != nil {
		mediaType = sql.NullString{String: string(*params.MediaType), Valid: true}
	}
	// COS 推荐模式（协议 cosOnly，ADR-0060 100% 物理隔离）：恒传 0/1——
	// recommend.sql 的双分支谓词依赖两值逻辑，NULL 会让两侧分支同时不成立、
	// 整库被排除。
	cosOnly := int64(0)
	if params.CosOnly != nil && *params.CosOnly {
		cosOnly = 1
	}

	// 当日展示计数的"日"（本地时区日界，0001「日」字段约定）；
	// 一次调用内统一一个日界，跨零点请求不漂移。
	day := store.FormatDay(s.now())

	// 推荐偏好快照：无论命中缓存与否都要装载——模式变化即换键（缓存键维度）。
	prefs := s.recommendPrefsFromSettings(r.Context())

	// 共用顺序快照，页摘要现读；只有返回给客户端的资产写展示计数。
	body, ids, next, err := s.computeRecommendPage(r.Context(), day, seed, mediaType, cosOnly, offset, limit, prefs)
	if err != nil {
		s.internalErr(w, "推荐流计算失败", err)
		return
	}
	recommendfeed.RecordDailyShown(r.Context(), s.conn, s.q, s.logger, ids, day)
	writeNextOffset(w, next)
	writeJSON(w, http.StatusOK, body)
}

// computeRecommendPage 仅调用推荐编排并适配协议；当前页元数据不缓存。
// 顺序快照不含分页窗口，连续页共享输入装载和评分，展示计数仍由请求收尾写入。
func (s *Server) computeRecommendPage(ctx context.Context, day string, seed int, mediaType sql.NullString, cosOnly int64, offset, limit int, prefs *recommend.Weights) ([]gen.AssetSummary, []string, *int, error) {
	rows, next, err := s.recommendCache.order.LoadPage(ctx, s.q, recommendfeed.Key{
		Revision: s.recommendCache.revision(), Day: day, Seed: seed,
		MediaType: mediaType.String, CosOnly: cosOnly == 1, Prefs: recommendPrefsFingerprint(prefs),
	}, prefs, s.now(), offset, limit)
	if err != nil {
		return nil, nil, nil, err
	}
	out := make([]gen.AssetSummary, 0, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		item := buildSummary(s, row.AssetID, row.FileName, row.MediaType,
			row.SizeBytes, row.Mtime, row.CreatedAt, row.Source, row.IsFavorite, row.LikeCount, nil, nil)
		if row.DurationMs.Valid {
			item.DurationMs = ptr(row.DurationMs.Int64)
		}
		out = append(out, item)
		ids = append(ids, row.AssetID)
	}
	s.fillListAuthorNames(ctx, out)
	s.fillListCosWork(ctx, out)
	return out, ids, next, nil
}

// recommendPrefsFromSettings 从 KV 设置装载用户推荐偏好；无记录或解析失败返回 nil
// （nil = 算法使用默认 smart 模式）。平滑兼容存量旧 9 字段 JSON，绝不报错 500。
func (s *Server) recommendPrefsFromSettings(ctx context.Context) *recommend.Weights {
	raw, err := s.q.GetSetting(ctx, settingKeyRecommendPrefs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		s.logger.Warn("读取推荐偏好失败，使用默认智能推荐模式", "err", err)
		return nil
	}
	var stored gen.RecommendPrefs
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		s.logger.Warn("推荐偏好 JSON 解析失败，使用默认智能推荐模式", "err", err)
		return nil
	}
	mode := resolveStoredRecommendMode(&stored)
	w := recommend.WeightsForMode(mode)
	return &w
}

// resolveStoredRecommendMode 从已反序列化的 RecommendPrefs 解析 v2 模式：
// 若存在合法 mode 直接采用；否则把存量 9 字段平滑映射到最接近的模式。
func resolveStoredRecommendMode(p *gen.RecommendPrefs) recommend.Mode {
	if p == nil {
		return recommend.DefaultMode()
	}
	if p.Mode != nil && p.Mode.Valid() {
		return recommend.Mode(*p.Mode)
	}
	return recommend.MapLegacyWeightsToMode(*weightsFromPrefs(p))
}

// weightsFromPrefs 把旧 9 字段偏好翻译为 recommend.Weights（nil 字段回落默认值）。
func weightsFromPrefs(p *gen.RecommendPrefs) *recommend.Weights {
	base := recommend.DefaultWeights()
	w := recommend.Weights{
		TagRelevance:  paramOr(base.TagRelevance, p.TagRelevance),
		TagCollection: paramOr(base.TagCollection, p.TagCollection),
		Engagement:    paramOr(base.Engagement, p.Engagement),
		Recency:       paramOr(base.Recency, p.Recency),
		LikeScore:     paramOr(base.LikeScore, p.LikeScore),
		Discovery:     paramOr(base.Discovery, p.Discovery),
		Freshness:     paramOr(base.Freshness, p.Freshness),
		BrowseDepth:   paramOr(base.BrowseDepth, p.BrowseDepth),
		MaxRandom:     paramOr(base.MaxRandom, p.MaxRandom),
	}
	return &w
}

// paramOr 字段级回落：nil 用默认，否则取 *float64。
func paramOr(def float64, v *float64) float64 {
	if v == nil {
		return def
	}
	return *v
}

// recommendPrefsFingerprint 推荐偏好的缓存键指纹：v2 直接使用生效模式名
// （smart / focused / explore），确保 nil 与默认 smart 共享同一快照键。
func recommendPrefsFingerprint(w *recommend.Weights) string {
	return string(recommend.ResolveMode(w))
}
