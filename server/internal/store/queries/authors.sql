-- authors.sql: business-side author queries (M3 author system,
-- DOMAIN_RULES 6). The one-shot legacy import channel owns the Import*
-- prefixed queries in legacy_import.sql; every query here is deliberately
-- named outside that namespace (sqlc would collide otherwise).
-- ASCII-only comments here; see assets.sql header note (sqlc v1.31.1
-- multi-byte comment parser bug) and migrations/0001_init.up.sql for
-- Chinese explanations of the schema.
--
-- NOTE: the asset_characters write queries live in this file too (not
-- assets.sql) because this task's change scope names authors.sql as the
-- only new query file; they are the scanner-side output of the source
-- matching engine and read back via browse.sql ListAssetCharacterNames.

-- name: ListAuthors :many
-- GET /authors: every author (regular + COS unified, DOMAIN_RULES 6)
-- with its linked-asset count, cumulative view count and follow flag.
-- Sort = display_name ascending, same convention as GET /tags
-- (ListTags ORDER BY t.name, DOMAIN_RULES 7 name ordering).
-- Aggregate opens once per linked asset before joining authors. Shared
-- works still contribute to every linked author; zero-link authors stay.
WITH asset_views AS (
    SELECT ve.asset_id, COUNT(*) AS opens
    FROM view_events ve
    WHERE ve.kind = 'open'
      AND ve.asset_id IN (SELECT asset_id FROM asset_authors)
    GROUP BY ve.asset_id
)
SELECT au.id, au.display_name, au.type, au.followed, au.created_at,
       COUNT(aa.asset_id) AS file_count,
       COALESCE(SUM(av.opens), 0) AS view_count
FROM authors au
LEFT JOIN asset_authors aa ON aa.author_id = au.id
LEFT JOIN asset_views av ON av.asset_id = aa.asset_id
GROUP BY au.id
ORDER BY au.display_name;

-- SearchAuthorsFirstPage / SearchAuthorsAfterCursor: bounded AI author lookup.
-- Search is a literal substring on display_name or id. SQLite lower() folds
-- ASCII letters only; the API documents that non-ASCII matching is exact.
-- The binary (display_name, id) order is deterministic even for duplicate names.
-- The Go handler asks for page_limit+1 rows to detect a next cursor.
-- name: SearchAuthorsFirstPage :many
SELECT au.id, au.display_name, au.type
FROM authors au
WHERE (sqlc.arg(query) = ''
       OR instr(lower(au.display_name), lower(sqlc.arg(query))) > 0
       OR instr(lower(au.id), lower(sqlc.arg(query))) > 0)
ORDER BY au.display_name COLLATE BINARY ASC, au.id COLLATE BINARY ASC
LIMIT sqlc.arg(page_limit);

-- name: SearchAuthorsAfterCursor :many
SELECT au.id, au.display_name, au.type
FROM authors au
WHERE (sqlc.arg(query) = ''
       OR instr(lower(au.display_name), lower(sqlc.arg(query))) > 0
       OR instr(lower(au.id), lower(sqlc.arg(query))) > 0)
  AND (au.display_name COLLATE BINARY > sqlc.arg(cursor_name) COLLATE BINARY
       OR (au.display_name COLLATE BINARY = sqlc.arg(cursor_name) COLLATE BINARY
           AND au.id COLLATE BINARY > sqlc.arg(cursor_id) COLLATE BINARY))
ORDER BY au.display_name COLLATE BINARY ASC, au.id COLLATE BINARY ASC
LIMIT sqlc.arg(page_limit);

-- name: UpsertAuthor :exec
-- TXT import / COS scan author upsert keyed by the authoring-generated
-- id (GenerateAuthorID / GenerateCosAuthorID). Re-import never
-- duplicates authors; display_name tracks the (re)imported value. id is
-- the identity, so the ON CONFLICT branch must not touch followed
-- (re-importing a TXT must not reset the follow flag) nor created_at
-- (cold-start freshness, same rule as UpsertAsset).
-- origin (ADR-0032): creation/re-attestation channel stamp; the conflict
-- branch heals only untraceable rows (legacy -> this channel, DOMAIN_RULES
-- 10 heal rule) and never overwrites a known one (first-write wins).
INSERT INTO authors (id, display_name, type, followed, created_at, origin)
VALUES (?, ?, ?, 0, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    display_name = excluded.display_name,
    origin = CASE WHEN authors.origin = 'legacy' THEN excluded.origin ELSE authors.origin END;

-- name: SetAuthorFollow :execrows
-- Follow is an author-level boolean (DOMAIN_RULES 5/6: no counter,
-- unsetting just clears it). 0 rows affected = unknown authorId; the
-- caller maps that to 404.
UPDATE authors SET followed = ? WHERE id = ?;

-- name: AddAssetAuthor :exec
-- Idempotent many-to-many link (PK asset_id+author_id in 0001). Used by
-- the TXT unified rebuild and by COS scanning (author -> files mapping
-- recorded at scan time, GUIDE_AUTHOR).
-- Provenance (ADR-0032, migration 0016): created_at = link (re)insert
-- moment (RFC3339 millis, rebuild paths delete-then-insert so it refreshes
-- on every rebuild -- same convention as the replace-style tag PUT);
-- origin = write channel (store provenance vocabulary, single source
-- store/provenance.go). DO NOTHING keeps the first stamp when the link
-- already exists from another channel (first-write wins, DOMAIN_RULES 10).
INSERT INTO asset_authors (asset_id, author_id, created_at, origin)
VALUES (?, ?, ?, ?)
ON CONFLICT (asset_id, author_id) DO NOTHING;

-- name: DeleteAssetAuthorsByAuthorIds :exec
-- Unified rebuild step 1: drop every existing link of all authors that
-- appear in any imported TXT source, then the caller re-inserts the
-- fully merged set (cross-TXT union semantics: no single TXT may
-- overwrite another TXT's links; old-project
-- rebuildAssociationsFromBlocks behavior).
DELETE FROM asset_authors
WHERE author_id IN (sqlc.slice('author_ids'));

-- name: ListNormalAssetsForAuthorMatch :many
-- The TXT work-name matching domain: all assets of normal libraries.
-- COS assets are excluded by the DOMAIN_RULES 6 isolation rule (regular
-- authors only ever match non-COS files).
SELECT a.asset_id, a.file_name
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.kind = 'normal';

-- name: DeleteAssetCharacters :exec
-- Character rows are scanner-recomputed output: delete-then-insert on
-- every (re)ingest = upsert-with-overwrite semantics. Rename/ moves that
-- change mtime re-ingest through UpsertAsset (whose DO UPDATE already
-- overwrites the source column via excluded.source) followed by this
-- delete+insert, so both enrichment columns are recomputed from the new
-- file name.
DELETE FROM asset_characters WHERE asset_id = ?;

-- name: AddAssetCharacter :exec
-- One row per (asset, source, character) canonical pair (migration 0028
-- composite PK (asset_id, source_name, character_name), non-null
-- source_name defaults to '' when unattributed).
-- Provenance (ADR-0032, migration 0016): scanner-derived rows use
-- store.OriginScanner; explicit user/AI annotation rows use
-- store.OriginClient. created_at is the truth-refresh timestamp.
INSERT INTO asset_characters (asset_id, source_name, character_name, created_at, origin)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (asset_id, source_name, character_name) DO NOTHING;

-- name: UpdateAssetSource :exec
-- Single-asset source refresh (legacy/direct update). Prefer
-- UpdateAssetSourceIfInferred for scanner paths and
-- UpdateAssetSourceWithOrigin for explicit annotation paths.
UPDATE assets SET source = ?, updated_at = ? WHERE asset_id = ?;

-- name: UpdateAssetSourceIfInferred :execrows
-- Guarded scanner enrichment update (Phase 5 D-12): updates source only
-- while source_origin = 'inferred'. Returns 0 rows if the asset was
-- deleted or concurrently locked as 'explicit', so callers skip
-- rewriting asset_characters without race windows.
UPDATE assets
SET source = ?, updated_at = ?
WHERE asset_id = ? AND source_origin = 'inferred';

-- name: UpdateAssetSourceWithOrigin :execrows
-- Explicit annotation or reset-to-inferred source update (Phase 5 D-12).
-- Returns 0 rows when asset_id does not exist.
UPDATE assets
SET source = ?, source_origin = ?, updated_at = ?
WHERE asset_id = ?;

-- name: UpdateAssetCosWork :exec
-- Single-asset COS work refresh (migration 0008). recomputeCosAuthor calls
-- it on every path that changes rel_path without re-ingesting (API
-- move/rename via EnrichAsset, scan move-merge): the work is derived from
-- rel_path, so it must be recomputed together with the author links.
-- NULL work = file sits directly under the author directory (old-app
-- "other" bucket, DOMAIN_RULES 6) -- the refresh is overwrite-in-full,
-- including the NULL case, so a file moved out of a work directory
-- unlinks from it.
UPDATE assets SET cos_work = ?, updated_at = ? WHERE asset_id = ?;

-- name: DeleteAssetAuthorsByAssetID :exec
-- Single-asset link removal (EnrichAsset COS branch recompute:
-- delete-then-insert, same overwrite semantics as asset_characters).
DELETE FROM asset_authors WHERE asset_id = ?;

-- name: DeleteOrphanCosAuthors :execrows
-- Post-scan garbage collection: COS authors arise from scanned directory
-- structure; once every file of an author directory is gone (rename/delete
-- at the filesystem level), the author row has zero links and must be
-- removed (old-project deleteOrphanCosAuthors semantics; the authors.type
-- CHECK on 'cos' is more reliable than a LIKE 'cos\\_%' prefix).
DELETE FROM authors
WHERE type = 'cos'
  AND NOT EXISTS (SELECT 1 FROM asset_authors aa WHERE aa.author_id = authors.id);

-- name: ListAssetsForEnrichmentByLibrary :many
-- Full-library asset rows for explicit recomputation (custom_sources
-- change / engine self-heal): only inferred rows are eligible; explicit
-- user/AI annotations (source_origin='explicit', Phase 5 D-12) are
-- skipped and never overwritten.
SELECT asset_id, file_name, rel_path
FROM assets
WHERE library_id = ? AND source_origin = 'inferred';

-- name: ListAuthorNamesForAssets :many
-- Batch author-name lookup for list endpoints (AssetSummary.authorNames):
-- every author (regular + COS, no type filter) of the given assets, one
-- row per (asset_id, author) pair. asset_ids_json is a JSON array
-- consumed by json_each -- same parameter shape as the browse filter
-- params (see browse.sql header for the sqlc parser constraints that
-- dictate it). Names sort by display_name, same convention as the
-- detail-side ListAssetAuthorRefs.
SELECT aa.asset_id, au.display_name
FROM asset_authors aa JOIN authors au ON au.id = aa.author_id
WHERE aa.asset_id IN (SELECT value FROM json_each(sqlc.narg(asset_ids_json)))
ORDER BY aa.asset_id, au.display_name;

-- name: DeleteAuthor :execrows
-- Author management delete (DELETE /authors/{authorId}, ADR-0024 rev5):
-- removes the row itself. The caller (authorattach.DeleteAuthor) already
-- removed the fragment blocks (TXT truth), the upload entries and every
-- asset_authors link in the same transaction -- media files and assets
-- stay untouched (DOMAIN_RULES 6 "deleting an author keeps the files").
DELETE FROM authors WHERE id = ?;

-- name: UpdateAuthorDisplayName :execrows
-- Author management rename, same-identity half (display name only, the
-- generated id of the canonical alias list is unchanged). Identity
-- migration (id change) goes through CopyAuthorWithNewID +
-- RenameAssetAuthors + DeleteAuthor instead.
UPDATE authors SET display_name = ? WHERE id = ?;

-- name: RenameAssetAuthors :execrows
-- Author management rename, identity-migration step 2: every link moves
-- to the new identity. FK direction requires the new parent row to exist
-- first (CopyAuthorWithNewID) and the old row to be deleted last.
UPDATE asset_authors SET author_id = ? WHERE author_id = ?;

-- name: CopyAuthorWithNewID :execrows
-- Author management rename, identity-migration step 1: insert the new
-- identity row carrying over every attribute of the old row (followed /
-- created_at / origin; type stays as-is, callers only rename regular
-- authors). Parameter order follows the INSERT column list then the
-- selector: (new id, new display name, old id).
INSERT INTO authors (id, display_name, type, followed, created_at, origin)
SELECT ?, ?, au.type, au.followed, au.created_at, au.origin FROM authors au WHERE au.id = ?;

-- name: CountAssetAuthorsByAuthorID :one
-- Author merge step 1a: total source links before migration. The merge
-- compares this with CountSharedAssetAuthors to report moved vs deduped.
SELECT COUNT(*) FROM asset_authors WHERE author_id = ?;

-- name: CountSharedAssetAuthors :one
-- Author merge step 1b: assets already linked to BOTH identities. Their
-- target row is kept verbatim (origin/created_at preserved) and only the
-- source row is deleted.
SELECT COUNT(*)
FROM asset_authors src
JOIN asset_authors dst ON dst.asset_id = src.asset_id
WHERE src.author_id = sqlc.arg(source_author_id)
  AND dst.author_id = sqlc.arg(target_author_id);

-- name: MergeAssetAuthors :exec
-- Author merge step 2: move non-conflicting source links to the target.
-- UPDATE OR IGNORE leaves the target's existing row (and its provenance)
-- untouched when the same asset is already linked to the target; a
-- follow-up DeleteAssetAuthorsByAuthorID removes those leftover source
-- rows. Non-conflicting rows keep created_at/origin (ADR-0032: never
-- fabricate provenance during a merge).
UPDATE OR IGNORE asset_authors SET author_id = sqlc.arg(target_author_id)
WHERE author_id = sqlc.arg(source_author_id);

-- name: DeleteAssetAuthorsByAuthorID :exec
-- Author merge step 3: drop the deduped source rows left behind by
-- MergeAssetAuthors (and any source row should the target row disappear
-- concurrently). Author delete itself uses DeleteAssetAuthorsByAuthorIds.
DELETE FROM asset_authors WHERE author_id = ?;

-- ExportListAssets: full asset dump used by authorattach.MasterTXT to project
-- author-work lines in deterministic natural (file_name, rel_path, asset_id) order.
-- name: ExportListAssets :many
SELECT a.asset_id         AS asset_id,
       l.name             AS library_name,
       a.file_name        AS file_name,
       a.rel_path         AS rel_path,
       a.media_type       AS media_type,
       a.size_bytes       AS size_bytes,
       a.mtime            AS mtime,
       a.duration_ms      AS duration_ms,
       a.width            AS width,
       a.height           AS height,
       a.created_at       AS created_at,
       a.tag_set_updated_at AS tag_set_updated_at,
       l.kind             AS library_kind
FROM assets AS a
JOIN libraries AS l ON l.id = a.library_id
ORDER BY qimeng_natural_sort_key(a.file_name), qimeng_natural_sort_key(a.rel_path), a.asset_id;

-- ExportAssetAuthors: full author-asset link projection used by
-- authorattach.MasterTXT to materialize regular author work lines.
-- name: ExportAssetAuthors :many
SELECT aa.author_id AS author_id,
       aa.asset_id  AS asset_id,
       aa.created_at AS created_at,
       aa.origin     AS origin
FROM asset_authors AS aa
ORDER BY aa.author_id, aa.asset_id;
