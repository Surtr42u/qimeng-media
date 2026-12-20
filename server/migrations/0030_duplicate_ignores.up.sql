-- 0030_duplicate_ignores: pairwise duplicate/similar ignore records with content_version auto-invalidation (BL-DUP-3).

CREATE TABLE duplicate_ignores (
    asset_id_a        TEXT    NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    asset_id_b        TEXT    NOT NULL REFERENCES assets(asset_id) ON DELETE CASCADE,
    scope             TEXT    NOT NULL CHECK (scope IN ('exact', 'similar')),
    content_version_a INTEGER NOT NULL,
    content_version_b INTEGER NOT NULL,
    created_at        TEXT    NOT NULL,
    PRIMARY KEY (asset_id_a, asset_id_b, scope),
    CHECK (asset_id_a < asset_id_b)
);

CREATE INDEX idx_duplicate_ignores_scope
    ON duplicate_ignores (scope, created_at DESC);

CREATE INDEX idx_duplicate_ignores_b
    ON duplicate_ignores (asset_id_b);
