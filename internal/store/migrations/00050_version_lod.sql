-- A model version's registered LOD levels (internal/lod): {"levels": [...]},
-- each a whole file or a set of nodes in one. NULL is none registered: Spiffa
-- detects them. They change on the same version (version.lod events).

-- +goose Up
ALTER TABLE versions ADD COLUMN lod TEXT CHECK (lod IS NULL OR json_valid(lod));

-- +goose Down
ALTER TABLE versions DROP COLUMN lod;
