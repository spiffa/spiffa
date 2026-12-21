-- The core model: who is who, assets and their versions, files, threads,
-- verdicts, picks, links, drafts and the event log. Every table is STRICT.
-- Times are store.Now() text (2006-01-02T15:04:05.000Z, UTC).

-- +goose Up
CREATE TABLE principals (id TEXT PRIMARY KEY, kind TEXT NOT NULL CHECK (kind IN ('owner','agent','viewer')), display_name TEXT NOT NULL, created TEXT NOT NULL) STRICT;
CREATE TABLE devices (id TEXT PRIMARY KEY, principal_id TEXT NOT NULL REFERENCES principals(id), label TEXT NOT NULL, cookie_hash BLOB NOT NULL UNIQUE, user_agent TEXT, created TEXT NOT NULL, last_seen TEXT, last_ip TEXT, revoked TEXT) STRICT;
CREATE TABLE pairing_codes (code_hash BLOB PRIMARY KEY, principal_id TEXT NOT NULL REFERENCES principals(id), created TEXT NOT NULL, expires TEXT NOT NULL, used TEXT, used_by_device TEXT REFERENCES devices(id)) STRICT;
CREATE TABLE tokens (id TEXT PRIMARY KEY, principal_id TEXT NOT NULL REFERENCES principals(id), token_hash BLOB NOT NULL UNIQUE, scopes TEXT NOT NULL DEFAULT 'rw', created TEXT NOT NULL, last_used TEXT, revoked TEXT) STRICT;

-- code_key names a code review by its repository, bases and heads, so opening
-- the same branches again finds the same asset; other kinds leave it NULL.
-- active is when someone last made, opened (a code review) or acted on the
-- asset (an event with an actor); a code version Spiffa records on a read does
-- not count.
CREATE TABLE assets (id TEXT PRIMARY KEY, slug TEXT NOT NULL UNIQUE, kind TEXT NOT NULL CHECK (kind IN ('code','text','image','model','scene','video','audio')), name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '', meta TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)), code_key TEXT UNIQUE, created TEXT NOT NULL, active TEXT NOT NULL, created_by TEXT REFERENCES principals(id), archived TEXT) STRICT;
CREATE TABLE asset_tags (asset_id TEXT NOT NULL REFERENCES assets(id) ON DELETE CASCADE, tag TEXT NOT NULL, PRIMARY KEY (asset_id, tag)) STRICT, WITHOUT ROWID;

-- number counts drafts too, so a number is never used twice for an asset.
-- profile is the render profile and build the version was published with.
CREATE TABLE versions (id TEXT PRIMARY KEY, asset_id TEXT NOT NULL REFERENCES assets(id), number INTEGER NOT NULL, label TEXT, note TEXT NOT NULL DEFAULT '', author_id TEXT REFERENCES principals(id), source TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(source)), profile TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(profile)), draft INTEGER NOT NULL DEFAULT 0 CHECK (draft IN (0,1)), parent_id TEXT REFERENCES versions(id), withdrawn TEXT, created TEXT NOT NULL, UNIQUE (asset_id, number)) STRICT;
-- version_commits is what a code version saw of each item of the review (a
-- stack has several): its name, base and head refs, and the commits they were
-- at. seen is when Spiffa first saw head_sha; base_sha is NULL when the base
-- could not be read.
CREATE TABLE version_commits (version_id TEXT NOT NULL REFERENCES versions(id) ON DELETE CASCADE, item INTEGER NOT NULL, name TEXT NOT NULL, base TEXT NOT NULL, head TEXT NOT NULL, base_sha TEXT, head_sha TEXT NOT NULL, seen TEXT NOT NULL, PRIMARY KEY (version_id, item)) STRICT, WITHOUT ROWID;
CREATE TABLE blobs (hash BLOB PRIMARY KEY, size INTEGER NOT NULL, mime TEXT NOT NULL, created TEXT NOT NULL, verified TEXT) STRICT, WITHOUT ROWID;
CREATE TABLE version_files (id INTEGER PRIMARY KEY, version_id TEXT NOT NULL REFERENCES versions(id) ON DELETE CASCADE, role TEXT NOT NULL, name TEXT NOT NULL, blob_hash BLOB REFERENCES blobs(hash), mime TEXT NOT NULL DEFAULT '', git_ref TEXT, label TEXT, meta TEXT NOT NULL DEFAULT '{}', ord INTEGER NOT NULL DEFAULT 0, purged TEXT, UNIQUE (version_id, role, name), CHECK ((blob_hash IS NULL) <> (git_ref IS NULL) OR purged IS NOT NULL)) STRICT;
-- mime is the file's own type, from its name's extension (files.MIMEFor), else
-- its blob's: one blob can be a .glb in one version and a .bin in another.
CREATE INDEX version_files_blob ON version_files(blob_hash);
CREATE TABLE derivatives (source_hash BLOB NOT NULL REFERENCES blobs(hash), recipe TEXT NOT NULL, recipe_rev INTEGER NOT NULL, params_hash BLOB NOT NULL DEFAULT x'', output_hash BLOB REFERENCES blobs(hash), state TEXT NOT NULL CHECK (state IN ('queued','running','done','failed')), error TEXT, tool_version TEXT, created TEXT NOT NULL, last_used TEXT, PRIMARY KEY (source_hash, recipe, recipe_rev, params_hash)) STRICT, WITHOUT ROWID;
CREATE TABLE pending_uploads (id TEXT PRIMARY KEY, blob_hash BLOB, principal_id TEXT, expires TEXT NOT NULL) STRICT;
CREATE TABLE links (id INTEGER PRIMARY KEY, from_asset TEXT NOT NULL REFERENCES assets(id), from_version TEXT REFERENCES versions(id), to_asset TEXT NOT NULL REFERENCES assets(id), to_version TEXT REFERENCES versions(id), type TEXT NOT NULL CHECK (type IN ('made_from','implements','plans','part_of','replaces','uses','reference','related')), note TEXT NOT NULL DEFAULT '', created TEXT NOT NULL, created_by TEXT REFERENCES principals(id)) STRICT;
CREATE UNIQUE INDEX links_once ON links(from_asset, coalesce(from_version,''), to_asset, coalesce(to_version,''), type);

-- resolved_in is the version number a thread was fixed in. client_id is the
-- page's id for a thread or comment, so a retried POST makes no second row.
CREATE TABLE threads (id TEXT PRIMARY KEY, asset_id TEXT NOT NULL REFERENCES assets(id), version_id TEXT NOT NULL REFERENCES versions(id), file_role TEXT, anchor TEXT CHECK (anchor IS NULL OR json_valid(anchor)), medium TEXT GENERATED ALWAYS AS (json_extract(anchor,'$.kind')) VIRTUAL, status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved')), resolved_by TEXT REFERENCES principals(id), resolved_at TEXT, resolved_in INTEGER, imported INTEGER NOT NULL DEFAULT 0 CHECK (imported IN (0,1)), client_id TEXT UNIQUE, created_by TEXT NOT NULL REFERENCES principals(id), created TEXT NOT NULL, updated TEXT NOT NULL) STRICT;
CREATE INDEX threads_by_asset ON threads(asset_id, status, created);
CREATE TABLE comments (id TEXT PRIMARY KEY, thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE, author_id TEXT NOT NULL REFERENCES principals(id), device_id TEXT REFERENCES devices(id), body TEXT NOT NULL, data TEXT CHECK (data IS NULL OR json_valid(data)), client_id TEXT UNIQUE, created TEXT NOT NULL, edited TEXT) STRICT;
CREATE INDEX comments_by_thread ON comments(thread_id, created);
CREATE TABLE comment_edits (comment_id TEXT NOT NULL REFERENCES comments(id) ON DELETE CASCADE, body TEXT NOT NULL, edited TEXT NOT NULL, editor_id TEXT) STRICT;
CREATE TABLE attachments (comment_id TEXT NOT NULL REFERENCES comments(id) ON DELETE CASCADE, blob_hash BLOB NOT NULL REFERENCES blobs(hash), role TEXT NOT NULL DEFAULT 'screenshot', meta TEXT NOT NULL DEFAULT '{}', PRIMARY KEY (comment_id, blob_hash)) STRICT, WITHOUT ROWID;
CREATE TABLE drafts (principal_id TEXT NOT NULL, key TEXT NOT NULL, device_id TEXT, asset_id TEXT, version_id TEXT, anchor TEXT, body TEXT NOT NULL, updated TEXT NOT NULL, PRIMARY KEY (principal_id, key)) STRICT, WITHOUT ROWID;

-- reviews are verdicts; picks are the owner's chosen file of a version.
CREATE TABLE reviews (id TEXT PRIMARY KEY, version_id TEXT NOT NULL REFERENCES versions(id), reviewer_id TEXT NOT NULL REFERENCES principals(id), verdict TEXT NOT NULL CHECK (verdict IN ('approved','changes_requested')), body TEXT NOT NULL DEFAULT '', created TEXT NOT NULL) STRICT;
CREATE INDEX reviews_by_version ON reviews(version_id, created DESC);
CREATE TABLE picks (id TEXT PRIMARY KEY, version_id TEXT NOT NULL REFERENCES versions(id), file_id INTEGER REFERENCES version_files(id), picker_id TEXT NOT NULL REFERENCES principals(id), body TEXT NOT NULL DEFAULT '', created TEXT NOT NULL) STRICT;

CREATE TABLE events (id INTEGER PRIMARY KEY AUTOINCREMENT, at TEXT NOT NULL, actor_id TEXT REFERENCES principals(id), type TEXT NOT NULL, asset_id TEXT, version_id TEXT, thread_id TEXT, comment_id TEXT, payload TEXT NOT NULL DEFAULT '{}') STRICT;
CREATE INDEX events_by_asset ON events(asset_id, id);
-- A cursor is per agent session: it only decides what that session counts as new.
CREATE TABLE cursors (principal_id TEXT NOT NULL, session TEXT NOT NULL, last_event_id INTEGER NOT NULL, updated TEXT NOT NULL, PRIMARY KEY (principal_id, session)) STRICT, WITHOUT ROWID;
-- The owner's feedback a session's cursor passed before the session saw it, which its next wait gives.
CREATE TABLE held (principal_id TEXT NOT NULL, session TEXT NOT NULL, event_id INTEGER NOT NULL REFERENCES events(id), PRIMARY KEY (principal_id, session, event_id)) STRICT, WITHOUT ROWID;
CREATE TABLE imports (source TEXT NOT NULL, key TEXT NOT NULL, target_id TEXT NOT NULL, created TEXT NOT NULL, PRIMARY KEY (source, key)) STRICT, WITHOUT ROWID;
CREATE VIRTUAL TABLE search USING fts5(doc_type UNINDEXED, doc_id UNINDEXED, asset_id UNINDEXED, title, body, tokenize = 'unicode61 remove_diacritics 2');
CREATE VIRTUAL TABLE search_names USING fts5(doc_id UNINDEXED, name, tokenize = 'trigram');

-- The search tables follow the rows they index, so every write keeps them
-- current: search_names holds each asset's slug and name (any part of them
-- matches), search the words of its name and description, its versions'
-- notes and its comments' bodies, each with its asset.
-- +goose StatementBegin
CREATE TRIGGER assets_searched AFTER INSERT ON assets BEGIN
  INSERT INTO search_names (doc_id, name) VALUES (new.id, new.slug || ' ' || new.name);
  INSERT INTO search (doc_type, doc_id, asset_id, title, body) VALUES ('asset', new.id, new.id, new.name, new.description);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER assets_researched AFTER UPDATE OF slug, name, description ON assets BEGIN
  UPDATE search_names SET name = new.slug || ' ' || new.name WHERE doc_id = new.id;
  UPDATE search SET title = new.name, body = new.description WHERE doc_type = 'asset' AND doc_id = new.id;
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER versions_searched AFTER INSERT ON versions BEGIN
  INSERT INTO search (doc_type, doc_id, asset_id, title, body) VALUES ('version', new.id, new.asset_id, '', new.note);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_searched AFTER INSERT ON comments BEGIN
  INSERT INTO search (doc_type, doc_id, asset_id, title, body)
    VALUES ('comment', new.id, (SELECT asset_id FROM threads WHERE id = new.thread_id), '', new.body);
END;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE TRIGGER comments_researched AFTER UPDATE OF body ON comments BEGIN
  UPDATE search SET body = new.body WHERE doc_type = 'comment' AND doc_id = new.id;
END;
-- +goose StatementEnd
-- A thread's delete removes its comments by ON DELETE CASCADE, which fires this too.
-- +goose StatementBegin
CREATE TRIGGER comments_unsearched AFTER DELETE ON comments BEGIN
  DELETE FROM search WHERE doc_type = 'comment' AND doc_id = old.id;
END;
-- +goose StatementEnd

INSERT INTO principals (id, kind, display_name, created) VALUES
  ('owner', 'owner', 'You', strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  ('claude-code', 'agent', 'Claude Code', strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
  ('codex', 'agent', 'Codex', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));
