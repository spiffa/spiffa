// A note's draft key (src/notes/keys.js; ui-spec.md section 12): a pin's, a span's, an area's, a rectangle's, a
// Screenshot's, an Adjust's or a passage's, of a model, a scene, a picture, a video, a sound or a text, the key Go's
// noteDraftKey makes too, by which the server removes a sent note's draft in the write that makes its thread (a case
// with an anchor, a video's or a sound's note, is the kind Go's noteKind reads from it):
//   node --test page/tests/keys.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { draftKeyAt, noteDraftKey, noteDraftOf, storedDraftKey } from "../src/notes/keys.js";

test("a note's draft key is the server's and reads back: every case of testdata/drafts/note-keys.json", () => {
  const { cases } = JSON.parse(readFileSync(new URL("../../testdata/drafts/note-keys.json", import.meta.url)));
  assert.deepEqual(new Set(cases.map((c) => c.kind)), new Set(["pin", "span", "area", "rectangle", "screenshot", "adjust", "text"]));
  // a video's notes and a sound's, each kind its content writes (content/video.js and audio.js noteKinds) and a Screenshot
  const of = (medium) => new Set(cases.filter((c) => c.anchor?.kind === medium).map((c) => c.kind));
  assert.deepEqual(of("video"), new Set(["pin", "rectangle", "screenshot"]));
  assert.deepEqual(of("audio"), new Set(["pin", "span", "area", "screenshot"]));
  for (const { key, anchor, ...note } of cases) {
    assert.equal(noteDraftKey(note.asset, note.version, note.kind, note.clientId), key);
    assert.deepEqual(noteDraftOf(key), note);
    assert.deepEqual(noteDraftOf(key, note.kind), note);
  }
});

test("a note's key of another kind, or a key that is no note's (the fixture's others, as Go's noteClientID), reads back as none", () => {
  const { others } = JSON.parse(readFileSync(new URL("../../testdata/drafts/note-keys.json", import.meta.url)));
  assert.equal(noteDraftOf(noteDraftKey("char-06", 12, "pin", "5f0c1d2e-0000-4000-8000-000000000001"), "screenshot"), null);
  assert.ok(others.length);
  for (const key of others) assert.equal(noteDraftOf(key), null, key);
});

test("a key on an asset's version names the asset by its project on the server, and by its slug alone on that project's pages", () => {
  // the page's keys, as a project's page makes them, and as the server keeps them (ui-spec.md section 12)
  const pairs = [
    ["general:lamp/1", "general:garden:lamp/1"],
    ["general:char-06/head/12", "general:garden:char-06/head/12"],
    ["new:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10", "new:garden:lamp/2:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"],
    ["new:lamp2/1:0:new:4:src/a.js", "new:garden:lamp2/1:0:new:4:src/a.js"],
  ];
  for (const [page, stored] of pairs) {
    assert.equal(storedDraftKey(page, "garden"), stored);
    assert.equal(draftKeyAt(stored, "garden"), page);
    // another project's page names it with its project, and the server's key is the same whatever page made it
    assert.equal(draftKeyAt(stored, "harbor"), stored);
    assert.equal(storedDraftKey(stored, "harbor"), stored);
  }
  // the same slug in another project, and in no project, is another key
  assert.equal(storedDraftKey("general:lamp/1", "harbor"), "general:harbor:lamp/1");
  assert.equal(storedDraftKey("general:lamp/1", "-"), "general:-:lamp/1");
  // a key on no asset's version stays as it is
  for (const key of ["reply:abc", "edit:abc", "decide:abc", "new:x"]) {
    assert.equal(storedDraftKey(key, "garden"), key);
    assert.equal(draftKeyAt(key, "garden"), key);
  }
});
