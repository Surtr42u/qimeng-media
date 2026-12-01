-- dedup queries (Phase 4 D-11 / ADR-0059: asset_merges audit and idempotency).
-- ASCII-only comments here; see assets.sql header note for sqlc v1.31.1.

-- name: GetAssetMergeByIdempotencyKey :one
SELECT merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json,
       content_sha256, library_kind, result_json, created_at
FROM asset_merges
WHERE idempotency_key = sqlc.arg(idempotency_key);

-- name: InsertAssetMerge :exec
INSERT INTO asset_merges (
    merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json,
    content_sha256, library_kind, result_json, created_at
) VALUES (
    sqlc.arg(merge_id),
    sqlc.arg(idempotency_key),
    sqlc.arg(keep_asset_id),
    sqlc.arg(merged_asset_ids_json),
    sqlc.arg(content_sha256),
    sqlc.arg(library_kind),
    sqlc.arg(result_json),
    sqlc.arg(created_at)
);
