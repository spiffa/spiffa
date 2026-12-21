-- Agents ask for the import of the old review pages too (kind import,
-- target import): input is what its dry run found, and job the import job
-- that allowing it started, NULL until then and for every other kind.
--
-- SQLite cannot change a table's CHECK, so requests is rebuilt as its
-- documentation says (ALTER TABLE, "Making Other Kinds Of Table Schema
-- Changes"); no table refers to it. Its columns are the ones 00015 made,
-- which no later migration changed, plus job.

-- +goose Up
CREATE TABLE requests_new (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge','import')),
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
    decided_by, decided, replaces, changed)
  SELECT rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed FROM requests;
DROP TABLE requests;
ALTER TABLE requests_new RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);
