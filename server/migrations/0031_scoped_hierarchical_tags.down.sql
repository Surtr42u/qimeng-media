-- 0031_scoped_hierarchical_tags.down：安全回退 0031（恢复全局唯一 name 的扁平 tags 表、
-- asset_tags 外键与 0018 索引、以及 0002 FTS 触发器）。
--
-- 同样在 PRAGMA foreign_keys = ON 单事务内执行：先暂存再按 asset_tags -> tags 顺序删表重建，
-- 不使用 ALTER TABLE RENAME。若跨 scope 存在同名标签，优先保留 scope='video' 行（其余 scope
-- 以 INSERT OR IGNORE 回填），并仅回填指向留存 tags.id 的 asset_tags 行以保证外键完备。

DROP INDEX IF EXISTS idx_tags_scope_parent;
DROP INDEX IF EXISTS idx_asset_tags_tag;

CREATE TABLE tags_staging (
    id         TEXT NOT NULL,
    scope      TEXT NOT NULL,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL
);

INSERT INTO tags_staging (id, scope, name, created_at)
SELECT id, scope, name, created_at
FROM tags;

CREATE TABLE asset_tags_staging (
    asset_id   TEXT NOT NULL,
    tag_id     TEXT NOT NULL,
    created_at TEXT NOT NULL,
    origin     TEXT NOT NULL
);

INSERT INTO asset_tags_staging (asset_id, tag_id, created_at, origin)
SELECT asset_id, tag_id, created_at, origin
FROM asset_tags;

DROP TABLE asset_tags;
DROP TABLE tags;

CREATE TABLE tags (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL
);

CREATE TABLE asset_tags (
    asset_id   TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    tag_id     TEXT NOT NULL REFERENCES tags(id)         ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT '1970-01-01T00:00:00.000Z',
    origin     TEXT NOT NULL DEFAULT 'legacy',
    PRIMARY KEY (asset_id, tag_id)
);

INSERT INTO tags (id, name, created_at)
SELECT id, name, created_at
FROM tags_staging
WHERE scope = 'video';

INSERT OR IGNORE INTO tags (id, name, created_at)
SELECT id, name, created_at
FROM tags_staging
WHERE scope <> 'video';

INSERT OR IGNORE INTO asset_tags (asset_id, tag_id, created_at, origin)
SELECT s.asset_id, s.tag_id, s.created_at, s.origin
FROM asset_tags_staging s
JOIN tags t ON t.id = s.tag_id;

DROP TABLE asset_tags_staging;
DROP TABLE tags_staging;

CREATE INDEX idx_asset_tags_tag ON asset_tags (tag_id);

CREATE TRIGGER asset_tags_fts_ai AFTER INSERT ON asset_tags BEGIN
    DELETE FROM assets_fts WHERE rowid = (SELECT rowid FROM assets WHERE asset_id = NEW.asset_id);
    INSERT INTO assets_fts(rowid, all_text, asset_id)
    SELECT a.rowid, v.all_text, a.asset_id
    FROM assets a JOIN asset_search_text v ON v.asset_id = a.asset_id
    WHERE a.asset_id = NEW.asset_id;
END;

CREATE TRIGGER asset_tags_fts_ad AFTER DELETE ON asset_tags BEGIN
    DELETE FROM assets_fts WHERE rowid = (SELECT rowid FROM assets WHERE asset_id = OLD.asset_id);
    INSERT INTO assets_fts(rowid, all_text, asset_id)
    SELECT a.rowid, v.all_text, a.asset_id
    FROM assets a JOIN asset_search_text v ON v.asset_id = a.asset_id
    WHERE a.asset_id = OLD.asset_id;
END;

CREATE TRIGGER tags_fts_u AFTER UPDATE OF name ON tags BEGIN
    DELETE FROM assets_fts WHERE rowid IN (
        SELECT a.rowid FROM assets a JOIN asset_tags at ON at.asset_id = a.asset_id
        WHERE at.tag_id = OLD.id);
    INSERT INTO assets_fts(rowid, all_text, asset_id)
    SELECT a.rowid, v.all_text, a.asset_id
    FROM assets a
    JOIN asset_tags at ON at.asset_id = a.asset_id
    JOIN asset_search_text v ON v.asset_id = a.asset_id
    WHERE at.tag_id = OLD.id;
END;
