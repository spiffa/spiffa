// What a scene panel's pointer is over (ui-spec.md section 19, the readout; section 20's notes): a pick proxy of the
// draw list on the CPU, in Spiffa's own three, whatever draws the panel. The terrain is a heightfield with a
// three-mesh-bvh index (the drawn terrain's geometry, three-scene.js terrainGeometry), each prop a box (its fit, else a
// metre), the water its shapes; the ground within a path's edges is the path.
import { MeshBVH } from "three-mesh-bvh";
import { nearestProp, pathPlace } from "./drawlist.js";
import { propRotation } from "./style.js";
import { terrainGeometry } from "./three-scene.js";

// a prop's box with no fit: a metre on each side, standing on its place
const METRE = [0.5, 0.5, 0.5];
// a water shape's surface over its centre, as three-scene.js draws it
const WATER_LIFT = 0.02;

// whether [x, z] is inside the polygon of [x, z] corners (even-odd rule)
function inside([x, z], corners) {
  let within = false;
  for (let i = 0, j = corners.length - 1; i < corners.length; j = i++) {
    const [ax, az] = corners[i];
    const [bx, bz] = corners[j];
    if (az > z !== bz > z && x < ((bx - ax) * (z - az)) / (bz - az) + ax) within = !within;
  }
  return within;
}

// createScenePick(THREE, dl) → {pick(raycaster), pickAt(camera, [x, y]), dispose()}: pick answers the nearest thing a
// raycaster's ray meets, {point, normal, target: {kind, id?}} (target ground, path, water with its id, or a prop's
// kind with its id), or null; pickAt the same under (x, y) of a camera's view in normalised device coordinates.
export function createScenePick(THREE, dl) {
  // the terrain's index, made at the first pick
  let bvh = null;
  const props = (dl.props ?? []).map((p) => {
    const half = p.fit ?? METRE;
    const turned = propRotation(THREE, dl, p);
    const matrix = new THREE.Matrix4().compose(new THREE.Vector3(...p.position), turned, new THREE.Vector3(1, 1, 1));
    return {
      p,
      matrix,
      into: matrix.clone().invert(),
      box: new THREE.Box3(new THREE.Vector3(-half[0], 0, -half[2]), new THREE.Vector3(half[0], 2 * half[1], half[2])),
    };
  });
  const waters = (dl.water ?? []).map((w) => ({ w, plane: new THREE.Plane(new THREE.Vector3(0, 1, 0), -(w.center[1] + WATER_LIFT)) }));
  const raycaster = new THREE.Raycaster();

  function pick({ ray }) {
    let best = null;
    const nearer = (point, normal, target) => {
      const distance = ray.origin.distanceTo(point);
      if (!best || distance < best.distance) best = { distance, point, normal, target };
    };
    bvh ??= new MeshBVH(terrainGeometry(THREE, dl), { indirect: true });
    const ground = bvh.raycastFirst(ray, THREE.DoubleSide);
    if (ground) {
      const place = pathPlace(dl, ground.point.x, ground.point.y, ground.point.z);
      const normal = ground.face.normal.clone();
      if (normal.y < 0) normal.negate();
      nearer(ground.point, normal, { kind: place && place.fromEdge < 0 ? "path" : "ground" });
    }
    for (const { p, matrix, into, box } of props) {
      const local = ray.clone().applyMatrix4(into);
      const at = local.intersectBox(box, new THREE.Vector3());
      if (!at) continue;
      // the face it met: the axis it is on a side of
      const size = box.getSize(new THREE.Vector3());
      const centre = box.getCenter(new THREE.Vector3());
      const off = at.clone().sub(centre);
      const axis = [0, 1, 2].reduce((a, i) => (Math.abs(off.getComponent(i)) / size.getComponent(i) > Math.abs(off.getComponent(a)) / size.getComponent(a) ? i : a), 0);
      const normal = new THREE.Vector3().setComponent(axis, Math.sign(off.getComponent(axis)) || 1).applyQuaternion(new THREE.Quaternion().setFromRotationMatrix(matrix));
      nearer(at.applyMatrix4(matrix), normal, { kind: p.kind, id: p.id });
    }
    for (const { w, plane } of waters) {
      const at = ray.intersectPlane(plane, new THREE.Vector3());
      if (!at) continue;
      const [dx, dz] = [at.x - w.center[0], at.z - w.center[2]];
      const within = w.outline ? inside([dx, dz], w.outline) : (dx / w.radius[0]) ** 2 + (dz / w.radius[1]) ** 2 <= 1;
      if (within) nearer(at, new THREE.Vector3(0, 1, 0), { kind: "water", ...(w.id && { id: w.id }) });
    }
    return best && { point: best.point.toArray(), normal: best.normal.toArray(), target: best.target };
  }

  return {
    pick,
    pickAt(camera, [x, y]) {
      camera.updateMatrixWorld();
      raycaster.setFromCamera(new THREE.Vector2(x, y), camera);
      return pick(raycaster);
    },
    dispose() {
      bvh = null;
    },
  };
}

// hitScene(view, x, y) → the scene under (x, y), CSS pixels from the top left of a scene panel's view (its host, which
// holds its draw list and pick proxy once it is in): {point, normal, target, path (drawlist.js pathPlace of the point,
// null on a scene without a path), near (drawlist.js nearestProp, not the prop it is on)}, or null off the scene or
// while the panel has none
export function hitScene(view, x, y) {
  const { panel, pick, drawList, box } = view ?? {};
  if (!panel || !pick || !box?.clientWidth || !box.clientHeight) return null;
  const found = pick.pickAt(panel.objects().camera, [(x / box.clientWidth) * 2 - 1, 1 - (y / box.clientHeight) * 2]);
  if (!found) return null;
  const [x0, , z0] = found.point;
  return { ...found, path: pathPlace(drawList, ...found.point), near: nearestProp(drawList, x0, z0, found.target?.id) };
}
