// The game's LOD choice as a panel asks it (src/render/lod.js): the one measure, the bounding sphere of the version's
// model file as placed, and where along the view ray the choice changes; and a model's levels in a look, the fake
// profile's hooks run on three headless (its frames drawn by a renderer that only notes what each draws), over the
// derive tools' bodies.glb (two levels in one file: body and body_far, with four wheels):
//   node --test page/tests/lod.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import * as THREE from "three/webgpu";
import { BoxGeometry, BufferGeometry, Float32BufferAttribute, Group, Mesh, Points, Sphere, Vector3 } from "three/webgpu";
import { detect } from "../src/render/detect.js";
import { drawLook } from "../src/render/draw.js";
import { createModelLoader } from "../src/render/loader.js";
import { FARTHEST, farAt, keepLevel, levelChooser, levelNodes, lodChange, placedSphere } from "../src/render/lod.js";
import { stampedPaths } from "../src/render/node-paths.js";
import { itemLevels } from "../src/viewer/content/look-files.js";
import * as fake from "./profiles/fake/index.js";
import { fixtures } from "./harness.mjs";

const near = (a, b, what, eps = 1e-6) => assert.ok(Math.abs(a - b) <= eps, `${what}: ${a} is not ${b}`);
const nearAll = (a, b, what, eps = 1e-6) => a.forEach((v, i) => near(v, b[i], `${what}[${i}]`, eps));

// a mesh of the given vertices (a triangle soup), under a root as a loaded file has it
const meshOf = (vertices) => new Mesh(new BufferGeometry().setAttribute("position", new Float32BufferAttribute(vertices.flat(), 3)));
const fileOf = (...children) => new Group().add(...children);

// a lopsided model: a tall thin post with one far corner, whose box is far from a sphere
const POST = [
  [0, 0, 0],
  [0.2, 0, 0],
  [0, 6, 0],
  [0.2, 6, 0.1],
  [3, 0.5, 0],
  [0, 0, 0.3],
];

test("the measure is three's computeBoundingSphere over the model: the centre of its box, the radius out to its farthest vertex", () => {
  const mesh = meshOf(POST);
  const sphere = placedSphere(fileOf(mesh), {});
  mesh.geometry.computeBoundingSphere();
  const three = mesh.geometry.boundingSphere;
  nearAll(sphere.center, three.center.toArray(), "centre");
  near(sphere.radius, three.radius, "radius");
  // more than half the box's largest side, the measure Spiffa used before
  assert.ok(sphere.radius > 6 / 2 + 0.05, `radius ${sphere.radius}`);
});

test("it is taken in world space over every node of the file, with their transforms", () => {
  const left = new Mesh(new BoxGeometry(1, 1, 1));
  left.position.set(-2, 0, 0);
  const right = new Group();
  right.position.set(2, 1, 0);
  right.scale.setScalar(2);
  right.add(new Mesh(new BoxGeometry(1, 1, 1)));
  const sphere = placedSphere(fileOf(left, right), {});
  // the box runs from x -2.5 to 3, y -0.5 to 2, z -1 to 1
  nearAll(sphere.center, [0.25, 0.75, 0], "centre");
  // the farthest vertex is a corner of the right box: (3, 2, ±1)
  near(sphere.radius, Math.hypot(3 - 0.25, 2 - 0.75, 1), "radius");
});

test("it is taken over the model as placed (position, yaw, scale), whatever transform the file's root has now", () => {
  const placement = { position: [10, 0, -4], yaw: 30, scale: 2 };
  const root = fileOf(meshOf(POST));
  const placed = placedSphere(root, placement);
  // the same vertices moved by hand: scaled, turned about +Y, moved
  const turn = (30 * Math.PI) / 180;
  const moved = POST.map(([x, y, z]) => new Vector3(x, y, z).multiplyScalar(2).applyAxisAngle(new Vector3(0, 1, 0), turn).add(new Vector3(10, 0, -4)));
  const want = new Sphere().setFromPoints(moved);
  nearAll(placed.center, want.center.toArray(), "centre", 1e-5);
  near(placed.radius, want.radius, "radius", 1e-5);
  // a root the panel placed and posed already measures the same
  root.position.set(-7, 3, 1);
  root.rotation.set(0.4, 1.1, 0);
  root.scale.setScalar(5);
  const again = placedSphere(root, placement);
  nearAll(again.center, placed.center, "centre", 1e-5);
  near(again.radius, placed.radius, "radius", 1e-5);
});

test("points and lines count, and a file with nothing to bound has no sphere", () => {
  const points = new Points(new BufferGeometry().setAttribute("position", new Float32BufferAttribute([0, 0, 0, 0, 4, 0], 3)));
  const sphere = placedSphere(fileOf(points), {});
  nearAll(sphere.center, [0, 2, 0], "centre");
  near(sphere.radius, 2, "radius");
  assert.equal(placedSphere(new Group(), {}), null);
  assert.equal(placedSphere(fileOf(new Group()), { position: [1, 2, 3] }), null);
});

test("farAt finds where the choice first leaves the one at 1 m, from 1 m out to 1000 m", () => {
  for (const at of [1.25, 2, 9.99, 10, 14.2, 151.6, 512, 513, 999.5]) {
    const choose = (d) => (d < at ? "model" : "lod:far");
    near(farAt(choose), at, `a switch at ${at} m`, 1e-4);
  }
  // the first change, past which the choice may change again
  const three = (d) => (d < 20 ? "model" : d < 80 ? "lod:mid" : "lod:far");
  near(farAt(three), 20, "model to mid", 1e-4);
  assert.equal(FARTHEST, 1000);
});

test("lodChange gives where the choice first leaves the one at 1 m and the role pickLod gives just past it, the file the line names", () => {
  const three = (d) => (d < 20 ? "model" : d < 80 ? "lod:mid" : "lod:far");
  const change = lodChange(three);
  near(change.farAt, 20, "model to mid", 1e-4);
  assert.equal(change.next, "lod:mid");
  // the game's own choice, not the next file in the select's order: a game may choose Far over a building's Mid
  const game = lodChange((d) => (d < 159.57 ? "model" : "lod:far"));
  near(game.farAt, 159.57, "model to far", 1e-4);
  assert.equal(game.next, "lod:far");
  assert.deepEqual(lodChange(() => "model"), { farAt: null, next: null });
});

test("farAt is null when the choice does not change by 1000 m, and it never asks beyond it", () => {
  const asked = [];
  const choose = (d) => {
    asked.push(d);
    return d < 1200 ? "model" : "lod:far";
  };
  assert.equal(farAt(choose), null);
  assert.equal(Math.max(...asked), FARTHEST);
  assert.equal(farAt(() => "model"), null);
});

// ---- Levels in a look

// three's FileLoader reports progress with the browser's ProgressEvent, which node has not
globalThis.ProgressEvent ??= class extends Event {
  constructor(type, init = {}) {
    super(type);
    Object.assign(this, init);
  }
};

const BODIES = "bodies.glb";
const WHEELS = ["wheel_a", "wheel_b", "wheel_c", "wheel_d"];
// bodies.glb's levels as the server answers them: detected (body / body_far), and registered with the wheels in both
const DETECTED = {
  source: "detected",
  levels: [
    { key: "model", file: "model", nodes: ["body"], paths: ["body"] },
    { key: "lod:far", file: "model", nodes: ["body_far"], paths: ["body_far"] },
  ],
};
const REGISTERED = {
  source: "registered",
  levels: [
    { key: "model", file: "model", nodes: ["body", "wheel_*"], paths: ["body", ...WHEELS] },
    { key: "lod:far", file: "model", nodes: ["body_far", "wheel_*"], paths: ["body_far", ...WHEELS], from: 14 },
  ],
};

// bodies.glb loaded through Spiffa's loader, its node paths stamped; a KTX2 loader needs the renderer's texture formats,
// and the file has no textures
async function loadBodies() {
  const url = `data:model/gltf-binary;base64,${readFileSync(join(fixtures(), BODIES)).toString("base64")}`;
  const loader = createModelLoader({ isWebGPURenderer: true, hasFeature: () => false });
  const { root } = await loader.load(url, "bodies");
  return root;
}

// the node paths of the meshes under root that a frame draws: those whose every ancestor up to root is visible
function drawnNodes(root) {
  const paths = new Set();
  root.traverseVisible((o) => o.isMesh && paths.add(o.userData.spiffaNode));
  return [...paths].sort();
}

test("visibility is applied before every frame", async () => {
  const root = await loadBodies();
  const levels = itemLevels(REGISTERED, { model: BODIES });
  const scene = new THREE.Scene().add(root);
  const camera = new THREE.PerspectiveCamera();
  // what each frame the look draws shows of the model, as its renderer is asked to draw it
  const frames = [];
  const renderer = {
    toneMapping: THREE.NoToneMapping,
    outputColorSpace: THREE.SRGBColorSpace,
    xr: { enabled: false },
    getOutputRenderTarget: () => null,
    setOutputRenderTarget() {},
    render: () => frames.push(drawnNodes(root)),
  };
  const entry = { item: { id: "bodies", url: BODIES, levels, level: "lod:far" }, instance: root, original: root };
  // the panel's choice (render/panel.js chooseLevels): the level fixed, its nodes, and what the look is told
  entry.shows = levelNodes(levels, "lod:far", BODIES, stampedPaths(root));
  const s = {
    T: THREE,
    renderer,
    scene,
    camera,
    perspective: camera,
    bounds: { min: [0, 0, 0], max: [0, 0, 0], center: [0, 0, 0], radius: 0 },
    settings: { ...fake.settings, flipNodes: true },
    found: detect(fake).found,
    placed: [entry],
    lodContext: { mode: "level", shown: { bodies: "lod:far" } },
  };
  await drawLook(s);
  // the look set every node visible after its frame
  assert.deepEqual(drawnNodes(root), ["body", "body_far", ...WHEELS]);
  await drawLook(s);
  const far = ["body_far", ...WHEELS];
  assert.deepEqual(frames, [far, far]);
  assert.deepEqual(globalThis.__fakeLod, { mode: "level", shown: { bodies: "lod:far" } });
});

test("game roles are level keys", async () => {
  const root = await loadBodies();
  const levels = itemLevels(DETECTED, { model: BODIES });
  const camera = new THREE.PerspectiveCamera(50);
  const view = { size: { width: 800, height: 600, pixelRatio: 1 }, camera, perspective: camera, orthographic: new THREE.OrthographicCamera() };
  const choose = levelChooser({ mode: "game", levels, pick: detect(fake).found.lod, view, sphere: placedSphere(root, {}) });
  assert.equal(choose(12), "lod:far");
  assert.deepEqual(globalThis.__fakeLods.at(-1).roles, ["model", "lod:far"]);
  assert.equal(choose(4), "model");
  // Auto by the registered levels' from, of the same measure
  const auto = levelChooser({ mode: "auto", levels: itemLevels(REGISTERED, { model: BODIES }), view, sphere: placedSphere(root, {}) });
  assert.deepEqual([auto(13.5), auto(14)], ["model", "lod:far"]);
});

test("a stand of node levels", async () => {
  const root = await loadBodies();
  const levels = itemLevels(REGISTERED, { model: BODIES });
  // each level a copy of the file's graph without the other levels' nodes (render/panel.js stand)
  const stand = levels.map((level) => {
    const copy = root.clone();
    keepLevel(copy, levels, level.key, level.file);
    return { role: level.key, root: copy };
  });
  const made = fake.createStand({ levels: stand, count: 10, seed: 7, height: [6.2, 9.2] });
  const record = globalThis.__fakeStands.at(-1);
  assert.deepEqual(record.levels, ["model", "lod:far"]);
  assert.deepEqual(record.nodes, [
    ["body", ...WHEELS],
    ["body_far", ...WHEELS],
  ]);
  made.dispose();
});
