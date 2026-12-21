-- A draft's key names its asset by its project (ui-spec.md section 12), so
-- two projects' assets of the same slug never share a draft:
-- general:<slug>/<n> and new:<slug>/<n>… (a note's, a line's) become
-- general:<handle>:<slug>/<n> and new:<handle>:<slug>/<n>…, with '-' for an
-- asset in no project (and, as api.AssetURL, for a project with no handle).
--
-- Each draft goes to the asset its last save named (asset_id): before this,
-- a save on another project's asset of the same slug took the key over, so
-- that asset is the one the draft's text was typed on. A draft with no
-- asset_id, or one whose asset is gone, goes to the asset of its key's slug
-- that is not archived, else any, the one active last first, as the one the
-- owner worked on last; one whose slug no asset has stays as it is, as do a
-- key named with its project already (a compare panel's note) and the keys
-- that name no asset (reply:, edit:, decide:). A draft's pictures go with
-- it; the foreign keys are checked at the commit, once both tables moved.

-- +goose Up
PRAGMA defer_foreign_keys = ON;
CREATE TEMP TABLE draft_moves (principal_id TEXT NOT NULL, key TEXT NOT NULL, new_key TEXT NOT NULL, asset_id TEXT NOT NULL, PRIMARY KEY (principal_id, key));
INSERT INTO draft_moves (principal_id, key, new_key, asset_id)
WITH parts AS (
  SELECT principal_id, key, asset_id, substr(key, 1, instr(key, ':')) AS prefix, substr(key, instr(key, ':') + 1) AS rest
  FROM drafts WHERE key GLOB 'general:*' OR key GLOB 'new:*'
), segs AS (
  -- seg is <slug>/<n>, up to the first ':' (a slug has none); a handle has no '/'
  SELECT *, CASE WHEN instr(rest, ':') > 0 THEN substr(rest, 1, instr(rest, ':') - 1) ELSE rest END AS seg FROM parts
), named AS (
  SELECT *, rtrim(seg, '0123456789') AS head FROM segs WHERE instr(seg, '/') > 0
), slugged AS (
  SELECT *, substr(head, 1, length(head) - 1) AS slug FROM named WHERE head GLOB '*/' AND length(head) < length(seg)
), placed AS (
  SELECT principal_id, key, prefix, rest,
    coalesce((SELECT a.id FROM assets a WHERE a.id = slugged.asset_id),
      (SELECT a.id FROM assets a WHERE a.slug = slugged.slug ORDER BY a.archived IS NOT NULL, a.active DESC, a.id LIMIT 1)) AS target
  FROM slugged
)
SELECT principal_id, key, prefix || coalesce((SELECT p.handle FROM assets a JOIN projects p ON p.id = a.project WHERE a.id = target), '-') || ':' || rest, target
FROM placed WHERE target IS NOT NULL;
UPDATE drafts SET key = m.new_key, asset_id = m.asset_id FROM draft_moves m WHERE drafts.principal_id = m.principal_id AND drafts.key = m.key;
UPDATE draft_attachments SET key = m.new_key FROM draft_moves m WHERE draft_attachments.principal_id = m.principal_id AND draft_attachments.key = m.key;
DROP TABLE draft_moves;
