// The image content's notes (viewer/content/image.js; ui-spec.md section 29, Notes): a spot's words, a rectangle
// note's anchor, and where a note's pin shows among the panels.
import assert from "node:assert/strict";
import test from "node:test";
import { image } from "../src/viewer/content/image.js";

const BIG = [4096, 4096];
const at = (x, y) => [(x + 0.5) / BIG[0], (y + 0.5) / BIG[1]];

test("a spot in words: a point's pixel, a rectangle's corners, percent without the picture's size", () => {
  assert.equal(image.describe({ size: BIG, point: at(1000, 2000) }), "at 1000, 2000");
  // the far edge is the last pixel
  assert.equal(image.describe({ size: BIG, point: [1, 1] }), "at 4095, 4095");
  assert.equal(image.describe({ size: BIG, rect: [1100 / 4096, 800 / 4096, 200 / 4096, 160 / 4096] }), "on 1100, 800 – 1300, 960");
  assert.equal(image.describe({ point: [0.375, 0.42] }), "at 37.5 %, 42 %");
});

test("a rectangle note's anchor: cut to the picture, with the view inside it, the channel and the tiling", () => {
  const view = { file: { name: "big.png", role: "image" }, pixels: BIG, handle: { getView: () => [-0.5, 0.25, 2, 0.5] } };
  const anchor = image.rectAnchor([-0.25, 0.5, 0.5, 0.75], { view, page: null, state: { ch: "a", tile: "1", panels: 1 } });
  // the view names its file's role, which the thread goes on (send.js), so a composer restored after a reload has it
  assert.deepEqual(anchor, { kind: "image", name: "big.png", size: BIG, rect: [0, 0.5, 0.25, 0.5], view: { role: "image", rect: [0, 0.25, 1, 0.5], channel: "a", tile: true } });
  assert.equal(image.rectAnchor([1.2, 0, 0.3, 0.3], { view, page: null, state: {} }), null);
});

// a panel's host showing a picture of a version
const hostOf = (file, pixels = BIG) => ({ file, role: file.role, pixels, handle: { getView: () => [0.25, 0.25, 0.5, 0.5] } });

test("a Screenshot's anchor: the first panel's picture and view, each panel's file and its place in the Screenshot", () => {
  const a = hostOf({ name: "big.png", role: "image" });
  const b = hostOf({ name: "old.png", role: "image" }, [512, 512]);
  // side by side, as the Screenshot's capture placed them (capture's places)
  const panels = [
    { view: a, source: { asset: "sheet", version: 2, role: "image" }, label: "A · v2", place: [0, 0, 0.5, 1] },
    { view: b, source: { asset: "sheet", version: 1, role: "image" }, label: "B · v1", place: [0.5, 0, 0.5, 1] },
  ];
  const anchor = image.screenshotAnchor({ camera: undefined, view: a, state: { panels: 2, cmp: "off", ch: "r" }, image: [2800, 933], panels });
  assert.deepEqual(anchor, {
    kind: "image",
    name: "big.png",
    size: BIG,
    view: { role: "image", rect: [0.25, 0.25, 0.5, 0.5], channel: "r", tile: false },
    screenshot: {
      image: [2800, 933],
      panels: [
        { label: "A · v2", asset: "sheet", version: 2, role: "image", name: "big.png", rect: [0, 0, 0.5, 1] },
        { label: "B · v1", asset: "sheet", version: 1, role: "image", name: "old.png", rect: [0.5, 0, 0.5, 1] },
      ],
    },
  });
  // stacked in a wipe at 0.25: A's part is the left quarter of the picture, B's the rest
  const wiped = image.screenshotAnchor({
    view: a,
    state: { panels: 2, cmp: "wipe", wipe: "0.25" },
    image: [1400, 933],
    panels: [
      { ...panels[0], place: [0, 0, 0.25, 1] },
      { ...panels[1], place: [0.25, 0, 0.75, 1] },
    ],
  });
  assert.deepEqual(
    wiped.screenshot.panels.map((p) => p.rect),
    [
      [0, 0, 0.25, 1],
      [0.25, 0, 0.75, 1],
    ],
  );
  assert.deepEqual(wiped.view, { role: "image", rect: [0.25, 0.25, 0.5, 0.5], channel: "rgb", tile: false, cmp: "wipe", wipe: 0.25 });
});

test("a Screenshot's pins show on the panels of the picture each was made on", () => {
  const v1 = { asset: "sheet", version: 1, role: "image", name: "old.png" };
  const v2 = { asset: "sheet", version: 2, role: "image", name: "big.png" };
  const panels = [
    { label: "A · v2", ...v2, rect: [0, 0, 0.5, 1] },
    { label: "B · v1", ...v1, rect: [0.5, 0, 0.5, 1] },
  ];
  const anchor = { kind: "image", name: "big.png", view: { role: "image", rect: [0, 0, 1, 1], channel: "rgb", tile: false }, screenshot: { image: [2800, 933], panels } };
  const t = { asset: "sheet", version: 2, fileRole: "image", placement: "current", anchor };
  const onScreen = { asset: "sheet", version: 2 };
  const sources = [v2, v1];
  const onA = { n: 1, panel: 0, pin: { point: [0.1, 0.2] } };
  const onB = { n: 2, panel: 1, pin: { point: [0.7, 0.8] } };
  assert.deepEqual(image.pinPoint(t, v2, { sources, onScreen, mark: onA }), [0.1, 0.2]);
  assert.equal(image.pinPoint(t, v1, { sources, onScreen, mark: onA }), null);
  assert.deepEqual(image.pinPoint(t, v1, { sources, onScreen, mark: onB }), [0.7, 0.8]);
  assert.equal(image.pinPoint(t, v2, { sources, onScreen, mark: onB }), null);
  // a pin with no hit, and the Screenshot's own (no mark), show nowhere
  assert.equal(image.pinPoint(t, v2, { sources, onScreen, mark: { n: 3, panel: 0 } }), null);
  assert.equal(image.pinPoint(t, v2, { sources, onScreen }), null);
});

test("a note's pin shows on the panels of its picture, else carried onto the version on screen's of its role", () => {
  const t = { asset: "pair", version: 1, fileRole: "image", placement: "current", anchor: { kind: "image", name: "v1.png", point: [0.3, 0.3] } };
  const v1 = { asset: "pair", version: 1, role: "image", name: "v1.png" };
  const v2 = { asset: "pair", version: 2, role: "image", name: "v2.png" };
  const onScreen = { asset: "pair", version: 2 };
  assert.deepEqual(image.pinPoint(t, v1, { sources: [v2, v1], onScreen }), [0.3, 0.3]);
  // v1 shows beside v2: the note is there alone
  assert.equal(image.pinPoint(t, v2, { sources: [v2, v1], onScreen }), null);
  // v2 alone: carried while its placement carries it, at its placed anchor when it has one
  assert.deepEqual(image.pinPoint({ ...t, placedAnchor: { ...t.anchor, point: [0.4, 0.4] } }, v2, { sources: [v2], onScreen }), [0.4, 0.4]);
  assert.equal(image.pinPoint({ ...t, placement: "unknown" }, v2, { sources: [v2], onScreen }), null);
  assert.equal(image.pinPoint(t, { ...v2, role: "reference" }, { sources: [{ ...v2, role: "reference" }], onScreen }), null);
  // a rectangle note's pin is at its middle; the note being written is on its own panel
  assert.deepEqual(image.pinPoint({ ...t, anchor: { ...t.anchor, point: undefined, rect: [0.25, 0.375, 0.25, 0.25] } }, v1, { sources: [v1], onScreen }), [0.375, 0.5]);
  assert.deepEqual(image.pinPoint({ anchor: { point: [0.1, 0.2] } }, v2, { draft: true }), [0.1, 0.2]);
});
