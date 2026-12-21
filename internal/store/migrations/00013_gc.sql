-- A garbage collection looks blobs up by every reference to them: whether
-- an attachment, a draft's attachment or a build (its manifest or its log)
-- holds one, and, as a blob's row is deleted, the foreign keys look up the
-- same. version_files and derivatives have these indexes since 00001 and
-- 00010.

-- +goose Up
CREATE INDEX attachments_blob ON attachments(blob_hash);
CREATE INDEX draft_attachments_blob ON draft_attachments(blob_hash);
CREATE INDEX profile_builds_manifest ON profile_builds(manifest_hash);
CREATE INDEX profile_builds_log ON profile_builds(log_hash);
