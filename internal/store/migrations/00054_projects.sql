-- Projects: an asset's slug, an
-- alias and a code review's key are unique within its project, and so is
-- a profile's id; a project gets a handle for its addresses and the
-- settings the owner approved from its spiffa.json.
--
-- assets, asset_aliases, profiles, profile_builds and requests are rebuilt
-- as 00020 rebuilt version_files, since SQLite cannot change a table's
-- UNIQUE, PRIMARY KEY, FOREIGN KEY or CHECK: with the foreign keys off,
-- which only a connection outside a transaction can turn off, so this
-- migration runs without goose's. Each copy keeps every column and rowid,
-- and the indexes and triggers of each table are made again as the
-- migrations before made them.
--
-- An alias takes its asset's project, '' when its asset row is gone. A profile and its builds take the
-- project '', which no project is: the profiles registered before projects
-- had them, which a project's spiffa.json may claim. retired is when a
-- profile was retired, NULL while it is in use. A request's project is its
-- asset's, else the one an assets or adopt request names in its target;
-- NULL for a machine request. The kind settings asks the owner to allow a
-- project's changed spiffa.json, filed by the principal spiffa.
--
-- A project's handle is its short name in addresses (NULL until one is
-- given), name the name its spiffa.json gives, settings the approved
-- snapshot of its spiffa.json as JSON with its fingerprint, approved and
-- approved_by when and by whom, heads each repository top folder mapped to
-- the HEAD sha last read, and settings_error why the spiffa.json at HEAD
-- could not be read (NULL for none). project_handles are a project's old
-- handles, which still lead to it.

-- +goose NO TRANSACTION
-- +goose Up
PRAGMA foreign_keys = OFF;
BEGIN;
CREATE TABLE assets_new (id TEXT PRIMARY KEY, slug TEXT NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('code','text','image','model','scene','video','audio')), name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '', project TEXT NOT NULL DEFAULT '', meta TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)), code_key TEXT, created TEXT NOT NULL, active TEXT NOT NULL, created_by TEXT REFERENCES principals(id), archived TEXT, entry_id TEXT, category TEXT NOT NULL DEFAULT '', UNIQUE (project, slug), UNIQUE (project, code_key)) STRICT;
INSERT INTO assets_new (rowid, id, slug, kind, name, description, project, meta, code_key, created, active, created_by, archived, entry_id, category)
  SELECT rowid, id, slug, kind, name, description, project, meta, code_key, created, active, created_by, archived, entry_id, category FROM assets;
DROP TABLE assets;
ALTER TABLE assets_new RENAME TO assets;
CREATE INDEX assets_by_entry ON assets(project, entry_id);
CREATE INDEX assets_by_category ON assets(project, category);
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

CREATE TABLE asset_aliases_new (
  project TEXT NOT NULL,
  slug TEXT NOT NULL,
  asset_id TEXT NOT NULL REFERENCES assets(id),
  created TEXT NOT NULL,
  created_by TEXT REFERENCES principals(id),
  PRIMARY KEY (project, slug)
) STRICT;
INSERT INTO asset_aliases_new (rowid, project, slug, asset_id, created, created_by)
  SELECT l.rowid, coalesce(a.project, ''), l.slug, l.asset_id, l.created, l.created_by FROM asset_aliases l LEFT JOIN assets a ON a.id = l.asset_id;
DROP TABLE asset_aliases;
ALTER TABLE asset_aliases_new RENAME TO asset_aliases;

CREATE TABLE profiles_new (
  project TEXT NOT NULL DEFAULT '',
  id TEXT NOT NULL CHECK (id <> 'three' AND id GLOB '[a-z]*' AND id NOT GLOB '*[^a-z0-9-]*'),
  title TEXT NOT NULL,
  form TEXT NOT NULL CHECK (form IN ('file','folder')),
  path TEXT NOT NULL /*absolute: the file, or the folder*/,
  entry TEXT NOT NULL,
  out TEXT NOT NULL DEFAULT '',
  build_command TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(build_command)) /*argv as a JSON list; [] = prebuilt*/,
  arg_defaults TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(arg_defaults)),
  timeout_sec INTEGER NOT NULL DEFAULT 900 CHECK (timeout_sec BETWEEN 1 AND 1800),
  names TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(names)) /*the export map*/,
  ui TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(ui)) /*the presentation config*/,
  kinds TEXT NOT NULL DEFAULT '["model"]' CHECK (json_valid(kinds)),
  default_for TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(default_for)),
  created TEXT NOT NULL,
  updated TEXT NOT NULL,
  created_by TEXT REFERENCES principals(id),
  retired TEXT,
  PRIMARY KEY (project, id)
) STRICT;
INSERT INTO profiles_new (rowid, project, id, title, form, path, entry, out, build_command, arg_defaults, timeout_sec, names, ui, kinds,
    default_for, created, updated, created_by)
  SELECT rowid, '', id, title, form, path, entry, out, build_command, arg_defaults, timeout_sec, names, ui, kinds,
    default_for, created, updated, created_by FROM profiles;
DROP TABLE profiles;
ALTER TABLE profiles_new RENAME TO profiles;

CREATE TABLE profile_builds_new (
  id TEXT PRIMARY KEY /*a surrogate: a running build has no output yet*/,
  project TEXT NOT NULL DEFAULT '',
  profile_id TEXT NOT NULL,
  args TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(args)),
  output_hash TEXT UNIQUE /*SHA-256 of the profile, entry and files (profile.OutputHash); NULL until done*/,
  same_as TEXT REFERENCES profile_builds(id) /*a later build whose output equalled this one's*/,
  state TEXT NOT NULL CHECK (state IN ('queued','running','done','failed')),
  manifest_hash BLOB REFERENCES blobs(hash),
  log_hash BLOB REFERENCES blobs(hash),
  entry TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(source)) /*for people: the folder's commit, branch and dirty flag, the args, meta.source once reported*/,
  meta TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(meta)),
  recorded INTEGER NOT NULL DEFAULT 0,
  error TEXT,
  created TEXT NOT NULL,
  started TEXT,
  finished TEXT,
  last_used TEXT,
  attempts INTEGER NOT NULL DEFAULT 0,
  FOREIGN KEY (project, profile_id) REFERENCES profiles(project, id) ON UPDATE CASCADE
) STRICT;
INSERT INTO profile_builds_new (rowid, id, project, profile_id, args, output_hash, same_as, state, manifest_hash, log_hash, entry, source, meta,
    recorded, error, created, started, finished, last_used, attempts)
  SELECT rowid, id, '', profile_id, args, output_hash, same_as, state, manifest_hash, log_hash, entry, source, meta,
    recorded, error, created, started, finished, last_used, attempts FROM profile_builds;
DROP TABLE profile_builds;
ALTER TABLE profile_builds_new RENAME TO profile_builds;
CREATE INDEX profile_builds_by_state ON profile_builds(profile_id, state, finished);
CREATE INDEX profile_builds_by_args ON profile_builds(profile_id, args, state, finished);
CREATE INDEX profile_builds_manifest ON profile_builds(manifest_hash);
CREATE INDEX profile_builds_log ON profile_builds(log_hash);

CREATE TABLE requests_new (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL CHECK (kind IN ('look','archive','purge','import','assets','rename','adopt','settings')),
  target TEXT NOT NULL,
  project TEXT,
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
INSERT INTO requests_new (rowid, id, kind, target, project, asset_id, version_id, input, manifest_hash, reason, status, requested_by, session, created,
    decided_by, decided, replaces, changed, job)
  SELECT r.rowid, r.id, r.kind, r.target,
    coalesce((SELECT nullif(a.project, '') FROM assets a WHERE a.id = r.asset_id),
      CASE WHEN r.kind IN ('assets', 'adopt') THEN nullif(substr(r.target, instr(r.target, ':') + 1), '') END),
    r.asset_id, r.version_id, r.input, r.manifest_hash, r.reason, r.status, r.requested_by, r.session, r.created,
    r.decided_by, r.decided, r.replaces, r.changed, r.job FROM requests r;
DROP TABLE requests;
ALTER TABLE requests_new RENAME TO requests;
CREATE UNIQUE INDEX requests_one_pending ON requests(target) WHERE status = 'pending';
CREATE INDEX requests_by_status ON requests(status, created);
CREATE INDEX requests_manifest ON requests(manifest_hash);

ALTER TABLE projects ADD COLUMN handle TEXT;
ALTER TABLE projects ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN settings TEXT CHECK (settings IS NULL OR json_valid(settings));
ALTER TABLE projects ADD COLUMN fingerprint TEXT;
ALTER TABLE projects ADD COLUMN approved TEXT;
ALTER TABLE projects ADD COLUMN approved_by TEXT REFERENCES principals(id);
ALTER TABLE projects ADD COLUMN heads TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(heads));
ALTER TABLE projects ADD COLUMN settings_error TEXT;
CREATE UNIQUE INDEX projects_by_handle ON projects(handle) WHERE handle IS NOT NULL;
CREATE TABLE project_handles (
  handle TEXT PRIMARY KEY,
  project TEXT NOT NULL REFERENCES projects(id),
  created TEXT NOT NULL
) STRICT;

INSERT INTO principals (id, kind, display_name, created) VALUES ('spiffa', 'agent', 'Spiffa', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
  ON CONFLICT (id) DO NOTHING;
COMMIT;
PRAGMA foreign_keys = ON;
