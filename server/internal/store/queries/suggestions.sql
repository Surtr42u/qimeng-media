-- suggestions.sql: search-box completion for GET /api/v1/search/suggestions
-- (LEGACY_REQUIREMENTS C + user decision 2026-09-05 3B, DOMAIN_RULES 3
-- matching rules). ASCII-only comments here; see assets.sql header note
-- (sqlc v1.31.1 multi-byte comment parser bug) and browse.sql header for
-- the parser rules this file obeys (bare sqlc.arg, no CTE aliases in
-- WHERE, ORDER BY only over projection aliases).
--
-- ============ Why ONE union query ============
-- The five candidate dimensions (source / character / cos author / cos
-- work / regular author) come from different tables; a single UNION keeps
-- merge + dedup + ordering + limit in SQL:
--   - UNION dedups whole rows == (type, name) pairs: same-name
--     candidates WITHIN one dimension collapse to one row; same-name
--     across dimensions each survive and the type column is exactly the
--     badge-disambiguation semantics the protocol promises.
--   - sqlc.arg(q) repeats in every branch and collapses into ONE bound
--     parameter (named-arg unification).
--   - instr(lower(x), lower(sqlc.arg(q))) is the same ASCII-folding
--     substring match as the browse q filter; % / _ in user input carry
--     no LIKE magic.
--   - The regular-author branch keeps only authors with at least one
--     linked asset (LEGACY C: zero-association authors are noise for
--     completion). Trash deletion removes the assets row, so "has files"
--     is precisely EXISTS(asset_authors JOIN assets). Sources / cos works
--     skip NULLs by their IS NOT NULL guards.
--   - The UNION sits inside a FROM subquery BECAUSE SQLite forbids
--     expressions (length(name)) in a compound SELECT's ORDER BY -- only
--     output column names are allowed there (measured 2026-09-05: "1st
--     ORDER BY term does not match any column"). Wrapping turns the
--     outer block into a plain SELECT where ORDER BY length(name), name
--     ranks short names first per completion intuition, with dictionary
--     order as the deterministic tie.
-- If a future sqlc upgrade rejects this compound shape, the documented
-- fallback is five separate queries merged/sorted/deduped/limited in the
-- handler with the SAME ordering contract.

-- name: ListSearchSuggestions :many
SELECT suggestion_type, name FROM (
    SELECT 'source' AS suggestion_type, s.source AS name
    FROM assets s
    WHERE s.source IS NOT NULL
      AND instr(lower(s.source), lower(sqlc.arg(q))) > 0
    UNION
    SELECT 'character', ac.character_name
    FROM asset_characters ac
    WHERE instr(lower(ac.character_name), lower(sqlc.arg(q))) > 0
    UNION
    SELECT 'cosAuthor', au.display_name
    FROM authors au
    WHERE au.type = 'cos'
      AND instr(lower(au.display_name), lower(sqlc.arg(q))) > 0
    UNION
    SELECT 'cosWork', cw.cos_work
    FROM assets cw
    WHERE cw.cos_work IS NOT NULL
      AND instr(lower(cw.cos_work), lower(sqlc.arg(q))) > 0
    UNION
    SELECT 'author', reg.display_name
    FROM authors reg
    WHERE reg.type = 'regular'
      AND instr(lower(reg.display_name), lower(sqlc.arg(q))) > 0
      AND EXISTS (SELECT 1 FROM asset_authors aa
                  JOIN assets a2 ON a2.asset_id = aa.asset_id
                  WHERE aa.author_id = reg.id)
)
ORDER BY length(name) ASC, name ASC
LIMIT sqlc.arg(row_limit);

-- ============ Random pools (recommend=true, empty q) ============
-- The empty-state "recommended searches" mode (openapi recommend param,
-- LEGACY random semantics) draws RANDOM candidates from five name pools.
-- Shape: one query per dimension, each pool samples up to row_limit names
-- (handler passes the request limit as the per-pool cap), then the handler
-- round-robin interleaves the five pools and truncates to the request limit.
-- Why per-pool cap = the request limit (not limit/5): a library where some
-- dimensions are empty must still fill the full limit from the remaining
-- ones; mixing across dimensions is guaranteed by the handler interleave,
-- so per-pool caps beyond that would only throw candidates away.
--
-- Each pool reuses the SAME candidate set as the matching branch of
-- ListSearchSuggestions above (same WHERE conditions):
--   - source / cosWork: assets columns guarded IS NOT NULL (NULLs produce
--     no candidates);
--   - cosAuthor: authors.type = 'cos';
--   - author: authors.type = 'regular' AND EXISTS(asset_authors JOIN
--     assets) -- only authors actually linked to files qualify (trash
--     deletion removes the assets row and disqualifies the author).
-- DISTINCT dedups same-name rows WITHIN a dimension (the UNION played this
-- role in the single-query version); same names across dimensions survive
-- independently because pools are tagged with their type in the handler.
-- DISTINCT sits inside a FROM subquery and ORDER BY random() lives on the
-- outer plain SELECT: SQLite forbids non-column ORDER BY expressions on
-- DISTINCT/compound SELECTs directly (same wrapper trick as the main
-- query above, measured 2026-09-05).

-- name: RandomSourceSuggestionPool :many
SELECT name FROM (
    SELECT DISTINCT s.source AS name
    FROM assets s
    WHERE s.source IS NOT NULL
)
ORDER BY random()
LIMIT sqlc.arg(row_limit);

-- name: RandomCharacterSuggestionPool :many
SELECT name FROM (
    SELECT DISTINCT ac.character_name AS name
    FROM asset_characters ac
)
ORDER BY random()
LIMIT sqlc.arg(row_limit);

-- name: RandomCosAuthorSuggestionPool :many
SELECT name FROM (
    SELECT DISTINCT au.display_name AS name
    FROM authors au
    WHERE au.type = 'cos'
)
ORDER BY random()
LIMIT sqlc.arg(row_limit);

-- name: RandomCosWorkSuggestionPool :many
SELECT name FROM (
    SELECT DISTINCT cw.cos_work AS name
    FROM assets cw
    WHERE cw.cos_work IS NOT NULL
)
ORDER BY random()
LIMIT sqlc.arg(row_limit);

-- name: RandomAuthorSuggestionPool :many
SELECT name FROM (
    SELECT DISTINCT reg.display_name AS name
    FROM authors reg
    WHERE reg.type = 'regular'
      AND EXISTS (SELECT 1 FROM asset_authors aa
                  JOIN assets a2 ON a2.asset_id = aa.asset_id
                  WHERE aa.author_id = reg.id)
)
ORDER BY random()
LIMIT sqlc.arg(row_limit);

-- ============ Search suggestions v2 (T-05, ADR-0060) ============
-- 6-dimension candidates (including tag), parent->child tag expansion, and
-- 6 weighted empty-state pools with per-asset pre-aggregated lifetime opens,
-- recent 30d engagement (open/play/capped dwell), favorites, and likes.

-- name: ListSearchSuggestionCandidates :many
SELECT suggestion_type, name, parent_name, asset_count FROM (
    SELECT 'source' AS suggestion_type,
           CAST(COALESCE(s.source, '') AS TEXT) AS name,
           CAST('' AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT s.asset_id) AS INTEGER) AS asset_count
    FROM assets s
    JOIN libraries le ON le.id = s.library_id AND le.enabled = 1
    WHERE s.source IS NOT NULL
      AND instr(lower(s.source), lower(sqlc.arg(q))) > 0
    GROUP BY s.source
    UNION ALL
    SELECT 'character' AS suggestion_type,
           ac.character_name AS name,
           CAST('' AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT ac.asset_id) AS INTEGER) AS asset_count
    FROM asset_characters ac
    JOIN assets a ON a.asset_id = ac.asset_id
    JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
    WHERE instr(lower(ac.character_name), lower(sqlc.arg(q))) > 0
    GROUP BY ac.character_name
    UNION ALL
    SELECT 'cosAuthor' AS suggestion_type,
           au.display_name AS name,
           CAST('' AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT CASE WHEN le.id IS NOT NULL THEN a.asset_id END) AS INTEGER) AS asset_count
    FROM authors au
    LEFT JOIN asset_authors aa ON aa.author_id = au.id
    LEFT JOIN assets a ON a.asset_id = aa.asset_id
    LEFT JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
    WHERE au.type = 'cos'
      AND instr(lower(au.display_name), lower(sqlc.arg(q))) > 0
    GROUP BY au.display_name
    UNION ALL
    SELECT 'cosWork' AS suggestion_type,
           CAST(COALESCE(cw.cos_work, '') AS TEXT) AS name,
           CAST('' AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT cw.asset_id) AS INTEGER) AS asset_count
    FROM assets cw
    JOIN libraries le ON le.id = cw.library_id AND le.enabled = 1
    WHERE cw.cos_work IS NOT NULL
      AND instr(lower(cw.cos_work), lower(sqlc.arg(q))) > 0
    GROUP BY cw.cos_work
    UNION ALL
    SELECT 'author' AS suggestion_type,
           reg.display_name AS name,
           CAST('' AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT a2.asset_id) AS INTEGER) AS asset_count
    FROM authors reg
    JOIN asset_authors aa ON aa.author_id = reg.id
    JOIN assets a2 ON a2.asset_id = aa.asset_id
    JOIN libraries le ON le.id = a2.library_id AND le.enabled = 1
    WHERE reg.type = 'regular'
      AND instr(lower(reg.display_name), lower(sqlc.arg(q))) > 0
    GROUP BY reg.display_name
    UNION ALL
    SELECT 'tag' AS suggestion_type,
           t.name AS name,
           CAST(COALESCE(MAX(pt.name), '') AS TEXT) AS parent_name,
           CAST(COUNT(DISTINCT at.asset_id) AS INTEGER) AS asset_count
    FROM tags t
    JOIN asset_tags at ON at.tag_id = t.id
    JOIN assets a ON a.asset_id = at.asset_id
    JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
    LEFT JOIN tags pt ON pt.id = t.parent_id
    WHERE instr(lower(t.name), lower(sqlc.arg(q))) > 0
    GROUP BY t.name
)
ORDER BY asset_count DESC, length(name) ASC, name ASC;

-- name: ListChildTagSuggestions :many
-- Direct child (depth=1) and grandchild (depth=2) tags under matched parent
-- tag names, merged across video/image scopes by tag name.
SELECT t.name AS name,
       CAST(COALESCE(MAX(pt.name), '') AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT at.asset_id) AS INTEGER) AS asset_count,
       CAST(MIN(CASE
           WHEN pt.name IN (SELECT value FROM json_each(sqlc.arg(parent_names_json))) THEN 1
           ELSE 2
       END) AS INTEGER) AS depth
FROM tags t
JOIN asset_tags at ON at.tag_id = t.id
JOIN assets a ON a.asset_id = at.asset_id
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
JOIN tags pt ON pt.id = t.parent_id
LEFT JOIN tags gpt ON gpt.id = pt.parent_id
WHERE pt.name IN (SELECT value FROM json_each(sqlc.arg(parent_names_json)))
   OR gpt.name IN (SELECT value FROM json_each(sqlc.arg(parent_names_json)))
GROUP BY t.name
ORDER BY depth ASC, asset_count DESC, length(t.name) ASC, t.name ASC;

-- name: ListWeightedSourceSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
)
SELECT CAST(COALESCE(a.source, '') AS TEXT) AS name,
       CAST('' AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT a.asset_id) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(ae.opens), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(ae.recent_engage), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(al.like_cnt), 0) AS INTEGER) AS like_count
FROM assets a
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN asset_events ae ON ae.asset_id = a.asset_id
LEFT JOIN favorites fv ON fv.asset_id = a.asset_id
LEFT JOIN asset_likes al ON al.asset_id = a.asset_id
WHERE a.source IS NOT NULL
GROUP BY a.source
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;

-- name: ListWeightedCharacterSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
), asset_chars AS (
    SELECT DISTINCT asset_id, character_name
    FROM asset_characters
)
SELECT ac.character_name AS name,
       CAST('' AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT ac.asset_id) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(ae.opens), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(ae.recent_engage), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(al.like_cnt), 0) AS INTEGER) AS like_count
FROM asset_chars ac
JOIN assets a ON a.asset_id = ac.asset_id
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN asset_events ae ON ae.asset_id = ac.asset_id
LEFT JOIN favorites fv ON fv.asset_id = ac.asset_id
LEFT JOIN asset_likes al ON al.asset_id = ac.asset_id
GROUP BY ac.character_name
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;

-- name: ListWeightedCosAuthorSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
)
SELECT au.display_name AS name,
       CAST('' AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT CASE WHEN le.id IS NOT NULL THEN a.asset_id END) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(CASE WHEN le.id IS NOT NULL THEN ae.opens ELSE 0 END), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(CASE WHEN le.id IS NOT NULL THEN ae.recent_engage ELSE 0 END), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN le.id IS NOT NULL AND fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(CASE WHEN le.id IS NOT NULL THEN al.like_cnt ELSE 0 END), 0) AS INTEGER) AS like_count
FROM authors au
LEFT JOIN asset_authors aa ON aa.author_id = au.id
LEFT JOIN assets a ON a.asset_id = aa.asset_id
LEFT JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN asset_events ae ON ae.asset_id = a.asset_id
LEFT JOIN favorites fv ON fv.asset_id = a.asset_id
LEFT JOIN asset_likes al ON al.asset_id = a.asset_id
WHERE au.type = 'cos'
GROUP BY au.display_name
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;

-- name: ListWeightedCosWorkSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
)
SELECT CAST(COALESCE(a.cos_work, '') AS TEXT) AS name,
       CAST('' AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT a.asset_id) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(ae.opens), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(ae.recent_engage), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(al.like_cnt), 0) AS INTEGER) AS like_count
FROM assets a
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN asset_events ae ON ae.asset_id = a.asset_id
LEFT JOIN favorites fv ON fv.asset_id = a.asset_id
LEFT JOIN asset_likes al ON al.asset_id = a.asset_id
WHERE a.cos_work IS NOT NULL
GROUP BY a.cos_work
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;

-- name: ListWeightedAuthorSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
)
SELECT au.display_name AS name,
       CAST('' AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT a.asset_id) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(ae.opens), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(ae.recent_engage), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(al.like_cnt), 0) AS INTEGER) AS like_count
FROM authors au
JOIN asset_authors aa ON aa.author_id = au.id
JOIN assets a ON a.asset_id = aa.asset_id
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN asset_events ae ON ae.asset_id = a.asset_id
LEFT JOIN favorites fv ON fv.asset_id = a.asset_id
LEFT JOIN asset_likes al ON al.asset_id = a.asset_id
WHERE au.type = 'regular'
GROUP BY au.display_name
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;

-- name: ListWeightedTagSuggestionPool :many
WITH asset_events AS (
    SELECT v.asset_id,
           CAST(SUM(CASE WHEN v.kind IN ('open', 'play') THEN 1 ELSE 0 END) AS INTEGER) AS opens,
           CAST(
               SUM(CASE WHEN v.kind IN ('open', 'play') AND v.started_at >= sqlc.arg(recent_since) THEN 1 ELSE 0 END)
               + CASE
                   WHEN COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) >= 150 THEN 5
                   ELSE COALESCE(SUM(CASE WHEN v.kind = 'dwell' AND v.started_at >= sqlc.arg(recent_since) AND v.seconds > 0 THEN v.seconds ELSE 0 END), 0) / 30
                 END
           AS INTEGER) AS recent_engage
    FROM view_events v
    GROUP BY v.asset_id
), asset_likes AS (
    SELECT l.asset_id, COUNT(*) AS like_cnt
    FROM likes l
    GROUP BY l.asset_id
)
SELECT t.name AS name,
       CAST(COALESCE(MAX(pt.name), '') AS TEXT) AS parent_name,
       CAST(COUNT(DISTINCT a.asset_id) AS INTEGER) AS asset_count,
       CAST(COALESCE(SUM(ae.opens), 0) AS INTEGER) AS open_count,
       CAST(COALESCE(SUM(ae.recent_engage), 0) AS INTEGER) AS recent_open_count,
       CAST(COALESCE(SUM(CASE WHEN fv.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS fav_count,
       CAST(COALESCE(SUM(al.like_cnt), 0) AS INTEGER) AS like_count,
       CAST(MAX(CASE WHEN EXISTS (SELECT 1 FROM tags ct WHERE ct.parent_id = t.id) THEN 1 ELSE 0 END) AS INTEGER) AS has_children,
       CAST(MIN(t.hidden) AS INTEGER) AS hidden
FROM tags t
JOIN asset_tags at ON at.tag_id = t.id
JOIN assets a ON a.asset_id = at.asset_id
JOIN libraries le ON le.id = a.library_id AND le.enabled = 1
LEFT JOIN tags pt ON pt.id = t.parent_id
LEFT JOIN asset_events ae ON ae.asset_id = a.asset_id
LEFT JOIN favorites fv ON fv.asset_id = a.asset_id
LEFT JOIN asset_likes al ON al.asset_id = a.asset_id
GROUP BY t.name
ORDER BY recent_open_count DESC, fav_count DESC, like_count DESC, open_count DESC, asset_count DESC, name ASC;
