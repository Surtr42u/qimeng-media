package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"golang.org/x/sync/errgroup"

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

	var (
		tagsByAsset        map[string][]string
		tagDetailsByAsset  map[string][]RecommendationTagDetail
		charactersByAsset  map[string][]string
		authorsByAsset     map[string][]RecommendationAuthor
		datedEventsByAsset map[string][]RecommendationDatedEvent
	)
	// 四支特征只读查询完全独立且共享只读的 assetIDsJSON / allowed，WAL 下并发读取可显著缩短冷算耗时。
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		var err error
		tagsByAsset, tagDetailsByAsset, err = loadRecommendationTagDetails(gctx, q, sparse, assetIDsJSON, allowed)
		return err
	})
	g.Go(func() error {
		var err error
		charactersByAsset, err = loadRecommendationCharacters(gctx, q, sparse, assetIDsJSON, allowed)
		return err
	})
	g.Go(func() error {
		var err error
		authorsByAsset, err = loadRecommendationAuthors(gctx, q, sparse, assetIDsJSON, allowed)
		return err
	})
	g.Go(func() error {
		var err error
		datedEventsByAsset, err = loadRecommendationDatedEvents(gctx, q, sparse, assetIDsJSON, allowed)
		return err
	})
	if err := g.Wait(); err != nil {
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

func recommendGroupCap(rowsLen int, allowed map[string]struct{}) int {
	if allowed != nil && len(allowed) < rowsLen {
		return len(allowed)
	}
	return rowsLen
}

func groupRecommendationTagDetails[T db.ListAllAssetTagDetailsRow | db.ListAssetTagDetailsForAssetsRow](rows []T, allowed map[string]struct{}) (map[string][]string, map[string][]RecommendationTagDetail) {
	if len(rows) == 0 {
		return map[string][]string{}, map[string][]RecommendationTagDetail{}
	}
	capHint := recommendGroupCap(len(rows), allowed)
	namesByAsset := make(map[string][]string, capHint)
	detailsByAsset := make(map[string][]RecommendationTagDetail, capHint)
	allNames := make([]string, 0, len(rows))
	allDetails := make([]RecommendationTagDetail, 0, len(rows))
	var curID string
	var start int
	flush := func() {
		if start == len(allDetails) {
			return
		}
		namesRun := allNames[start:len(allNames):len(allNames)]
		detailsRun := allDetails[start:len(allDetails):len(allDetails)]
		if prev, ok := namesByAsset[curID]; ok {
			namesByAsset[curID] = append(prev, namesRun...)
			detailsByAsset[curID] = append(detailsByAsset[curID], detailsRun...)
		} else {
			namesByAsset[curID] = namesRun
			detailsByAsset[curID] = detailsRun
		}
		start = len(allDetails)
	}
	for _, value := range rows {
		row := db.ListAssetTagDetailsForAssetsRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		if row.AssetID != curID {
			flush()
			curID = row.AssetID
		}
		parentID := ""
		if row.ParentID.Valid {
			parentID = row.ParentID.String
		}
		allNames = append(allNames, row.Name)
		allDetails = append(allDetails, RecommendationTagDetail{
			TagID:    row.TagID,
			Scope:    row.Scope,
			Name:     row.Name,
			ParentID: parentID,
		})
	}
	flush()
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
	if len(rows) == 0 {
		return map[string][]string{}
	}
	byAsset := make(map[string][]string, recommendGroupCap(len(rows), allowed))
	allChars := make([]string, 0, len(rows))
	var curID string
	var start int
	flush := func() {
		if start == len(allChars) {
			return
		}
		run := allChars[start:len(allChars):len(allChars)]
		if prev, ok := byAsset[curID]; ok {
			byAsset[curID] = append(prev, run...)
		} else {
			byAsset[curID] = run
		}
		start = len(allChars)
	}
	for _, value := range rows {
		row := db.ListAssetCharactersForRecommendRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		if row.AssetID != curID {
			flush()
			curID = row.AssetID
		}
		allChars = append(allChars, row.CharacterName)
	}
	flush()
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
	if len(rows) == 0 {
		return map[string][]RecommendationAuthor{}
	}
	byAsset := make(map[string][]RecommendationAuthor, recommendGroupCap(len(rows), allowed))
	allAuthors := make([]RecommendationAuthor, 0, len(rows))
	var curID string
	var start int
	flush := func() {
		if start == len(allAuthors) {
			return
		}
		run := allAuthors[start:len(allAuthors):len(allAuthors)]
		if prev, ok := byAsset[curID]; ok {
			byAsset[curID] = append(prev, run...)
		} else {
			byAsset[curID] = run
		}
		start = len(allAuthors)
	}
	for _, value := range rows {
		row := db.ListAssetAuthorsForRecommendRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		if row.AssetID != curID {
			flush()
			curID = row.AssetID
		}
		allAuthors = append(allAuthors, RecommendationAuthor{
			AuthorID:   row.AuthorID,
			AuthorType: row.AuthorType,
			Followed:   row.Followed != 0,
		})
	}
	flush()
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
	if len(rows) == 0 {
		return map[string][]RecommendationDatedEvent{}
	}
	byAsset := make(map[string][]RecommendationDatedEvent, recommendGroupCap(len(rows), allowed))
	allEvents := make([]RecommendationDatedEvent, 0, len(rows))
	var curID string
	var start int
	flush := func() {
		if start == len(allEvents) {
			return
		}
		run := allEvents[start:len(allEvents):len(allEvents)]
		if prev, ok := byAsset[curID]; ok {
			byAsset[curID] = append(prev, run...)
		} else {
			byAsset[curID] = run
		}
		start = len(allEvents)
	}
	for _, value := range rows {
		row := db.ListDatedViewEventsForAssetsRow(value)
		if allowed != nil {
			if _, ok := allowed[row.AssetID]; !ok {
				continue
			}
		}
		if row.AssetID != curID {
			flush()
			curID = row.AssetID
		}
		allEvents = append(allEvents, RecommendationDatedEvent{
			Day:           row.Day,
			ViewCount:     int(row.ViewCount),
			PlayCount:     int(row.PlayCount),
			BrowseSeconds: row.BrowseSeconds,
		})
	}
	flush()
	return byAsset
}
