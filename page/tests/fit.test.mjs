// fit.js: Size's display transform (ui-spec.md section 26) and where the 1.8 m figure stands
import assert from "node:assert/strict";
import test from "node:test";
import { figureAt, fitTransform } from "../src/viewer/fit.js";

const close = (actual, expected, what) => expected.forEach((v, i) => assert.ok(Math.abs(actual[i] - v) < 1e-9, `${what}: ${actual} against ${expected}`));

test("figure: a 2 m model is scaled to 1.668 m, centred on x and z, its lowest point at y 0", () => {
  const { scale, position } = fitTransform({ min: [-0.5, 0, -0.5], max: [0.5, 2, 0.5] }, "figure");
  assert.ok(Math.abs(scale - 0.834) < 1e-9, `scale ${scale}`);
  close(position, [0, 0, 0], "position");
});

test("unit: a 2 m model off the origin is scaled to 1 m and moved to stand on the origin", () => {
  const { scale, position } = fitTransform({ min: [1, 1, 1], max: [2, 3, 2] }, "unit");
  assert.equal(scale, 0.5);
  close(position, [-0.75, -0.5, -0.75], "position");
});

test("a model with no height, or no bounds, is not fitted", () => {
  assert.equal(fitTransform({ min: [0, 1, 0], max: [1, 1, 1] }, "unit"), null);
  assert.equal(fitTransform(null, "figure"), null);
});

test("the figure stands 0.4 m right of the bounds, on the ground", () => {
  assert.deepEqual(figureAt({ min: [-1, 0, -1], max: [2.5, 1, 1] }), [2.9, 0, 0]);
});
