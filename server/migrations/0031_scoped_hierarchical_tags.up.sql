-- 0031_scoped_hierarchical_tags.up：双域内置层级标签体系与隐标签（ADR-0060，T-01）。
--
-- 本迁移由 golang-migrate 包在单事务内执行，运行库开启 PRAGMA foreign_keys = ON
-- （事务内 PRAGMA foreign_keys = OFF 为空操作）。asset_tags 存在引用 tags(id)
-- 的外键约束，故必须先暂存两表、先 DROP asset_tags 再 DROP tags，按原名重建两表并
-- 回填数据（参考 0028 模式，严禁使用 ALTER TABLE RENAME，避免 SQLite 3.25+ 重校验
-- 视图 asset_search_text 与 FTS 触发器报 no such table）。
--
-- 结构演进：
--   1. tags 升级为双域独立命名空间 + 层级树 + 隐标签：
--      - scope TEXT NOT NULL DEFAULT 'video' CHECK (scope IN ('video', 'image'))
--        （DEFAULT 'video' 保障存量与过渡期 3 列 INSERT 合法；存量标签全归 'video'）
--      - parent_id TEXT REFERENCES tags(id) ON DELETE SET NULL（最大 3 级深度与禁成环
--        由服务端 mediawrite/store 事务强制校验）
--      - hidden INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1))
--      - 唯一约束从 UNIQUE(name) 演进为 UNIQUE(scope, name)，允许 video/image 跨池同名共存
--   2. asset_tags 原样重建（完整保留 0001/0004/0016 全部 4 列：asset_id/tag_id/created_at/origin）；
--   3. 重建索引 idx_tags_scope_parent(scope, parent_id, name) 与 idx_asset_tags_tag(tag_id)（原 0018）；
--   4. 原样重建 0002_search_fts 中的 asset_tags_fts_ai / asset_tags_fts_ad / tags_fts_u 三个触发器，
--      保证全文搜索跨视频/图集与隐标签持续同步。

CREATE TABLE tags_staging (
    id         TEXT NOT NULL,
    name       TEXT NOT NULL,
    created_at TEXT NOT NULL
);

INSERT INTO tags_staging (id, name, created_at)
SELECT id, name, created_at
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
    scope      TEXT NOT NULL DEFAULT 'video' CHECK (scope IN ('video', 'image')),
    name       TEXT NOT NULL,
    parent_id  TEXT REFERENCES tags(id) ON DELETE SET NULL,
    hidden     INTEGER NOT NULL DEFAULT 0 CHECK (hidden IN (0, 1)),
    created_at TEXT NOT NULL,
    UNIQUE (scope, name)
);

CREATE TABLE asset_tags (
    asset_id   TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    tag_id     TEXT NOT NULL REFERENCES tags(id)         ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT '1970-01-01T00:00:00.000Z',
    origin     TEXT NOT NULL DEFAULT 'legacy',
    PRIMARY KEY (asset_id, tag_id)
);

INSERT INTO tags (id, scope, name, parent_id, hidden, created_at)
SELECT id, 'video', name, NULL, 0, created_at
FROM tags_staging;

INSERT INTO asset_tags (asset_id, tag_id, created_at, origin)
SELECT asset_id, tag_id, created_at, origin
FROM asset_tags_staging;

DROP TABLE asset_tags_staging;
DROP TABLE tags_staging;

CREATE INDEX idx_tags_scope_parent ON tags (scope, parent_id, name);
CREATE INDEX idx_asset_tags_tag    ON asset_tags (tag_id);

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
