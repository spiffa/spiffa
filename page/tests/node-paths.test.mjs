// Node paths through Spiffa's one loader (Global constraints, "Node paths"): only the nodes of the default scene's tree
// (the glTF `scene`, else scene 0) have paths, and ModelInfo lists only the meshes that have one. The scene's root nodes
// are siblings of each other; a node in no scene, or only in another scene, has no path, is never a sibling and is
// not listed. Each holder of a file gets its own copy of the graph as loaded. Each GLB here is made by hand: one
// triangle every mesh shares, in a BIN chunk.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { createModelLoader } from "../src/render/loader.js";
import { resolveNode } from "../src/render/node-paths.js";
import { glb } from "./harness.mjs";

// three's FileLoader reports progress with the browser's ProgressEvent, which node has not
globalThis.ProgressEvent ??= class extends Event {
  constructor(type, init = {}) {
    super(type);
    Object.assign(this, init);
  }
};

// a GLB of json and its BIN chunk, as a data: URL the loader fetches
const glbUrl = (json, bin) => `data:model/gltf-binary;base64,${glb(json, bin).toString("base64")}`;

const TRIANGLE = new Float32Array([0, 0, 0, 1, 0, 0, 0, 1, 0]);

// a glTF of the given nodes and scenes, its meshes: 0 one triangle, 1 two primitives of it
function file(nodes, scenes, scene) {
  const primitive = { attributes: { POSITION: 0 } };
  return glbUrl(
    {
      asset: { version: "2.0" },
      buffers: [{ byteLength: TRIANGLE.byteLength }],
      bufferViews: [{ buffer: 0, byteLength: TRIANGLE.byteLength }],
      accessors: [{ bufferView: 0, componentType: 5126, count: 3, type: "VEC3", min: [0, 0, 0], max: [1, 1, 0] }],
      meshes: [
        { name: "tri", primitives: [primitive] },
        { name: "two", primitives: [primitive, primitive] },
      ],
      nodes,
      scenes,
      ...(scene === undefined ? {} : { scene }),
    },
    new Uint8Array(TRIANGLE.buffer),
  );
}

// a KTX2 loader needs the renderer's texture formats; these files have no textures
const RENDERER = { isWebGPURenderer: true, hasFeature: () => false };

async function load(url) {
  const loader = createModelLoader(RENDERER);
  try {
    const { root, info } = await loader.load(url, "m");
    const stamps = [];
    root.traverse((o) => o.isMesh && stamps.push(o.userData.spiffaNode));
    return { nodes: info.meshes.map((m) => m.node), stamps };
  } finally {
    loader.dispose();
  }
}

// nodes 0-2 as names.glb has them (two siblings named Cube.001, one unnamed), 3 `orphan` in no scene, 4 `elsewhere`
// only in another scene, 5 `Solo` (with a child `Part`, 7) beside an orphan root also named `Solo` (6), and 8 `Many`,
// a mesh of two primitives
const NODES = [
  { name: "Cube.001", mesh: 0 },
  { mesh: 0 },
  { name: "Cube.001", mesh: 0 },
  { name: "orphan", mesh: 0 },
  { name: "elsewhere", mesh: 0 },
  { name: "Solo", mesh: 0, children: [7] },
  { name: "Solo", mesh: 0 },
  { name: "Part", mesh: 0 },
  { name: "Many", mesh: 1 },
];
const LISTED = ["Cube.001#0", "#1", "Cube.001#2", "Solo", "Solo/Part", "Many"];

test("the glTF's scene is the default one: only its tree is listed, and every mesh in it carries its node path", async () => {
  // the default scene is the second, so the other one may finish loading after it
  const { nodes, stamps } = await load(file(NODES, [{ nodes: [4] }, { nodes: [0, 1, 2, 5, 8] }], 1));
  assert.deepEqual(nodes, LISTED);
  // Many's two primitives are two meshes in its Group, each with Many's path
  assert.deepEqual(stamps.sort(), ["#1", "Cube.001#0", "Cube.001#2", "Many", "Many", "Solo", "Solo/Part"]);
});

test("without a scene property scene 0 is the default one", async () => {
  const { nodes, stamps } = await load(file(NODES, [{ nodes: [0, 1, 2, 5, 8] }, { nodes: [4] }]));
  assert.deepEqual(nodes, LISTED);
  assert.ok(stamps.every((s) => s !== undefined));
});

test("a root of the default scene that shares its name only with a root of another scene keeps its plain name", async () => {
  const { nodes } = await load(file(NODES, [{ nodes: [5] }, { nodes: [6, 4] }], 0));
  assert.deepEqual(nodes, ["Solo", "Solo/Part"]);
});

test("a file with no scene loads as an empty model: an empty root, no meshes and no bounds", async () => {
  const loader = createModelLoader(RENDERER);
  try {
    const { root, info } = await loader.load(file(NODES, []), "m");
    assert.equal(root.children.length, 0);
    assert.deepEqual([info.meshes, info.bounds], [[], null]);
  } finally {
    loader.dispose();
  }
});

// ---- The loader's holders

// the mesh of a loaded root that carries node path `path`
const meshAt = (root, path) => {
  let found = null;
  root.traverse((o) => o.isMesh && o.userData.spiffaNode === path && (found = o));
  return found;
};

test("each holder of a file gets its own copy of the graph as loaded: one moved is no other's, and a holder after it starts at rest", async () => {
  const loader = createModelLoader(RENDERER);
  const url = file([{ name: "Solo", mesh: 0 }], [{ nodes: [0] }]);
  const held = [];
  try {
    held.push(await loader.load(url, "a"));
    // Adjust moves a part in the first holder's copy, then a panel opens beside it on the same file
    meshAt(held[0].root, "Solo").position.set(1, 2, 3);
    held.push(await loader.load(url, "b"), await loader.load(url, "c"));
    const [a, b, c] = held.map((h) => meshAt(h.root, "Solo"));
    assert.deepEqual([b.position.toArray(), c.position.toArray()], [[0, 0, 0], [0, 0, 0]]);
    assert.ok(a !== b && b !== c);
    // each copy shares the file's geometry
    assert.ok(a.geometry === b.geometry && b.geometry === c.geometry);
  } finally {
    for (const h of held) h.release();
    loader.dispose();
  }
});

// A parts file's node is the node path it names, as Go's parts.Resolve finds it for the publish check: every case of
// the fixture both are tested against
test("a part's node resolves as the publish check resolves it: every case of testdata/parts/nodes.json", () => {
  const { cases } = JSON.parse(readFileSync(new URL("../../testdata/parts/nodes.json", import.meta.url)));
  assert.ok(cases.some((c) => c.refusal));
  for (const c of cases) {
    if (c.path) assert.equal(resolveNode(c.node, c.paths), c.path, c.case);
    else assert.throws(() => resolveNode(c.node, c.paths), { message: c.refusal }, c.case);
  }
});
