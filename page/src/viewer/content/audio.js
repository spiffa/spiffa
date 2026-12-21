// The audio content (ui-spec.md section 34, Notes; viewer/content.js): how a spot of a sound is noted. The audio viewer
// (audio/AudioViewer.jsx) hosts its notes through useNotes.js, as the 2D viewer does a picture's, with one host: {label,
// box (the view: the ruler, the waveform and the spectrogram), panel (a flat panel handle, viewer/flat-panel.js), handle
// (the view's: layout() → the layout below, null until the view shows; imageToScreen, screenToImage, capture and
// shot), file, role, roles, inner, several (whether its file's role holds more than one file), spec (whether the
// spectrogram shows)}. A spot is a moment, or a range of seconds, with a band of Hz at most, on the file of the thread's
// role named by its name when the role holds several (internal/media anchor.go AudioAnchor).
//
// A *layout* is where the view draws the sound: {start, end (the seconds shown across `width` CSS pixels), width,
// waveTop, waveHeight (the waveform's rows), specTop, specHeight (the spectrogram's rows; where they would be while it is
// hidden), spec (whether it shows), scale ({low, high}, audio/scale.js), duration}. A Screenshot's picture has one of its
// own, in its pixels.

import { formatTime } from "../../media/time.js";
import { hzToY, yToHz } from "../../audio/scale.js";

// the placements (Thread.placement) that carry a note onto the version on screen
const CARRIED = ["current", "moved", "outdated"];
// where a time with no frequency shows its pin: this far under the waveform's top, its number at the region's top left
const PIN_ROW = 12;
const clamp = (v, low, high) => Math.min(high, Math.max(low, v));
// a time to the millisecond, a frequency to the tenth of a hertz
const ms = (t) => Math.round(t * 1000) / 1000;
const tenth = (hz) => Math.round(hz * 10) / 10;

// toScreenOn(layout, [seconds, hz]) → [x, y], CSS pixels of the view: the time across the seconds shown, the frequency
// down the spectrogram's scale (beyond its rows, as the scale runs on, so a mark keeps its shape anywhere on the
// view); hz null, a note's time alone, at the top of the waveform
export function toScreenOn(l, [t, hz]) {
  const x = ((t - l.start) / (l.end - l.start)) * l.width;
  return [x, hz === null || hz === undefined ? l.waveTop + PIN_ROW : l.specTop + hzToY(hz, l.specHeight, l.scale)];
}

// toMediaOn(layout, [x, y]) → [seconds, hz]: toScreenOn's inverse for a point with a frequency
export const toMediaOn = (l, [x, y]) => [l.start + (x / l.width) * (l.end - l.start), yToHz(y - l.specTop, l.specHeight, l.scale)];

const onSpectrogram = (l, y) => l.spec && y >= l.specTop && y <= l.specTop + l.specHeight;
const onWaveform = (l, y) => y >= l.waveTop && y <= l.waveTop + l.waveHeight;

// the kind of note an anchor is, as its draft key names it (notes/keys.js; internal/service media_anchor.go
// mediaNoteKind): a band's an area, a range's a span, a moment's a pin
export const noteKindOf = (anchor) => (anchor.low !== undefined ? "area" : anchor.end !== undefined ? "span" : "pin");

// the anchor of a spot (`spot`, {start, end?, low?, high?}) on the file of panel `view`: its name when its role holds
// several, and the page's {asset, version} for a panel of another version's
const anchorOf = (spot, { view, page }) => ({
  kind: "audio",
  ...(view.several && { name: view.file.name }),
  ...spot,
  ...(page && { page }),
});

// hit(view, x, y) → {time, hz?} where (x, y), CSS pixels from the view's top left, is on the sound: on the waveform its
// time, on the spectrogram its time and frequency; null off the sound
function hit(view, x, y) {
  const l = view?.handle?.layout();
  if (!l) return null;
  const [t, hz] = toMediaOn(l, [x, y]);
  if (x < 0 || x > l.width || t < 0 || t > l.duration) return null;
  if (onSpectrogram(l, y)) return { time: ms(t), hz: tenth(hz) };
  return onWaveform(l, y) ? { time: ms(t) } : null;
}

// a spot in words, as the composer's title ends: "at 00:12.000", "on 00:12.000–00:14.500", "on 00:12.000–00:14.500,
// 200–800 Hz"
function describe({ start, end, low, high }) {
  const times = end === undefined ? `at ${formatTime(start)}` : `on ${formatTime(start)}–${formatTime(end)}`;
  return low === undefined ? times : `${times}, ${Math.round(low)}–${Math.round(high)} Hz`;
}

// rectAnchor([start, low, length, band], ctx) → the anchor of a drag on the view: a range of `length` seconds from
// `start`, and with `low` (a drag on the spectrogram) a band `band` Hz wide from it, both cut to the sound and to its
// scale; null for one with nothing of the sound in it
function rectAnchor([t, low, length, band], ctx) {
  const l = ctx.view.handle.layout();
  const [start, end] = [ms(clamp(t, 0, l.duration)), ms(clamp(t + length, 0, l.duration))];
  if (!(end > start)) return null;
  if (low === null || low === undefined) return anchorOf({ start, end }, ctx);
  const [from, to] = [tenth(clamp(low, l.scale.low, l.scale.high)), tenth(clamp(low + band, l.scale.low, l.scale.high))];
  return anchorOf(to > from ? { start, end, low: from, high: to } : { start, end }, ctx);
}

// screenshotAnchor({view, image, panels}) → a Screenshot's anchor: the first panel's file and the seconds it shows, and
// in `screenshot` the picture's size in pixels (`image`) and each panel shown ({view (its host), source, label, place})
// with its version's file and its place in the picture, [x, y, w, h] (0–1)
function screenshotAnchor({ view, image, panels }) {
  const l = view.handle.layout();
  return {
    ...anchorOf({ start: ms(Math.max(0, l.start)), end: ms(Math.min(l.duration, l.end)) }, { view }),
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

// capture(panels) → {image, places, data, picture}: the Screenshot of the view (its handle's shot: the waveform of the
// seconds shown and the spectrogram under it, at least 1400 px wide), its layout in the picture's pixels kept in the
// draft (data.layout), so a pin finds its time and frequency (shotPin), with the role of the file shown (data.fileRole)
function capture([{ view }]) {
  const { image, layout, picture } = view.handle.shot();
  return { image, places: [[0, 0, 1, 1]], data: { layout, fileRole: view.role }, picture };
}

// shotPin(anchor, data, [x, y]) → {panel, pin}: a pin at (x, y) of a Screenshot's picture (its pixels), its time and,
// over the spectrogram, its frequency, from the layout its draft keeps; pin null without it (a Screenshot made
// elsewhere)
function shotPin(anchor, data, [x, y]) {
  const l = data?.layout;
  if (!l) return { panel: 0, pin: null };
  const [t, hz] = toMediaOn(l, [x, y]);
  return {
    panel: 0,
    pin: onSpectrogram(l, y) ? { time: ms(t), hz: tenth(hz) } : { time: ms(t) },
  };
}

// whether a panel's source ({asset, version, role, name}) shows a file ({asset, version, role, name}: role or name
// empty for any; a note names its file only when its role holds several)
const showsFile = (source, file) =>
  source.asset === file.asset && source.version === file.version && (!file.role || source.role === file.role) && (!file.name || source.name === file.name);

// anchorOn(t, source, {sources, onScreen}) → the anchor a note `t` (Thread.jsx threadOf) shows at on the panel of
// `source` among the panels' `sources`, or null where it does not show there: on the panel that shows the file it was
// made on; while none does, carried by its placement onto the version on screen's file of that role and name (the
// server places a note on the file of its role and name, internal/service media_place.go), at its placedAnchor when it
// has one (a moved note's seconds). A Screenshot shows only its pins.
export function anchorOn(t, source, { sources = [], onScreen } = {}) {
  if (t.anchor?.kind !== "audio" || t.anchor.screenshot) return null;
  const file = {
    asset: t.asset,
    version: t.version,
    role: t.fileRole,
    name: t.anchor.name,
  };
  if (showsFile(source, file)) return t.anchor;
  const carried =
    CARRIED.includes(t.placement) &&
    source.asset === onScreen?.asset &&
    source.version === onScreen.version &&
    showsFile(source, { ...file, version: source.version }) &&
    !sources.some((s) => showsFile(s, file));
  return carried ? (t.placedAnchor ?? t.anchor) : null;
}

// where an anchor's pin shows on a view: at its start, on the band's top while the spectrogram shows, else on the
// waveform
const spotOf = (anchor, view) => [anchor.start, anchor.high !== undefined && view?.spec ? anchor.high : null];

// pinPoint(t, source, {sources, onScreen, mark, draft, view}) → [seconds, hz] where a note's pin shows on the panel of
// `source`, or null: the start of its range (spotOf), at the anchor anchorOn gives; a Screenshot's pin (`mark` {n,
// panel, pin}) on the panel that shows its panel's file. The note being written (`draft`) shows on its own panel.
function pinPoint(t, source, { sources = [], onScreen, mark, draft, view } = {}) {
  if (draft) return spotOf(t.anchor, view);
  const { screenshot } = t.anchor;
  if (screenshot) {
    const panel = mark?.pin ? screenshot.panels[mark.panel] : null;
    return panel && showsFile(source, panel) ? [mark.pin.time, view?.spec ? (mark.pin.hz ?? null) : null] : null;
  }
  const anchor = anchorOn(t, source, { sources, onScreen });
  return anchor && spotOf(anchor, view);
}

// media(ctx) → how a note's marks are kept and drawn on the view: [seconds, Hz], so they stay on the sound through any
// zoom and scroll
function media({ view }) {
  const layout = () => view.handle.layout();
  return {
    toScreen: (p) => toScreenOn(layout(), p),
    toMedia: (p) => toMediaOn(layout(), p),
    space: "time-hz",
  };
}

export const audio = {
  kind: "audio",
  urlKeys: ["file", "t", "in", "out", "loop", "zoom", "spec", "cell", "raw"],
  // a note's picture is the server's audio-shot of its range (GET /api/threads/{id}/preview), never one the page takes
  preview: false,
  noteKinds: ["pin", "span", "area"],
  words: {
    missed: "Click on the sound to pin a note",
    empty: "Nothing shows yet: take the screenshot once the sound is drawn",
    off: "Off the sound: what's here",
  },
  hit,
  describe,
  pinAnchor: (h, ctx) => anchorOf({ start: h.time }, ctx),
  rectAnchor,
  // the role of the file shown as a note is made: its anchor names the file only by name
  fileRole: (view) => view.role,
  screenshotAnchor,
  capture,
  shotPin,
  screenshotPin: (h) => ({ ...h }),
  pinPoint,
  media,
};
