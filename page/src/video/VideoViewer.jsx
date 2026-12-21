import { useCallback, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Button, Chip, Skeleton, Tooltip } from "@heroui/react";
import { File, FileXmark } from "@gravity-ui/icons";
import { api, blobUrl, mediaOf } from "../api.js";
import RectNotes from "../image/RectNotes.jsx";
import { mediaFiles, playable } from "../media/files.js";
import MediaState from "../media/MediaState.jsx";
import { frameAt, frameSeconds, rateLabel } from "../media/time.js";
import NotesLayer from "../notes/NotesLayer.jsx";
import Screenshot from "../notes/Screenshot.jsx";
import { Actions, noteNumbers } from "../Thread.jsx";
import { MissingFile, StateCard, useMedia } from "../ui.jsx";
import { clipOf, clipProps, clips, LABELS, parseVs } from "../viewer/compare.js";
import { FlipChip, WipeDivider } from "../viewer/CompareControls.jsx";
import { anchorOn, markersOf, video, within } from "../viewer/content/video.js";
import PinComposer, { MarkTools } from "../viewer/PinComposer.jsx";
import Pins from "../viewer/Pins.jsx";
import ThreadSide, { NoteList, NoteSide } from "../viewer/ThreadSide.jsx";
import { useNotes, useNotesOn } from "../viewer/useNotes.js";
import { bindViewerKeys } from "../viewer/viewer-keys.js";
import { fileOf, fileParam, urlFile } from "../views/index.js";
import { readVideoAddress, writeVideoAddress } from "./address.js";
import { differenceImage } from "./difference.js";
import Guides from "./Guides.jsx";
import { videoKey } from "./keys.js";
import { onPlayAsked, takePlay } from "./play-range.js";
import { latestOnly } from "./scrub.js";
import { syncVideos } from "./sync.js";
import Timeline from "./Timeline.jsx";
import TimelineMarkers from "./TimelineMarkers.jsx";
import Transport, { FileSelect } from "./Transport.jsx";
import VideoPanel from "./VideoPanel.jsx";

// The video viewer (ui-spec.md section 33): one video file of the version at a time, its exact frame while paused, the
// transport row, the timeline and the keys. The <video> plays and each frame it presents is the frame shown; paused,
// the canvas shows that exact frame (VideoPanel.jsx). J steps back a frame per frame-time (a negative playbackRate
// throws in Chrome and Firefox), L plays at playbackRate 1, 2 and 4.
//
// With a version compared with it (?vs=, `other`; section 33, Compare) both videos run on the one transport: A, the
// version on screen, leads (its frames, its timeline, the address's f), and B keeps to A's time (sync.js), each panel
// at its own frame of that moment. Side by side, Wipe and A/B flip stack or place the two panels (compare.js clips);
// Difference shows |A − B| × 4 of the paused frames (difference.js) over A.
//
// The notes (section 33, Notes) are useNotes.js's, as the 2D viewer's are, on each panel's host (content/video.js): pins
// (Pins.jsx) and rectangle notes' outlines (image/RectNotes.jsx) at their points of the frame, and the marks of the
// note beside the viewer on the notes layer in the frame's units, each only while the panel shows a frame inside the
// note's range; in Pin mode (Pin, or N) a click or a tap is a point and a drag a rectangle, a playing video pausing
// first; the notes' markers on the timeline; the list of notes and the note beside the viewer in section 18's right
// column from 1280 px, else the list under the timeline and the note in the bottom Drawer; Screenshot.

// the fastest J and L go
const FASTEST = 4;
// the Difference's gain, as its caption says
const GAIN = 4;
const PLAYING_NO_DIFF = "Pause to see the difference";
// section 18's right column, from 1280 px (ui-spec.md section 18, Place)
const XL = "(min-width: 80rem)";
// a press that moves less than this, in CSS pixels, is a click (a pin in Pin mode); more draws a rectangle note
const CLICK = 6;
const NONE = [];
// the rectangle being drawn in Pin mode, {from, to} its corners in the frame's units, as [x, y, w, h]
const rectOf = ({ from, to }) => [Math.min(from[0], to[0]), Math.min(from[1], to[1]), Math.abs(to[0] - from[0]), Math.abs(to[1] - from[1])];
// the frame of one panel at the moment another's frame n starts, both at their rates, within `count` frames
const frameOn = (n, from, to, count) => Math.min(count - 1, frameAt(frameSeconds(n, from), to));
// a panel's host for the notes (content/video.js), whose frame area, flat panel handle and frame transform are those its
// VideoPanel's ref holds now
const hostOf = (ref) =>
  Object.defineProperties(
    {},
    {
      box: { get: () => ref.current?.box ?? null, enumerable: true },
      panel: { get: () => ref.current?.panel ?? null, enumerable: true },
      handle: { get: () => ref.current?.handle ?? null, enumerable: true },
    },
  );
// whether a version holds more than one video file of `file`'s role (a note then names its file)
const several = (version, file) => version.files.filter((f) => f.role === file.role && mediaOf(f.mime) === "video").length > 1;

// what shows instead of the viewer when `version` has no video to show (its files purged, or none), else null
export function noVideo(version, videos) {
  if (version.files.some((f) => f.purged)) return <StateCard icon={FileXmark} title="This version's files were removed" description="Its threads stay." />;
  if (videos.length === 0) return <StateCard icon={File} title="No video" description="This version has no video file." />;
  return null;
}

// the video files of `version` the viewer lists, the one ?file= names first when it is a video of another role
export function videosOf(version) {
  const listed = mediaFiles(version, "video").map((m) => m.file);
  const named = fileOf(version, urlFile());
  return named && mediaOf(named.mime) === "video" && !listed.includes(named) ? [named, ...listed] : listed;
}

// a video file's state while it cannot play: missing, or its playable copy not made (yet)
function FileState({ file }) {
  if (file.missing) return <MissingFile what="file" reason={file.missing} />;
  const play = playable(file, "video");
  return <MediaState state={play.state} reason={play.reason} originalSize={play.originalSize} downloadUrl={blobUrl(file.hash, file.name)} />;
}

// a version's label without its time: "v3 · 2 hours ago" → "v3"
const shortLabel = (label) => label.split(" · ")[0];

// the UI zones a file's publisher named in its meta, [] for none
const zonesOf = (file) => (Array.isArray(file?.meta?.uiZones) ? file.meta.uiZones : []);

// B, the side of `other` ({label, version} or {label, error}) compared with `file`, of the asset `slug` unless the
// address's vs names another: {label, asset, version, file, ready, state}, its file the one of the same role and name,
// else its first video; `state` what shows while it cannot play
function comparedSide(other, file, slug) {
  const label = `B · ${shortLabel(other.label)}`;
  const asset = parseVs(new URLSearchParams(location.search).get("vs"))?.asset ?? slug;
  if (other.error) return { label, asset, version: null, file: null, ready: false, state: <p className="text-sm text-muted">{other.error}</p> };
  const same = fileOf(other.version, fileParam(file));
  const videos = videosOf(other.version);
  const b = same && mediaOf(same.mime) === "video" ? same : videos[0];
  const none = noVideo(other.version, b ? [b] : []);
  if (none) return { label, asset, version: other.version, file: null, ready: false, state: none };
  const ready = !b.missing && playable(b, "video").state === "ready";
  return { label, asset, version: other.version, file: b, ready, state: ready ? null : <FileState file={b} /> };
}

// a panel's label over its frame, A at the start and B at the end, with the panel's own frame number `frame` when the
// two videos' rates differ (null: none)
function SideLabel({ text, end, frame }) {
  return (
    <Chip size="sm" variant="secondary" data-video-label="" className={`absolute top-2 z-10 ${end ? "end-2" : "start-2"}`}>
      <Chip.Label>
        {text}
        {frame !== null && <span className="ms-2 font-mono text-muted tabular-nums">{`f ${frame}`}</span>}
      </Chip.Label>
    </Chip>
  );
}

// a muted chip with its tooltip
function StateChip({ label, tip }) {
  const chip = (
    <Chip size="sm" variant="soft">
      <Chip.Label>{label}</Chip.Label>
    </Chip>
  );
  if (!tip) return chip;
  return (
    <Tooltip delay={300}>
      <Tooltip.Trigger role="presentation" tabIndex={0} className="inline-flex">
        {chip}
      </Tooltip.Trigger>
      <Tooltip.Content>{tip}</Tooltip.Content>
    </Tooltip>
  );
}

// One playable copy of `file` with its transport and timeline, keyed by the copy's hash (a reload of the version, its
// threads or its asset with the same copy never replaces its <video>); `videos` and onFile(key) are the File Select's.
// In a comparison `label` names the version on screen and `compared` is B (comparedSide's). It starts at the address's
// frame, In, Out, loop, compare mode, wipe and guides, and writes them back while it is not playing. `asset` and
// `version` are the page's, `threads` its threads placed on the version on screen, `open` the open composers' keys and
// `goTo` a note whose view Go to note asked for (the notes').
function Player({ asset, version, file, videos, onFile, label, compared, threads, open, goTo }) {
  const start = useState(() => readVideoAddress(location.search))[0];
  const [frames, setFrames] = useState(null);
  const [frame, setFrame] = useState(start.f);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  // J's frames back per frame-time, 0 while it does not run
  const [back, setBack] = useState(0);
  const [inAt, setIn] = useState(start.in);
  const [outAt, setOut] = useState(start.out);
  const [loop, setLoop] = useState(start.loop);
  const [cmp, setCmp] = useState(start.cmp);
  const [wipe, setWipe] = useState(start.wipe);
  const [guides, setGuides] = useState(start.g);
  const [flipped, setFlipped] = useState(false);
  // B's frames once open, the exact frames on A's and B's canvases, and the frames the Difference was made of
  const [framesB, setFramesB] = useState(null);
  const [drawn, setDrawn] = useState([null, null]);
  const [diffAt, setDiffAt] = useState(null);
  const frameBox = useRef(null);
  const panelA = useRef(null);
  const panelB = useRef(null);
  const diffCanvas = useRef(null);
  const frameNow = useRef(frame);
  frameNow.current = frame;
  const playingNow = useRef(playing);
  playingNow.current = playing;
  // the scrub under way (scrubStart), null when none; `scrubbing` while there is one
  const scrub = useRef(null);
  const [scrubbing, setScrubbing] = useState(false);
  const column = useMedia(XL);

  const count = frames?.count ?? 0;
  const last = count - 1;
  const clamp = (n) => Math.min(Math.max(n, 0), last);
  // what playing loops over: In to Out (either end the video's own when unset) while Loop is on
  const range = loop && frames ? [inAt ?? 0, outAt ?? last] : null;
  const moving = playing || back > 0;
  // the compare mode shown: Side by side until B can play
  const mode = compared?.ready ? cmp : "off";
  const modeNow = useRef(mode);
  modeNow.current = mode;
  const stacked = mode !== "off";
  // B's frame at the moment A's frame starts
  const frameB = frames && framesB ? frameOn(frame, frames.rate, framesB.rate, framesB.count) : frame;
  const diffKey = `${frame},${frameB}`;
  // videos of different rates are compared by time, each panel naming its own frame
  const ownFrames = frames && framesB && frames.rate[0] * framesB.rate[1] !== framesB.rate[0] * frames.rate[1];

  // ---- the notes (useNotes.js) on each panel's host (content/video.js): A, and B while it can play
  const notesOn = useNotesOn(true, true, threads);
  const actions = useContext(Actions);
  // each panel's host, kept as one object (the notes' noteAt finds the host it began on) whose fields follow the panel
  const hostA = useRef(null);
  const hostB = useRef(null);
  hostA.current ??= hostOf(panelA);
  hostB.current ??= hostOf(panelB);
  const hosts = useRef([]);
  const viewRef = useRef({});
  const moves = useRef(new Set());
  // where the pointer is over the frames (N pins there), and the rectangle drawn in Pin mode: {index, from, to}, its
  // corners in the frame's units
  const pointer = useRef(null);
  const [drawingRect, setDrawingRect] = useState(null);
  const subscribe = useCallback((fn) => {
    moves.current.add(fn);
    return () => moves.current.delete(fn);
  }, []);
  const inOut = inAt !== null || outAt !== null ? [inAt ?? 0, outAt ?? last] : null;
  const sources = [{ asset: asset.slug, version: version.number, role: file.role, profile: "", name: file.name }];
  const sides = [{ host: hostA, file, version, frame, rate: frames?.rate, count, range: inOut }];
  if (compared?.ready && compared.version) {
    const toB = (n) => frameOn(n, frames?.rate ?? [1, 1], framesB?.rate ?? frames?.rate ?? [1, 1], framesB?.count ?? count);
    sources.push({ asset: compared.asset, version: compared.version.number, role: compared.file.role, profile: "", name: compared.file.name });
    sides.push({ host: hostB, file: compared.file, version: compared.version, frame: frameB, rate: framesB?.rate, count: framesB?.count ?? 0, range: inOut && inOut.map(toB) });
  }
  hosts.current = sides.map(({ host, file: f, version: v, frame: n, rate, count: frameCount, range: r }, i) =>
    Object.assign(host.current, {
      label: LABELS[i],
      file: f,
      role: f.role,
      roles: [f.role],
      inner: NONE,
      frame: n,
      rate,
      count: frameCount,
      range: r,
      several: several(v, f),
    }),
  );
  viewRef.current = { cmp: mode };
  const onScreen = { asset: asset.slug, version: version.number };
  const notes = useNotes({
    content: video,
    notesOn,
    slug: asset.slug,
    version,
    threads,
    goTo,
    pool: frames ? true : null,
    sources,
    hosts,
    hostsChanged: `${frames ? 1 : 0}${framesB ? 1 : 0}:${frame}:${frameB}`,
    viewRef,
    subscribe,
    onView: () => {},
    again: () => {},
    holdStill: () => stop(),
    panelAt,
    goToOwn,
  });
  // the notes' layers hear each change of the frames shown or of their place
  useEffect(() => {
    for (const fn of moves.current) fn(true);
  }, [frame, frameB, mode, wipe, flipped]);

  // a note's Send names the file it is on (the anchor names it only among several of its role): the version's file of
  // the anchor's name, else the file its panel shows
  const sending = useMemo(
    () =>
      actions && {
        ...actions,
        newThread: (anchor, body, clientId, attached, on = {}) => {
          const onB = compared?.version && on.asset === compared.asset && on.version === compared.version.number && !(on.asset === asset.slug && on.version === version.number);
          const [v, f] = onB ? [compared.version, compared.file] : [version, file];
          const named = anchor.name && v.files.find((x) => x.name === anchor.name && mediaOf(x.mime) === "video");
          return actions.newThread(anchor, body, clientId, attached, { ...on, fileRole: on.fileRole ?? (named ?? f).role });
        },
      },
    [actions, compared, asset.slug, version, file],
  );

  // the panel at a point of the page ({x, y} in client pixels) and the point on it, {index, x, y}; null off every panel.
  // Stacked panels (a compare mode) answer the one the pointer reaches there (its clip, compare.js clipOf).
  function panelAt(x, y) {
    for (const index of [1, 0]) {
      const h = hosts.current[index];
      if (!h?.box || !h.panel) continue;
      const b = h.box.getBoundingClientRect();
      const [from, to] = clipOf(h.box);
      const across = (x - b.left) / b.width;
      if (y < b.top || y > b.bottom || across < from || across > to || to <= from) continue;
      return { index, x: x - b.left, y: y - b.top };
    }
    return null;
  }
  // Go to note's own part: the frame the note begins on, on the panel of that index (a note carried onto the version on
  // screen at its placedAnchor's), unless the video already plays inside its frames (Play this range)
  function goToOwn(anchor, index) {
    const t = threads?.find((x) => x.anchor === anchor);
    const shown = (t && anchorOn(t, sources[index] ?? sources[0], { sources, onScreen })) ?? anchor;
    const first = shown.frames?.[0];
    if (!Number.isInteger(first) || (playingNow.current && within(shown, index === 1 ? frameB : frameNow.current))) return { patch: {} };
    seek(index === 1 && frames && framesB ? frameOn(first, framesB.rate, frames.rate, frames.count) : first);
    return { patch: {} };
  }

  // the address's frames within the video, once its length is known
  useEffect(() => {
    if (!frames) return;
    const inside = (n) => (n === null ? null : Math.min(n, frames.count - 1));
    setFrame(inside);
    setIn(inside);
    setOut(inside);
  }, [frames]);

  useEffect(() => {
    if (!moving && !scrubbing) writeVideoAddress({ f: frame, in: inAt, out: outAt, loop, g: guides, ...(compared && { cmp, wipe }) });
  }, [frame, inAt, outAt, loop, guides, cmp, wipe, moving, scrubbing]);

  // Play this range (play-range.js): the range asked for in a loop, from its first frame
  useEffect(() => {
    if (!frames) return undefined;
    return onPlayAsked(() => {
      const asked = takePlay();
      if (!asked) return;
      const [first, end] = asked.map((n) => Math.min(Math.max(n, 0), frames.count - 1));
      setIn(first);
      setOut(end);
      setLoop(true);
      setFrame(first);
      frameNow.current = first;
      setBack(0);
      setSpeed(1);
      setPlaying(true);
    });
  }, [frames]);

  // B plays in A's time
  useEffect(() => {
    if (!playing || !frames || !framesB) return undefined;
    return syncVideos(panelA.current.video, panelB.current.video, { rateA: frames.rate, rateB: framesB.rate });
  }, [playing, frames, framesB]);

  // the Difference of the paused frames, once both canvases hold them
  useEffect(() => {
    if (mode !== "diff" || moving || drawn[0] !== frame || drawn[1] !== frameB) return;
    const d = differenceImage(panelA.current.pixels(), panelB.current.pixels(), GAIN);
    const c = diffCanvas.current;
    Object.assign(c, { width: d.width, height: d.height });
    c.getContext("2d").putImageData(d, 0, 0);
    setDiffAt(diffKey);
  }, [mode, moving, drawn, frame, frameB]);

  // J: a frame back per frame-time, `back` of them, until the first frame
  useEffect(() => {
    if (!back || !frames) return undefined;
    const [num, den] = frames.rate;
    const from = frameNow.current;
    const began = performance.now();
    let tick = requestAnimationFrame(function step(now) {
      const n = Math.max(0, from - Math.floor((((now - began) / 1000) * num * back) / den));
      setFrame(n);
      if (n === 0) setBack(0);
      else tick = requestAnimationFrame(step);
    });
    return () => cancelAnimationFrame(tick);
  }, [back, frames]);

  const stop = () => {
    setPlaying(false);
    setBack(0);
    setSpeed(1);
  };
  const play = (at) => {
    let from = frameNow.current;
    if (range && (from < range[0] || from >= range[1])) from = range[0];
    else if (!range && from >= last) from = 0;
    setFrame(from);
    setBack(0);
    setSpeed(at);
    setPlaying(true);
  };
  const seek = (n) => {
    stop();
    setFrame(clamp(n));
  };

  // A scrub (ui-spec.md section 33, Timeline): a press on the filmstrip or the waveform, the drag after it and its
  // release. Playback pauses while it lasts and goes on from where it is let go. Meanwhile the panels are held, and the
  // frame under the pointer is decoded on each panel (B's at the moment A's starts) and painted on all of them at once,
  // one frame at a time, the newest next (scrub.js), so the picture follows the pointer as fast as frames decode and
  // the panels stay in step; the frame number and the time follow every move. On release the panels draw the exact
  // frame let go, as a seek does.
  const scrubStart = () => {
    if (!frames || scrub.current) return;
    const resume = playing ? { speed } : back ? { back } : null;
    stop();
    const panels = [() => [panelA.current, (n) => n]];
    if (framesB) panels.push(() => [panelB.current, (n) => frameOn(n, frames.rate, framesB.rate, framesB.count)]);
    const s = { resume };
    s.want = latestOnly(async (n) => {
      const sides = panels.map((side) => side()).filter(([panel]) => panel);
      const bitmaps = await Promise.all(sides.map(([panel, at]) => panel.frameAt(at(n))));
      if (scrub.current !== s) return;
      sides.forEach(([panel, at], i) => panel.paint(at(n), bitmaps[i]));
    });
    scrub.current = s;
    setScrubbing(true);
  };
  const scrubTo = (n) => {
    if (!scrub.current) return;
    const at = clamp(n);
    frameNow.current = at;
    setFrame(at);
    scrub.current.want(at);
  };
  const scrubEnd = (n) => {
    const s = scrub.current;
    if (!s) return;
    scrub.current = null;
    setScrubbing(false);
    const at = clamp(n ?? frameNow.current);
    frameNow.current = at;
    setFrame(at);
    if (s.resume?.back) setBack(s.resume.back);
    else if (s.resume) play(s.resume.speed);
  };

  // the action of a key (keys.js) done; answers whether the viewer took it
  const act = (action) => {
    if (!action || !frames) return false;
    const now = frameNow.current;
    switch (action.type) {
      case "play":
        if (playing || back) stop();
        else play(1);
        return true;
      case "forward":
        if (playing) setSpeed((s) => Math.min(s * 2, FASTEST));
        else play(1);
        return true;
      case "back":
        setPlaying(false);
        setSpeed(1);
        setBack((b) => (b ? Math.min(b * 2, FASTEST) : 1));
        return true;
      case "step":
        seek(now + action.by);
        return true;
      case "first":
        seek(0);
        return true;
      case "last":
        seek(last);
        return true;
      case "in":
        setIn(now);
        if (outAt !== null && outAt < now) setOut(null);
        return true;
      case "out":
        setOut(now);
        if (inAt !== null && inAt > now) setIn(null);
        return true;
      case "clear":
        setIn(null);
        setOut(null);
        return true;
      case "loop":
        setLoop((on) => !on);
        return true;
      case "flip":
        setFlipped((f) => !f);
        return true;
      // N: a pin where the pointer is over a frame, else Pin mode on or off
      case "pin":
        if (!notesOn) return false;
        if (pointer.current) notes.pinAtPoint(pointer.current.x, pointer.current.y);
        else notes.setPinMode((on) => !on);
        return true;
      // Esc: the mark tool put away, else Pin mode
      case "away":
        if (notes.tool) notes.setTool(null);
        else if (notes.pinMode) notes.setPinMode(false);
        else return false;
        return true;
      default:
        return false;
    }
  };
  const acting = useRef(act);
  acting.current = act;
  useEffect(
    () =>
      bindViewerKeys(document, {
        // ← and → act on either panel's frame area while it has the focus
        canvas: () => (document.activeElement?.hasAttribute?.("data-video-box") ? document.activeElement : frameBox.current),
        key: (name, e) => acting.current(videoKey(name, e, { cmp: modeNow.current })),
      }),
    [],
  );

  // ---- the note beside the viewer: a new note's composer, or the thread a pin, a marker or the list opened
  const { beside, besideDraft, besideThread, drawing } = notes;
  const composing = Boolean(beside?.draft);
  const besideN = besideThread && noteNumbers(notes.besideList, video.kind).get(besideThread.id);
  // whether the panel of index i shows a frame inside the note beside the viewer's frames, where its marks show and are
  // drawn
  const besideShows = (i) => {
    if (beside?.panel !== i) return false;
    const anchor = besideDraft ? besideDraft.anchor : besideThread && anchorOn(besideThread, sources[i], { sources, onScreen });
    return within(anchor, hosts.current[i]?.frame);
  };
  const besidePanel = Math.max(0, beside?.panel ?? 0);
  const besideContent = composing
    ? besideDraft && (
        <PinComposer
          key={beside.draft}
          draftKey={beside.draft}
          describe={video.describe}
          fresh={beside.fresh}
          preview={null}
          uploading={false}
          atView={besideShows(besidePanel)}
          tool={besideShows(besidePanel) ? drawing : null}
          onTool={notes.setTool}
          onGoTo={() => notes.goToNote({ anchor: besideDraft.anchor }, besidePanel)}
          onSent={(thread) => notes.sent(thread, beside.panel)}
        />
      )
    : besideThread && <NoteSide thread={besideThread} n={besideN} shown={version.number} open={open} atView={besideShows(besidePanel)} onGoTo={() => notes.goToNote(besideThread, besidePanel)} />;
  // the markers of the notes on A's file (the list beside the viewer, too): the resolved and outdated ones with Notes on
  const markers = useMemo(() => {
    if (!notesOn || !frames) return NONE;
    const ctx = { sources, onScreen };
    const onA = (t) => (t.anchor?.screenshot ? t.asset === asset.slug && t.version === version.number : Boolean(anchorOn(t, sources[0], ctx)));
    const byId = new Map(threads.map((t) => [t.id, t]));
    return markersOf(threads, frames.rate).filter((m) => onA(byId.get(m.id)) && (notes.everyNote || m.state === "open" || m.state === "moved"));
    // sources are A's file and B's, which their keys name
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [notesOn, frames, threads, notes.everyNote, file, compared?.file, asset.slug, version.number]);
  const listed = [
    {
      key: "A",
      title: "",
      notes: markers.map((m) => {
        const thread = threads.find((t) => t.id === m.id);
        return { id: m.id, n: m.n, resolved: thread.resolved, outdated: m.state === "outdated", thread, panel: 0 };
      }),
    },
  ];
  // a marker or a row of the list: its note beside the viewer, at its first frame
  const select = (id) => {
    const m = markers.find((x) => x.id === id);
    notes.putBeside({ thread: id, panel: 0 });
    if (m) seek(m.first);
  };
  // Pin mode's press on panel i's frame: a playing video pauses; a click or a tap is a pin there, a drag a rectangle
  const press = useRef(null);
  const pinGestures = (i) => ({
    onPointerDown: (e) => {
      if (e.button !== 0) return;
      e.currentTarget.setPointerCapture(e.pointerId);
      if (moving) stop();
      const b = e.currentTarget.getBoundingClientRect();
      press.current = { at: [e.clientX - b.left, e.clientY - b.top] };
    },
    onPointerMove: (e) => {
      const h = hosts.current[i]?.handle;
      if (!press.current || !h) return;
      const b = e.currentTarget.getBoundingClientRect();
      const at = [e.clientX - b.left, e.clientY - b.top];
      const from = press.current.at;
      if (Math.hypot(at[0] - from[0], at[1] - from[1]) > CLICK) setDrawingRect({ index: i, from: h.screenToImage(from), to: h.screenToImage(at) });
    },
    onPointerUp: (e) => {
      const h = hosts.current[i]?.handle;
      if (!press.current || !h) return;
      const b = e.currentTarget.getBoundingClientRect();
      const at = [e.clientX - b.left, e.clientY - b.top];
      const from = press.current.at;
      press.current = null;
      setDrawingRect(null);
      if (Math.hypot(at[0] - from[0], at[1] - from[1]) <= CLICK) notes.pinAt({ index: i, x: at[0], y: at[1] });
      else notes.noteAt(i, "rectangle", (ctx) => video.rectAnchor(rectOf({ from: h.screenToImage(from), to: h.screenToImage(at) }), ctx));
    },
    onPointerCancel: () => {
      press.current = null;
      setDrawingRect(null);
    },
    // the press is the note's, not a play or a pause of the frame area under it
    onClick: (e) => e.stopPropagation(),
  });
  // panel i's notes over its frame: the marks of the note beside the viewer while its frames show, its pins, its
  // rectangle notes' outlines, and in Pin mode the press that pins
  const notesOver = (i) => {
    if (!notesOn) return null;
    const shows = besideShows(i);
    return (
      <div className="pointer-events-none absolute inset-0 z-10" onClick={(e) => e.stopPropagation()}>
        {notes.pinMode && !drawing && <div data-pin-gestures="" className="pointer-events-auto absolute inset-0 cursor-crosshair touch-none" {...pinGestures(i)} />}
        <NotesLayer
          shapes={shows ? notes.shownMarks : NONE}
          tool={shows ? drawing : null}
          onShape={notes.addMark}
          media={() => video.media({ view: hosts.current[i] })}
          subscribe={subscribe}
        />
        <Pins
          notes={notes.pins[i]}
          panelOf={() => hosts.current[i]?.panel ?? null}
          hit={(x, y) => video.hit(hosts.current[i], x, y)}
          subscribe={subscribe}
          selected={beside?.thread ?? beside?.draft}
          onSelect={(id) => id !== beside?.draft && notes.putBeside({ thread: id, panel: i })}
        >
          <RectNotes
            notes={notes.pins[i]}
            handleOf={() => hosts.current[i]?.handle ?? null}
            subscribe={subscribe}
            drawing={drawingRect?.index === i ? rectOf(drawingRect) : null}
          />
        </Pins>
      </div>
    );
  };

  const rate = frames?.rate;
  const speedLabel = playing && speed !== 1 ? `${speed}×` : back ? `−${back}×` : null;
  const chips = frames && (frames.mode === "seek" || file.media?.hdr) && (
    <>
      {frames.mode === "seek" && <StateChip label="Frames by seeking" tip="This browser can't decode frames itself; steps seek the video" />}
      {file.media?.hdr && <StateChip label="HDR shown as SDR" />}
    </>
  );
  // each side's part of the frame width shown: in Difference A's, with the Difference over it
  const [clipA, clipB] = clips(mode === "diff" ? "flip" : mode, { wipe: wipe * 100, flipped: mode === "flip" && flipped });
  const showsDiff = mode === "diff" && !moving && diffAt === diffKey;
  const overlay = (side, sideFile) => (size) => (
    <>
      {side === "A" && mode === "diff" && (
        <canvas ref={diffCanvas} data-difference="" data-frames={diffAt ?? undefined} hidden={!showsDiff} className="absolute inset-0 size-full object-contain" />
      )}
      <Guides size={size} shown={guides} zones={zonesOf(sideFile)} />
      {compared && (
        <SideLabel text={side === "A" ? `A · ${shortLabel(label)}` : compared.label} end={side === "B"} frame={ownFrames ? (side === "A" ? frame : frameB) : null} />
      )}
      {notesOver(side === "A" ? 0 : 1)}
    </>
  );
  const zones = [...new Set([file, compared?.file].flatMap((f) => zonesOf(f).map((z) => z.name)))];
  // a Screenshot takes both panels side by side in a comparison
  const shotClips = [
    [0, 1],
    [0, 1],
  ];
  return (
    <>
      <div className={`grid gap-6 ${column && notesOn ? "grid-cols-[minmax(0,1fr)_22.5rem]" : ""}`}>
        <div className="flex min-w-0 flex-col gap-3">
          <div
            className={compared && !stacked ? "grid gap-4 lg:grid-cols-2" : "relative"}
            onPointerMove={(e) => (pointer.current = { x: e.clientX, y: e.clientY })}
            onPointerLeave={() => (pointer.current = null)}
          >
            <div data-video-side={compared ? "A" : undefined} {...clipProps(clipA)} className="min-w-0">
              <VideoPanel
                file={file}
                rate={file.media?.rate}
                frame={frame}
                playing={playing}
                held={scrubbing}
                speed={speed}
                range={range}
                onFrame={setFrame}
                onFrames={setFrames}
                onDrawn={(n) => setDrawn((d) => [n, d[1]])}
                onEnded={stop}
                onPress={() => act({ type: "play" })}
                frameRef={frameBox}
                overlay={overlay("A", file)}
                ref={panelA}
              />
            </div>
            {compared && (
              <div data-video-side="B" {...clipProps(clipB)} className={stacked ? "absolute inset-0" : "min-w-0"}>
                {compared.ready ? (
                  <VideoPanel
                    file={compared.file}
                    rate={compared.file.media?.rate}
                    frame={frameB}
                    playing={playing}
                    held={scrubbing}
                    speed={speed}
                    onFrames={setFramesB}
                    onDrawn={(n) => setDrawn((d) => [d[0], n])}
                    onPress={() => act({ type: "play" })}
                    overlay={overlay("B", compared.file)}
                    ref={panelB}
                  />
                ) : (
                  <div className="flex flex-col gap-2">
                    <p className="text-sm text-muted">{compared.label}</p>
                    {compared.state}
                  </div>
                )}
              </div>
            )}
            {mode === "wipe" && <WipeDivider at={Math.round(wipe * 100)} onMove={(at) => setWipe(at / 100)} />}
            {mode === "flip" && <FlipChip shown={flipped ? "B" : "A"} onFlip={() => setFlipped((f) => !f)} />}
            {showsDiff && (
              <Chip size="sm" variant="secondary" className="absolute bottom-2 left-1/2 z-10 -translate-x-1/2">
                <Chip.Label>{`Difference ×${GAIN}`}</Chip.Label>
              </Chip>
            )}
            {/* where the composer is in the Drawer, which a mark tool closes, the tools stay over the frame */}
            {!column && drawing && (
              <div className="absolute bottom-2 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2 rounded-2xl bg-surface p-1 shadow-md">
                <MarkTools tool={drawing} onTool={notes.setTool} />
                <Button size="sm" onPress={() => notes.setTool(null)}>
                  Done
                </Button>
              </div>
            )}
          </div>
          {file.media?.vfr && rate && <p className="text-sm text-muted">{`Variable frame rate: shown at ${rateLabel(rate)} fps, frames renumbered`}</p>}
          {frames && (
            <>
              <Transport
                videos={videos}
                file={file}
                onFile={onFile}
                playing={playing || back > 0}
                onPlay={() => act({ type: "play" })}
                onStep={(by) => act({ type: "step", by })}
                frame={frame}
                count={count}
                rate={rate}
                speed={speedLabel}
                inAt={inAt}
                outAt={outAt}
                onIn={() => act({ type: "in" })}
                onOut={() => act({ type: "out" })}
                loop={loop}
                onLoop={setLoop}
                chips={chips}
                guides={{ zones, shown: guides, onGuides: setGuides }}
                compare={compared?.ready ? { cmp, reasons: { diff: moving ? PLAYING_NO_DIFF : null }, onCmp: setCmp } : null}
                notes={
                  notesOn
                    ? {
                        pin: notes.pinMode,
                        onPin: notes.setPinMode,
                        on: notes.everyNote,
                        onNotes: notes.setEveryNote,
                        onScreenshot: () => notes.screenshot(shotClips),
                      }
                    : null
                }
              />
              <Timeline
                media={file.media}
                count={count}
                rate={rate}
                frame={frame}
                inAt={inAt}
                outAt={outAt}
                onScrub={{ start: scrubStart, to: scrubTo, end: scrubEnd }}
                markers={notesOn && <TimelineMarkers markers={markers} count={count} selected={beside?.thread} onSelect={(m) => select(m.id)} />}
              />
            </>
          )}
        </div>
        {notesOn && (
          <aside aria-label="Details" className="flex min-w-0 flex-col gap-3">
            <NoteList groups={listed} selected={beside?.thread} onSelect={(id) => select(id)} />
            {column && (
              <Actions.Provider value={sending}>
                <ThreadSide column composing={composing}>
                  {besideContent}
                </ThreadSide>
              </Actions.Provider>
            )}
          </aside>
        )}
      </div>
      {notesOn && !column && (
        <Actions.Provider value={sending}>
          <ThreadSide hidden={Boolean(drawing)} composing={composing} label={composing ? "New note" : `Note ${besideN}`} onClose={() => notes.putBeside(null)}>
            {besideContent}
          </ThreadSide>
        </Actions.Provider>
      )}
      {notes.shot && (
        <Actions.Provider value={sending}>
          <Screenshot
            key={notes.shot.key}
            draftKey={notes.shot.key}
            picture={notes.shot.picture}
            preparing="Preparing the picture"
            offWords={notes.words.off}
            pinAt={(screen) => {
              const { anchor, data } = api.drafts.peek(notes.shot.key);
              return video.shotPin(anchor, data?.frames, screen);
            }}
            onClose={() => notes.setShot(null)}
            onSent={(thread) => {
              notes.setShot(null);
              notes.sent(thread, 0);
            }}
          />
        </Actions.Provider>
      )}
    </>
  );
}

// VideoViewer({asset, version, videos, label, other, threads, open, goTo}): the video of `videos` (the version's video
// files the viewer lists, videosOf's) that the address's `file` names, else the first, in its Player once its playable
// copy is made, else its state; `label` names the version, `other` is a version compared with it ({label, version} or
// {label, error}; {label} while it is read); `threads`, `open` and `goTo` are the notes' (Player). Another file chosen
// starts at its first frame, with no In or Out.
export default function VideoViewer({ asset, version, videos, label, other, threads, open, goTo }) {
  const [named, setNamed] = useState(() => readVideoAddress(location.search).file);
  useEffect(() => {
    const onUrl = () => setNamed(readVideoAddress(location.search).file);
    addEventListener("popstate", onUrl);
    return () => removeEventListener("popstate", onUrl);
  }, []);
  const chosen = fileOf(version, named);
  const file = (chosen && videos.find((f) => f.id === chosen.id)) || videos[0];
  const onFile = (key) => {
    writeVideoAddress({ file: key, f: 0, in: null, out: null });
    setNamed(key);
  };
  if (other && !other.version && !other.error) return <Skeleton className="h-96 rounded-3xl" />;
  const compared = other ? comparedSide(other, file, asset.slug) : null;
  if (!file.missing && playable(file, "video").state === "ready") {
    // a comparison's Player is its own, keyed by B's file too: it starts from the address the comparison left
    const key = compared ? `${file.view.hash}|${compared.file?.id ?? "none"}` : file.view.hash;
    return (
      <Player key={key} asset={asset} version={version} file={file} videos={videos} onFile={onFile} label={label} compared={compared} threads={threads} open={open} goTo={goTo} />
    );
  }
  return (
    <div className="flex flex-col gap-3">
      {videos.length > 1 && <FileSelect videos={videos} file={file} onFile={onFile} />}
      <FileState file={file} />
    </div>
  );
}
