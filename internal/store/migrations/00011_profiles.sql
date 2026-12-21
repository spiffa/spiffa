-- Render profiles the owner registers, and the builds Spiffa keeps of them.
-- A profile is a prebuilt module (form 'file': path is the .js file; or a
-- folder with no build command) or a folder Spiffa builds with its own
-- command: build_command is the argument list as JSON, [] for none, whose
-- {name} placeholders take arg_defaults unless a build asks for other
-- values. names is the owner's export map, ui the presentation config.
--
-- A build is identified by its output: output_hash is the SHA-256 of its
-- profile, entry and files as canonical JSON (profile.OutputHash), which
-- is its manifest, the blob manifest_hash, without the gzip twins and the
-- format; NULL until it is done. id is a surrogate, as a running build has
-- no output yet. A build that finishes with an output a done row has
-- already is the same as that row (same_as), which every reader follows.
-- source is a note for people: the folder's commit, branch and dirty flag,
-- the arguments, and the module's meta.source once the page reports it.
-- recorded is 1 for a build Spiffa stored as it was given rather than built.

-- +goose Up
CREATE TABLE profiles (
  id TEXT PRIMARY KEY CHECK (id <> 'three' AND id GLOB '[a-z]*' AND id NOT GLOB '*[^a-z0-9-]*'),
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
  created_by TEXT REFERENCES principals(id)
) STRICT;
CREATE TABLE profile_builds (
  id TEXT PRIMARY KEY /*a surrogate: a running build has no output yet*/,
  profile_id TEXT NOT NULL REFERENCES profiles(id),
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
  last_used TEXT
) STRICT;
CREATE INDEX profile_builds_by_state ON profile_builds(profile_id, state, finished);
CREATE INDEX profile_builds_by_args ON profile_builds(profile_id, args, state, finished);
