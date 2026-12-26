package db

// recommend_plan_test：推荐冷算与空态加权联想池的 view_events 查询计划锁定
// （migration 0032，ADR-0011「计划影响横向复查」）。
//
// 锁定 0032 覆盖索引 idx_view_events_recommend_cover
// (asset_id, day, kind, seconds, started_at) 生效：
//   - ListAssetsRecommendInput / ListAssetsRecommendCandidateInput 走覆盖索引零回表；
//   - ListDatedViewEventsForRecommend / ListDatedViewEventsForAssets 走覆盖索引且
//     借 (asset_id, day) 前缀消除 GROUP BY / ORDER BY 临时 B-tree（稀疏变体还以
//     asset_id=? AND day>? 直接跳过 day IS NULL 历史行）；
//   - 六支 ListWeighted*SuggestionPool 的 asset_events CTE 全部走覆盖索引零回表。

import "testing"

func TestRecommendViewEventsPlanLocked(t *testing.T) {
	conn := openMigratedDB(t)

	t.Run("ListAssetsRecommendInput", func(t *testing.T) {
		plan := explainPlan(t, conn, listAssetsRecommendInput, "2026-12-26", nil, int64(0))
		assertPlanShape(t, plan,
			[]string{
				"SCAN v USING COVERING INDEX idx_view_events_recommend_cover",
			},
			[]string{
				"SCAN v USING INDEX idx_view_events_asset",
				"USE TEMP B-TREE FOR GROUP BY",
			})
	})

	t.Run("ListAssetsRecommendCandidateInput", func(t *testing.T) {
		plan := explainPlan(t, conn, listAssetsRecommendCandidateInput, "2026-12-26", "video", int64(1))
		assertPlanShape(t, plan,
			[]string{
				"SEARCH v USING COVERING INDEX idx_view_events_recommend_cover (asset_id=?)",
			},
			[]string{
				"SEARCH v USING INDEX idx_view_events_asset",
				"USE TEMP B-TREE FOR GROUP BY",
			})
	})

	t.Run("ListDatedViewEventsForRecommend", func(t *testing.T) {
		plan := explainPlan(t, conn, listDatedViewEventsForRecommend)
		assertPlanShape(t, plan,
			[]string{
				"SCAN v USING COVERING INDEX idx_view_events_recommend_cover",
			},
			[]string{
				"SCAN v USING INDEX idx_view_events_asset",
				"USE TEMP B-TREE FOR GROUP BY",
				"USE TEMP B-TREE FOR ORDER BY",
			})
	})

	t.Run("ListDatedViewEventsForAssets", func(t *testing.T) {
		plan := explainPlan(t, conn, listDatedViewEventsForAssets, `["a1","a2"]`)
		assertPlanShape(t, plan,
			[]string{
				"SEARCH v USING COVERING INDEX idx_view_events_recommend_cover (asset_id=? AND day>?)",
			},
			[]string{
				"SEARCH v USING INDEX idx_view_events_asset",
				"USE TEMP B-TREE FOR GROUP BY",
				"USE TEMP B-TREE FOR ORDER BY",
			})
	})
}

func TestWeightedSuggestionPoolsViewEventsPlanLocked(t *testing.T) {
	conn := openMigratedDB(t)
	pools := []struct {
		name  string
		query string
	}{
		{"source", listWeightedSourceSuggestionPool},
		{"character", listWeightedCharacterSuggestionPool},
		{"cosAuthor", listWeightedCosAuthorSuggestionPool},
		{"cosWork", listWeightedCosWorkSuggestionPool},
		{"author", listWeightedAuthorSuggestionPool},
		{"tag", listWeightedTagSuggestionPool},
	}
	for _, pool := range pools {
		t.Run(pool.name, func(t *testing.T) {
			plan := explainPlan(t, conn, pool.query, "2026-11-26T00:00:00.000Z")
			assertPlanShape(t, plan,
				[]string{
					"SCAN v USING COVERING INDEX idx_view_events_recommend_cover",
				},
				[]string{
					"SCAN v USING INDEX idx_view_events_asset",
				})
		})
	}
}
