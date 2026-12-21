// The image content (ui-spec.md section 29; viewer/content.js): what the 2D viewer draws, the keys of the address it
// owns, what its keys do, and how a spot of a picture is noted. Viewer.jsx does not draw it: OpenSeadragon
// (image/osd.js) owns the view, so it has no rig and no frame, and image/ImageViewer.jsx hosts its notes through
// useNotes.js with each panel's host: {label, box (the element OpenSeadragon draws in), panel (a flat panel handle:
// project(points), no camera), handle (osd.js openViewer's), pixels ([w, h]), file, role, roles, inner, stopped}. Its
// toolbar, its overlay of rectangle notes and its readout card are the 2D viewer's own (image/Toolbar.jsx,
// image/RectNotes.jsx, image/Readout.jsx).

import { composeView, encodePng, EXACT, shotScale } from "../../image/composeView.js";
import { PICTURE_LEAST } from "../../notes/compose.js";

// `vr`: the view's left, top and width in picture units (0–1 of the picture's width and height), 4 decimals; its height
// follows from the canvas's shape. Three numbers with a width above 0, else none.
const four = (v) => (Math.round(v * 1e4) / 1e4 + 0).toFixed(4);
export const vrWords = ([x, y, w]) => [x, y, w].map(four).join(",");
export function viewOf(vr) {
  const v = (vr ?? "").split(",").map((word) => (word.trim() === "" ? NaN : Number(word)));
  return v.length === 3 && v.every(Number.isFinite) && v[2] > 0 ? v : null;
}

// `tool`: the tool in hand, `pin` or `read` (Read colour) (absent: none)
const TOOLS = ["pin", "read"];
export const toolOf = (tool) => (TOOLS.includes(tool) ? tool : null);

// `ch`: the channel shown, `r`, `g`, `b` or `a` (absent: RGB)
const CHANNEL_KEYS = ["r", "g", "b", "a"];
export const channelOf = (ch) => (CHANNEL_KEYS.includes(ch) ? ch : null);

// `tile`: `1` while the picture is tiled 3 × 3 (absent: once)
export const tiledOf = (tile) => tile === "1";

// `wipe`: the wipe divider's place, and `onion`: panel B's opacity in Onion skin, each a fraction 0–1 (absent: 0.5)
export const HALF = 0.5;
const fractionOf = (v) => (v !== null && v !== "" && Number(v) >= 0 && Number(v) <= 1 ? Number(v) : HALF);
export const wipeOf = fractionOf;
export const onionOf = fractionOf;
// a fraction as the address holds it, 2 decimals; the default is none
export const fractionWords = (v) => (Math.round(v * 100) === HALF * 100 ? null : String(Math.round(v * 100) / 100));

// load(view, source, {signal, at, onViewport}) → Promise<Info | null>: opens source.js pictureSource's dzi or image in
// view.box (osd.js openViewer, loaded with OpenSeadragon on the first open), puts its handle on view.handle, shows `at`
// (a view as vr reads it; none: the picture fitted), and resolves once what shows is drawn: Info is {pixels: [w, h],
// tiles} (whether it draws from zoom tiles); null when `signal` aborted first, which disposes of the viewer, as it does
// later. It fails with OpenSeadragon's words when the source cannot be opened.
async function load(view, source, { signal, at = null, onViewport }) {
  const { openViewer } = await import("../../image/osd.js");
  if (signal.aborted) return null;
  const handle = openViewer(view.box, source, { onViewport });
  view.handle = handle;
  signal.addEventListener("abort", handle.dispose, { once: true });
  return new Promise((resolve, reject) => {
    signal.addEventListener("abort", () => resolve(null), { once: true });
    handle.viewer.addOnceHandler("open-failed", (e) => reject(new Error(e.message)));
    handle.viewer.addOnceHandler("open", () => {
      if (at) handle.setView(at, true);
      const item = handle.viewer.world.getItemAt(0);
      const { x, y } = item.getContentSize();
      item.whenFullyLoaded(() => resolve({ pixels: [x, y], tiles: source.type === "dzi" }));
    });
  });
}

// what the viewer's keys do (viewer/viewer-keys.js, ui-spec.md section 29 Keys) to the canvas's handle: 0 fits the
// picture, 1 shows it 1:1, T switches Tile 3 × 3, I Read colour and Space the A/B flip's panel (`toggles`, {tile, read,
// flip}: flip null while A/B flip is off); whether the key acted
function key(name, handle, toggles) {
  if (name === "0") handle.fit();
  else if (name === "1") handle.oneToOne();
  else if (name === "t") toggles.tile();
  else if (name === "i") toggles.read();
  else if (name === "Space" && toggles.flip) toggles.flip();
  else return false;
  return true;
}

// ---- Notes (ui-spec.md section 29, Notes): a picture's spots are 0–1 points and rectangles of the picture
// (internal/service/image_anchor.go), on the file its panel shows, named by its name, with the picture's size and the
// view they were written in

// the pixel at f (0–1) across n pixels, as the server's words count it: floor(f · n), a rounding error short of an edge
// being that pixel, the last one for the far edge
const pixel = (f, n) => Math.min(Math.floor(f * n + 1e-9), n - 1);
// the corner past a rectangle's far edge, in pixels
const pastPixel = (f, n) => Math.floor(f * n + 1e-9);
const clamp = (v) => Math.min(1, Math.max(0, v));
// a number of the picture's 0–1 units in a percent's words, "37.5 %"
const percent = (f) => `${Math.round(f * 1000) / 10} %`;

// the part of the picture a view shows, [x, y, w, h] inside it (a view wider than the picture, or of its 3 × 3 tiling,
// is cut to the picture)
function insideOf([x, y, w, h]) {
  const [x0, y0, x1, y1] = [clamp(x), clamp(y), clamp(x + w), clamp(y + h)];
  return x1 > x0 && y1 > y0 ? [x0, y0, x1 - x0, y1 - y0] : [0, 0, 1, 1];
}

// the view a note is written in (the anchor's view): the role of the file panel `view` shows (the thread's file role,
// which notes/send.js sends from it), the part of the picture it shows, and the address's channel, tiling and compare
// mode (`state`, url.js's)
function noteView(view, state) {
  const cmp = state?.panels === 2 && state.cmp && state.cmp !== "off" ? state.cmp : null;
  return {
    ...(view.file?.role && { role: view.file.role }),
    rect: insideOf(view.handle.getView()),
    channel: channelOf(state?.ch) ?? "rgb",
    tile: tiledOf(state?.tile),
    ...(cmp && { cmp }),
    ...(cmp === "wipe" && { wipe: wipeOf(state.wipe) }),
    ...(cmp === "onion" && { onion: onionOf(state.onion) }),
  };
}

// the anchor of a spot (`spot`, {point} or {rect}) on the picture of panel `view`: its file's name, the picture's size
// (the server's, which it fills again), the view, and the page's {asset, version} for a compare panel's
const anchorOf = (spot, { view, page, state }) => ({
  kind: "image",
  name: view.file.name,
  ...(view.pixels && { size: view.pixels }),
  ...spot,
  view: noteView(view, state),
  ...(page && { page }),
});

// hit(view, x, y) → {point} (0–1) where (x, y), CSS pixels from the panel's top left, is on its picture (the middle
// copy while it is tiled 3 × 3); null off it
function hit(view, x, y) {
  if (!view?.handle) return null;
  const [px, py] = view.handle.screenToImage([x, y]);
  return px >= 0 && px <= 1 && py >= 0 && py <= 1 ? { point: [px, py] } : null;
}

// a spot in words, as the composer's title ends: "at 1203, 880", "on 1100, 800 – 1300, 960", in the picture's pixels
// when the anchor has its size, else in percent
function describe(anchor) {
  const [w, h] = anchor.size ?? [];
  if (anchor.point) {
    const [x, y] = anchor.point;
    return w ? `at ${pixel(x, w)}, ${pixel(y, h)}` : `at ${percent(x)}, ${percent(y)}`;
  }
  if (anchor.rect) {
    const [x, y, rw, rh] = anchor.rect;
    if (!w) return `on ${percent(x)}, ${percent(y)} – ${percent(x + rw)}, ${percent(y + rh)}`;
    return `on ${pastPixel(x, w)}, ${pastPixel(y, h)} – ${pastPixel(x + rw, w)}, ${pastPixel(y + rh, h)}`;
  }
  return "on the picture";
}

// rectAnchor(rect, ctx) → the anchor of a rectangle note, [x, y, w, h] (0–1, cut to the picture); null for one with
// nothing of the picture in it
function rectAnchor([x, y, w, h], ctx) {
  const [x0, y0, x1, y1] = [clamp(x), clamp(y), clamp(x + w), clamp(y + h)];
  return x1 > x0 && y1 > y0 ? anchorOf({ rect: [x0, y0, x1 - x0, y1 - y0] }, ctx) : null;
}

// the point of an anchor a pin shows at: its point, or its rectangle's middle
const spotOf = (anchor) => anchor.point ?? (anchor.rect && [anchor.rect[0] + anchor.rect[2] / 2, anchor.rect[1] + anchor.rect[3] / 2]) ?? null;

// screenshotAnchor({view, state, image, panels}) → a Screenshot's anchor (content.js; internal/service image_anchor.go):
// the first panel's (`view`'s) picture, size and view, and in `screenshot` the Screenshot's size in pixels (`image`)
// and each panel shown ({view (its host), source, label, place}) with its version's file and its place in the
// Screenshot, [x, y, w, h] (0–1), as its capture composed it (capture's places)
function screenshotAnchor({ view, state, image, panels }) {
  return {
    kind: "image",
    name: view.file.name,
    ...(view.pixels && { size: view.pixels }),
    view: noteView(view, state),
    screenshot: {
      image,
      panels: panels.map(({ view: h, source, label, place }) => ({
        label,
        asset: source.asset,
        version: source.version,
        role: h.file.role,
        name: h.file.name,
        rect: place,
      })),
    },
  };
}

// ---- Screenshot (ui-spec.md section 29, Notes): the server's exact pixels of each panel's view (POST …/regions), at
// 1:1 or closer at their own size, else at the long side the panel shows them at, composed by the compare mode
// (image/composeView.js)

// the most pixels a part is asked at on its long side (internal/service regions.go maxRegionSide)
const MOST = 4096;
// the compare modes whose two panels lie over each other in one frame
const STACKED = ["wipe", "onion", "diff"];

// the pixels of a picture `pixels` ([w, h]) a part of it shows (rect, [x, y, w, h] in its 0–1 units), cut to it and out
// to whole pixels: [x, y, w, h] in pixels; null for a part with nothing of the picture in it
function pixelsOf([x, y, w, h], [width, height]) {
  const [x0, y0, x1, y1] = [clamp(x), clamp(y), clamp(x + w), clamp(y + h)];
  if (!(x1 > x0 && y1 > y0)) return null;
  const [px, py] = [Math.min(width - 1, Math.floor(x0 * width + 1e-9)), Math.min(height - 1, Math.floor(y0 * height + 1e-9))];
  const [qx, qy] = [Math.max(px + 1, Math.min(width, Math.ceil(x1 * width - 1e-9))), Math.max(py + 1, Math.min(height, Math.ceil(y1 * height - 1e-9)))];
  return [px, py, qx - px, qy - py];
}
// a size [w, h] fitted inside `long` pixels on its long side
const fitted = ([w, h], long) => (w >= h ? [long, Math.max(1, Math.round((h * long) / w))] : [Math.max(1, Math.round((w * long) / h)), long]);
// what the server is asked to cut of pixels px for a canvas part `size` ([w, h]): its own pixels where they are as many
// as the part shows or fewer, and at most MOST (long 0), else resized to the part's long side
const longFor = (px, size) => {
  const native = Math.max(px[2], px[3]);
  return native <= Math.max(...size) && native <= MOST ? 0 : Math.min(MOST, Math.max(...size));
};

// shotPlan(panels, state, {dpr}) → the Screenshot of the panels shown ([{view (a host), source, label}]), as the address
// `state` (url.js's, cmp the mode drawn) shows them: {mode, image: [w, h] (its pixels), places (each panel's place in
// it, the anchor's rects), parts ([{frame, part}]: the part [x, y, w, h] of its picture, 0–1, the panel shows over the
// frame of the Screenshot, 0–1; the draft keeps them, so a pin finds its point: shotPin), asks (each panel's cut:
// {asset, version, role, name, px, long, size, into}, its canvas's size and the place it is drawn at on it; px null for
// a panel showing nothing of its picture), opts (composeView's)}. Each part is the whole pixels the panel shows, cut to
// its picture (a 3 × 3 tiling shows its middle copy); side by side each at its own size, A's at its pixels where it
// shows each at a CSS pixel or more (`dpr` device pixels to one) and at least 1400 px, else at that long side, the
// others at A's height; stacked, B's part under A's drawn where it shows over A's.
function shotPlan(panels, state, { dpr = globalThis.devicePixelRatio ?? 1 } = {}) {
  const mode = panels.length === 2 && STACKED.includes(state?.cmp) ? state.cmp : "off";
  const [first] = panels;
  const box = first.view.box;
  const want = Math.min(MOST, Math.max(PICTURE_LEAST, Math.ceil(Math.max(box.clientWidth, box.clientHeight) * dpr)));
  const ask = ({ view, source, label }, px, size, into) => ({
    asset: source.asset,
    version: source.version,
    role: view.file.role,
    name: view.file.name,
    label,
    px,
    long: px ? longFor(px, [into[2], into[3]]) : 0,
    size,
    into,
  });
  const partOf = (px, [width, height]) => [px[0] / width, px[1] / height, px[2] / width, px[3] / height];
  const pxA = pixelsOf(first.view.handle.getView(), first.view.pixels) ?? [0, 0, ...first.view.pixels];
  const longA = Math.max(pxA[2], pxA[3]) <= want ? 0 : want;
  const sizeA = longA ? fitted([pxA[2], pxA[3]], longA) : [pxA[2], pxA[3]];
  const asks = [ask(first, pxA, sizeA, [0, 0, ...sizeA])];
  const parts = [{ frame: [0, 0, 1, 1], part: partOf(pxA, first.view.pixels) }];
  if (mode === "off") {
    for (const p of panels.slice(1)) {
      const px = pixelsOf(p.view.handle.getView(), p.view.pixels) ?? [0, 0, ...p.view.pixels];
      const size = [Math.max(1, Math.round((px[2] * sizeA[1]) / px[3])), sizeA[1]];
      asks.push(ask(p, px, size, [0, 0, ...size]));
      parts.push({ part: partOf(px, p.view.pixels) });
    }
    // each panel's frame its share of the width, left to right
    const total = asks.reduce((sum, a) => sum + a.size[0], 0);
    let left = 0;
    asks.forEach(({ size }, i) => {
      parts[i].frame = [left / total, 0, size[0] / total, 1];
      left += size[0];
    });
  } else {
    // B's picture under the screen's rect of A's part, cut to B's picture, and where that shows over A's part
    const [, b] = panels;
    const [a0, a1] = [[pxA[0], pxA[1]], [pxA[0] + pxA[2], pxA[1] + pxA[3]]].map(([x, y]) => first.view.handle.imageToScreen([x / first.view.pixels[0], y / first.view.pixels[1]]));
    const [b0, b1] = [a0, a1].map((at) => b.view.handle.screenToImage(at));
    const under = [b0[0], b0[1], b1[0] - b0[0], b1[1] - b0[1]];
    const px = pixelsOf(under, b.view.pixels);
    const part = px ? partOf(px, b.view.pixels) : [0, 0, 0, 0];
    const frame = px ? [(part[0] - under[0]) / under[2], (part[1] - under[1]) / under[3], part[2] / under[2], part[3] / under[3]] : [0, 0, 0, 0];
    const into = [Math.round(frame[0] * sizeA[0]), Math.round(frame[1] * sizeA[1]), Math.max(1, Math.round(frame[2] * sizeA[0])), Math.max(1, Math.round(frame[3] * sizeA[1]))];
    asks.push(ask(b, px, sizeA, into));
    parts.push({ frame, part });
  }
  const width = mode === "off" ? asks.reduce((sum, a) => sum + a.size[0], 0) : sizeA[0];
  const height = sizeA[1];
  const k = shotScale(width, height);
  const wipe = wipeOf(state?.wipe);
  const cut = Math.round(wipe * sizeA[0]) / sizeA[0];
  const places =
    mode === "off"
      ? parts.map((p) => p.frame)
      : mode === "wipe"
        ? [
            [0, 0, cut, 1],
            [cut, 0, 1 - cut, 1],
          ]
        : [
            [0, 0, 1, 1],
            [0, 0, 1, 1],
          ];
  // the labels side by side are as large as the panels' headers show them over the panels' CSS width
  const across = panels.reduce((sum, p) => sum + p.view.box.clientWidth, 0);
  return { mode, image: [width * k, height * k], places, parts, asks, opts: { wipe, onion: onionOf(state?.onion), channel: channelOf(state?.ch) ?? "rgb", across } };
}

// capture(panels, state) → {image, places, data, picture}: the Screenshot of the panels shown at this moment
// (shotPlan's: its size, the panels' places, and the draft's data, {parts}), and `picture`, the promise of its PNG:
// each panel's part cut by the server, drawn on an exact canvas (composeView.js EXACT) and composed with its label
function capture(panels, state) {
  const plan = shotPlan(panels, state);
  return { image: plan.image, places: plan.places, data: { parts: plan.parts }, picture: shoot(plan) };
}
async function shoot({ mode, asks, opts }) {
  const [{ cutRegion }, { blobUrl }] = await Promise.all([import("../../image/readout.js"), import("../../api.js")]);
  const regions = await Promise.all(
    asks.map(async ({ asset, version, role, name, label, px, long, size, into }) => {
      const canvas = document.createElement("canvas");
      [canvas.width, canvas.height] = size;
      const ctx = canvas.getContext("2d", EXACT);
      if (px) {
        const region = await cutRegion(asset, version, { role, name, px, long, format: "png" }, { what: "take the screenshot" });
        const res = await fetch(blobUrl(region.hash));
        if (!res.ok) throw new Error(`The picture's part answered ${res.status}.`);
        const bitmap = await createImageBitmap(await res.blob(), { premultiplyAlpha: "none", colorSpaceConversion: "none" });
        ctx.imageSmoothingQuality = "high";
        ctx.drawImage(bitmap, ...into);
        bitmap.close();
      }
      return { canvas, label };
    }),
  );
  const canvas = composeView(regions, mode, opts);
  return encodePng(canvas.getContext("2d", EXACT).getImageData(0, 0, canvas.width, canvas.height));
}

// shotPin(anchor, parts, [x, y]) → {panel, pin}: a pin at (x, y) of a Screenshot's picture (its pixels) is on the last
// panel whose place holds it (B over A, stacked), its pin the point of that panel's picture under it ({point}, 0–1), from
// the parts its draft keeps (shotPlan); pin null off the picture, or without parts (a Screenshot made elsewhere)
function shotPin({ screenshot }, parts, [x, y]) {
  const [width, height] = screenshot.image;
  const [u, v] = [x / width, y / height];
  const inside = ([rx, ry, rw, rh], [px, py]) => px >= rx - 1e-9 && px <= rx + rw + 1e-9 && py >= ry - 1e-9 && py <= ry + rh + 1e-9;
  const panel = Math.max(0, screenshot.panels.findLastIndex((p) => inside(p.rect, [u, v])));
  const at = parts?.[panel];
  if (!at || !inside(at.frame, [u, v])) return { panel, pin: null };
  const { frame, part } = at;
  return { panel, pin: { point: [part[0] + ((u - frame[0]) / frame[2]) * part[2], part[1] + ((v - frame[1]) / frame[3]) * part[3]] } };
}

// the placements that carry a note onto the version on screen (Thread.placement)
const CARRIED = ["current", "moved", "outdated"];
// whether a panel's source ({asset, version, role, name}) shows a picture `file` ({asset, version, role, name}: role
// "" for any)
const showsFile = (source, file) =>
  source.asset === file.asset && source.version === file.version && source.name === file.name && (!file.role || source.role === file.role);

// pinPoint(t, source, {sources, onScreen, mark, draft}) → [x, y] (0–1) where a note's pin shows on the panel of
// `source`, or null: on the panels that show the picture it was made on (a Screenshot pin's, `mark` {n, panel, pin},
// its panel's); while none does, carried by its placement onto the version on screen's panels of that file's role (the
// server places a note on the picture of its role, internal/service image_place.go), at its placedAnchor when it has
// one. The note being written (`draft`) shows on its own panel. A Screenshot shows only its pins with a hit.
function pinPoint(t, source, { sources = [], onScreen, mark, draft } = {}) {
  if (draft) return spotOf(t.anchor);
  const { screenshot } = t.anchor;
  const panel = screenshot && mark?.pin ? screenshot.panels[mark.panel] : null;
  if (screenshot && !panel) return null;
  const file = panel ?? { asset: t.asset, version: t.version, role: t.fileRole, name: t.anchor.name };
  const spot = panel ? mark.pin.point : spotOf(t.placedAnchor ?? t.anchor);
  if (showsFile(source, file)) return panel ? spot : spotOf(t.anchor);
  const carried =
    CARRIED.includes(t.placement) &&
    source.asset === onScreen?.asset &&
    source.version === onScreen.version &&
    (!file.role || source.role === file.role) &&
    !sources.some((s) => showsFile(s, file));
  return carried ? spot : null;
}

// media(ctx) → how a note's marks are kept and drawn on the panel of ctx.view: in the picture's 0–1 units, so they
// stay on its pixels through any zoom and pan
function media({ view }) {
  const { handle } = view;
  return { toScreen: (p) => handle.imageToScreen(p), toMedia: (p) => handle.screenToImage(p), space: "image" };
}

export const image = {
  kind: "image",
  urlKeys: ["file", "vr", "tool", "ch", "tile", "wipe", "onion"],
  // a note's picture is the server's crop of its spot (GET /api/threads/{id}/preview), never one the page takes
  preview: false,
  noteKinds: ["pin", "rectangle"],
  words: {
    missed: "Click on the picture to pin a note",
    empty: "Nothing shows yet: take the screenshot once the picture is in",
    off: "Off the picture: what's here",
  },
  load,
  key,
  hit,
  describe,
  pinAnchor: (h, ctx) => anchorOf({ point: h.point }, ctx),
  rectAnchor,
  screenshotAnchor,
  capture,
  shotPlan,
  shotPin,
  screenshotPin: (h) => ({ point: h.point }),
  pinPoint,
  media,
};
