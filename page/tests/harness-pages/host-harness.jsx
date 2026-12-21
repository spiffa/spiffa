// The viewer host harness's page script (host.smoke.mjs builds it with esbuild and serves it on its test Spiffa's own
// origin): Spiffa's Viewer mounted alone with the plane content (fixtures/plane-content.js) and a fixed list of two
// notes, one of them moved, and a gizmo on an object of the content, driven from the test through window.harness.
import { createRoot } from "react-dom/client";
import { Toast } from "@heroui/react";
import { Object3D } from "three/webgpu";
import { Actions, threadOf } from "../../src/Thread.jsx";
import { createGizmo } from "../../src/viewer/adjust/gizmo.js";
import Viewer from "../../src/viewer/Viewer.jsx";
import { planeContent } from "../fixtures/plane-content.js";

// the plane's load waits for the test to look at its progress; with ?rig=floor its camera orbits over the ground (0 m)
let release;
const hold = new Promise((resolve) => (release = resolve));
const floor = new URLSearchParams(location.search).get("rig") === "floor";
const content = planeContent({ hold, rig: floor ? { controls: "orbit", floor: () => 0 } : undefined });

// the version on screen, v2 of the asset "plane"
const VERSION = { number: 2, files: [], draft: false };
const ASSET = { slug: "plane", kind: "scene", meta: {}, versions: [{ number: 1 }, VERSION], links: [] };

// a note of the plane on version `version`, its first comment's words `body`, placed on v2 as `placement`
const note = (id, version, anchor, body, placement, placedAnchor) =>
  threadOf({
    id,
    asset: "plane",
    version,
    anchor,
    status: "open",
    placement,
    placedOn: 2,
    ...(placedAnchor && { placedAnchor }),
    awaitingAgent: false,
    created: "2026-12-10T09:00:00Z",
    updated: "2026-12-10T09:00:00Z",
    words: body,
    comments: [{ id: `${id}-1`, thread: id, author: "Owner", authorKind: "owner", body, created: "2026-12-10T09:00:00Z", attachments: [] }],
  });
const camera = { position: [0, 129, 0], target: [0, 0, 0], fov: 50, projection: "orthographic", height: 120 };
const NOTES = [
  note("aaaaaaaa-0000-4000-8000-000000000001", 2, { kind: "scene", point: [10, 0, 20], camera }, "The path edge here", "current"),
  note("aaaaaaaa-0000-4000-8000-000000000002", 1, { kind: "scene", point: [30, 0, 30], camera }, "A bench moved", "moved", { kind: "scene", point: [-20, 0, -10] }),
];

// the notes' sends: none in this harness
const actions = {
  newThread: () => Promise.reject(new Error("The harness sends no notes.")),
};

// the panel's host, once the plane is in, so the test can project its points; an object of the content at the origin
// (a prop, as a scene's), and its gizmo while there is one
let shown = null;
const prop = new Object3D();
let gizmo = null;
const placeOf = () => ({ position: prop.position.toArray(), quaternion: prop.quaternion.toArray() });
const harness = {
  release,
  notes: NOTES,
  // where world points land on the panel, in CSS pixels of the page
  project(points) {
    const box = shown.box.getBoundingClientRect();
    return shown.panel.project(points).map(({ x, y, visible }) => ({ x: box.left + x, y: box.top + y, visible }));
  },
  camera: () => shown.panel.getCamera(),
  // the prop's gizmo over the panel, moving on the ground and turning about up, in `mode` (move, turn; none: away)
  gizmo(mode) {
    if (!mode) {
      gizmo?.dispose();
      gizmo = null;
      return placeOf();
    }
    gizmo ??= createGizmo(shown.box, prop, { translate: "xz", rotate: "y", view: shown.panel });
    gizmo.setMode(mode);
    return placeOf();
  },
  prop: placeOf,
  // the point of the plane under a point of the page, in CSS pixels of the page
  under(x, y) {
    const box = shown.box.getBoundingClientRect();
    return shown.panel.hit(x - box.left, y - box.top)?.point ?? null;
  },
};
window.harness = harness;
const watched = {
  ...content,
  async load(view, ...rest) {
    const info = await content.load(view, ...rest);
    shown = view;
    return info;
  },
};

createRoot(document.getElementById("root")).render(
  <>
    <Toast.Provider />
    <Actions.Provider value={actions}>
      <Viewer content={watched} version={VERSION} slug="plane" asset={ASSET} threads={NOTES} open={[]} size={{ width: 800, height: 600 }} />
    </Actions.Provider>
  </>,
);
