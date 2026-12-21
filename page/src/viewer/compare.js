// The compare modes and the panels' sources (ui-spec.md section 18, Panels and Compare modes). The modes need exactly 2
// panels and are all DOM compositing or kit layers, touching no renderer's state:
//   Wipe   B's canvas over A's, clip-path: inset(0 0 0 <x>%) from the divider at x %, A's clipped to the other side; two
//          panels of one scissored group (viewer/renderers.js) share one canvas, and there the clips are the panels'
//          scissor rectangles
//   Flip   one panel at a time (Space): the other's clip is empty
//   Ghost  B's model in A's look as a kit layer in A's one render call (render/panel.js setGhost); B shows nothing
//   Onion  (pictures) B over A at the onion slider's opacity
//   Diff   (pictures) B over A in difference blending
// The 2D viewer stacks its panels' own viewers for them (image/stack.js); viewer/CompareControls.jsx draws the toolbar's
// control, the wipe divider and the flip's Chip for both viewers.
// This file has no three in it: Asset.jsx reads and writes the sources too, outside the 3D chunk.
import { firstPicture } from "../image/pictures.js";

// the modes by the content's kind, [id, name] (the 2D viewer's off is Side by side); url.js reads `cmp` against the
// content's list
export const MODES_OF = {
  model: [
    ["off", "Off"],
    ["wipe", "Wipe"],
    ["flip", "A/B flip"],
    ["ghost", "Ghost"],
  ],
  image: [
    ["off", "Side by side"],
    ["wipe", "Wipe"],
    ["flip", "A/B flip"],
    ["onion", "Onion skin"],
    ["diff", "Difference"],
  ],
  // a video and the version compared with it (?vs=, as a video shows in one panel) on one transport
  // (video/VideoViewer.jsx)
  video: [
    ["off", "Side by side"],
    ["wipe", "Wipe"],
    ["flip", "A/B flip"],
    ["diff", "Difference"],
  ],
};
export const modeIdsOf = (kind) => (MODES_OF[kind] ?? MODES_OF.model).map(([id]) => id);

// the viewer whose modes an asset's kind compares in: a scene's is the 3D viewer's; a kind not here has no modes
const MODES_KIND = { model: "model", scene: "model", image: "image", video: "video" };

// The comparison Alert's words (Compare.jsx VsAlert) for an asset of `kind` whose address has the compare mode `cmp`
// (null without one): the mode by its name, as the viewer's Compare control names it, side by side for none and off.
export function compareWords(kind, cmp) {
  const name = MODES_OF[MODES_KIND[kind]]?.find(([id]) => id === cmp && id !== "off")?.[1];
  return `Review shows the two ${name ? `in ${name} mode` : "side by side"}; comments stay on the version on screen.`;
}

// The address's compare mode, `cmp` (null without one), which a viewer writes with history.replaceState: viewer/url.js
// and video/address.js tell `addressWritten()` after each write, and `onAddressWritten(change)`, a
// useSyncExternalStore subscription, calls `change` then, and on Back and Forward and the page's own moves.
const WRITTEN = "spiffa:address";
// (a page only: the unit tests write the address on a stand-in history and location, with no window to tell)
export const addressWritten = () => globalThis.dispatchEvent?.(new Event(WRITTEN));
export const addressCmp = () => new URLSearchParams(location.search).get("cmp");
export function onAddressWritten(change) {
  addEventListener(WRITTEN, change);
  addEventListener("popstate", change);
  return () => {
    removeEventListener(WRITTEN, change);
    removeEventListener("popstate", change);
  };
}
// the divider's place when Wipe starts, and its step from the keyboard, in % of the panels' width
export const WIPE_START = 50;
export const WIPE_STEP = 5;

// the panels' labels, A to D
export const LABELS = ["A", "B", "C", "D"];

// The part of each panel's width that shows, [from, to] as fractions, for A and B in mode `cmp` ('off', 'wipe', 'flip',
// 'ghost'): the wipe divider at `wipe` %, `flipped` while Flip shows B.
export function clips(cmp, { wipe = WIPE_START, flipped = false } = {}) {
  const x = Math.min(100, Math.max(0, wipe)) / 100;
  if (cmp === "wipe") return [[0, x], [x, 1]];
  if (cmp === "flip") return flipped ? [[0, 0], [0, 1]] : [[0, 1], [0, 0]];
  if (cmp === "ghost") return [[0, 1], [0, 0]];
  return [[0, 1], [0, 1]];
}

// a clip as the CSS and the attribute of the element that holds a panel's canvases (renderers.js reads it back)
const percent = (fraction) => `${Math.round(fraction * 10000) / 100}%`;
const inset = (fraction) => (fraction === 0 ? "0" : percent(fraction));
export function clipProps([from, to]) {
  const whole = from === 0 && to === 1;
  return {
    style: whole ? undefined : { clipPath: to <= from ? "inset(0 0 0 100%)" : `inset(0 ${inset(1 - to)} 0 ${inset(from)})` },
    "data-clip": `${from},${to}`,
  };
}

// the clip of the panel whose canvas is `canvas`, [from, to]: the whole width where none is set
export function clipOf(canvas) {
  const held = canvas.closest("[data-clip]")?.dataset.clip;
  const [from, to] = (held ?? "0,1").split(",").map(Number);
  return [from, to];
}

// ---- A panel's source: {asset, version, role, profile}, and a picture's {asset, version, role, profile: '', name}

// the kinds of asset whose versions a model's panel shows: a model's, and an image's picture (in the role image)
export const PANEL_KINDS = ["model", "image"];
// the kinds of asset whose versions the viewer of each kind with one shows as its panels (a scene's: its own draw
// lists, ui-spec.md section 19, Compare); a version of any other kind compared with it shows beside the viewer
export const PANEL_KINDS_OF = { model: PANEL_KINDS, scene: ["scene"], image: ["image"] };

// p1…p4 in the address: <slug>~<n>~<role>~<profile> (no slug, role or profile id holds ~; roles keep their `:`), with
// profile as url.js has it (three, <id>, <id>:<build>, reviewed); a picture's names its file, as a version can hold
// several of one role: <slug>~<n>~<role>~~<name>, the profile slot empty and the file's name in a fifth field, with
// its % and ~ percent-encoded. null for a value that is neither.
const nameParam = (name) => name.replace(/%/g, "%25").replace(/~/g, "%7E");
function nameOf(param) {
  try {
    return decodeURIComponent(param);
  } catch {
    return null;
  }
}
export function parseSource(value) {
  const parts = (value ?? "").split("~");
  if (parts.length !== 4 && parts.length !== 5) return null;
  const [asset, n, role, profile, param] = parts;
  if (!asset || !/^\d+$/.test(n) || Number(n) < 1 || !role) return null;
  if (parts.length === 4) return profile ? { asset, version: Number(n), role, profile } : null;
  const name = nameOf(param);
  return !profile && name ? { asset, version: Number(n), role, profile: "", name } : null;
}
export const sourceParam = ({ asset, version, role, profile, name }) =>
  name ? `${asset}~${version}~${role}~~${nameParam(name)}` : `${asset}~${version}~${role}~${profile}`;

// What Asset.jsx compareWith writes as p2 for version `version` of `asset`, an asset of kind `kind`, compared in the
// viewer of kind `view`: its panel source, or null when that version shows beside the viewer (?vs=). `role` is the draw
// list's role the scene view shows (?role=); `readVersion(asset, version)` reads a version's detail, for a source that
// names one of its files. Asset.jsx asks only this, so a kind's source is filled in here (and in its PANEL_KINDS_OF),
// never in Asset.jsx.
export async function panelSource({ view, asset, version, kind, role }, readVersion) {
  if (!PANEL_KINDS_OF[view]?.includes(kind)) return null;
  if (kind === "image") return imageSource({ asset, version }, readVersion);
  return sourceParam({ asset, version, role: kind === "scene" ? (role ?? "scene") : kind, profile: "three" });
}

// A picture's panel source, in both viewers: the version's first picture (image/pictures.js firstPicture), read through
// `readVersion`, by its name, as a version may hold several pictures of one role; the four-field
// <slug>~<n>~image~three (the role's first picture) for a version without one, which both viewers still read.
export async function imageSource({ asset, version }, readVersion) {
  const file = firstPicture(await readVersion(asset, version));
  return file ? sourceParam({ asset, version, role: file.role, profile: "", name: file.name }) : sourceParam({ asset, version, role: "image", profile: "three" });
}

// the `vs` key in the address, a comparison (Asset.jsx) that the viewer reads as panel B (url.js): <n> a version of the
// asset on screen, <slug>@<n> one of another asset. parseVs answers {asset (null: the asset on screen), version}, null
// for a value that is neither; vsParam writes version `version` of `asset` beside the asset on screen, `slug`.
export function parseVs(value) {
  const m = (value ?? "").match(/^(?:(.+)@)?(\d+)$/);
  return m ? { asset: m[1] ?? null, version: Number(m[2]) } : null;
}
export const vsParam = (slug, asset, version) => (asset === slug ? String(version) : `${asset}@${version}`);
