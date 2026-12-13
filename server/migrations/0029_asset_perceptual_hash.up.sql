-- 0029_asset_perceptual_hash: perceptual hash table (dHash64 / pHash64) computed from 1024px thumbnails (Phase 6 D-13).
-- Separate table to avoid altering assets or disturbing existing browse queries and views.

CREATE TABLE asset_perceptual_hashes (
    asset_id       TEXT PRIMARY KEY REFERENCES assets(asset_id) ON DELETE CASCADE,
    thumb_rel_path TEXT NOT NULL,
    dhash64        INTEGER NOT NULL,
    phash64        INTEGER NOT NULL,
    algo_version   TEXT NOT NULL DEFAULT 'v1',
    computed_at    TEXT NOT NULL
);

CREATE INDEX idx_asset_phash_algo_asset
    ON asset_perceptual_hashes (algo_version, asset_id);
