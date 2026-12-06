// asset_source_characters.go：资产显式出处与角色标注端点
// （PUT /api/v1/assets/{assetId}/source-characters，Phase 5 D-12）。
//
// 多步校验、词表归一与单事务落库全部下沉 mediawrite.Service.UpdateSourceCharacters
// （ADR-0019）；本文件仅负责 HTTP 解码、错误映射、推荐缓存失效与详情装配。
package httpapi

import (
	"errors"
	"net/http"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/store"
)

// sourceOriginPtr 把存储层 source_origin 归一为协议枚举指针（缺省兜底 inferred）。
func sourceOriginPtr(raw string) *gen.SourceOrigin {
	if raw == "" {
		raw = store.SourceOriginInferred
	}
	v := gen.SourceOrigin(raw)
	return &v
}

// PutApiV1AssetsAssetIdSourceCharacters 显式标注或重置资产的出处与角色。
func (s *Server) PutApiV1AssetsAssetIdSourceCharacters(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	var body gen.AssetSourceCharactersUpdateRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	req := toUpdateSourceCharactersReq(body)
	if err := s.writes.UpdateSourceCharacters(r.Context(), assetID.String(), req); err != nil {
		s.writeSourceCharactersErr(w, err)
		return
	}
	s.invalidateRecommendCache()
	s.GetApiV1AssetsAssetId(w, r, assetID)
}

func toUpdateSourceCharactersReq(body gen.AssetSourceCharactersUpdateRequest) mediawrite.UpdateSourceCharactersRequest {
	req := mediawrite.UpdateSourceCharactersRequest{
		ResetToInferred: body.ResetToInferred != nil && *body.ResetToInferred,
	}
	if body.Source != nil {
		req.Source = *body.Source
	}
	if body.Characters != nil {
		req.Characters = *body.Characters
	}
	if body.CharacterEntries != nil {
		req.CharacterEntries = make([]mediawrite.CharacterInput, 0, len(*body.CharacterEntries))
		for _, item := range *body.CharacterEntries {
			in := mediawrite.CharacterInput{CharacterName: item.CharacterName}
			if item.SourceName != nil {
				in.SourceName = *item.SourceName
			}
			req.CharacterEntries = append(req.CharacterEntries, in)
		}
	}
	return req
}

func (s *Server) writeSourceCharactersErr(w http.ResponseWriter, err error) {
	var f *mediawrite.Failure
	if errors.As(err, &f) {
		switch f.Kind {
		case mediawrite.AssetMissing:
			writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
			return
		case mediawrite.UnsupportedLibraryKind:
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "COS 库资产不支持常规出处与角色标注")
			return
		case mediawrite.InvalidSourceCharacterInput:
			msg := "出处或角色参数不合法"
			if f.Err != nil {
				msg = f.Err.Error()
			}
			writeErr(w, http.StatusBadRequest, codeInvalidParam, msg)
			return
		}
	}
	s.internalErr(w, "更新资产出处与角色", err)
}
