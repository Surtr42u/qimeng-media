DROP TABLE IF EXISTS asset_merges;
DROP INDEX IF EXISTS idx_file_intents_created_at;
DROP TABLE IF EXISTS file_intents;
DROP INDEX IF EXISTS idx_assets_size_bytes;
DROP INDEX IF EXISTS idx_assets_content_sha256;
ALTER TABLE assets DROP COLUMN content_version;
ALTER TABLE assets DROP COLUMN content_sha256;
