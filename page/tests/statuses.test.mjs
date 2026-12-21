// How the asset list filters its rows by status (src/statuses.js, ui-spec.md section 38):
//   node --test page/tests/statuses.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { ARCHIVED, hasStatus, STATUS, STATUS_OPTIONS, statusLabel, statusParam } from "../src/statuses.js";

test("a chosen status keeps the rows whose chip says it, and a row without a version only under All statuses", () => {
  for (const s of ["in_review", "approved", "changes_requested", "declined"]) {
    assert.equal(hasStatus({ status: s }, s), true);
    assert.equal(hasStatus({ status: s }, ""), true);
  }
  assert.equal(hasStatus({ status: "approved" }, "in_review"), false);
  assert.equal(hasStatus({ status: "in_review" }, "declined"), false);
  assert.equal(hasStatus({ status: "" }, "in_review"), false);
  assert.equal(hasStatus({ status: "" }, ""), true);
  assert.equal(hasStatus({ status: "approved" }, ARCHIVED), true);
});

test("the address's status is one of the options, else all", () => {
  assert.equal(statusParam("declined"), "declined");
  assert.equal(statusParam(ARCHIVED), ARCHIVED);
  assert.equal(statusParam("superseded"), "");
  assert.equal(statusParam("draft"), "");
  assert.equal(statusParam(null), "");
});

test("each verdict option reads as the row's chip does", () => {
  assert.deepEqual(
    STATUS_OPTIONS.map((o) => o.id),
    ["in_review", "approved", "changes_requested", "declined", ARCHIVED],
  );
  for (const o of STATUS_OPTIONS.filter((o) => o.id !== ARCHIVED)) assert.equal(o.label, STATUS[o.id][0]);
  assert.equal(statusLabel("changes_requested"), "Changes requested");
  assert.equal(statusLabel(""), "");
});
