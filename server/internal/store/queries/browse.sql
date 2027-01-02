-- browse queries (M1 httpapi browse loop: filtered/sorted/paginated asset
-- list, detail assembly, engagement writes).
-- ASCII-only comments here; see assets.sql header note (sqlc v1.31.1
-- multi-byte comment parser bug) and migrations/0001_init.up.sql for
-- Chinese explanations.
--
-- ============ Why this file looks the way it does ============
-- The sqlc v1.31.1 SQLite parser was probed in a lab before writing
-- these queries; the shapes below are exactly the subset it accepts:
--   1. Parameter macros must use the BARE form sqlc.arg(x)/sqlc.narg(x).
--      The "?sqlc.arg(x)" prefix form from the docs fails to parse.
--   2. A parameter may not be the subject of CASE ... WHEN; it must sit
--      inside a WHEN comparison (CASE WHEN sqlc.arg(sort) = 'name' ...).
--      Exception: CASE sqlc.narg(x) WHEN 'lit' (parameter as subject)
--      parses when every branch is a literal test.
--   3. WHERE cannot reference derived-table/CTE aliases ("table alias
--      does not exist"). Candidate filters/cursors therefore still
--      reference base table a and repeat scalar subqueries / CASE.
--      A plain page CTE with ORDER BY/LIMIT plus an OUTER JOIN is
--      supported: enrich only selected rows in the same SQL snapshot.
--      AS MATERIALIZED is NOT parsed by the pinned sqlc version;
--      LIMIT + outer join supplies the flattening boundary instead.
--   4. sqlc.arg() inside ORDER BY is NOT macro-expanded (left verbatim
--      in the generated SQL, which would crash SQLite at runtime) ->
--      sort DIRECTION is baked into two query variants (Asc/Desc)
--      instead of being a runtime parameter. ORDER BY may reference
--      SELECT-projection aliases, which the sort_key column uses.
--   5. Same leak inside GROUP BY (verified 2026-10-10 while adding
--      CountAssetsByLocalDay): the macro survives verbatim into the
--      generated SQL -> `near "(": syntax error` at runtime. GROUP BY
--      must reference the SELECT-projection alias instead. Same family
--      as the HAVING leak recorded in history.sql (macro kept verbatim
--      AND the parameter dropped from the generated struct).
--
-- ============ Sorting design ============
-- 7 sort keys (openapi sort enum) collapse into ONE TEXT "sort_key"
-- expression per query:
--   - TEXT keys (fileDate=mtime / addedDate=created_at) pass through:
--     the store-wide RFC3339-ms format keeps lexicographic order ==
--     chronological order by design.
--   - Natural-order filename key (name) goes through the deterministic
--     SQLite scalar function qimeng_natural_sort_key(a.file_name)
--     (internal/store/natsort): digit-run natural order + ASCII case-
--     folding + raw-name tie-break, compatible with (sort_key, asset_id)
--     keyset pagination without schema migration.
--   - INTEGER keys (sizeBytes / viewCount / playCount) go through
--     printf('%020d', n): counts and sizes are >= 0 and fit in 20
--     digits, so numeric order == lexicographic order.
-- The unified TEXT key makes the keyset cursor generic: the cursor is
-- just (sort_key, asset_id) of the last row of the previous page.
-- 'default' falls back to addedDate for M1 (the real default sort is
-- the recommendation algorithm, which lands with M2/M3).
--   [2026-09-17 superseded] 'default' no longer reaches this CASE: the
--   /assets handler aliases sort=default to the fileDate tier first
--   (DOMAIN_RULES 3 -- "default"=file mtime). 'addedDate' still hits the
--   ELSE below as the explicit added-at tier.
--   (NOTE: keep this comment ASCII-only -- sqlc v1.31.1's SQLite parser
--   fails on non-ASCII bytes in the pre-query header region, which made
--   the whole file un-regeneratable between 2026-09-17 and 2026-09-20;
--   found while regenerating for audit R1.)
--
-- ============ Cursor predicate ============
-- Strict tuple comparison (sort_key, asset_id) < (or >) the cursor,
-- expanded row-value form, mirroring ListAssetsAfterCursor in
-- assets.sql. The sort_key CASE expression is repeated inline because
-- of parser rule 3 above -- THE INLINE COPIES MUST STAY IDENTICAL TO
-- THE PROJECTION COPY.
--
-- ============ Performance note ============
-- Sort/filter counts must run on candidates; page display enrichment
-- runs AFTER LIMIT. Only fields consumed by listRowView are projected
-- (keep their order/types aligned so Go conversions detect drift).
-- Plain file-date library/COS pages use browse_date.sql's indexed path;
-- every other filter falls back to this complete filter matrix.

-- name: ListAssetsFilteredDesc :many
WITH page AS (
SELECT a.asset_id,
    CASE
        WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
        WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
        WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
        WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v2 WHERE v2.asset_id = a.asset_id AND v2.kind = 'open'))
        WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v3 WHERE v3.asset_id = a.asset_id AND v3.kind = 'play'))
        -- favoriteAt: favorites.created_at (only meaningful with
        -- favorite=true; no-favorite row -> NULL key sorts to the end).
        WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
        ELSE a.created_at
    END AS sort_key
FROM assets a
WHERE
    -- library kill-switch: disabled libraries vanish from browse/search/
    -- recommend lists; all records are kept (migration 0007, adr/0012)
    EXISTS (SELECT 1 FROM libraries le
                WHERE le.id = a.library_id AND le.enabled = 1)
    AND (sqlc.narg(library_id) IS NULL OR a.library_id = sqlc.narg(library_id))
    AND (sqlc.narg(media_type) IS NULL OR a.media_type = sqlc.narg(media_type))
    -- "no source group" is stored as NULL; the caller translates the
    -- user-facing OTHER bucket into source_is_other = 1 (keeps SQL
    -- literals ASCII for parser safety, see file header). The OTHER
    -- bucket is regular-only: COS assets never enter the source system
    -- (enrich.go: cos libraries skip SourceMatcher), so a cos-linked
    -- asset with NULL source is NOT "other" -- old-app groupBySource
    -- filtered !isCosFile before grouping. Multi-value form (protocol
    -- 2026-09-09): sources_json = JSON array of source names, ANY match
    -- within the dimension (OR), AND with every other dimension; both
    -- slots empty = filter off; single value = one-element array.
    AND ((sqlc.narg(sources_json) IS NULL AND sqlc.arg(source_is_other) = 0)
         OR (sqlc.arg(source_is_other) = 1 AND a.source IS NULL
             AND NOT EXISTS (
                 SELECT 1 FROM asset_authors aaoth
                 JOIN authors auoth ON auoth.id = aaoth.author_id
                 WHERE aaoth.asset_id = a.asset_id AND auoth.type = 'cos'))
         OR a.source IN (SELECT value FROM json_each(sqlc.narg(sources_json))))
    -- COS partition. Three-way switch shared by the browse default and the
    -- album partition pills (DOMAIN_RULES 6 isolation, migration 0008):
    --   include_cos = 1 -> no restriction (all partition);
    --   cos_only    = 1 -> asset MUST link a cos author (cos partition);
    --   both 0         -> asset must NOT link a cos author (regular, the
    --                     historical default: COS never enters the regular
    --                     browse stream).
    AND (sqlc.arg(include_cos) = 1
         OR (sqlc.arg(cos_only) = 1 AND EXISTS (
             SELECT 1 FROM asset_authors aacos
             JOIN authors aucos ON aucos.id = aacos.author_id
             WHERE aacos.asset_id = a.asset_id AND aucos.type = 'cos'))
         OR (sqlc.arg(cos_only) = 0 AND NOT EXISTS (
             SELECT 1 FROM asset_authors aa
             JOIN authors au ON au.id = aa.author_id
             WHERE aa.asset_id = a.asset_id AND au.type = 'cos')))
    -- COS work (migration 0008): second path segment of `author/work/file`.
    -- The album character pill lists these under the cos partition (old-app
    -- "COS character = work directory name", GUIDE_ALGORITHM). Multi-value
    -- (protocol 2026-09-09): JSON array, ANY match within the dimension.
    AND (sqlc.narg(cos_works_json) IS NULL OR a.cos_work IN (SELECT value FROM json_each(sqlc.narg(cos_works_json))))
    -- character filter (protocol 2026-09-09): characters_json is a JSON
    -- array of COMBOS; each combo is an array of canonical names ('a+b'
    -- split by the caller) and must be FULLY attached (multi-character
    -- group semantics); ANY combo matching = asset in (OR across combos).
    AND (sqlc.narg(characters_json) IS NULL OR EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(characters_json)) combo
        WHERE NOT EXISTS (
            SELECT 1 FROM json_each(combo.value) c
            WHERE NOT EXISTS (
                SELECT 1 FROM asset_characters ac
                WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))))
    AND (sqlc.narg(author_id) IS NULL OR EXISTS (
        SELECT 1 FROM asset_authors aa2
        WHERE aa2.asset_id = a.asset_id AND aa2.author_id = sqlc.narg(author_id)))
    -- tag filter (nested JSON array of subtree tag-ID groups, ADR-0060):
    -- each selected tag expands server-side to [tagId, ...descendantIds];
    -- exact = EVERY group matches at least one tag ID in that group;
    -- fuzzy = ANY group matches at least one tag ID in that group.
    AND (sqlc.narg(tag_ids_json) IS NULL OR (
        CASE WHEN sqlc.arg(tag_mode) = 'exact' THEN
            NOT EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE NOT EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        ELSE
            EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        END))
    AND (sqlc.narg(favorite) IS NULL OR (
        CASE WHEN sqlc.narg(favorite) = 1 THEN
            EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        END))
    -- liked filter (DOMAIN_RULES 5): asset liked on ANY day = likes table
    -- has at least one row; same shape as the favorite filter above (and
    -- keep in sync across the three queries in this file).
    AND (sqlc.narg(liked) IS NULL OR (
        CASE WHEN sqlc.narg(liked) = 1 THEN
            EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        END))
    -- file-date window: TEXT comparison against the RFC3339-ms format;
    -- boundaries precomputed by the caller (dateFrom -> T00:00:00.000Z,
    -- dateTo -> T23:59:59.999Z).
    AND (sqlc.narg(mtime_from) IS NULL OR a.mtime >= sqlc.narg(mtime_from))
    AND (sqlc.narg(mtime_to) IS NULL OR a.mtime <= sqlc.narg(mtime_to))
    AND (sqlc.narg(year_from) IS NULL OR a.mtime >= printf('%04d-01-01T00:00:00.000Z', sqlc.narg(year_from)))
    AND (sqlc.narg(year_to) IS NULL OR a.mtime <= printf('%04d-12-31T23:59:59.999Z', sqlc.narg(year_to)))
    -- viewRange / playRange buckets (DOMAIN_RULES 3 literal boundaries:
    -- low = 1-5, mid = 5-20 -- the value 5 falls in both, by the book).
    AND (sqlc.narg(view_range) IS NULL OR (
        CASE sqlc.narg(view_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') > 20
            ELSE 1
        END))
    AND (sqlc.narg(play_range) IS NULL OR (
        CASE sqlc.narg(play_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') > 20
            ELSE 1
        END))
    -- sizeRange buckets; MB = 1024*1024 (file-size convention).
    AND (sqlc.narg(size_range) IS NULL OR (
        CASE sqlc.narg(size_range)
            WHEN 'lt1m'    THEN a.size_bytes < 1048576
            WHEN 'm1to10'  THEN a.size_bytes >= 1048576 AND a.size_bytes < 10485760
            WHEN 'm10to50' THEN a.size_bytes >= 10485760 AND a.size_bytes < 52428800
            WHEN 'gt50m'   THEN a.size_bytes >= 52428800
            ELSE 1
        END))
    -- Full-text search (DOMAIN_RULES 3): optional FTS5 trigram MATCH pre-filter
    -- narrows candidates to rowids matching eligible >=3-rune literal phrases
    -- before exact qimeng_search_token verification preserves digit/bracket rules.
    AND (sqlc.narg(q_fts_match) IS NULL OR a.rowid IN (
        SELECT rowid FROM assets_fts WHERE all_text MATCH sqlc.narg(q_fts_match)))
    AND (sqlc.narg(q_json) IS NULL OR NOT EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(q_json)) qk
        WHERE NOT EXISTS (
            SELECT 1 FROM assets_fts f
            WHERE f.rowid = a.rowid
              AND qimeng_search_token(f.all_text, qk.value) = 1)))
    -- directory filter (openapi GET /assets directory param; direct children only).
    -- Sargable CASE bounds enable (library_id, rel_path) index range seeks for
    -- non-empty directories while preserving exact direct-child semantics.
    AND a.rel_path >= CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN '' ELSE sqlc.narg(directory) || '/' END
    AND a.rel_path < CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN char(1114111) ELSE sqlc.narg(directory) || '0' END
    AND (sqlc.narg(directory) IS NULL
         OR a.rel_path = CASE
             WHEN sqlc.narg(directory) = '' THEN a.file_name
             ELSE sqlc.narg(directory) || '/' || a.file_name
         END)
    -- Phase 5 D-18 inbox/AI filters: missing_author (1=no authors, 0=has author),
    -- source_origin ('inferred' or 'explicit'), added_since (RFC3339-ms UTC floor).
    AND (sqlc.narg(missing_author) IS NULL OR (
        CASE WHEN sqlc.narg(missing_author) = 1 THEN
            NOT EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        ELSE
            EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(source_origin) IS NULL OR a.source_origin = sqlc.narg(source_origin))
    AND (sqlc.narg(added_since) IS NULL OR a.created_at >= sqlc.narg(added_since))
    -- keyset cursor (DESC variant): strict (sort_key, asset_id) tuple
    -- comparison. The sort_key CASE repeats inline (parser rule 3).
    AND (sqlc.narg(cursor_key) IS NULL
        OR (CASE
                WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
                WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
                WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
                WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v6 WHERE v6.asset_id = a.asset_id AND v6.kind = 'open'))
                WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v7 WHERE v7.asset_id = a.asset_id AND v7.kind = 'play'))
                WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
                ELSE a.created_at
            END) < sqlc.narg(cursor_key)
        OR ((CASE
                WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
                WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
                WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
                WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v6 WHERE v6.asset_id = a.asset_id AND v6.kind = 'open'))
                WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v7 WHERE v7.asset_id = a.asset_id AND v7.kind = 'play'))
                WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
                ELSE a.created_at
            END) = sqlc.narg(cursor_key)
            AND a.asset_id < sqlc.narg(cursor_id)))
ORDER BY sort_key DESC, a.asset_id DESC
LIMIT sqlc.arg(row_limit)
)
SELECT
    a.asset_id, a.file_name, a.media_type, a.size_bytes, a.mtime,
    a.created_at, a.source, a.source_origin, a.cos_work,
    EXISTS(SELECT 1 FROM favorites fv WHERE fv.asset_id = a.asset_id) AS is_favorite,
    (SELECT COUNT(*) FROM likes l WHERE l.asset_id = a.asset_id) AS like_count,
    a.duration_ms, page.sort_key AS sort_key
FROM page JOIN assets a ON a.asset_id = page.asset_id
ORDER BY page.sort_key DESC, a.asset_id DESC;

-- name: ListAssetsFilteredAsc :many
WITH page AS (
SELECT a.asset_id,
    CASE
        WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
        WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
        WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
        WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v2 WHERE v2.asset_id = a.asset_id AND v2.kind = 'open'))
        WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v3 WHERE v3.asset_id = a.asset_id AND v3.kind = 'play'))
        -- favoriteAt: favorites.created_at (only meaningful with
        -- favorite=true; no-favorite row -> NULL key sorts to the end).
        WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
        ELSE a.created_at
    END AS sort_key
FROM assets a
WHERE
    -- library kill-switch: disabled libraries vanish from browse/search/
    -- recommend lists; all records are kept (migration 0007, adr/0012)
    EXISTS (SELECT 1 FROM libraries le
                WHERE le.id = a.library_id AND le.enabled = 1)
    AND (sqlc.narg(library_id) IS NULL OR a.library_id = sqlc.narg(library_id))
    AND (sqlc.narg(media_type) IS NULL OR a.media_type = sqlc.narg(media_type))
    AND ((sqlc.narg(sources_json) IS NULL AND sqlc.arg(source_is_other) = 0)
         OR (sqlc.arg(source_is_other) = 1 AND a.source IS NULL
             AND NOT EXISTS (
                 SELECT 1 FROM asset_authors aaoth
                 JOIN authors auoth ON auoth.id = aaoth.author_id
                 WHERE aaoth.asset_id = a.asset_id AND auoth.type = 'cos'))
         OR a.source IN (SELECT value FROM json_each(sqlc.narg(sources_json))))
    -- COS partition. Three-way switch shared by the browse default and the
    -- album partition pills (DOMAIN_RULES 6 isolation, migration 0008):
    --   include_cos = 1 -> no restriction (all partition);
    --   cos_only    = 1 -> asset MUST link a cos author (cos partition);
    --   both 0         -> asset must NOT link a cos author (regular, the
    --                     historical default: COS never enters the regular
    --                     browse stream).
    AND (sqlc.arg(include_cos) = 1
         OR (sqlc.arg(cos_only) = 1 AND EXISTS (
             SELECT 1 FROM asset_authors aacos
             JOIN authors aucos ON aucos.id = aacos.author_id
             WHERE aacos.asset_id = a.asset_id AND aucos.type = 'cos'))
         OR (sqlc.arg(cos_only) = 0 AND NOT EXISTS (
             SELECT 1 FROM asset_authors aa
             JOIN authors au ON au.id = aa.author_id
             WHERE aa.asset_id = a.asset_id AND au.type = 'cos')))
    -- COS work (migration 0008): second path segment of `author/work/file`.
    -- The album character pill lists these under the cos partition (old-app
    -- "COS character = work directory name", GUIDE_ALGORITHM).
    AND (sqlc.narg(cos_works_json) IS NULL OR a.cos_work IN (SELECT value FROM json_each(sqlc.narg(cos_works_json))))
    AND (sqlc.narg(characters_json) IS NULL OR EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(characters_json)) combo
        WHERE NOT EXISTS (
            SELECT 1 FROM json_each(combo.value) c
            WHERE NOT EXISTS (
                SELECT 1 FROM asset_characters ac
                WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))))
    AND (sqlc.narg(author_id) IS NULL OR EXISTS (
        SELECT 1 FROM asset_authors aa2
        WHERE aa2.asset_id = a.asset_id AND aa2.author_id = sqlc.narg(author_id)))
    AND (sqlc.narg(tag_ids_json) IS NULL OR (
        CASE WHEN sqlc.arg(tag_mode) = 'exact' THEN
            NOT EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE NOT EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        ELSE
            EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        END))
    AND (sqlc.narg(favorite) IS NULL OR (
        CASE WHEN sqlc.narg(favorite) = 1 THEN
            EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        END))
    -- liked filter (DOMAIN_RULES 5): asset liked on ANY day = likes table
    -- has at least one row; same shape as the favorite filter above (and
    -- keep in sync across the three queries in this file).
    AND (sqlc.narg(liked) IS NULL OR (
        CASE WHEN sqlc.narg(liked) = 1 THEN
            EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(mtime_from) IS NULL OR a.mtime >= sqlc.narg(mtime_from))
    AND (sqlc.narg(mtime_to) IS NULL OR a.mtime <= sqlc.narg(mtime_to))
    AND (sqlc.narg(year_from) IS NULL OR a.mtime >= printf('%04d-01-01T00:00:00.000Z', sqlc.narg(year_from)))
    AND (sqlc.narg(year_to) IS NULL OR a.mtime <= printf('%04d-12-31T23:59:59.999Z', sqlc.narg(year_to)))
    AND (sqlc.narg(view_range) IS NULL OR (
        CASE sqlc.narg(view_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') > 20
            ELSE 1
        END))
    AND (sqlc.narg(play_range) IS NULL OR (
        CASE sqlc.narg(play_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') > 20
            ELSE 1
        END))
    AND (sqlc.narg(size_range) IS NULL OR (
        CASE sqlc.narg(size_range)
            WHEN 'lt1m'    THEN a.size_bytes < 1048576
            WHEN 'm1to10'  THEN a.size_bytes >= 1048576 AND a.size_bytes < 10485760
            WHEN 'm10to50' THEN a.size_bytes >= 10485760 AND a.size_bytes < 52428800
            WHEN 'gt50m'   THEN a.size_bytes >= 52428800
            ELSE 1
        END))
    -- Full-text search (DOMAIN_RULES 3) -- keep in sync with the DESC
    -- variant above (same AND clause; see its comment for semantics).
    AND (sqlc.narg(q_fts_match) IS NULL OR a.rowid IN (
        SELECT rowid FROM assets_fts WHERE all_text MATCH sqlc.narg(q_fts_match)))
    AND (sqlc.narg(q_json) IS NULL OR NOT EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(q_json)) qk
        WHERE NOT EXISTS (
            SELECT 1 FROM assets_fts f
            WHERE f.rowid = a.rowid
              AND qimeng_search_token(f.all_text, qk.value) = 1)))
    -- directory filter -- keep in sync with the DESC variant above
    -- (same AND clause; see its comment for semantics).
    AND a.rel_path >= CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN '' ELSE sqlc.narg(directory) || '/' END
    AND a.rel_path < CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN char(1114111) ELSE sqlc.narg(directory) || '0' END
    AND (sqlc.narg(directory) IS NULL
         OR a.rel_path = CASE
             WHEN sqlc.narg(directory) = '' THEN a.file_name
             ELSE sqlc.narg(directory) || '/' || a.file_name
         END)
    -- Phase 5 D-18 inbox/AI filters -- keep in sync with DESC variant above.
    AND (sqlc.narg(missing_author) IS NULL OR (
        CASE WHEN sqlc.narg(missing_author) = 1 THEN
            NOT EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        ELSE
            EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(source_origin) IS NULL OR a.source_origin = sqlc.narg(source_origin))
    AND (sqlc.narg(added_since) IS NULL OR a.created_at >= sqlc.narg(added_since))
    -- keyset cursor (ASC variant).
    AND (sqlc.narg(cursor_key) IS NULL
        OR (CASE
                WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
                WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
                WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
                WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v6 WHERE v6.asset_id = a.asset_id AND v6.kind = 'open'))
                WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v7 WHERE v7.asset_id = a.asset_id AND v7.kind = 'play'))
                WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
                ELSE a.created_at
            END) > sqlc.narg(cursor_key)
        OR ((CASE
                WHEN sqlc.arg(sort) = 'fileDate'  THEN a.mtime
                WHEN sqlc.arg(sort) = 'name'      THEN qimeng_natural_sort_key(a.file_name)
                WHEN sqlc.arg(sort) = 'sizeBytes' THEN printf('%020d', a.size_bytes)
                WHEN sqlc.arg(sort) = 'viewCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v6 WHERE v6.asset_id = a.asset_id AND v6.kind = 'open'))
                WHEN sqlc.arg(sort) = 'playCount' THEN printf('%020d', (SELECT COUNT(*) FROM view_events v7 WHERE v7.asset_id = a.asset_id AND v7.kind = 'play'))
                WHEN sqlc.arg(sort) = 'favoriteAt' THEN (SELECT fv_sorted.created_at FROM favorites fv_sorted WHERE fv_sorted.asset_id = a.asset_id)
                ELSE a.created_at
            END) = sqlc.narg(cursor_key)
            AND a.asset_id > sqlc.narg(cursor_id)))
ORDER BY sort_key ASC, a.asset_id ASC
LIMIT sqlc.arg(row_limit)
)
SELECT
    a.asset_id, a.file_name, a.media_type, a.size_bytes, a.mtime,
    a.created_at, a.source, a.source_origin, a.cos_work,
    EXISTS(SELECT 1 FROM favorites fv WHERE fv.asset_id = a.asset_id) AS is_favorite,
    (SELECT COUNT(*) FROM likes l WHERE l.asset_id = a.asset_id) AS like_count,
    a.duration_ms, page.sort_key AS sort_key
FROM page JOIN assets a ON a.asset_id = page.asset_id
ORDER BY page.sort_key ASC, a.asset_id ASC;

-- name: CountAssetsFiltered :one
-- Same filter matrix minus cursor/order/limit (totalMatched field of
-- the AssetPage response). Keep the WHERE clauses in sync with the two
-- list queries above.
SELECT COUNT(*) FROM assets a
WHERE
    -- library kill-switch: disabled libraries vanish from browse/search/
    -- recommend lists; all records are kept (migration 0007, adr/0012)
    EXISTS (SELECT 1 FROM libraries le
                WHERE le.id = a.library_id AND le.enabled = 1)
    AND (sqlc.narg(library_id) IS NULL OR a.library_id = sqlc.narg(library_id))
    AND (sqlc.narg(media_type) IS NULL OR a.media_type = sqlc.narg(media_type))
    AND ((sqlc.narg(sources_json) IS NULL AND sqlc.arg(source_is_other) = 0)
         OR (sqlc.arg(source_is_other) = 1 AND a.source IS NULL
             AND NOT EXISTS (
                 SELECT 1 FROM asset_authors aaoth
                 JOIN authors auoth ON auoth.id = aaoth.author_id
                 WHERE aaoth.asset_id = a.asset_id AND auoth.type = 'cos'))
         OR a.source IN (SELECT value FROM json_each(sqlc.narg(sources_json))))
    -- COS partition. Three-way switch shared by the browse default and the
    -- album partition pills (DOMAIN_RULES 6 isolation, migration 0008):
    --   include_cos = 1 -> no restriction (all partition);
    --   cos_only    = 1 -> asset MUST link a cos author (cos partition);
    --   both 0         -> asset must NOT link a cos author (regular, the
    --                     historical default: COS never enters the regular
    --                     browse stream).
    AND (sqlc.arg(include_cos) = 1
         OR (sqlc.arg(cos_only) = 1 AND EXISTS (
             SELECT 1 FROM asset_authors aacos
             JOIN authors aucos ON aucos.id = aacos.author_id
             WHERE aacos.asset_id = a.asset_id AND aucos.type = 'cos'))
         OR (sqlc.arg(cos_only) = 0 AND NOT EXISTS (
             SELECT 1 FROM asset_authors aa
             JOIN authors au ON au.id = aa.author_id
             WHERE aa.asset_id = a.asset_id AND au.type = 'cos')))
    -- COS work (migration 0008): second path segment of `author/work/file`.
    -- The album character pill lists these under the cos partition (old-app
    -- "COS character = work directory name", GUIDE_ALGORITHM).
    AND (sqlc.narg(cos_works_json) IS NULL OR a.cos_work IN (SELECT value FROM json_each(sqlc.narg(cos_works_json))))
    AND (sqlc.narg(characters_json) IS NULL OR EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(characters_json)) combo
        WHERE NOT EXISTS (
            SELECT 1 FROM json_each(combo.value) c
            WHERE NOT EXISTS (
                SELECT 1 FROM asset_characters ac
                WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))))
    AND (sqlc.narg(author_id) IS NULL OR EXISTS (
        SELECT 1 FROM asset_authors aa2
        WHERE aa2.asset_id = a.asset_id AND aa2.author_id = sqlc.narg(author_id)))
    AND (sqlc.narg(tag_ids_json) IS NULL OR (
        CASE WHEN sqlc.arg(tag_mode) = 'exact' THEN
            NOT EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE NOT EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        ELSE
            EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        END))
    AND (sqlc.narg(favorite) IS NULL OR (
        CASE WHEN sqlc.narg(favorite) = 1 THEN
            EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        END))
    -- liked filter (DOMAIN_RULES 5): asset liked on ANY day = likes table
    -- has at least one row; same shape as the favorite filter above (and
    -- keep in sync across the three queries in this file).
    AND (sqlc.narg(liked) IS NULL OR (
        CASE WHEN sqlc.narg(liked) = 1 THEN
            EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(mtime_from) IS NULL OR a.mtime >= sqlc.narg(mtime_from))
    AND (sqlc.narg(mtime_to) IS NULL OR a.mtime <= sqlc.narg(mtime_to))
    AND (sqlc.narg(year_from) IS NULL OR a.mtime >= printf('%04d-01-01T00:00:00.000Z', sqlc.narg(year_from)))
    AND (sqlc.narg(year_to) IS NULL OR a.mtime <= printf('%04d-12-31T23:59:59.999Z', sqlc.narg(year_to)))
    AND (sqlc.narg(view_range) IS NULL OR (
        CASE sqlc.narg(view_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') > 20
            ELSE 1
        END))
    AND (sqlc.narg(play_range) IS NULL OR (
        CASE sqlc.narg(play_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') > 20
            ELSE 1
        END))
    AND (sqlc.narg(size_range) IS NULL OR (
        CASE sqlc.narg(size_range)
            WHEN 'lt1m'    THEN a.size_bytes < 1048576
            WHEN 'm1to10'  THEN a.size_bytes >= 1048576 AND a.size_bytes < 10485760
            WHEN 'm10to50' THEN a.size_bytes >= 10485760 AND a.size_bytes < 52428800
            WHEN 'gt50m'   THEN a.size_bytes >= 52428800
            ELSE 1
        END))
    -- Full-text search (DOMAIN_RULES 3) -- keep in sync with the two list
    -- queries above (same AND clause).
    AND (sqlc.narg(q_fts_match) IS NULL OR a.rowid IN (
        SELECT rowid FROM assets_fts WHERE all_text MATCH sqlc.narg(q_fts_match)))
    AND (sqlc.narg(q_json) IS NULL OR NOT EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(q_json)) qk
        WHERE NOT EXISTS (
            SELECT 1 FROM assets_fts f
            WHERE f.rowid = a.rowid
              AND qimeng_search_token(f.all_text, qk.value) = 1)))
    -- directory filter -- keep in sync with the two list queries above
    -- (same AND clause; see the DESC variant's comment for semantics).
    AND a.rel_path >= CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN '' ELSE sqlc.narg(directory) || '/' END
    AND a.rel_path < CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN char(1114111) ELSE sqlc.narg(directory) || '0' END
    AND (sqlc.narg(directory) IS NULL
         OR a.rel_path = CASE
             WHEN sqlc.narg(directory) = '' THEN a.file_name
             ELSE sqlc.narg(directory) || '/' || a.file_name
         END)
    -- Phase 5 D-18 inbox/AI filters -- keep in sync with DESC/ASC variants above.
    AND (sqlc.narg(missing_author) IS NULL OR (
        CASE WHEN sqlc.narg(missing_author) = 1 THEN
            NOT EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        ELSE
            EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(source_origin) IS NULL OR a.source_origin = sqlc.narg(source_origin))
    AND (sqlc.narg(added_since) IS NULL OR a.created_at >= sqlc.narg(added_since));

-- name: CountAssetsByLocalDay :many
-- Album date-group header counts (protocol GET /assets dateCounts=true): the
-- same filter matrix as CountAssetsFiltered above (WHERE family kept in sync
-- -- fourth copy in this file, same known sqlc-parser constraint recorded in
-- the file header), with COUNT(*) replaced by per-local-day buckets.
-- tz_modifier is a SQLite date modifier built by the caller from the client's
-- tzOffsetMinutes ('+480 minutes'); mtime is stored as UTC RFC3339 text, so
-- date(mtime, modifier) yields the CLIENT's local calendar day -- exactly the
-- day the client folds its dateLabel from, so header counts and grouping agree
-- even when client and server timezones differ. Rows whose mtime cannot be
-- parsed into a day stay in an internal NULL bucket so the caller can sum
-- ALL matched assets without a second COUNT. The caller omits that bucket
-- from dateCounts; the client's unknown-date fallback is unchanged.
-- Comments here must stay pure ASCII (sqlc
-- v1.31.1 multi-byte comment bug, see file header).
SELECT date(a.mtime, sqlc.arg(tz_modifier)) AS local_day, COUNT(*) AS file_count
FROM assets a
WHERE
    EXISTS (SELECT 1 FROM libraries le
                WHERE le.id = a.library_id AND le.enabled = 1)
    AND (sqlc.narg(library_id) IS NULL OR a.library_id = sqlc.narg(library_id))
    AND (sqlc.narg(media_type) IS NULL OR a.media_type = sqlc.narg(media_type))
    AND ((sqlc.narg(sources_json) IS NULL AND sqlc.arg(source_is_other) = 0)
         OR (sqlc.arg(source_is_other) = 1 AND a.source IS NULL
             AND NOT EXISTS (
                 SELECT 1 FROM asset_authors aaoth
                 JOIN authors auoth ON auoth.id = aaoth.author_id
                 WHERE aaoth.asset_id = a.asset_id AND auoth.type = 'cos'))
         OR a.source IN (SELECT value FROM json_each(sqlc.narg(sources_json))))
    AND (sqlc.arg(include_cos) = 1
         OR (sqlc.arg(cos_only) = 1 AND EXISTS (
             SELECT 1 FROM asset_authors aacos
             JOIN authors aucos ON aucos.id = aacos.author_id
             WHERE aacos.asset_id = a.asset_id AND aucos.type = 'cos'))
         OR (sqlc.arg(cos_only) = 0 AND NOT EXISTS (
             SELECT 1 FROM asset_authors aa
             JOIN authors au ON au.id = aa.author_id
             WHERE aa.asset_id = a.asset_id AND au.type = 'cos')))
    AND (sqlc.narg(cos_works_json) IS NULL OR a.cos_work IN (SELECT value FROM json_each(sqlc.narg(cos_works_json))))
    AND (sqlc.narg(characters_json) IS NULL OR EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(characters_json)) combo
        WHERE NOT EXISTS (
            SELECT 1 FROM json_each(combo.value) c
            WHERE NOT EXISTS (
                SELECT 1 FROM asset_characters ac
                WHERE ac.asset_id = a.asset_id AND ac.character_name = c.value))))
    AND (sqlc.narg(author_id) IS NULL OR EXISTS (
        SELECT 1 FROM asset_authors aa2
        WHERE aa2.asset_id = a.asset_id AND aa2.author_id = sqlc.narg(author_id)))
    AND (sqlc.narg(tag_ids_json) IS NULL OR (
        CASE WHEN sqlc.arg(tag_mode) = 'exact' THEN
            NOT EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE NOT EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        ELSE
            EXISTS (
                SELECT 1 FROM json_each(sqlc.narg(tag_ids_json)) grp
                WHERE EXISTS (
                    SELECT 1 FROM json_each(grp.value) jt
                    WHERE EXISTS (
                        SELECT 1 FROM asset_tags at2
                        WHERE at2.asset_id = a.asset_id AND at2.tag_id = jt.value)))
        END))
    AND (sqlc.narg(favorite) IS NULL OR (
        CASE WHEN sqlc.narg(favorite) = 1 THEN
            EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM favorites fv2 WHERE fv2.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(liked) IS NULL OR (
        CASE WHEN sqlc.narg(liked) = 1 THEN
            EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        ELSE
            NOT EXISTS(SELECT 1 FROM likes lk WHERE lk.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(mtime_from) IS NULL OR a.mtime >= sqlc.narg(mtime_from))
    AND (sqlc.narg(mtime_to) IS NULL OR a.mtime <= sqlc.narg(mtime_to))
    AND (sqlc.narg(year_from) IS NULL OR a.mtime >= printf('%04d-01-01T00:00:00.000Z', sqlc.narg(year_from)))
    AND (sqlc.narg(year_to) IS NULL OR a.mtime <= printf('%04d-12-31T23:59:59.999Z', sqlc.narg(year_to)))
    AND (sqlc.narg(view_range) IS NULL OR (
        CASE sqlc.narg(view_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v4 WHERE v4.asset_id = a.asset_id AND v4.kind = 'open') > 20
            ELSE 1
        END))
    AND (sqlc.narg(play_range) IS NULL OR (
        CASE sqlc.narg(play_range)
            WHEN 'none' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') = 0
            WHEN 'low'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 1 AND 5
            WHEN 'mid'  THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') BETWEEN 5 AND 20
            WHEN 'high' THEN (SELECT COUNT(*) FROM view_events v5 WHERE v5.asset_id = a.asset_id AND v5.kind = 'play') > 20
            ELSE 1
        END))
    AND (sqlc.narg(size_range) IS NULL OR (
        CASE sqlc.narg(size_range)
            WHEN 'lt1m'    THEN a.size_bytes < 1048576
            WHEN 'm1to10'  THEN a.size_bytes >= 1048576 AND a.size_bytes < 10485760
            WHEN 'm10to50' THEN a.size_bytes >= 10485760 AND a.size_bytes < 52428800
            WHEN 'gt50m'   THEN a.size_bytes >= 52428800
            ELSE 1
        END))
    AND (sqlc.narg(q_fts_match) IS NULL OR a.rowid IN (
        SELECT rowid FROM assets_fts WHERE all_text MATCH sqlc.narg(q_fts_match)))
    AND (sqlc.narg(q_json) IS NULL OR NOT EXISTS (
        SELECT 1 FROM json_each(sqlc.narg(q_json)) qk
        WHERE NOT EXISTS (
            SELECT 1 FROM assets_fts f
            WHERE f.rowid = a.rowid
              AND qimeng_search_token(f.all_text, qk.value) = 1)))
    AND a.rel_path >= CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN '' ELSE sqlc.narg(directory) || '/' END
    AND a.rel_path < CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN char(1114111) ELSE sqlc.narg(directory) || '0' END
    AND (sqlc.narg(directory) IS NULL
         OR a.rel_path = CASE
             WHEN sqlc.narg(directory) = '' THEN a.file_name
             ELSE sqlc.narg(directory) || '/' || a.file_name
         END)
    -- Phase 5 D-18 inbox/AI filters -- keep in sync with CountAssetsFiltered above.
    AND (sqlc.narg(missing_author) IS NULL OR (
        CASE WHEN sqlc.narg(missing_author) = 1 THEN
            NOT EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        ELSE
            EXISTS (SELECT 1 FROM asset_authors aam WHERE aam.asset_id = a.asset_id)
        END))
    AND (sqlc.narg(source_origin) IS NULL OR a.source_origin = sqlc.narg(source_origin))
    AND (sqlc.narg(added_since) IS NULL OR a.created_at >= sqlc.narg(added_since))
-- GROUP BY must reference the SELECT alias, never re-spell the date(...)
-- expression: sqlc v1.31.1 only rewrites sqlc.arg macros in WHERE/SELECT/ON --
-- inside GROUP BY the macro is SILENTLY passed through verbatim, leaving the
-- literal text `sqlc.arg(tz_modifier)` in the generated SQL and failing at
-- runtime with `near "(": syntax error`. Same family as the HAVING macro leak
-- recorded in history.sql (both verified 2026-10-10 on the pinned version).
-- Alias reference is legal SQLite and is passed through untouched.
GROUP BY local_day
ORDER BY local_day DESC;

-- GetAssetWithLibrary: detail/media-serving join -- serving /media/**
-- needs the library root to rebuild the absolute path. Explicit column
-- list (not a.*) to avoid ambiguous created_at between the two tables.

-- name: GetAssetWithLibrary :one
SELECT
    a.asset_id, a.library_id, a.rel_path, a.file_name, a.media_type,
    a.size_bytes, a.mtime, a.duration_ms, a.width, a.height,
    a.video_codec, a.audio_codec, a.last_position_seconds, a.source,
    a.source_origin, a.cos_work, a.content_sha256, a.content_version,
    a.created_at, a.updated_at, l.root_path
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE a.asset_id = ?;

-- Detail assembly queries (tags / authors / characters / stats).

-- name: ListAssetCharacterNames :many
SELECT DISTINCT character_name FROM asset_characters
WHERE asset_id = ?
ORDER BY character_name;

-- name: ListAssetCharacters :many
-- Full source-attributed character rows for an asset (migration 0028,
-- Phase 5 D-12). Ordered deterministically by character_name, source_name.
SELECT source_name, character_name, origin, created_at
FROM asset_characters
WHERE asset_id = ?
ORDER BY character_name, source_name;

-- name: ListAssetTagRefs :many
-- Detail-assembly tag list: NEWEST ASSOCIATION FIRST (LEGACY_REQUIREMENTS A:
-- the detail-page tag popup sorts by association time, newest on top; the
-- replace-style PUT re-inserts every row, refreshing created_at on each
-- re-add). A single PUT writes the whole batch in one clock tick, so all
-- rows of an asset share the same association millisecond; the tie-break
-- is TAG creation time DESC (newer-created tag first) -- meaningful within
-- a batch, while across PUTs the refreshed association time dominates
-- (an older tag re-added in a later PUT still lands on top). id is the
-- last deterministic tie-break. (rowid ordering is NOT usable: sqlc
-- v1.31.1 validates ORDER BY columns against the schema and rowid is not
-- a schema column, see _probe notes.)
SELECT t.id, t.name, t.scope, t.parent_id, t.hidden, at.origin, at.created_at
FROM asset_tags at JOIN tags t ON t.id = at.tag_id
WHERE at.asset_id = ?
ORDER BY at.created_at DESC, t.created_at DESC, t.id;

-- name: ListAssetAuthorRefs :many
-- origin/created_at are the association-row provenance columns (ADR-0032,
-- migration 0016): the detail endpoint passes them through verbatim (read
-- side only; DOMAIN_RULES section 10 adjudication semantics untouched). created_at
-- is nullable (legacy rows NULL = untraceable); asset_tags.created_at keeps
-- the 0004 epoch sentinel and is normalized to "untraceable" at assembly
-- time (single point: httpapi provenanceMillis; vocabulary: store/provenance.go).
-- NOTE: comments in this file must stay pure ASCII -- sqlc v1.31.1 mangles
-- query boundaries on multibyte comments (observed: next query reported as
-- ":one without RETURNING"), so Chinese rationale lives in the Go callers.
SELECT au.id, au.display_name, au.type, aa.origin, aa.created_at
FROM asset_authors aa JOIN authors au ON au.id = aa.author_id
WHERE aa.asset_id = ?
ORDER BY au.display_name;

-- name: LastViewedAt :one
SELECT MAX(started_at) FROM view_events
WHERE asset_id = ? AND kind = 'open';

-- name: SumBrowseSeconds :one
SELECT COALESCE(SUM(seconds), 0) FROM view_events
WHERE asset_id = ? AND kind = 'dwell';

-- SummarizeAssetViewEvents: single covering-index pass over view_events
-- (idx_view_events_recommend_cover) returning open/play counts, last open
-- timestamp, and total dwell seconds for GET /api/v1/assets/{assetId}.
-- name: SummarizeAssetViewEvents :one
SELECT
    CAST(COALESCE(SUM(CASE WHEN kind = 'open' THEN 1 ELSE 0 END), 0) AS INTEGER) AS view_count,
    CAST(COALESCE(SUM(CASE WHEN kind = 'play' THEN 1 ELSE 0 END), 0) AS INTEGER) AS play_count,
    CAST(COALESCE(MAX(CASE WHEN kind = 'open' THEN started_at END), '') AS TEXT) AS last_viewed_at,
    CAST(COALESCE(SUM(CASE WHEN kind = 'dwell' THEN COALESCE(seconds, 0) ELSE 0 END), 0) AS INTEGER) AS browse_seconds
FROM view_events
WHERE asset_id = ?;

-- SummarizeAssetLikes: single PK-prefix pass over likes returning lifetime
-- like count and whether the asset was liked on the given local calendar day.
-- name: SummarizeAssetLikes :one
SELECT
    CAST(COUNT(*) AS INTEGER) AS like_count,
    CAST(COALESCE(SUM(CASE WHEN day = CAST(sqlc.arg(day) AS TEXT) THEN 1 ELSE 0 END), 0) AS INTEGER) AS liked_today
FROM likes
WHERE asset_id = CAST(sqlc.arg(asset_id) AS TEXT);

-- RemoveLikeOnDay: the un-like half of the daily like toggle
-- (openapi PUT .../like is a toggle; DOMAIN_RULES 5 daily reset is
-- implied by the day-scoped DELETE).

-- name: RemoveLikeOnDay :execrows
DELETE FROM likes WHERE asset_id = ? AND day = ?;
