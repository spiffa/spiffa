// Adjust's parts (ui-spec.md section 18, "Adjust"; Adjust.jsx draws them): a version's parts file read once, the parts
// it names found on a panel's model with their own axes, the parts sent to a panel as Adjust moves them, and an
// Adjust's Send and the words it says. No React.
import { Matrix4, Vector3 } from "three/webgpu";
import { api, blobUrl, sentence } from "../../api.js";
import { sendOnce } from "../../notes/send.js";
import { objectAt, resolveNode, stampedPaths } from "../../render/node-paths.js";
import { partAxes } from "./gizmo.js";

// at most this many points of each mesh of a part are read for its axes
const SAMPLES = 4000;

// whether a part's change moves, turns or sizes it
export const moved = ({ t, q, s }) => Math.hypot(...t) > 1e-5 || Math.abs(q[3]) < 0.9999995 || Math.abs(s - 1) > 1e-4;
// a number to a tenth, as the readout and the words show it: never −0.0, and a minus sign
export const tenth = (v) => {
  const words = v.toFixed(1);
  return words === "-0.0" ? "0.0" : words.replace("-", "−");
};

// What an Adjust's Send says without a note: each part's move in Blender's axes, in centimetres, and the mirror switch,
// as "shoe_R 0.0/1.0/0.0 cm · mirror on"
function adjustBody({ mirror: on, parts }) {
  const moves = Object.keys(parts)
    .sort()
    .map((name) => `${name} ${parts[name].t_blender.map((v) => tenth(v * 100)).join("/")} cm`);
  return `${moves.join(", ")} · mirror ${on ? "on" : "off"}`;
}

// the parts files read, by hash: {promise}, then with def (the file's JSON) or error (why it could not be read); a
// read that failed is not kept: the next readParts reads the file again, its error showing meanwhile
const files = new Map();
export function readParts(hash) {
  const was = files.get(hash);
  if (was && !was.failed) return was.promise;
  const entry = { error: was?.error };
  entry.promise = api("GET", blobUrl(hash))
    .then((def) => (typeof def === "string" ? JSON.parse(def) : def))
    .then(
      (def) => Object.assign(entry, { def, error: undefined }),
      (e) => Object.assign(entry, { error: `Couldn't read the parts file: ${sentence(e.message)}`, failed: true }),
    );
  files.set(hash, entry);
  return entry.promise;
}

// The parts of a parts file on a panel's model, each part's nodes found by the publish check's rule
// (render/node-paths.js resolveNode) and its axes from its points at rest (gizmo.js partAxes): {mirrorX, parts: [{name,
// nodes, pivot, mirror, axes}], byName}, or {error} when the file names a node the model lacks. Made once for each
// panel and file, before Adjust moves anything on that panel.
const resolutions = new WeakMap();
export function partsOn(panel, def) {
  if (!resolutions.has(panel)) resolutions.set(panel, new WeakMap());
  const mine = resolutions.get(panel);
  if (!mine.has(def)) mine.set(def, resolveOn(panel, def));
  return mine.get(def);
}
function resolveOn(panel, def) {
  const [root] = panel.objects().roots;
  const paths = stampedPaths(root);
  let found;
  try {
    found = def.parts.map((part) => ({
      ...part,
      nodes: part.nodes.map((node) => {
        try {
          return resolveNode(node, paths);
        } catch (e) {
          throw new Error(`The parts file does not fit this model: part ${part.name}, node ${node}: ${sentence(e.message)}`);
        }
      }),
    }));
  } catch (e) {
    return { error: e.message };
  }
  root.updateMatrixWorld(true);
  const model = new Matrix4().copy(root.matrixWorld).invert();
  const parts = found.map(({ name, nodes, pivot, mirror: partner, axes }) => ({
    name,
    nodes,
    pivot,
    mirror: partner ?? null,
    axes: partAxes(pointsOf(root, nodes, model), pivot, axes),
  }));
  return { mirrorX: def.mirrorX === true, parts, byName: new Map(parts.map((p) => [p.name, p])) };
}

// the points of the meshes under a part's nodes in the model's own space ([x, y, z]), at most SAMPLES of each mesh,
// evenly spaced through it
function pointsOf(root, nodes, model) {
  const points = [];
  const point = new Vector3();
  for (const path of nodes) {
    objectAt(root, path)?.traverse((o) => {
      const position = o.isMesh && o.geometry.attributes.position;
      if (!position) return;
      const matrix = model.clone().multiply(o.matrixWorld);
      const step = Math.ceil(position.count / SAMPLES);
      for (let i = 0; i < position.count; i += step) points.push(point.fromBufferAttribute(position, i).applyMatrix4(matrix).toArray());
    });
  }
  return points;
}

// the parts a panel moves, sent so that only the newest waits while one is on its way (as the panels' cameras are)
const senders = new WeakMap();
export function sendParts(panel, list) {
  if (!senders.has(panel)) senders.set(panel, { next: null, busy: false });
  const sender = senders.get(panel);
  sender.next = list;
  if (sender.busy) return;
  sender.busy = true;
  (async () => {
    while (sender.next) {
      const sent = sender.next;
      sender.next = null;
      // a frame that fails stops the view where the next camera's frame fails (Panels.jsx)
      await panel.setParts(sent).catch(() => {});
    }
    sender.busy = false;
  })();
}

// what the read of the parts file with that hash holds (readParts): {promise, def?, error?, failed?}; undefined before
// it is asked for
export const partsRead = (hash) => files.get(hash);

// Sends the Adjust draft under `key` as a thread on its version, once (send.js sendOnce). Its anchor is anchorOf(draft)
// while no Send of it got no answer, else the one that Send went with (the change cannot move meanwhile); its text
// the note, else adjustBody. Answers the thread.
export async function sendAdjust(key, actions, anchorOf) {
  const draft = api.drafts.peek(key);
  const anchor = draft.data?.unanswered && draft.anchor ? draft.anchor : anchorOf(draft);
  return sendOnce(key, actions, { anchor, body: draft.body.trim() ? draft.body : adjustBody(anchor.adjust) });
}
