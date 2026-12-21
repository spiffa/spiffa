-- A verdict may decline a version: the owner's "no, don't use this, and
-- don't iterate on it", which awaits no agent's answer. reviews is rebuilt
-- as 00051 rebuilt requests, since SQLite cannot change a table's CHECK;
-- its columns, rowids and indexes stay as they were.

-- +goose Up
CREATE TABLE reviews_new (
  id TEXT PRIMARY KEY,
  version_id TEXT NOT NULL REFERENCES versions(id),
  reviewer_id TEXT NOT NULL REFERENCES principals(id),
  verdict TEXT NOT NULL CHECK (verdict IN ('approved','changes_requested','declined')),
  body TEXT NOT NULL DEFAULT '',
  created TEXT NOT NULL,
  client_id TEXT
) STRICT;
INSERT INTO reviews_new (rowid, id, version_id, reviewer_id, verdict, body, created, client_id)
  SELECT rowid, id, version_id, reviewer_id, verdict, body, created, client_id FROM reviews;
DROP TABLE reviews;
ALTER TABLE reviews_new RENAME TO reviews;
CREATE INDEX reviews_by_version ON reviews(version_id, created DESC);
CREATE UNIQUE INDEX reviews_client_id ON reviews(client_id);

-- +goose Down
DELETE FROM reviews WHERE verdict = 'declined';
CREATE TABLE reviews_old (
  id TEXT PRIMARY KEY,
  version_id TEXT NOT NULL REFERENCES versions(id),
  reviewer_id TEXT NOT NULL REFERENCES principals(id),
  verdict TEXT NOT NULL CHECK (verdict IN ('approved','changes_requested')),
  body TEXT NOT NULL DEFAULT '',
  created TEXT NOT NULL,
  client_id TEXT
) STRICT;
INSERT INTO reviews_old (rowid, id, version_id, reviewer_id, verdict, body, created, client_id)
  SELECT rowid, id, version_id, reviewer_id, verdict, body, created, client_id FROM reviews;
DROP TABLE reviews;
ALTER TABLE reviews_old RENAME TO reviews;
CREATE INDEX reviews_by_version ON reviews(version_id, created DESC);
CREATE UNIQUE INDEX reviews_client_id ON reviews(client_id);
