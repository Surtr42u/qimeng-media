package db

// perf_indexes_plan_test：migration 0033 扩展性能索引的查询计划锁定
// （ADR-0011「计划影响横向复查」常态化防回归落点）。
//
// 锁定 0033 四个索引生效且不触发启发式连接顺序反转：
//   - idx_timeline_tags_asset：ListTimelineTags 按 asset_id 走索引并免 ORDER BY 临时树；
//   - idx_assets_source：出处联想池走部分索引并免 GROUP BY 临时树；
//   - idx_authors_id_type：COS 分区 EXISTS 保持 asset_authors(asset_id=?) 驱动、
//     authors 走覆盖索引 (id=? AND type=?) 零回表，禁止翻转为先扫 authors(type=?)；
//   - idx_assets_content_sha256_cover：同指纹重复体检分组走覆盖索引且免 GROUP BY 临时树。

import "testing"

func TestPerfIndexes0033PlanLocked(t *testing.T) {
	conn := openMigratedDB(t)

	t.Run("ListTimelineTags", func(t *testing.T) {
		plan := explainPlan(t, conn, listTimelineTags, "asset-1")
		assertPlanShape(t, plan,
			[]string{"SEARCH timeline_tags USING INDEX idx_timeline_tags_asset (asset_id=?)"},
			[]string{"SCAN timeline_tags", "USE TEMP B-TREE FOR ORDER BY"})
	})

	t.Run("ListWeightedSourceSuggestionPool", func(t *testing.T) {
		plan := explainPlan(t, conn, listWeightedSourceSuggestionPool, "2026-11-26T00:00:00.000Z")
		assertPlanShape(t, plan,
			[]string{"SEARCH a USING INDEX idx_assets_source (source>?)"},
			[]string{"SCAN a\n", "USE TEMP B-TREE FOR GROUP BY"})
	})

	t.Run("AuthorsCosExistsUsesCoveringIndexWithoutJoinInversion", func(t *testing.T) {
		// FacetSourceCounts 参数序：media_type, characters_json, cos_work,
		// source, source_is_other, author_id, q_fts_match, q_json, favorite_subset, history_subset。
		plan := explainPlan(t, conn, facetSourceCounts,
			nil, nil, nil, nil, int64(0), nil, nil, nil, int64(0), int64(0))
		assertPlanShape(t, plan,
			[]string{
				"SEARCH aas USING COVERING INDEX sqlite_autoindex_asset_authors_1 (asset_id=?)",
				"SEARCH aus USING COVERING INDEX idx_authors_id_type (id=? AND type=?)",
			},
			[]string{
				"SEARCH aus USING COVERING INDEX idx_authors_type_id",
				"SEARCH aas USING COVERING INDEX sqlite_autoindex_asset_authors_1 (asset_id=? AND author_id=?)",
			})
	})

	t.Run("DuplicateGroupsCoveringIndex", func(t *testing.T) {
		const dupQuery = `
SELECT a.content_sha256,
       MAX(a.size_bytes) AS size_bytes,
       (COUNT(*) - 1) * MAX(a.size_bytes) AS reclaimable
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.content_sha256 IS NOT NULL
  AND a.content_sha256 <> ''
GROUP BY a.content_sha256
HAVING COUNT(*) >= 2
ORDER BY reclaimable DESC, a.content_sha256 ASC`
		plan := explainPlan(t, conn, dupQuery)
		assertPlanShape(t, plan,
			[]string{"SEARCH a USING COVERING INDEX idx_assets_content_sha256_cover (content_sha256>?)"},
			[]string{"USE TEMP B-TREE FOR GROUP BY"})
	})

	t.Run("SummarizeLibraryGrowthUsesCreatedIndex", func(t *testing.T) {
		plan := explainPlan(t, conn, summarizeLibraryGrowth, "2026-12-01T00:00:00.000Z")
		assertPlanShape(t, plan,
			[]string{"SEARCH a USING INDEX idx_assets_created (created_at>?)"},
			[]string{"SCAN a\n"})
	})

	t.Run("DetailStatsUseCoveringIndexes", func(t *testing.T) {
		evPlan := explainPlan(t, conn, summarizeAssetViewEvents, "asset-1")
		assertPlanShape(t, evPlan,
			[]string{"SEARCH view_events USING COVERING INDEX idx_view_events_recommend_cover (asset_id=?)"},
			[]string{"SCAN view_events"})
		lkPlan := explainPlan(t, conn, summarizeAssetLikes, "2026-12-29", "asset-1")
		assertPlanShape(t, lkPlan,
			[]string{"SEARCH likes USING COVERING INDEX sqlite_autoindex_likes_1 (asset_id=?)"},
			[]string{"SCAN likes"})
	})

	t.Run("SequenceGapsUsesDirectoryPrefixIndex", func(t *testing.T) {
		plan := explainPlan(t, conn, listAssetsForSequenceGaps,
			"lib-1", nil, nil, nil, "dirA/subB", int64(100))
		assertPlanShape(t, plan,
			[]string{"SEARCH a USING INDEX sqlite_autoindex_assets_2 (library_id=? AND rel_path>? AND rel_path<?)"},
			nil)
	})
}
