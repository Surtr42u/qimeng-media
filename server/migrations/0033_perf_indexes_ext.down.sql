-- 0033 回退：删除 0033 新增的四个性能索引，不影响表结构与既有索引。
DROP INDEX IF EXISTS idx_assets_content_sha256_cover;
DROP INDEX IF EXISTS idx_authors_id_type;
DROP INDEX IF EXISTS idx_assets_source;
DROP INDEX IF EXISTS idx_timeline_tags_asset;
