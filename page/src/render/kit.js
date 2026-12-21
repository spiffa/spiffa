// The kit on any renderer (render-profiles.md, *Spiffa's kit on your renderer*). The kit never draws a second pass
// onto a borrowed canvas and never calls clear() on it; each layer goes into one of:
//   A. the overlay over the canvas (pins, labels, the Adjust gizmo: the viewer's, src/viewer/);
//   B. override views, here: Spiffa's original graph in kit materials on Spiffa's own renderer, on a canvas of Spiffa's own
//      in the panel's place, while the look draws nothing;
//   C. layers in the look's own render call, here: extra meshes in a kit Group beside the model roots, added before the
//      frame and taken out after it (withState puts the Group's children back), drawn by the same single render or
//      renderFrame call; and sections: on a WebGPURenderer the models and the kit Group are ClippingGroups whose planes
//      a section sets for the frame, on a classic WebGLRenderer the materials' planes, with back-face caps in the kit
//      Group;
//   D. readback into a target of Spiffa's own (readback.js).
// Kit state lives on a graph only inside one frame's or one capture's section, so a settings change, which runs between
// them, always meets the materials prepareModel left.
// Hits need no profile and no renderer: a raycast of Spiffa's original graph on the CPU, with three-mesh-bvh.
import { MeshBVH } from "three-mesh-bvh";
import {
  Color,
  Matrix3,
  Matrix4,
  MeshBasicMaterial,
  MeshMatcapMaterial,
  MeshNormalMaterial,
  MeshStandardMaterial,
  NoToneMapping,
  OrthographicCamera,
  PerspectiveCamera,
  Plane,
  Raycaster,
  SRGBColorSpace,
  Triangle,
  Vector2,
  Vector3,
} from "three/webgpu";
import { SPIFFA_THREE, NEUTRAL_INTENSITY, spiffaRenderer } from "./defaults.js";
import { neutralEnvironment } from "./neutral-env.js";
import { matcapTexture, uvCheckerTexture } from "./textures.js";

// The kit's 3D material constants: numbers, not UI colours (ui-spec, "3D viewer"). Clay is the old 3D pages' #bab6ae.
const CLAY_SRGB = [0.73, 0.71, 0.68];
const CLAY = { color: new Color().setRGB(...CLAY_SRGB, SRGBColorSpace), roughness: 0.85 };
const WIRE = 0x8c8c8c;
const WIRE_OVER = { color: WIRE, opacity: 0.7 };
const GHOST = { color: 0x4f8cff, opacity: 0.6 };
// the caps' flat colour, a pink-magenta that no fixture and no clay has, and that art rarely uses (red is common on
// walls and clothing, so a red cap would read as the wall it cuts)
const CAP = 0xe0389f;

// ---- B. Override views

// the override views by the name setOverride takes (constants.js)
export { OVERRIDES } from "./constants.js";

// the kit's materials, classic ones from Spiffa's three, one of each kind for the page, made when first needed
const kitMaterials = new Map();
const kitMaterial = (kind, make) => {
  if (!kitMaterials.has(kind)) kitMaterials.set(kind, make());
  return kitMaterials.get(kind);
};
const clay = () => kitMaterial("clay", () => new MeshStandardMaterial(CLAY));

// the material a mesh wears in an override view; one without the attribute the view shows (uv, COLOR_0) wears clay
function overrideMaterial(kind, { attributes }) {
  if (kind === "wireframe") return kitMaterial(kind, () => new MeshBasicMaterial({ color: WIRE, wireframe: true }));
  if (kind === "normals") return kitMaterial(kind, () => new MeshNormalMaterial());
  if (kind === "matcap") return kitMaterial(kind, () => new MeshMatcapMaterial({ matcap: matcapTexture() }));
  if (kind === "uv-checker" && attributes.uv) return kitMaterial(kind, () => new MeshBasicMaterial({ map: uvCheckerTexture() }));
  if (kind === "vertex-colors" && attributes.color) return kitMaterial(kind, () => new MeshBasicMaterial({ vertexColors: true }));
  return clay();
}

// unlit: the model's own colours with no light, a MeshBasicMaterial made once for each of its materials, with its
// colour map, colour, vertex colours and how it is see-through; its map is the model's own texture, which then uploads
// to Spiffa's device too
const unlitOf = new WeakMap();
function unlit(material) {
  if (!material) return material;
  if (!unlitOf.has(material)) {
    const { map, color, vertexColors, transparent, opacity, alphaTest, side } = material;
    unlitOf.set(material, new MeshBasicMaterial({ map: map ?? null, color: color ?? 0xffffff, vertexColors, transparent, opacity, alphaTest, side }));
  }
  return unlitOf.get(material);
}

// each mesh's own material while it wears a kit one
const own = new WeakMap();

// wear(roots, kind) puts the override view's material on each mesh under roots, one mesh at a time (never
// scene.overrideMaterial, so skinning and morphs stay lined up), and answers what puts each mesh's own back exactly
function wear(roots, kind) {
  const meshes = [];
  for (const root of roots) root.traverse((o) => o.isMesh && meshes.push(o));
  for (const mesh of meshes) {
    own.set(mesh, mesh.material);
    if (kind === "unlit") mesh.material = Array.isArray(mesh.material) ? mesh.material.map(unlit) : unlit(mesh.material);
    else mesh.material = overrideMaterial(kind, mesh.geometry);
  }
  return () => {
    for (const mesh of meshes) {
      mesh.material = own.get(mesh);
      own.delete(mesh);
    }
  };
}

// notices(roots, kind): what the override view kind cannot show, mesh by mesh: [{kind: 'no-vertex-colors', node}]
export function notices(roots, kind) {
  const list = [];
  if (kind !== "vertex-colors") return list;
  for (const root of roots) root.traverse((o) => o.isMesh && !o.geometry.attributes.color && list.push({ kind: "no-vertex-colors", node: o.userData.spiffaNode ?? o.name }));
  return list;
}

// a camera of Spiffa's three placed and projected as the panel's (which may be the profile's three's)
function follow(cameras, camera) {
  const made = camera.isOrthographicCamera ? cameras.orthographic : cameras.perspective;
  for (const key of ["fov", "aspect", "near", "far", "zoom", "left", "right", "top", "bottom"]) if (key in camera) made[key] = camera[key];
  made.position.copy(camera.position);
  made.quaternion.copy(camera.quaternion);
  made.updateProjectionMatrix();
  made.updateMatrixWorld();
  return made;
}

// An override view is where Spiffa draws one: {T, renderer, use, scene, models, kit, neutral, targets, camera(panel's
// camera), fit?, show?, dispose?}, models and kit being the scene's ClippingGroups of the roots and of the caps.
// ownView(s) is a Three.js panel's: its own renderer, canvas, scene and camera.
export const ownView = (s) => ({ T: s.T, renderer: s.renderer, use: s.use, scene: s.scene, models: s.models, kit: s.kit, neutral: s.neutral, targets: s.targets, camera: (camera) => camera });

// a canvas of Spiffa's own right after `shown`, a copy of its element (its class and size) without its id: an override
// view's, or a panel's stand-in for Spiffa's renderer (panel.js)
export function canvasAfter(shown) {
  const canvas = shown.cloneNode(false);
  canvas.removeAttribute("id");
  shown.after(canvas);
  return canvas;
}

// canvasView(shown, {scene, models, kit}, {backend, onLost}) is a profile's panel's: Spiffa's own renderer on a
// canvas of Spiffa's own after `shown` (the panel's canvas, or what shows in its place), which
// takes shown's place while the view fills the panel; it draws `scene` (Spiffa's original graph, its roots in the
// ClippingGroup models, its caps in kit) with Spiffa's neutral light.
export async function canvasView(shown, { scene, models, kit }, { backend, onLost }) {
  const canvas = canvasAfter(shown);
  canvas.hidden = true;
  let spiffa;
  try {
    spiffa = await spiffaRenderer(canvas, { backend, onLost });
  } catch (e) {
    canvas.remove();
    throw e;
  }
  const { renderer } = spiffa;
  const cameras = { perspective: new PerspectiveCamera(), orthographic: new OrthographicCamera() };
  const neutral = neutralEnvironment(SPIFFA_THREE);
  const targets = new Map();
  const show = (on) => {
    canvas.hidden = !on;
    shown.hidden = on;
  };
  return {
    canvas,
    T: SPIFFA_THREE,
    renderer,
    use: spiffa.use,
    scene,
    models,
    kit,
    neutral,
    targets,
    camera: (camera) => follow(cameras, camera),
    // the panel's size in CSS pixels and its pixel ratio, set only when they change (a new size clears the canvas)
    fit({ width, height, pixelRatio }) {
      if (renderer.getPixelRatio() !== pixelRatio) renderer.setPixelRatio(pixelRatio);
      const size = renderer.getSize(new Vector2());
      if (size.x !== width || size.y !== height) renderer.setSize(width, height, false);
    },
    show,
    dispose() {
      show(false);
      canvas.remove();
      for (const target of targets.values()) target.dispose();
      neutral.dispose();
      spiffa.dispose();
    },
  };
}

// drawOverride(view, roots, kind, camera, target, section) draws the meshes under roots (in view.models) in the
// override view kind, with Spiffa's neutral light at its intensity and no tone mapping, cut by section ({planes, caps},
// or null) as the look would be, into target (an output target of Spiffa's) or the view's canvas. The caller holds the
// view's renderer (exclusive) and has made its canvas current.
export function drawOverride(view, roots, kind, camera, target = null, section = null) {
  const { renderer, scene } = view;
  const { environment, environmentIntensity } = scene;
  renderer.toneMapping = NoToneMapping;
  renderer.toneMappingExposure = 1;
  scene.environment = view.neutral;
  scene.environmentIntensity = NEUTRAL_INTENSITY;
  const takeOff = wear(roots, kind);
  const uncut = section && putSection(view, section);
  // three's render through its output pass leaves its render target at the output target: put back the one before, or
  // the renderer's next frame (the next capture's target, or the view's canvas) is drawn into this target instead
  const before = renderer.getRenderTarget();
  renderer.setOutputRenderTarget(target);
  try {
    renderer.render(scene, view.camera(camera));
  } finally {
    renderer.setOutputRenderTarget(null);
    renderer.setRenderTarget(before);
    uncut?.();
    takeOff();
    scene.environment = environment;
    scene.environmentIntensity = environmentIntensity;
  }
}

// ---- C. Layers in the look's own render call

// the layers' materials by kind, made in a three T
const LAYERS = {
  // the ghost shows over the look wherever it is
  ghost: (T) => new T.MeshBasicMaterial({ ...GHOST, transparent: true, wireframe: true, depthWrite: false, depthTest: false }),
  // the wireframe where its mesh shows
  wire: (T) => new T.MeshBasicMaterial({ ...WIRE_OVER, transparent: true, wireframe: true, depthWrite: false }),
  // a cap: the back faces a cut opens, in one flat colour, under the front faces it leaves; pushed back a little, so
  // where a back face meets a front face at a silhouette the front face wins
  cap: (T) => new T.MeshBasicMaterial({ color: CAP, side: T.BackSide, polygonOffset: true, polygonOffsetFactor: 1, polygonOffsetUnits: 1 }),
};

// the layers' materials of each three (the profile's THREE when it has one, so its renderer meets its own classes),
// and on a classic WebGLRenderer of each panel: a section there sets its planes on the materials themselves, so a
// material two panels shared would carry one panel's cut into another panel's frame. `graph` is a panel's state or an
// override view: {T, renderer}.
const layerMaterials = new WeakMap();
function layerMaterial(graph, kind) {
  const { T, renderer } = graph;
  const owner = renderer?.isWebGLRenderer ? graph : T;
  if (!layerMaterials.has(owner)) layerMaterials.set(owner, {});
  const made = layerMaterials.get(owner);
  made[kind] ??= LAYERS[kind](T);
  return made[kind];
}

// each placed mesh's twins by layer kind (the wireframe over the look, a cap): the same geometry and morph weights, a
// SkinnedMesh bound to the same skeleton, placed where the mesh is each frame
const twins = new WeakMap();
function twinOf(graph, mesh, kind) {
  const { T } = graph;
  if (!twins.has(mesh)) twins.set(mesh, {});
  const made = twins.get(mesh);
  let twin = made[kind];
  if (!twin) {
    const material = layerMaterial(graph, kind);
    if (mesh.isSkinnedMesh) {
      twin = new T.SkinnedMesh(mesh.geometry, material);
      twin.bindMode = mesh.bindMode;
      twin.bind(mesh.skeleton, mesh.bindMatrix);
    } else if (mesh.isInstancedMesh) {
      twin = new T.InstancedMesh(mesh.geometry, material, mesh.count);
      twin.instanceMatrix = mesh.instanceMatrix;
    } else {
      twin = new T.Mesh(mesh.geometry, material);
    }
    twin.morphTargetInfluences = mesh.morphTargetInfluences;
    twin.morphTargetDictionary = mesh.morphTargetDictionary;
    twin.matrixAutoUpdate = false;
    twin.matrixWorldAutoUpdate = false;
    twin.frustumCulled = mesh.frustumCulled;
    made[kind] = twin;
  }
  twin.matrixWorld.copy(mesh.matrixWorld);
  if (mesh.isInstancedMesh) twin.count = mesh.count;
  return twin;
}

// putLayers(s) adds a panel's layers to its kit Group for one frame: the wireframe over the look (a twin of each mesh
// that shows), the ghost, the figure and the concept picture. The caller holds the frame's withState, which takes them
// out again.
export function putLayers(s) {
  if (s.wire) {
    s.models.updateMatrixWorld();
    s.models.traverseVisible((o) => o.isMesh && s.kit.add(twinOf(s, o, "wire")));
  }
  if (s.ghost) s.kit.add(s.ghost.instance);
  if (s.figure) s.kit.add(s.figure);
  if (s.concept) s.kit.add(s.concept);
}

// the figure: a clay capsule 1.8 m tall, of radius 0.18 m, standing at `at`, made with T (the profile's three)
const FIGURE = { height: 1.8, radius: 0.18 };
export function figureLayer(T, { at: [x, y, z] }) {
  const { height, radius } = FIGURE;
  const material = new T.MeshStandardMaterial({ color: new T.Color().setRGB(...CLAY_SRGB, T.SRGBColorSpace), roughness: CLAY.roughness });
  const figure = new T.Mesh(new T.CapsuleGeometry(radius, height - 2 * radius, 8, 16), material);
  figure.name = "spiffa-figure";
  figure.position.set(x, y + height / 2, z);
  return figure;
}

// The concept picture: `image` (an ImageBitmap, or any picture a 2D canvas draws) on an unlit plane over the model,
// drawn over everything after it and never tone-mapped. box [x0, y0, x1, y1] is the picture's figure box in pixels from
// its top left: it is scaled so the box is as high as bounds ({min, max}, world metres), its bottom on the bounds'
// bottom, centred on their x, at their middle z, facing +z (side 'front') or −z ('back', so it reads from behind).
// The picture goes through a 2D canvas, which three flips the same way on every backend (an ImageBitmap's own
// orientation is not flipped on WebGL).
export function conceptLayer(T, { image, box: [x0, y0, x1, y1], side, bounds: { min, max }, opacity }) {
  const { width, height } = image;
  const canvas = new OffscreenCanvas(width, height);
  canvas.getContext("2d").drawImage(image, 0, 0);
  const map = new T.CanvasTexture(canvas);
  map.colorSpace = T.SRGBColorSpace;
  const metres = (max[1] - min[1]) / (y1 - y0);
  const material = new T.MeshBasicMaterial({ map, opacity, transparent: true, depthTest: false, depthWrite: false, toneMapped: false });
  const plane = new T.Mesh(new T.PlaneGeometry(width * metres, height * metres), material);
  plane.name = "spiffa-concept";
  plane.renderOrder = 1000;
  const facing = side === "back" ? -1 : 1;
  plane.position.set((min[0] + max[0]) / 2 + facing * (width / 2 - (x0 + x1) / 2) * metres, min[1] + (y1 - height / 2) * metres, (min[2] + max[2]) / 2);
  if (side === "back") plane.rotation.y = Math.PI;
  return plane;
}

// frees what a figure or concept layer made
export function freeLayer(layer) {
  if (!layer) return;
  layer.geometry.dispose();
  layer.material.map?.dispose();
  layer.material.dispose();
}

// dressGhost(root, s): the other version's model as a ghost in panel s: every mesh in the kit's ghost material, its
// lights off
export function dressGhost(root, s) {
  const material = layerMaterial(s, "ghost");
  root.traverse((o) => {
    if (o.isMesh) o.material = material;
    if (o.isLight) o.visible = false;
  });
  return root;
}

// putSection(graph, {planes, caps}) cuts graph ({T, renderer, models, kit}: a panel's look, or an override view) for
// one draw, and answers what takes the cut off again. planes are [nx, ny, nz, constant] in world space, made into T's
// planes; a point p is cut away where n·p + constant < 0. On a WebGPURenderer, which clips only through a
// ClippingGroup, the models and the kit Group are ClippingGroups and take the planes; on a classic WebGLRenderer each
// of their materials does, with localClippingEnabled. caps: each mesh that shows gets a twin in the kit Group that
// draws its back faces in the cap colour, cut by the same planes, so where a cut opens a closed mesh its inside shows
// as the cap (an open mesh's inside shows so too). The kit's layers already in the Group are cut with the models.
export function putSection(graph, { planes, caps }) {
  const { T, renderer, models, kit } = graph;
  const cut = planes.map(([x, y, z, constant]) => new T.Plane().setComponents(x, y, z, constant).normalize());
  const capped = [];
  if (caps) {
    models.updateMatrixWorld();
    models.traverseVisible((o) => o.isMesh && capped.push(twinOf(graph, o, "cap")));
    if (capped.length) kit.add(...capped);
  }
  let uncut;
  if (models.isClippingGroup) {
    const saved = [models, kit].map((group) => [group, group.clippingPlanes, group.enabled]);
    for (const group of [models, kit]) Object.assign(group, { clippingPlanes: cut, enabled: true });
    uncut = () => saved.forEach(([group, clippingPlanes, enabled]) => Object.assign(group, { clippingPlanes, enabled }));
  } else {
    const saved = new Map();
    for (const group of [models, kit]) group.traverse((o) => [o.material].flat().forEach((m) => m && !saved.has(m) && saved.set(m, m.clippingPlanes)));
    const { localClippingEnabled } = renderer;
    renderer.localClippingEnabled = true;
    saved.forEach((_, m) => (m.clippingPlanes = cut));
    uncut = () => {
      renderer.localClippingEnabled = localClippingEnabled;
      saved.forEach((planes, m) => (m.clippingPlanes = planes));
    };
  }
  return () => {
    uncut();
    if (capped.length) kit.remove(...capped);
  };
}

// ---- Hits (render-profiles.md, *Hits*): Spiffa's original graph, posed as the panel's instance, raycast on
// the CPU, so every look gives the same answer; the surface is the one before any shader displacement

// each geometry's BVH, built in idle time once its model is placed (indexWhenIdle), else when it is first hit;
// indirect, so the geometry's index, which its rehomed twin draws with, stays as it is
const bvhs = new WeakMap();
function bvhOf(geometry) {
  if (!bvhs.has(geometry)) bvhs.set(geometry, new MeshBVH(geometry, { indirect: true }));
  return bvhs.get(geometry);
}

// a mesh its skin or morphs pose is hit on its posed surface by three's own Mesh.raycast; the BVH holds the rest pose
const posed = (mesh) => mesh.isSkinnedMesh || !!mesh.morphTargetInfluences?.some((weight) => weight !== 0);

// a browser without requestIdleCallback (Safari) waits a moment and then builds one BVH a time
const idle = globalThis.requestIdleCallback ?? ((work) => setTimeout(() => work({ timeRemaining: () => 0 }), 50));
const notIdle = globalThis.cancelIdleCallback ?? clearTimeout;

// indexWhenIdle(roots) builds the BVHs that hits on roots' meshes need while the page is idle, one geometry at least
// per idle callback, so the first hit on a heavy mesh (a pin's click, the markers' check behind the surface) does not
// build one first; a mesh hit on its posed surface needs none. Answers {stop(), left()}: what stops what is left, and
// how many geometries are left to build.
export function indexWhenIdle(roots) {
  const left = new Set();
  for (const root of roots) root.traverse((o) => o.isMesh && !o.isInstancedMesh && !posed(o) && !bvhs.has(o.geometry) && left.add(o.geometry));
  let handle = 0;
  const build = (deadline) => {
    do {
      const [geometry] = left;
      left.delete(geometry);
      bvhOf(geometry);
    } while (left.size && deadline.timeRemaining() > 0);
    handle = left.size ? idle(build) : 0;
  };
  if (left.size) handle = idle(build);
  return { stop: () => handle && notIdle(handle), left: () => left.size };
}

const triangleCount = (geometry) => Math.floor((geometry.index ?? geometry.attributes.position).count / 3);

// the meshes of a node path under root, one per glTF primitive in the primitives' order, each with the number of its
// first triangle: a hit's triangle counts on across the node's primitives, as ModelInfo's triangles do
function primitivesOf(root, node) {
  const list = [];
  let first = 0;
  root.traverse((o) => {
    if (!o.isMesh || o.userData.spiffaNode !== node) return;
    list.push({ mesh: o, first });
    first += triangleCount(o.geometry);
  });
  return list;
}

// the point at barycentric in the mesh's triangle, on its posed surface, and the triangle's front normal, in root's own
// space (the GLB scene's: Spiffa's placement undone), as [x, y, z]
function surface(root, mesh, triangle, [u, v, w]) {
  const { index } = mesh.geometry;
  const [a, b, c] = [0, 1, 2].map((k) => mesh.getVertexPosition(index ? index.getX(3 * triangle + k) : 3 * triangle + k, new Vector3()));
  const toModel = new Matrix4().copy(root.matrixWorld).invert().multiply(mesh.matrixWorld);
  const point = new Vector3().addScaledVector(a, u).addScaledVector(b, v).addScaledVector(c, w).applyMatrix4(toModel);
  const normal = new Triangle(a, b, c).getNormal(new Vector3()).applyNormalMatrix(new Matrix3().getNormalMatrix(toModel));
  return { point: point.toArray(), normal: normal.toArray() };
}

// surfaceHit(models, camera, [x, y], planes) answers the nearest point of a placed model's surface on camera's ray
// through (x, y) in normalised device coordinates, within its near and far, that planes ([nx, ny, nz, constant]: a
// section) leave: {model, node, mesh, triangle, barycentric, point, normal}, point and normal as surface() gives them;
// null where the ray meets none. models are [{id, root, info}]: Spiffa's original graphs, placed and posed, and their
// ModelInfo. Hidden nodes are not hit, nor are instanced meshes (no runtime asset has one). The ray is cast from camera
// as it is placed now: while an override view draws through a camera of its own, no render places the panel's.
export function surfaceHit(models, camera, [x, y], planes = []) {
  const raycaster = new Raycaster();
  camera.updateMatrixWorld();
  raycaster.setFromCamera(new Vector2(x, y), camera);
  Object.assign(raycaster, { near: camera.near, far: camera.far });
  const cut = planes.map(([a, b, c, constant]) => new Plane().setComponents(a, b, c, constant).normalize());
  const found = [];
  const owners = new Map();
  for (const model of models) {
    model.root.updateMatrixWorld(true);
    model.root.traverseVisible((o) => {
      if (!o.isMesh || o.isInstancedMesh) return;
      owners.set(o, model);
      if (!posed(o)) return bvhOf(o.geometry).raycastObject3D(o, raycaster, found);
      // a skinned mesh's own bounds, which SkinnedMesh.raycast tests first, are those of the pose they were made in (a
      // Box3.setFromObject at placing makes its box at rest): made again for this pose
      if (o.isSkinnedMesh) {
        o.computeBoundingSphere();
        o.computeBoundingBox();
      }
      o.raycast(raycaster, found);
    });
  }
  const nearest = found.sort((a, b) => a.distance - b.distance).find((h) => cut.every((plane) => plane.distanceToPoint(h.point) >= 0));
  if (!nearest) return null;
  const { object: mesh, faceIndex, barycoord } = nearest;
  const { root, id, info } = owners.get(mesh);
  const node = nodeOf(mesh);
  const first = primitivesOf(root, node).find((p) => p.mesh === mesh)?.first ?? 0;
  const barycentric = barycoord.toArray();
  return {
    model: id,
    node,
    mesh: info.meshes.find((m) => m.node === node)?.name ?? null,
    triangle: first + faceIndex,
    barycentric,
    ...surface(root, mesh, faceIndex, barycentric),
  };
}

// the node path an object was made from: its own, else its nearest ancestor's
function nodeOf(object) {
  for (let o = object; o; o = o.parent) if (o.userData.spiffaNode !== undefined) return o.userData.spiffaNode;
  return null;
}

// surfaceAt(root, {node, triangle, barycentric}) answers where that point of the surface is now, on the posed surface:
// {point, normal} as surface() gives them, or null when root has no such node or triangle
export function surfaceAt(root, { node, triangle, barycentric }) {
  root.updateMatrixWorld(true);
  const primitive = primitivesOf(root, node)
    .filter((p) => p.first <= triangle)
    .pop();
  if (!primitive || triangle - primitive.first >= triangleCount(primitive.mesh.geometry)) return null;
  return surface(root, primitive.mesh, triangle - primitive.first, barycentric);
}
