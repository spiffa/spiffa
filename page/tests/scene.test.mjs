// A scene viewer's pure parts (src/viewer/scene/): its cameras and layers, defined by the data, Spiffa's own generic
// ones while it defines none (cameras.js, overlays.js), the layers' paths, a version's draw lists (drawlist.js), and
// which of the scene's magenta boxes are props the kit has no model of and which are a kit's that did not load
// (three-scene.js), and a scene's style (style.js).
//   node --test page/tests/scene.test.mjs        (in the checkout; make check runs it)
import assert from "node:assert/strict";
import { test } from "node:test";
import * as THREE from "three/webgpu";
import { atCamera, cameraDefs, cameraGroups, firstCamera, isCameraId, modeOf, placeOf, sceneCameras } from "../src/viewer/scene/cameras.js";
import { drawListLabel, drawListOf, drawListsOf, fieldAt, parseDrawList } from "../src/viewer/scene/drawlist.js";
import { layerDefs, layersAddress, layersOn, NONE, overlayPaths, rolesOf } from "../src/viewer/scene/overlays.js";
import { colourOf, mergeById, mergeStyles, propRotation, shapeGeometry, turnOf } from "../src/viewer/scene/style.js";
import { buildScene } from "../src/viewer/scene/three-scene.js";

// a straight 100 m path along +z on flat ground (no distances given, no marks), 120 m across
const FLAT = { format: "spiffa-scene/3", scene: "flat", seed: 7, path: { points: [[0, 0, -50], [0, 0, 0], [0, 0, 50]], width: 4 }, size: 120, n: 2, heights: [0, 0, 0, 0], props: [] };
const near = (have, want) => have.every((v, i) => Math.abs(v - want[i]) < 1e-9);
const camera = (position, target) => ({ position, target, fov: 50, projection: "perspective" });

// a project's cameras, as its style defines them: the overview again, of its first house or hall, else the path's
// middle; the gate, at eye height 8 m behind the path's start looking 20 m along it; the side view of the point of
// interest (the distance along the path marks.poi names, else its middle) from 25 m to the path's left, 12 m up; the lookout,
// standing at marks.lookout looking there; the tower, standing at the first of marks.towers; the far end, as the gate
// from past the path's end
const MARKED = [{ path: "marks.poi" }, { path: "middle" }];
const STYLE_CAMERAS = [
  { id: "overview", label: "Overview", look: [{ kinds: ["house", "hall"] }, { path: "middle" }], from: { look: true, offset: [60, 45, -60] } },
  { id: "gate", label: "Gate", look: { path: "start", by: 20, up: 1.2 }, from: { path: "start", along: -8, ground: 1.6 } },
  { id: "side", label: "Side", look: MARKED, from: [{ path: "marks.poi", left: 25, up: 12 }, { path: "middle", left: 25, up: 12 }] },
  { id: "lookout", label: "Lookout", look: MARKED, from: { field: "marks.lookout", up: 1.7 } },
  { id: "tower", label: "Tower", look: MARKED, from: { field: "marks.towers.0.position", up: 1.7 } },
  { id: "far", label: "Far end", look: { path: "end", by: -20, up: 1.2 }, from: { path: "end", along: 8, ground: 1.6 } },
];

test("without a style a scene has Spiffa's own cameras alone: the map over the whole terrain, and the overview framing it", () => {
  const dl = parseDrawList(FLAT);
  const c = sceneCameras(dl);
  assert.deepEqual(Object.keys(c), ["map", "overview"]);
  assert.deepEqual(c.map, { position: [0, 300, 0], target: [0, 0, 0], fov: 50, projection: "orthographic", height: 120 });
  // the terrain's middle, from [1, 0.75, -1], as far as a sphere round its 120 m × 120 m × 0 m bounds fills 50°
  const distance = Math.hypot(120, 0, 120) / 2 / Math.sin((25 * Math.PI) / 180);
  const way = [1, 0.75, -1].map((v) => v / Math.hypot(1, 0.75, 1));
  assert.ok(near(c.overview.position, way.map((v) => v * distance)), JSON.stringify(c.overview));
  assert.deepEqual([c.overview.target, c.overview.projection, c.overview.fov], [[0, 0, 0], "perspective", 50]);
  assert.deepEqual(cameraGroups(cameraDefs(dl)), [{ title: null, items: [["map", "Map", "Not in this scene file"], ["overview", "Overview", "Not in this scene file"]] }]);
  assert.deepEqual([firstCamera(dl, c, "orthographic"), firstCamera(dl, c, "perspective")], [c.map, c.overview]);
});

test("a style's cameras follow Spiffa's in its order, each placed as it says; one that names what the draw list lacks is null", () => {
  const dl = parseDrawList({ ...FLAT, style: mergeStyles({ cameras: STYLE_CAMERAS }) });
  const c = sceneCameras(dl);
  assert.deepEqual(Object.keys(c), ["map", "overview", "gate", "side", "lookout", "tower", "far"]);
  assert.deepEqual(cameraDefs(dl).map((d) => d.label), ["Map", "Overview", "Gate", "Side", "Lookout", "Tower", "Far end"]);
  // the overview of the path's middle: no house, no hall
  assert.deepEqual(c.overview, camera([60, 45, -60], [0, 0, 0]));
  assert.ok(near(c.gate.position, [0, 1.6, -58]) && near(c.gate.target, [0, 1.2, -30]), JSON.stringify(c.gate));
  assert.ok(near(c.far.position, [0, 1.6, 58]) && near(c.far.target, [0, 1.2, 30]), JSON.stringify(c.far));
  // the path's left, running +z, is +x
  assert.ok(near(c.side.position, [25, 12, 0]) && near(c.side.target, [0, 0, 0]), JSON.stringify(c.side));
  assert.equal(c.lookout, null);
  assert.equal(c.tower, null);
  for (const one of Object.values(c).filter(Boolean)) assert.equal(one.fov, 50);
});

test("the data's places: the first of the list it has, a prop of a kind, a point and a distance along the path the draw list holds", () => {
  const dl = parseDrawList({
    ...FLAT,
    path: { ...FLAT.path, distances: [0, 50, 100] },
    props: [{ id: "f", kind: "fence", position: [9, 0, 9] }, { id: "b", kind: "hall", position: [-10, 0, 20] }, { id: "h", kind: "house", position: [30, 0, 5] }],
    marks: { poi: 75, lookout: [6, 0, 10], towers: [{ id: "t1", position: [-25, 0, 0] }, { id: "t2", position: [9, 0, 9] }] },
    style: mergeStyles({ cameras: STYLE_CAMERAS }),
  });
  const c = sceneCameras(dl);
  assert.deepEqual(c.overview, camera([50, 45, -40], [-10, 0, 20]));
  assert.ok(near(c.side.position, [25, 12, 25]) && near(c.side.target, [0, 0, 25]), JSON.stringify(c.side));
  assert.deepEqual(c.lookout, camera([6, 1.7, 10], [0, 0, 25]));
  assert.deepEqual(c.tower, camera([-25, 1.7, 0], [0, 0, 25]));
  assert.equal(fieldAt(dl, "marks.towers.1.id"), "t2");
  assert.equal(fieldAt(dl, "marks.nothing.here"), undefined);
  assert.deepEqual(placeOf(dl, { items: ["h"], offset: [1, 2, 3] }), [31, 2, 8]);
  assert.deepEqual(placeOf(dl, [{ items: ["gone"] }, { point: [1, 1, 1], along: 2, left: 3 }]), [4, 1, 3]);
  assert.equal(placeOf(dl, [{ field: "marks.poi" }, { path: "marks.lookout" }]), null);
});

test("a camera that frames props, an orthographic one in Map, and the draw list's own cameras winning per id over the machine's", () => {
  const props = [{ id: "a", kind: "post", position: [10, 0, 10] }, { id: "b", kind: "post", position: [20, 0, 10] }, { id: "c", kind: "tree", position: [0, 0, 0] }];
  const machine = {
    cameras: [
      { id: "posts", label: "Posts", frame: { kinds: ["post"] }, direction: [0, 1, 0] },
      { id: "top", label: "Top", projection: "orthographic", shows: 40, look: { items: ["c"] }, from: { look: true, up: 100 } },
      { id: "sheds", label: "Sheds", frame: { kinds: ["shed"] } },
    ],
  };
  const own = { cameras: [{ id: "posts", label: "The posts", frame: { items: ["a"] } }, { id: "map", label: "Plan", projection: "orthographic", look: { point: [0, 0, 0] }, from: { point: [0, 300, 0] }, shows: 60 }] };
  const dl = parseDrawList({ ...FLAT, props, style: mergeStyles(machine, own) });
  const c = sceneCameras(dl);
  assert.deepEqual(cameraDefs(dl).map((d) => [d.id, d.label]), [["map", "Plan"], ["overview", "Overview"], ["posts", "The posts"], ["top", "Top"], ["sheds", "Sheds"]]);
  assert.equal(c.map.height, 60);
  // a lone prop: a sphere of 1 m round it, from [1, 0.75, -1]
  assert.deepEqual(c.posts.target, [10, 0, 10]);
  assert.ok(Math.abs(Math.hypot(...c.posts.position.map((v, i) => v - c.posts.target[i])) - 1 / Math.sin((25 * Math.PI) / 180)) < 1e-9);
  assert.deepEqual(c.top, { position: [0, 100, 0], target: [0, 0, 0], fov: 50, projection: "orthographic", height: 40 });
  assert.equal(c.sheds, null);
  // the posts both, straight from above
  const both = sceneCameras(parseDrawList({ ...FLAT, props, style: machine })).posts;
  assert.deepEqual(both.target, [15, 0, 10]);
  assert.ok(near(both.position, [15, 5 / Math.sin((25 * Math.PI) / 180), 10]), JSON.stringify(both));
  const defs = cameraDefs(dl);
  assert.deepEqual(["map", "top", "posts", "overview", "unknown"].map((id) => modeOf(defs, id)), ["map", "map", "3d", "3d", "3d"]);
  assert.deepEqual(["map", "other"].map((id) => modeOf(null, id)), ["map", "3d"]);
  assert.deepEqual(["entry", "a.b_c-1", "10", "3", "", "-x", "a b", null].map(isCameraId), [true, true, true, false, false, false, false, false]);
});

test("definitions merge per id: a later one takes an earlier one's place, a new id goes after them all", () => {
  assert.deepEqual(
    mergeById([{ id: "a", n: 1 }, { id: "b", n: 1 }], [{ id: "c", n: 2 }, { id: "a", n: 2 }, { n: 3 }, "x"], undefined, [{ id: "b", n: 4 }]),
    [{ id: "a", n: 2 }, { id: "b", n: 4 }, { id: "c", n: 2 }],
  );
});

test("a camera at rest is at a named one by its place, or an orthographic one by its target and height", () => {
  const { map, gate: entry } = sceneCameras(parseDrawList({ ...FLAT, style: { cameras: STYLE_CAMERAS } }));
  // the rig stands an orthographic camera back from its target to show its height with its field of view
  assert.ok(atCamera(map, { ...map, position: [0, 128.6, 0] }));
  assert.ok(!atCamera(map, { ...map, height: 100 }));
  assert.ok(!atCamera(map, { ...map, target: [1, 0, 0] }));
  assert.ok(atCamera(entry, { ...entry, position: [0, 1.6004, -58] }));
  assert.ok(!atCamera(entry, { ...entry, position: [0.01, 1.6, -58] }));
  assert.ok(!atCamera(entry, { ...entry, projection: "orthographic", height: 10 }));
  assert.ok(!atCamera(null, entry));
});

// a project's layers, as its style defines them
const STYLE_LAYERS = [
  { id: "paths", label: "Paths", field: "layers.paths", shape: "band", width: "width" },
  { id: "plots", label: "Plots", field: "layers.plots", shape: "rectangle", text: "use" },
  { id: "streams", label: "Streams", field: "layers.streams", shape: "band", halfWidths: "halfWidths" },
  { id: "stretches", label: "Stretches", field: "layers.stretches", shape: "stretch", text: "kind" },
  { id: "pins", label: "Pins", overlays: "pin", on: true },
  { id: "starts", label: "Starts", overlays: "start" },
  { id: "posts", label: "Posts", kinds: ["post"], text: "id", radius: 2 },
  { id: "marked", label: "Marked", tags: ["marked"] },
];

test("the layers the data defines, in its order, the ones the draw list has anything in; Spiffa's All while it defines none", () => {
  const dl = {
    layers: { paths: [], plots: [{}], stretches: [{}], streams: [], extra: [{ points: [[0, 0, 0], [1, 0, 1]] }] },
    overlays: [{ role: "start" }, { role: "pin" }, { role: "custom" }],
    props: [{ id: "p", kind: "post", position: [0, 0, 0] }, { id: "q", kind: "tree", tags: ["old"], position: [1, 0, 1] }],
    style: { layers: STYLE_LAYERS },
  };
  assert.deepEqual(rolesOf(dl), [
    { id: "plots", label: "Plots" },
    { id: "stretches", label: "Stretches" },
    { id: "pins", label: "Pins" },
    { id: "starts", label: "Starts" },
    { id: "posts", label: "Posts" },
  ]);
  assert.deepEqual(rolesOf({ ...dl, style: undefined }), [{ id: "all", label: "All" }]);
  assert.deepEqual(rolesOf({}), []);
  assert.deepEqual(layerDefs({ style: { layers: [{ id: "x" }, { id: "bad id", label: "Bad" }] } }).map((d) => d.id), ["all"]);
  // on by default while the address names none; the address's own, NONE for none; and the address for a choice
  assert.deepEqual([...layersOn(dl, null)], ["pins"]);
  assert.deepEqual([...layersOn(dl, "plots,gone")], ["plots", "gone"]);
  assert.deepEqual([...layersOn(dl, NONE)], []);
  assert.deepEqual([layersAddress(dl, ["pins"]), layersAddress(dl, ["pins", "plots"]), layersAddress(dl, [])], [null, "pins,plots", NONE]);
  assert.deepEqual([layersAddress({}, []), layersAddress({}, ["all"])], [null, "all"]);
});

test("an overlay's path is draped on the ground and breaks behind the camera; a ring is closed, with its label over its centre", () => {
  const dl = parseDrawList({
    ...FLAT,
    overlays: [
      { kind: "ring", role: "pin", points: [[6, 0, 10]], radius: 2, label: "Pin" },
      { kind: "polyline", role: "line", points: [[0, 0, -10], [0, 0, 10]] },
      { kind: "label", role: "start", points: [[-25, 0, 0]], label: "Start" },
    ],
    style: { layers: [...STYLE_LAYERS, { id: "lines", label: "Lines", overlays: "line" }] },
  });
  // a top-down projection, 1 px a metre, but for the line's points at z 0 and 2, behind the camera
  const project = (points) => points.map(([x, , z]) => ({ x, y: -z, front: !(x === 0 && z > -1 && z < 3) }));
  const paths = overlayPaths(dl, project, new Set(["pins", "lines", "starts"]));
  const ring = paths.find((p) => p.role === "pins");
  assert.equal(ring.kind, "ring");
  assert.match(ring.d, /^M8\.0 -10\.0(L[-\d. ]+)+Z$/);
  assert.deepEqual([ring.label, ring.at], ["Pin", { x: 6, y: -10 }]);
  const line = paths.find((p) => p.role === "lines");
  assert.equal(line.d, "M0.0 10.0L0.0 8.0L0.0 6.0L0.0 4.0L0.0 2.0M0.0 -4.0L0.0 -6.0L0.0 -8.0L0.0 -10.0");
  assert.deepEqual(paths.find((p) => p.role === "starts"), { d: "", kind: "label", role: "starts", label: "Start", at: { x: -25, y: -0 } });
  assert.deepEqual(overlayPaths(dl, project, new Set()), []);
  // Spiffa's All: every overlay as it is
  assert.deepEqual(
    overlayPaths({ ...dl, style: undefined }, project, new Set(["all"])).map((p) => [p.role, p.kind]),
    [["all", "ring"], ["all", "polyline"], ["all", "label"]],
  );
});

test("a field's items drawn as the layer says, with their words; props of a kind or a tag as rings", () => {
  const dl = parseDrawList({
    ...FLAT,
    layers: {
      paths: [{ points: [[2, 0, -20], [20, 0, -20]], width: 4 }],
      plots: [{ center: [30, 0, 10], size: [20, 10], yaw: 0, use: "oats" }],
      streams: [{ points: [[-10, 0, 0], [-10, 0, 10]], halfWidths: [1] }],
      stretches: [{ kind: "gravel", start: 10, end: 20 }],
    },
    props: [{ id: "p1", kind: "post", position: [5, 0, 5] }, { id: "m", kind: "tree", tags: ["marked"], position: [7, 0, 7] }],
    style: { layers: STYLE_LAYERS },
  });
  const project = (points) => points.map(([x, , z]) => ({ x, y: -z, front: true }));
  const paths = overlayPaths(dl, project, new Set(["paths", "plots", "streams", "stretches", "posts", "marked"]));
  assert.deepEqual(paths.map((p) => [p.role, p.kind, p.label ?? null]), [
    ["paths", "outline", null],
    ["plots", "outline", "oats"],
    ["streams", "outline", null],
    ["stretches", "outline", "gravel"],
    ["posts", "ring", "p1"],
    ["marked", "ring", null],
  ]);
  // the path's band, 2 m each side; the plot's rectangle; the stream 1 m to its first point's sides, then 0.5 m
  assert.match(paths[0].d, /^M2\.0 22\.0L4\.0 22\.0.*L2\.0 18\.0L2\.0 20\.0Z$/);
  assert.match(paths[1].d, /^M20\.0 -5\.0L22\.0 -5\.0.*Z$/);
  assert.match(paths[2].d, /^M-9\.0 0\.0.*L-9\.5 -10\.0L-10\.5 -10\.0.*L-11\.0 0\.0Z$/);
  // a ring of 2 m round the post
  assert.match(paths[4].d, /^M7\.0 -5\.0/);
});

test("a version's draw lists, the one of a role or its first, and their names on the seed strip", () => {
  const json = "application/json";
  const version = {
    files: [
      { role: "scene:7", mime: json },
      { role: "data:7", mime: json },
      { role: "scene:7-rev", mime: json },
      { role: "variant:b", mime: json },
      { role: "variant:c", mime: "model/gltf-binary" },
      { role: "kit", mime: "model/gltf-binary" },
      { role: "scene:9", mime: json, purged: true },
    ],
  };
  assert.deepEqual(drawListsOf(version).map((f) => f.role), ["scene:7", "scene:7-rev", "variant:b"]);
  assert.equal(drawListOf(version, "scene:7-rev").role, "scene:7-rev");
  assert.equal(drawListOf(version, "model").role, "scene:7");
  assert.equal(drawListOf({ files: [{ role: "kit", mime: json }] }, "model"), null);
  // an imported version whose first draw list is missing: the address's default shows the first Spiffa has bytes of (as
  // its thumbnail does), the missing one only when named or when no draw list has bytes
  const imported = { files: [{ role: "scene:7", mime: json, missing: "not found" }, { role: "scene:11", mime: json }] };
  assert.equal(drawListOf(imported, "model").role, "scene:11");
  assert.equal(drawListOf(imported, "scene:7").role, "scene:7");
  assert.equal(drawListOf({ files: [imported.files[0]] }, "model").role, "scene:7");
  assert.deepEqual(["scene:7", "scene:7-rev", "variant:b", "scene"].map(drawListLabel), ["Seed 7", "Seed 7 · reversed", "Variant B", "Scene"]);
});

test("a kit that did not load names its own magenta boxes; the unmapped ones are the props a loaded kit, or no kit, has no model of", () => {
  // the loaded kit: one node, the bench's
  const node = new THREE.Mesh(new THREE.BoxGeometry(1, 1, 1), new THREE.MeshLambertMaterial());
  node.name = "bench_runtime";
  const kitScene = new THREE.Group();
  kitScene.add(node);
  const kits = new Map([["good.glb", { scene: kitScene }]]);
  const failed = new Map([["bad.glb", "500 Internal Server Error"]]);
  const prop = (id, kind, asset, kit) => ({ id, kind, asset, kit, position: [0, 0, 0], yaw: 0, scale: 1 });
  const dl = parseDrawList({
    ...FLAT,
    props: [
      prop("a", "bench", "bench", "good.glb"),
      prop("b", "bucket", "bucket", "good.glb"),
      prop("c", "barn", "barn-old", "bad.glb"),
      prop("d", "crate", "crate", "bad.glb"),
      prop("e", "barn", "barn-new", "bad.glb"),
      prop("f", "shed", "shed", "absent.glb"),
      prop("g", "kiosk", null, null),
    ],
    style: { shapes: { crate: { box: [1, 1, 1] } } },
  });
  const built = buildScene(THREE, dl, kits, failed);
  assert.equal(built.info.props, 7);
  // the kit file the version lacks still counts as unmapped (the brief's rule); the failed kit's crate is its style's
  // plain shape
  assert.deepEqual(built.info.unmapped, ["bucket", "shed", "kiosk"]);
  assert.deepEqual(built.info.failed, [{ kit: "bad.glb", error: "500 Internal Server Error", kinds: ["barn", "barn"] }]);
  // with no kit failed, every magenta box is unmapped
  const plain = buildScene(THREE, dl, kits);
  assert.deepEqual(plain.info.unmapped, ["bucket", "barn", "barn", "shed", "kiosk"]);
  assert.deepEqual(plain.info.failed, []);
  built.dispose();
  plain.dispose();
});

test("a scene's style: the draw list's own wins per kind over the machine's, per id for cameras and layers, its tilts whole; none is no style", () => {
  const machine = {
    shapes: { crate: { box: [1, 1, 1] }, drum: { cylinder: [0.3, 0.3, 1] } },
    nodes: { a: "b" },
    turns: { log: 90 },
    tilts: ["fence"],
    cameras: [{ id: "gate", label: "Gate" }, { id: "side", label: "Side" }],
    layers: [{ id: "pins", label: "Pins", overlays: "pin" }],
  };
  const own = { shapes: { crate: { box: [2, 2, 2] } }, turns: { pole: 45 }, cameras: [{ id: "far", label: "Far" }, { id: "gate", label: "The gate" }], layers: [{ id: "pins", label: "Markers", overlays: "pin" }] };
  assert.deepEqual(mergeStyles(machine, own), {
    shapes: { crate: { box: [2, 2, 2] }, drum: { cylinder: [0.3, 0.3, 1] } },
    nodes: { a: "b" },
    turns: { log: 90, pole: 45 },
    tilts: ["fence"],
    cameras: [{ id: "gate", label: "The gate" }, { id: "side", label: "Side" }, { id: "far", label: "Far" }],
    layers: [{ id: "pins", label: "Markers", overlays: "pin" }],
  });
  assert.deepEqual(mergeStyles({}, undefined, "no style", [1]), { shapes: {}, nodes: {}, turns: {}, tilts: [], cameras: [], layers: [] });
  assert.equal(turnOf({ style: machine }, "log"), Math.PI / 2);
  assert.equal(turnOf({ style: machine }, "pole"), 0);
  assert.equal(turnOf({}, "log"), 0);
  assert.equal(colourOf("#806040"), 0x806040);
  assert.equal(colourOf("red"), 0x9a9a9a);
});

test("a style's shapes stand on their origin; a kind that leans turns by its tilt after its yaw, any other by its yaw", () => {
  const box = (geometry) => {
    geometry.computeBoundingBox();
    const { min, max } = geometry.boundingBox;
    return [min.x, min.y, min.z, max.x, max.y, max.z].map((v) => Math.round(v * 1000) / 1000);
  };
  assert.deepEqual(box(shapeGeometry(THREE, { box: [1, 2, 3] })), [-0.5, 0, -1.5, 0.5, 2, 1.5]);
  assert.deepEqual(box(shapeGeometry(THREE, { cylinder: [0.35, 0.45, 1.8], segments: 8 })).slice(1, 5), [0, -0.45, 0.45, 1.8]);
  assert.deepEqual(box(shapeGeometry(THREE, { cylinder: [0.7, 0.7, 1.2], segments: 20, axis: "x" })), [-0.6, 0, -0.7, 0.6, 1.4, 0.7]);
  assert.deepEqual(box(shapeGeometry(THREE, { cylinder: [0.5, 0.5, 2], axis: "z" })), [-0.5, 0, -1, 0.5, 1, 1]);
  assert.equal(shapeGeometry(THREE, { box: [1, 1] }), null);
  assert.equal(shapeGeometry(THREE, { sphere: 1 }), null);

  const dl = { style: { tilts: ["fence"] } };
  const leaning = propRotation(THREE, dl, { kind: "fence", yaw: 0.5, tilt: 0.2 });
  assert.ok(leaning.equals(new THREE.Quaternion().setFromEuler(new THREE.Euler(0, 0.5, 0.2, "YZX"))));
  const upright = propRotation(THREE, dl, { kind: "post", yaw: 0.5, tilt: 0.2 });
  assert.ok(upright.equals(new THREE.Quaternion().setFromEuler(new THREE.Euler(0, 0.5, 0))));
  assert.ok(propRotation(THREE, dl, { kind: "fence", yaw: 1, quat: [0, 0, 0, 1] }).equals(new THREE.Quaternion()));
});
