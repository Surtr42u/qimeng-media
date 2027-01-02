-- Keep the scanner reconciliation read unchanged. Name suggestions need
-- every filename in the same library, including COS/disabled libraries.
-- No LIKE prefilter: whitespace/alias matching happens in the pure engine.
-- name: ListFileNamesForSuggestions :many
SELECT file_name FROM assets WHERE library_id = ?;

-- ListAssetsForSequenceGaps: bounded asset list for sequence gap analysis
-- (GET /api/v1/assets/sequence-gaps, Phase 5 D-18).
-- name: ListAssetsForSequenceGaps :many
SELECT a.asset_id, a.rel_path, a.file_name, a.media_type
FROM assets a
WHERE a.library_id = sqlc.arg(library_id)
  AND (sqlc.narg(source) IS NULL OR a.source = sqlc.narg(source))
  AND (sqlc.narg(media_type) IS NULL OR a.media_type = sqlc.narg(media_type))
  AND (sqlc.narg(character) IS NULL OR EXISTS (
      SELECT 1 FROM asset_characters ac
      WHERE ac.asset_id = a.asset_id AND ac.character_name = sqlc.narg(character)))
  AND a.rel_path >= CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN '' ELSE sqlc.narg(directory) || '/' END
  AND a.rel_path < CASE WHEN sqlc.narg(directory) IS NULL OR sqlc.narg(directory) = '' THEN char(1114111) ELSE sqlc.narg(directory) || '0' END
  AND (sqlc.narg(directory) IS NULL
       OR a.rel_path = CASE
           WHEN sqlc.narg(directory) = '' THEN a.file_name
           ELSE sqlc.narg(directory) || '/' || a.file_name
       END)
ORDER BY qimeng_natural_sort_key(a.file_name) ASC, a.asset_id ASC
LIMIT sqlc.arg(row_limit);
