import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, toast } from "@heroui/react";
import { api, saveView, sentence } from "../api.js";
import NotesLayer from "../notes/NotesLayer.jsx";
import Screenshot from "../notes/Screenshot.jsx";
import { noteNumbers } from "../Thread.jsx";
import { AlertActions, useMedia } from "../ui.jsx";
import { aimOf, automate, holdMode, waitReady } from "./automation.js";
import { anchorOf, bookmarkOf, presetCamera, SLOTS } from "./bookmarks.js";
import { createCameraRig } from "./camera.js";
import { clips, LABELS, WIPE_START } from "./compare.js";
import { FlipChip, WipeDivider } from "./CompareControls.jsx";
import { PanelSlot } from "./Panels.jsx";
import PinComposer, { MarkTools } from "./PinComposer.jsx";
import Pins from "./Pins.jsx";
import { createRendererPool, PHONE } from "./renderers.js";
import { VIEW_NAMES } from "./Toolbar.jsx";
import ThreadSide, { NoteList, NoteSide } from "./ThreadSide.jsx";
import { patchView, readViewState, writeViewState } from "./url.js";
import { useNotes, useNotesOn } from "./useNotes.js";
import { bindViewerKeys } from "./viewer-keys.js";
import { atView, namedCameras } from "./views.js";
import ViewsMenu from "./ViewsMenu.jsx";

// The 3D viewer (ui-spec.md section 18), a host that draws any content through its adapter (content.js; a model's is
// content/model.js): the content's toolbar, then the canvas box with 1 to 4 panels (Panels.jsx), each drawing its
// source with the content into a panel from the panel pool (renderers.js), all turned by one camera rig with the
// content's controls (camera.js), or showing a linked image's picture; with 2 panels a compare mode (compare.js). The
// panels' words under it, and the list of notes and the content's cards in the right column (under the canvas below
// 1280 px, and with 3 or 4 panels), with the note beside the viewer between them there (a bottom Drawer elsewhere). The
// view lives in the address (url.js), with the keys the content owns. On the phone at most 2 panels. The Alerts of a
// lost device and of a view that stopped drawing are the viewer's, the content's own come first; each panel's load
// states are its own. The Views Dropdown is the viewer's, of the content's named views (content.js cameras: the
// address's preset, dropped once the camera moves off it) and the asset's bookmarks (bookmarks.js: keys 1–9 recall
// one, Shift+1–9 save the view as one, 0 goes back to the first camera).
//   content: the content adapter (content.js), the same for the viewer's life
//   version: the version on screen, panel A's source unless the address names another; slug its asset
//   asset: the asset on screen ({slug, kind, meta, versions, links}), as the content takes it
//   derived: Asset.jsx's count of live refreshes after news of the asset's derived files, for the content
//   chrome: the toolbar, the panels' headers, the words and the right column (off for capture mode)
//   address: the view is read from the address and written to it, and the viewer is window.spiffaViewer (automation.js)
//   size: capture mode's {width, height}, the canvas box alone at that size
//   comparing: Asset.jsx's comparison (its vs, or a model's p2), read again from the address when it changes
//   onAddress(): the viewer wrote the panels into the address (Asset.jsx reads its comparison again)
//   threads: the asset's threads (Thread.jsx threadOf), placed on the version on screen; open: the open composers' keys;
//   goTo: {id}, a note whose view Go to view asked for (Asset.jsx), a new object for each ask. With these, and on the
//     asset page only, the viewer has its notes (useNotes.js), each sent through Thread.jsx's Actions

// the canvas box: in the content column, as high as the window less the sticky header, the toolbar's measured height
// (--spiffa-toolbar-h: its rows as they wrap, one row's until it is measured) and the tabs and gaps around them (6.25rem),
// so its foot shows with the page scrolled to the tabs; at least 420 px, and 60dvh on the phone
const COLUMN = "h-[calc(100dvh-var(--spiffa-sticky-h)-var(--spiffa-toolbar-h,2.75rem)-6.25rem)] min-h-105 max-md:h-[60dvh] max-md:min-h-0";
// the panels' grid by their number (ui-spec.md section 18, Panels): 2 side by side, 3 across, 4 in 2 × 2
const GRID = { 1: "grid-cols-1", 2: "grid-cols-2", 3: "grid-cols-3", 4: "grid-cols-2 grid-rows-2" };
// the right column, from 1280 px (ui-spec.md section 18, Place)
const XL = "(min-width: 80rem)";
// a press that moves less than this, in CSS pixels, is a click (a pin in Pin mode), not a move of the camera
const CLICK = 5;
// the content's state of a content that keeps none (content.js use)
const NOTHING = {};
const noUse = () => NOTHING;
// no marks
const NONE = [];

// the box's keys of a content that places none of its own (content.js use: keys): the viewer's alone
const viewerKeys = ({ pin, flip }) => [pin, flip];
// the digits' keys (viewer-keys.js names them by key position)
const DIGIT = /^[0-9]$/;

// the title of the Alert of a view that stopped, and the state of a panel it stopped on (docs/automation.md); a panel's
// state before its slot tells it
const STOPPED = "Couldn't draw this view";
const STOPPED_STATE = { state: "model-failed", alert: STOPPED };
const NO_STATE = { state: "loading", alert: null };
// the view's fields that spiffaViewer.setView sets on the clock in place, with no new panels (the clip's), and those
// after which the panels open at their own first camera, the named view's or the address's (a camera with them wins)
const CLOCK_FIELDS = ["clip", "t", "play", "speed", "loop", "shapes", "mo"];
const PLACING_FIELDS = ["preset", "line", "fit"];

const sameSpot = (a, b) => a.fov === b.fov && a.position.every((v, i) => v === b.position[i]) && a.target.every((v, i) => v === b.target[i]);

// a state's sources up to its panels, each with its asset and look, `onScreen` (the version on screen's source,
// {asset, version, role, profile}) where it names none, in that state's file and look (a change of the view is written
// before the viewer draws it)
function resolve(state, onScreen) {
  const shown = { ...onScreen, role: state.role, profile: state.profile ?? onScreen.profile };
  const sourceOf = (source) => (source ? { ...source, asset: source.asset ?? shown.asset, profile: source.profile ?? shown.profile } : shown);
  return { ...state, sources: state.sources.map((source, i) => (i >= state.panels ? null : sourceOf(source))) };
}

// an Alert above the canvas box with Reload view, which makes the panels anew; announced, as what it tells of comes
// without the owner doing anything or after a camera move
function ReloadAlert({ status, title, children, onReload }) {
  return (
    <Alert status={status} role="alert" className="flex-wrap">
      <Alert.Indicator />
      <Alert.Content className="h-auto basis-0">
        <Alert.Title>{title}</Alert.Title>
        <Alert.Description>{children}</Alert.Description>
      </Alert.Content>
      <AlertActions>
        <Button size="sm" variant="secondary" onPress={onReload}>
          Reload view
        </Button>
      </AlertActions>
    </Alert>
  );
}

export default function Viewer({
  content,
  version,
  slug,
  asset = null,
  derived = 0,
  chrome = true,
  address = true,
  size = null,
  comparing = null,
  onAddress,
  threads = null,
  open = null,
  goTo = null,
}) {
  const { urlKeys } = content;
  const box = useRef(null);
  // the toolbar, whose height the canvas box's leaves room for as its rows wrap (COLUMN)
  const bar = useRef(null);
  const [barHeight, setBarHeight] = useState(null);
  // the layer the camera rig listens on, over the panels' canvases and under every control over them, so a press on a
  // control never moves the camera
  const turns = useRef(null);
  // the view as the address holds it, as the content opens it; `view` draws the toolbar, viewRef is what the handlers
  // read and change
  const opening = (search) => {
    const state = readViewState(search, urlKeys);
    return content.opening ? content.opening(state, { search, version, chrome }) : state;
  };
  const [view, setView] = useState(() => opening(address ? location.search : ""));
  const viewRef = useRef(view);
  // the camera rig on the canvas box, whether the camera has its place (from the address, or the first view of the
  // first content in), and that place, or the camera the address took last: a camera that rests anywhere else goes into
  // the address
  const rig = useRef(null);
  const placed = useRef(false);
  const seen = useRef(null);
  // the panel pool, for the viewer's life
  const [pool, setPool] = useState(null);
  // each slot's panel on screen, by index (Panels.jsx PanelSlot); hostsChanged counts changes
  const hosts = useRef([]);
  const [hostsChanged, setHostsChanged] = useState(0);
  // the cameras the panels drew: each fn(rest) after a panel drew a camera, and with rest once the camera rests or a
  // panel came on screen (Pins.jsx); subscribe(fn) answers the call that stops it
  const moves = useRef(new Set());
  const moved = useCallback((rest) => moves.current.forEach((fn) => fn(rest)), []);
  const subscribe = useCallback((fn) => {
    moves.current.add(fn);
    return () => moves.current.delete(fn);
  }, []);
  // Try again and Reload view make the panels anew
  const [attempt, setAttempt] = useState(0);
  const again = useCallback(() => setAttempt((n) => n + 1), []);
  // each slot's load state (loading, shown, failed, copy), and each panel's state with its words (Panels.jsx PanelSlot;
  // docs/automation.md), by index
  const [phases, setPhases] = useState({});
  const panelStates = useRef([]);
  // the clock held by spiffaViewer.step (or from the start by capture mode's hold=1), for the viewer's life: every panel a
  // slot opens from then on starts held
  const held = useRef(holdMode(location.search));
  // the device lost, and what stopped the view: {override, message}, override the view Spiffa couldn't show (none: a
  // frame failed)
  const [lost, setLost] = useState(false);
  const [stopped, setStopped] = useState(null);
  // each panel's words, by label (the content's say)
  const [lines, setLines] = useState({});
  const setWords = useCallback((label, words) => setLines((old) => ((old[label] ?? []).join("\n") === words.join("\n") ? old : { ...old, [label]: words })), []);
  // how many renderers the panels draw with, for diagnostics (data-renderers)
  const [poolInfo, setPoolInfo] = useState(null);
  // the wipe divider's place in %, and whether A/B flip shows B
  const [wipe, setWipe] = useState(WIPE_START);
  const [flipped, setFlipped] = useState(false);
  const phone = useMedia(PHONE);
  const notesOn = useNotesOn(chrome, address, threads);
  // the asset's bookmarks by slot (its meta.views), and those saved here since it was read
  const savedViews = asset?.meta?.views;
  const [bookmarks, setBookmarks] = useState(() => savedViews ?? {});
  useEffect(() => setBookmarks(savedViews ?? {}), [savedViews]);
  // the bookmarks as the rig's rests and the panels' first place read them
  const bookmarksRef = useRef(bookmarks);
  bookmarksRef.current = bookmarks;
  // the content's state (content.js use), as the handlers read it
  const ownRef = useRef(NOTHING);
  // the asset on screen, as the slots' loads read it then
  const assetRef = useRef(asset);
  assetRef.current = asset;
  const own = () => ownRef.current;
  // the notes (useNotes.js), as the content's own notes reach them (host.note)
  const notesRef = useRef(null);
  // the content's rig as it is now (content.js use: rig, for a content whose controls change live), else its own; the
  // camera as the address keeps it: a map's with its height, by the controls the live rig has (a change of the view
  // that changes them sets its camera before the viewer draws again: Go to view's mode). Read when called, as the rig's
  // rests are heard by the handlers of the viewer's first render.
  const rigNow = () => own().rig ?? content.rig;
  const kept = (camera) => ({
    position: camera.position,
    target: camera.target,
    fov: camera.fov,
    ...((rig.current?.controls() ?? rigNow().controls) === "map" && camera.height !== undefined && { height: camera.height }),
  });

  // the panels and their sources: panel A's is the version on screen unless the address names another; a source of the
  // older `vs` key on this asset has no asset of its own. The version on screen is in the content's look for it (its
  // word; Three.js for a content that names none), so a panel added shows it as panel A does.
  const count = Math.min(view.panels, phone ? 2 : 4);
  const cmp = count === 2 ? view.cmp : "off";
  const onScreenOf = (word) => ({ asset: slug, version: version.number, role: view.role, profile: word });
  const shownRef = useRef(null);
  const resolved = useCallback((state) => resolve(state, shownRef.current), []);
  const sourcesFor = (word) => resolve({ ...view, panels: count }, onScreenOf(word)).sources.slice(0, count);

  // writes the view into the address: with more than one panel, every panel's source
  const write = useCallback(
    (state) => {
      if (!address) return;
      writeViewState(state.panels > 1 ? resolved(state) : state, urlKeys);
      onAddress?.();
    },
    [address, onAddress, resolved, urlKeys],
  );

  // a panel on screen could not draw the view: an override view it could not make (`override`), or a frame that
  // failed. The view stops with the Alert and Reload view, and spiffaViewer.ready() fails; the content puts back what the
  // panel showed (a model's View select and the address at the override view it showed). The first failure's words
  // stay.
  const stop = useCallback(
    (h, error, override) => {
      if (!hosts.current.includes(h)) return;
      h.stopped ??= error;
      const back = own().stopped?.(hosts.current.indexOf(h), override);
      if (back) {
        viewRef.current = { ...viewRef.current, ...back };
        setView(viewRef.current);
        write(viewRef.current);
      }
      setStopped((old) => old ?? { override, message: error.message });
    },
    [write],
  );

  // the panel's words, for the lines under the canvas, while that panel is on screen: a picture has none, anything else
  // what the content says
  const say = useCallback(
    (label, panel) => {
      const h = hosts.current.find((x) => x?.label === label);
      if (h?.panel !== panel) return;
      if (!panel) setWords(label, []);
      else own().say?.(label, panel);
    },
    [setWords],
  );

  // the camera come to rest at `now`: into the address unless the address has it, as the content keeps the view then
  function rested(now) {
    const keep = own().rested?.(now) ?? ((next) => next);
    if (sameSpot(seen.current, now)) return;
    seen.current = now;
    let next = keep({ ...viewRef.current, camera: kept(now) });
    // a camera at rest off the named view leaves it
    if (next.preset && !atView(presetNow(next.preset), now)) next = { ...next, preset: null };
    viewRef.current = next;
    setView(next);
    write(next);
  }

  // a change of the view from the toolbar, a panel's header or a key: into the address, then to the panels or the rig
  // (the content's react)
  function onView(patch) {
    const next = viewWith({ ...viewRef.current, ...patch }, patch);
    viewRef.current = next;
    setView(next);
    write(next);
    own().react?.(patch, next);
    if ("cmp" in patch) setFlipped(false);
  }
  // the view `next` with the fields `patch` changed: a new panel shows the version on screen, and panel B's source takes
  // vs's place in the address; panel A's source names the look chosen for it (as the LOD sets every source's file)
  function viewWith(next, patch) {
    if ("panels" in patch) next = { ...resolved({ ...next, panels: patch.panels }), cmp: patch.panels === 2 ? next.cmp : "off" };
    if (patch.profile && next.sources[0]) next = { ...next, sources: next.sources.map((s, i) => (i === 0 ? { ...s, profile: patch.profile } : s)) };
    return next;
  }
  // a source chosen for the panel of that index: the other panels on screen keep the sources they show (resolved)
  const onSource = (index, source) => {
    const shown = resolved({ ...viewRef.current, panels: count }).sources;
    onView({ sources: viewRef.current.sources.map((s, i) => (i === index ? source : i < count ? shown[i] : s)) });
  };

  // the panels' pin layers and Adjust's handles read the panel of each slot, null while there is none, and the content's
  // hit on it
  const panelOf = useMemo(
    () =>
      LABELS.map((_, i) => () => {
        const h = hosts.current[i];
        return h?.panel && !h.stopped ? h.panel : null;
      }),
    [],
  );
  const hitOf = useMemo(() => LABELS.map((_, i) => (x, y) => content.hit(hosts.current[i], x, y)), [content]);
  // where the content places a pin on each slot's panel now (content.js pinPlace), for a content that places them so
  const placeOf = useMemo(() => content.pinPlace && LABELS.map((_, i) => (note) => content.pinPlace(note, hosts.current[i])), [content]);

  // on the phone, 2 panels of one look share one canvas with its post pass off (renderers.js); one panel, or panels of
  // two looks, share nothing. Each slot's look (Panels.jsx), and whether each slot's panel opens together with the
  // other, decided once both looks are known: until then a slot keeps what it opened with, and a new one waits
  // (undefined)
  const [looks, setLooks] = useState({});
  const pairs = phone && count === 2;
  const [decided, setDecided] = useState(() => (pairs ? [] : Array(count).fill(false)));
  useEffect(() => {
    setDecided((old) => {
      const known = looks[0] !== undefined && looks[1] !== undefined;
      const next = Array.from({ length: count }, (_, i) => (!pairs ? false : known ? looks[0] !== null && looks[0] === looks[1] : old[i]));
      return next.length === old.length && next.every((v, i) => v === old[i]) ? old : next;
    });
  }, [pairs, count, looks]);
  const together = (index) => (pairs ? decided[index] : false);

  // the content's state; with it the sources, each in the content's look
  const ownNow = (content.use ?? noUse)({
    view,
    viewRef,
    setView,
    count,
    cmp,
    version,
    slug,
    asset,
    derived,
    chrome,
    size,
    notesOn,
    pairs,
    looks,
    hosts,
    hostsChanged,
    phases,
    rig,
    placed,
    sourcesFor,
    resolved,
    write,
    onView,
    onSource,
    stop,
    say,
    moved,
    rested,
    setWords,
    again,
    panelOf,
    subscribe,
    note: (index, kind, anchorOf) => notesRef.current?.noteAt(index, kind, anchorOf) ?? Promise.resolve(null),
  });
  ownRef.current = ownNow;
  const word = ownNow.word === undefined ? "three" : ownNow.word;
  shownRef.current = onScreenOf(word);
  const sources = sourcesFor(word);

  // the panels from the address again when Asset.jsx's comparison or the version on screen changes (Compare, Stop
  // comparing, the version picker), written back as the viewer writes them: the older `vs` key becomes p2
  useEffect(() => {
    if (!address) return;
    const read = opening(location.search);
    const next = { ...viewRef.current, panels: read.panels, cmp: read.cmp, sources: read.sources };
    viewRef.current = next;
    setView(next);
    write(next);
    // write is the same for one comparison
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [address, comparing, version.number]);

  // the file shown (role) and Auto or As in the game (lod) from the address again when the page moves to another
  // address (api.js navigate: a model file picked in the side panel's Files) and on Back and Forward: the content shows
  // it as it shows a role chosen (a model's showRole: a level is every panel's, another file panel A's), else every
  // panel shows it
  const roleNow = useRef(null);
  roleNow.current = (read) => {
    const { role, lod } = viewRef.current;
    if (read.role === role && read.lod === lod) return;
    if (own().showRole) own().showRole(read.role, read.lod);
    else onView({ role: read.role, lod: read.lod });
  };
  useEffect(() => {
    if (!address) return undefined;
    const onUrl = () => roleNow.current(readViewState(location.search, urlKeys));
    addEventListener("popstate", onUrl);
    return () => removeEventListener("popstate", onUrl);
  }, [address, urlKeys]);

  // the panels' sources go into the address once the look of the version on screen is known
  useEffect(() => {
    if (word !== null && viewRef.current.panels > 1) write(viewRef.current);
  }, [word, write]);

  // the compare modes stack the 2 panels in one place
  const stacked = cmp !== "off";
  const shownClips = clips(cmp, { wipe, flipped });

  // the panel at a point of the page ({x, y} in client pixels) and the point on it: {index, x, y}; null off every
  // panel. Stacked panels (a compare mode) answer the one that shows there, B over A. A panel is measured by its slot,
  // which shows it whichever canvas draws it (an override view, a renderer export or a stand-in hides its own).
  function panelAt(x, y) {
    for (const index of stacked ? [1, 0] : sources.keys()) {
      const slot = hosts.current[index]?.box;
      if (!slot) continue;
      const b = slot.getBoundingClientRect();
      const [from, to] = index < 2 ? shownClips[index] : [0, 1];
      const across = (x - b.left) / b.width;
      if (y < b.top || y > b.bottom || across < from || across > to || to <= from) continue;
      return { index, x: x - b.left, y: y - b.top };
    }
    return null;
  }

  // the camera stops where it is before a picture is taken from it (a pin's, Screenshot): the content's own motion as
  // any input on the canvas stops it (a model's turntable), and the rig's easing where the camera is now
  function holdStill() {
    own().input?.();
    rig.current.set(rig.current.get());
  }

  // the rig and the address at `camera` (Go to view)
  function setCamera(camera) {
    rig.current.set(camera);
    placed.current = true;
    seen.current = rig.current.get();
    viewRef.current = { ...viewRef.current, camera: kept(camera) };
    setView(viewRef.current);
    write(viewRef.current);
  }

  // the named views of panel A as it draws now (views.js namedCameras), null while it shows nothing
  const namedNow = () => namedCameras(content, hosts.current[0]);
  // the camera of the preset `name` on panel A (bookmarks.js presetCamera: a bookmark's for 1–9, else the named view's)
  const presetNow = (name) => presetCamera(name, bookmarksRef.current, namedNow);
  // a named view chosen: its settings (as the content's Settings sets them), the preset, and its camera
  function chooseView(name) {
    const named = namedNow()?.[name];
    if (!named || !rig.current) return;
    if (named.ps) own().settings?.({ ...viewRef.current.settings, ...named.ps });
    onView({ preset: name });
    setCamera(named.camera);
  }
  // 0: the first camera of panel A's content (content.js frame), with no named view
  function home() {
    const h = hosts.current[0];
    if (!h?.info || !rig.current) return false;
    const { clientWidth: width, clientHeight: height } = h.box;
    onView({ preset: null });
    setCamera(content.frame(h.info, { aspect: width && height ? width / height : 1, projection: rig.current.get().projection }));
    return true;
  }

  const notes = useNotes({
    content,
    notesOn,
    slug,
    version,
    threads,
    goTo,
    pool,
    sources,
    hosts,
    hostsChanged,
    rig,
    viewRef,
    subscribe,
    onView,
    setCamera,
    again,
    holdStill,
    panelAt,
    goToOwn: (anchor, index) => own().goTo?.(anchor, index),
  });
  notesRef.current = notesOn ? notes : null;

  // a bookmark recalled: Go to view of its anchor on panel A, with the address's preset at its number; false for a
  // slot that holds none
  function recall(key) {
    const saved = bookmarksRef.current[key];
    if (!saved || !rig.current) return false;
    notes.goToNote({ anchor: anchorOf(saved) }, 0);
    onView({ preset: key });
    return true;
  }
  // the address's preset=1–9 with no camera of its own: panel A opens at that bookmark's camera (Panels.jsx place,
  // presetCamera), and once it shows, the bookmark is recalled for its view keys too (an override, a pose); a slot
  // that holds none leaves the preset
  const slotted = useRef(SLOTS.includes(view.preset) && !view.camera ? view.preset : null);
  useEffect(() => {
    const key = slotted.current;
    if (!key || !hosts.current[0]?.info) return;
    slotted.current = null;
    if (!recall(key)) onView({ preset: null });
    // recall reads the view as it is now
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostsChanged]);
  // the view saved as bookmark `key` (the owner's: the server refuses anyone else, and the toast says why): what a
  // Screenshot's anchor keeps of panel A's view, without its picture
  async function saveBookmark(key) {
    const h = hosts.current[0];
    if (!slug || !h?.panel || h.stopped) return;
    const bookmark = bookmarkOf(content.screenshotAnchor({ camera: h.panel.getCamera(), view: h, state: viewRef.current, image: null, panels: [] }));
    try {
      await saveView(slug, key, bookmark);
      setBookmarks((old) => ({ ...old, [key]: bookmark }));
      toast.success(`Saved as bookmark ${key}`);
    } catch (e) {
      toast.danger(sentence(e.message));
    }
  }
  // the Views Dropdown's groups: the content's own state's, where its data defines them (a scene's cameras), else the
  // content's; and what it names its views and bookmarks with, a view the groups lack by the content's words for it
  const cameraGroups = ownNow.cameraGroups ?? content.cameraGroups;
  const unknownView = ownNow.unknownCamera;
  const viewNames = useMemo(
    () => ({ views: Object.fromEntries((cameraGroups ?? []).flatMap(({ items }) => items.map(([name, words]) => [name, words]))), overrides: VIEW_NAMES, unknown: unknownView }),
    [cameraGroups, unknownView],
  );
  // where the pointer is over the canvas box (N pins there), and where the press began (a click pins in Pin mode)
  const pointer = useRef(null);
  const pressed = useRef(null);

  // what the slots share (Panels.jsx PanelSlot); the content's state is read as it is then
  const ctx = useMemo(
    () => ({
      content,
      get own() {
        return ownRef.current;
      },
      get asset() {
        return assetRef.current;
      },
      pool,
      rig,
      placed,
      seen,
      view: viewRef,
      // the camera of the address's preset on the panel of view h, for its first place (presetCamera)
      presetCamera: (name, h) => presetCamera(name, bookmarksRef.current, () => namedCameras(content, h)),
      // the rig's own shape, for a first view of a slot with no size
      aspect: () => (turns.current?.clientWidth && turns.current.clientHeight ? turns.current.clientWidth / turns.current.clientHeight : 1),
      // a slot's host on screen; `leaving`, once that host's panel is let go, which clears it while no newer one came
      host(index, h, leaving) {
        if (!leaving || hosts.current[index] === leaving) hosts.current[index] = h;
        setHostsChanged((n) => n + 1);
        moved(true);
      },
      say,
      stop,
      lost: () => setLost(true),
      again,
      look: (index, look) => setLooks((old) => (old[index] === look ? old : { ...old, [index]: look })),
      moved: () => moved(false),
      state: (index, state) => (panelStates.current[index] = state),
      held: () => held.current,
    }),
    [content, pool, say, stop, moved, again],
  );
  const onPhase = useCallback((index, phase) => setPhases((old) => (old[index] === phase ? old : { ...old, [index]: phase })), []);

  // the camera rig and the panel pool, for the viewer's life: the camera from the address, if any; every change goes to
  // the panels, and the camera the user moved into the address once it rests
  useEffect(() => {
    const { camera, ortho } = viewRef.current;
    const { controls, floor } = rigNow();
    const r = createCameraRig(turns.current, { projection: controls === "map" || ortho ? "orthographic" : "perspective", controls, floor });
    rig.current = r;
    if (camera) {
      r.set(camera);
      placed.current = true;
      seen.current = r.get();
    }
    const stops = [
      r.onChange((now) => hosts.current.forEach((h) => h?.send?.(now))),
      // the rig rests once before anything is placed, at its origin; and when the content says a rest is none (a
      // model's turntable's steps)
      r.onRest((now) => {
        if (own().resting?.() === false) return;
        moved(true);
        if (placed.current) rested(now);
      }),
    ];
    // capture mode's panels are a capture page's (render-profiles.md: createRenderer's purpose)
    setPool(createRendererPool({ stage: box.current, purpose: size ? "capture" : "view" }));
    return () => {
      for (const unsubscribe of stops) unsubscribe();
      r.dispose();
      rig.current = null;
    };
    // the rig and the pool live as long as the canvas box
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // a new attempt clears the Alerts of the one before
  useEffect(() => {
    setLost(false);
    setStopped(null);
  }, [attempt]);

  // the hosts beyond the panels' number are gone (cut off, never padded with holes); what the pool draws with, once the
  // panels changed, and the content hears of it
  useEffect(() => {
    hosts.current.splice(count);
    if (pool) setPoolInfo(pool.diagnostics());
    own().panelsChanged?.();
  }, [count, hostsChanged, pool]);

  // the toolbar's height as its rows wrap, which the canvas box's leaves room for
  useEffect(() => {
    const element = bar.current;
    if (!element) return undefined;
    const observer = new ResizeObserver(() => setBarHeight(element.offsetHeight));
    observer.observe(element);
    return () => observer.disconnect();
  }, [chrome]);

  // a compare mode's clips are CSS for panels on canvases of their own, and the scissor rectangles of panels on one
  // canvas, which draw them anew
  useEffect(() => {
    for (const h of hosts.current.slice(0, 2)) h?.panel?.render().catch((e) => stop(h, e));
  }, [cmp, wipe, flipped, stop]);

  // spiffaViewer.setCamera (docs/automation.md): the camera there as one moved by hand, looking along its quaternion
  // when it gives no target (at the distance of the target before), in ortho for an orthographic projection, with no
  // named view
  function placeCamera(next) {
    const now = rig.current.get();
    if (!next.target && !next.quaternion) throw new Error("setCamera needs a target or a quaternion.");
    const target = next.target ?? aimOf(next, Math.hypot(...now.position.map((p, i) => p - now.target[i])) || 1);
    const projection = next.projection ?? now.projection;
    const patch = {};
    if (viewRef.current.preset !== null) patch.preset = null;
    if ((projection === "orthographic") !== viewRef.current.ortho) patch.ortho = projection === "orthographic";
    if (Object.keys(patch).length) onView(patch);
    setCamera({ position: next.position, target, fov: next.fov ?? now.fov, projection, ...(next.height !== undefined && { height: next.height }) });
  }

  // spiffaViewer.setView: the view with `patch` on it (url.js patchView), into the address. A patch of the clip's fields
  // alone poses the panels in place; any other makes the panels anew (as Reload view does) with the new view, so they
  // draw what a page loaded at that address draws: a named view, a lineup or a size opens at its own first camera
  // unless the patch sets one. Answers whether the panels are made anew.
  function patchTo(patch) {
    const before = viewRef.current;
    let next = patchView(before, patch, urlKeys);
    const changed = Object.keys(next).filter((key) => JSON.stringify(next[key]) !== JSON.stringify(before[key]));
    const fields = Object.fromEntries(changed.map((key) => [key, next[key]]));
    next = viewWith(next, fields);
    const placing = !changed.includes("camera") && changed.some((key) => PLACING_FIELDS.includes(key));
    if (placing) next = { ...next, camera: null };
    viewRef.current = next;
    setView(next);
    write(next);
    if (changed.includes("cmp")) setFlipped(false);
    if (changed.some((key) => CLOCK_FIELDS.includes(key))) own().animate?.(next);
    if (changed.every((key) => CLOCK_FIELDS.includes(key))) return false;
    // what a load does not set: the rig's projection and the turntable
    const live = Object.fromEntries(Object.entries(fields).filter(([key]) => key === "ortho" || key === "turn"));
    if (Object.keys(live).length) own().react?.(live, next);
    if (next.camera && changed.includes("camera")) {
      rig.current.set(next.camera);
      placed.current = true;
      seen.current = rig.current.get();
    } else if (placing) {
      placed.current = false;
    }
    again();
    return true;
  }

  // what spiffaViewer.info() tells (docs/automation.md): panel A's backend and adapter, and each panel on screen: its
  // source, its state and words (PanelSlot's), the lines under the canvas, and the content's part (content.js info)
  function info() {
    const d = hosts.current[0]?.panel?.diagnostics();
    return {
      backend: d ? d.renderer.backend.toLowerCase() : null,
      adapter: d?.renderer.adapter ?? null,
      panels: sources.map((source, index) => {
        const h = hosts.current[index];
        const { state, alert } = panelStates.current[index] ?? NO_STATE;
        const { alert: words = null, ...own } = ownNow.info?.(h, index, source) ?? {};
        return {
          label: LABELS[index],
          asset: source.asset,
          version: source.version,
          role: h?.role ?? source.role,
          ...own,
          state,
          alert: state === "ready" ? words : alert,
          // why the view stopped drawing on this panel (a frame that failed, the GPU's error among them), else null
          reason: h?.stopped ? h.stopped.message : null,
          notes: lines[LABELS[index]] ?? [],
        };
      }),
    };
  }

  // spiffaViewer's ways that read the viewer as it is when called
  const driven = useRef(null);
  driven.current = {
    count,
    placeCamera,
    patchTo,
    info,
    getView: () => ({ state: { ...viewRef.current, ...own().live?.() }, camera: rig.current.get() }),
    step: (seconds) => own().step?.(seconds),
  };

  // window.spiffaViewer: ready once every panel on screen has its content in and drawn (automation.js waitReady: a panel
  // gives its host a moment after the viewer is on screen, once the pool is made and its slot drawn), then captures of
  // panel A with the layers of its pin layer that captures carry, the camera and the view set, what draws, panel A's
  // frames measured and the clock stepped (automation.js; docs/automation.md)
  useEffect(() => {
    if (!address) return undefined;
    // the hosts of the panels on screen by index, undefined for one not given yet: as many as there are now, so that a
    // setView that took some away waits on those left, not on the ones gone
    const shownHosts = () => Array.from({ length: driven.current.count }, (_, i) => hosts.current[i]);
    const ready = waitReady({ hosts: shownHosts, subscribe, stop });
    // panel A's panel once every panel is ready, to `what` its view
    const panelA = async (what) => {
      await ready();
      const h = hosts.current[0];
      if (!h.panel) throw new Error(`Panel A shows a picture: there is no view to ${what}.`);
      return h.panel;
    };
    // after setView made the panels anew: every panel on screen a new one, then ready
    const renewed = (old) =>
      new Promise((resolve) => {
        const fresh = () => shownHosts().every((h) => h && !old.includes(h));
        if (fresh()) return resolve();
        const off = subscribe(() => {
          if (!fresh()) return;
          off();
          resolve();
        });
        return undefined;
      });
    return automate({
      ready,
      async capture(options) {
        return (await (await panelA("capture")).capture(options)).blob;
      },
      // panel A's pin layer, whose layers that captures carry are drawn over its capture
      layers: () => hosts.current[0]?.box?.querySelector("svg[data-pin-layer]") ?? null,
      async setCamera(camera) {
        driven.current.placeCamera(camera);
        await ready();
      },
      async setView(patch) {
        const old = shownHosts();
        if (driven.current.patchTo(patch)) await renewed(old);
        await ready();
      },
      getView: () => driven.current.getView(),
      info: () => driven.current.info(),
      // backend in info()'s words
      async measure(options) {
        const measured = await (await panelA("measure")).measure(options);
        return { ...measured, backend: measured.backend.toLowerCase() };
      },
      async step(seconds) {
        if (!(seconds >= 0)) throw new Error("step takes seconds, 0 or more.");
        await ready();
        held.current = true;
        driven.current.step(seconds);
        await Promise.all(shownHosts().map((h) => h?.panel && !h.stopped && h.panel.step(seconds)));
      },
    });
  }, [address, count, stop, subscribe]);

  // the pointer over the canvas box, for N and the panel the content follows (a model's Adjust handles, a scene's
  // readout: the panel and the point on it); a click on it in Pin mode, which a move of the camera is not
  const onPointerMove = (e) => {
    pointer.current = { x: e.clientX, y: e.clientY };
    const at = panelAt(e.clientX, e.clientY);
    own().point?.(at?.index ?? null, at);
  };
  const onTurnsDown = (e) => (pressed.current = { x: e.clientX, y: e.clientY });
  const onTurnsClick = (e) => {
    const from = pressed.current;
    pressed.current = null;
    if (!from || Math.hypot(e.clientX - from.x, e.clientY - from.y) > CLICK) return;
    if (notes.pinMode) notes.pinAtPoint(e.clientX, e.clientY);
    else own().click?.(panelAt(e.clientX, e.clientY));
  };

  // the viewer's keys (ui-spec.md section 18, Keys; viewer-keys.js names them): Esc puts the mark tool away, the digits
  // are the bookmarks' (0 the first camera), then the content's (a model's O, T, K and the arrows, and in Adjust W, E,
  // R and Esc; a scene's M, S, A, J), then N a pin where the pointer is (Pin mode with the pointer elsewhere), Space
  // A/B flip. Any key in the box is input the content
  // hears. Read when pressed, as the handler lives as long as the viewer.
  const keyRef = useRef(null);
  keyRef.current = (name, e) => {
    if (box.current?.contains(e.target)) own().input?.(e);
    if (name === "Escape" && notes.tool) {
      notes.setTool(null);
      return true;
    }
    if (DIGIT.test(name)) {
      if (name === "0") return home();
      if (!e.shiftKey) return recall(name);
      saveBookmark(name);
      return true;
    }
    if (own().key?.(name, e)) return true;
    if (name === "n" && notesOn) {
      if (pointer.current) notes.pinAtPoint(pointer.current.x, pointer.current.y);
      else notes.setPinMode((on) => !on);
      return true;
    }
    if (name === "Space" && cmp === "flip") {
      setFlipped((f) => !f);
      return true;
    }
    return false;
  };
  useEffect(() => bindViewerKeys(document, { canvas: () => box.current, key: (name, e) => keyRef.current(name, e) }), []);

  const states = !size;
  const many = count > 1;
  // the list of notes and the content's cards, at the canvas's right from 1280 px with 1 or 2 panels (ui-spec.md
  // section 18, Place), while there is either
  const side = chrome && slug && (notesOn || content.Side);
  const column = useMedia(XL) && count <= 2;
  const words = many ? LABELS.slice(0, count).flatMap((label) => (lines[label] ?? []).map((w) => `${label}: ${w}`)) : (lines.A ?? []);
  const { beside, besideDraft, besideThread, drawing } = notes;
  const { Tools, Overlay, Side, Compose } = content;
  // the note beside the viewer: a pin's composer, or the thread a pin opened, with its number
  const composing = Boolean(beside?.draft);
  const besideN = besideThread && noteNumbers(notes.besideList, content.kind).get(besideThread.id);
  const besideContent = composing
    ? besideDraft && (
        <PinComposer
          key={beside.draft}
          draftKey={beside.draft}
          describe={content.describe}
          extra={Compose && <Compose own={ownNow} draftKey={beside.draft} draft={besideDraft} view={hosts.current[beside.panel] ?? null} />}
          fresh={beside.fresh}
          preview={notes.preview?.key === beside.draft ? notes.preview.url : null}
          uploading={notes.preview?.key === beside.draft && notes.preview.uploading}
          atView={notes.atView}
          tool={drawing}
          onTool={notes.setTool}
          onGoTo={() => notes.goToNote({ anchor: besideDraft.anchor }, Math.max(0, beside.panel))}
          onSent={(thread) => notes.sent(thread, beside.panel)}
        />
      )
    : besideThread && (
        <NoteSide
          thread={besideThread}
          n={besideN}
          shown={version.number}
          open={open}
          atView={notes.atView}
          onGoTo={() => notes.goToNote(besideThread, Math.max(0, beside.panel))}
        />
      );
  const isOnScreen = (source) => source.asset === slug && source.version === version.number;
  return (
    <div className="flex flex-col gap-3" style={barHeight ? { "--spiffa-toolbar-h": `${barHeight}px` } : undefined}>
      {chrome && Tools && (
        <div ref={bar}>
          <Tools
            own={ownNow}
            host={{
              view: { ...view, panels: count, cmp },
              onView,
              phone,
              pin: notes.pinMode,
              onPin: notesOn ? notes.setPinMode : undefined,
              notes: notes.everyNote,
              onNotes: notes.setEveryNote,
              onScreenshot: notesOn ? () => notes.screenshot(shownClips) : undefined,
              views: content.cameras && (
                <ViewsMenu
                  label={content.camerasLabel}
                  groups={cameraGroups}
                  read={namedNow}
                  bookmarks={bookmarks}
                  names={viewNames}
                  onChoose={chooseView}
                  onRecall={recall}
                  onSave={saveBookmark}
                />
              ),
            }}
          />
        </div>
      )}
      <div className={`grid gap-6 ${side && count <= 2 ? "xl:grid-cols-[minmax(0,1fr)_22.5rem]" : ""}`}>
        <div className="flex min-w-0 flex-col gap-3">
          {ownNow.alerts}
          {states && lost && (
            <ReloadAlert status="warning" title="The graphics device was lost" onReload={again}>
              The browser stopped drawing this view.
            </ReloadAlert>
          )}
          {states && !lost && stopped && (
            <ReloadAlert status="danger" title={STOPPED} onReload={again}>
              {ownNow.stoppedWords?.(stopped) || `Spiffa couldn't draw a frame: ${sentence(stopped.message)}`}
            </ReloadAlert>
          )}
          {/* the keys are on the box, the camera rig on a layer over the panels' canvases (the panels may put other
              canvases in place of their own) and under the controls over them */}
          <div
            ref={box}
            role="application"
            aria-label={ownNow.label ?? `3D view: ${count} panels`}
            aria-keyshortcuts={(ownNow.keys ?? viewerKeys)({ pin: notesOn && "N", flip: cmp === "flip" && "Space" })
              .filter(Boolean)
              .join(" ")}
            aria-busy={Object.entries(phases).some(([i, p]) => i < count && p === "loading")}
            data-renderers={poolInfo?.renderers}
            data-panels={poolInfo?.panels}
            tabIndex={0}
            onPointerDown={(e) => {
              own().input?.();
              own().press?.(panelAt(e.clientX, e.clientY)?.index ?? null);
            }}
            onWheel={() => own().input?.()}
            onPointerMove={onPointerMove}
            onPointerLeave={() => {
              pointer.current = null;
              own().leave?.();
            }}
            className={`relative grid gap-2 rounded-3xl outline-none focus-visible:status-focused ${stacked ? "grid-cols-1" : GRID[count]} ${size ? "" : COLUMN}`}
            style={size ? { width: size.width, height: size.height } : undefined}
          >
            {pool &&
              sources.map((source, index) => {
                const label = LABELS[index];
                const stackedSlot = stacked && index < 2;
                const here = notesOn ? notes.pins[index] : NONE;
                return (
                  <PanelSlot
                    key={index}
                    index={index}
                    label={label}
                    source={source}
                    slug={slug}
                    version={version}
                    view={view}
                    attempt={attempt}
                    together={together(index)}
                    clip={index < 2 ? shownClips[index] : [0, 1]}
                    stacked={stackedSlot}
                    ctx={ctx}
                    onPhase={onPhase}
                    lost={lost}
                    over={hosts.current[index]?.stopped ? STOPPED_STATE : (ownNow.panelState?.(index) ?? null)}
                    hits={notesOn && (notes.pinMode || notes.pins[index].length > 0)}
                    className={`${stackedSlot ? "col-start-1 row-start-1" : ""} overflow-hidden rounded-3xl ${stackedSlot && index === 1 ? "" : "bg-surface-secondary"}`}
                    header={chrome && many && ownNow.header && ((picture, roles) => ownNow.header(index, source, picture, roles))}
                    overlay={
                      <>
                        {ownNow.under?.(index)}
                        {notesOn && (
                          <NotesLayer
                            shapes={beside?.panel === index ? notes.shownMarks : NONE}
                            tool={beside?.panel === index ? drawing : null}
                            onShape={notes.addMark}
                            media={(at) => content.media({ size: at, view: hosts.current[index] ?? null, state: viewRef.current })}
                            subscribe={subscribe}
                          />
                        )}
                        {(notesOn || Overlay) && (
                          <Pins
                            notes={here}
                            place={placeOf?.[index]}
                            panelOf={panelOf[index]}
                            hit={hitOf[index]}
                            hides={content.hides}
                            subscribe={subscribe}
                            selected={beside?.thread ?? beside?.draft}
                            onSelect={(id) => id !== beside?.draft && notes.putBeside({ thread: id, panel: index })}
                          >
                            {Overlay && (
                              <Overlay
                                own={ownNow}
                                index={index}
                                view={hosts.current[index] ?? null}
                                source={source}
                                notes={here}
                                panelOf={panelOf[index]}
                                subscribe={subscribe}
                              />
                            )}
                          </Pins>
                        )}
                        {ownNow.over?.(index, here)}
                      </>
                    }
                  />
                );
              })}
            <div ref={turns} className={`absolute inset-0 z-[2] ${notes.pinMode ? "cursor-crosshair" : ""}`} onPointerDown={onTurnsDown} onClick={onTurnsClick} />
            {cmp === "wipe" && <WipeDivider at={wipe} onMove={setWipe} />}
            {cmp === "flip" && <FlipChip shown={flipped ? "B" : "A"} onFlip={() => setFlipped((f) => !f)} />}
            {/* where the composer is in the Drawer, which a mark tool closes, the tools stay over the canvas */}
            {!column && drawing && (
              <div className="absolute bottom-2 left-1/2 z-20 flex -translate-x-1/2 items-center gap-2 rounded-2xl bg-surface p-1 shadow-md">
                <MarkTools tool={drawing} onTool={notes.setTool} />
                <Button size="sm" onPress={() => notes.setTool(null)}>
                  Done
                </Button>
              </div>
            )}
          </div>
          {chrome && ownNow.below}
          {chrome && words.length > 0 && (
            <ul aria-label="About this view" className="flex flex-col gap-1 text-sm text-muted">
              {words.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          )}
        </div>
        {side && (
          <aside aria-label="Details" className="flex min-w-0 flex-col gap-3">
            {notesOn && <NoteList groups={notes.noteGroups} selected={beside?.thread} onSelect={(id, panel) => notes.putBeside({ thread: id, panel })} />}
            {column && (
              <ThreadSide column composing={composing}>
                {besideContent}
              </ThreadSide>
            )}
            {Side && <Side own={ownNow} host={{ onSent: notes.sent }} />}
          </aside>
        )}
      </div>
      {!column && (
        <ThreadSide hidden={Boolean(drawing)} composing={composing} label={composing ? "New note" : `Note ${besideN}`} onClose={() => notes.putBeside(null)}>
          {besideContent}
        </ThreadSide>
      )}
      {ownNow.dialog}
      {notes.shot && (
        <Screenshot
          key={notes.shot.key}
          draftKey={notes.shot.key}
          picture={notes.shot.picture}
          offWords={notes.words.off}
          pinWords={content.pinWords}
          onHit={(index, x, y) => notes.hitShot(api.drafts.peek(notes.shot.key).anchor, index, x, y)}
          onClose={() => notes.setShot(null)}
          onSent={(thread) => {
            notes.setShot(null);
            notes.sent(thread, Math.max(0, sources.findIndex(isOnScreen)));
          }}
        />
      )}
    </div>
  );
}
