-- 0028_source_character_truth: 出处/角色真相化与库级媒体类型白名单（Phase 5 D-12 / D-18）。
--
-- 本迁移由 golang-migrate 包在单事务内执行，包含三项演进：
-- 1. assets 新增 source_origin：
--    - 'inferred'（默认）：由扫描器、词表与命名规约自动推断，随重扫、改名与引擎自愈刷新；
--    - 'explicit'：由人工或 AI 显式标注的出处/角色真相，重扫、改名与引擎自愈永不覆盖，
--      仅在显式重置回 'inferred' 后才恢复自动推断。
-- 2. asset_characters 演进为携带非空 source_name：
--    - source_name TEXT NOT NULL DEFAULT ''（严禁 NULL；存量按 COALESCE(assets.source, '') 回填）；
--    - 复合主键升级为 (asset_id, source_name, character_name)，支持单资产携带跨出处同名角色；
--    - 保留既有 created_at/origin 溯源列（0016）；
--    - 先 DROP 依赖视图 asset_search_text，再 DROP 旧表、RENAME 新表并原样重建
--      asset_search_text 与 asset_characters_fts_ai / asset_characters_fts_ad 触发器
--      （规避 SQLite 3.25+ RENAME 校验视图报 no such table: main.asset_characters）；
--    - 补齐两组复合覆盖索引：
--        * idx_asset_characters_source_char_asset (source_name, character_name, asset_id)
--        * idx_asset_characters_char_source_asset (character_name, source_name, asset_id)
--      服务角色 facets 跨出处消歧分组、按角色/出处反查与 browse/facets EXISTS 探测，
--      避免全表扫描退化（计划由 store/migration_0028_test.go EXPLAIN 断言锁定）。
-- 3. libraries 新增可选列 allowed_media_types（D-18）：
--    - TEXT NOT NULL DEFAULT ''（与 libraries 既有全列 NOT NULL 风格对齐）；
--    - 空串 '' 表示不限制媒体类型（允许 image / animated_image / video 全部类型）；
--    - 非空存储库级媒体类型白名单（如规范 JSON 数组 '["image","animated_image"]' 或逗号分隔列表），
--      由 P5-3 上传/入库魔数头硬拦截全端消费。

ALTER TABLE assets
ADD COLUMN source_origin TEXT NOT NULL DEFAULT 'inferred'
    CHECK (source_origin IN ('inferred', 'explicit'));

CREATE TABLE asset_characters_new (
    asset_id       TEXT NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    source_name    TEXT NOT NULL DEFAULT '',
    character_name TEXT NOT NULL,
    created_at     TEXT,
    origin         TEXT NOT NULL DEFAULT 'legacy',
    PRIMARY KEY (asset_id, source_name, character_name)
);

INSERT INTO asset_characters_new (asset_id, source_name, character_name, created_at, origin)
SELECT
    ac.asset_id,
    COALESCE(a.source, ''),
    ac.character_name,
    ac.created_at,
    ac.origin
FROM asset_characters ac
JOIN assets a ON a.asset_id = ac.asset_id;

DROP VIEW IF EXISTS asset_search_text;
DROP TABLE asset_characters;
ALTER TABLE asset_characters_new RENAME TO asset_characters;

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

CREATE INDEX idx_asset_characters_source_char_asset
    ON asset_characters (source_name, character_name, asset_id);

CREATE INDEX idx_asset_characters_char_source_asset
    ON asset_characters (character_name, source_name, asset_id);

ALTER TABLE libraries
ADD COLUMN allowed_media_types TEXT NOT NULL DEFAULT '';
