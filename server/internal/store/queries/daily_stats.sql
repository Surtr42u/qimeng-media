-- daily_stats queries: "asset x day" materialized aggregation table
-- (migrations/0005_m3_stats_cos.up.sql section 3) + stats overview
-- aggregation. The event stream (view_events) is the ONLY source of
-- truth (DOMAIN_RULES 5); this table is a cache that must be derivable
-- from the stream at any time.
-- ASCII-only comments here; see assets.sql header note (sqlc v1.31.1
-- multi-byte comment parser bug) and migrations/0001_init.up.sql for
-- Chinese explanations.

-- UpsertAssetDailyStats: incremental delta accumulation (NOT replace).
-- open/play events add +1 to view/play; dwell adds its seconds. The
-- caller keeps the deltas aligned with the event it just inserted so
-- the materialized table stays consistent with the event stream.

-- name: UpsertAssetDailyStats :exec
INSERT INTO asset_daily_stats (asset_id, day, view_count, play_count, browse_seconds)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (asset_id, day) DO UPDATE SET
    view_count     = asset_daily_stats.view_count + excluded.view_count,
    play_count     = asset_daily_stats.play_count + excluded.play_count,
    browse_seconds = asset_daily_stats.browse_seconds + excluded.browse_seconds;

-- SumDailyStatsBetween: trend buckets data source -- per-day sums for a
-- day range (inclusive, day = YYYY-MM-DD local calendar day). mediaType
-- filter: empty string = no filter (sqlc.arg + '' sentinel, same
-- convention as the empty-string params elsewhere in this project);
-- otherwise exact assets.media_type match. Rows are ordered by day so
-- the caller can stream them into bucketing as-is.
--
-- Why no separate SumDailyStatsAll query: the stats overview counts
-- views directly from view_events (kind='open'), per DOMAIN_RULES 5
-- "event stream is the single source of truth" -- the materialized
-- table only serves trend bucketing, and the all-range trend reuses
-- SumDailyStatsBetween with an empty fromDay (day >= '' always true).
-- Adding a third aggregation path would just widen the surface that
-- can drift from the event-stream truth.

-- name: SumDailyStatsBetween :many
SELECT asset_daily_stats.day                AS day,
       CAST(SUM(asset_daily_stats.view_count) AS INTEGER)     AS view_count,
       CAST(SUM(asset_daily_stats.play_count) AS INTEGER)     AS play_count,
       CAST(SUM(asset_daily_stats.browse_seconds) AS INTEGER) AS browse_seconds
FROM asset_daily_stats
JOIN assets ON assets.asset_id = asset_daily_stats.asset_id
WHERE asset_daily_stats.day >= sqlc.arg(from_day)
  AND asset_daily_stats.day <= sqlc.arg(to_day)
  AND (CAST(sqlc.arg(media_type) AS TEXT) = '' OR assets.media_type = CAST(sqlc.arg(media_type) AS TEXT))
  AND (CAST(sqlc.arg(source_bucket) AS TEXT) = ''
       OR (sqlc.arg(source_bucket) = 'cos' AND EXISTS (
           SELECT 1 FROM asset_authors aacos
           JOIN authors aucos ON aucos.id = aacos.author_id
           WHERE aacos.asset_id = asset_daily_stats.asset_id AND aucos.type = 'cos'))
       OR (sqlc.arg(source_bucket) = 'normal' AND NOT EXISTS (
           SELECT 1 FROM asset_authors aareg
           JOIN authors aureg ON aureg.id = aareg.author_id
           WHERE aareg.asset_id = asset_daily_stats.asset_id AND aureg.type = 'cos')))
GROUP BY asset_daily_stats.day
ORDER BY asset_daily_stats.day;

-- DeleteAllAssetDailyStats: wipe the materialized table before a full
-- rebuild from view_events (Go-side rebuild -- see
-- httpapi.RebuildAssetDailyStatsFromEvents for why the day bucketing
-- happens in Go, not in SQL).

-- name: DeleteAllAssetDailyStats :exec
DELETE FROM asset_daily_stats;

-- name: DeleteAssetDailyStats :exec
DELETE FROM asset_daily_stats WHERE asset_id = ?;

-- ListAllAssetIDs: current asset identities, used by the rebuild to
-- drop events whose asset was deleted (view_events has no FK, adr/0005;
-- asset_daily_stats does -- the rebuild must not insert orphan rows).

-- name: ListAllAssetIDs :many
SELECT asset_id FROM assets;

-- SummarizeAssets: stats overview library shape (total files, image
-- count with animated_image folded in per DOMAIN_RULES 11 media types,
-- video count, total size, per-type size sums). Per-type sizes keep
-- animated_image as its own key (physical footprint accounting: the
-- three keys sum to total_size_bytes exactly). COALESCE keeps empty-
-- library SUMs at 0 instead of NULL so the handler never needs null
-- handling.

-- name: SummarizeAssets :one
SELECT
    COUNT(*) AS total_files,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'image' THEN 1 ELSE 0 END), 0) AS INTEGER) AS still_image_count,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'animated_image' THEN 1 ELSE 0 END), 0) AS INTEGER) AS animated_image_count,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type IN ('image', 'animated_image') THEN 1 ELSE 0 END), 0) AS INTEGER) AS image_count,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'video' THEN 1 ELSE 0 END), 0) AS INTEGER) AS video_count,
    CAST(COALESCE(SUM(assets.size_bytes), 0) AS INTEGER) AS total_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'image' THEN assets.size_bytes ELSE 0 END), 0) AS INTEGER) AS image_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'video' THEN assets.size_bytes ELSE 0 END), 0) AS INTEGER) AS video_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN assets.media_type = 'animated_image' THEN assets.size_bytes ELSE 0 END), 0) AS INTEGER) AS animated_image_size_bytes
FROM assets;

-- SummarizeSourceSizes: overview per-source size sums (protocol batch
-- 2026-09-14). Predicates mirror CountCosLinkedAssets / CountRegularAssets
-- (DOMAIN_RULES 6 partition, no new criteria): normal = no cos author
-- linked, cos = at least one cos author linked. Uses a single materialized
-- cos_assets CTE to avoid probing asset_authors twice per asset.

-- name: SummarizeSourceSizes :one
WITH cos_assets AS (
    SELECT aa.asset_id
    FROM asset_authors aa
    JOIN authors au ON au.id = aa.author_id
    WHERE au.type = 'cos'
    GROUP BY aa.asset_id
)
SELECT
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NULL THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS normal_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NOT NULL THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS cos_size_bytes
FROM assets a
LEFT JOIN cos_assets cos_a ON cos_a.asset_id = a.asset_id;

-- SummarizeAssetInventory: single-pass assets inventory covering SummarizeAssets,
-- SummarizeSourceSizes, CountCosLinkedAssets, and CountRegularAssets in one scan.
-- name: SummarizeAssetInventory :one
WITH cos_assets AS (
    SELECT aa.asset_id
    FROM asset_authors aa
    JOIN authors au ON au.id = aa.author_id
    WHERE au.type = 'cos'
    GROUP BY aa.asset_id
)
SELECT
    CAST(COUNT(*) AS INTEGER) AS total_files,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'image' THEN 1 ELSE 0 END), 0) AS INTEGER) AS still_image_count,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'animated_image' THEN 1 ELSE 0 END), 0) AS INTEGER) AS animated_image_count,
    CAST(COALESCE(SUM(CASE WHEN a.media_type IN ('image', 'animated_image') THEN 1 ELSE 0 END), 0) AS INTEGER) AS image_count,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'video' THEN 1 ELSE 0 END), 0) AS INTEGER) AS video_count,
    CAST(COALESCE(SUM(a.size_bytes), 0) AS INTEGER) AS total_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'image' THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS image_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'video' THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS video_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN a.media_type = 'animated_image' THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS animated_image_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NULL THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS normal_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NOT NULL THEN a.size_bytes ELSE 0 END), 0) AS INTEGER) AS cos_size_bytes,
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS normal_count,
    CAST(COALESCE(SUM(CASE WHEN cos_a.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS cos_count
FROM assets a
LEFT JOIN cos_assets cos_a ON cos_a.asset_id = a.asset_id;

-- CountCosLinkedAssets / CountRegularAssets: overview source inventory
-- (protocol batch P2, 2026-09-09). The two predicates mirror the browse
-- partition switch (DOMAIN_RULES 6): cos = linked to at least one cos
-- author, regular = linked to none. normal_count + cos_count == total
-- files (both scan assets directly, so the sum is exact).

-- name: CountCosLinkedAssets :one
SELECT CAST(COUNT(*) AS INTEGER) FROM assets a
WHERE EXISTS (
    SELECT 1 FROM asset_authors aacos
    JOIN authors aucos ON aucos.id = aacos.author_id
    WHERE aacos.asset_id = a.asset_id AND aucos.type = 'cos');

-- name: CountRegularAssets :one
SELECT CAST(COUNT(*) AS INTEGER) FROM assets a
WHERE NOT EXISTS (
    SELECT 1 FROM asset_authors aa
    JOIN authors au ON au.id = aa.author_id
    WHERE aa.asset_id = a.asset_id AND au.type = 'cos');

-- One read produces every trend dimension. Group before transporting rows;
-- output grows with calendar days and dimensions, not assets or events.
-- name: ListDailyStatsDimensions :many
WITH dimensions AS (
    SELECT d.day, a.media_type,
           CASE WHEN EXISTS (
               SELECT 1 FROM asset_authors aa JOIN authors au ON au.id = aa.author_id
               WHERE aa.asset_id = a.asset_id AND au.type = 'cos'
           ) THEN 'cos' ELSE 'normal' END AS source_bucket,
           d.view_count, d.play_count, d.browse_seconds
    FROM asset_daily_stats d JOIN assets a ON a.asset_id = d.asset_id
    WHERE d.day >= sqlc.arg(from_day) AND d.day <= sqlc.arg(to_day)
      AND (CAST(sqlc.arg(media_type) AS TEXT) = '' OR a.media_type = sqlc.arg(media_type))
)
SELECT day, media_type, CAST(source_bucket AS TEXT) AS source_bucket,
       CAST(SUM(view_count) AS INTEGER) AS view_count,
       CAST(SUM(play_count) AS INTEGER) AS play_count,
       CAST(SUM(browse_seconds) AS INTEGER) AS browse_seconds
FROM dimensions
WHERE (CAST(sqlc.arg(source_bucket) AS TEXT) = '' OR source_bucket = sqlc.arg(source_bucket))
GROUP BY day, media_type, source_bucket
ORDER BY day, media_type, source_bucket;

-- SummarizeLibraryHealth: static inventory health and organization coverage over
-- live assets. Materializes distinct viewed/authored/tagged asset sets once to
-- eliminate duplicate EXISTS/NOT EXISTS probes per asset.
-- name: SummarizeLibraryHealth :one
WITH viewed_assets AS (
    SELECT asset_id FROM view_events WHERE kind = 'open' GROUP BY asset_id
),
authored_assets AS (
    SELECT asset_id FROM asset_authors GROUP BY asset_id
),
tagged_assets AS (
    SELECT asset_id FROM asset_tags GROUP BY asset_id
)
SELECT
    CAST(COALESCE(SUM(CASE WHEN v.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS ever_viewed_files_count,
    CAST(COALESCE(SUM(CASE WHEN v.asset_id IS NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS never_viewed_files_count,
    CAST(COALESCE(SUM(CASE WHEN au.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS authored_files_count,
    CAST(COALESCE(SUM(CASE WHEN tg.asset_id IS NOT NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS tagged_files_count,
    CAST(COALESCE(SUM(CASE WHEN au.asset_id IS NULL AND tg.asset_id IS NULL THEN 1 ELSE 0 END), 0) AS INTEGER) AS unorganized_files_count
FROM assets a
LEFT JOIN viewed_assets v ON v.asset_id = a.asset_id
LEFT JOIN authored_assets au ON au.asset_id = a.asset_id
LEFT JOIN tagged_assets tg ON tg.asset_id = a.asset_id;

-- SummarizeFavorites: live favorited asset total and window additions (UTC RFC3339; '' = all).
-- name: SummarizeFavorites :one
SELECT
    CAST(COUNT(*) AS INTEGER) AS favorite_files_count,
    CAST(COALESCE(SUM(CASE WHEN CAST(sqlc.arg(from_ts) AS TEXT) = ''
        OR f.created_at >= CAST(sqlc.arg(from_ts) AS TEXT)
        THEN 1 ELSE 0 END), 0) AS INTEGER) AS window_favorites_count
FROM favorites f
JOIN assets a ON a.asset_id = f.asset_id;

-- SummarizeLikes: live asset like totals and window additions (local YYYY-MM-DD day; '' = all).
-- name: SummarizeLikes :one
SELECT
    CAST(COUNT(*) AS INTEGER) AS total_likes_count,
    CAST(COUNT(DISTINCT l.asset_id) AS INTEGER) AS liked_files_count,
    CAST(COALESCE(SUM(CASE WHEN CAST(sqlc.arg(from_day) AS TEXT) = ''
        OR (l.day >= CAST(sqlc.arg(from_day) AS TEXT) AND l.day <= CAST(sqlc.arg(to_day) AS TEXT))
        THEN 1 ELSE 0 END), 0) AS INTEGER) AS window_likes_count
FROM likes l
JOIN assets a ON a.asset_id = l.asset_id;

-- SummarizeLibraryGrowth: live assets ingested on or after from_ts (UTC RFC3339; '' = all).
-- created_at is TEXT NOT NULL, so a.created_at >= '' is always true while
-- keeping the predicate sargable on idx_assets_created.
-- name: SummarizeLibraryGrowth :one
SELECT
    CAST(COUNT(*) AS INTEGER) AS window_added_files_count,
    CAST(COALESCE(SUM(a.size_bytes), 0) AS INTEGER) AS window_added_size_bytes
FROM assets a
WHERE a.created_at >= CAST(sqlc.arg(from_ts) AS TEXT);
