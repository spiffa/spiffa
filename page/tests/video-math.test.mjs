// The video viewer's compare and guide arithmetic (ui-spec.md section 33, Compare and Guides): the paused Difference's
// grey picture (video/difference.js), the title-safe, action-safe and 9:16 crop boxes and a file's UI zones
// (video/guides.js), and the video's compare modes (viewer/compare.js):
//   node --test page/tests/video-math.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { differenceImage } from "../src/video/difference.js";
import { guideBoxes, zoneBoxes } from "../src/video/guides.js";
import { modeIdsOf } from "../src/viewer/compare.js";

// an RGBA picture w × h of one colour, as ImageData holds it
function picture(w, h, [r, g, b]) {
  const data = new Uint8ClampedArray(w * h * 4);
  for (let i = 0; i < data.length; i += 4) data.set([r, g, b, 255], i);
  return { width: w, height: h, data };
}

// every pixel's grey, and whether each is opaque
function greys(image) {
  const out = new Set();
  for (let i = 0; i < image.data.length; i += 4) {
    const [r, g, b, a] = image.data.subarray(i, i + 4);
    assert.ok(r === g && g === b, `pixel ${i / 4} is not grey: ${r}, ${g}, ${b}`);
    assert.equal(a, 255, `pixel ${i / 4} is not opaque`);
    out.add(r);
  }
  return [...out];
}

// a box whose sides are each within a millionth of `want`'s
function assertBox(box, want, what) {
  assert.ok(box, `${what} is null`);
  for (const k of ["x", "y", "w", "h"]) assert.ok(Math.abs(box[k] - want[k]) < 1e-6, `${what}.${k} is ${box[k]}, want ${want[k]}`);
}

test("the difference of two equal pictures is black, at A's size", () => {
  const a = picture(8, 6, [120, 60, 200]);
  const d = differenceImage(a, picture(8, 6, [120, 60, 200]));
  assert.deepEqual([d.width, d.height], [8, 6]);
  assert.deepEqual(greys(d), [0]);
});

test("a 10-level offset in every channel reads 40 grey at the default gain of 4", () => {
  assert.deepEqual(greys(differenceImage(picture(8, 6, [100, 100, 100]), picture(8, 6, [110, 90, 110]))), [40]);
  assert.deepEqual(greys(differenceImage(picture(8, 6, [100, 100, 100]), picture(8, 6, [110, 110, 110]), 1)), [10]);
});

test("the grey is clamped at white", () => {
  assert.deepEqual(greys(differenceImage(picture(4, 4, [0, 0, 0]), picture(4, 4, [255, 255, 255]))), [255]);
});

test("B is scaled to A's size first", () => {
  // B twice as large: its left half 10 levels up, its right half equal to A
  const b = picture(16, 12, [100, 100, 100]);
  for (let y = 0; y < 12; y++) for (let x = 0; x < 8; x++) b.data.set([110, 110, 110], (y * 16 + x) * 4);
  const d = differenceImage(picture(8, 6, [100, 100, 100]), b);
  assert.deepEqual([d.width, d.height], [8, 6]);
  for (let y = 0; y < 6; y++) {
    const row = Array.from({ length: 8 }, (_, x) => d.data[(y * 8 + x) * 4]);
    assert.deepEqual(row, [40, 40, 40, 40, 0, 0, 0, 0], `row ${y}`);
  }
});

test("a 1920 × 1080 frame's title safe, action safe and centred 9:16 crop", () => {
  const { title, action, crop916 } = guideBoxes(1920, 1080);
  assertBox(title, { x: 0.1, y: 0.1, w: 0.8, h: 0.8 }, "title");
  assertBox(action, { x: 0.05, y: 0.05, w: 0.9, h: 0.9 }, "action");
  const w = (1080 * 9) / 16 / 1920;
  assertBox(crop916, { x: (1 - w) / 2, y: 0, w, h: 1 }, "crop916");
});

test("a frame of 9:16 or narrower has no crop", () => {
  assert.equal(guideBoxes(1080, 1920).crop916, null);
  assert.equal(guideBoxes(900, 1920).crop916, null);
  assertBox(guideBoxes(1080, 1920).title, { x: 0.1, y: 0.1, w: 0.8, h: 0.8 }, "title");
});

const ZONE = { name: "captions", top: 0.1, bottom: 0.8, left: 0.05, right: 0.9 };

test("a UI zone's clear box on a 9:16 frame is its own numbers", () => {
  const zones = zoneBoxes([ZONE], 1080, 1920);
  assert.equal(zones.length, 1);
  assert.equal(zones[0].name, "captions");
  assertBox(zones[0].box, { x: 0.05, y: 0.1, w: 0.85, h: 0.7 }, "the zone");
});

test("on a wider frame a UI zone sits inside the 9:16 crop", () => {
  const crop = guideBoxes(1920, 1080).crop916;
  const [zone] = zoneBoxes([ZONE], 1920, 1080);
  assertBox(zone.box, { x: crop.x + 0.05 * crop.w, y: 0.1, w: 0.85 * crop.w, h: 0.7 }, "the zone");
});

test("no zones, no boxes", () => {
  assert.deepEqual(zoneBoxes([], 1920, 1080), []);
  assert.deepEqual(zoneBoxes(undefined, 1920, 1080), []);
});

test("a video compares Side by side, Wipe, A/B flip and Difference", () => {
  assert.deepEqual(modeIdsOf("video"), ["off", "wipe", "flip", "diff"]);
});
