// The page's path rules of a scene draw list (src/viewer/scene/drawlist.js) against the cases internal/scene's Go
// tests read (internal/scene/testdata/pathplace.json): every number agrees to within the file's tolerance, so a spot's
// distance along the path, side and edge read the same on the page and on the server.
//   node --test page/tests/pathplace.test.mjs        (in the checkout; make check runs it)
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { heightAt, nearestProp, parseDrawList, pathPlace, pointAt } from "../src/viewer/scene/drawlist.js";

const CASES = JSON.parse(readFileSync(join(dirname(fileURLToPath(import.meta.url)), "..", "..", "internal", "scene", "testdata", "pathplace.json"), "utf8"));
const { tolerance } = CASES;
const drawLists = Object.fromEntries(Object.entries(CASES.drawLists).map(([name, json]) => [name, parseDrawList(json)]));

// a number, or each number of an array or an object's fields, within the tolerance of want's
function near(have, want, what) {
  if (typeof want === "number") {
    assert.ok(Math.abs(have - want) <= tolerance, `${what}: have ${have}, want ${want}`);
    return;
  }
  if (Array.isArray(want)) {
    assert.equal(have.length, want.length, `${what}: have ${JSON.stringify(have)}, want ${JSON.stringify(want)}`);
    want.forEach((w, i) => near(have[i], w, `${what}[${i}]`));
    return;
  }
  for (const [key, w] of Object.entries(want)) {
    if (typeof w === "string") assert.equal(have[key], w, `${what}.${key}`);
    else near(have[key], w, `${what}.${key}`);
  }
}

test("a path's distances are the file's, else its length on the ground from its first point", () => {
  for (const c of CASES.distances) near(drawLists[c.drawList].path.distances, c.want, c.case);
});

test("a point's path place: its distance along the path, side, distance from the edge and height above it", () => {
  for (const c of CASES.pathPlace) near(pathPlace(drawLists[c.drawList], ...c.at), c.want, c.case);
});

test("the point at a distance along the path, side and distance from the edge, on the ground", () => {
  for (const c of CASES.pointAt) near(pointAt(drawLists[c.drawList], c.along, c.side, c.fromEdge), c.want, c.case);
});

test("the ground's height, bilinear and clamped to the grid's edge", () => {
  for (const c of CASES.heightAt) near(heightAt(drawLists[c.drawList], ...c.at), c.want, c.case);
});

test("a scene without a path has no place along one, and the prop nearest a spot is named within 50 m", () => {
  const { straight } = CASES.drawLists;
  const plain = parseDrawList({ ...straight, path: undefined, props: [{ id: "a", kind: "shed", position: [10, 0, 0] }, { id: "b", kind: "well", position: [0, 0, 60] }] });
  assert.equal(plain.path, null);
  assert.equal(pathPlace(plain, 1, 0, 1), null);
  assert.deepEqual(nearestProp(plain, 0, 0), { id: "a", kind: "shed", distance: 10 });
  assert.deepEqual(nearestProp(plain, 0, 0, "a"), null);
  assert.deepEqual(nearestProp(plain, 0, 40, "a"), { id: "b", kind: "well", distance: 20 });
});

test("a draw list the path rules cannot read is refused, in the Go package's words", () => {
  const { straight, bent } = CASES.drawLists;
  assert.throws(() => parseDrawList({ ...straight, heights: straight.heights.slice(1) }), { message: "heights: want 9 values, have 8" });
  assert.throws(() => parseDrawList({ ...straight, format: "spiffa-scene/2" }), { message: 'format: want "spiffa-scene/3", have "spiffa-scene/2"' });
  assert.throws(() => parseDrawList({ ...straight, format: undefined }), { message: 'format: want "spiffa-scene/3", have ""' });
  assert.throws(() => parseDrawList({ ...straight, format: "-scene/3" }), { message: 'format: want "spiffa-scene/3", have "-scene/3"' });
  // another family of the format's revision 3 reads as format 3
  assert.equal(parseDrawList({ ...straight, format: "game-scene/3" }).format, "game-scene/3");
  assert.throws(() => parseDrawList({ ...straight, path: { points: [[0, 0, 0]] } }), { message: "path: want at least 2 points, have 1" });
  assert.throws(() => parseDrawList({ ...bent, path: { ...bent.path, distances: [0, 41] } }), { message: "path: distances: want 3 values, have 2" });
  assert.throws(() => parseDrawList({ ...bent, path: { ...bent.path, distances: [0, 41, 40] } }), { message: "path: distances: they fall at point 2" });
  assert.throws(() => parseDrawList({ ...straight, path: { ...straight.path, width: -1 } }), { message: "path: width: want 0 or more, have -1" });
});
