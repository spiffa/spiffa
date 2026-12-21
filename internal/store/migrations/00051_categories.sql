-- Asset categories, the old slugs of renamed assets, and rename requests.
--
-- assets.category is the asset's own category path, such as
-- environment/trees ('' for none); a part shows its root's. asset_aliases
-- are the slugs an asset had before a rename, which still lead to it.
-- requests is rebuilt as 00030 did, since SQLite cannot change a table's
-- CHECK, to take the kind rename; its columns, rowids, indexes and job's
-- CHECK stay as they were.

-- +goose Up
ALTER TABLE assets ADD COLUMN category TEXT NOT NULL DEFAULT '';
CREATE INDEX assets_by_category ON assets(project, category);
CREATE TABLE asset_aliases (
  slug TEXT PRIMARY KEY,
  asset_id TEXT NOT NULL REFERENCES assets(id),
  created TEXT NOT NULL,
  created_by TEXT REFERENCES principals(id)
) STRICT;
CREATE TABLE requests_new (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge','import','assets','rename')),
  target TEXT NOT NULL,
  asset_id TEXT REFERENCES assets(id),
  version_id TEXT REFERENCES versions(id),
  input TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(input)),
  manifest_hash BLOB REFERENCES blobs(hash),
  reason TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','allowed','denied')),
  requested_by TEXT NOT NULL REFERENCES principals(id),
  session TEXT NOT NULL DEFAULT 'default',
  created TEXT NOT NULL,
  decided_by TEXT REFERENCES principals(id),
  decided TEXT,
  replaces TEXT,
  changed TEXT CHECK (changed IS NULL OR json_valid(changed)),
  job TEXT CHECK (job IS NULL OR (kind = 'import' AND status = 'allowed'))
) STRICT;
INSERT INTO requests_new (rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job)
  SELECT rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job FROM requests;
DROP TABLE requests;
ALTER TABLE requests_new RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);

-- +goose Down
DELETE FROM requests WHERE kind = 'rename';
CREATE TABLE requests_old (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge','import','assets')),
  target TEXT NOT NULL,
  asset_id TEXT REFERENCES assets(id),
  version_id TEXT REFERENCES versions(id),
  input TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(input)),
  manifest_hash BLOB REFERENCES blobs(hash),
  reason TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','allowed','denied')),
  requested_by TEXT NOT NULL REFERENCES principals(id),
  session TEXT NOT NULL DEFAULT 'default',
  created TEXT NOT NULL,
  decided_by TEXT REFERENCES principals(id),
  decided TEXT,
  replaces TEXT,
  changed TEXT CHECK (changed IS NULL OR json_valid(changed)),
  job TEXT CHECK (job IS NULL OR (kind = 'import' AND status = 'allowed'))
) STRICT;
INSERT INTO requests_old (rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job)
  SELECT rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job FROM requests;
DROP TABLE requests;
ALTER TABLE requests_old RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);
DROP TABLE asset_aliases;
DROP INDEX assets_by_category;
ALTER TABLE assets DROP COLUMN category;
