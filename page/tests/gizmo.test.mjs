// Adjust's gizmo (ui-spec.md section 18, "Adjust"): a part's own axes, the handles drawn over a panel from
// its camera, and what a drag on them or a step does to the part's change:
//   node --test page/tests/gizmo.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { alongAxis, gizmoPaths, handleLength, partAxes, stretch, sweep, turnAbout, turnedAxes } from "../src/viewer/adjust/gizmo.js";

const closeTo = (actual, expected, eps = 1e-9) => {
  assert.equal(actual.length, expected.length, `${actual} is not ${expected}`);
  actual.forEach((v, i) => assert.ok(Math.abs(v - expected[i]) <= eps, `${actual} is not ${expected}`));
};
// a box's 24 corner points between min and max, as a glTF box mesh of 4 corners a face has them
const box = (min, max) =>
  Array.from({ length: 24 }, (_, i) => {
    const corner = i % 8;
    return [0, 1, 2].map((axis) => ((corner >> axis) & 1 ? max[axis] : min[axis]));
  });
// seen from +Z, 1000 px to a metre, the origin at (500, 500): what a panel's project() answers for a camera on the z
// axis looking down -Z (y up the screen)
const fromFront = (points) => points.map(([x, y]) => ({ x: 500 + 1000 * x, y: 500 - 1000 * y, visible: true }));

test("a shoe's axes: its length is its main axis, pointing from its pivot to its middle; then its side and forward axes", () => {
  // fixtures.mjs's shoe_L: 0.1 wide, 0.08 high, 0.26 long, its pivot at its ankle
  const axes = partAxes(box([0.05, 0, -0.08], [0.15, 0.08, 0.18]), [0.1, 0.08, 0], "pca");
  closeTo(axes.main, [0, 0, 1]);
  closeTo(axes.side, [1, 0, 0]);
  closeTo(axes.forward, [0, 1, 0]);
});

test("a hand hanging from its wrist: its main axis points down the hand, away from the pivot", () => {
  const axes = partAxes(box([0.21, 0.7, -0.02], [0.29, 0.88, 0.02]), [0.25, 0.88, 0], "pca");
  closeTo(axes.main, [0, -1, 0]);
  closeTo(axes.side, [1, 0, 0]);
  closeTo(axes.forward, [0, 0, 1]);
});

test("a part in the body's axes, or one too small for its own, turns about up, side to side and forward", () => {
  const body = { main: [0, 1, 0], side: [1, 0, 0], forward: [0, 0, 1] };
  assert.deepEqual(partAxes(box([-0.1, 1.45, -0.11], [0.1, 1.7, 0.11]), [0, 1.45, 0], "body"), body);
  assert.deepEqual(partAxes(box([0, 0, 0], [1, 1, 1]).slice(0, 19), [0, 0, 0], "pca"), body);
});

test("a turned part's axes turn with it", () => {
  const quarter = [0, Math.SQRT1_2, 0, Math.SQRT1_2];
  const axes = turnedAxes({ main: [0, 0, 1], side: [1, 0, 0], forward: [0, 1, 0] }, quarter);
  closeTo(axes.main, [1, 0, 0]);
  closeTo(axes.side, [0, 0, -1]);
  closeTo(axes.forward, [0, 1, 0]);
});

test("a turn about an axis goes after the turn the part has", () => {
  const twist = turnAbout([0, 0, 0, 1], [0, 0, 1], 15);
  closeTo(twist, [0, 0, Math.sin((7.5 * Math.PI) / 180), Math.cos((7.5 * Math.PI) / 180)]);
  // a quarter turn about up, then a quarter turn about x: z goes to x, then x stays
  const both = turnAbout(turnAbout([0, 0, 0, 1], [0, 1, 0], 90), [1, 0, 0], 90);
  const z = turnedAxes({ main: [0, 0, 1], side: [0, 1, 0], forward: [1, 0, 0] }, both);
  closeTo(z.main, [1, 0, 0]);
  closeTo(z.side, [0, 0, 1]);
});

test("the handles are as long on the screen wherever the part is: 80 px at the pivot's distance", () => {
  const camera = { position: [0, 0, 5], target: [0, 0, 0], fov: 28, projection: "perspective" };
  const length = handleLength(camera, [0, 0, 0], 600);
  assert.ok(Math.abs(length - (80 * 2 * 5 * Math.tan((14 * Math.PI) / 180)) / 600) < 1e-12);
  assert.ok(Math.abs(handleLength(camera, [0, 0, 2.5], 600) - length / 2) < 1e-12);
  // an orthographic view is as high at any distance
  const ortho = { ...camera, projection: "orthographic" };
  assert.equal(handleLength(ortho, [0, 0, 2.5], 600), length);
});

test("Move draws an arrow along each axis, Turn a ring about it, Size a line with a square at its end", () => {
  const axes = { main: [0, 1, 0], side: [1, 0, 0], forward: [0, 0, 1] };
  const move = gizmoPaths("move", { centre: [0, 0, 0], axes, length: 0.08 }, fromFront);
  assert.deepEqual(move.centre, { x: 500, y: 500 });
  assert.deepEqual(
    move.handles.map((h) => [h.axis, Math.round(h.tip.x), Math.round(h.tip.y)]),
    [
      ["side", 580, 500],
      ["main", 500, 420],
      ["forward", 500, 500],
    ],
  );
  assert.match(move.handles[0].d, /^M500,500L580,500M/);
  const turn = gizmoPaths("turn", { centre: [0, 0, 0], axes, length: 0.08 }, fromFront);
  // the ring about forward (z, toward the camera) is a circle round the pivot on the screen, its spots to a tenth of a
  // pixel
  const forward = turn.handles.find((h) => h.axis === "forward");
  const spots = [...forward.d.matchAll(/(-?[\d.]+),(-?[\d.]+)/g)].map(([, x, y]) => Math.hypot(x - 500, y - 500));
  assert.ok(spots.length >= 32 && spots.every((r) => Math.abs(r - 68) < 0.1), `ring radii ${spots}`);
  assert.match(forward.d, /Z$/);
  const size = gizmoPaths("size", { centre: [0, 0, 0], axes, length: 0.08 }, fromFront);
  assert.match(size.handles[0].d, /^M500,500L580,500M576,496h8v8h-8Z$/);
});

test("a drag along an arrow moves the part by the drag's share of the arrow along it, and none across it", () => {
  assert.equal(alongAxis({ x: 100, y: 100 }, { x: 180, y: 100 }, 0.1, [40, 0]), 0.05);
  assert.equal(alongAxis({ x: 100, y: 100 }, { x: 180, y: 100 }, 0.1, [0, 30]), 0);
  assert.equal(alongAxis({ x: 100, y: 100 }, { x: 140, y: 70 }, 0.1, [-40, 30]), -0.1);
  // an axis that points at the camera has no length on the screen to drag along
  assert.equal(alongAxis({ x: 100, y: 100 }, { x: 100.2, y: 100 }, 0.1, [40, 0]), 0);
});

test("a drag round a ring turns the part as far as it went round the pivot, the way it went as the camera sees it", () => {
  const centre = { x: 500, y: 500 };
  // from the pivot's right to above it, a quarter turn counter-clockwise as seen: +90° about an axis toward the camera
  // (x turns toward y), -90° about one away from it
  assert.ok(Math.abs(sweep(centre, { x: 550, y: 500 }, { x: 500, y: 450 }, true) - 90) < 1e-9);
  assert.ok(Math.abs(sweep(centre, { x: 550, y: 500 }, { x: 500, y: 450 }, false) + 90) < 1e-9);
  // from its right to below it, clockwise as seen: -90° about an axis toward the camera
  assert.ok(Math.abs(sweep(centre, { x: 550, y: 500 }, { x: 500, y: 550 }, true) + 90) < 1e-9);
  // a step up across the left of the pivot, clockwise as seen, is the short way round, not most of a turn back, so a
  // drag adds up its steps past 180°
  assert.ok(Math.abs(sweep(centre, { x: 450, y: 501 }, { x: 450, y: 499 }, true) + 2 * Math.atan(1 / 50) * (180 / Math.PI)) < 1e-9);
});

test("a drag on a size handle sizes the part by how much farther from the pivot it went", () => {
  const centre = { x: 500, y: 500 };
  assert.equal(stretch(centre, { x: 550, y: 500 }, { x: 600, y: 500 }), 2);
  assert.equal(stretch(centre, { x: 550, y: 500 }, { x: 500, y: 475 }), 0.5);
  assert.equal(stretch(centre, { x: 500, y: 500 }, { x: 600, y: 500 }), 1);
});
