// What the asset page shows of an asset's assets.json entry (src/entry.js, ui-spec.md section 24): its lines, what
// other checkouts hold of it, and a version's chip:
//   node --test page/tests/entry.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { approveNote, elsewhereWords, entryLines, entryVersionChip, keepsDecisions, pendingNote, writtenElsewhere } from "../src/entry.js";

test("elsewhere is worded as on the server", () => {
  assert.equal(elsewhereWords({ branch: "feat/x", status: "accepted", version: 8, uncommitted: true }), "on feat/x: accepted v8, not merged, not committed yet");
  assert.equal(elsewhereWords({ branch: "feat/x", status: "wip", version: 0, uncommitted: false }), "on feat/x: wip v0, not merged");
  // a detached checkout is named by its folder
  assert.equal(elsewhereWords({ folder: "/w/game-2", branch: "", status: "accepted", version: 2 }), "on /w/game-2: accepted v2, not merged");
  // a file that cannot be read says why
  assert.equal(elsewhereWords({ branch: "feat/x", error: "assets.json cannot be read: line 1: x" }), "on feat/x: assets.json cannot be read: line 1: x");
});

test("an approve's write is a toast when it failed or went elsewhere", () => {
  // written where it was meant to go, nothing to write, or no file anywhere: no toast
  assert.equal(approveNote(undefined), null);
  assert.equal(approveNote({ folder: "/w/game", message: "assets.json updated in /w/game: commit it with your work" }), null);
  assert.equal(approveNote({ folder: "/w/game", message: "no checkout of the project has assets.json: nothing written" }), null);
  assert.deepEqual(approveNote({ folder: "/w/game", message: "assets.json not updated: why", error: "assets.json not updated: why" }), {
    danger: true,
    title: "Approved, but assets.json was not updated",
    description: "assets.json not updated: why",
  });
  const moved = "assets.json updated in /w/game, since /w/game-x has none: commit it with your work";
  assert.deepEqual(approveNote({ folder: "/w/game", target: "/w/game-x", message: moved }), {
    danger: false,
    title: "Approved; assets.json updated in another checkout",
    description: moved,
  });
});

test("version chip only for mapped versions", () => {
  assert.equal(entryVersionChip({ number: 3, entryVersion: 8 }), "v8 in assets.json");
  assert.equal(entryVersionChip({ number: 3 }), null);
  assert.equal(entryVersionChip({ number: 3, entryVersion: 0 }), null);
});

test("entry lines", () => {
  const entry = { use: "game", status: "accepted", version: 8 };
  assert.deepEqual(entryLines({ entry }), [
    { label: "Use", value: "game" },
    { label: "Status", value: "accepted" },
    { label: "Version", value: "v8" },
  ]);
  // an entry with no version yet
  assert.equal(entryLines({ entry: { ...entry, status: "wip", version: 0 } })[2].value, "none");
  assert.deepEqual(entryLines({}), []);
});

test("a use written to another checkout says where it went", () => {
  const asset = { entry: { use: "game", folder: "/w/game" }, elsewhere: [{ folder: "/w/game-x", branch: "feat/x" }] };
  // written to the main folder's file, which the panel shows: nothing to say
  assert.equal(writtenElsewhere(asset, "store", { folder: "/w/game" }), null);
  assert.deepEqual(writtenElsewhere(asset, "store", { folder: "/w/game-x" }), {
    title: "Use set to store on feat/x",
    description: "This panel shows the main folder's assets.json, which keeps game until feat/x is merged.",
  });
  // a checkout with no copy yet, named by its folder
  assert.equal(writtenElsewhere(asset, "store", { folder: "/w/game-y" }).title, "Use set to store on /w/game-y");
});

test("a whole asset of a project keeps decisions; a code review, a part, a text in git or one in no project does not", () => {
  const asset = { kind: "text", slug: "plan", project: "/w/game", meta: {} };
  assert.equal(keepsDecisions(asset), true);
  assert.equal(keepsDecisions({ ...asset, kind: "code" }), false);
  assert.equal(keepsDecisions({ ...asset, slug: "plan/part" }), false);
  assert.equal(keepsDecisions({ ...asset, project: "" }), false);
  assert.equal(keepsDecisions({ ...asset, meta: { git: { repo: "/w/game/.git", branch: "main", path: "docs/plan.md" } } }), false);
});

test("a change held for a branch is one muted note, and an approve's held write no toast", () => {
  assert.equal(pendingNote({ slug: "char-06" }), null);
  const pending = { changes: "status accepted, version 5", why: "approval", held: "2026-12-13T10:00:00.000Z", updated: "2026-12-13T11:00:00.000Z" };
  assert.deepEqual(pendingNote({ pending }), {
    text: "assets.json: 1 change waiting for a branch",
    changes: "status accepted, version 5",
    why: "approval",
    at: "2026-12-13T11:00:00.000Z",
  });
  // picked: named by the branch of its checkout, else by its folder
  const picked = { ...pending, picked: "2026-12-13T12:00:00.000Z", pickedFolder: "/w/game-x" };
  assert.equal(pendingNote({ pending: { ...picked, pickedBranch: "feat/x" } }).text, "assets.json: 1 change picked into feat/x, waiting for its merge");
  assert.equal(pendingNote({ pending: picked }).text, "assets.json: 1 change picked into /w/game-x, waiting for its merge");
  assert.equal(approveNote({ folder: "/w/game", target: "/w/game-x", held: true, message: "assets.json change held for a branch" }), null);
});
