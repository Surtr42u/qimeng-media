package recommendfeed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"qimeng-media/server/internal/recommend"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// LoadPage 共享完整顺序，分页只读当前页；请求取消只退出等待，计算由服务生命周期管理。
// 第二返回值是原始顺序的下一 offset，nil 表示到底；不依赖资格复核后的条数。
func (c *Cache) LoadPage(ctx context.Context, q *db.Queries, key Key, prefs *recommend.Weights, now time.Time, offset, limit int) ([]db.ListRecommendationPageSummariesRow, *int, error) {
	if offset < 0 || limit <= 0 {
		return nil, nil, errors.New("invalid recommendation page")
	}
	ids, err := c.ordered(ctx, q, key, prefs, now)
	if err != nil {
		return nil, nil, err
	}
	if offset >= len(ids) {
		return []db.ListRecommendationPageSummariesRow{}, nil, nil
	}
	end := len(ids)
	if limit < len(ids)-offset {
		end = offset + limit
	}
	payload, err := json.Marshal(ids[offset:end])
	if err != nil {
		return nil, nil, err
	}
	var next *int
	if end < len(ids) {
		next = &end
	}
	rows, err := q.ListRecommendationPageSummaries(ctx, db.ListRecommendationPageSummariesParams{
		AssetIdsJson: string(payload), MediaType: mediaType(key), CosOnly: cosOnly(key),
	})
	return rows, next, err
}

// Warm 仅生成顺序，不读取页摘要或写展示计数。
func (c *Cache) Warm(ctx context.Context, q *db.Queries, key Key, prefs *recommend.Weights, now time.Time) error {
	_, err := c.ordered(ctx, q, key, prefs, now)
	return err
}

func (c *Cache) ordered(ctx context.Context, q *db.Queries, key Key, prefs *recommend.Weights, now time.Time) ([]string, error) {
	return c.orderContext(ctx, key, c.currentGeneration(), func(buildCtx context.Context) ([]string, error) {
		return loadOrder(buildCtx, q, key, prefs, now)
	})
}

func mediaType(key Key) sql.NullString {
	return sql.NullString{String: key.MediaType, Valid: key.MediaType != ""}
}

func cosOnly(key Key) int64 {
	if key.CosOnly {
		return 1
	}
	return 0
}

func loadOrder(ctx context.Context, q *db.Queries, key Key, prefs *recommend.Weights, now time.Time) ([]string, error) {
	start := time.Now()
	items, err := loadItems(ctx, q, key)
	if err != nil {
		return nil, err
	}
	queryElapsed := time.Since(start)
	ids := orderItems(items, key.Seed, prefs, now)
	slog.Info("推荐顺序冷算分段耗时", "seed", key.Seed, "cosOnly", key.CosOnly, "mode", string(recommend.ResolveMode(prefs)), "candidates", len(ids),
		"query", queryElapsed.Round(time.Millisecond).String(), "algorithm", (time.Since(start) - queryElapsed).Round(time.Millisecond).String())
	return ids, nil
}

func loadItems(ctx context.Context, q *db.Queries, key Key) ([]recommend.Item, error) {
	input, err := store.LoadRecommendationInputs(ctx, q, key.Day, mediaType(key), cosOnly(key))
	if err != nil {
		return nil, err
	}
	items := make([]recommend.Item, len(input.Rows))
	for i, row := range input.Rows {
		items[i] = recommend.Item{
			AssetID:     row.AssetID,
			FileName:    row.FileName,
			MediaType:   row.MediaType,
			CreatedAt:   parseTime(row.CreatedAt),
			ModifiedAt:  parseTime(row.Mtime),
			IsFavorite:  row.IsFavorite,
			Source:      nullStringValue(row.Source),
			CosWork:     nullStringValue(row.CosWork),
			Tags:        input.TagsByAsset[row.AssetID],
			TagDetails:  toRecommendTagDetails(input.TagDetailsByAsset[row.AssetID]),
			Characters:  input.CharactersByAsset[row.AssetID],
			Authors:     toRecommendAuthors(input.AuthorsByAsset[row.AssetID]),
			DatedEvents: toRecommendDatedEvents(input.DatedEventsByAsset[row.AssetID]),
			LikeCount:   int(row.LikeCount),
			ShownToday:  number(row.ShownToday),
			Stats: recommend.Stats{
				ViewCount:     int(row.ViewCount),
				PlayCount:     int(row.PlayCount),
				BrowseSeconds: row.BrowseSeconds,
				LastViewedAt:  lastViewed(row.LastViewedAt),
			},
		}
	}
	return items, nil
}

func toRecommendTagDetails(raw []store.RecommendationTagDetail) []recommend.TagDetail {
	if len(raw) == 0 {
		return nil
	}
	out := make([]recommend.TagDetail, len(raw))
	for i, td := range raw {
		out[i] = recommend.TagDetail{
			TagID:    td.TagID,
			Scope:    td.Scope,
			Name:     td.Name,
			ParentID: td.ParentID,
		}
	}
	return out
}

func toRecommendAuthors(raw []store.RecommendationAuthor) []recommend.AuthorRef {
	if len(raw) == 0 {
		return nil
	}
	out := make([]recommend.AuthorRef, len(raw))
	for i, au := range raw {
		out[i] = recommend.AuthorRef{
			AuthorID:   au.AuthorID,
			AuthorType: au.AuthorType,
			Followed:   au.Followed,
		}
	}
	return out
}

func toRecommendDatedEvents(raw []store.RecommendationDatedEvent) []recommend.DatedEvent {
	if len(raw) == 0 {
		return nil
	}
	out := make([]recommend.DatedEvent, len(raw))
	for i, ev := range raw {
		out[i] = recommend.DatedEvent{
			Day:           ev.Day,
			ViewCount:     ev.ViewCount,
			PlayCount:     ev.PlayCount,
			BrowseSeconds: ev.BrowseSeconds,
		}
	}
	return out
}

func nullStringValue(ns sql.NullString) string {
	if !ns.Valid {
		return ""
	}
	return ns.String
}

// Recommend 保持输入只读；同一输入供不同 seed 各自完整评分，顺序不混用。
func orderItems(items []recommend.Item, seed int, prefs *recommend.Weights, now time.Time) []string {
	return recommend.RecommendIDs(items, recommend.Params{Seed: seed, Prefs: prefs, Now: now})
}

func parseTime(raw string) time.Time {
	t, err := time.Parse(store.TimestampLayout, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func lastViewed(value any) *time.Time {
	raw, ok := value.(string)
	if !ok || raw == "" {
		return nil
	}
	t := parseTime(raw)
	return &t
}

// sqlc 的嵌套 COALESCE 可生成为 any；与旧适配层的整数映射保持一致。
func number(value any) int {
	switch v := value.(type) {
	case int64:
		return int(v)
	case int:
		return v
	case float64:
		return int(v)
	default:
		return 0
	}
}
