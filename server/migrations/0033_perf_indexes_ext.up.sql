-- 0033：补齐时间轴标签、出处筛选、作者类型覆盖与同指纹查重覆盖索引（ADR-0011）。
--
-- 背景与设计（已对全部 147 条 sqlc 查询与去重查询做 EXPLAIN QUERY PLAN 前后对比）：
--   1. idx_timeline_tags_asset (asset_id, time_millis, id)：
--      0001 的 timeline_tags 缺少外键与排序索引，资产详情查询与 DELETE CASCADE
--      均全表扫描；复合列序同时满足 WHERE asset_id = ? ORDER BY time_millis ASC, id ASC，
--      消除全表扫与排序临时 B-tree。
--   2. idx_assets_source (source) WHERE source IS NOT NULL：
--      服务出处筛选、suggestions 出处存在性探测与非空 source 聚合，跳过大量 NULL 行并消除
--      listWeightedSourceSuggestionPool / randomSourceSuggestionPool 的 GROUP BY / DISTINCT 临时树。
--   3. idx_authors_id_type (id, type)：
--      刻意采用 (id, type) 而非 (type, id)（ADR-0011 计划横向复查结论）：
--      在无 sqlite_stat1 的启发式 planner 下，(type, id) 会将全仓 20+ 条
--      EXISTS (SELECT 1 FROM asset_authors aa JOIN authors au ON au.id = aa.author_id
--      WHERE aa.asset_id = a.asset_id AND au.type = 'cos') 的连接顺序翻转为先扫全部
--      type='cos' 作者再逐个探测 asset_authors（与 0013 事故同源的启发式陷阱）；
--      改用 (id, type) 后外层稳定保持 asset_authors(asset_id=?)，内层由主键回表升级为
--      COVERING INDEX idx_authors_id_type (id=? AND type=?) 零回表，同时消除
--      facetAuthorCounts 的 GROUP BY 临时树。
--   4. idx_assets_content_sha256_cover (content_sha256, library_id, size_bytes)
--      WHERE content_sha256 IS NOT NULL AND content_sha256 <> ''：
--      覆盖同指纹重复体检（ListDuplicateGroups）的 GROUP BY content_sha256 与
--      library_id/size_bytes 聚合，跳过尚未补算的 NULL/空串行，零回表且免 GROUP BY 临时树。
--   5. 仅增量建索引，不改动历史迁移与既有索引；view_events 零变动，既有
--      history_plan_test.go 与 recommend_plan_test.go 计划全部零回归。

CREATE INDEX idx_timeline_tags_asset
    ON timeline_tags (asset_id, time_millis, id);

CREATE INDEX idx_assets_source
    ON assets (source)
    WHERE source IS NOT NULL;

CREATE INDEX idx_authors_id_type
    ON authors (id, type);

CREATE INDEX idx_assets_content_sha256_cover
    ON assets (content_sha256, library_id, size_bytes)
    WHERE content_sha256 IS NOT NULL AND content_sha256 <> '';
