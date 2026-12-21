// A model's LOD levels as a panel draws them (src/render/lod.js): the nodes hidden while a level is shown, by Go's
// lod.Hidden rule (internal/lod TestVisibleKeepsSharedNodes, the same values), and the level Auto draws by the levels'
// rules:
//   node --test page/tests/levels.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { autoLevel, hiddenPaths } from "../src/render/lod.js";

// a registered set: Model and Far of one file, both with the wheels
const CAR = [
  { key: "model", file: "model", paths: ["body", "wheel_a", "wheel_b"] },
  { key: "lod:far", file: "model", paths: ["body_far", "wheel_a", "wheel_b"], from: 14 },
];
const ALL = ["body", "body_far", "wheel_a", "wheel_b"];

test("shared nodes stay at every level", () => {
  assert.deepEqual(hiddenPaths(CAR, "model", "model", ALL), new Set(["body_far"]));
  assert.deepEqual(hiddenPaths(CAR, "lod:far", "model", ALL), new Set(["body"]));
  // levels that are whole files hide nothing, and a level drawing another file hides nothing of this one
  const files = [
    { key: "model", file: "model", paths: [] },
    { key: "lod:far", file: "lod:far", paths: [] },
  ];
  for (const shown of ["model", "lod:far"]) for (const file of ["model", "lod:far"]) assert.deepEqual(hiddenPaths(files, shown, file, ALL), new Set());
});

test("auto by from", () => {
  const levels = [{ key: "model" }, { key: "lod:far", from: 14 }];
  assert.equal(autoLevel(levels, { distance: 13.9, share: 0.5 }), "model");
  assert.equal(autoLevel(levels, { distance: 14, share: 0.5 }), "lod:far");
});

test("auto by size", () => {
  const levels = [{ key: "model" }, { key: "lod:2", size: 0.04 }];
  assert.equal(autoLevel(levels, { distance: 100, share: 0.05 }), "model");
  assert.equal(autoLevel(levels, { distance: 100, share: 0.03 }), "lod:2");
});

test("auto without rules is the first level", () => {
  assert.equal(autoLevel([{ key: "model" }, { key: "lod:far" }], { distance: 900, share: 0.001 }), "model");
  assert.equal(autoLevel([{ key: "model" }], { distance: 0, share: 1 }), "model");
});
