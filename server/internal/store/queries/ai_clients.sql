-- ai client credentials and write audit (ADR-0057 P1).
-- ASCII-only comments (sqlc v1.31.1 multi-byte comment parser bug).
-- Timestamps are TEXT in the store-wide UTC RFC3339 millisecond format.
-- Plaintext tokens never reach this layer: only auth.TokenHash output is stored
-- and looked up.

-- name: CreateAiClient :exec
INSERT INTO ai_clients (
    id, label, token_hash, scopes_json, device_ids_json, created_at,
    expires_at, revoked_at, last_used_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetAiClient :one
SELECT * FROM ai_clients WHERE id = ?;

-- name: GetAiClientByTokenHash :one
SELECT * FROM ai_clients WHERE token_hash = ?;

-- name: ListAiClients :many
SELECT * FROM ai_clients ORDER BY created_at DESC, id DESC;

-- name: RevokeAiClient :execrows
UPDATE ai_clients SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL;

-- name: RotateAiClientToken :execrows
UPDATE ai_clients SET token_hash = ? WHERE id = ? AND revoked_at IS NULL;

-- name: UpdateAiClientScopes :execrows
UPDATE ai_clients SET scopes_json = ? WHERE id = ?;

-- name: TouchAiClientLastUsed :exec
UPDATE ai_clients SET last_used_at = ? WHERE id = ?;

-- name: InsertAiAudit :exec
INSERT INTO ai_audit (
    client_id, method, path, action, status_code, request_id, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?);
-- name: ListAiAuditByClient :many
SELECT * FROM ai_audit
WHERE client_id = ?
ORDER BY created_at DESC, id DESC
LIMIT ?;

-- name: ListAiAudit :many
-- Audit list for the admin console: optional exact client filter, optional action
-- prefix, newest-first keyset cursor on (created_at, id). Empty string means "no
-- filter" so the generated parameter set stays fixed.
SELECT * FROM ai_audit
WHERE (sqlc.arg(client_id) = '' OR client_id = sqlc.arg(client_id))
  AND (sqlc.arg(action_prefix) = ''
       OR substr(action, 1, length(sqlc.arg(action_prefix))) = sqlc.arg(action_prefix))
  AND (sqlc.arg(before_created_at) = ''
       OR created_at < sqlc.arg(before_created_at)
       OR (created_at = sqlc.arg(before_created_at) AND id < sqlc.arg(before_id)))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_limit);
