-- A version's note may be added after the version is recorded: an agent's
-- note on a code review's newest version, which git recorded without one
-- (store.NoteVersion). The search follows it, as it follows comment edits.

-- +goose Up
-- +goose StatementBegin
CREATE TRIGGER versions_researched AFTER UPDATE OF note ON versions BEGIN
  UPDATE search SET body = new.note WHERE doc_type = 'version' AND doc_id = new.id;
END;
-- +goose StatementEnd
