-- The import of the old review pages.
--
-- import_unread marks an imported thread the agents have not read yet (a
-- note past the old pages' read position): it awaits an agent as a new
-- note of the owner's does. comments.imported marks a comment that came
-- with the import, so an imported thread awaits an agent once someone
-- writes in it after the import, and not before. imports.hash is the hash
-- of the record a row was imported from, so a later import tells a record
-- that changed from one it has.

-- +goose Up
ALTER TABLE threads ADD COLUMN import_unread INTEGER NOT NULL DEFAULT 0 CHECK (import_unread IN (0,1));
ALTER TABLE comments ADD COLUMN imported INTEGER NOT NULL DEFAULT 0 CHECK (imported IN (0,1));
ALTER TABLE imports ADD COLUMN hash TEXT NOT NULL DEFAULT '';
