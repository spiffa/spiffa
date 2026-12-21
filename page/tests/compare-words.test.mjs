// The comparison Alert's words (Compare.jsx VsAlert, viewer/compare.js compareWords) name the compare mode on screen,
// by the name the viewer's Compare control gives it, for each viewer's kind:
//   node --test page/tests/compare-words.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { compareWords, MODES_OF } from "../src/viewer/compare.js";

const words = (how) => `Review shows the two ${how}; comments stay on the version on screen.`;

test("a video names each of its modes, side by side without one", () => {
  assert.equal(compareWords("video", "wipe"), words("in Wipe mode"));
  assert.equal(compareWords("video", "flip"), words("in A/B flip mode"));
  assert.equal(compareWords("video", "diff"), words("in Difference mode"));
  assert.equal(compareWords("video", "off"), words("side by side"));
  assert.equal(compareWords("video", null), words("side by side"));
});

test("a picture and a model, a scene too, name their own modes", () => {
  assert.equal(compareWords("image", "wipe"), words("in Wipe mode"));
  assert.equal(compareWords("image", "onion"), words("in Onion skin mode"));
  assert.equal(compareWords("model", "ghost"), words("in Ghost mode"));
  assert.equal(compareWords("scene", "flip"), words("in A/B flip mode"));
  assert.equal(compareWords("model", "off"), words("side by side"));
});

test("a mode of another viewer, or a kind without modes, is side by side", () => {
  assert.equal(compareWords("video", "ghost"), words("side by side"));
  assert.equal(compareWords("model", "onion"), words("side by side"));
  assert.equal(compareWords("text", "wipe"), words("side by side"));
  assert.equal(compareWords("audio", "flip"), words("side by side"));
});

test("every mode a viewer offers but off has words of its own", () => {
  for (const kind of ["model", "image", "video"]) {
    for (const [id, name] of MODES_OF[kind]) if (id !== "off") assert.equal(compareWords(kind, id), words(`in ${name} mode`));
  }
});
