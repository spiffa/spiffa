// The video content (ui-spec.md section 33, Notes; viewer/content.js): how a spot of a video is noted. The video
// viewer (video/VideoViewer.jsx) hosts its notes through useNotes.js, as the 2D viewer does a picture's, with each
// panel's host: {label, box (the frame area), panel (a flat panel handle, viewer/flat-panel.js), handle (VideoPanel's
// frame transform: imageToScreen and screenToImage, 0–1 of the frame ↔ CSS pixels, size the frame's [w, h] pixels and
// capture({width, height})), file, role, roles, inner, frame (the frame it shows now), rate ([num, den], its review
// rate), count (its frames), range ([first, last], its In–Out in its own frames, or null), several (whether its file's
// role holds more than one file)}. A spot is a frame, or the In–Out range, with a point or a rectangle of the frame,
// 0–1 across and down it (internal/media anchor.go VideoAnchor); its pins and marks show only while the panel shows a
// frame inside the note's range.

import { composePanels, PICTURE_LEAST } from "../../notes/compose.js";
import { formatTime, frameAt, frameSeconds } from "../../media/time.js";

// the placements (Thread.placement) that carry a note onto the version on screen
const CARRIED = ["current", "moved", "outdated"];
const clamp = (v) => Math.min(1, Math.max(0, v));
const time = (n, rate) => formatTime(frameSeconds(n, rate));

// whether frame n is inside an anchor's frames
export const within = (anchor, n) => Array.isArray(anchor?.frames) && Number.isInteger(n) && n >= anchor.frames[0] && n <= anchor.frames[1];
// the point of an anchor a pin shows at: its point, or its rectangle's middle; null for a range alone
const spotOf = (anchor) => anchor.point ?? (anchor.rect && [anchor.rect[0] + anchor.rect[2] / 2, anchor.rect[1] + anchor.rect[3] / 2]) ?? null;

// the anchor of a spot (`spot`, {point} or {rect}) on panel `view`'s video: its file's name when its role holds
// several, the frames (the panel's In–Out range while one is set, else the frame `frame`), the panel's review rate,
// and the page's {asset, version} for a compare panel's
const anchorOf = (spot, frame, { view, page }) => ({
  kind: "video",
  ...(view.several && { name: view.file.name }),
  frames: view.range ?? [frame, frame],
  rate: view.rate,
  ...spot,
  ...(page && { page }),
});

// hit(view, x, y) → {frame, point} where (x, y), CSS pixels from the panel's top left, is on the frame it shows (point
// 0–1 of the frame); null off it, the letterbox included
function hit(view, x, y) {
  if (!view?.handle) return null;
  const [px, py] = view.handle.screenToImage([x, y]);
  return px >= 0 && px <= 1 && py >= 0 && py <= 1 ? { frame: view.frame, point: [px, py] } : null;
}

// a spot in words, as the composer's title ends: "on 00:05.000 · frame 120", or for a range "on 00:05.000–00:07.458"
function describe({ frames: [first, last], rate }) {
  return first === last ? `on ${time(first, rate)} · frame ${first}` : `on ${time(first, rate)}–${time(last, rate)}`;
}

// rectAnchor(rect, ctx) → the anchor of a rectangle note, [x, y, w, h] (0–1, cut to the frame) at the frame the panel
// shows; null for one with nothing of the frame in it
function rectAnchor([x, y, w, h], ctx) {
  const [x0, y0, x1, y1] = [clamp(x), clamp(y), clamp(x + w), clamp(y + h)];
  return x1 > x0 && y1 > y0 ? anchorOf({ rect: [x0, y0, x1 - x0, y1 - y0] }, ctx.view.frame, ctx) : null;
}

// screenshotAnchor({view, image, panels}) → a Screenshot's anchor: the first panel's file and the frame it shows, and in
// `screenshot` the picture's size in pixels (`image`) and each panel shown ({view (its host), source, label, place})
// with its version's file and its place in the picture, [x, y, w, h] (0–1), as capture composed it
function screenshotAnchor({ view, image, panels }) {
  return {
    kind: "video",
    ...(view.several && { name: view.file.name }),
    frames: [view.frame, view.frame],
    rate: view.rate,
    screenshot: {
      image,
      panels: panels.map(({ view: h, source, label, place }) => ({ label, asset: source.asset, version: source.version, role: h.file.role, name: h.file.name, rect: place })),
    },
  };
}

// ---- Screenshot (ui-spec.md section 33, Notes): the exact frame each panel shows, side by side at one height, at least
// 1400 px on the picture's long side, labelled in a comparison

// shotPlan(views) → {image, places, sizes}: each panel's frame ([w, h] pixels, views' handle.size) at the first's
// height, scaled up together until the picture's long side is at least 1400 px; places each one's [x, y, w, h] (0–1)
function shotPlan(views) {
  const [, height] = views[0].handle.size;
  const widths = views.map(({ handle: { size: [w, h] } }) => (w * height) / h);
  const k = Math.max(1, PICTURE_LEAST / Math.max(height, widths.reduce((a, b) => a + b, 0)));
  const sizes = widths.map((w) => [Math.round(w * k), Math.round(height * k)]);
  const total = sizes.reduce((sum, [w]) => sum + w, 0);
  let left = 0;
  const places = sizes.map(([w]) => {
    const place = [left / total, 0, w / total, 1];
    left += w;
    return place;
  });
  return { image: [total, sizes[0][1]], places, sizes };
}

// capture(panels) → {image, places, data, picture}: the Screenshot of the panels shown ([{view, source, label}]) at
// this moment (shotPlan's size and places; its draft keeps each panel's frame, data.frames, so a pin finds its frame:
// shotPin), and `picture`, the promise of its PNG
function capture(panels) {
  const views = panels.map((p) => p.view);
  const { image, places, sizes } = shotPlan(views);
  const frames = views.map((v) => v.frame);
  return { image, places, data: { frames }, picture: shoot(panels, sizes) };
}
async function shoot(panels, sizes) {
  const images = [];
  try {
    for (const [i, { view }] of panels.entries()) {
      const [width, height] = sizes[i];
      images.push(await createImageBitmap((await view.handle.capture({ width, height })).blob));
    }
    const canvas = composePanels(
      images,
      panels.map((p) => p.label),
      sizes[0][1] / panels[0].view.box.clientHeight,
    );
    return await new Promise((resolve, reject) => canvas.toBlob((png) => (png ? resolve(png) : reject(new Error("The picture could not be made."))), "image/png"));
  } finally {
    for (const bitmap of images) bitmap.close();
  }
}

// shotPin(anchor, frames, [x, y]) → {panel, pin}: a pin at (x, y) of a Screenshot's picture (its pixels) is on the
// panel whose place holds it, its pin the frame that panel showed (`frames`, the draft's data.frames) and the point of
// it there ({frame, point}, 0–1); pin null without the frames (a Screenshot made elsewhere)
function shotPin({ screenshot }, frames, [x, y]) {
  const [width, height] = screenshot.image;
  const [u, v] = [x / width, y / height];
  const panel = Math.max(
    0,
    screenshot.panels.findLastIndex(({ rect: [rx, , rw] }) => u >= rx - 1e-9 && u <= rx + rw + 1e-9),
  );
  const [rx, ry, rw, rh] = screenshot.panels[panel].rect;
  const frame = frames?.[panel];
  if (!Number.isInteger(frame)) return { panel, pin: null };
  return { panel, pin: { frame, point: [clamp((u - rx) / rw), clamp((v - ry) / rh)] } };
}

// whether a panel's source ({asset, version, role, name}) shows a file ({asset, version, role, name}: role or name
// empty for any; a note names its file only when its role holds several)
const showsFile = (source, file) =>
  source.asset === file.asset && source.version === file.version && (!file.role || source.role === file.role) && (!file.name || source.name === file.name);

// anchorOn(t, source, {sources, onScreen}) → the anchor a note `t` (Thread.jsx threadOf) shows at on the panel of
// `source` among the panels' `sources`, whatever frame it shows, or null where it does not show there: on the panels
// that show the file it was made on; while none does, carried by its placement onto the version on screen's panels of
// that file's role (the server places a note on the file of its role, internal/service media_place.go), at its
// placedAnchor when it has one (a moved note's frames). A Screenshot shows only its pins (pinPoint's mark).
export function anchorOn(t, source, { sources = [], onScreen } = {}) {
  if (t.anchor?.kind !== "video" || t.anchor.screenshot) return null;
  const file = { asset: t.asset, version: t.version, role: t.fileRole, name: t.anchor.name };
  if (showsFile(source, file)) return t.anchor;
  const carried =
    CARRIED.includes(t.placement) &&
    source.asset === onScreen?.asset &&
    source.version === onScreen.version &&
    (!file.role || source.role === file.role) &&
    !sources.some((s) => showsFile(s, file));
  return carried ? (t.placedAnchor ?? t.anchor) : null;
}

// noteFileKey(t, version) → the file a video note `t` was made on as ?file= names it (views/index.js fileParam,
// <role>:<name>), or null when it cannot be told: the file of its role named by its anchor, else that role's only video
// file in `version` (the note's version, {files}; an anchor names its file only when the role holds several)
export function noteFileKey(t, version) {
  if (!t.fileRole) return null;
  if (t.anchor?.name) return `${t.fileRole}:${t.anchor.name}`;
  const of = (version?.files ?? []).filter((f) => f.role === t.fileRole && f.mime?.startsWith("video/"));
  return of.length === 1 ? `${t.fileRole}:${of[0].name}` : null;
}

// pinPoint(t, source, {sources, onScreen, mark, draft, view}) → [x, y] (0–1 of the frame) where a note's pin shows on
// the panel of `source`, or null: its point, or its rectangle's middle, at the anchor anchorOn gives (placedAnchor's
// frames for a moved note), and only while the frame the panel shows (`view.frame`) is inside the note's frames; a
// Screenshot's pin (`mark` {n, panel, pin}) on the panel that shows its panel's file, at its frame. The note being
// written (`draft`) shows on its own panel inside its frames.
function pinPoint(t, source, { sources = [], onScreen, mark, draft, view } = {}) {
  const frame = view?.frame;
  if (draft) return within(t.anchor, frame) ? spotOf(t.anchor) : null;
  const { screenshot } = t.anchor;
  if (screenshot) {
    const panel = mark?.pin ? screenshot.panels[mark.panel] : null;
    return panel && showsFile(source, panel) && mark.pin.frame === frame ? mark.pin.point : null;
  }
  const anchor = anchorOn(t, source, { sources, onScreen });
  return anchor && within(anchor, frame) ? spotOf(anchor) : null;
}

// markersOf(threads, rate) → the timeline's thread markers (ui-spec.md section 33, Timeline): [{id, n, first, last,
// state}] for each note on a video among `threads` (the panel's, oldest first), numbered as its pins are (Thread.jsx
// noteNumbers: 1 on, in the order of the threads), its frames those it shows at (placedAnchor's when it has one,
// counted on the timeline's `rate` by their time when the note's rate differs) and its state, 'outdated', 'moved',
// 'resolved' or 'open'
export function markersOf(threads, rate) {
  let n = 0;
  return threads.flatMap((t) => {
    if (t.anchor?.kind !== "video") return [];
    n++;
    const anchor = t.placedAnchor ?? t.anchor;
    if (!Array.isArray(anchor.frames)) return [];
    const [num, den] = anchor.rate ?? rate;
    const same = num * rate[1] === rate[0] * den;
    const [first, last] = anchor.frames.map((f) => (same ? f : frameAt(frameSeconds(f, [num, den]), rate)));
    const state = t.placement === "outdated" ? "outdated" : t.placement === "moved" ? "moved" : t.resolved ? "resolved" : "open";
    return [{ id: t.id, n, first, last, state }];
  });
}

// media(ctx) → how a note's marks are kept and drawn on the panel of ctx.view: in the frame's 0–1 units, so they stay
// on the frame however large it shows
function media({ view }) {
  const { handle } = view;
  return { toScreen: (p) => handle.imageToScreen(p), toMedia: (p) => handle.screenToImage(p), space: "frame" };
}

export const video = {
  kind: "video",
  urlKeys: ["file", "f", "in", "out", "loop", "cmp", "wipe", "g"],
  // a note's picture is the server's frame of its first frame (GET /api/threads/{id}/preview), never one the page takes
  preview: false,
  noteKinds: ["pin", "rectangle"],
  words: {
    missed: "Click on the frame to pin a note",
    empty: "Nothing shows yet: take the screenshot once the frame is drawn",
    off: "Off the frame: what's here",
  },
  hit,
  describe,
  pinAnchor: (h, ctx) => anchorOf({ point: h.point }, h.frame, ctx),
  rectAnchor,
  screenshotAnchor,
  capture,
  shotPin,
  screenshotPin: (h) => ({ frame: h.frame, point: h.point }),
  pinPoint,
  media,
};
