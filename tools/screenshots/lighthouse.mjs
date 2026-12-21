// The demo's 3D model: a low-poly lighthouse on a rock in a round of sea, built from three.js primitives with flat
// shading and plain colours, written as a GLB. Three versions, each what the demo's notes asked of the one before:
//   v1  a white tower, a short roof, a wide door
//   v2  red bands, a taller roof with a finial, a rowboat
//   v3  a narrower door with a step
import { join } from "node:path";
import { glb, SPIFFA } from "../../page/tests/harness.mjs";

const THREE = await import(join(SPIFFA, "page/node_modules/three/build/three.module.js"));
const { mergeGeometries } = await import(join(SPIFFA, "page/node_modules/three/examples/jsm/utils/BufferGeometryUtils.js"));

// the colours, sRGB as a painter picks them; glTF wants them linear
const COLOURS = {
  white: "#f1ece2",
  red: "#c4513d",
  navy: "#2c3a56",
  iron: "#3a4049",
  lamp: "#ffd98a",
  rock: "#8b8279",
  stone: "#a59c90",
  grass: "#7ea65a",
  sea: "#4b8fb3",
  wood: "#8a5a3c",
  sail: "#f4efe6",
};
const linear = (hex) => new THREE.Color(hex).toArray().concat(1); // three's Color parses sRGB hex into linear

// a little repeatable noise, so a rebuilt model is the same model
function random(seed) {
  let s = seed >>> 0;
  return () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s / 2 ** 32;
  };
}

// a geometry flat-shaded: every triangle its own corners, so each facet takes one normal
const flat = (g) => {
  const out = g.index ? g.toNonIndexed() : g;
  out.deleteAttribute("uv");
  out.computeVertexNormals();
  return out;
};

// moves every vertex by a small amount, the same for corners that share a place, so the surface stays closed
function jitter(g, amount, seed, keep = () => false) {
  const rnd = random(seed);
  const pos = g.attributes.position;
  const moved = new Map();
  for (let i = 0; i < pos.count; i++) {
    const key = [pos.getX(i), pos.getY(i), pos.getZ(i)].map((v) => v.toFixed(4)).join(",");
    if (!moved.has(key)) moved.set(key, [rnd() - 0.5, rnd() - 0.5, rnd() - 0.5].map((v) => v * amount));
    if (keep(pos.getX(i), pos.getY(i), pos.getZ(i))) continue;
    const [dx, dy, dz] = moved.get(key);
    pos.setXYZ(i, pos.getX(i) + dx, pos.getY(i) + dy, pos.getZ(i) + dz);
  }
  return g;
}

// the tower's radius at height y above its foot
const TOWER = { foot: 0.74, height: 4.0, bottom: 0.9, top: 0.6, sides: 12 };
const radiusAt = (y) => TOWER.bottom + ((TOWER.top - TOWER.bottom) * (y - TOWER.foot)) / TOWER.height;
// a flat face of the 12-sided tower looks down +z: the distance from the axis to it
const apothem = (r) => r * Math.cos(Math.PI / TOWER.sides);

// a band of the tower from y0 to y1
function band(y0, y1) {
  const g = new THREE.CylinderGeometry(radiusAt(y1), radiusAt(y0), y1 - y0, TOWER.sides, 1, true);
  g.rotateY(Math.PI / TOWER.sides);
  g.translate(0, (y0 + y1) / 2, 0);
  return g;
}

function box(w, h, d, x, y, z, rotY = 0) {
  const g = new THREE.BoxGeometry(w, h, d);
  g.rotateY(rotY);
  g.translate(x, y, z);
  return g;
}

function cylinder(rTop, rBottom, h, sides, y, { x = 0, z = 0, open = false, turn = 0 } = {}) {
  const g = new THREE.CylinderGeometry(rTop, rBottom, h, sides, 1, open);
  g.rotateY(turn);
  g.translate(x, y + h / 2, z);
  return g;
}

// the parts of version n: [node name, colour, geometry, emissive?]
function parts(n) {
  const out = [];
  const add = (name, colour, geometries, extra = {}) => out.push({ name, colour, geometry: flat(mergeGeometries(geometries.map(flat))), ...extra });

  // the sea: a 14-sided round, its rim a little rough
  add("sea", "sea", [jitter(cylinder(3.5, 3.6, 0.3, 14, -0.2), 0.12, 7, (x, y) => y > 0.05)]);

  // the rock: an icosahedron squashed and roughened, its top cut flat where the tower stands
  const rock = new THREE.IcosahedronGeometry(2.0, 1);
  rock.scale(1.05, 0.5, 0.95);
  jitter(rock, 0.35, 11);
  const p = rock.attributes.position;
  for (let i = 0; i < p.count; i++) if (p.getY(i) > 0.62) p.setY(i, 0.62);
  rock.translate(0, 0.06, 0);
  const stones = [
    [2.55, 0.05, -1.25, 0.42, 3],
    [-2.35, 0.02, 1.4, 0.34, 5],
    [-1.6, 0.0, -2.35, 0.27, 9],
  ].map(([x, y, z, r, seed]) => {
    const s = jitter(new THREE.DodecahedronGeometry(r, 0), r * 0.3, seed);
    s.scale(1, 0.7, 1);
    s.translate(x, y + r * 0.3, z);
    return s;
  });
  add("rock", "rock", [rock, ...stones]);

  // grass on the plateau
  add("grass", "grass", [jitter(cylinder(1.55, 1.7, 0.12, 9, 0.62), 0.18, 21, (x, y) => y > 0.7)]);

  // the tower: bands, red ones from v2
  const bands = 6;
  const step = TOWER.height / bands;
  const white = [];
  const red = [];
  for (let i = 0; i < bands; i++) {
    const g = band(TOWER.foot + i * step, TOWER.foot + (i + 1) * step);
    (n >= 2 && i % 2 === 1 ? red : white).push(g);
  }
  add("tower", "white", white);
  if (red.length) add("tower_bands", "red", red);

  // the door at the foot, narrower from v3, with a stone step
  const doorWidth = n >= 3 ? 0.42 : 0.62;
  const doorAt = apothem(radiusAt(TOWER.foot + 0.45));
  add("door", "navy", [box(doorWidth, 0.9, 0.12, 0, TOWER.foot + 0.45, doorAt)]);
  if (n >= 3) add("door_step", "stone", [box(0.62, 0.1, 0.3, 0, TOWER.foot + 0.05, doorAt + 0.12)]);

  // windows up the tower, on faces that turn a little
  const windows = [
    [1.75, 0],
    [2.85, (Math.PI * 2 * 2) / TOWER.sides],
    [3.6, -(Math.PI * 2 * 1) / TOWER.sides],
  ].map(([h, turn]) => {
    const y = TOWER.foot + h;
    const g = box(0.2, 0.32, 0.1, 0, y, apothem(radiusAt(y)));
    g.rotateY(turn);
    return g;
  });
  add("windows", "navy", windows);

  // the gallery: a corbel ring, the deck, posts and a rail
  const deck = TOWER.foot + TOWER.height;
  const posts = [];
  for (let i = 0; i < 16; i++) {
    const a = (i / 16) * Math.PI * 2;
    posts.push(box(0.04, 0.36, 0.04, Math.sin(a) * 0.9, deck + 0.12 + 0.18, Math.cos(a) * 0.9, a));
  }
  const rail = new THREE.TorusGeometry(0.9, 0.03, 4, 32);
  rail.rotateX(Math.PI / 2);
  rail.translate(0, deck + 0.48, 0);
  add("gallery", "iron", [cylinder(0.98, TOWER.top, 0.22, 12, deck - 0.1, { turn: Math.PI / 12 }), cylinder(1.0, 1.0, 0.12, 16, deck), ...posts, rail]);

  // the lamp room: a low wall, glowing panes, mullions, a cap
  const room = deck + 0.12;
  const mullions = [];
  for (let i = 0; i < 8; i++) {
    const a = (i / 8) * Math.PI * 2 + Math.PI / 8;
    mullions.push(box(0.05, 0.72, 0.05, Math.sin(a) * 0.48, room + 0.2 + 0.36, Math.cos(a) * 0.48, a));
  }
  add("lamp_room", "iron", [cylinder(0.54, 0.54, 0.2, 8, room, { turn: Math.PI / 8 }), ...mullions, cylinder(0.62, 0.62, 0.07, 8, room + 0.92, { turn: Math.PI / 8 })]);
  add("lamp", "lamp", [cylinder(0.47, 0.47, 0.72, 8, room + 0.2, { turn: Math.PI / 8 })], { emissive: [1.0, 0.62, 0.22] });

  // the roof: short in v1, taller with a finial from v2
  const roofAt = room + 0.99;
  const roofHeight = n >= 2 ? 0.72 : 0.4;
  add("roof", "red", [cylinder(0, 0.68, roofHeight, 8, roofAt, { turn: Math.PI / 8 })]);
  if (n >= 2) {
    const ball = new THREE.IcosahedronGeometry(0.09, 0);
    ball.translate(0, roofAt + roofHeight + 0.2, 0);
    add("finial", "iron", [cylinder(0.025, 0.025, 0.22, 6, roofAt + roofHeight - 0.04), ball]);
  }

  // a rowboat with a sail, from v2
  if (n >= 2) {
    const hull = new THREE.BoxGeometry(0.95, 0.24, 0.4);
    const h = hull.attributes.position;
    for (let i = 0; i < h.count; i++) {
      if (h.getY(i) < 0) h.setXYZ(i, h.getX(i) * 0.72, h.getY(i), h.getZ(i) * 0.5);
      if (h.getX(i) > 0.3) h.setXYZ(i, h.getX(i), h.getY(i), h.getZ(i) * 0.35);
    }
    const sail = new THREE.BufferGeometry();
    sail.setAttribute("position", new THREE.Float32BufferAttribute([0, 0.2, 0, 0, 1.05, 0, 0.42, 0.24, 0, 0, 0.2, 0, 0.42, 0.24, 0, 0, 1.05, 0], 3));
    const place = (g) => {
      g.rotateY(-0.5);
      g.translate(2.55, 0.16, 1.55);
      return g;
    };
    add("boat", "wood", [place(hull), place(cylinder(0.025, 0.025, 1.0, 5, 0.08))]);
    add("sail", "sail", [place(sail)], { doubleSided: true });
  }
  return out;
}

// version n of the lighthouse as GLB bytes
export function lighthouse(n) {
  const list = parts(n);
  const chunks = [];
  let offset = 0;
  const bufferViews = [];
  const accessors = [];
  const view = (array, target) => {
    const bytes = Buffer.from(array.buffer, array.byteOffset, array.byteLength);
    bufferViews.push({ buffer: 0, byteOffset: offset, byteLength: bytes.length, target });
    chunks.push(bytes);
    offset += bytes.length;
    const pad = (4 - (offset % 4)) % 4;
    if (pad) {
      chunks.push(Buffer.alloc(pad));
      offset += pad;
    }
    return bufferViews.length - 1;
  };
  const materials = [];
  const materialOf = new Map();
  const meshes = [];
  const nodes = [];
  for (const part of list) {
    const key = `${part.colour}${part.emissive ? "+glow" : ""}${part.doubleSided ? "+two" : ""}`;
    if (!materialOf.has(key)) {
      const m = { name: part.colour, pbrMetallicRoughness: { baseColorFactor: linear(COLOURS[part.colour]), metallicFactor: part.colour === "iron" ? 0.4 : 0, roughnessFactor: part.colour === "sea" ? 0.45 : 0.85 } };
      if (part.emissive) m.emissiveFactor = part.emissive;
      if (part.doubleSided) m.doubleSided = true;
      materialOf.set(key, materials.length);
      materials.push(m);
    }
    const position = part.geometry.attributes.position.array;
    const normal = part.geometry.attributes.normal.array;
    part.geometry.computeBoundingBox();
    const { min, max } = part.geometry.boundingBox;
    accessors.push({ bufferView: view(new Float32Array(position), 34962), componentType: 5126, count: position.length / 3, type: "VEC3", min: min.toArray(), max: max.toArray() });
    accessors.push({ bufferView: view(new Float32Array(normal), 34962), componentType: 5126, count: normal.length / 3, type: "VEC3" });
    meshes.push({ name: part.name, primitives: [{ attributes: { POSITION: accessors.length - 2, NORMAL: accessors.length - 1 }, material: materialOf.get(key) }] });
    nodes.push({ name: part.name, mesh: meshes.length - 1 });
  }
  const json = {
    asset: { version: "2.0", generator: "spiffa screenshots" },
    scene: 0,
    scenes: [{ name: "lighthouse", nodes: [nodes.length] }],
    nodes: [...nodes, { name: "lighthouse", children: nodes.map((_, i) => i) }],
    meshes,
    materials,
    accessors,
    bufferViews,
    buffers: [{ byteLength: offset }],
  };
  return glb(json, Buffer.concat(chunks));
}
