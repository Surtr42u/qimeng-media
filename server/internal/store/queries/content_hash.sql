-- content_hash queries (Phase 4 D-08/D-09: SHA-256 fingerprint persistence,
-- size-based precheck for ingest-local fast path, and conditional backfill).
-- ASCII-only comments here; see assets.sql header note for sqlc v1.31.1.

-- name: SetAssetContentSHA256 :exec
UPDATE assets
SET content_sha256 = sqlc.arg(content_sha256)
WHERE asset_id = sqlc.arg(asset_id);

-- name: ClearAssetContentSHA256 :exec
UPDATE assets
SET content_sha256 = NULL
WHERE asset_id = sqlc.arg(asset_id);

-- name: UpdateAssetContentSHA256IfMatch :execrows
-- Conditional writeback for background SHA-256 backfill: only persists when
-- the enabled library root, path, size, mtime, updated_at still match the
-- snapshot observed before hashing and content_sha256 is still absent.
UPDATE assets
SET content_sha256 = sqlc.arg(content_sha256)
WHERE asset_id = sqlc.arg(asset_id)
  AND library_id = sqlc.arg(library_id)
  AND rel_path = sqlc.arg(rel_path)
  AND size_bytes = sqlc.arg(size_bytes)
  AND mtime = sqlc.arg(mtime)
  AND updated_at = sqlc.arg(updated_at)
  AND (content_sha256 IS NULL OR content_sha256 = '')
  AND EXISTS (
      SELECT 1 FROM libraries l
      WHERE l.id = assets.library_id
        AND l.enabled = 1
        AND l.root_path = sqlc.arg(root_path)
  );

-- name: HasEnabledAssetBySize :one
-- Fast precheck for ingest-local same-volume rename (D-09): uses
-- idx_assets_size_bytes and stops at the first matching enabled-library asset.
SELECT CAST(COUNT(*) AS INTEGER) FROM (
    SELECT 1
    FROM assets a
    JOIN libraries l ON l.id = a.library_id
    WHERE l.enabled = 1 AND a.size_bytes = sqlc.arg(size_bytes)
    LIMIT 1
);

-- name: ListEnabledAssetsBySize :many
-- Candidate assets sharing size_bytes across enabled libraries (reused by P4-3
-- exact deduplication).
SELECT a.asset_id, a.library_id, l.root_path, a.rel_path, a.file_name, a.media_type, a.size_bytes, a.mtime, a.content_sha256, a.content_version
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1 AND a.size_bytes = sqlc.arg(size_bytes)
ORDER BY a.asset_id ASC;

-- name: ListAssetsMissingContentHashPage :many
-- Keyset-paginated scan of enabled-library assets missing content_sha256
-- (strictly bounded per page, no OFFSET).
SELECT a.asset_id, a.library_id, l.root_path, a.rel_path, a.size_bytes, a.mtime, a.updated_at
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND (a.content_sha256 IS NULL OR a.content_sha256 = '')
  AND a.asset_id > sqlc.arg(after_id)
ORDER BY a.asset_id ASC
LIMIT sqlc.arg(page_size);

-- name: ListDuplicateAssetsByHash :many
-- Exact content fingerprint match across enabled libraries (Phase 4 P4-3b).
SELECT a.asset_id, a.library_id, l.kind AS library_kind, a.rel_path, a.file_name, a.media_type, a.size_bytes, a.content_sha256
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.size_bytes = sqlc.arg(size_bytes)
  AND a.content_sha256 = sqlc.arg(content_sha256)
ORDER BY a.created_at ASC, a.asset_id ASC;

-- name: UpdateAssetMtime :exec
-- Updates mtime after hash-matched move reconciliation so subsequent scans hit
-- the zero-read size+mtime fast path without clearing content_sha256.
UPDATE assets
SET mtime = sqlc.arg(mtime), updated_at = sqlc.arg(updated_at)
WHERE asset_id = sqlc.arg(asset_id);

-- name: GetAssetContentMeta :one
-- Reads content_sha256 and optimistic-lock content_version for detail/replace.
SELECT content_sha256, content_version
FROM assets
WHERE asset_id = sqlc.arg(asset_id);

-- name: ReplaceAssetContentIfVersion :execrows
-- Optimistic-lock content replacement update (Phase 4 P4-3c).
UPDATE assets
SET rel_path = sqlc.arg(rel_path),
    file_name = sqlc.arg(file_name),
    media_type = sqlc.arg(media_type),
    size_bytes = sqlc.arg(size_bytes),
    mtime = sqlc.arg(mtime),
    duration_ms = sqlc.arg(duration_ms),
    width = sqlc.arg(width),
    height = sqlc.arg(height),
    video_codec = sqlc.arg(video_codec),
    audio_codec = sqlc.arg(audio_codec),
    content_sha256 = sqlc.arg(content_sha256),
    content_version = content_version + 1,
    updated_at = sqlc.arg(updated_at)
WHERE asset_id = sqlc.arg(asset_id)
  AND content_version = sqlc.arg(expected_content_version);
