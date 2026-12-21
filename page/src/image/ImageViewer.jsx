import { useCallback, useEffect, useRef, useState } from "react";
import { Button, toast } from "@heroui/react";
import { FileXmark, Picture } from "@gravity-ui/icons";
import { api, navigate, PENDING_POLL } from "../api.js";
import { useLocal } from "../Chrome.jsx";
import { linkedOf } from "../links.js";
import { MissingFile, StateCard, useMedia } from "../ui.jsx";
import NotesLayer from "../notes/NotesLayer.jsx";
import Screenshot from "../notes/Screenshot.jsx";
import { noteNumbers } from "../Thread.jsx";
import { LABELS } from "../viewer/compare.js";
import { FlipChip, WipeDivider } from "../viewer/CompareControls.jsx";
import { flatPanel } from "../viewer/flat-panel.js";
import { channelOf, fractionWords, image, onionOf, tiledOf, toolOf, viewOf, vrWords, wipeOf } from "../viewer/content/image.js";
import PinComposer, { MarkTools } from "../viewer/PinComposer.jsx";
import Pins from "../viewer/Pins.jsx";
import ThreadSide, { NoteList, NoteSide } from "../viewer/ThreadSide.jsx";
import { readViewState, writeViewState } from "../viewer/url.js";
import { useNotes, useNotesOn } from "../viewer/useNotes.js";
import { bindViewerKeys } from "../viewer/viewer-keys.js";
import { fileOf, fileParam } from "../views/index.js";
import { ChannelFilters } from "./channels.jsx";
import { ImagePanel, NOT_DRAWN, PanelHeader, pictureCandidates, pictureOf, sameSource, sourceOf, usePanelVersions } from "./Panels.jsx";
import { firstPicture, picturesOf } from "./pictures.js";
import Readout from "./Readout.jsx";
import RectNotes from "./RectNotes.jsx";
import { readPixel } from "./readout.js";
import { pictureSource } from "./source.js";
import { stackPanels } from "./stack.js";
import { syncViews } from "./sync.js";
import Toolbar from "./Toolbar.jsx";

// the panels' box: section 18's viewer block (Place), as high as the window less the sticky header, the toolbar's
// measured height and the tabs and gaps around them, at least 420 px, and 60dvh on the phone
const COLUMN = "h-[calc(100dvh-var(--spiffa-sticky-h)-var(--spiffa-toolbar-h,2.75rem)-6.25rem)] min-h-105 max-md:h-[60dvh] max-md:min-h-0";
// the panels side by side: 2 across, 3 and 4 in 2 × 2; stacked for a compare mode, in one cell
const GRID = { 1: "grid-cols-1 grid-rows-[minmax(0,1fr)]", 2: "grid-cols-2 grid-rows-[minmax(0,1fr)]", 3: "grid-cols-2 grid-rows-2", 4: "grid-cols-2 grid-rows-2" };
const RECIPE = "image-tiles";
// section 18's right column, from 1280 px (ui-spec.md section 18, Place)
const XL = "(min-width: 80rem)";
// the phone (ui-spec.md section 3), where the readout is under the canvas and 2 panels show at most
const PHONE = "(max-width: 767px)";
// how far apart two pictures' shapes (width / height) may be for Difference
const SAME_SHAPE = 0.005;
const NOT_SAME_SHAPE = "Difference needs two pictures of the same shape";
// the links whose assets' pictures a panel may show: a made_from link out is the concept the version was made from
const CONCEPT = "Concept";
// a press that moves less than this, in CSS pixels, is a click (a pin in Pin mode); more draws a rectangle note
const CLICK = 6;
const NONE = [];
// the rectangle being drawn in Pin mode, {from, to} its corners in picture units, as [x, y, w, h]
const rectOf = ({ from, to }) => [Math.min(from[0], to[0]), Math.min(from[1], to[1]), Math.abs(to[0] - from[0]), Math.abs(to[1] - from[1])];

// the part of the width of a stacked panel ([from, to], 0–1) the pointer reaches it on, in a compare mode: in Wipe, A
// left of the divider and B right of it; in A/B flip the one shown; in Onion skin and Difference B, over A
function reachOf(cmp, index, { wipe, flipped }) {
  if (cmp === "wipe") return index === 0 ? [0, wipe] : [wipe, 1];
  if (cmp === "flip") return (index === 1) === flipped ? [0, 1] : [0, 0];
  return index === 1 ? [0, 1] : [0, 0];
}

// the view state as the address has it, the image content's keys and the panels (url.js)
const addressNow = () => readViewState(location.search, image.urlKeys, "image");
// the address with `patch` on the view state, the rest as it is (url.js writeViewState)
const writeAddress = (patch) => writeViewState({ ...addressNow(), ...patch }, image.urlKeys);

// A version with candidates (variant:a…variant:d pictures) opens with a panel for each, unless the address names its
// panels or a source (ui-spec.md section 29, Compare; as the model viewer's, section 18)
function opening(state, version) {
  const candidates = pictureCandidates(version);
  if (candidates.length < 2 || new URLSearchParams(location.search).has("panels") || state.sources.some(Boolean)) return state;
  const sources = state.sources.map((source, i) => (candidates[i] ? sourceOf(null, version.number, candidates[i]) : source));
  return { ...state, panels: candidates.length, sources };
}

// the asset's linked image assets, read once more than one panel shows: [{slug, words, versions}], the concepts it was
// made from first
function useLinked(asset, many) {
  const [linked, setLinked] = useState([]);
  const { slug, links } = asset;
  useEffect(() => {
    if (!many || !links?.length) return undefined;
    let live = true;
    const rows = linkedOf(slug, links).map((row) => ({ ...row, words: row.type === "made_from" && row.out ? CONCEPT : row.words }));
    // each by its project and slug (links.js name), so two projects' assets of one slug stay two
    const others = [...new Map(rows.map((r) => [r.name, r])).values()].sort((a, b) => (b.words === CONCEPT) - (a.words === CONCEPT));
    Promise.all(
      others.map((r) =>
        api("GET", `/api/assets/${r.name}`).then(
          (a) => a.kind === "image" && { slug: r.name, words: r.words, versions: a.versions.filter((v) => !v.draft) },
          () => null,
        ),
      ),
    ).then((list) => live && setLinked(list.filter(Boolean)));
    return () => {
      live = false;
    };
  }, [many, links, slug]);
  return many ? linked : [];
}

// The 2D viewer (ui-spec.md section 29) of a version's picture of `asset`: the toolbar, then its panels (Panels.jsx),
// each drawing a picture on OpenSeadragon from its zoom tiles or whole (source.js), or what shows while it has neither
// on this listener. Panel A shows the picture the address's `file` names, else the version's first; with more than one
// panel each shows its source (p1…p4: this asset's versions, a linked asset's, the version's other pictures), all on
// one view (sync.js), side by side or stacked for a compare mode (stack.js). The view is the address's `vr` (panel A's,
// written once a move ends; none while it is fitted); the channel `ch` (channels.jsx), the 3 × 3 tiling `tile`
// (tiling.js), Read colour (`tool=read`), the compare mode `cmp`, the wipe's place `wipe` and the onion skin's `onion`
// are the address's too. The readout card is in section 18's right column from 1280 px while 1 or 2 panels show, under
// the canvas on the phone, and otherwise in the bottom Drawer, which a tap opens (ui-spec.md section 29, Place).
// The notes (section 29, Notes) are useNotes.js's on each panel's host: pins (Pins.jsx) at their points of the
// picture, rectangle notes' outlines (RectNotes.jsx), marks on the notes layer in the picture's units; in Pin mode
// (`tool=pin`, or N) a click pins and a drag draws a rectangle note; the list of notes and the note beside the viewer
// are in section 18's right column from 1280 px, else the list under the canvas and the note in the bottom Drawer.
// `comparing` names Asset.jsx's comparison (its p2 or vs), whose change the viewer reads from the address, and
// onAddress() tells Asset.jsx the viewer wrote its panels. `threads` are the asset's (Asset.jsx threadOf, placed on
// the version on screen), `open` the open composers' keys and `goTo` a note whose view Go to note asked for.
export default function ImageViewer({ asset, version, comparing = null, onAddress, threads, open, goTo }) {
  const local = useLocal();
  const [address, setAddress] = useState(() => opening(addressNow(), version));
  // the hashes of the pictures whose originals Load original asked for, and of the one whose failed tiles are retried
  const [originals, setOriginals] = useState(() => new Set());
  const [retrying, setRetrying] = useState(null);
  // each panel's phase ("loading", "ready", {error}), by index; panel A's zoom; the toolbar's height
  const [phases, setPhases] = useState([]);
  const [zoom, setZoom] = useState(null);
  const [barHeight, setBarHeight] = useState(null);
  const bar = useRef(null);
  const box = useRef(null);
  // each panel's open canvas, by index: {h (osd.js openViewer's handle), pixels}; `opened` counts changes
  const handles = useRef([]);
  const [opened, setOpened] = useState(0);
  // each panel's container (stack.js styles A's and B's); the panel whose input leads the view, and the sync's end
  const containers = useRef([]);
  const leader = useRef(0);
  const unsync = useRef(null);
  // A/B flip shows B
  const [flipped, setFlipped] = useState(false);
  // Read colour's pixel, {panel, point, value?, error?} (Readout.jsx), and the reading under way
  const [reading, setReading] = useState(null);
  const readings = useRef(null);
  const column = useMedia(XL);
  const phone = useMedia(PHONE);
  const [drawer, setDrawer] = useState(false);
  // what the handlers bound once call, as this render has them
  const now = useRef(null);
  // the notes' hosts of the panels (content/image.js), the address as the notes read it, the listeners of each move of
  // a panel's view, where the pointer is over the canvas box (N pins there), and the rectangle drawn in Pin mode:
  // {index, from, to}, its corners in picture units
  const hosts = useRef([]);
  const viewRef = useRef(null);
  const moves = useRef(new Set());
  const pointer = useRef(null);
  const [drawingRect, setDrawingRect] = useState(null);

  // the address's view state with `patch` on it, written and read again
  const change = (patch) => {
    writeAddress(patch);
    setAddress(addressNow());
  };

  const channel = channelOf(address.ch);
  const tiled = tiledOf(address.tile);
  const readOn = toolOf(address.tool) === "read";
  const wipe = wipeOf(address.wipe);
  const onion = onionOf(address.onion);

  // ---- the panels and what each shows
  const candidates = pictureCandidates(version);
  const most = phone ? 2 : Math.max(2, candidates.length);
  const count = Math.min(address.panels, most);
  const pictures = picturesOf(version);
  const purged = version.files.some((f) => f.purged);
  const file = fileOf(version, address.file) ?? firstPicture(version);
  const onScreen = file && sourceOf(asset.slug, version.number, file);
  const earlier = Math.max(0, ...asset.versions.filter((v) => !v.draft && v.number < version.number).map((v) => v.number));
  // a panel's source when the address names none: panel A the picture on screen; then a candidate, the version before
  // in panel A's role, the version's other pictures, else panel A's
  const defaultSource = (i) => {
    if (i === 0 || !onScreen) return onScreen;
    if (candidates[i]) return sourceOf(asset.slug, version.number, candidates[i]);
    if (i === 1 && earlier) return { ...onScreen, version: earlier };
    const other = pictures.filter((f) => f !== file)[i - 1];
    return other ? sourceOf(asset.slug, version.number, other) : onScreen;
  };
  const wanted = Array.from({ length: count }, (_, i) => {
    const named = address.sources[i];
    return named ? { ...named, asset: named.asset ?? asset.slug } : defaultSource(i);
  });
  const isShown = (s) => s.asset === asset.slug && s.version === version.number;
  const read = usePanelVersions(wanted.filter((s) => s && !isShown(s)).map((s) => `${s.asset}@${s.version}`));
  const panels = wanted.map((source, i) => {
    const label = LABELS[i];
    if (!source) return { label, source, problem: { none: true } };
    const of = isShown(source) ? version : read[`${source.asset}@${source.version}`];
    if (!of) return { label, source, problem: { reading: true } };
    if (of.error) return { label, source, problem: { error: of.error } };
    if (of.files.some((f) => f.purged)) return { label, source, problem: { purged: true } };
    // panel A on the version on screen shows the address's file, of any role (a model's texture)
    const shows = i === 0 && sameSource(source, onScreen) ? file : pictureOf(of, source);
    if (!shows) return { label, source, problem: { none: true } };
    if (shows.missing) return { label, source, file: shows, problem: { missing: shows.missing } };
    let drawn = pictureSource(shows, { local });
    if (drawn.original && originals.has(shows.hash)) drawn = { type: "image", url: drawn.original.url };
    if (drawn.type === "failed" && retrying === shows.hash) drawn = { ...drawn, type: "pending" };
    return { label, source, file: shows, drawn };
  });
  const resolved = panels.map((p) => (p.file ? sourceOf(p.source.asset, p.source.version, p.file) : null));
  const linked = useLinked(asset, count > 1);

  // ---- the notes (useNotes.js), on the panels' hosts
  const notesOn = useNotesOn(true, true, threads);
  const subscribe = useCallback((fn) => {
    moves.current.add(fn);
    return () => moves.current.delete(fn);
  }, []);
  const noteSources = panels.map((p, i) => resolved[i] ?? { asset: asset.slug, version: version.number, role: "", profile: "", name: "", ...p.source });
  const notes = useNotes({
    content: image,
    notesOn,
    slug: asset.slug,
    version,
    threads,
    goTo,
    pool: handles.current[0] ? true : null,
    sources: noteSources,
    hosts,
    hostsChanged: opened,
    viewRef,
    subscribe,
    onView: change,
    again: () => {},
    holdStill: () => {},
    panelAt,
    goToOwn,
  });

  // ---- the compare mode: Difference needs two pictures of one shape
  const pixelsOf = (i) => handles.current[i]?.pixels ?? panels[i]?.file?.meta?.pixels ?? null;
  const shapes = [0, 1].map((i) => pixelsOf(i)).map((p) => p && p[0] / p[1]);
  const diffReason = count === 2 && shapes.every(Boolean) && Math.abs(shapes[0] - shapes[1]) / shapes[0] > SAME_SHAPE ? NOT_SAME_SHAPE : null;
  const cmp = count === 2 && !(address.cmp === "diff" && diffReason) ? address.cmp : "off";
  const stacked = cmp !== "off";
  // the address as the notes read it: the compare mode drawn
  viewRef.current = { ...address, cmp };
  // the panels a Screenshot takes: in A/B flip the one shown, else both (content/image.js capture composes them)
  const shotClips = cmp === "flip" ? (flipped ? [[0, 0], [0, 1]] : [[0, 1], [0, 0]]) : [[0, 1], [0, 1]];

  // ---- Pin mode is the address's tool=pin: read once as the viewer opens, written as it changes
  const pinWas = useRef(false);
  useEffect(() => {
    if (toolOf(addressNow().tool) === "pin") notes.setPinMode(true);
    // as the viewer opens
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    if (pinWas.current === notes.pinMode) return;
    pinWas.current = notes.pinMode;
    const tool = toolOf(addressNow().tool);
    if (notes.pinMode && tool !== "pin") change({ tool: "pin" });
    else if (!notes.pinMode && tool === "pin") change({ tool: null });
    // change reads the address as it is
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notes.pinMode]);
  // Read colour, on, puts Pin mode away
  const onRead = (on) => {
    if (on) notes.setPinMode(false);
    change({ tool: on ? "read" : null });
  };

  // ---- the address read again: the comparison or the version on screen changed (Compare, Stop comparing, the
  // version picker); a version with candidates opens on them
  useEffect(() => {
    const read = addressNow();
    const next = opening(read, version);
    if (next !== read) {
      writeViewState(next, image.urlKeys);
      onAddress?.();
    }
    setAddress(addressNow());
    setFlipped(false);
    // onAddress is Asset.jsx's, the same for one comparison
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [comparing, version.number]);

  // Back and Forward, and the page's own moves (api.js navigate), change the address
  useEffect(() => {
    const onUrl = () => setAddress(addressNow());
    addEventListener("popstate", onUrl);
    return () => removeEventListener("popstate", onUrl);
  }, []);

  // each panel's source once its picture is known goes into the address (a vs becomes p2, a version chosen without its
  // picture names it), and Asset.jsx reads its comparison again
  const resolvedWords = count > 1 && resolved.every(Boolean) ? resolved.map((s) => `${s.asset}~${s.version}~${s.role}~${s.name}`).join("|") : "";
  useEffect(() => {
    if (!resolvedWords) return;
    const held = addressNow();
    if (resolved.every((s, i) => sameSource(s, held.sources[i])) && !new URLSearchParams(location.search).has("vs")) return;
    writeViewState({ ...held, sources: held.sources.map((s, i) => resolved[i] ?? s) }, image.urlKeys);
    setAddress(addressNow());
    onAddress?.();
    // the sources are their words
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [resolvedWords]);

  useEffect(() => {
    const element = bar.current;
    if (!element) return undefined;
    const observer = new ResizeObserver(() => setBarHeight(element.offsetHeight));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);

  // ---- one view on every panel: the panel whose input came last leads, panel A until another's does (sync.js)
  const resync = () => {
    unsync.current?.();
    unsync.current = null;
    const open = handles.current.slice(0, count);
    // panel A leads until it is open, unless it never opens (a panel without a picture)
    const first = panels[0]?.problem ? open.findIndex(Boolean) : 0;
    const lead = open[leader.current] ? leader.current : first;
    if (!open[lead]) return;
    const followers = open.filter((o, i) => o && i !== lead).map((o) => o.h.viewer);
    if (followers.length) unsync.current = syncViews(open[lead].h.viewer, followers);
  };
  useEffect(() => {
    resync();
    return () => {
      unsync.current?.();
      unsync.current = null;
    };
    // resync reads the handles
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [opened, count]);
  useEffect(() => {
    const listeners = containers.current.slice(0, count).map((el, i) => {
      if (!el) return null;
      const lead = () => {
        if (leader.current === i) return;
        leader.current = i;
        resync();
      };
      el.addEventListener("pointerdown", lead, { capture: true });
      el.addEventListener("wheel", lead, { capture: true, passive: true });
      return () => {
        el.removeEventListener("pointerdown", lead, { capture: true });
        el.removeEventListener("wheel", lead, { capture: true });
      };
    });
    return () => listeners.forEach((off) => off?.());
    // resync reads the handles
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [count]);

  // ---- 2 panels stacked for the compare mode, or side by side (stack.js)
  useEffect(() => {
    const [a, b] = containers.current;
    if (a) stackPanels(a, b, cmp, { wipe, onion, flipped });
  }, [count, cmp, wipe, onion, flipped]);

  // ---- the keys: 0 and 1 on panel A, which then leads; T, I, and Space while A/B flip shows
  useEffect(
    () =>
      bindViewerKeys(document, {
        canvas: () => box.current,
        key: (name, e) => now.current.key(name, e),
      }),
    [],
  );
  now.current = {
    key: (name) => {
      const a = handles.current[0]?.h;
      if (!a) return false;
      if (name === "0" || name === "1") {
        leader.current = 0;
        resync();
      }
      if (name === "Escape" && notes.tool) {
        notes.setTool(null);
        return true;
      }
      if (name === "n" && notesOn) {
        if (pointer.current) notes.pinAtPoint(pointer.current.x, pointer.current.y);
        else notes.setPinMode((on) => !on);
        return true;
      }
      return image.key(name, a, {
        tile: () => change({ tile: tiled ? null : "1" }),
        read: () => onRead(!readOn),
        flip: cmp === "flip" ? () => setFlipped((f) => !f) : null,
      });
    },
    // Pin mode on panel i: a click pins there, a drag draws a rectangle note (its picture does not pan meanwhile)
    pinning: () => notesOn && notes.pinMode,
    pin: (i, [x, y]) => notes.pinAt({ index: i, x, y }),
    rectangle: (i, from, to) => {
      const { h } = handles.current[i];
      const rect = rectOf({ from: h.screenToImage(from), to: h.screenToImage(to) });
      notes.noteAt(i, "rectangle", (ctx) => image.rectAnchor(rect, ctx));
    },
  };

  // ---- the notes' ways into the panels
  // the panel at a point of the page ({x, y} in client pixels) and the point on it, {index, x, y}; null off every panel.
  // Stacked panels (a compare mode) answer the one the pointer reaches there.
  function panelAt(x, y) {
    for (const index of stacked ? [1, 0] : panels.keys()) {
      const el = containers.current[index];
      if (!el || !handles.current[index]) continue;
      const b = el.getBoundingClientRect();
      const [from, to] = stacked && index < 2 ? reachOf(cmp, index, { wipe, flipped }) : [0, 1];
      const across = (x - b.left) / b.width;
      if (y < b.top || y > b.bottom || across < from || across > to || to <= from) continue;
      return { index, x: x - b.left, y: y - b.top };
    }
    return null;
  }
  // Go to note's own part: the note's picture in panel A (its file), its view on that panel and its channel
  function goToOwn(anchor, index) {
    const rect = anchor.view?.rect;
    const patch = { ch: anchor.view?.channel && anchor.view.channel !== "rgb" ? anchor.view.channel : null };
    if (rect) {
      patch.vr = vrWords(rect);
      handles.current[index]?.h.setView(rect);
    }
    const shown = panels[index]?.file;
    const named = index === 0 && shown?.name !== anchor.name && pictures.find((f) => f.name === anchor.name);
    if (named) patch.file = fileParam(named);
    return { patch };
  }

  // ---- Read colour
  // reads the exact value of the pixel `point` ([px, py]; readout.js readPixel) of panel `i`'s picture, ending the
  // reading before it; the same pixel again, while it is read or was, is left as it is unless `again` (Retry)
  const readAt = (i, point, again = false) => {
    const panel = panels[i];
    if (!panel?.file) return;
    if (!again && reading && reading.panel === i && !reading.error && reading.point.every((v, k) => v === point[k])) return;
    readings.current?.abort();
    const ac = new AbortController();
    readings.current = ac;
    setReading({ panel: i, point });
    readPixel(panel.source.asset, panel.source.version, panel.file, point, { signal: ac.signal }).then(
      (value) => setReading({ panel: i, point, value }),
      (e) => !ac.signal.aborted && setReading({ panel: i, point, error: e.message }),
    );
  };
  // another picture in a panel, or Read colour off, ends the reading
  const drawnWords = panels.map((p) => p.drawn?.url ?? "").join(" ");
  useEffect(
    () => () => {
      readings.current?.abort();
      setReading(null);
      setDrawer(false);
    },
    [drawnWords, readOn],
  );

  // the failed tiles retried: their state read again until they are made or fail again, when the version, read again
  // on the asset's live updates, shows them
  useEffect(() => {
    if (!retrying) return undefined;
    let live = true;
    const timer = setInterval(() => {
      api("GET", `/api/derivatives/${RECIPE}/${retrying}`).then(
        (list) => live && !list.some((d) => d.state === "queued" || d.state === "running") && setRetrying(null),
        () => {},
      );
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [retrying]);
  const retry = (hash) =>
    api("POST", `/api/derivatives/${RECIPE}/${hash}/retry`).then(
      () => setRetrying(hash),
      (e) => toast.danger("Couldn't retry the zoom tiles", { description: e.message, timeout: 10000 }),
    );

  // another picture of the version in panel A, in a history entry of its own, at its fitted view
  const onFile = (key) => {
    if (key === fileParam(file)) return;
    const q = new URLSearchParams(location.search);
    q.set("file", key);
    q.delete("vr");
    q.delete("p1");
    navigate(`${location.pathname}?${q}${location.hash}`);
  };
  // a panel's source changed in its header: the version of a source without its picture's name is matched by
  // pictureOf, and written with the picture once it is known
  const onSource = (i, next) => change({ sources: address.sources.map((s, k) => (k === i ? next : k < count ? (resolved[k] ?? s) : s)) });
  // the panels' number: a panel added shows its default source
  const onPanels = (n) => change({ panels: n, cmp: n === 2 ? address.cmp : "off", sources: address.sources.map((s, k) => (k < count ? (resolved[k] ?? s) : null)) });

  if (count === 1) {
    if (purged) return <StateCard icon={FileXmark} title="This version's files were removed" description="Its threads stay." />;
    if (!file) return <StateCard icon={Picture} title="No picture in this version" description="Its files are in the side panel." />;
    if (file.missing) return <MissingFile what="picture" reason={file.missing} />;
  }

  const a = panels[0];
  const drawable = a?.drawn?.type === "dzi" || a?.drawn?.type === "image";
  const phaseA = phases[0] ?? "loading";
  const ready = drawable && phaseA === "ready";
  const reason = ready ? null : NOT_DRAWN[drawable ? (phaseA.error ? "error" : "loading") : (a?.drawn?.type ?? "loading")];
  const pointOn = (i) => (point, tapped) => {
    readAt(i, point);
    if (tapped) setDrawer(true);
  };
  const setPhase = (i) => (phase) => setPhases((old) => Object.assign([...old], { [i]: phase }));
  const onOpen = (i) => (h, info) => {
    handles.current[i] = { h, pixels: info.pixels };
    const { file: shown } = panels[i];
    hosts.current[i] = { label: LABELS[i], box: containers.current[i], panel: flatPanel(h), handle: h, pixels: info.pixels, file: shown, role: shown.role, roles: [shown.role], inner: NONE };
    pinGestures(i, h);
    setOpened((n) => n + 1);
  };
  const onClose = (i) => (h) => {
    if (handles.current[i]?.h !== h) return;
    handles.current[i] = null;
    hosts.current[i] = null;
    setOpened((n) => n + 1);
  };
  // panel A's view: its zoom on each change; once any panel's move ends, the address's view; and the notes' layers
  // hear each move of any panel's view
  const onViewport = (i) => ({ rest }) => {
    for (const fn of moves.current) fn(rest);
    const h = handles.current[0]?.h;
    if (!h) return;
    if (i === 0) setZoom(h.zoom());
    if (rest) writeAddress({ vr: h.isHome() ? null : vrWords(h.getView()) });
  };
  // Pin mode's click and drag on panel i's picture (OpenSeadragon's canvas events, so a wheel still zooms)
  function pinGestures(i, h) {
    let from = null;
    h.viewer.addHandler("canvas-press", (e) => {
      from = now.current.pinning() ? [e.position.x, e.position.y] : null;
    });
    h.viewer.addHandler("canvas-drag", (e) => {
      if (!from) return;
      e.preventDefaultAction = true;
      const at = [e.position.x, e.position.y];
      if (Math.hypot(at[0] - from[0], at[1] - from[1]) > CLICK) setDrawingRect({ index: i, from: h.screenToImage(from), to: h.screenToImage(at) });
    });
    h.viewer.addHandler("canvas-drag-end", (e) => {
      if (!from) return;
      e.preventDefaultAction = true;
      const at = [e.position.x, e.position.y];
      const start = from;
      from = null;
      setDrawingRect(null);
      if (Math.hypot(at[0] - start[0], at[1] - start[1]) > CLICK) now.current.rectangle(i, start, at);
    });
    h.viewer.addHandler("canvas-click", (e) => {
      if (e.quick && now.current.pinning()) {
        from = null;
        now.current.pin(i, [e.position.x, e.position.y]);
      }
    });
  }
  // a panel B, C or D of another size than A's is drawn at A's width, from the top left
  const sizeLines = panels.slice(1).flatMap((p, k) => {
    const [own, of] = [pixelsOf(k + 1), pixelsOf(0)];
    return own && of && (own[0] !== of[0] || own[1] !== of[1]) ? [`${p.label} is ${own[0]} × ${own[1]}, shown at A's width (${of[0]} px)`] : [];
  });

  const readout = <Readout reading={reading} onRetry={() => reading && readAt(reading.panel, reading.point, true)} />;
  // section 18's right column, from 1280 px with 1 or 2 panels: the list of notes, the note beside the viewer, the
  // readout
  const columnOn = column && count <= 2;
  const besideCanvas = columnOn && (notesOn || readOn);

  // the note beside the viewer: a new note's composer, or the thread a pin or the list opened, with its number
  const { beside, besideDraft, besideThread, drawing } = notes;
  const composing = Boolean(beside?.draft);
  const besideN = besideThread && noteNumbers(notes.besideList, image.kind).get(besideThread.id);
  const besideContent = composing
    ? besideDraft && (
        <PinComposer
          key={beside.draft}
          draftKey={beside.draft}
          describe={image.describe}
          fresh={beside.fresh}
          preview={null}
          uploading={false}
          atView={notes.atView}
          tool={drawing}
          onTool={notes.setTool}
          onGoTo={() => notes.goToNote({ anchor: besideDraft.anchor }, Math.max(0, beside.panel))}
          onSent={(thread) => notes.sent(thread, beside.panel)}
        />
      )
    : besideThread && <NoteSide thread={besideThread} n={besideN} shown={version.number} open={open} atView={notes.atView} onGoTo={() => notes.goToNote(besideThread, Math.max(0, beside.panel))} />;
  // panel i's notes: the marks of the note beside the viewer on its panel, its pins, its rectangle notes' outlines, cut
  // to the part of the width the pointer reaches it on while it is stacked for a compare mode
  const overlayOf = (i) => {
    if (!notesOn) return null;
    const [from, to] = stacked && i < 2 ? reachOf(cmp, i, { wipe, flipped }) : [0, 1];
    if (to <= from) return null;
    const handleOf = () => handles.current[i]?.h ?? null;
    return (
      <div className="absolute inset-0" style={from > 0 || to < 1 ? { clipPath: `inset(0 ${(1 - to) * 100}% 0 ${from * 100}%)` } : undefined}>
        <NotesLayer
          shapes={beside?.panel === i ? notes.shownMarks : NONE}
          tool={beside?.panel === i ? drawing : null}
          onShape={notes.addMark}
          media={() => image.media({ view: hosts.current[i] })}
          subscribe={subscribe}
        />
        <Pins
          notes={notes.pins[i]}
          panelOf={() => hosts.current[i]?.panel ?? null}
          hit={(x, y) => image.hit(hosts.current[i], x, y)}
          subscribe={subscribe}
          selected={beside?.thread ?? beside?.draft}
          onSelect={(id) => id !== beside?.draft && notes.putBeside({ thread: id, panel: i })}
        >
          <RectNotes notes={notes.pins[i]} handleOf={handleOf} subscribe={subscribe} drawing={drawingRect?.index === i ? rectOf(drawingRect) : null} />
        </Pins>
      </div>
    );
  };
  return (
    <div className="flex flex-col gap-3" style={barHeight ? { "--spiffa-toolbar-h": `${barHeight}px` } : undefined}>
      <ChannelFilters />
      <div ref={bar}>
        <Toolbar
          pictures={!file || pictures.includes(file) ? pictures : [file, ...pictures]}
          file={file}
          onFile={onFile}
          onFit={() => now.current.key("0")}
          onOneToOne={() => now.current.key("1")}
          zoom={ready ? zoom : null}
          reason={reason}
          channel={channel ?? "rgb"}
          onChannel={(ch) => change({ ch: ch === "rgb" ? null : ch })}
          tiled={tiled}
          onTile={(on) => change({ tile: on ? "1" : null })}
          reading={readOn}
          onRead={onRead}
          panels={count}
          most={most}
          onPanels={onPanels}
          cmp={cmp}
          reasons={{ diff: diffReason }}
          onCmp={(next) => change({ cmp: next })}
          onion={onion}
          onOnion={(v) => change({ onion: fractionWords(v) })}
          pin={notes.pinMode}
          onPin={notesOn ? notes.setPinMode : undefined}
          notes={notes.everyNote}
          onNotes={notes.setEveryNote}
          onScreenshot={notesOn ? () => notes.screenshot(shotClips) : undefined}
        />
      </div>
      {/* the readout beside the canvas in section 18's right column from 1280 px, under it on the phone */}
      <div className={`grid gap-6 ${besideCanvas ? "grid-cols-[minmax(0,1fr)_22.5rem]" : ""}`}>
        <div className="flex min-w-0 flex-col gap-2">
          <div
            ref={box}
            role="application"
            aria-label={`2D view: ${file?.name ?? "no picture"}`}
            aria-keyshortcuts={ready ? ["0", "1", "T", "I", notesOn && "N", cmp === "flip" && "Space"].filter(Boolean).join(" ") : undefined}
            aria-busy={panels.some((p, i) => !p.problem && (p.drawn?.type === "dzi" || p.drawn?.type === "image") && (phases[i] ?? "loading") === "loading")}
            tabIndex={0}
            onPointerMove={(e) => (pointer.current = { x: e.clientX, y: e.clientY })}
            onPointerLeave={() => (pointer.current = null)}
            className={`relative grid min-w-0 gap-2 rounded-3xl outline-none focus-visible:status-focused ${stacked ? GRID[1] : GRID[count]} ${COLUMN}`}
          >
            {panels.map((p, i) => (
              <ImagePanel
                key={i}
                ref={(el) => {
                  containers.current[i] = el;
                }}
                label={p.label}
                file={p.file}
                source={p.drawn}
                problem={p.problem}
                at={i === 0 ? viewOf(addressNow().vr) : null}
                channel={channel}
                tiled={tiled}
                pointing={readOn}
                stacked={stacked}
                header={
                  count > 1 && (
                    <PanelHeader
                      label={p.label}
                      source={p.source ?? onScreen}
                      file={p.file ?? null}
                      asset={asset}
                      version={version}
                      linked={linked}
                      onSource={(next) => onSource(i, next)}
                    />
                  )
                }
                onOriginal={() => setOriginals((old) => new Set(old).add(p.file.hash))}
                onRetry={() => retry(p.file.hash)}
                onPhase={setPhase(i)}
                onOpen={onOpen(i)}
                onClose={onClose(i)}
                onViewport={onViewport(i)}
                onPoint={pointOn(i)}
                overlay={overlayOf(i)}
                className={`${stacked ? "[grid-area:1/1]" : ""} ${notes.pinMode ? "cursor-crosshair" : ""}`}
              />
            ))}
            {stacked && cmp === "wipe" && <WipeDivider at={Math.round(wipe * 100)} onMove={(at) => change({ wipe: fractionWords(at / 100) })} />}
            {stacked && cmp === "flip" && <FlipChip shown={flipped ? "B" : "A"} onFlip={() => setFlipped((f) => !f)} />}
            {/* where the composer is in the Drawer, which a mark tool closes, the tools stay over the canvas */}
            {!columnOn && drawing && (
              <div className="absolute bottom-2 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2 rounded-2xl bg-surface p-1 shadow-md">
                <MarkTools tool={drawing} onTool={notes.setTool} />
                <Button size="sm" onPress={() => notes.setTool(null)}>
                  Done
                </Button>
              </div>
            )}
          </div>
          {sizeLines.map((line) => (
            <p key={line} className="text-sm text-muted">
              {line}
            </p>
          ))}
        </div>
        {(notesOn || (readOn && (columnOn || phone))) && (
          <aside aria-label="Details" className="flex min-w-0 flex-col gap-3">
            {notesOn && <NoteList groups={notes.noteGroups} selected={beside?.thread} onSelect={(id, panel) => notes.putBeside({ thread: id, panel })} />}
            {columnOn && (
              <ThreadSide column composing={composing}>
                {besideContent}
              </ThreadSide>
            )}
            {readOn && (columnOn || phone) && readout}
          </aside>
        )}
      </div>
      {!columnOn && (
        <ThreadSide hidden={Boolean(drawing)} composing={composing} label={composing ? "New note" : `Note ${besideN}`} onClose={() => notes.putBeside(null)}>
          {besideContent}
        </ThreadSide>
      )}
      {readOn && !columnOn && !phone && (
        <ThreadSide hidden={!drawer} label="Colour readout" onClose={() => setDrawer(false)}>
          {readout}
        </ThreadSide>
      )}
      {notes.shot && (
        <Screenshot
          key={notes.shot.key}
          draftKey={notes.shot.key}
          picture={notes.shot.picture}
          preparing="Preparing the picture"
          offWords={notes.words.off}
          pinAt={(screen) => {
            const { anchor, data } = api.drafts.peek(notes.shot.key);
            return image.shotPin(anchor, data?.parts, screen);
          }}
          onClose={() => notes.setShot(null)}
          onSent={(thread) => {
            notes.setShot(null);
            notes.sent(thread, Math.max(0, noteSources.findIndex(isShown)));
          }}
        />
      )}
    </div>
  );
}
