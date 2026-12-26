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
	var totalTagDetails, totalAuthors, totalDatedEvents int
	for i := range input.Rows {
		id := input.Rows[i].AssetID
		totalTagDetails += len(input.TagDetailsByAsset[id])
		totalAuthors += len(input.AuthorsByAsset[id])
		totalDatedEvents += len(input.DatedEventsByAsset[id])
	}
	// 三类派生特征各自一次整块分配，避免按资产逐条分配数千个短生命周期小切片。
	allTagDetails := make([]recommend.TagDetail, 0, totalTagDetails)
	allAuthors := make([]recommend.AuthorRef, 0, totalAuthors)
	allDatedEvents := make([]recommend.DatedEvent, 0, totalDatedEvents)

	items := make([]recommend.Item, len(input.Rows))
	for i, row := range input.Rows {
		var tagDetails []recommend.TagDetail
		if raw := input.TagDetailsByAsset[row.AssetID]; len(raw) > 0 {
			start := len(allTagDetails)
			for _, td := range raw {
				allTagDetails = append(allTagDetails, recommend.TagDetail{
					TagID:    td.TagID,
					Scope:    td.Scope,
					Name:     td.Name,
					ParentID: td.ParentID,
				})
			}
			tagDetails = allTagDetails[start:len(allTagDetails):len(allTagDetails)]
		}
		var authors []recommend.AuthorRef
		if raw := input.AuthorsByAsset[row.AssetID]; len(raw) > 0 {
			start := len(allAuthors)
			for _, au := range raw {
				allAuthors = append(allAuthors, recommend.AuthorRef{
					AuthorID:   au.AuthorID,
					AuthorType: au.AuthorType,
					Followed:   au.Followed,
				})
			}
			authors = allAuthors[start:len(allAuthors):len(allAuthors)]
		}
		var datedEvents []recommend.DatedEvent
		if raw := input.DatedEventsByAsset[row.AssetID]; len(raw) > 0 {
			start := len(allDatedEvents)
			for _, ev := range raw {
				allDatedEvents = append(allDatedEvents, recommend.DatedEvent{
					Day:           ev.Day,
					ViewCount:     ev.ViewCount,
					PlayCount:     ev.PlayCount,
					BrowseSeconds: ev.BrowseSeconds,
				})
			}
			datedEvents = allDatedEvents[start:len(allDatedEvents):len(allDatedEvents)]
		}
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
			TagDetails:  tagDetails,
			Characters:  input.CharactersByAsset[row.AssetID],
			Authors:     authors,
			DatedEvents: datedEvents,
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

// parseTime 解析全库统一的毫秒 UTC 时间戳（store.TimestampLayout）；
// 命中标准 24 字节 "YYYY-MM-DDTHH:MM:SS.mmmZ" 走无分配快路径，其余格式回退 time.Parse。
func parseTime(raw string) time.Time {
	if len(raw) == 24 && raw[4] == '-' && raw[7] == '-' && raw[10] == 'T' &&
		raw[13] == ':' && raw[16] == ':' && raw[19] == '.' && raw[23] == 'Z' {
		year, okY := parseDigits4(raw[0:4])
		month, okMo := parseDigits2(raw[5:7])
		day, okD := parseDigits2(raw[8:10])
		hour, okH := parseDigits2(raw[11:13])
		minute, okMi := parseDigits2(raw[14:16])
		sec, okS := parseDigits2(raw[17:19])
		ms, okMs := parseDigits3(raw[20:23])
		if okY && okMo && okD && okH && okMi && okS && okMs &&
			month >= 1 && month <= 12 && day >= 1 && day <= 31 &&
			hour <= 23 && minute <= 59 && sec <= 59 {
			t := time.Date(year, time.Month(month), day, hour, minute, sec, ms*int(time.Millisecond), time.UTC)
			if t.Year() == year && int(t.Month()) == month && t.Day() == day {
				return t
			}
		}
	}
	t, err := time.Parse(store.TimestampLayout, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func parseDigits2(s string) (int, bool) {
	a, b := s[0]-'0', s[1]-'0'
	if a > 9 || b > 9 {
		return 0, false
	}
	return int(a)*10 + int(b), true
}

func parseDigits3(s string) (int, bool) {
	a, b, c := s[0]-'0', s[1]-'0', s[2]-'0'
	if a > 9 || b > 9 || c > 9 {
		return 0, false
	}
	return int(a)*100 + int(b)*10 + int(c), true
}

func parseDigits4(s string) (int, bool) {
	a, b, c, d := s[0]-'0', s[1]-'0', s[2]-'0', s[3]-'0'
	if a > 9 || b > 9 || c > 9 || d > 9 {
		return 0, false
	}
	return int(a)*1000 + int(b)*100 + int(c)*10 + int(d), true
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
