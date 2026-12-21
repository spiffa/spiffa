// The viewer's camera rig (ui-spec.md section 18): camera-controls moving a perspective camera of Spiffa's own three,
// on the panel's container element, never on a canvas: after a fallback Spiffa may draw on a stand-in canvas, and an
// override view's canvas takes the panel's place. Orthographic is a projection of the same camera, showing at the
// target what the perspective one shows (panel.js aim): so ortho fits the same height, and dollying in ortho enlarges.
//
// createCameraRig(dom, {projection, controls, floor}) → {get(), set(camera, smooth?), setProjection(p),
// setControls({controls, floor}), controls(), setInput(on), onChange(fn), onRest(fn), dispose()}. A Camera is {position, target,
// fov, projection, height, up?}: positions [x, y, z] in metres (glTF axes), fov in degrees, projection 'perspective' |
// 'orthographic', height the view's height at the target in metres, up the way up the screen (a map's +Z, else +Y; the
// rig's get() always gives it, so a panel's camera follows a change of the controls).
// controls (the content's rig, viewer/content.js) is how input moves the camera:
//   orbit  a left drag orbits the target, a right drag pans, the wheel or a pinch dollies; with `floor`
//          (floor(x, z) → the ground's height there, in metres) the camera and its target stay FLOOR_CLEARANCE above
//          the ground and the camera never more than MOST_POLAR from straight above, so it never looks from below
//   map    a top-down view, +Z up the screen: a left drag pans in XZ, the wheel or a pinch changes the height it
//          shows, and no input turns it
import CameraControls from "camera-controls";
import { Box3, MathUtils, Matrix4, PerspectiveCamera, Quaternion, Raycaster, Sphere, Spherical, Vector2, Vector3, Vector4 } from "three/webgpu";
import { FOV } from "../render/draw.js";

CameraControls.install({ THREE: { Box3, Matrix4, Quaternion, Raycaster, Sphere, Spherical, Vector2, Vector3, Vector4 } });

const halfFov = (fov) => MathUtils.degToRad(fov) / 2;

// how far above the ground an orbit with a floor keeps the camera and its target, in metres, and how far from straight
// above it lets the camera go
const FLOOR_CLEARANCE = 0.5;
const MOST_POLAR = MathUtils.degToRad(88);
// a map's way up the screen, and an orbit's
const MAP_UP = [0, 0, 1];
const ORBIT_UP = [0, 1, 0];
const { ACTION } = CameraControls;
// a map's input: drags truck, the wheel and a pinch dolly, nothing turns
const MAP_BUTTONS = { left: ACTION.TRUCK, middle: ACTION.DOLLY, right: ACTION.TRUCK, wheel: ACTION.DOLLY };
const MAP_TOUCHES = { one: ACTION.TOUCH_TRUCK, two: ACTION.TOUCH_DOLLY, three: ACTION.TOUCH_TRUCK };

export function createCameraRig(dom, { projection = "perspective", controls: kind = "orbit", floor = null } = {}) {
  let map = kind === "map";
  const camera = new PerspectiveCamera(FOV, 1, 0.01, 1000);
  // a map orbits nothing: its camera stands on the horizon of a world whose up is +Z, so a truck moves it in XZ and
  // +Z is up the screen
  if (map) camera.up.set(...MAP_UP);
  const controls = new CameraControls(camera, dom);
  // an orbit's input, camera-controls' own, for a change back from a map
  const orbitButtons = { ...controls.mouseButtons };
  const orbitTouches = { ...controls.touches };
  if (map) {
    Object.assign(controls.mouseButtons, MAP_BUTTONS);
    Object.assign(controls.touches, MAP_TOUCHES);
  }
  if (floor) controls.maxPolarAngle = MOST_POLAR;
  const listeners = new Set();
  const resting = new Set();
  const aspect = () => (dom.clientWidth && dom.clientHeight ? dom.clientWidth / dom.clientHeight : 1);
  const observer = new ResizeObserver(() => {
    camera.aspect = aspect();
    camera.updateProjectionMatrix();
  });
  observer.observe(dom);

  function get() {
    const target = controls.getTarget(new Vector3());
    const height = 2 * camera.position.distanceTo(target) * Math.tan(halfFov(camera.fov));
    return { position: camera.position.toArray(), target: target.toArray(), fov: camera.fov, projection, height, up: camera.up.toArray() };
  }
  const notify = () => {
    const now = get();
    for (const fn of listeners) fn(now);
  };
  controls.addEventListener("sleep", () => {
    const now = get();
    for (const fn of resting) fn(now);
  });

  // with a floor, the camera and its target raised together, the way it looks kept (so never more than MOST_POLAR from
  // straight above), as far as a move took either under its clearance above the ground
  function keepAboveFloor() {
    if (!floor) return;
    const target = controls.getTarget(new Vector3());
    const position = controls.getPosition(new Vector3());
    const under = (p) => floor(p.x, p.z) + FLOOR_CLEARANCE - p.y;
    const rise = Math.max(under(target), under(position));
    if (!(rise > 0)) return;
    target.y += rise;
    position.y += rise;
    controls.setLookAt(...position.toArray(), ...target.toArray(), false);
    controls.update(0);
  }

  // camera-controls moves the camera in update(): eased after a drag or a smooth set, at once otherwise
  let last = performance.now();
  let raf = requestAnimationFrame(function tick(now) {
    if (controls.update((now - last) / 1000)) {
      keepAboveFloor();
      notify();
    }
    last = now;
    raf = requestAnimationFrame(tick);
  });

  // camera: a Camera, any field but position and target left out keeps its value; an orthographic one with a height
  // stands back to show that height with the field of view
  function set(next, smooth = false) {
    if (next.fov) {
      camera.fov = next.fov;
      camera.updateProjectionMatrix();
    }
    if (next.projection) projection = next.projection;
    const target = new Vector3(...next.target);
    const position = new Vector3(...next.position);
    if (projection === "orthographic" && next.height > 0) position.sub(target).setLength(next.height / 2 / Math.tan(halfFov(camera.fov))).add(target);
    controls.setLookAt(...position.toArray(), ...target.toArray(), smooth);
    if (smooth) return;
    controls.update(0);
    keepAboveFloor();
    notify();
  }

  return {
    get,
    set,
    setProjection(next) {
      projection = next;
      notify();
    },
    // other controls from now on (a scene's Map and 3D), as createCameraRig takes them: the camera stays where it is,
    // with the new controls' way up, and a floor's rule holds from its next move
    setControls({ controls: next = "orbit", floor: nextFloor = null }) {
      const position = controls.getPosition(new Vector3());
      const target = controls.getTarget(new Vector3());
      map = next === "map";
      floor = nextFloor;
      camera.up.set(...(map ? MAP_UP : ORBIT_UP));
      controls.updateCameraUp();
      Object.assign(controls.mouseButtons, map ? MAP_BUTTONS : orbitButtons);
      Object.assign(controls.touches, map ? MAP_TOUCHES : orbitTouches);
      controls.maxPolarAngle = floor ? MOST_POLAR : Math.PI;
      controls.setLookAt(...position.toArray(), ...target.toArray(), false);
      controls.update(0);
      keepAboveFloor();
      notify();
    },
    // the controls the rig has now: 'map' or 'orbit'
    controls: () => (map ? "map" : "orbit"),
    // whether a drag, a pinch or the wheel moves the camera (off while a mark is drawn); set() always does
    setInput(on) {
      controls.enabled = on;
    },
    // fn(camera) on every change; answers the call that stops it
    onChange(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    // fn(camera) once the camera has stopped moving (after a drag, it eases to a stop); answers the call that stops it
    onRest(fn) {
      resting.add(fn);
      return () => resting.delete(fn);
    },
    dispose() {
      cancelAnimationFrame(raf);
      observer.disconnect();
      controls.dispose();
      listeners.clear();
      resting.clear();
    },
  };
}
