-- file_intents queries (Phase 4 D-10: in-flight physical file intent journal).
-- ASCII-only comments here; see assets.sql header note for sqlc v1.31.1.

-- name: CreateFileIntent :exec
INSERT INTO file_intents (
    intent_id, kind, library_id, asset_id, source_path,
    target_path, staging_path, payload_json, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetFileIntent :one
SELECT intent_id, kind, library_id, asset_id, source_path,
       target_path, staging_path, payload_json, created_at, updated_at
FROM file_intents
WHERE intent_id = ?;

-- name: ListFileIntents :many
SELECT intent_id, kind, library_id, asset_id, source_path,
       target_path, staging_path, payload_json, created_at, updated_at
FROM file_intents
ORDER BY created_at ASC, intent_id ASC;

-- name: UpdateFileIntentStage :execrows
UPDATE file_intents
SET staging_path = ?, payload_json = ?, updated_at = ?
WHERE intent_id = ?;

-- name: DeleteFileIntent :exec
DELETE FROM file_intents WHERE intent_id = ?;
