// A scene note's anchor (src/viewer/scene/anchors.js; ui-spec.md section 20): the camera, view and page a note keeps,
// an Adjust's change in the path's frame at its prop and back in the scene's axes (or in those axes on a scene without
// a path), where each shape's pin shows, and a
// note's spot in words. The anchors are internal/scene's, which the server checks (scene-notes.smoke.mjs sends them).
//   node --test page/tests/scene-notes.test.mjs        (in the checkout; make check runs it)
import assert from "node:assert/strict";
import { test } from "node:test";
import * as THREE from "three/webgpu";
import {
  adjustAnchor,
  adjustOf,
  areaAnchor,
  hidesNote,
  moveChange,
  noteContext,
  noteMode,
  pointAnchor,
  scenePinPoint,
  spanAnchor,
  spotOf,
  spotWords,
  withAdjust,
  worldMove,
} from "../src/viewer/scene/anchors.js";
import { parseDrawList, pathPlace } from "../src/viewer/scene/drawlist.js";
import { createScenePick } from "../src/viewer/scene/pick.js";

// a straight 100 m path running +x on flat ground, 4 m wide: its left is -z; a shed by it; and the same ground without
// a path
const FORMAT = "spiffa-scene/3";
const SHED = { id: "shed-1", kind: "shed", position: [8, 0, -9] };
const ALONG_X = parseDrawList({ format: FORMAT, path: { points: [[-50, 0, 0], [50, 0, 0]], width: 4 }, size: 120, n: 2, heights: [0, 0, 0, 0], props: [SHED] });
const PLAIN = parseDrawList({ format: FORMAT, size: 120, n: 2, heights: [0, 0, 0, 0], props: [SHED] });
const near = (have, want, within = 1e-9) => have.every((v, i) => Math.abs(v - want[i]) <= within);
// a panel's host and the view state, as the viewer gives a note's context
const host = { role: "scene:7", box: { clientWidth: 700, clientHeight: 600 } };
const map = { position: [0, 42.89, 0], target: [0, 0, 0], fov: 50, projection: "orthographic" };

test("a note keeps the panel's camera (an orthographic one with its height, a named one by its name), its draw list, mode and size, and the page of a compare panel", () => {
  const ctx = noteContext({ camera: map, view: host, page: { asset: "scene-test-straight", version: 2 }, state: { mode: null, preset: "map" } });
  assert.equal(ctx.camera.name, "map");
  assert.ok(Math.abs(ctx.camera.height - 2 * 42.89 * Math.tan((25 * Math.PI) / 180)) < 1e-9, JSON.stringify(ctx.camera));
  assert.deepEqual(ctx.view, { role: "scene:7", mode: "map", size: [700, 600] });
  const pin = pointAnchor(ALONG_X, { point: [5, 0, -3], normal: [0, 1, 0], target: { kind: "ground" } }, ctx);
  assert.deepEqual(pin.path, pathPlace(ALONG_X, 5, 0, -3));
  assert.equal(pin.path.side, "left");
  assert.deepEqual(pin.near, { id: "shed-1", kind: "shed", distance: 6.71 });
  // on a scene without a path a pin has its point, its target and the prop nearest it
  const plain = pointAnchor(PLAIN, { point: [5, 0, -3], target: { kind: "ground" } }, ctx);
  assert.equal("path" in plain, false);
  assert.deepEqual(plain.near, { id: "shed-1", kind: "shed", distance: 6.71 });
  // a pin on the prop does not name the prop as the one nearest it
  assert.equal("near" in pointAnchor(PLAIN, { point: [8, 1, -9], target: { kind: "shed", id: "shed-1" } }, ctx), false);
  assert.deepEqual(pin.page, { asset: "scene-test-straight", version: 2 });
  const perspective = noteContext({ camera: { ...map, projection: "perspective" }, view: host, page: null, state: { mode: "3d" } });
  assert.deepEqual(perspective.camera, { ...map, projection: "perspective" });
  assert.equal(perspective.view.mode, "3d");
  assert.equal("page" in pointAnchor(ALONG_X, { point: [5, 0, -3], target: { kind: "ground" } }, perspective), false);
});

test("an Adjust's change is in the path's frame at its prop: toward the path from its side, along it the way it runs, and back to the scene's axes", () => {
  const prop = { id: "p1", kind: "bench", position: [10, 0, -8] };
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  const anchor = adjustAnchor(ALONG_X, prop, { along: 3, toward: 2, turn: -30 }, ctx);
  assert.equal(anchor.path.side, "left");
  // x across the path to its left (here -z), z along it (here +x)
  assert.deepEqual(anchor.adjust, { id: "p1", move: [-2, 0, 3], yaw: -30 });
  const move = worldMove(ALONG_X, anchor);
  assert.ok(near(move, [3, 0, 2]), JSON.stringify(move));
  const moved = pathPlace(ALONG_X, ...prop.position.map((v, i) => v + move[i]));
  assert.ok(Math.abs(anchor.path.fromEdge - moved.fromEdge - 2) < 1e-9 && Math.abs(moved.along - anchor.path.along - 3) < 1e-9, JSON.stringify(moved));
  assert.deepEqual(adjustOf(anchor), { along: 3, toward: 2, turn: -30 });
  assert.deepEqual(moveChange(ALONG_X, anchor, [move[0], move[2]], -30), { along: 3, toward: 2, turn: -30 });
  // a prop on the path's right moves toward it the other way, and a change is kept to a centimetre and a tenth of a degree
  const right = withAdjust(adjustAnchor(ALONG_X, { ...prop, position: [10, 0, 8] }, { along: 0, toward: 0, turn: 0 }, ctx), { along: 0.123, toward: 1, turn: 12.34 });
  assert.equal(right.path.side, "right");
  assert.deepEqual(right.adjust, { id: "p1", move: [1, 0, 0.12], yaw: 12.3 });
  assert.ok(near(worldMove(ALONG_X, right), [0.12, 0, -1]), JSON.stringify(worldMove(ALONG_X, right)));
});

test("on a scene without a path an Adjust's change is in the scene's axes: along is +z, toward is +x", () => {
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  const anchor = adjustAnchor(PLAIN, SHED, { along: 3, toward: 2, turn: 15 }, ctx);
  assert.equal("path" in anchor, false);
  assert.deepEqual(anchor.adjust, { id: "shed-1", move: [2, 0, 3], yaw: 15 });
  assert.ok(near(worldMove(PLAIN, anchor), [2, 0, 3]));
  assert.deepEqual(adjustOf(anchor), { along: 3, toward: 2, turn: 15 });
  assert.deepEqual(moveChange(PLAIN, anchor, [2, 3], 15), { along: 3, toward: 2, turn: 15 });
});

test("a note's pin shows at its point, a span's middle on its path edge (on the centre line for both sides), an area's middle on the ground; a note's spot in words", () => {
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  const span = spanAnchor(ALONG_X, 60, 20, "left", ctx);
  assert.deepEqual(span.span, { from: 20, to: 60, side: "left" });
  assert.ok(near(spotOf(ALONG_X, span), [-10, 0, -2]), JSON.stringify(spotOf(ALONG_X, span)));
  assert.ok(near(spotOf(ALONG_X, { ...span, span: { ...span.span, side: "both" } }), [-10, 0, 0]));
  assert.equal(spotOf(null, span), null);
  assert.equal(spotOf(PLAIN, span), null);
  const area = areaAnchor(ALONG_X, [[0, 0], [10, 0], [10, 10], [0, 10]], ctx);
  assert.ok(near(spotOf(ALONG_X, area), [5, 0, 5]));
  const pin = pointAnchor(ALONG_X, { point: [5, 0, -3], target: { kind: "ground" } }, ctx);
  assert.deepEqual(spotOf(ALONG_X, pin), [5, 0, -3]);
  assert.equal(spotWords(pin), "at 55.0 m along the path · left");
  assert.equal(spotWords(pointAnchor(PLAIN, { point: [5, 0, -3], target: { kind: "ground" } }, ctx)), "on ground near shed-1 (shed)");
  assert.equal(spotWords(pointAnchor(PLAIN, { point: [8, 1, -9], target: { kind: "shed", id: "shed-1" } }, ctx)), "on shed-1 (shed)");
  assert.equal(spotWords({ kind: "scene", shape: "point", point: [100, 0, 100], target: { kind: "ground" } }), "at (100.0, 0.0, 100.0)");
  assert.equal(spotWords(span), "along the path 20.0–60.0 m · left");
  assert.equal(spotWords({ ...span, span: { ...span.span, side: "both" } }), "along the path 20.0–60.0 m · both sides");
  assert.equal(spotWords(area), "on an area of 4 corners");
  assert.equal(spotWords(adjustAnchor(ALONG_X, { id: "p1", kind: "bench", position: [10, 0, -8] }, {}, ctx)), "on p1 (bench)");
});

// the smoke test's ground (fixtures/scene.mjs): 120 m, a 25 × 25 grid, gently rolling, its path along +z
const ROLLING = (() => {
  const [size, n] = [120, 25];
  const ground = (x, z) => Math.round(0.8 * Math.sin(x / 12) * Math.cos(z / 18) * 1000) / 1000;
  const heights = [];
  for (let ix = 0; ix < n; ix++) for (let iz = 0; iz < n; iz++) heights.push(ground((ix / (n - 1) - 0.5) * size, (iz / (n - 1) - 0.5) * size));
  return parseDrawList({ format: FORMAT, path: { points: [[0, 0, -50], [0, 0, 50]], width: 4 }, size, n, heights, props: [] });
})();

test("a pin is behind what is nearer at its place, but never behind its own prop, nor the ground or path under its own spot (whose drawn triangles may stand above a span's or an area's spot)", () => {
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  const area = areaAnchor(ROLLING, [[0, 25], [5, 25], [5, 30], [0, 30]], ctx);
  const spot = spotOf(ROLLING, area);
  // the pick from straight above, as Map looks: the drawn ground there stands over a centimetre above the spot
  const pick = createScenePick(THREE, ROLLING);
  const there = pick.pick(new THREE.Raycaster(new THREE.Vector3(spot[0], 300, spot[2]), new THREE.Vector3(0, -1, 0)));
  assert.equal(there.target.kind, "ground");
  const nearer = there.point[1] > spot[1] + 0.01;
  assert.ok(nearer, `the ground ${there.point[1]} over the area's spot ${spot[1]}`);
  assert.equal(hidesNote(there, { point: spot }, nearer), false);
  assert.equal(hidesNote({ ...there, target: { kind: "path" } }, { point: spot }, nearer), false);
  // a hill between the camera and the spot hides it; so does another prop, but not its own
  assert.equal(hidesNote({ point: [2.5, 4, 10], target: { kind: "ground" } }, { point: spot }, true), true);
  assert.equal(hidesNote({ point: [2.5, 1, 27], target: { kind: "bench", id: "p2" } }, { point: spot, node: "p1" }, true), true);
  assert.equal(hidesNote({ point: [2.5, 1, 27], target: { kind: "bench", id: "p1" } }, { point: spot, node: "p1" }, true), false);
  assert.equal(hidesNote({ point: [2.5, 4, 10], target: { kind: "ground" } }, { point: spot }, false), false);
});

test("a scene note shows on the version it was made on, carried by its placement onto the version on screen (moved to its new place), but an outdated one never shows on the canvas", () => {
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  const anchor = pointAnchor(ALONG_X, { point: [5, 0, -3], target: { kind: "ground" } }, ctx);
  const t = { asset: "scene-test-straight", version: 1, fileRole: "scene:7", anchor, placement: "current" };
  const v1 = { asset: "scene-test-straight", version: 1, role: "scene:7" };
  const v3 = { ...v1, version: 3 };
  const on = (source) => ({ sources: [source], onScreen: { asset: source.asset, version: source.version }, view: { drawList: ALONG_X } });
  assert.deepEqual(scenePinPoint(t, v1, on(v1)), [5, 0, -3]);
  assert.deepEqual(scenePinPoint(t, v3, on(v3)), [5, 0, -3]);
  const placedAnchor = { ...anchor, point: [5, 0, -4] };
  assert.deepEqual(scenePinPoint({ ...t, placement: "moved", placedAnchor }, v3, on(v3)), [5, 0, -4]);
  assert.equal(scenePinPoint({ ...t, placement: "outdated" }, v3, on(v3)), null);
  assert.equal(scenePinPoint({ ...t, placement: "outdated" }, v1, on(v1)), null);
  // a span or an area outdated never shows either
  const span = { ...t, anchor: spanAnchor(ALONG_X, 20, 60, "left", ctx), placement: "outdated" };
  assert.equal(scenePinPoint(span, v3, on(v3)), null);
  assert.ok(scenePinPoint({ ...span, placement: "current" }, v3, on(v3)));
});

test("a note's mode is the one it was made in, else its camera's: Map for an orthographic one, 3D for an imported note's perspective camera (as the server's scene-shot takes it)", () => {
  const ctx = noteContext({ camera: map, view: host, page: null, state: {} });
  assert.equal(noteMode(pointAnchor(ALONG_X, { point: [5, 0, -3], target: { kind: "ground" } }, ctx)), "map");
  const made3d = noteContext({ camera: { ...map, projection: "perspective" }, view: host, page: null, state: { mode: "3d" } });
  assert.equal(noteMode(pointAnchor(ALONG_X, { point: [5, 0, -3], target: { kind: "ground" } }, made3d)), "3d");
  // imported notes come in with no view
  const camera = { projection: "perspective", position: [-40, 30, -20], target: [-15.9, -0.2, 13.5], fov: 50 };
  assert.equal(noteMode({ kind: "scene", shape: "point", point: [-15.9, -0.2, 13.5], camera }), "3d");
  assert.equal(noteMode({ kind: "scene", shape: "point", point: [0, 0, 0], camera: { ...map, height: 40 } }), "map");
});
