-- A version's file may be missing: named, with its role and meta, but with
-- no bytes, as a file an import found no exact copy of. missing is why,
-- such as "not found at import". A missing file has no blob and no git
-- ref; once purged it keeps its reason (purged and missing may both be
-- set).
--
-- SQLite cannot change a table's CHECK, so version_files is rebuilt as its
-- documentation says (ALTER TABLE, "Making Other Kinds Of Table Schema
-- Changes"): with the foreign keys off, which only a connection outside a
-- transaction can turn off, so this migration runs without goose's; the
-- copy keeps every id, which picks.file_id names. Its columns are the
-- ones 00001 made, which no later migration changed, plus missing.

-- +goose NO TRANSACTION
-- +goose Up
PRAGMA foreign_keys = OFF;
BEGIN;
CREATE TABLE version_files_new (id INTEGER PRIMARY KEY, version_id TEXT NOT NULL REFERENCES versions(id) ON DELETE CASCADE, role TEXT NOT NULL, name TEXT NOT NULL, blob_hash BLOB REFERENCES blobs(hash), mime TEXT NOT NULL DEFAULT '', git_ref TEXT, label TEXT, meta TEXT NOT NULL DEFAULT '{}', ord INTEGER NOT NULL DEFAULT 0, purged TEXT, missing TEXT, UNIQUE (version_id, role, name), CHECK ((((blob_hash IS NULL) <> (git_ref IS NULL)) AND missing IS NULL) OR purged IS NOT NULL OR (missing IS NOT NULL AND blob_hash IS NULL AND git_ref IS NULL))) STRICT;
INSERT INTO version_files_new (id, version_id, role, name, blob_hash, mime, git_ref, label, meta, ord, purged)
  SELECT id, version_id, role, name, blob_hash, mime, git_ref, label, meta, ord, purged FROM version_files;
DROP TABLE version_files;
ALTER TABLE version_files_new RENAME TO version_files;
CREATE INDEX version_files_blob ON version_files(blob_hash);
COMMIT;
PRAGMA foreign_keys = ON;
