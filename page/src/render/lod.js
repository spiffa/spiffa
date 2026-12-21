// A model's LOD levels as a panel draws them (render-profiles.md, ctx.lod): one level at a time, its file drawn with the
// other levels' nodes hidden; the level chosen, Auto by the levels' rules or as in the game by the look's pickLod, from
// the one measure of the model, the bounding sphere of the version's model file as placed, whichever level is drawn;
// and where along the view ray the choice changes, for the viewer's readout and its Distance slider.
import { Box3, Euler, Matrix4, Quaternion, Vector3 } from "three/webgpu";
import { FARTHEST } from "./constants.js";
import { stampedPaths } from "./node-paths.js";

// how far out the choice is looked for (constants.js)
export { FARTHEST };

// each vertex of the meshes, lines and points under root, in the space `toPlaced` takes root's world space to (a mesh's
// with its morph targets as weighted, and a skinned mesh's as its skeleton poses it): fn(vertex), a Vector3 that each
// call reuses
function eachVertex(root, toPlaced, fn) {
  const matrix = new Matrix4();
  const vertex = new Vector3();
  root.traverse((o) => {
    const position = o.geometry?.attributes.position;
    if (!position) return;
    o.skeleton?.update();
    matrix.multiplyMatrices(toPlaced, o.matrixWorld);
    for (let i = 0; i < position.count; i++) {
      if (o.isMesh) o.getVertexPosition(i, vertex);
      else vertex.fromBufferAttribute(position, i);
      fn(vertex.applyMatrix4(matrix));
    }
  });
}

// placedSphere(root, {position, yaw, scale}) → {center, radius} | null: the bounding sphere of a model file's graph
// (root, the default scene as loaded) placed as the panel places it (position in metres, yaw in degrees about +Y,
// scale), in world metres, as three's computeBoundingSphere makes one for a geometry: the centre of the box round every
// vertex, and the radius out to the farthest vertex, here over every node of the model. It does not depend on the
// transform root has now (the panel places and poses the graph it draws). null when the model has no vertex.
export function placedSphere(root, { position = [0, 0, 0], yaw = 0, scale = 1 } = {}) {
  root.updateMatrixWorld(true);
  const turn = new Quaternion().setFromEuler(new Euler(0, (yaw * Math.PI) / 180, 0));
  const placement = new Matrix4().compose(new Vector3(...position), turn, new Vector3(scale, scale, scale));
  const toPlaced = placement.multiply(root.matrixWorld.clone().invert());
  const box = new Box3();
  eachVertex(root, toPlaced, (v) => box.expandByPoint(v));
  if (box.isEmpty()) return null;
  const center = box.getCenter(new Vector3());
  let farthest = 0;
  eachVertex(root, toPlaced, (v) => (farthest = Math.max(farthest, center.distanceToSquared(v))));
  return { center: center.toArray(), radius: Math.sqrt(farthest) };
}

// farAt(choose) → metres | null: where the choice choose(distance) first leaves the one it makes at 1 m: the distance
// doubles from 1 m until the choice changes, then the last step is halved until it is known to well under a millimetre;
// null when it does not change by FARTHEST, past which it is never asked
export function farAt(choose) {
  const near = choose(1);
  let below = 1;
  for (let above = 2; ; above = Math.min(2 * above, FARTHEST)) {
    if (choose(above) !== near) {
      for (let i = 0; i < 24; i++) {
        const middle = (below + above) / 2;
        if (choose(middle) === near) below = middle;
        else above = middle;
      }
      return above;
    }
    if (above === FARTHEST) return null;
    below = above;
  }
}

// lodChange(choose) → {farAt, next}: where the choice first leaves the one at 1 m (farAt), and the role choose gives
// just past it (next), which is the file the game changes to; both null when it does not change by FARTHEST
export function lodChange(choose) {
  const at = farAt(choose);
  return { farAt: at, next: at === null ? null : choose(at) };
}

// ---- Levels: [{key, file, paths, from?, size?}], nearest first, the first `model`; `file` names the file a level
// draws (the panel's items: its URL), `paths` the node paths its nodes matched, none for a level that is a whole file

// hiddenPaths(levels, shown, file, all) → the node paths of `file` hidden while the level `shown` draws it (Go's
// lod.Hidden): those the other levels of the file show, less those `shown` shows, so a node two levels show stays at
// both. A level that is a whole file shows `all`, the file's node paths. None are while `shown` draws another file.
export function hiddenPaths(levels, shown, file, all = []) {
  if (!levels.some((l) => l.key === shown && l.file === file)) return new Set();
  const pathsOf = (l) => (l.paths?.length ? l.paths : all);
  const showing = new Set(pathsOf(levels.find((l) => l.key === shown)));
  const hidden = new Set();
  for (const l of levels) {
    if (l.file !== file || l.key === shown) continue;
    for (const path of pathsOf(l)) if (!showing.has(path)) hidden.add(path);
  }
  return hidden;
}

// levelNodes(levels, shown, file, all) → {toggled, hidden}: the nodes of `file` that some level of it hides, whose
// visibility the level shown sets, and those hidden while `shown` is drawn. Nodes every level shows, or no level names,
// are never touched: they stay as the file and the look have them.
export function levelNodes(levels, shown, file, all) {
  const toggled = new Set();
  for (const l of levels) if (l.file === file) for (const path of hiddenPaths(levels, l.key, file, all)) toggled.add(path);
  return { toggled, hidden: hiddenPaths(levels, shown, file, all) };
}

// sets the visibility of the toggled nodes under root (levelNodes), by the node paths stamped on its objects
// (node-paths.js): hidden or shown. A light stays as it is (a panel keeps a profile's copy of one hidden).
export function showNodes(root, { toggled, hidden }) {
  if (!toggled.size) return;
  root.traverse((o) => {
    const path = o.userData.spiffaNode;
    if (path !== undefined && !o.isLight && toggled.has(path)) o.visible = !hidden.has(path);
  });
}

// keepLevel(root, levels, key, file) takes out of root, a copy of `file`'s graph, the nodes hidden while `key` draws it,
// for a stand's level of nodes (render-profiles.md, createStand); answers the nodes taken out, each with its subtree
export function keepLevel(root, levels, key, file) {
  const hidden = hiddenPaths(levels, key, file, stampedPaths(root));
  const out = [];
  root.traverse((o) => {
    if (o !== root && hidden.has(o.userData.spiffaNode) && !hidden.has(o.parent?.userData.spiffaNode)) out.push(o);
  });
  for (const o of out) o.removeFromParent();
  return out;
}

// autoLevel(levels, {distance, share}) → the key Auto draws: the last level whose `from` is at most `distance` (metres
// from the model's measure's centre), or whose `size` is at least `share` (the model's projected height over the
// viewport's); the first level when none is
export function autoLevel(levels, { distance, share }) {
  let key = levels[0]?.key ?? null;
  for (const l of levels) {
    if ((typeof l.from === "number" && l.from <= distance) || (typeof l.size === "number" && l.size >= share)) key = l.key;
  }
  return key;
}

// what pickLod is asked of a model whose levels' keys are `roles` at `distance` metres from the camera, by a panel's
// view `s` ({size, camera, perspective, orthographic}): its measure is `sphere`, the bounding sphere of the version's
// model file as placed (placedSphere)
export function lodQuestion(s, roles, sphere, distance) {
  const viewportHeight = s.size.height * s.size.pixelRatio;
  const ortho = s.camera.isOrthographicCamera;
  const span = ortho ? s.orthographic.top - s.orthographic.bottom : 2 * distance * Math.tan((s.perspective.fov * Math.PI) / 360);
  return { roles, distance, fov: ortho ? null : s.perspective.fov, viewportHeight, pixelHeight: ((2 * sphere.radius) / span) * viewportHeight };
}

// levelChooser({mode, levels, pick, view, sphere}) → choose(distance) → key: As in the game ('game') the look's pickLod
// asked with the levels' keys as roles, Auto ('auto') autoLevel by the levels' rules, both of the one measure, `sphere`,
// seen by the panel's view
export function levelChooser({ mode, levels, pick, view, sphere }) {
  const roles = levels.map((l) => l.key);
  if (mode === "game") return (distance) => pick(lodQuestion(view, roles, sphere, distance));
  return (distance) => {
    const { pixelHeight, viewportHeight } = lodQuestion(view, roles, sphere, distance);
    return autoLevel(levels, { distance, share: pixelHeight / viewportHeight });
  };
}
