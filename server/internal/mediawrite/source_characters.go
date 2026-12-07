// source_characters.go：显式出处与角色标注及重置推断的事务编排（Phase 5 D-12，ADR-0019）。
//
// 多步校验与事务写入全部收敛于 mediawrite，httpapi 仅做协议解码、错误映射与详情装配。
package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/sourcematcher"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// 与 api/openapi.yaml AssetSourceCharactersUpdateRequest / AssetCharacterEntry 约束双写同步。
const (
	MaxSourceNameRunes      = 100
	MaxCharacterNameRunes   = 100
	MaxAssetCharacterInputs = 64

	// explicitAnnotationMatcherCacheSize 单次显式标注请求临时词表匹配器的小缓存容量。
	explicitAnnotationMatcherCacheSize = 64
)

// CharacterInput 是显式标注时的一条角色输入（SourceName 为空时继承资产最终 source）。
type CharacterInput struct {
	SourceName    string
	CharacterName string
}

// UpdateSourceCharactersRequest 是显式标注或重置资产出处/角色的领域入参。
type UpdateSourceCharactersRequest struct {
	ResetToInferred  bool
	Source           string
	Characters       []string
	CharacterEntries []CharacterInput
}

// UpdateSourceCharacters 在单事务内更新资产的出处与角色真相（Phase 5 D-12）：
//   - ResetToInferred=false：将 source_origin 设为 'explicit'，出处/角色经词表做别名归一
//     （未命中词表原样保留），全量替换 asset_characters（origin='client'）；
//   - ResetToInferred=true：将 source_origin 回退 'inferred'，同事务按当前文件名与词表
//     重新推断出处与角色（origin='scanner'）。
func (s *Service) UpdateSourceCharacters(ctx context.Context, assetID string, req UpdateSourceCharactersRequest) error {
	if s.conn == nil {
		return fail(InternalFailure, "显式标注需要数据库连接", errors.New("nil db conn"))
	}
	if !req.ResetToInferred {
		if err := validateSourceCharactersInput(req); err != nil {
			return fail(InvalidSourceCharacterInput, "出处/角色参数不合法", err)
		}
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(InternalFailure, "开启出处角色标注事务", err)
	}
	defer s.rollback(tx, "更新资产出处角色")

	qtx := s.q.WithTx(tx)
	asset, err := qtx.GetAsset(ctx, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return fail(AssetMissing, "资产不存在", err)
	}
	if err != nil {
		return fail(InternalFailure, "查询待标注资产", err)
	}
	lib, err := qtx.GetLibrary(ctx, asset.LibraryID)
	if err != nil {
		return fail(InternalFailure, "查询待标注资产所属库", err)
	}
	if lib.Kind != scanner.LibraryKindNormal {
		return fail(UnsupportedLibraryKind, "COS 库资产不支持常规出处与角色标注", nil)
	}

	matcher := s.loadMatcherFromSettings(ctx, qtx)
	nowStr := store.FormatTimestamp(s.now())
	var (
		finalSource  string
		sourceOrigin string
		charOrigin   string
		entries      []sourcematcher.CharacterMatch
	)
	if req.ResetToInferred {
		finalSource, entries = matcher.MatchAllEntries(asset.FileName)
		sourceOrigin = store.SourceOriginInferred
		charOrigin = store.OriginScanner
	} else {
		finalSource, entries = normalizeExplicitSourceCharacters(matcher, req)
		sourceOrigin = store.SourceOriginExplicit
		charOrigin = store.OriginClient
	}

	if err := writeSourceCharactersTx(ctx, qtx, assetID, finalSource, sourceOrigin, charOrigin, nowStr, entries); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fail(InternalFailure, "提交出处角色标注事务", err)
	}

	s.bumpLibraryRevision()
	s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: asset.LibraryID})
	return nil
}

func writeSourceCharactersTx(
	ctx context.Context,
	qtx *db.Queries,
	assetID, finalSource, sourceOrigin, charOrigin, nowStr string,
	entries []sourcematcher.CharacterMatch,
) error {
	affected, err := qtx.UpdateAssetSourceWithOrigin(ctx, db.UpdateAssetSourceWithOriginParams{
		Source:       sql.NullString{String: finalSource, Valid: finalSource != ""},
		SourceOrigin: sourceOrigin,
		UpdatedAt:    nowStr,
		AssetID:      assetID,
	})
	if err != nil {
		return fail(InternalFailure, "更新资产出处与来源标记", err)
	}
	if affected == 0 {
		return fail(AssetMissing, "资产不存在", sql.ErrNoRows)
	}
	if err := qtx.DeleteAssetCharacters(ctx, assetID); err != nil {
		return fail(InternalFailure, "清理资产旧角色", err)
	}
	nowTS := store.NullTimestamp(nowStr)
	for _, entry := range entries {
		if err := qtx.AddAssetCharacter(ctx, db.AddAssetCharacterParams{
			AssetID:       assetID,
			SourceName:    entry.SourceName,
			CharacterName: entry.CharacterName,
			CreatedAt:     nowTS,
			Origin:        charOrigin,
		}); err != nil {
			return fail(InternalFailure, "写入资产角色", err)
		}
	}
	return nil
}

func validateSourceCharactersInput(req UpdateSourceCharactersRequest) error {
	if len(req.Characters) > MaxAssetCharacterInputs {
		return fmt.Errorf("characters 超过 %d 项上限", MaxAssetCharacterInputs)
	}
	if len(req.CharacterEntries) > MaxAssetCharacterInputs {
		return fmt.Errorf("characterEntries 超过 %d 项上限", MaxAssetCharacterInputs)
	}
	if err := validateLabelText(req.Source, MaxSourceNameRunes, "出处"); err != nil {
		return err
	}
	for i, c := range req.Characters {
		if err := validateLabelText(c, MaxCharacterNameRunes, fmt.Sprintf("第 %d 项角色", i+1)); err != nil {
			return err
		}
	}
	for i, item := range req.CharacterEntries {
		if err := validateLabelText(item.SourceName, MaxSourceNameRunes, fmt.Sprintf("第 %d 项角色出处", i+1)); err != nil {
			return err
		}
		trimmed := strings.TrimSpace(item.CharacterName)
		if trimmed == "" {
			return fmt.Errorf("characterEntries 第 %d 项角色名不能为空", i+1)
		}
		if err := validateLabelText(trimmed, MaxCharacterNameRunes, fmt.Sprintf("第 %d 项角色名", i+1)); err != nil {
			return err
		}
	}
	return nil
}

func validateLabelText(raw string, maxRunes int, field string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > maxRunes {
		return fmt.Errorf("%s超过 %d 字符上限", field, maxRunes)
	}
	for _, r := range trimmed {
		if r == utf8.RuneError || unicode.IsControl(r) {
			return fmt.Errorf("%s包含非法控制字符或乱码", field)
		}
	}
	return nil
}

// normalizeExplicitSourceCharacters 合并简写 characters 与带出处的 characterEntries，
// 经词表做别名自动归一（未命中原样保留）并按 (CharacterName, SourceName) 去重排序。
func normalizeExplicitSourceCharacters(m *sourcematcher.Matcher, req UpdateSourceCharactersRequest) (string, []sourcematcher.CharacterMatch) {
	normSource := m.NormalizeSource(req.Source)
	seen := make(map[sourcematcher.CharacterMatch]struct{}, len(req.Characters)+len(req.CharacterEntries))
	out := make([]sourcematcher.CharacterMatch, 0, len(req.Characters)+len(req.CharacterEntries))
	add := func(src, ch string) {
		normChar := m.NormalizeCharacter(src, ch)
		if normChar == "" {
			return
		}
		key := sourcematcher.CharacterMatch{SourceName: src, CharacterName: normChar}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	for _, c := range req.Characters {
		add(normSource, c)
	}
	for _, item := range req.CharacterEntries {
		entrySrc := normSource
		if strings.TrimSpace(item.SourceName) != "" {
			entrySrc = m.NormalizeSource(item.SourceName)
		}
		add(entrySrc, item.CharacterName)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CharacterName != out[j].CharacterName {
			return out[i].CharacterName < out[j].CharacterName
		}
		return out[i].SourceName < out[j].SourceName
	})
	return normSource, out
}

// loadMatcherFromSettings 按当前 kv_settings 装载与 scanner 同源的词表快照（内置 133 组 +
// 自定义出处/自定义出处组/停用词），读取失败时优雅降级为内置词表。
func (s *Service) loadMatcherFromSettings(ctx context.Context, q *db.Queries) *sourcematcher.Matcher {
	m := sourcematcher.New(explicitAnnotationMatcherCacheSize)
	if raw, err := q.GetSetting(ctx, authoring.SettingKeyCustomSources); err == nil {
		var names []string
		if json.Unmarshal([]byte(raw), &names) == nil && len(names) > 0 {
			m.UpdateCustomSources(names)
		}
	}
	if raw, err := q.GetSetting(ctx, authoring.SettingKeyCustomSourceGroups); err == nil {
		var groups []sourcematcher.SourceGroup
		if json.Unmarshal([]byte(raw), &groups) == nil && len(groups) > 0 {
			m.UpdateCustomGroups(groups)
		}
	}
	if raw, err := q.GetSetting(ctx, authoring.SettingKeyCustomStopWords); err == nil {
		var words []string
		if json.Unmarshal([]byte(raw), &words) == nil && len(words) > 0 {
			m.UpdateStopWords(words)
		}
	}
	return m
}
