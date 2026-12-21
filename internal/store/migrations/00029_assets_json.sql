-- The project's assets.json.
--
-- assets.entry_id is the id of the assets.json entry the asset is bound to;
-- several assets may carry one entry id. versions.folder and branch are the
-- checkout folder a version was published from and the branch it was on
-- then ('' for none), where Spiffa writes its entry; entry_version is the
-- version number the entry gives it. projects are the projects Spiffa knows:
-- id is the git directory their worktrees share (assets.project), else the
-- one folder; main the main worktree's folder; assets_path where the file
-- is in a checkout; use_rules the GLOB=USE pairs ([{"match","use"}]) that
-- give a new entry its use. reference_marks are the pictures of a thread
-- saved into a checkout as reference assets.

-- +goose Up
ALTER TABLE assets ADD COLUMN entry_id TEXT;
CREATE INDEX assets_by_entry ON assets(project, entry_id);
ALTER TABLE versions ADD COLUMN folder TEXT;
ALTER TABLE versions ADD COLUMN branch TEXT;
ALTER TABLE versions ADD COLUMN entry_version INTEGER;
CREATE TABLE projects (
  id TEXT PRIMARY KEY,
  main TEXT NOT NULL,
  assets_path TEXT NOT NULL DEFAULT 'assets.json',
  use_rules TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(use_rules)),
  created TEXT NOT NULL
) STRICT;
CREATE TABLE reference_marks (
  id TEXT PRIMARY KEY,
  thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
  blob_hash BLOB NOT NULL REFERENCES blobs(hash),
  asset_id TEXT NOT NULL REFERENCES assets(id),
  folder TEXT NOT NULL,
  path TEXT NOT NULL,
  hash TEXT NOT NULL,
  created_by TEXT NOT NULL REFERENCES principals(id),
  created TEXT NOT NULL,
  UNIQUE (thread_id, blob_hash)
) STRICT;
