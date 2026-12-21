// A Screenshot's picture size, the panel under a point of it and the words its Send says
// (src/notes/compose.js; ui-spec.md section 18, "Screenshot"):
//   node --test page/tests/compose.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { shotBody, shotPanelAt, shotSize } from "../src/notes/compose.js";

test("each panel is at least 700 px wide and the picture at least 1400 px wide, each with its panel's shape", () => {
  assert.deepEqual(shotSize([697, 700], 1), { width: 1400, height: 1406 });
  assert.deepEqual(shotSize([1000, 500], 1), { width: 1400, height: 700 });
  assert.deepEqual(shotSize([345, 700], 2), { width: 700, height: 1420 });
  assert.deepEqual(shotSize([400, 300], 4), { width: 700, height: 525 });
  // a tall phone panel: its long side is past 1400 too
  assert.deepEqual(shotSize([358, 528], 1), { width: 1400, height: 2065 });
});

test("a point of the picture is on the panel it falls in, in that panel's CSS pixels", () => {
  const anchor = { view: { size: [345, 700] }, screenshot: { image: [1400, 1420], panels: [{}, {}] } };
  assert.deepEqual(shotPanelAt(anchor, [350, 710]), { panel: 0, x: 172.5, y: 350 });
  assert.deepEqual(shotPanelAt(anchor, [1050, 0]), { panel: 1, x: 172.5, y: 0 });
  // the picture's right edge is the last panel's
  assert.equal(shotPanelAt(anchor, [1400, 1420]).panel, 1);
});

test("Send says the note, else the pins' texts a line each, else how many pins, else that there are marks", () => {
  const pins = [
    { n: 1, text: "the lid" },
    { n: 2, text: " " },
    { n: 3, text: "the corner " },
  ];
  assert.equal(shotBody("Too dark", pins, []), "Too dark");
  assert.equal(shotBody(" ", pins, []), "1. the lid\n3. the corner");
  assert.equal(shotBody("", [{ n: 1, text: "" }], []), "Screenshot with 1 pin");
  assert.equal(shotBody("", [{ n: 1 }, { n: 2, text: "" }], [{ type: "arrow" }]), "Screenshot with 2 pins");
  assert.equal(shotBody("", [], [{ type: "freehand" }]), "Screenshot with marks");
});
