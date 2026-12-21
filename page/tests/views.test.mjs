// The named views (ui-spec.md section 27, src/viewer/views.js): the views round the bounds, sun left and below, and
// the body views from the rig's joints, or from the figure's proportions where a joint is missing; and the bookmarks'
// words and slots (src/viewer/bookmarks.js):
//   node --test page/tests/views.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { firstView } from "../src/render/draw.js";
import { bookmarkWords, freeSlot, presetCamera } from "../src/viewer/bookmarks.js";
import { atView, namedViews } from "../src/viewer/views.js";

const deg = Math.PI / 180;
const near = (actual, expected, what, eps = 1e-9) => assert.ok(Math.abs(actual - expected) <= eps, `${what}: ${actual} is not ${expected}`);
const nearAll = (actual, expected, what, eps = 1e-9) => actual.forEach((v, i) => near(v, expected[i], `${what}[${i}]`, eps));
// the way from the target to the camera: its angles round from the front (+Z) towards +X (atan2(x, z)) and up
const way = ({ position, target }) => {
  const [x, y, z] = position.map((v, i) => v - target[i]);
  const distance = Math.hypot(x, y, z);
  return { distance, azimuth: Math.atan2(x, z) / deg, elevation: Math.asin(y / distance) / deg };
};

// a 1 × 2 × 1 box standing on the ground
const BOX = { min: [-0.5, 0, -0.5], max: [0.5, 2, 0.5] };
// a figure's joints as skeletonOf gives them (the rig.glb fixture's rest pose)
const joint = (name, side, world) => ({ name, side, world });
const SKELETON = {
  joints: [
    joint("hips", "C", [0, 0.95, 0]),
    joint("spine", "C", [0, 1.05, 0]),
    joint("neck", "C", [0, 1.42, 0]),
    joint("head", "C", [0, 1.5, 0]),
    joint("upperarm_L", "L", [0.22, 1.42, 0]),
    joint("hand_L", "L", [0.22, 0.88, 0]),
    joint("upperarm_R", "R", [-0.22, 1.42, 0]),
    joint("hand_R", "R", [-0.22, 0.88, 0]),
    joint("foot_L", "L", [0.09, 0.08, 0]),
    joint("foot_R", "R", [-0.09, 0.08, 0.02]),
  ],
  bones: [],
};
const FIGURE = { min: [-0.3, 0, -0.11], max: [0.3, 1.7, 0.18] };

test("front looks along −z at the centre of the bounds, with fov 28", () => {
  const { camera } = namedViews(BOX, null, null, null).front;
  assert.deepEqual(camera.target, [0, 1, 0]);
  assert.equal(camera.fov, 28);
  near(camera.position[0], 0, "x");
  near(camera.position[1], 1, "y");
  assert.ok(camera.position[2] > 0.5, "the camera is in front of the box");
});

test("the views round the bounds: 3/4 is the first view, side from +x, back from −z, top and below", () => {
  const views = namedViews(BOX, null, null, null, 16 / 9);
  nearAll(views["three-quarter"].camera.position, firstView(BOX, 16 / 9).position, "3/4 is the first view");
  const angles = (name) => way(views[name].camera);
  near(angles("side").azimuth, 90, "side");
  near(Math.abs(angles("back").azimuth), 180, "back");
  near(angles("top").elevation, 89, "top", 1e-6);
  near(angles("below").elevation, -60, "below", 1e-6);
  // every view round the bounds stands as far as the first view: the bounds fitted with the 1.15 margin
  for (const name of ["front", "side", "back", "top", "below"]) near(angles(name).distance, way(views["three-quarter"].camera).distance, name, 1e-9);
});

test("sun-left stands 90° round from the sun, so the light comes from the screen's left; none without a sun", () => {
  // the sun at azimuth −90° (on −x): the camera at azimuth 0, on +z
  const { camera } = namedViews(BOX, null, [-1, 1, 0], null)["sun-left"];
  const { azimuth, elevation } = way(camera);
  near(azimuth, 0, "azimuth");
  near(elevation, 10, "elevation");
  assert.ok(camera.position[2] > 0);
  assert.equal(namedViews(BOX, null, null, null)["sun-left"], null);
});

test("below turns the ground off where the look draws one, and changes no setting otherwise", () => {
  const below = namedViews(BOX, null, null, { ground: true }).below;
  assert.deepEqual(below.ps, { ground: false });
  assert.equal(below.note, "Turns the ground off");
  for (const settings of [null, {}, { ground: false }, { vignette: 0.3 }]) {
    const plain = namedViews(BOX, null, null, settings).below;
    assert.equal(plain.ps, undefined, JSON.stringify(settings));
    assert.equal(plain.note, undefined, JSON.stringify(settings));
  }
});

test("throat targets the neck–head midpoint from the front and 13° above, framing 0.30 m", () => {
  const throat = namedViews(FIGURE, SKELETON, null, null).throat;
  nearAll(throat.camera.target, [0, 1.46, 0], "target");
  const { azimuth, elevation, distance } = way(throat.camera);
  near(azimuth, 0, "azimuth");
  near(elevation, 13, "elevation", 1e-9);
  // a 0.30 m box fills the view's height at the target
  near(2 * distance * Math.tan(14 * deg), 0.3, "framed height", 1e-9);
  assert.equal(throat.note, undefined);
});

test("armpit-left looks up at 37° from the model's left of the front, at the left upper arm; armpit-right mirrors it", () => {
  const views = namedViews(FIGURE, SKELETON, null, null);
  const left = way(views["armpit-left"].camera);
  nearAll(views["armpit-left"].camera.target, [0.22, 1.42, 0], "left target");
  near(left.elevation, -37, "left elevation", 1e-9);
  near(left.azimuth, 24, "left azimuth", 1e-9);
  const right = way(views["armpit-right"].camera);
  nearAll(views["armpit-right"].camera.target, [-0.22, 1.42, 0], "right target");
  near(right.azimuth, -24, "right azimuth", 1e-9);
  near(right.elevation, -37, "right elevation", 1e-9);
});

test("hand-right is level from −x at the right hand, hand-left level from +x", () => {
  const views = namedViews(FIGURE, SKELETON, null, null);
  const right = views["hand-right"].camera;
  nearAll(right.target, [-0.22, 0.88, 0], "target");
  near(way(right).elevation, 0, "level");
  near(way(right).azimuth, -90, "from −x");
  assert.ok(right.position[0] < right.target[0]);
  near(way(views["hand-left"].camera).azimuth, 90, "hand-left from +x");
});

test("feet is level from +z at the foot joints' midpoint", () => {
  const feet = namedViews(FIGURE, SKELETON, null, null).feet.camera;
  nearAll(feet.target, [0, 0.08, 0.01], "target");
  near(way(feet).elevation, 0, "level");
  near(way(feet).azimuth, 0, "from +z");
});

test("a missing joint gives the figure's proportions of the bounds and says so", () => {
  const noNeck = { joints: SKELETON.joints.filter((j) => j.name !== "neck"), bones: [] };
  const throat = namedViews(FIGURE, noNeck, null, null).throat;
  nearAll(throat.camera.target, [0, 0.85 * 1.7, 0.035], "the neck at 0.85 of the height, at the centre");
  assert.equal(throat.note, "No neck bone found: shown from the figure's proportions");
  // with no rig at all every body view is drawn from the proportions, each with its note
  const views = namedViews(FIGURE, null, null, null);
  nearAll(views["hand-left"].camera.target, [0.25 * 0.6, 0.5 * 1.7, 0.035], "the left hand at half the height, a quarter of the width to +x");
  nearAll(views["hand-right"].camera.target, [-0.25 * 0.6, 0.5 * 1.7, 0.035], "the right hand");
  nearAll(views["armpit-left"].camera.target, [0, 0.75 * 1.7, 0.035], "the armpits at 0.75 of the height");
  nearAll(views.feet.camera.target, [0, 0.04 * 1.7, 0.035], "the feet at 0.04");
  for (const name of ["throat", "armpit-left", "armpit-right", "hand-left", "hand-right", "feet"]) assert.match(views[name].note, /^No .+ bone found: shown from the figure's proportions$/, name);
  assert.equal(views["hand-right"].note, "No right hand bone found: shown from the figure's proportions");
});

test("atView: at a named view within 1 mm, whatever projection the rig has; a map's by its height", () => {
  const { camera } = namedViews(BOX, null, null, null).front;
  assert.ok(atView(camera, { ...camera, position: camera.position.map((v) => v + 0.0004), projection: "perspective" }));
  // in ortho the rig's camera stands where the named one does, showing its height there
  assert.ok(atView(camera, { ...camera, projection: "orthographic", height: 1 }));
  assert.ok(!atView(camera, { ...camera, position: [0.01, ...camera.position.slice(1)] }));
  assert.ok(!atView(camera, { ...camera, target: [0, 1.01, 0] }));
  const map = { position: [0, 300, 0], target: [0, 0, 0], fov: 50, projection: "orthographic", height: 120 };
  assert.ok(atView(map, { ...map, position: [0, 99, 0] }));
  assert.ok(!atView(map, { ...map, height: 100 }));
  assert.ok(!atView(map, { ...map, projection: "perspective" }));
  assert.ok(!atView(null, map));
});

test("a bookmark is named from what it holds, and saving takes the next free slot", () => {
  const labels = { views: { throat: "Throat", gate: "Gate" }, overrides: { clay: "Clay", "uv-checker": "UV checker" } };
  assert.equal(bookmarkWords("3", { view: { preset: "throat", override: "clay" } }, labels), "3 · Throat, clay");
  assert.equal(bookmarkWords("1", { camera: { name: "gate" }, view: {} }, labels), "1 · Gate");
  assert.equal(bookmarkWords("2", { view: { override: "uv-checker", pose: { clip: "wave", time: 1 } } }, labels), "2 · Camera, UV checker, wave 1.00 s");
  assert.equal(bookmarkWords("4", {}, labels), "4 · Camera");
  // a name the content's words do not know: its own words for it, where it has any (a scene camera its data does not
  // define), else "Camera"
  const scene = { ...labels, unknown: (id) => (id === "gone" ? "gone (this camera is not in this scene's data)" : null) };
  assert.equal(bookmarkWords("5", { camera: { name: "gone" }, view: {} }, scene), "5 · gone (this camera is not in this scene's data)");
  assert.equal(bookmarkWords("6", { camera: { name: "3" }, view: {} }, scene), "6 · Camera");
  assert.equal(bookmarkWords("7", { camera: { name: "gone" }, view: {} }, labels), "7 · Camera");
  assert.equal(freeSlot({}), "1");
  assert.equal(freeSlot({ 1: {}, 2: {}, 4: {} }), "3");
  assert.equal(freeSlot(Object.fromEntries(["1", "2", "3", "4", "5", "6", "7", "8", "9"].map((k) => [k, {}]))), null);
});

test("a preset of 1–9 is that bookmark's camera, any other preset a named view's; none for an unset slot", () => {
  const saved = { 3: { camera: { position: [1, 2, 3], target: [0, 1, 0], fov: 28 }, view: { preset: "throat", override: "clay" } } };
  const named = { throat: { camera: { position: [0, 1.5, 1], target: [0, 1.46, 0], fov: 28 } }, "sun-left": null };
  const asked = [];
  const of = (views) => () => (asked.push(true), views);
  assert.deepEqual(presetCamera("3", saved, of(named)), saved[3].camera);
  assert.equal(presetCamera("7", saved, of(named)), null);
  assert.equal(asked.length, 0, "a slot never asks for the named views");
  assert.deepEqual(presetCamera("throat", saved, of(named)), named.throat.camera);
  assert.equal(presetCamera("sun-left", saved, of(named)), null);
  assert.equal(presetCamera("front", saved, of(null)), null);
  assert.equal(presetCamera(null, saved, of(named)), null);
});
