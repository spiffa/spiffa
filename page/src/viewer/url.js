// The 3D viewer's state in the page's address (ui-spec.md section 18): every view setting is a URL
// parameter, so a reload, a copied link and capture mode show the same view. readViewState(search, keys) reads it;
// writeViewState(state, keys) writes it with history.replaceState, keeping the hash (a thread's #t-<id8>), the history
// entry's state and every query key the viewer does not own (Asset.jsx's vs and from, among others). A value the
// viewer cannot use reads as its default, and a default is left out of the address. Each feature's keys are one block
// in each function. `keys` are the keys the content on screen owns (viewer/content.js urlKeys): each is read into the
// state under its own name as the address has it (null when absent), and written back from there (null leaves it
// out); a key neither the viewer nor its content owns is not read, and stays in the address as it was.
import { FARTHEST, OVERRIDES } from "../render/constants.js";
import { fromBase64url, toBase64url } from "./base64url.js";
import { addressWritten, modeIdsOf, parseSource, parseVs, sourceParam } from "./compare.js";
import { FIT_HEIGHTS } from "./fit.js";
import { decodeLine, encodeLine } from "./lineup.js";
import { decodeStand, encodeStand } from "./stand.js";

// `ps`: the settings that differ from the profile's defaults, base64url JSON of an object
function settingsOf(ps) {
  try {
    const settings = JSON.parse(fromBase64url(ps));
    return settings && typeof settings === "object" && !Array.isArray(settings) ? settings : {};
  } catch {
    return {};
  }
}

// `cam`: px,py,pz,tx,ty,tz,fov in metres and degrees, 3 decimals, then for a camera that keeps one (a map's) its
// orthographic height in metres: a camera whose place is its target, whose field of view is outside (0°, 180°) or
// whose height is not above 0 is none
const decimals = (v) => (Math.round(v * 1000) / 1000 + 0).toFixed(3);
const camWords = ({ position, target, fov, height }) => [...position, ...target, fov, ...(height === undefined ? [] : [height])].map(decimals).join(",");
function cameraOf(cam) {
  const v = (cam ?? "").split(",").map((word) => (word.trim() === "" ? NaN : Number(word)));
  if ((v.length !== 7 && v.length !== 8) || !v.every(Number.isFinite) || !(v[6] > 0 && v[6] < 180)) return null;
  const [position, target] = [v.slice(0, 3), v.slice(3, 6)];
  if (position.every((p, i) => p === target[i]) || (v.length === 8 && !(v[7] > 0))) return null;
  return v.length === 8 ? { position, target, fov: v[6], height: v[7] } : { position, target, fov: v[6] };
}

// `d`: the viewing distance, metres from the bounds' centre along the view, from DISTANCE.min to FARTHEST in steps of
// DISTANCE.step
export const DISTANCE = { min: 1, step: 0.5 };
function distanceOf(d) {
  const v = Number(d ?? "");
  if (d === "" || !(v >= DISTANCE.min && v <= FARTHEST)) return null;
  return Math.round(v / DISTANCE.step) * DISTANCE.step;
}
// the Distance slider's farthest: 30 m, or 1.2 times where the game's choice changes (farAt, render/lod.js) when the
// profile reports one, never past FARTHEST
export const distanceMax = (farAt) => Math.min(FARTHEST, Math.max(30, farAt ? Math.ceil(1.2 * farAt) : 0));

// `cut`: the section, <axis>:<offset>[:flip][:caps], the axis x, y or z (glTF's), the offset in metres along it (3
// decimals), flip and caps in any order
const AXES = ["x", "y", "z"];
const FLAGS = ["flip", "caps"];
function cutOf(cut) {
  const [axis, offset, ...flags] = (cut ?? "").split(":");
  const valid = AXES.includes(axis) && /^-?\d+(\.\d+)?$/.test(offset ?? "") && flags.every((f) => FLAGS.includes(f)) && new Set(flags).size === flags.length;
  return valid ? { axis, offset: Number(offset), flip: flags.includes("flip"), caps: flags.includes("caps") } : null;
}
const cutWords = ({ axis, offset, flip, caps }) => [axis, decimals(offset), ...(flip ? ["flip"] : []), ...(caps ? ["caps"] : [])].join(":");

// `t`: seconds into the clip, at least 0; `speed`: 0.25 or 0.5 (absent: 1); `mo`: base64url JSON of morph weights by
// name, each 0 to 1 (others are left out)
const timeOf = (t) => (Number(t) >= 0 ? Number(t) : 0);
const SPEED_WORDS = ["0.25", "0.5"];
function weightsOf(mo) {
  const weights = settingsOf(mo);
  return Object.fromEntries(Object.entries(weights).filter(([, w]) => typeof w === "number" && w >= 0 && w <= 1));
}

// `concept`: the concept picture's opacity, 0 to 1 in steps of 0.05 (absent: the picture is off)
export const CONCEPT_OPACITY = 0.5;
function conceptOf(concept) {
  const v = Number(concept ?? "");
  return concept === null || concept === "" || !(v >= 0 && v <= 1) ? null : Math.round(v * 20) / 20;
}

// `kind` is the content's (viewer/content.js kind), whose compare modes `cmp` may name (compare.js MODES_OF)
export function readViewState(search, keys = [], kind = "model") {
  const q = new URLSearchParams(search);
  const state = {};

  // the level shown (model, lod:<name>: a level key, ui-spec.md section 18, LOD levels) or the file (variant:<x>), the
  // look (three, <id>, <id>:<build>, reviewed: profile-choice.js; none: the asset's own, else its default) and its
  // settings, the override view, ortho, the camera, the UV layout
  state.role = q.get("role") || "model";
  state.profile = q.get("profile") || null;
  state.settings = settingsOf(q.get("ps") ?? "");
  state.override = OVERRIDES.includes(q.get("o")) ? q.get("o") : "none";
  state.ortho = q.get("ortho") === "1";
  state.camera = cameraOf(q.get("cam"));
  state.uv = q.get("uv") === "1";

  // a done light copy in place of the original, on any listener (server pictures; light-copy.js)
  state.copy = q.get("copy") === "1";

  // As in the game (lod=game) or Auto (lod=auto; role stays for when either is turned off), the viewing distance, the
  // section ({axis, offset, flip, caps}, or null) and the turntable
  state.lod = ["game", "auto"].includes(q.get("lod")) ? q.get("lod") : null;
  state.distance = distanceOf(q.get("d"));
  state.cut = cutOf(q.get("cut"));
  state.turn = q.get("turn") === "1";

  // the panels (1-4), the compare mode with 2 of them, and each panel's source as p1…p4 (compare.js parseSource; null:
  // the version on screen, in the view's role and look); the older `vs` key, read only while p2 is absent, is panel B:
  // that version's model in Three.js, of this asset (asset null) or another (<slug>@<n>), which the 2D viewer shows as
  // its first picture
  state.panels = /^[1-4]$/.test(q.get("panels") ?? "") ? Number(q.get("panels")) : 1;
  state.cmp = modeIdsOf(kind).includes(q.get("cmp")) ? q.get("cmp") : "off";
  state.sources = [1, 2, 3, 4].map((i) => parseSource(q.get(`p${i}`)));
  const vs = parseVs(q.get("vs"));
  if (!state.sources[1] && vs?.version > 0) {
    state.panels = Math.max(state.panels, 2);
    state.sources[1] = { ...vs, role: "model", profile: "three" };
  }

  // the animation (ui-spec.md section 25): the clip (null: the rest pose) at t seconds, playing, its speed and loop,
  // the shapes (manual; null: the look's rules where the look has them) and the sliders' weights
  state.clip = q.get("clip") || null;
  state.t = state.clip ? timeOf(q.get("t")) : 0;
  state.play = state.clip !== null && q.get("play") === "1";
  state.speed = SPEED_WORDS.includes(q.get("speed")) ? Number(q.get("speed")) : 1;
  state.loop = q.get("loop") !== "0";
  state.shapes = q.get("shapes") === "manual" ? "manual" : null;
  state.mo = weightsOf(q.get("mo") ?? "");

  // what the Show popover draws over the model (ui-spec.md section 26): the Rig X-ray, and the concept picture at its
  // opacity (null: off)
  state.xray = q.get("xray") === "1";
  state.concept = conceptOf(q.get("concept"));
  // the 1.8 m figure beside the model, and Size: the model fitted to a figure's height or 1 m (fit.js; null: as
  // published)
  state.figure = q.get("figure") === "1";
  state.fit = Object.hasOwn(FIT_HEIGHTS, q.get("fit") ?? "") ? q.get("fit") : null;

  // the named view chosen in Views (views.js; a scene's camera chosen in Cameras), or 1–9 the bookmark recalled
  // (bookmarks.js), dropped once the camera moves off it (ui-spec.md section 27)
  state.preset = q.get("preset") || null;

  // the models lined up in panel A (lineup.js: the members, base64url JSON; null for none; ui-spec.md section 28)
  state.line = decodeLine(q.get("line"));

  // the stand of trees drawn round the model (stand.js: {count, from, seed, sway}, base64url JSON; null for none;
  // ui-spec.md section 28)
  state.stand = decodeStand(q.get("stand"));

  // the content's own keys, as the address has them
  for (const key of keys) state[key] = q.get(key) || null;

  return state;
}

// a query value as one writes it by hand: only what would break the query is escaped, so `role=lod:far`,
// `cam=1.000,…` and `vs=char-07@2` stay readable
const escaped = (v) => encodeURIComponent(v).replace(/%(3A|2C|40|2F)/g, (m) => decodeURIComponent(m));

// the address's query for `state` over the query `search`, whose keys the viewer does not own it keeps (writeViewState)
function queryOf(state, keys, search) {
  const q = new URLSearchParams(search);
  const put = (key, value) => (value === null ? q.delete(key) : q.set(key, value));

  // the file shown, the look and its settings, the override view, ortho, the camera, the UV layout
  put("role", state.role === "model" ? null : state.role);
  put("profile", state.profile);
  put("ps", Object.keys(state.settings).length ? toBase64url(JSON.stringify(state.settings)) : null);
  put("o", state.override === "none" ? null : state.override);
  put("ortho", state.ortho ? "1" : null);
  put("cam", state.camera && camWords(state.camera));
  put("uv", state.uv ? "1" : null);

  // the light copy asked for
  put("copy", state.copy ? "1" : null);

  // As in the game or Auto, the viewing distance, the section, the turntable
  put("lod", state.lod);
  put("d", state.distance === null ? null : String(state.distance));
  put("cut", state.cut && cutWords(state.cut));
  put("turn", state.turn ? "1" : null);

  // the panels, the compare mode and the sources up to the panels' number, each once its look (a picture: its file) is
  // known; panel B's source takes vs's place
  const written = (source, i) => state.panels > 1 && i < state.panels && Boolean(source?.asset) && Boolean(source.profile || source.name);
  put("panels", state.panels > 1 ? String(state.panels) : null);
  put("cmp", state.panels > 1 && state.cmp !== "off" ? state.cmp : null);
  state.sources.forEach((source, i) => put(`p${i + 1}`, written(source, i) ? sourceParam(source) : null));
  if (written(state.sources[1], 1)) q.delete("vs");

  // the animation
  put("clip", state.clip);
  put("t", state.clip && state.t > 0 ? decimals(state.t) : null);
  put("play", state.clip && state.play ? "1" : null);
  put("speed", state.speed === 1 ? null : String(state.speed));
  put("loop", state.loop ? null : "0");
  put("shapes", state.shapes);
  put("mo", Object.keys(state.mo).length ? toBase64url(JSON.stringify(state.mo)) : null);

  // the Show popover's layers
  put("xray", state.xray ? "1" : null);
  put("concept", state.concept === null ? null : String(state.concept));
  put("figure", state.figure ? "1" : null);
  put("fit", state.fit);

  // the named view
  put("preset", state.preset);

  // the lineup
  put("line", state.line && encodeLine(state.line));

  // the stand
  put("stand", state.stand && encodeStand(state.stand));

  // the content's own keys
  for (const key of keys) put(key, state[key] || null);
  return q;
}

export function writeViewState(state, keys = []) {
  const search = [...queryOf(state, keys, location.search)].map(([key, value]) => `${escaped(key)}=${escaped(value)}`).join("&");
  history.replaceState(history.state, "", `${location.pathname}${search ? `?${search}` : ""}${location.hash}`);
  addressWritten();
}

// Every key of the address the viewer reads (docs/automation.md lists them), and the view state's field of those whose
// field has another name; p1–p4 are the fields sources[0–3]
export const VIEW_KEYS = ["role", "profile", "ps", "o", "ortho", "cam", "uv", "copy", "lod", "d", "cut", "turn", "panels", "cmp", "p1", "p2", "p3", "p4", "vs"]
  .concat(["clip", "t", "play", "speed", "loop", "shapes", "mo", "xray", "concept", "figure", "fit", "preset", "line", "stand"]);
const FIELDS = { ps: "settings", o: "override", cam: "camera", d: "distance" };
const SOURCE_KEY = /^p([1-4])$/;

// patchView(state, patch, keys) → the view state `state` with `patch` (spiffaViewer.setView's) on it: each of its keys
// an address key (VIEW_KEYS, or one of the content's `keys`) or a field of the view state. A key's text, or null, is
// read as the address reads it (a value the viewer cannot use is the default, and null takes the key out, so its field
// is its default); any other value is the field's as it is (p1–p4 a source). A key that is neither fails, naming it,
// and so does a value the address cannot hold (a reload would show another view): the view answered is the one the
// address it writes reads, each number as the address rounds it.
export function patchView(state, patch, keys = []) {
  const fields = Object.fromEntries(VIEW_KEYS.map((key) => [FIELDS[key] ?? key, key]));
  const q = queryOf(state, keys, "");
  const given = {};
  for (const [key, value] of Object.entries(patch)) {
    const address = VIEW_KEYS.includes(key) || keys.includes(key);
    if (!address && !(key in fields)) throw new Error(`setView: no key ${key}`);
    if (address && (typeof value === "string" || value === null)) {
      if (value === null) q.delete(key);
      else q.set(key, value);
    } else {
      given[FIELDS[key] ?? key] = value;
    }
  }
  const next = readViewState(`?${q}`, keys);
  for (const [field, value] of Object.entries(given)) {
    const source = SOURCE_KEY.exec(field);
    if (source) next.sources = next.sources.map((s, i) => (i === Number(source[1]) - 1 ? value : s));
    else next[field] = value;
  }
  // the view as the address it writes reads it: each value given must come back, within the address's rounding
  const held = readViewState(`?${queryOf(next, keys, "")}`, keys);
  for (const [key, value] of Object.entries(patch)) {
    const field = FIELDS[key] ?? key;
    if (!(field in given)) continue;
    const source = SOURCE_KEY.exec(field);
    if (!sameView(source ? held.sources[Number(source[1]) - 1] : held[field], value)) {
      throw new Error(`setView: ${key} cannot be ${JSON.stringify(value)}: the address cannot hold it`);
    }
  }
  return held;
}

// whether a view's value read back from the address is the one given: numbers within the address's 3 decimals
function sameView(held, given) {
  if (typeof held === "number" && typeof given === "number") return Math.abs(held - given) <= 5e-4;
  if (held && given && typeof held === "object" && typeof given === "object") {
    const keys = new Set([...Object.keys(held), ...Object.keys(given)]);
    return [...keys].every((k) => sameView(held[k] ?? null, given[k] ?? null));
  }
  return held === given;
}
