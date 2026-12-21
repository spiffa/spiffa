-- Agents ask for the first fill of a project's assets.json too (kind
-- assets): the owner allows it, as an import.
--
-- requests is rebuilt as 00028 did, since SQLite cannot change a table's
-- CHECK; its columns, rowids, indexes and job's CHECK stay as they were.

-- +goose Up
CREATE TABLE requests_new (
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
INSERT INTO requests_new (rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job)
  SELECT rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job FROM requests;
DROP TABLE requests;
ALTER TABLE requests_new RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);
