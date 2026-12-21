-- Drafts that keep pictures: a pin's preview, a Screenshot's clean capture,
-- an owner's files, and the marks and pins of their comment data, so that a
-- reload or a dropped tunnel restores the composer with them. Comments have
-- had data and attachments (with a role and meta) since 00001.
--
-- PutDraft writes a draft with an upsert, never a REPLACE, which would
-- delete the draft and with it its pictures (ON DELETE CASCADE).
--
-- ord is an attachment's place among its comment's or its draft's, from 0
-- in the order they were given, which they are read in. Attachments written
-- before 00012 keep 0, their order then (by blob hash).

-- +goose Up
ALTER TABLE drafts ADD COLUMN data TEXT CHECK (data IS NULL OR json_valid(data));
ALTER TABLE attachments ADD COLUMN ord INTEGER NOT NULL DEFAULT 0;
CREATE TABLE draft_attachments (
  principal_id TEXT NOT NULL,
  key TEXT NOT NULL,
  blob_hash BLOB NOT NULL REFERENCES blobs(hash),
  role TEXT NOT NULL DEFAULT 'screenshot',
  meta TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
  ord INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (principal_id, key, blob_hash),
  FOREIGN KEY (principal_id, key) REFERENCES drafts(principal_id, key) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;
