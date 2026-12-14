package httpapi

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/eventstats"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// PostApiV1EventsView 上报浏览事件（薄适配：事务与重映射/去重/物化编排在 eventstats.RecordViewEvent）。
// 全部 202 出口统一返回 EventsViewAccepted.outcome（ok / remapped / unmatched），
// 保持 DOMAIN_RULES §5、ADR-0005 与 ADR-0037 既有协议与日志语义不变。
func (s *Server) PostApiV1EventsView(w http.ResponseWriter, r *http.Request) {
	var req gen.PostApiV1EventsViewJSONRequestBody
	if !decodeJSON(w, r, &req) {
		return
	}
	var seconds *int64
	if req.Seconds != nil {
		v := int64(*req.Seconds)
		seconds = &v
	}
	var clientEventID string
	if req.ClientEventId != uuid.Nil {
		clientEventID = req.ClientEventId.String()
	}
	res, err := eventstats.RecordViewEvent(r.Context(), s.conn, s.q, eventstats.ViewEventInput{
		AssetID:       req.AssetId.String(),
		Kind:          string(req.Kind),
		SessionID:     req.SessionId,
		StartedAt:     req.StartedAt,
		Seconds:       seconds,
		ClientEventID: clientEventID,
		FileName:      stringValue(req.FileName),
		RelPath:       stringValue(req.RelPath),
	})
	if err != nil {
		s.internalErr(w, "记录浏览事件", err)
		return
	}
	switch res.Outcome {
	case eventstats.OutcomeUnmatched:
		slog.Warn("浏览事件未计入统计：资产不存在或未匹配到本库（事件入库、统计跳过）",
			"assetId", req.AssetId.String(), "fileName", stringValue(req.FileName),
			"kind", string(req.Kind))
		writeViewAccepted(w, gen.Unmatched)
	case eventstats.OutcomeRemapped:
		slog.Info("浏览事件兜底重映射", "assetId", req.AssetId.String(),
			"fileName", stringValue(req.FileName), "localAssetId", res.LocalAssetID)
		writeViewAccepted(w, gen.Remapped)
	default:
		writeViewAccepted(w, gen.Ok)
	}
}

// writeViewAccepted 写浏览事件受理响应（202 + EventsViewAccepted body，
// ADR-0037）：所有 202 出口统一带 outcome，旧客户端忽略响应体、行为不变。
func writeViewAccepted(w http.ResponseWriter, outcome gen.EventsViewAcceptedOutcome) {
	writeJSON(w, http.StatusAccepted, gen.EventsViewAccepted{Outcome: &outcome})
}

// stringValue 解引用可空字符串（slog 字段用；nil → 空串，避免 nil 解引用）。
func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// PutApiV1AssetsAssetIdLike 点赞（toggle）。
//
// DOMAIN_RULES §5：每资产每日可赞一次、次日重置（day 是本地日历日），
// likeCount 为累计值。openapi 语义是 toggle——当日已赞时本次请求即
// "取消今日赞"（删除当日行，累计数相应回退）；当日未赞则记录一次。
// 「每资产每日一次」由 (asset_id, day) 主键兜底，并发双击不会翻倍。
// 写成功（含竞态输家的幂等吸收）后广播 like.changed（ADR-0029），不发
// library.changed、不动修订号（ADR-0026 语义边界，见下方发布点注释）。
func (s *Server) PutApiV1AssetsAssetIdLike(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	if _, err := s.q.GetAsset(r.Context(), assetID.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
			return
		}
		s.internalErr(w, "查询资产", err)
		return
	}
	day := store.FormatDay(s.now())
	liked, err := s.q.HasLikedOnDay(r.Context(), db.HasLikedOnDayParams{
		AssetID: assetID.String(), Day: day,
	})
	if err != nil {
		s.internalErr(w, "查询当日点赞", err)
		return
	}
	if liked > 0 {
		// 取消今日赞（toggle 的另一半）
		if _, err := s.q.RemoveLikeOnDay(r.Context(), db.RemoveLikeOnDayParams{
			AssetID: assetID.String(), Day: day,
		}); err != nil {
			s.internalErr(w, "取消点赞", err)
			return
		}
	} else if _, err := s.q.AddLikeOnDayIdempotent(r.Context(), db.AddLikeOnDayIdempotentParams{
		AssetID: assetID.String(), Day: day, CreatedAt: store.FormatTimestamp(s.now()),
	}); err != nil {
		s.internalErr(w, "点赞", err)
		return
	}
	// R10（审计 2026-09-20）：AddLikeOnDayIdempotent 的 0 行返回值无需在此
	// 分支——它对应「并发双击竞态输家」（双方都通过 HasLikedOnDay=0 后，
	// 输家撞 (asset_id, day) 主键被静默吸收）。旧行为此处 500；现在输家
	// 自然落到下方统一响应：liked 变量来自写前读=0，LikedToday=liked==0
	// 恰为 true，likeCount 重新计数即含竞态赢家的那一行。
	// likeCount 是推荐打分输入（§1.1 likeScore），点赞/取消后推荐缓存失效
	s.invalidateRecommendCache()
	// 点赞/取消只改行为数据、不改资产集合：广播 like.changed 让其它端即时
	// 刷新（ADR-0029，跨端数据新鲜度收敛第一半）。刻意不发 library.changed
	// ——修订号订阅只挂在该事件上，由此保证 favorite/like 永不 bump 修订号
	//（ADR-0026 语义边界：revision 只保证资产集合面）。发布失败不改变本
	// 请求的成功语义：丢事件的最坏后果回到各端 TTL 兜底重拉（弱失败方向）。
	if err := s.bus.Publish(events.Event{
		Topic:   events.TopicLikeChanged,
		Payload: events.EngagementChangedEvent{AssetID: assetID.String()},
	}); err != nil {
		s.logger.Warn("广播 like.changed 失败", "err", err)
	}
	count, err := s.q.CountAssetLikes(r.Context(), assetID.String())
	if err != nil {
		s.internalErr(w, "统计点赞数", err)
		return
	}
	state := gen.LikeState{LikedToday: ptr(liked == 0), LikeCount: ptr(int(count))}
	writeJSON(w, http.StatusOK, state)
}

// PutApiV1AssetsAssetIdFavorite 设置/取消收藏（布尔标记，DOMAIN_RULES §7）。
// 写成功（含重复收藏的幂等 no-op）后广播 favorite.changed（ADR-0029），
// 不发 library.changed、不动修订号（ADR-0026 语义边界，见下方发布点注释）。
func (s *Server) PutApiV1AssetsAssetIdFavorite(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	var req gen.PutApiV1AssetsAssetIdFavoriteJSONRequestBody
	if !decodeJSON(w, r, &req) {
		return
	}
	if _, err := s.q.GetAsset(r.Context(), assetID.String()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
			return
		}
		s.internalErr(w, "查询资产", err)
		return
	}
	if req.Favorite {
		// ON CONFLICT DO NOTHING：重复收藏幂等
		if _, err := s.q.AddFavorite(r.Context(), db.AddFavoriteParams{
			AssetID: assetID.String(), CreatedAt: store.FormatTimestamp(s.now()),
		}); err != nil {
			s.internalErr(w, "收藏", err)
			return
		}
	} else if _, err := s.q.RemoveFavorite(r.Context(), assetID.String()); err != nil {
		s.internalErr(w, "取消收藏", err)
		return
	}
	// is_favorite 是推荐输入行字段（recommend.sql），收藏变更后推荐缓存失效
	s.invalidateRecommendCache()
	// 收藏/取消广播 favorite.changed（与 like.changed 同构，ADR-0029）：
	// 只带资产 id 的变更信号，不发 library.changed、不动修订号（理由同上）；
	// 重复收藏的幂等 no-op（ON CONFLICT 0 行）也照发——消费方多刷一次幂等
	// 无害，省掉行数判定让发布点与写成功点一一对应更可审计。
	if err := s.bus.Publish(events.Event{
		Topic:   events.TopicFavoriteChanged,
		Payload: events.EngagementChangedEvent{AssetID: assetID.String()},
	}); err != nil {
		s.logger.Warn("广播 favorite.changed 失败", "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
}
