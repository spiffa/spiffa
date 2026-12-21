-- Pending assets.json changes: what Spiffa would have written into a project's
-- main checkout, which it never writes, held per project and entry until an
-- agent picks it into its own worktree and main's file has it.
--
-- entry is the entry as the write made it (for a remove, as it was), fields
-- the members the change sets, base main's own entry when it was first held
-- (NULL when main had none), picture a reference picture {path, hash} to
-- write beside it. picked, picked_by and picked_folder record a pick; NULL
-- while it is pending. requests is rebuilt as 00051 did, to take the kind
-- adopt; its columns, rowids and indexes stay as they were.

-- +goose Up
CREATE TABLE pending_entries (
  project TEXT NOT NULL REFERENCES projects(id),
  entry_id TEXT NOT NULL,
  op TEXT NOT NULL CHECK (op IN ('set','remove')),
  entry TEXT NOT NULL CHECK (json_valid(entry)),
  fields TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(fields)),
  base TEXT CHECK (base IS NULL OR json_valid(base)),
  picture TEXT CHECK (picture IS NULL OR json_valid(picture)),
  why TEXT NOT NULL,
  created TEXT NOT NULL,
  updated TEXT NOT NULL,
  held_by TEXT REFERENCES principals(id),
  picked TEXT,
  picked_by TEXT REFERENCES principals(id),
  picked_folder TEXT,
  PRIMARY KEY (project, entry_id)
) STRICT;
CREATE TABLE requests_new (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge','import','assets','rename','adopt')),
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
DELETE FROM requests WHERE kind = 'adopt';
CREATE TABLE requests_old (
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
INSERT INTO requests_old (rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job)
  SELECT rowid, id, kind, target, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job FROM requests;
DROP TABLE requests;
ALTER TABLE requests_old RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);
DROP TABLE pending_entries;
