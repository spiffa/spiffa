// A scene's draw list as Spiffa's own three.js content (ui-spec.md section 19): the first scene viewer's drawing
// made into a module. The terrain from the file's heights and colours, its water
// shapes, the path's direction as arrows from its own order (on a scene with a path), and its props: each kit node one InstancedMesh per
// primitive (a prop's fit, its collider's turn, and its style's turn and tilt are its instance matrix), the plain
// shapes of the scene's style (style.js) for kinds no kit has, and a magenta box for any other (unmapped). Its lights are the scene's
// own on Spiffa's renderer, in place of Spiffa's neutral light. The 3D content's colours are scene data, named here, not
// UI colours (ui-spec.md section 19, "The canvas").
import { pathAt } from "./drawlist.js";
import { colourOf, propRotation, shapeGeometry, styleOf, turnOf } from "./style.js";

// the scene's light: a hemisphere light, the sun, and the background
const SKY = 0xe9efcf;
const GROUND_LIGHT = 0x48553d;
const HEMISPHERE = 2.2;
const SUN_COLOUR = 0xfff4dc;
const SUN = 2.4;
const SUN_AT = [-60, 90, -40];
export const BACKGROUND = 0xcdd8d2;
// water, the arrows and the magenta box
const WATER = 0x4f7f95;
const WATER_OPACITY = 0.85;
const ARROW = 0xe0261b;
const UNMAPPED = 0xff00ff;
// the arrows' middles, metres from each end of the path, and their sizes (the end's smaller)
const ARROW_IN = 8;
const ARROW_SIZES = [1, 0.6];

// the terrain's geometry of a draw list (positions, its index), one for each draw list so the pick proxy (pick.js)
// shares the drawn terrain's
const terrains = new WeakMap();
export function terrainGeometry(THREE, dl) {
  if (terrains.has(dl)) return terrains.get(dl);
  const { n, size, heights } = dl;
  const positions = new Float32Array(n * n * 3);
  for (let ix = 0; ix < n; ix++) {
    for (let iz = 0; iz < n; iz++) {
      const i = ix * n + iz;
      positions.set([(ix / (n - 1) - 0.5) * size, heights[i], (iz / (n - 1) - 0.5) * size], i * 3);
    }
  }
  const index = [];
  for (let ix = 0; ix < n - 1; ix++) {
    for (let iz = 0; iz < n - 1; iz++) {
      const a = ix * n + iz;
      const b = a + n;
      index.push(a, a + 1, b, b, a + 1, b + 1);
    }
  }
  const geometry = new THREE.BufferGeometry();
  geometry.setAttribute("position", new THREE.BufferAttribute(positions, 3));
  geometry.setIndex(index);
  terrains.set(dl, geometry);
  return geometry;
}

// a water feature's shape: the game's own wobbly shoreline when the file carries it, an oval otherwise
function waterMesh(THREE, w, material) {
  const geometry = w.outline ? new THREE.ShapeGeometry(new THREE.Shape(w.outline.map(([x, z]) => new THREE.Vector2(x, -z)))) : new THREE.CircleGeometry(1, 40);
  const mesh = new THREE.Mesh(geometry, material);
  mesh.rotation.x = -Math.PI / 2;
  if (!w.outline) mesh.scale.set(w.radius[0], w.radius[1], 1);
  mesh.position.set(w.center[0], w.center[1] + 0.02, w.center[2]);
  return mesh;
}

// an arrow along the path, `along` metres from its start, pointing the way it runs, its middle there
function arrowMesh(THREE, dl, along, scale, material) {
  const { point, dx, dz } = pathAt(dl, along);
  const [w, hw, len, head] = [1.4, 3.6, 9, 5].map((v) => v * scale);
  const shape = new THREE.Shape();
  shape.moveTo(-w, 0);
  shape.lineTo(w, 0);
  shape.lineTo(w, len);
  shape.lineTo(hw, len);
  shape.lineTo(0, len + head);
  shape.lineTo(-hw, len);
  shape.lineTo(-w, len);
  shape.closePath();
  const mesh = new THREE.Mesh(new THREE.ShapeGeometry(shape).translate(0, -(len + head) / 2, 0), material);
  mesh.renderOrder = 10;
  mesh.rotation.order = "YXZ";
  mesh.rotation.set(Math.PI / 2, Math.atan2(dx, dz), 0);
  mesh.position.set(point[0], point[1] + 0.4, point[2]);
  return mesh;
}

// The kit node of a prop's asset, looked up as the old viewer did: `<asset>_runtime`, the bare name, the other name
// the scene's style gives the asset (style.js nodes), then `<asset>001` and `<asset>.001` (glTF names lose their dot
// in three)
function kitNode(kits, { kit, asset }, nodes) {
  const scene = kit && asset ? kits.get(kit)?.scene : null;
  if (!scene) return null;
  for (const name of [`${asset}_runtime`, asset, nodes[asset], `${asset}001`, `${asset}.001`]) {
    const node = name && scene.getObjectByName(name);
    if (node) return node;
  }
  return null;
}

// a shape drawn for props: its meshes ({geometry, material, rel: their matrix in the node's own frame, the node's own
// transform left out as the old viewer reset it}) and their box in that frame
function shapeOf(THREE, root) {
  root.updateWorldMatrix(true, true);
  const into = new THREE.Matrix4().copy(root.matrixWorld).invert();
  const meshes = [];
  const box = new THREE.Box3();
  root.traverse((o) => {
    if (!o.isMesh) return;
    const rel = new THREE.Matrix4().multiplyMatrices(into, o.matrixWorld);
    if (!o.geometry.boundingBox) o.geometry.computeBoundingBox();
    box.union(o.geometry.boundingBox.clone().applyMatrix4(rel));
    meshes.push({ geometry: o.geometry, material: o.material, rel });
  });
  return { meshes, box };
}

// the magenta box (centred on its origin, as the old viewer's), and the plain shapes of the scene's style by kind, each
// standing on its origin (style.js shapeGeometry; a shape it cannot read is left out, so its props are magenta boxes)
const UNMAPPED_KEY = "\0unmapped";
function plainShapes(THREE, shapes) {
  const mesh = (geometry, colour) => new THREE.Mesh(geometry, new THREE.MeshLambertMaterial({ color: colour }));
  const plain = new Map([[UNMAPPED_KEY, mesh(new THREE.BoxGeometry(0.4, 0.4, 0.4), UNMAPPED)]]);
  for (const [kind, spec] of Object.entries(shapes)) {
    const geometry = shapeGeometry(THREE, spec);
    if (geometry) plain.set(kind, mesh(geometry, colourOf(spec.colour)));
  }
  return plain;
}

// A prop's matrix of its shape's frame, as the old viewer placed its clone: a fitted prop's shape stretched to its
// collider's size (fit, half sizes), its bottom on the ground and its middle over its place, else sized by its scale;
// turned by its kind's turn in the scene's style; then at its place, turned by its collider's rotation, or its yaw
// and, for a kind that leans, its tilt (style.js propRotation). `move` ([dx, dy, dz] metres) and `turn` (degrees about
// up) are an override's (setPropOverride).
function propMatrix(THREE, dl, p, box, { move = [0, 0, 0], turn = 0 } = {}) {
  const view = new THREE.Matrix4();
  const quarter = new THREE.Quaternion().setFromAxisAngle(new THREE.Vector3(0, 1, 0), turnOf(dl, p.kind));
  if (p.fit) {
    const size = box.getSize(new THREE.Vector3());
    const scale = new THREE.Vector3(...p.fit.map((half, i) => (size.getComponent(i) > 0 ? (half * 2) / size.getComponent(i) : 1)));
    const centre = box.getCenter(new THREE.Vector3()).multiply(scale);
    view.compose(new THREE.Vector3(-centre.x, -box.min.y * scale.y, -centre.z), quarter, scale);
  } else {
    const s = p.scale ?? 1;
    view.compose(new THREE.Vector3(), quarter, new THREE.Vector3(s, s, s));
  }
  const turned = propRotation(THREE, dl, p);
  turned.premultiply(new THREE.Quaternion().setFromAxisAngle(new THREE.Vector3(0, 1, 0), (turn * Math.PI) / 180));
  const at = new THREE.Vector3(...p.position).add(new THREE.Vector3(...move));
  return new THREE.Matrix4().compose(at, turned, new THREE.Vector3(1, 1, 1)).multiply(view);
}

// buildScene(THREE, dl, kits, failed) → {group, info: {props, unmapped, failed}, setPropOverride(id, patch), dispose()}:
// the scene of draw list `dl` in `THREE` (Spiffa's own three), its props drawn from `kits` (a Map of a kit's file name, as
// props[].kit names it, to its GLTF); `failed` (a Map of such a name to the words of why that kit did not load) names
// the kits that were there but did not load. info.props counts the props, info.unmapped is the kind of each prop drawn
// as a magenta box (no kit node, its kit file missing, and no plain shape in the scene's style) whose kit did not fail, and
// info.failed is each failed kit as {kit, error, kinds}, kinds the kind of each of its props drawn as a magenta box.
// setPropOverride(id, {move: [dx, dy, dz], yaw} or null) moves the prop by move (metres) and turns it by yaw (degrees
// about up) from where the file has it, or puts it back. dispose() frees what the scene made; the kits' own geometry and
// materials stay theirs.
export function buildScene(THREE, dl, kits, failed = new Map()) {
  const group = new THREE.Group();
  group.name = "spiffa-scene";
  const made = { geometries: [], materials: [] };
  const own = (mesh) => {
    made.geometries.push(mesh.geometry);
    made.materials.push(mesh.material);
    return mesh;
  };

  group.add(new THREE.HemisphereLight(SKY, GROUND_LIGHT, HEMISPHERE));
  const sun = new THREE.DirectionalLight(SUN_COLOUR, SUN);
  sun.position.set(...SUN_AT);
  group.add(sun);

  const geometry = terrainGeometry(THREE, dl);
  if (dl.colors?.length === dl.n * dl.n * 3) geometry.setAttribute("color", new THREE.Float32BufferAttribute(dl.colors, 3));
  geometry.computeVertexNormals();
  const terrain = own(new THREE.Mesh(geometry, new THREE.MeshLambertMaterial({ vertexColors: Boolean(geometry.attributes.color) })));
  terrain.name = "terrain";
  group.add(terrain);

  // water and the arrows share a material each
  const water = new THREE.MeshLambertMaterial({ color: WATER, transparent: true, opacity: WATER_OPACITY });
  const arrow = new THREE.MeshBasicMaterial({ color: ARROW, depthTest: false, side: THREE.DoubleSide });
  made.materials.push(water, arrow);
  const length = dl.path ? dl.path.distances[dl.path.distances.length - 1] : 0;
  const shared = [
    ...(dl.water ?? []).map((w) => waterMesh(THREE, w, water)),
    ...(dl.path ? [ARROW_IN, length - ARROW_IN].map((along, i) => arrowMesh(THREE, dl, along, ARROW_SIZES[i], arrow)) : []),
  ];
  for (const mesh of shared) {
    made.geometries.push(mesh.geometry);
    group.add(mesh);
  }

  // each prop's shape: its kit node, else its plain shape in the scene's style, else the magenta box
  const style = styleOf(dl);
  const plain = plainShapes(THREE, style.shapes ?? {});
  for (const mesh of plain.values()) own(mesh);
  const shapes = new Map();
  const shapeOfProp = (p) => {
    const node = kitNode(kits, p, style.nodes ?? {});
    const key = node ? node.uuid : plain.has(p.kind) ? p.kind : UNMAPPED_KEY;
    if (!shapes.has(key)) shapes.set(key, { ...shapeOf(THREE, node ?? plain.get(key)), props: [] });
    return shapes.get(key);
  };
  const unmapped = [];
  const failedKits = new Map([...failed].map(([kit, error]) => [kit, { kit, error, kinds: [] }]));
  for (const p of dl.props ?? []) {
    const shape = shapeOfProp(p);
    if (shape === shapes.get(UNMAPPED_KEY)) (failedKits.get(p.kit)?.kinds ?? unmapped).push(p.kind);
    shape.props.push(p);
  }

  // one InstancedMesh per shape's mesh, an instance per prop; each prop's slots, to rewrite its matrices
  const slots = new Map();
  const instanced = [];
  for (const shape of shapes.values()) {
    const meshes = shape.meshes.map(({ geometry: g, material }) => {
      const mesh = new THREE.InstancedMesh(g, material, shape.props.length);
      group.add(mesh);
      instanced.push(mesh);
      return mesh;
    });
    shape.props.forEach((p, i) => {
      slots.set(p.id, { p, shape, index: i, meshes });
      place(slots.get(p.id));
    });
  }
  function place({ p, shape, index, meshes }, override) {
    const matrix = propMatrix(THREE, dl, p, shape.box, override ?? {});
    meshes.forEach((mesh, k) => {
      mesh.setMatrixAt(index, new THREE.Matrix4().multiplyMatrices(matrix, shape.meshes[k].rel));
      mesh.instanceMatrix.needsUpdate = true;
      // the bounds that cull the instances are made again from their matrices
      mesh.boundingBox = null;
      mesh.boundingSphere = null;
    });
  }

  return {
    group,
    info: { props: dl.props?.length ?? 0, unmapped, failed: [...failedKits.values()] },
    setPropOverride(id, patch) {
      const slot = slots.get(id);
      if (slot) place(slot, patch && { move: patch.move, turn: patch.yaw ?? 0 });
    },
    dispose() {
      for (const mesh of instanced) mesh.dispose();
      for (const g of made.geometries) g.dispose();
      for (const m of made.materials) m.dispose();
    },
  };
}
