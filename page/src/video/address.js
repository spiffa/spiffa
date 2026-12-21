import { addressWritten, modeIdsOf } from "../viewer/compare.js";
import { GUIDES, ZONE, zoneId } from "./guides.js";

// The video viewer's part of the address (ui-spec.md section 33; docs/automation.md "A video's keys"), its own, as a
// video shows in one panel and url.js's state is the 3D viewer's: the file shown, `file` (<role>:<name>, views/index.js
// fileParam), the frame shown, `f`, the In and Out frames, `in` and `out`, `loop=1`, and with a comparison (?vs=) its
// mode `cmp` and the wipe divider's place `wipe`, and the guides shown, `g`, so a reload and a copied link show the
// same. Every other key of the address is left as it is.

const GUIDE_IDS = GUIDES.map(([id]) => id);
// the wipe divider's place without `wipe`, the middle
const WIPE_MIDDLE = 0.5;

// a frame of the address: a whole number from 0, else null
function frameOf(value) {
  if (value === null || !/^\d+$/.test(value)) return null;
  return Number(value);
}

// the wipe's place: a fraction 0–1, else the middle
function wipeOf(value) {
  const v = value !== null && /^\d*\.?\d+$/.test(value) ? Number(value) : NaN;
  return v >= 0 && v <= 1 ? v : WIPE_MIDDLE;
}

// a zone's name as g holds it, percent-encoded so a comma or a % in it survives; null for one that is not
function zoneName(param) {
  try {
    return decodeURIComponent(param) || null;
  } catch {
    return null;
  }
}

// g's guides in its order, each once: the known ids and zone:<name>, anything else dropped
function guidesOf(value) {
  const out = [];
  for (const part of (value ?? "").split(",")) {
    const name = part.startsWith(ZONE) ? zoneName(part.slice(ZONE.length)) : null;
    const id = GUIDE_IDS.includes(part) ? part : name && zoneId(name);
    if (id && !out.includes(id)) out.push(id);
  }
  return out;
}

// The address's video keys from `search` (location.search): {file, f, in, out, loop, cmp, wipe, g}; file null for the
// version's first video file, f 0 without one, in and out null without them (an Out before In is dropped), loop a
// boolean, cmp one of compare.js modeIdsOf("video") ('off' without one), wipe 0–1 (0.5 without one), g the guides'
// ids (none: []).
export function readVideoAddress(search) {
  const q = new URLSearchParams(search);
  const [inAt, outAt] = [frameOf(q.get("in")), frameOf(q.get("out"))];
  const cmp = q.get("cmp");
  return {
    file: q.get("file") || null,
    f: frameOf(q.get("f")) ?? 0,
    in: inAt,
    out: outAt !== null && (inAt === null || outAt >= inAt) ? outAt : null,
    loop: q.get("loop") === "1",
    cmp: modeIdsOf("video").includes(cmp) ? cmp : "off",
    wipe: wipeOf(q.get("wipe")),
    g: guidesOf(q.get("g")),
  };
}

// how each key is written, null to leave it out of the address
const WRITE = {
  file: (v) => v || null,
  f: (v) => (v ? String(v) : null),
  in: (v) => (v === null || v === undefined ? null : String(v)),
  out: (v) => (v === null || v === undefined ? null : String(v)),
  loop: (v) => (v ? "1" : null),
  cmp: (v) => (v && v !== "off" ? v : null),
  wipe: (v) => {
    const at = Math.round(v * 100) / 100;
    return at === WIPE_MIDDLE ? null : String(at);
  },
  g: (v) => (v.length ? v.map((id) => (id.startsWith(ZONE) ? zoneId(encodeURIComponent(id.slice(ZONE.length))) : id)).join(",") : null),
};

// Writes `patch`, some of {file, f, in, out, loop, cmp, wipe, g}, into the address with history.replaceState, keeping
// its other keys and its hash; a key not of these is not written. Asset.jsx's comparison Alert hears of it
// (compare.js addressWritten).
export function writeVideoAddress(patch) {
  const q = new URLSearchParams(location.search);
  for (const [key, value] of Object.entries(patch)) {
    if (!Object.hasOwn(WRITE, key)) continue;
    const written = WRITE[key](value);
    if (written === null) q.delete(key);
    else q.set(key, written);
  }
  const search = q.toString();
  history.replaceState(history.state, "", `${location.pathname}${search ? `?${search}` : ""}${location.hash}`);
  addressWritten();
}
