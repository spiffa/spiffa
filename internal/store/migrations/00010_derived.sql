-- The queue of derived files lives in derivatives, so a queued job survives
-- a restart: params is the canonical JSON its params_hash is made from,
-- lane the worker that runs it, attempts how often it was claimed (a
-- transient failure is tried once more after not_before), and asset_id and
-- version_id the first requester, whom its event names.
--
-- blobs.touched is when a blob was last stored or stored again, so a sweep
-- of unused blobs leaves one that is about to be used; corrupt is when a
-- scrub found its bytes no longer match its hash. pending_uploads was
-- never used: touched protects uploads.

-- +goose Up
ALTER TABLE derivatives ADD COLUMN params TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(params));
ALTER TABLE derivatives ADD COLUMN lane TEXT NOT NULL DEFAULT '';
ALTER TABLE derivatives ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE derivatives ADD COLUMN priority INTEGER NOT NULL DEFAULT 0;
ALTER TABLE derivatives ADD COLUMN not_before TEXT;
ALTER TABLE derivatives ADD COLUMN started TEXT;
ALTER TABLE derivatives ADD COLUMN finished TEXT;
ALTER TABLE derivatives ADD COLUMN asset_id TEXT;
ALTER TABLE derivatives ADD COLUMN version_id TEXT;
CREATE INDEX derivatives_queue ON derivatives(lane, state, priority DESC, created);
CREATE INDEX derivatives_output ON derivatives(output_hash);
ALTER TABLE blobs ADD COLUMN touched TEXT;
ALTER TABLE blobs ADD COLUMN corrupt TEXT;
DROP TABLE pending_uploads;
