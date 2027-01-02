package statsread

import (
	"context"
	"time"

	"golang.org/x/sync/errgroup"

	"qimeng-media/server/internal/stats"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// overviewQueryConcurrency 限制单次总览并发读连接数，与只读连接池上限匹配，
// 避免并发总览请求挤占其他读路径。
const overviewQueryConcurrency = 6

type Overview struct {
	Assets                                        db.SummarizeAssetsRow
	Sizes                                         db.SummarizeSourceSizesRow
	Opens                                         db.SummarizeOpenWindowRow
	Health                                        db.SummarizeLibraryHealthRow
	Favorites                                     db.SummarizeFavoritesRow
	Likes                                         db.SummarizeLikesRow
	Growth                                        db.SummarizeLibraryGrowthRow
	TodayViews, TotalViews, NormalCount, CosCount int64
	Average                                       *float64
	Window                                        stats.Totals
	MediaTypes, Sources                           map[string]stats.Totals
}

// LoadDimensions 先由 SQL 限窗并按天/类型/来源聚合，不搬全量资产/事件到内存。
func LoadDimensions(ctx context.Context, q *db.Queries, rng stats.Range, now time.Time, mediaType, source string) ([]stats.DimensionRow, error) {
	from := ""
	if start := WindowStart(rng, now); !start.IsZero() {
		from = store.FormatDay(start)
	}
	rows, err := q.ListDailyStatsDimensions(ctx, db.ListDailyStatsDimensionsParams{
		FromDay: from, ToDay: store.FormatDay(now), MediaType: mediaType, SourceBucket: source,
	})
	if err != nil {
		return nil, err
	}
	out := make([]stats.DimensionRow, len(rows))
	for i, row := range rows {
		out[i] = stats.DimensionRow{DailyRow: stats.DailyRow{Day: row.Day, ViewCount: row.ViewCount, PlayCount: row.PlayCount, Seconds: row.BrowseSeconds}, MediaType: row.MediaType, Source: row.SourceBucket}
	}
	return out, nil
}

// LoadOverview 不开启取写锁的事务；各计数查询为只读且相互独立，经 errgroup 并发执行。
// 平均值分子/分母及文件/作者/标签精确数由同一 SQL 语句返回，不以 Top N 反推。
// NormalCount 直接按 TotalFiles - CosCount 推导（两者同扫 assets 表，口径完全守恒），
// 省去一次独立的 CountRegularAssets 全表扫描。
func LoadOverview(ctx context.Context, q *db.Queries, rng stats.Range, now time.Time) (Overview, error) {
	var result Overview
	start, end := DayBounds(now)
	fromTs := OpenWindowStart(rng, now)
	fromDay := ""
	if winStart := WindowStart(rng, now); rng != stats.RangeAll && !winStart.IsZero() {
		fromDay = store.FormatDay(winStart)
	}
	toDay := store.FormatDay(now)

	var dimRows []stats.DimensionRow
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(overviewQueryConcurrency)

	g.Go(func() error {
		v, err := q.SummarizeAssetInventory(gctx)
		if err != nil {
			return err
		}
		result.Assets = db.SummarizeAssetsRow{
			TotalFiles:             v.TotalFiles,
			StillImageCount:        v.StillImageCount,
			AnimatedImageCount:     v.AnimatedImageCount,
			ImageCount:             v.ImageCount,
			VideoCount:             v.VideoCount,
			TotalSizeBytes:         v.TotalSizeBytes,
			ImageSizeBytes:         v.ImageSizeBytes,
			VideoSizeBytes:         v.VideoSizeBytes,
			AnimatedImageSizeBytes: v.AnimatedImageSizeBytes,
		}
		result.Sizes = db.SummarizeSourceSizesRow{
			NormalSizeBytes: v.NormalSizeBytes,
			CosSizeBytes:    v.CosSizeBytes,
		}
		result.NormalCount = v.NormalCount
		result.CosCount = v.CosCount
		return nil
	})
	g.Go(func() error {
		v, err := q.CountOpenEventsOnDay(gctx, db.CountOpenEventsOnDayParams{StartedAt: start, StartedAt_2: end})
		if err != nil {
			return err
		}
		result.TodayViews = v
		return nil
	})
	g.Go(func() error {
		v, err := q.CountOpenEventsAll(gctx)
		if err != nil {
			return err
		}
		result.TotalViews = v
		return nil
	})
	g.Go(func() error {
		v, err := q.SummarizeOpenWindow(gctx, fromTs)
		if err != nil {
			return err
		}
		result.Opens = v
		return nil
	})
	g.Go(func() error {
		v, err := q.SummarizeLibraryHealth(gctx)
		if err != nil {
			return err
		}
		result.Health = v
		return nil
	})
	g.Go(func() error {
		v, err := q.SummarizeFavorites(gctx, fromTs)
		if err != nil {
			return err
		}
		result.Favorites = v
		return nil
	})
	g.Go(func() error {
		v, err := q.SummarizeLikes(gctx, db.SummarizeLikesParams{FromDay: fromDay, ToDay: toDay})
		if err != nil {
			return err
		}
		result.Likes = v
		return nil
	})
	g.Go(func() error {
		v, err := q.SummarizeLibraryGrowth(gctx, fromTs)
		if err != nil {
			return err
		}
		result.Growth = v
		return nil
	})
	g.Go(func() error {
		v, err := LoadDimensions(gctx, q, rng, now, "", "")
		if err != nil {
			return err
		}
		dimRows = v
		return nil
	})

	if err := g.Wait(); err != nil {
		return result, err
	}
	if result.Opens.Files > 0 {
		value := float64(result.Opens.Opens) / float64(result.Opens.Files)
		result.Average = &value
	}
	result.Window, result.MediaTypes, result.Sources = stats.SumDimensions(dimRows)
	return result, nil
}
