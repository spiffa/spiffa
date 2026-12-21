// A content for the viewer host's smoke test (host.smoke.mjs, through harness-pages/host-harness.jsx): a plane 100 m
// across on the ground (y = 0), drawn by Spiffa's own Three.js in its panel, under a map's camera, its notes' anchors
// {kind: 'scene', point, camera, view} placed at their point, or at their placedAnchor's once they moved, and an
// overlay of one polyline across it in the pin layer. It is the smallest content the host draws (viewer/content.js),
// with no slot, toolbar or cards of its own.
import { createElement, useEffect, useState } from "react";

// the plane's size in metres, and the overlay's line, in world points
export const SIZE = 100;
export const LINE = [
  [-40, 0, -40],
  [0, 0, 10],
  [40, 0, -20],
];
// the bytes the content says it has loaded before it waits (a fraction of its total), as a loader reports them
export const LOADED = { loaded: 512_000, total: 2_048_000 };

// a GLB of the plane: a quad of two triangles, its normal up
function planeGlb() {
  const half = SIZE / 2;
  const positions = new Float32Array([-half, 0, -half, half, 0, -half, half, 0, half, -half, 0, half]);
  const normals = new Float32Array([0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0]);
  const indices = new Uint16Array([0, 2, 1, 0, 3, 2]);
  const bin = new Uint8Array(positions.byteLength + normals.byteLength + indices.byteLength);
  bin.set(new Uint8Array(positions.buffer), 0);
  bin.set(new Uint8Array(normals.buffer), positions.byteLength);
  bin.set(new Uint8Array(indices.buffer), positions.byteLength + normals.byteLength);
  const json = {
    asset: { version: "2.0" },
    scene: 0,
    scenes: [{ nodes: [0] }],
    nodes: [{ name: "plane", mesh: 0 }],
    meshes: [{ name: "plane", primitives: [{ attributes: { POSITION: 0, NORMAL: 1 }, indices: 2, material: 0 }] }],
    materials: [{ pbrMetallicRoughness: { baseColorFactor: [0.55, 0.62, 0.48, 1], metallicFactor: 0, roughnessFactor: 1 } }],
    buffers: [{ byteLength: bin.byteLength }],
    bufferViews: [
      { buffer: 0, byteOffset: 0, byteLength: positions.byteLength, target: 34962 },
      { buffer: 0, byteOffset: positions.byteLength, byteLength: normals.byteLength, target: 34962 },
      { buffer: 0, byteOffset: positions.byteLength + normals.byteLength, byteLength: indices.byteLength, target: 34963 },
    ],
    accessors: [
      { bufferView: 0, componentType: 5126, count: 4, type: "VEC3", min: [-half, 0, -half], max: [half, 0, half] },
      { bufferView: 1, componentType: 5126, count: 4, type: "VEC3" },
      { bufferView: 2, componentType: 5123, count: 6, type: "SCALAR" },
    ],
  };
  const pad = (bytes, fill) => {
    const out = new Uint8Array(Math.ceil(bytes.length / 4) * 4).fill(fill);
    out.set(bytes);
    return out;
  };
  const chunks = [
    [pad(new TextEncoder().encode(JSON.stringify(json)), 0x20), 0x4e4f534a],
    [pad(bin, 0), 0x004e4942],
  ];
  const length = 12 + chunks.reduce((sum, [data]) => sum + 8 + data.length, 0);
  const glb = new Uint8Array(length);
  const view = new DataView(glb.buffer);
  view.setUint32(0, 0x46546c67, true);
  view.setUint32(4, 2, true);
  view.setUint32(8, length, true);
  let at = 12;
  for (const [data, type] of chunks) {
    view.setUint32(at, data.length, true);
    view.setUint32(at + 4, type, true);
    glb.set(data, at + 8);
    at += 8 + data.length;
  }
  return glb;
}

// the overlay: the line through the panel's camera, measured again after each camera it drew
function Overlay({ panelOf, subscribe }) {
  const [points, setPoints] = useState(null);
  useEffect(() => {
    const draw = () => {
      const panel = panelOf();
      if (panel) setPoints(panel.project(LINE).map(({ x, y }) => `${x},${y}`).join(" "));
    };
    draw();
    return subscribe(draw);
  }, [panelOf, subscribe]);
  return points && createElement("polyline", { "data-plane-line": "", points, fill: "none", className: "stroke-accent", strokeWidth: 2 });
}

// the plane as a content; its load says it has LOADED of its bytes, then waits for `hold` before it draws. `rig` is its
// camera's (a map unless given); an orbit's first camera looks down on the plane from the side.
export function planeContent({ hold = Promise.resolve(), rig = { controls: "map" } } = {}) {
  const map = rig.controls === "map";
  return {
    kind: "scene",
    rig,
    urlKeys: [],
    async load(view, source, { signal, onProgress, open }) {
      onProgress(LOADED);
      await hold;
      if (signal.aborted) return null;
      const panel = await open();
      const url = URL.createObjectURL(new Blob([planeGlb()], { type: "model/gltf-binary" }));
      try {
        await panel.setModels([{ id: "plane", url }]);
      } finally {
        URL.revokeObjectURL(url);
      }
      return { bounds: { min: [-SIZE / 2, 0, -SIZE / 2], max: [SIZE / 2, 0, SIZE / 2] } };
    },
    // the map from above, +Z up the screen, the plane and a margin round it
    frame: () =>
      map ? { position: [0, 300, 0], target: [0, 0, 0], fov: 50, projection: "orthographic", height: SIZE * 1.2 } : { position: [0, 30, 60], target: [0, 0, 0], fov: 50 },
    hit(view, x, y) {
      const hit = view.panel.hit(x, y);
      return hit && { point: hit.point };
    },
    describe: ({ point }) => `at ${point[0].toFixed(1)}, ${point[2].toFixed(1)}`,
    pinAnchor: (hit, { camera, view, page }) => ({ kind: "scene", point: hit.point, camera, view: { size: [view.box.clientWidth, view.box.clientHeight] }, ...(page && { page }) }),
    screenshotAnchor: ({ camera, view, image, panels }) => ({
      kind: "scene",
      camera,
      view: { size: [view.box.clientWidth, view.box.clientHeight] },
      screenshot: { image, panels: panels.map(({ view: h, source, label }) => ({ label, asset: source.asset, version: source.version, role: h.role })) },
    }),
    screenshotPin: (hit) => ({ point: hit.point }),
    pinPoint(t, source, { draft }) {
      if (draft) return t.anchor.point;
      if (source.asset !== t.asset) return null;
      return t.placement === "moved" ? t.placedAnchor.point : t.anchor.point;
    },
    media: ({ size }) => ({ toScreen: ([x, y]) => [x * size.width, y * size.height], toMedia: ([x, y]) => [x / size.width, y / size.height], space: "screen" }),
    Overlay,
  };
}
