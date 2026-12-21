// The scene viewer's test asset (scene.smoke.mjs, through harness.mjs startServer's seed): scene-test-straight, a
// straight 100 m path along +z on gently rolling ground, as a scene exporter writes it (spiffa-scene/3). v1 holds the
// draw lists scene:7 and scene:7-rev (the same scene with its path run from its far end) and the kit; v2 was imported
// without its scene:7, and holds the note imported with it, which recorded its point and its path place.
//
// Its three props: p1, a bench (the kit's node `bench_runtime`); p2, a barn fitted to its collider (the node
// `barn-old`, by its bare name); p3, a bucket the kit has no model of, a magenta box. Its overlays: the lookout's
// ring, the depot's, a spot's label and a start's ring; its layers: a path, a plot and a mud stretch. Its own style
// (STYLE_OWN) defines its overview of the barn, the gate and the far end, and its layers.
//
// Besides, for the viewer host's fixes the smoke test checks too: the model `crate` (derive's box.glb), and the image
// `crate-concept`, whose v1 was imported without its picture.
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { SPIFFA, fixtures, run } from "../harness.mjs";

export const SLUG = "scene-test-straight";
export const MODEL = "crate";
export const IMAGE = "crate-concept";
export const NAME = "Test straight";
export const NOT_FOUND = "not found when it was imported";
export const NOTE = "The bank here should be lower.";
// the scene's size, grid and path width (metres), its path's ends (z) and the lookout's place
export const SIZE = 120;
const N = 25;
export const WIDTH = 4;
const PATH_Z = [-50, 50];
export const LOOKOUT = [6, 0, 10];
// the kit's file name, as the props name it, and its nodes
export const KIT = "test-kit.glb";
// the handle of the scene's project, when it is in one (writeSceneSpec's project)
export const PROJECT = "scene-test";

// the draw list's own style (style.js): its cameras, after Spiffa's map and overview (cameras.js): the overview again, of
// the barn; the gate, at eye height 8 m behind the path's start looking 20 m along it at 1.2 m; the far end, the same
// from past the path's end. Its layers: the lookout's ring, the depot's, the spots' labels, the starts' rings, the
// paths' bands, the plots' rectangles with their use, on while the address names no layers, the streams' bands (none
// here) and the path's stretches with their kind.
export const STYLE_OWN = {
  cameras: [
    { id: "overview", label: "Overview", look: [{ kinds: ["barn"] }, { path: "middle" }], from: { look: true, offset: [60, 45, -60] } },
    { id: "gate", label: "Gate", look: { path: "start", by: 20, up: 1.2 }, from: { path: "start", along: -8, ground: 1.6 } },
    { id: "far", label: "Far end", look: { path: "end", by: -20, up: 1.2 }, from: { path: "end", along: 8, ground: 1.6 } },
  ],
  layers: [
    { id: "lookout", label: "Lookout", overlays: "lookout" },
    { id: "depot", label: "Depot", overlays: "depot" },
    { id: "spots", label: "Spots", overlays: "spot" },
    { id: "starts", label: "Starts", overlays: "start" },
    { id: "paths", label: "Paths", field: "layers.paths", shape: "band", width: "width" },
    { id: "plots", label: "Plots", field: "layers.plots", shape: "rectangle", text: "use", on: true },
    { id: "streams", label: "Streams", field: "layers.streams", shape: "band", halfWidths: "halfWidths" },
    { id: "stretches", label: "Stretches", field: "layers.stretches", shape: "stretch", text: "kind" },
  ],
};

// the ground: gently rolling, level along the path's centre line (x = 0), so the path lies on it
const ground = (x, z) => Math.round(0.8 * Math.sin(x / 12) * Math.cos(z / 18) * 1000) / 1000;
// the ground's colours (linear RGB): gravel on the path, grass round it
const GRAVEL = [0.42, 0.38, 0.33];
const GRASS = [0.2, 0.33, 0.12];

function terrain() {
  const heights = [];
  const colors = [];
  for (let ix = 0; ix < N; ix++) {
    for (let iz = 0; iz < N; iz++) {
      const x = (ix / (N - 1) - 0.5) * SIZE;
      const z = (iz / (N - 1) - 0.5) * SIZE;
      heights.push(ground(x, z));
      const tint = 0.85 + 0.15 * Math.sin(x / 9 + z / 13);
      colors.push(...(Math.abs(x) < WIDTH / 2 ? GRAVEL : GRASS.map((c) => Math.round(c * tint * 1000) / 1000)));
    }
  }
  return { heights, colors };
}

// a prop as the exporter writes it
const prop = (id, kind, asset, kit, [x, z], { yaw = 0, fit = null } = {}) => ({
  id,
  kind,
  asset,
  kit,
  position: [x, ground(x, z), z],
  yaw,
  scale: 1,
  tilt: 0,
  fit,
  quat: null,
});

// the draw list of seed 7, its path run from z -50 to 50, or `reversed` from 50 to -50; a later state of the generator
// has its path `shift` metres along x, on the same ground, and leaves out the props of `gone` (their ids)
function drawList(reversed, { shift = 0, gone = [] } = {}) {
  const ends = reversed ? [...PATH_Z].reverse() : PATH_Z;
  const points = [0, 1, 2, 3, 4].map((i) => [shift, 0, ends[0] + ((ends[1] - ends[0]) * i) / 4]);
  const { heights, colors } = terrain();
  return {
    format: "spiffa-scene/3",
    scene: "test-straight",
    seed: 7,
    path: { points, distances: [0, 25, 50, 75, 100], width: WIDTH },
    size: SIZE,
    n: N,
    heights,
    colors,
    water: [{ id: "pond-1", kind: "pond", center: [-30, -0.3, 30], radius: [7, 5], depth: 1 }],
    props: [
      prop("p1", "bench", "bench", KIT, [10, 20], { yaw: 0.5 }),
      prop("p2", "barn", "barn-old", KIT, [-18, -10], { yaw: 0.3, fit: [3, 2.5, 4] }),
      prop("p3", "bucket", null, null, [3, 5]),
    ].filter((p) => !gone.includes(p.id)),
    request: { seed: 7, kind: "test-straight", reversed },
    marks: { poi: 50, lookout: LOOKOUT, depot: [-8, 0, 40], spots: [{ id: "spot", position: [-25, 0, 0] }] },
    layers: {
      paths: [{ points: [[2, 0, -20], [20, 0, -30], [35, 0, -32]], width: 3 }],
      plots: [{ center: [30, 0, 10], size: [24, 30], yaw: 0, use: "hay" }],
      streams: [],
      stretches: [{ kind: "mud", start: 30, end: 45, fade: 2 }],
    },
    overlays: [
      { kind: "ring", role: "lookout", points: [LOOKOUT], radius: 2, label: "Lookout" },
      { kind: "ring", role: "depot", points: [[-8, 0, 40]], radius: 3 },
      { kind: "label", role: "spot", points: [[-25, 0, 0]], label: "Spot" },
      { kind: "ring", role: "start", points: [[0, 0, ends[0] + 5 * Math.sign(ends[1] - ends[0])]], radius: 1 },
    ],
    style: STYLE_OWN,
  };
}

// the kit: two boxes standing on their origin, the bench's node named `<asset>_runtime`, which the viewer tries first
async function kitGlb() {
  const require = createRequire(join(SPIFFA, "derive", "package.json"));
  const { Document, NodeIO } = require("@gltf-transform/core");
  const doc = new Document();
  const buffer = doc.createBuffer();
  // a box from (-w/2, 0, -d/2) to (w/2, h, d/2): 8 corners, 12 triangles
  const box = (name, [w, h, d], colour) => {
    const corners = [];
    for (const x of [-w / 2, w / 2]) for (const y of [0, h]) for (const z of [-d / 2, d / 2]) corners.push(x, y, z);
    const faces = [0, 1, 3, 0, 3, 2, 4, 6, 7, 4, 7, 5, 0, 4, 5, 0, 5, 1, 2, 3, 7, 2, 7, 6, 0, 2, 6, 0, 6, 4, 1, 5, 7, 1, 7, 3];
    const position = doc.createAccessor().setType("VEC3").setArray(new Float32Array(corners)).setBuffer(buffer);
    const indices = doc.createAccessor().setType("SCALAR").setArray(new Uint16Array(faces)).setBuffer(buffer);
    const material = doc.createMaterial(name).setBaseColorFactor([...colour, 1]).setRoughnessFactor(1).setMetallicFactor(0);
    const primitive = doc.createPrimitive().setAttribute("POSITION", position).setIndices(indices).setMaterial(material);
    return doc.createNode(name).setMesh(doc.createMesh(name).addPrimitive(primitive));
  };
  const scene = doc.createScene("kit");
  scene.addChild(box("bench_runtime", [1.2, 1.2, 1.6], [0.85, 0.72, 0.35]));
  scene.addChild(box("barn-old", [1, 1, 1], [0.6, 0.15, 0.12]));
  doc.getRoot().setDefaultScene(scene);
  return new NodeIO().writeBinary(doc);
}

// The scene's own files written into dir: its draw lists scene-7.json and scene-7-rev.json, and its kit (KIT). The
// server's scene pictures are drawn from them too (internal/service's TestSceneShotCaptures).
export async function writeSceneFiles(dir) {
  writeFileSync(join(dir, "scene-7.json"), JSON.stringify(drawList(false)));
  writeFileSync(join(dir, "scene-7-rev.json"), JSON.stringify(drawList(true)));
  writeFileSync(join(dir, KIT), await kitGlb());
}

// The files of a later version of the scene (scene-notes.smoke.mjs publishes it): seed 7's draw list with its path
// 1 m to the left (+x) and without p1, written into `dir` with the kit; answers {drawList, kit}, their paths.
export async function writeMovedScene(dir) {
  const files = { drawList: join(dir, "scene-7-moved.json"), kit: join(dir, KIT) };
  writeFileSync(files.drawList, JSON.stringify(drawList(false, { shift: 1, gone: ["p1"] })));
  writeFileSync(files.kit, await kitGlb());
  return files;
}

// The seeder's spec and the files it names, in a folder of their own removed when the run ends; answers the spec's
// path.
// The seeder's spec of the test assets, in a folder of their own: answers its path. With `project` ({style, profiles}),
// the assets are in the project PROJECT, a repository in that folder whose committed spiffa.json allows the scene style
// `town`, the text `style`, and the render profiles `profiles` (spiffa.json's), each folder the path a profile names;
// the seeder stores those settings as the owner's allow does, so the server, reading the same at HEAD, asks nothing.
export async function writeSceneSpec(project = null) {
  const dir = mkdtempSync(join(tmpdir(), "spiffa-scene-spec-"));
  process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
  await writeSceneFiles(dir);
  copyFileSync(join(fixtures(), "box.glb"), join(dir, "box.glb"));
  // the note as an import recorded it: its point, its path place and the camera it was made at, named by an id this
  // scene's data does not define
  const anchor = {
    kind: "scene",
    shape: "point",
    point: [-15.9, -0.2, 13.5],
    target: { kind: "ground" },
    path: { along: 63.5, side: "right", fromEdge: 4.9 },
    camera: { name: "gone", projection: "perspective", position: [-40, 30, -20], target: [-15.9, -0.2, 13.5], fov: 50 },
  };
  const versions = [
    {
      files: [
        { role: "scene:7", name: `${SLUG}-7.scene.json`, path: "scene-7.json" },
        { role: "scene:7-rev", name: `${SLUG}-7-rev.scene.json`, path: "scene-7-rev.json" },
        { role: "kit", path: KIT },
      ],
    },
    {
      source: { tool: "viewer-import" },
      files: [{ role: "scene:7", name: `${SLUG}-7.scene.json`, missing: NOT_FOUND }],
      threads: [{ body: NOTE, anchor, fileRole: "scene:7", imported: true }],
    },
  ];
  const spec = join(dir, "spec.json");
  // without a project the scene is in none
  const projects = project ? [sceneProject(join(dir, "project"), project)] : [];
  const id = projects[0]?.id ?? "";
  const assets = [
    { slug: SLUG, kind: "scene", name: NAME, project: id, versions },
    { slug: MODEL, kind: "model", name: "Crate", project: id, versions: [{ files: [{ role: "model", path: "box.glb" }] }] },
    { slug: IMAGE, kind: "image", name: "Crate concept", project: id, versions: [{ source: { tool: "viewer-import" }, files: [{ role: "image", name: "concept.png", missing: NOT_FOUND }] }] },
  ];
  writeFileSync(spec, JSON.stringify({ projects, assets }));
  return spec;
}

// The project PROJECT in a new repository at `main`, its spiffa.json and the style file committed, as the seeder's spec
// names it: its id (git's common folder), its main checkout and its settings, the snapshot of what is committed.
function sceneProject(main, { style, profiles }) {
  const env = { ...process.env, GIT_AUTHOR_NAME: "Smoke", GIT_AUTHOR_EMAIL: "smoke@example.invalid", GIT_COMMITTER_NAME: "Smoke", GIT_COMMITTER_EMAIL: "smoke@example.invalid" };
  const git = (...args) => run("git", args, { cwd: main, env });
  mkdirSync(main);
  const file = JSON.stringify({ name: PROJECT, sceneStyles: { town: "scene-style.json" }, profiles });
  writeFileSync(join(main, "spiffa.json"), file);
  writeFileSync(join(main, "scene-style.json"), style);
  git("init", "-q", "-b", "main");
  git("add", "spiffa.json", "scene-style.json");
  git("commit", "-q", "-m", "settings");
  const id = git("rev-parse", "--path-format=absolute", "--git-common-dir").trim();
  return { id, main: git("rev-parse", "--show-toplevel").trim(), settings: { file, files: { "scene-style.json": style } } };
}
