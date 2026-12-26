-- 0032_view_events_recommend_index.down：回滚推荐/联想冷算覆盖索引。
DROP INDEX IF EXISTS idx_view_events_recommend_cover;
