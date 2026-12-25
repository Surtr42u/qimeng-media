package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"qimeng-media/server/internal/store/db"
)

// 至多一半资产的候选才使用索引探测；宽集合顺序聚合更便宜。
// 这是执行策略，不是推荐阈值；基准须同时覆盖窄/宽集合再调整。
const recommendSparseDivisor = 2

// RecommendationTagDetail 是推荐 v2 使用的单条资产标签详情（含作用域与父级关系）。
type RecommendationTagDetail struct {
	TagID    string
	Scope    string
	Name     string
	ParentID string
}

// RecommendationAuthor 是推荐 v2 使用的单条资产作者关联（含类型与关注态）。
type RecommendationAuthor struct {
	AuthorID   string
	AuthorType string
	Followed   bool
}

// RecommendationDatedEvent 是推荐 v2 使用的单条带日期行为汇总（仅 day IS NOT NULL）。
type RecommendationDatedEvent struct {
	Day           string
	ViewCount     int
	PlayCount     int
	BrowseSeconds int64
}

// RecommendationInputs 是推荐 v2 评分所需的完整候选、特征与带日行为，不包含评分/缓存逻辑。
type RecommendationInputs struct {
	Rows               []db.ListAssetsRecommendInputRow
	TagsByAsset        map[string][]string
	TagDetailsByAsset  map[string][]RecommendationTagDetail
	CharactersByAsset  map[string][]string
	AuthorsByAsset     map[string][]RecommendationAuthor
	DatedEventsByAsset map[string][]RecommendationDatedEvent
}

// LoadRecommendationInputs 选择读取计划，避免把窄集合优化强加给宽集合。
// 未限媒体的常规流保留顺序宽扫；显式媒体/COS 流观测规模后选择宽/窄计划。规模
// 仅为性能提示，实际查询重新判断资格，禁止按观测数截断或跳过新候选。
// 宽计划在装配阶段按候选集过滤，保证常规流与 COS 流特征和事件在内存中零交叉。
func LoadRecommendationInputs(ctx context.Context, q *db.Queries, day string, media sql.NullString, cosOnly int64) (RecommendationInputs, error) {
	sparse := false
	if media.Valid || cosOnly != 0 {
		scope, err := q.CountRecommendScope(ctx, db.CountRecommendScopeParams{MediaType: media, CosOnly: cosOnly})
		if err != nil {
			return RecommendationInputs{}, err
		}
		sparse = scope.CandidateAssets <= scope.TotalAssets/recommendSparseDivisor
	}
	var rows []db.ListAssetsRecommendInputRow
	if sparse {
		raw, err := q.ListAssetsRecommendCandidateInput(ctx, db.ListAssetsRecommendCandidateInputParams{Day: day, MediaType: media, CosOnly: cosOnly})
		if err != nil {
			return RecommendationInputs{}, err
		}
		rows = make([]db.ListAssetsRecommendInputRow, len(raw))
		for i, row := range raw {
			rows[i] = db.ListAssetsRecommendInputRow(row)
		}
	} else {
		var err error
		rows, err = q.ListAssetsRecommendInput(ctx, db.ListAssetsRecommendInputParams{Day: day, MediaType: media, CosOnly: cosOnly})
		if err != nil {
			return RecommendationInputs{}, err
		}
	}
	if len(rows) == 0 {
		return RecommendationInputs{
			Rows:               rows,
			TagsByAsset:        map[string][]string{},
			TagDetailsByAsset:  map[string][]RecommendationTagDetail{},
			CharactersByAsset:  map[string][]string{},
			AuthorsByAsset:     map[string][]RecommendationAuthor{},
			DatedEventsByAsset: map[string][]RecommendationDatedEvent{},
		}, nil
	}

	var (
		assetIDsJSON string
		allowed      map[string]struct{}
	)
	if sparse {
		ids := make([]string, len(rows))
		for i := range rows {
			ids[i] = rows[i].AssetID
		}
		payload, err := json.Marshal(ids)
		if err != nil {
			return RecommendationInputs{}, err
		}
		assetIDsJSON = string(payload)
	} else {
		allowed = make(map[string]struct{}, len(rows))
		for i := range rows {
			allowed[rows[i].AssetID] = struct{}{}
		}
	}

	tagsByAsset, tagDetailsByAsset, err := loadRecommendationTagDetails(ctx, q, sparse, assetIDsJSON, allowed)
	if err != nil {
		return RecommendationInputs{}, err
	}
	charactersByAsset, err := loadRecommendationCharacters(ctx, q, sparse, assetIDsJSON, allowed)
	if err != nil {
		return RecommendationInputs{}, err
	}
	authorsByAsset, err := loadRecommendationAuthors(ctx, q, sparse, assetIDsJSON, allowed)
	if err != nil {
		return RecommendationInputs{}, err
	}
	datedEventsByAsset, err := loadRecommendationDatedEvents(ctx, q, sparse, assetIDsJSON, allowed)
	if err != nil {
		return RecommendationInputs{}, err
	}

	return RecommendationInputs{
		Rows:               rows,
		TagsByAsset:        tagsByAsset,
		TagDetailsByAsset:  tagDetailsByAsset,
		CharactersByAsset:  charactersByAsset,
		AuthorsByAsset:     authorsByAsset,
		DatedEventsByAsset: datedEventsByAsset,
	}, nil
}

func loadRecommendationTagDetails(ctx context.Context, q *db.Queries, sparse bool, assetIDsJSON string, allowed map[string]struct{}) (map[string][]string, map[string][]RecommendationTagDetail, error) {
	if !sparse {
		raw, err := q.ListAllAssetTagDetails(ctx)
		if err != nil {
			return nil, nil, err
		}
		tagsByAsset, tagDetailsByAsset := groupRecommendationTagDetails(raw, allowed)
		return tagsByAsset, tagDetailsByAsset, nil
	}
	raw, err := q.ListAssetTagDetailsForAssets(ctx, assetIDsJSON)
	if err != nil {
		return nil, nil, err
	}
	tagsByAsset, tagDetailsByAsset := groupRecommendationTagDetails(raw, nil)
	return tagsByAsset, tagDetailsByAsset, nil
}

func groupRecommendationTagDetails[T db.ListAllAssetTagDetailsRow | db.ListAssetTagDetailsForAssetsRow](rows []T, allowed map[string]struct{}) (map[string][]string, map[string][]RecommendationTagDetail) {
	namesByAsset := make(map[string][]string, len(rows))
	detailsByAsset := make(map[string][]RecommendationTagDetail, len(rows))
	for _, value := range rows {
		row := db.ListAssetTagDetailsForAssetsRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		parentID := ""
		if row.ParentID.Valid {
			parentID = row.ParentID.String
		}
		namesByAsset[row.AssetID] = append(namesByAsset[row.AssetID], row.Name)
		detailsByAsset[row.AssetID] = append(detailsByAsset[row.AssetID], RecommendationTagDetail{
			TagID:    row.TagID,
			Scope:    row.Scope,
			Name:     row.Name,
			ParentID: parentID,
		})
	}
	return namesByAsset, detailsByAsset
}

func loadRecommendationCharacters(ctx context.Context, q *db.Queries, sparse bool, assetIDsJSON string, allowed map[string]struct{}) (map[string][]string, error) {
	if !sparse {
		raw, err := q.ListAllAssetCharactersForRecommend(ctx)
		if err != nil {
			return nil, err
		}
		return groupRecommendationCharacters(raw, allowed), nil
	}
	raw, err := q.ListAssetCharactersForRecommend(ctx, assetIDsJSON)
	if err != nil {
		return nil, err
	}
	return groupRecommendationCharacters(raw, nil), nil
}

func groupRecommendationCharacters[T db.ListAllAssetCharactersForRecommendRow | db.ListAssetCharactersForRecommendRow](rows []T, allowed map[string]struct{}) map[string][]string {
	byAsset := make(map[string][]string, len(rows))
	for _, value := range rows {
		row := db.ListAssetCharactersForRecommendRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		byAsset[row.AssetID] = append(byAsset[row.AssetID], row.CharacterName)
	}
	return byAsset
}

func loadRecommendationAuthors(ctx context.Context, q *db.Queries, sparse bool, assetIDsJSON string, allowed map[string]struct{}) (map[string][]RecommendationAuthor, error) {
	if !sparse {
		raw, err := q.ListAllAssetAuthorsForRecommend(ctx)
		if err != nil {
			return nil, err
		}
		return groupRecommendationAuthors(raw, allowed), nil
	}
	raw, err := q.ListAssetAuthorsForRecommend(ctx, assetIDsJSON)
	if err != nil {
		return nil, err
	}
	return groupRecommendationAuthors(raw, nil), nil
}

func groupRecommendationAuthors[T db.ListAllAssetAuthorsForRecommendRow | db.ListAssetAuthorsForRecommendRow](rows []T, allowed map[string]struct{}) map[string][]RecommendationAuthor {
	byAsset := make(map[string][]RecommendationAuthor, len(rows))
	for _, value := range rows {
		row := db.ListAssetAuthorsForRecommendRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		byAsset[row.AssetID] = append(byAsset[row.AssetID], RecommendationAuthor{
			AuthorID:   row.AuthorID,
			AuthorType: row.AuthorType,
			Followed:   row.Followed != 0,
		})
	}
	return byAsset
}

func loadRecommendationDatedEvents(ctx context.Context, q *db.Queries, sparse bool, assetIDsJSON string, allowed map[string]struct{}) (map[string][]RecommendationDatedEvent, error) {
	if !sparse {
		raw, err := q.ListDatedViewEventsForRecommend(ctx)
		if err != nil {
			return nil, err
		}
		return groupRecommendationDatedEvents(raw, allowed), nil
	}
	raw, err := q.ListDatedViewEventsForAssets(ctx, assetIDsJSON)
	if err != nil {
		return nil, err
	}
	return groupRecommendationDatedEvents(raw, nil), nil
}

func groupRecommendationDatedEvents[T db.ListDatedViewEventsForRecommendRow | db.ListDatedViewEventsForAssetsRow](rows []T, allowed map[string]struct{}) map[string][]RecommendationDatedEvent {
	byAsset := make(map[string][]RecommendationDatedEvent, len(rows))
	for _, value := range rows {
		row := db.ListDatedViewEventsForAssetsRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		byAsset[row.AssetID] = append(byAsset[row.AssetID], RecommendationDatedEvent{
			Day:           row.Day,
			ViewCount:     int(row.ViewCount),
			PlayCount:     int(row.PlayCount),
			BrowseSeconds: row.BrowseSeconds,
		})
	}
	return byAsset
}
