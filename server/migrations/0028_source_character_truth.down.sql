-- 0028_source_character_truth.down: 安全回退 0028（恢复 asset_characters 旧主键与 FTS 触发器，
-- 删除新增复合索引、libraries.allowed_media_types 与 assets.source_origin）。

DROP INDEX IF EXISTS idx_asset_characters_char_source_asset;
DROP INDEX IF EXISTS idx_asset_characters_source_char_asset;

CREATE TABLE asset_characters_staging (
    asset_id       TEXT NOT NULL,
    character_name TEXT NOT NULL,
    created_at     TEXT,
    origin         TEXT NOT NULL DEFAULT 'legacy'
);

INSERT INTO asset_characters_staging (asset_id, character_name, created_at, origin)
SELECT asset_id, character_name, created_at, origin
FROM asset_characters
ORDER BY source_name, character_name;

DROP TABLE asset_characters;

CREATE TABLE asset_characters (
    asset_id       TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    character_name TEXT NOT NULL,
    created_at     TEXT,
    origin         TEXT NOT NULL DEFAULT 'legacy',
    PRIMARY KEY (asset_id, character_name)
);

INSERT OR IGNORE INTO asset_characters (asset_id, character_name, created_at, origin)
SELECT asset_id, character_name, created_at, origin
FROM asset_characters_staging;

DROP TABLE asset_characters_staging;

CREATE TRIGGER asset_characters_fts_ai AFTER INSERT ON asset_characters BEGIN
    DELETE FROM assets_fts WHERE rowid = (SELECT rowid FROM assets WHERE asset_id = NEW.asset_id);
    INSERT INTO assets_fts(rowid, all_text, asset_id)
    SELECT a.rowid, v.all_text, a.asset_id
    FROM assets a JOIN asset_search_text v ON v.asset_id = a.asset_id
    WHERE a.asset_id = NEW.asset_id;
END;

CREATE TRIGGER asset_characters_fts_ad AFTER DELETE ON asset_characters BEGIN
    DELETE FROM assets_fts WHERE rowid = (SELECT rowid FROM assets WHERE asset_id = OLD.asset_id);
    INSERT INTO assets_fts(rowid, all_text, asset_id)
    SELECT a.rowid, v.all_text, a.asset_id
    FROM assets a JOIN asset_search_text v ON v.asset_id = a.asset_id
    WHERE a.asset_id = OLD.asset_id;
END;

ALTER TABLE libraries DROP COLUMN allowed_media_types;
ALTER TABLE assets DROP COLUMN source_origin;
