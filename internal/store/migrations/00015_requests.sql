-- Requests agents file for what only the owner may do: register or change
-- a look (kind look, target look:<profile id>), archive an asset (archive,
-- archive:<asset id>) or remove a version's files (purge, purge:<version
-- id>). A target has at most one pending request: a new one replaces it.
-- A request is never changed but to decide it, once: status becomes
-- allowed or denied, with who decided and when. input is what a look
-- registers or changes, {} for the other kinds; manifest_hash is the
-- module a look stored when it was filed, which a decision lets go of.
-- session is the requester's, whose waits hear of the decision. replaces
-- is the pending request it replaced, which is gone, and changed what
-- differs from that one, a JSON array of names; both NULL for none.
--
-- assets.created_by, which nothing wrote before, is the author of each
-- asset's first version; an asset without one keeps NULL.

-- +goose Up
CREATE TABLE requests (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge')),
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
  changed TEXT CHECK (changed IS NULL OR json_valid(changed))
) STRICT;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);
UPDATE assets SET created_by = (SELECT v.author_id FROM versions v WHERE v.asset_id = assets.id ORDER BY v.number LIMIT 1)
  WHERE created_by IS NULL;
