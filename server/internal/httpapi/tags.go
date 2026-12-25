// tags.go：双域内置层级标签池、资产标签绑定（替换式/单解绑）与时间轴标签端点。
// 领域语义见 docs/DOMAIN_RULES §7 与 ADR-0060：video/image 双池独立、3 级层级树、
// 隐标签、删父 3 策略、写时补祖先、删父联删子孙；核心事务逻辑下沉 mediawrite。
package httpapi

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func genTag(id, scope, name string, parentID sql.NullString, hidden int64, fileCount int) gen.Tag {
	sc := gen.TagScope(scope)
	hid := hidden != 0
	fc := fileCount
	out := gen.Tag{
		Id:        &id,
		Scope:     &sc,
		Name:      &name,
		Hidden:    &hid,
		FileCount: &fc,
	}
	if parentID.Valid && parentID.String != "" {
		pid := parentID.String
		out.ParentId = &pid
	}
	return out
}

// GetApiV1Tags 标签池（支持可选 scope 过滤与 includeHidden 开关，返回完整层级字段与关联数）。
func (s *Server) GetApiV1Tags(w http.ResponseWriter, r *http.Request, params gen.GetApiV1TagsParams) {
	var scopeParam any = sql.NullString{}
	if params.Scope != nil {
		if !params.Scope.Valid() {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "scope 只允许 video 或 image")
			return
		}
		scopeParam = sql.NullString{String: string(*params.Scope), Valid: true}
	}
	var includeHidden int64
	if params.IncludeHidden != nil && *params.IncludeHidden {
		includeHidden = 1
	}
	rows, err := s.q.ListTagsScoped(r.Context(), db.ListTagsScopedParams{
		Scope:         scopeParam,
		IncludeHidden: includeHidden,
	})
	if err != nil {
		s.internalErr(w, "查询标签池", err)
		return
	}
	items := make([]gen.Tag, 0, len(rows))
	for _, t := range rows {
		items = append(items, genTag(t.ID, t.Scope, t.Name, t.ParentID, t.Hidden, int(t.FileCount)))
	}
	writeJSON(w, http.StatusOK, items)
}

// PostApiV1Tags 新建标签（缺省 scope=video；同 scope 重名 409，跨池/深度超限 400）。
func (s *Server) PostApiV1Tags(w http.ResponseWriter, r *http.Request) {
	var req gen.CreateTagRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	scope := mediawrite.TagScopeVideo
	if req.Scope != nil {
		if !req.Scope.Valid() {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "scope 只允许 video 或 image")
			return
		}
		scope = string(*req.Scope)
	}
	hidden := req.Hidden != nil && *req.Hidden

	created, err := s.writes.CreateTag(r.Context(), mediawrite.CreateTagInput{
		Name:     req.Name,
		Scope:    scope,
		ParentID: req.ParentId,
		Hidden:   hidden,
	})
	if err != nil {
		var valErr *mediawrite.TagValidationError
		switch {
		case errors.Is(err, mediawrite.ErrTagExists):
			writeErr(w, http.StatusConflict, codeTagExists, "同作用域下同名标签已存在")
		case errors.As(err, &valErr):
			writeErr(w, http.StatusBadRequest, codeInvalidParam, valErr.Message)
		default:
			s.internalErr(w, "创建标签", err)
		}
		return
	}
	s.publishLibraryChanged()
	writeJSON(w, http.StatusCreated, genTag(created.ID, created.Scope, created.Name, created.ParentID, created.Hidden, 0))
}

// PatchApiV1TagsTagId 更新标签（改名、调父/升级顶级、切换隐标签；先做原始 JSON key 探测消除省略与 null 歧义）。
func (s *Server) PatchApiV1TagsTagId(w http.ResponseWriter, r *http.Request, tagID string) {
	in, ok := decodeUpdateTagInput(w, r, tagID)
	if !ok {
		return
	}
	res, err := s.writes.UpdateTag(r.Context(), in)
	if err != nil {
		var valErr *mediawrite.TagValidationError
		switch {
		case errors.Is(err, mediawrite.ErrTagNotFound):
			writeErr(w, http.StatusNotFound, codeNotFound, "标签不存在")
		case errors.Is(err, mediawrite.ErrTagExists):
			writeErr(w, http.StatusConflict, codeTagExists, "同作用域下同名标签已存在")
		case errors.As(err, &valErr):
			writeErr(w, http.StatusBadRequest, codeInvalidParam, valErr.Message)
		default:
			s.internalErr(w, "更新标签", err)
		}
		return
	}
	s.publishLibraryChanged()
	t := res.Tag
	writeJSON(w, http.StatusOK, genTag(t.ID, t.Scope, t.Name, t.ParentID, t.Hidden, res.FileCount))
}

// decodeUpdateTagInput 解析 PATCH /api/v1/tags/{tagId} 的原始 JSON 字段，
// 精确区分未传 parentId、显式 JSON "parentId": null 与 clearParent: true（clearParent 优先）。
func decodeUpdateTagInput(w http.ResponseWriter, r *http.Request, tagID string) (mediawrite.UpdateTagInput, bool) {
	var raw map[string]json.RawMessage
	if !decodeJSON(w, r, &raw) {
		return mediawrite.UpdateTagInput{}, false
	}
	if raw == nil {
		writeErr(w, http.StatusBadRequest, codeInvalidBody, "请求体必须为 JSON 对象")
		return mediawrite.UpdateTagInput{}, false
	}

	in := mediawrite.UpdateTagInput{TagID: tagID}
	if v, ok := raw["name"]; ok {
		var name *string
		if err := json.Unmarshal(v, &name); err != nil || name == nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "name 必须为非空字符串")
			return mediawrite.UpdateTagInput{}, false
		}
		in.Name = name
	}

	var clearParent bool
	if v, ok := raw["clearParent"]; ok {
		var cp *bool
		if err := json.Unmarshal(v, &cp); err != nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "clearParent 必须为布尔值")
			return mediawrite.UpdateTagInput{}, false
		}
		if cp != nil {
			clearParent = *cp
		}
	}

	if v, ok := raw["parentId"]; ok {
		in.HasParentChange = true
		if strings.TrimSpace(string(v)) != "null" {
			var pid string
			if err := json.Unmarshal(v, &pid); err != nil {
				writeErr(w, http.StatusBadRequest, codeInvalidParam, "parentId 必须为字符串或 null")
				return mediawrite.UpdateTagInput{}, false
			}
			in.NewParentID = &pid
		}
	}
	if clearParent {
		in.HasParentChange = true
		in.NewParentID = nil
	}

	if v, ok := raw["hidden"]; ok {
		var hid *bool
		if err := json.Unmarshal(v, &hid); err != nil || hid == nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "hidden 必须为布尔值")
			return mediawrite.UpdateTagInput{}, false
		}
		in.Hidden = hid
	}
	return in, true
}

// DeleteApiV1TagsTagId 删除标签（含子标签且未指定 childPolicy 返回 409 TAG_HAS_CHILDREN；
// promote 升级子标签；cascade 连同全部子孙删除并刷新受影响资产 tag_set_updated_at）。
func (s *Server) DeleteApiV1TagsTagId(w http.ResponseWriter, r *http.Request, tagID string, params gen.DeleteApiV1TagsTagIdParams) {
	policy := ""
	if params.ChildPolicy != nil {
		if !params.ChildPolicy.Valid() {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "childPolicy 只允许 promote 或 cascade")
			return
		}
		policy = string(*params.ChildPolicy)
	}
	if err := s.writes.DeleteTag(r.Context(), tagID, policy); err != nil {
		var (
			valErr      *mediawrite.TagValidationError
			hasChildren *mediawrite.TagHasChildrenError
		)
		switch {
		case errors.Is(err, mediawrite.ErrTagNotFound):
			writeErr(w, http.StatusNotFound, codeNotFound, "标签不存在")
		case errors.As(err, &valErr):
			writeErr(w, http.StatusBadRequest, codeInvalidParam, valErr.Message)
		case errors.As(err, &hasChildren):
			writeErrWithDetails(w, http.StatusConflict, codeTagHasChildren,
				"目标标签包含子标签，请指定 childPolicy（promote/cascade）或改为隐标签",
				map[string]any{
					"childCount":         hasChildren.ChildCount,
					"directChildCount":   hasChildren.DirectChildCount,
					"affectedAssetCount": hasChildren.AffectedAssetCount,
				})
		default:
			s.internalErr(w, "删除标签", err)
		}
		return
	}
	s.publishLibraryChanged()
	w.WriteHeader(http.StatusNoContent)
}

// PutApiV1AssetsAssetIdTags 替换资产标签集合（薄适配：作用域校验、写时补祖先与事务替换在 mediawrite.ReplaceAssetTags）。
func (s *Server) PutApiV1AssetsAssetIdTags(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	var req struct {
		TagIds []string `json:"tagIds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.writes.ReplaceAssetTags(r.Context(), assetID.String(), req.TagIds); err != nil {
		var (
			tagNotFound *mediawrite.TagNotFoundError
			valErr      *mediawrite.TagValidationError
		)
		switch {
		case errors.Is(err, mediawrite.ErrAssetNotFound):
			writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
		case errors.As(err, &tagNotFound):
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "标签不存在: "+tagNotFound.TagID)
		case errors.As(err, &valErr):
			writeErr(w, http.StatusBadRequest, codeInvalidParam, valErr.Message)
		default:
			s.internalErr(w, "替换资产标签", err)
		}
		return
	}
	s.publishLibraryChanged()
	w.WriteHeader(http.StatusNoContent)
}

// timelineTagColorRe 颜色协议形态（openapi pattern 同款）：hex 6 位。
var timelineTagColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// normalizeTimelineColor 校验并归一 color 入参（协议批 P2，DOMAIN_RULES §7）：
// nil/空串 → ""（不设置/清除，落库空串哨兵 = 响应省略字段）；合法 hex6 →
// 原值；非法 → 返回 false（调用方 400，防垃圾值入库）。
func normalizeTimelineColor(raw *string) (string, bool) {
	if raw == nil || *raw == "" {
		return "", true
	}
	if !timelineTagColorRe.MatchString(*raw) {
		return "", false
	}
	return *raw, true
}

// genTimelineTag db 行 → 协议对象：color 空串哨兵 → 字段省略
// （客户端自兜底，DOMAIN_RULES §7「缺省 = 服务端不给」）。
func genTimelineTag(t db.TimelineTag) gen.TimelineTag {
	id, name := t.ID, t.Name
	ms := t.TimeMillis
	out := gen.TimelineTag{Id: &id, TimeMillis: &ms, Name: &name}
	if t.Color != "" {
		c := t.Color
		out.Color = &c
	}
	return out
}

// GetApiV1AssetsAssetIdTimelineTags 时间轴标签列表（按时间点升序）。
func (s *Server) GetApiV1AssetsAssetIdTimelineTags(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	if err := s.ensureAsset(w, r, assetID.String()); err != nil {
		return // 响应已写
	}
	rows, err := s.q.ListTimelineTags(r.Context(), assetID.String())
	if err != nil {
		s.internalErr(w, "查询时间轴标签", err)
		return
	}
	items := make([]gen.TimelineTag, 0, len(rows))
	for _, t := range rows {
		items = append(items, genTimelineTag(t))
	}
	writeJSON(w, http.StatusOK, items)
}

// PostApiV1AssetsAssetIdTimelineTags 添加时间轴标签（color 可选）。
func (s *Server) PostApiV1AssetsAssetIdTimelineTags(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	var req struct {
		TimeMillis int64   `json:"timeMillis"`
		Name       string  `json:"name"`
		Color      *string `json:"color"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || req.TimeMillis < 0 {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "timeMillis 与 name 必填（时间点非负）")
		return
	}
	color, ok := normalizeTimelineColor(req.Color)
	if !ok {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "color 须为 hex 6 位（如 #d6336c）或空")
		return
	}
	if err := s.ensureAsset(w, r, assetID.String()); err != nil {
		return
	}
	t, err := s.q.InsertTimelineTag(r.Context(), db.InsertTimelineTagParams{
		ID:         uuid.NewString(),
		AssetID:    assetID.String(),
		TimeMillis: req.TimeMillis,
		Name:       name,
		Color:      color,
		CreatedAt:  store.FormatTimestamp(s.now()),
	})
	if err != nil {
		s.internalErr(w, "创建时间轴标签", err)
		return
	}
	writeJSON(w, http.StatusCreated, genTimelineTag(t))
}

// PutApiV1AssetsAssetIdTimelineTagsTagId 更新时间轴标签（协议批 P2 新增：
// 改名/改色/改时间点的入口）。全量替换语义：timeMillis/name 必填（校验同
// POST），color 省略或空串 = 清除颜色。tagId 不属于该资产或不存在 → 404。
func (s *Server) PutApiV1AssetsAssetIdTimelineTagsTagId(w http.ResponseWriter, r *http.Request, assetID gen.AssetId, tagID string) {
	var req struct {
		TimeMillis int64   `json:"timeMillis"`
		Name       string  `json:"name"`
		Color      *string `json:"color"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || req.TimeMillis < 0 {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "timeMillis 与 name 必填（时间点非负）")
		return
	}
	color, ok := normalizeTimelineColor(req.Color)
	if !ok {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "color 须为 hex 6 位（如 #d6336c）或空")
		return
	}
	if err := s.ensureAsset(w, r, assetID.String()); err != nil {
		return
	}
	t, err := s.q.UpdateTimelineTag(r.Context(), db.UpdateTimelineTagParams{
		TimeMillis: req.TimeMillis, Name: name, Color: color,
		ID: tagID, AssetID: assetID.String(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "时间轴标签不存在")
		return
	} else if err != nil {
		s.internalErr(w, "更新时间轴标签", err)
		return
	}
	writeJSON(w, http.StatusOK, genTimelineTag(t))
}

// DeleteApiV1AssetsAssetIdTagsTag 按资产作用域逐条解除单标签关联并联动解除其全部子孙标签
// （ADR-0060 删父联删子孙）；未涉及标签的 created_at 保持不动；幂等返回 204；
// 资产不存在或资产所属池无此标签名返回 404。
func (s *Server) DeleteApiV1AssetsAssetIdTagsTag(w http.ResponseWriter, r *http.Request, assetID gen.AssetId, tag string) {
	removed, err := s.writes.UnbindAssetTag(r.Context(), assetID.String(), tag)
	if err != nil {
		switch {
		case errors.Is(err, mediawrite.ErrAssetNotFound):
			writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
		case errors.Is(err, mediawrite.ErrTagNotFound):
			writeErr(w, http.StatusNotFound, codeNotFound, "标签不存在")
		default:
			s.internalErr(w, "解除标签关联", err)
		}
		return
	}
	if removed {
		s.publishLibraryChanged()
	}
	w.WriteHeader(http.StatusNoContent)
}

// DeleteApiV1AssetsAssetIdTimelineTagsTagId 删除时间轴标签（tagId 必须属于
// 该资产，SQL 双条件限定；影响行数 0 = 条目不存在 → 404）。
func (s *Server) DeleteApiV1AssetsAssetIdTimelineTagsTagId(w http.ResponseWriter, r *http.Request, assetID gen.AssetId, tagID string) {
	n, err := s.q.DeleteTimelineTag(r.Context(), db.DeleteTimelineTagParams{
		ID: tagID, AssetID: assetID.String(),
	})
	if err != nil {
		s.internalErr(w, "删除时间轴标签", err)
		return
	}
	if n == 0 {
		writeErr(w, http.StatusNotFound, codeNotFound, "时间轴标签不存在")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ensureAsset 资产存在性检查（时间轴标签两用例共用）：失败时响应已写、
// 返回非 nil，调用方直接 return。
func (s *Server) ensureAsset(w http.ResponseWriter, r *http.Request, assetID string) error {
	_, err := s.q.GetAsset(r.Context(), assetID)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
		return err
	}
	if err != nil {
		s.internalErr(w, "查询资产", err)
		return err
	}
	return nil
}
