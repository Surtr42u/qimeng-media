// prefs.go：推荐偏好读写端点（ADR-0060 v2 三模式 + 旧 9 字段过渡兼容）。
//
// 存储：kv_settings 表（migrations/0003），键 recommend_prefs，持久化精简 JSON
// `{"mode":"smart"|"focused"|"explore"}`。读取存量旧 9 字段 JSON 或旧客户端
// 仅提交 9 权重时平滑映射至最接近模式；GET 同时回显 mode 与对应模式代表性
// 已弃用数值，确保新客户端只读 mode、旧客户端反序列化不崩。
package httpapi

import (
	"encoding/json"
	"net/http"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/recommend"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// settingKeyRecommendPrefs 是推荐偏好在 kv_settings 表的键名。
const settingKeyRecommendPrefs = "recommend_prefs"

// clampWeightRange 旧 9 字段过渡映射时的权值上限 [0, 1]。
const clampWeightRange = 1.0

// GetApiV1RecommendationsPrefs 读取推荐偏好：返回生效 mode，并附带该模式代表性的
// 已弃用 9 权重数值以兼容过渡期旧客户端。
func (s *Server) GetApiV1RecommendationsPrefs(w http.ResponseWriter, r *http.Request) {
	mode := recommend.ResolveMode(s.recommendPrefsFromSettings(r.Context()))
	wgt := recommend.WeightsForMode(mode)
	genMode := gen.RecommendMode(mode)
	writeJSON(w, http.StatusOK, gen.RecommendPrefs{
		Mode:          &genMode,
		TagRelevance:  ptr(wgt.TagRelevance),
		TagCollection: ptr(wgt.TagCollection),
		Engagement:    ptr(wgt.Engagement),
		Recency:       ptr(wgt.Recency),
		LikeScore:     ptr(wgt.LikeScore),
		Discovery:     ptr(wgt.Discovery),
		Freshness:     ptr(wgt.Freshness),
		BrowseDepth:   ptr(wgt.BrowseDepth),
		MaxRandom:     ptr(wgt.MaxRandom),
	})
}

// PutApiV1RecommendationsPrefs 更新推荐偏好：
//   - 若请求含 mode，强校验合法性（非法返回 400 INVALID_PARAM）并持久化 `{"mode":"..."}`；
//   - 若旧客户端未传 mode 仅提交 9 权重，平滑映射至最接近的模式并持久化 `{"mode":"..."}`。
func (s *Server) PutApiV1RecommendationsPrefs(w http.ResponseWriter, r *http.Request) {
	var body gen.RecommendPrefs
	if !decodeJSON(w, r, &body) {
		return
	}
	var targetMode recommend.Mode
	if body.Mode != nil {
		if !body.Mode.Valid() {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "mode 取值不合法（仅支持 smart/focused/explore）")
			return
		}
		targetMode = recommend.Mode(*body.Mode)
	} else {
		clampPrefs(&body)
		targetMode = recommend.MapLegacyWeightsToMode(*weightsFromPrefs(&body))
	}

	genMode := gen.RecommendMode(targetMode)
	raw, err := json.Marshal(gen.RecommendPrefs{Mode: &genMode})
	if err != nil {
		s.internalErr(w, "序列化推荐偏好", err)
		return
	}
	if err := s.q.UpsertSetting(r.Context(), db.UpsertSettingParams{
		Key:       settingKeyRecommendPrefs,
		Value:     string(raw),
		UpdatedAt: store.FormatTimestamp(s.now()),
	}); err != nil {
		s.internalErr(w, "保存推荐偏好", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// clampPrefs 把全部非 nil 权值钳制到 [0,1]（供旧 9 字段兼容映射使用）。
func clampPrefs(p *gen.RecommendPrefs) {
	clamp := func(v **float64) {
		if *v == nil {
			return
		}
		if **v < 0 {
			**v = 0
		} else if **v > clampWeightRange {
			**v = clampWeightRange
		}
	}
	clamp(&p.TagRelevance)
	clamp(&p.TagCollection)
	clamp(&p.Engagement)
	clamp(&p.Recency)
	clamp(&p.LikeScore)
	clamp(&p.Discovery)
	clamp(&p.Freshness)
	clamp(&p.BrowseDepth)
	clamp(&p.MaxRandom)
}
