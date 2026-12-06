-- 0028_source_character_truth.down: 安全回退 0028（恢复 asset_characters 旧主键与 FTS 触发器，
-- 删除新增复合索引、libraries.allowed_media_types 与 assets.source_origin）。

DROP INDEX IF EXISTS idx_asset_characters_char_source_asset;
DROP INDEX IF EXISTS idx_asset_characters_source_char_asset;

CREATE TABLE asset_characters_old (
    asset_id       TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    character_name TEXT NOT NULL,
    created_at     TEXT,
    origin         TEXT NOT NULL DEFAULT 'legacy',
    PRIMARY KEY (asset_id, character_name)
);

INSERT OR IGNORE INTO asset_characters_old (asset_id, character_name, created_at, origin)
SELECT asset_id, character_name, created_at, origin
FROM asset_characters
ORDER BY source_name, character_name;

DROP VIEW IF EXISTS asset_search_text;
DROP TABLE asset_characters;
ALTER TABLE asset_characters_old RENAME TO asset_characters;

CREATE VIEW asset_search_text AS
SELECT
    a.asset_id,
    a.file_name || ' '
    || trim(substr(a.rel_path, 1, length(a.rel_path) - length(a.file_name)), '/') || ' '
    || COALESCE((SELECT group_concat(t.name, ' ')
                 FROM asset_tags at JOIN tags t ON t.id = at.tag_id
                 WHERE at.asset_id = a.asset_id), '') || ' '
    || COALESCE((SELECT group_concat(c.character_name, ' ')
                 FROM asset_characters c
                 WHERE c.asset_id = a.asset_id), '') || ' '
    || COALESCE((SELECT group_concat(au.display_name, ' ')
                 FROM asset_authors aa JOIN authors au ON au.id = aa.author_id
                 WHERE aa.asset_id = a.asset_id), '') || ' '
    || COALESCE(a.source, '')
    AS all_text
FROM assets a;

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
