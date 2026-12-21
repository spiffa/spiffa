import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Button, Chip, Kbd, Label, Link, ListBox, Select, Skeleton, Switch, Toolbar as Bar, ToggleButton, Tooltip, buttonVariants, toast } from "@heroui/react";
import {
  ArrowRotateRight,
  Camera,
  ChartAreaStacked,
  Comments,
  File,
  FileXmark,
  MagnifierMinus,
  MagnifierPlus,
  MapPin,
  Pause,
  Play,
  TriangleExclamation,
} from "@gravity-ui/icons";
import { PENDING_POLL, api, blobUrl, mediaOf, sentence } from "../api.js";
import { useLocal } from "../Chrome.jsx";
import { GeneralComposer } from "../Conversation.jsx";
import { mediaPeaks, mediaStats } from "../media/fetch.js";
import { mediaFiles, playable } from "../media/files.js";
import MediaState, { BackLink } from "../media/MediaState.jsx";
import { formatTime } from "../media/time.js";
import Waveform from "../media/Waveform.jsx";
import { PICTURE_LEAST, tokenColour } from "../notes/compose.js";
import NotesLayer from "../notes/NotesLayer.jsx";
import Screenshot from "../notes/Screenshot.jsx";
import { noteNumbers } from "../Thread.jsx";
import { MissingFile, StateCard, useMedia } from "../ui.jsx";
import { audio, anchorOn, noteKindOf, toMediaOn, toScreenOn } from "../viewer/content/audio.js";
import { flatPanel } from "../viewer/flat-panel.js";
import { fileToLoad } from "../viewer/light-copy.js";
import PinComposer, { MarkTools } from "../viewer/PinComposer.jsx";
import Pins from "../viewer/Pins.jsx";
import { sizeWords } from "../viewer/sizes.js";
import ThreadSide, { NoteList, NoteSide } from "../viewer/ThreadSide.jsx";
import { useNotes, useNotesOn } from "../viewer/useNotes.js";
import { bindViewerKeys } from "../viewer/viewer-keys.js";
import { fileOf, fileParam, urlFile } from "../views/index.js";
import { readAudioAddress, writeAudioAddress } from "./address.js";
import { createEngine } from "./engine.js";
import { EnginePlayer } from "./engine-player.js";
import { audioKey } from "./keys.js";
import { levelSource, matchGains } from "./levels.js";
import LoudnessCard from "./LoudnessCard.jsx";
import NoteRegions from "./NoteRegions.jsx";
import Room from "./Room.jsx";
import { addressed, cellAt, filesOf, gridOf, moveFrom, roomOf } from "./room.js";
import { scaleOf } from "./scale.js";
import Spectrogram from "./Spectrogram.jsx";

// The audio viewer (ui-spec.md section 34): one sound file of the version at a time, drawn as its waveform from the
// server's peaks and its spectrogram from the server's tiles, with the transport row, the keys, and the Loudness card
// in the right column; over it the listening room (Room.jsx) when the version has several sounds to switch between or
// is compared with another. Every sound plays through one Web Audio engine (engine.js), which decodes a sound only
// once it is to be heard, within its budget.

// the view's heights in CSS pixels, on a computer and on the phone (section 34, Place)
const WAVE = [96, 72];
const SPEC = [192, 128];
// the gap between the view's rows (gap-2), where the spectrogram's rows would start while it is hidden
const GAP = 8;
const PHONE = "(max-width: 767px)";
// section 18's right column, from 1280 px (ui-spec.md section 18, Place)
const XL = "(min-width: 80rem)";
// the zoom buttons' step, and the most pixels a second they zoom to (Waveform.jsx's wheel goes as far)
const ZOOM_STEP = 2;
const MAX_ZOOM = 2000;
// a press in Pin mode that moves less than this, in CSS pixels, is a click (a moment); more drags a range
const CLICK = 6;
const NONE = [];
// the sample rate assumed for the Hz axis until the sound's stats say
const RATE = 48000;
// what the chip beside a sound's light copy says (the server's audio-proxy)
const COPY_WORDS = "Light copy · FLAC 48 kHz";

// the sound files of `version` the viewer lists, the one ?file= names first when it is a sound of another role
export function soundsOf(version) {
  const listed = mediaFiles(version, "audio").map((m) => m.file);
  const named = fileOf(version, urlFile());
  return named && mediaOf(named.mime) === "audio" && !listed.includes(named) ? [named, ...listed] : listed;
}

// a sound's peaks (File.Media.Peaks) once made and read: {state: 'ready', peaks}, 'measuring' while they are made,
// 'failed' with ffmpeg's `reason` when they cannot be
function usePeaks(view) {
  const hash = view?.state === "done" ? view.hash : null;
  const [read, setRead] = useState(null);
  useEffect(() => {
    if (!hash) return undefined;
    let live = true;
    mediaPeaks(hash).then(
      (peaks) => live && setRead({ hash, peaks }),
      (e) => live && setRead({ hash, error: e.message }),
    );
    return () => {
      live = false;
    };
  }, [hash]);
  if (view?.state === "failed") return { state: "failed", reason: view.error };
  if (!hash || read?.hash !== hash) return { state: "measuring" };
  return read.error ? { state: "failed", reason: read.error } : { state: "ready", peaks: read.peaks };
}

function Download({ file, label = "Download" }) {
  return (
    <Link href={blobUrl(file.hash, file.name)} download className={`${buttonVariants({ variant: "secondary", size: "sm" })} no-underline`}>
      {label}
    </Link>
  );
}

// a control's tooltip: its words and its key
function Keyed({ label, shortcut, children }) {
  return (
    <Tooltip delay={300}>
      {children}
      <Tooltip.Content className="flex items-center gap-2">
        {label}
        {shortcut && (
          <Kbd>
            <Kbd.Content>{shortcut}</Kbd.Content>
          </Kbd>
        )}
      </Tooltip.Content>
    </Tooltip>
  );
}

// an icon button of the row, a touch target of 44 px on the phone
function IconButton({ label, shortcut, icon: Icon, onPress, isDisabled }) {
  return (
    <Keyed label={label} shortcut={shortcut}>
      <Button size="sm" variant="tertiary" isIconOnly aria-label={label} aria-keyshortcuts={shortcut} onPress={onPress} isDisabled={isDisabled} className="max-md:size-11">
        <Icon aria-hidden />
      </Button>
    </Keyed>
  );
}

// the File Select of the version's `sounds`, `file` the one shown; onFile(key) another (views/index.js fileParam)
function SoundSelect({ sounds, file, onFile }) {
  return (
    <Select aria-label="File" selectedKey={fileParam(file)} onSelectionChange={(key) => key !== null && onFile(String(key))} className="w-48">
      <Select.Trigger className="h-9 min-h-0 items-center py-0 md:h-8">
        <Select.Value>{({ selectedText }) => selectedText}</Select.Value>
        <Select.Indicator />
      </Select.Trigger>
      <Select.Popover>
        <ListBox aria-label="Sounds">
          {sounds.map((f) => (
            <ListBox.Item key={fileParam(f)} id={fileParam(f)} textValue={f.name}>
              <div className="flex min-w-0 flex-col">
                <Label className="truncate">{f.name}</Label>
                <span className="truncate font-mono text-xs text-muted">{f.role}</span>
              </div>
              <ListBox.ItemIndicator />
            </ListBox.Item>
          ))}
        </ListBox>
      </Select.Popover>
    </Select>
  );
}

// the time of `engine` as it plays, "00:12.345 / 03:02.000"
function TimeReadout({ engine, duration }) {
  const [t, setT] = useState(() => engine.time());
  useEffect(() => engine.onTime(setT), [engine]);
  return (
    <span data-audio-time="" data-seconds={t.toFixed(3)} className="font-mono text-sm whitespace-nowrap tabular-nums">
      {formatTime(t)}
      <span className="text-muted">{` / ${formatTime(duration)}`}</span>
    </span>
  );
}

// The handle of the view for the notes (viewer/flat-panel.js's `h`; viewer/content/audio.js): a point is [seconds, hz],
// positions CSS pixels from the view's top left. `at()` answers what the view shows now: {box, layout (content/audio.js's;
// null until the view shows), peaks, spectrogram (its canvas, null while hidden)}. shot(width) is a Screenshot's picture
// of the view, at once its size [w, h] and its layout in its pixels, and the promise of its PNG: the waveform of the
// seconds shown and the spectrogram under it, at least PICTURE_LEAST pixels wide.
function viewHandle(at) {
  const layout = () => at().layout;
  const shot = (width = PICTURE_LEAST) => {
    const { layout: l, peaks, spectrogram } = at();
    const k = Math.max(width, PICTURE_LEAST) / l.width;
    const [w, waveH, specH] = [Math.round(l.width * k), Math.round(l.waveHeight * k), Math.round(l.specHeight * k)];
    const height = waveH + (l.spec ? specH : 0);
    const picture = new Promise((resolve, reject) => {
      const canvas = Object.assign(document.createElement("canvas"), {
        width: w,
        height,
      });
      const ctx = canvas.getContext("2d");
      ctx.fillStyle = tokenColour("--background");
      ctx.fillRect(0, 0, w, height);
      drawPeaks(ctx, peaks, l, w, waveH);
      if (l.spec) ctx.drawImage(spectrogram, 0, waveH, w, specH);
      canvas.toBlob((png) => (png ? resolve(png) : reject(new Error("The picture could not be made."))), "image/png");
    });
    const drawn = {
      ...l,
      width: w,
      waveTop: 0,
      waveHeight: waveH,
      specTop: waveH,
      specHeight: specH,
    };
    return { image: [w, height], layout: drawn, picture };
  };
  return {
    layout,
    imageToScreen: (p) => toScreenOn(layout(), p),
    screenToImage: (p) => toMediaOn(layout(), p),
    viewer: {
      viewport: {
        getContainerSize: () => ({
          x: at().box.clientWidth,
          y: at().box.clientHeight,
        }),
      },
    },
    capture: ({ width }) => shot(width).picture.then((blob) => ({ blob })),
    shot,
  };
}

// the peaks' first channel from `shown.start` to `shown.end` across w × h pixels: each column's max and min
function drawPeaks(ctx, peaks, shown, w, h) {
  const data = peaks.data[0] ?? [];
  const buckets = data.length / 2;
  ctx.fillStyle = tokenColour("--muted");
  for (let x = 0; x < w; x++) {
    const from = Math.floor((shown.start + ((shown.end - shown.start) * x) / w) * peaks.rate);
    const to = Math.max(from + 1, Math.floor((shown.start + ((shown.end - shown.start) * (x + 1)) / w) * peaks.rate));
    let [max, min] = [0, 0];
    for (let b = Math.max(from, 0); b < Math.min(to, buckets); b++) [max, min] = [Math.max(max, data[2 * b]), Math.min(min, data[2 * b + 1])];
    ctx.fillRect(x, ((1 - max) * h) / 2, 1, Math.max(1, ((max - min) * h) / 2));
  }
}

// One sound `file` of version n of `slug`, drawn from `peaks` and played by `engine` (engine.js), which `player`
// (engine-player.js) shows to wavesurfer; play() plays the sound shown. `copy`: it plays its light copy, which Load
// original, onOriginal(), replaces; `sounds` and onFile(key) are the File Select's. It starts at the address's In, Out,
// loop, zoom and spectrogram, and writes them back, and the playhead while it is not playing. `viewBox` is the view's
// ref. With a listening room, onRoomKey(action) acts on the room's keys (keys.js) and answers whether it took one, and
// `raw` and onRaw(raw) are the Level match switch's.
// The notes (section 34, Notes) are useNotes.js's on the view's one host (content/audio.js), on the page's asset and
// version `page` ({slug, version}), its `threads`, `open` and `goTo` (views/index.js's): pins (Pins.jsx) at their
// ranges' starts, the ranges shaded and the bands outlined (NoteRegions.jsx), the marks of the note beside the view on
// the notes layer in [seconds, Hz]; in Pin mode a click is a moment, a drag on the waveform a range and on the
// spectrogram a range and a band; N a moment at the playhead, or the In–Out range; Screenshot. `several` tells whether
// the file's role holds more than one file (a note then names it), and showFile(role, name) shows the file a note was
// made on (Go to view).
function Player(props) {
  const { slug, n, file, copy, onOriginal, peaks, sounds, onFile, derived, engine, player, play, viewBox, onRoomKey, raw, onRaw } = props;
  const { page, several, threads, open, goTo, showFile } = props;
  const start = useState(() => readAudioAddress(location.search))[0];
  const phone = useMedia(PHONE);
  const column = useMedia(XL);
  const [waveHeight, specHeight] = [WAVE[phone ? 1 : 0], SPEC[phone ? 1 : 0]];
  const [playing, setPlaying] = useState(() => engine.playing());
  const [t, setT] = useState(() => engine.time());
  // a drag of the playhead on the waveform under way: {resume}, whether the sound played as it began; null when none.
  // The sound pauses while it lasts, the playhead and the time following the pointer, and plays on from where it is
  // let go; the address is written then.
  const scrubbing = useRef(null);
  const [inAt, setIn] = useState(start.in);
  const [outAt, setOut] = useState(start.out);
  const [loop, setLoop] = useState(start.loop);
  const [zoom, setZoom] = useState(start.zoom);
  const [spec, setSpec] = useState(start.spec);
  const [shown, setShown] = useState(null);
  const [minimap, setMinimap] = useState(null);
  const [rate, setRate] = useState(RATE);
  const specView = useRef(null);
  const duration = peaks.duration;
  const scale = scaleOf(rate);
  // the scale that fits the whole sound, and whether the view is zoomed past it
  const fit = shown ? shown.width / duration : 0;
  const zoomed = zoom !== null && zoom > fit * 1.001;

  useEffect(() => {
    player.duration = duration;
  }, [player, duration]);

  useEffect(() => {
    const onState = () => setPlaying(!player.paused);
    for (const type of ["play", "pause"]) player.addEventListener(type, onState);
    const offTime = engine.onTime((seconds) => !engine.playing() && setT(seconds));
    return () => {
      for (const type of ["play", "pause"]) player.removeEventListener(type, onState);
      offTime();
    };
  }, [engine, player]);

  useEffect(() => {
    engine.setLoop(loop ? [inAt ?? 0, outAt ?? duration] : null);
  }, [engine, loop, inAt, outAt, duration]);

  useEffect(() => {
    if (!playing && !scrubbing.current) writeAudioAddress({ t });
  }, [t, playing]);
  useEffect(() => {
    writeAudioAddress({ in: inAt, out: outAt, loop, zoom, spec });
  }, [inAt, outAt, loop, zoom, spec]);

  // the version's sample rate for the Hz axis, from the Loudness card's stats
  const onStats = (stats) => stats?.audio?.rate && setRate(stats.audio.rate);

  // ---- the view's handle (viewHandle) and its one host for the notes (content/audio.js)
  const atNow = useRef(null);
  atNow.current = () => {
    const box = viewBox.current;
    const wave = box?.querySelector("[data-waveform]");
    if (!shown || !wave) return { box, layout: null };
    const specBox = specView.current;
    const top = (el) => el.getBoundingClientRect().top - box.getBoundingClientRect().top;
    const waveTop = top(wave) + (wave.offsetHeight - waveHeight);
    return {
      box,
      layout: {
        ...shown,
        waveTop,
        waveHeight,
        specTop: specBox ? top(specBox) : waveTop + waveHeight + GAP,
        specHeight,
        spec: Boolean(specBox),
        scale,
        duration,
      },
      peaks,
      spectrogram: box.querySelector("[data-spectrogram] canvas"),
    };
  };
  const [handle] = useState(() => viewHandle(() => atNow.current()));
  const [panel] = useState(() => flatPanel(handle));
  const host = useRef({});
  const hosts = useRef([]);
  const range = inAt !== null || outAt !== null ? [inAt ?? 0, outAt ?? duration] : null;
  hosts.current = [
    Object.assign(host.current, {
      label: "A",
      box: viewBox.current,
      panel: shown ? panel : null,
      handle,
      file,
      role: file.role,
      roles: [file.role],
      inner: NONE,
      several,
      spec,
      range,
    }),
  ];
  const sources = [{ asset: slug, version: n, role: file.role, name: file.name, profile: "" }];
  const onScreen = { asset: page.slug, version: page.version.number };
  const viewRef = useRef({});
  const moves = useRef(new Set());
  const subscribe = useCallback((fn) => {
    moves.current.add(fn);
    return () => moves.current.delete(fn);
  }, []);
  // the notes' layers hear each change of what the view shows
  useEffect(() => {
    for (const fn of moves.current) fn(true);
  }, [shown, spec, waveHeight, file]);
  const notesOn = useNotesOn(true, true, threads);
  const notes = useNotes({
    content: audio,
    notesOn,
    slug: page.slug,
    version: page.version,
    threads,
    goTo,
    pool: shown ? true : null,
    sources,
    hosts,
    hostsChanged: `${file.id}:${spec}:${Boolean(shown)}`,
    viewRef,
    subscribe,
    onView: () => {},
    again: () => {},
    holdStill: () => {},
    panelAt,
    goToOwn,
  });
  // the view at a point of the page ({x, y} in client pixels) and the point on it, {index, x, y}; null off it
  function panelAt(x, y) {
    const b = viewBox.current?.getBoundingClientRect();
    return b && x >= b.left && x <= b.right && y >= b.top && y <= b.bottom ? { index: 0, x: x - b.left, y: y - b.top } : null;
  }
  // Go to view's own part: the file the note was made on shown, and the playhead at its start (where it moved to)
  function goToOwn(anchor) {
    const thread = threads?.find((x) => x.anchor === anchor);
    const here = thread && anchorOn(thread, sources[0], { sources, onScreen });
    if (thread && !here) showFile(thread.fileRole, anchor.name);
    engine.seek((here ?? anchor).start);
    return { patch: {} };
  }
  // N: a note at the playhead, or on the In–Out range while it is set
  const noteHere = () => {
    const anchorOf = (ctx) =>
      range ? audio.rectAnchor([range[0], null, range[1] - range[0], null], ctx) : audio.pinAnchor({ time: Math.round(engine.time() * 1000) / 1000 }, ctx);
    notes.noteAt(0, range ? "span" : "pin", anchorOf);
  };

  // Pin mode's press on the view: a click is a moment there (useNotes pinAt), a drag a range, and from the spectrogram
  // a range and a band; `dragging` is the drag under way, {from, to} in [seconds, hz]
  const [dragging, setDragging] = useState(null);
  const press = useRef(null);
  // a point of the drag on the view in [seconds, hz], hz only for a drag that began on the spectrogram (`band`)
  const dragPoint = ([x, y], band) => {
    const [time, hz] = toMediaOn(handle.layout(), [x, y]);
    return [Math.min(Math.max(time, 0), duration), band ? Math.min(Math.max(hz, scale.low), scale.high) : null];
  };
  const pointIn = (e) => {
    const b = e.currentTarget.getBoundingClientRect();
    return [e.clientX - b.left, e.clientY - b.top];
  };
  const gestures = {
    onPointerDown: (e) => {
      if (e.button !== 0) return;
      e.currentTarget.setPointerCapture(e.pointerId);
      const at = pointIn(e);
      press.current = { at, hit: audio.hit(host.current, ...at) };
    },
    onPointerMove: (e) => {
      const p = press.current;
      if (!p?.hit) return;
      const at = pointIn(e);
      if (Math.hypot(at[0] - p.at[0], at[1] - p.at[1]) <= CLICK) return;
      const band = p.hit.hz !== undefined;
      setDragging({ from: dragPoint(p.at, band), to: dragPoint(at, band) });
    },
    onPointerUp: (e) => {
      const p = press.current;
      press.current = null;
      setDragging(null);
      if (!p) return;
      const at = pointIn(e);
      if (Math.hypot(at[0] - p.at[0], at[1] - p.at[1]) <= CLICK) {
        notes.pinAt({ index: 0, x: at[0], y: at[1] });
        return;
      }
      if (!p.hit) return;
      const band = p.hit.hz !== undefined;
      const [[t0, hz0], [t1, hz1]] = [dragPoint(p.at, band), dragPoint(at, band)];
      const rect = [Math.min(t0, t1), band ? Math.min(hz0, hz1) : null, Math.abs(t1 - t0), band ? Math.abs(hz1 - hz0) : null];
      const made = audio.rectAnchor(rect, { view: host.current, page: null });
      if (made) notes.noteAt(0, noteKindOf(made), (ctx) => audio.rectAnchor(rect, ctx));
    },
    onPointerCancel: () => {
      press.current = null;
      setDragging(null);
    },
  };

  const seek = (seconds) => engine.seek(Math.min(Math.max(seconds, 0), duration));
  const zoomBy = (factor) => {
    const next = Math.min((zoom ?? fit) * factor, MAX_ZOOM);
    setZoom(next <= fit * 1.001 ? null : next);
  };

  // the action of a key (keys.js) done; answers whether the viewer took it
  const act = (action) => {
    if (!action) return false;
    const now = engine.time();
    switch (action.type) {
      case "play":
        if (engine.playing()) engine.pause();
        else play();
        return true;
      case "skip":
        seek(now + action.by);
        return true;
      case "in":
        setIn(now);
        if (outAt !== null && outAt <= now) setOut(null);
        return true;
      case "out":
        setOut(now);
        if (inAt !== null && inAt >= now) setIn(null);
        return true;
      case "clear":
        setIn(null);
        setOut(null);
        return true;
      case "loop":
        setLoop((on) => !on);
        return true;
      case "spectrogram":
        setSpec((on) => !on);
        return true;
      case "pin":
        if (!notesOn) return false;
        noteHere();
        return true;
      default:
        // the listening room's keys
        return onRoomKey?.(action) ?? false;
    }
  };
  const acting = useRef(null);
  acting.current = (name, e) => act(audioKey(name, e, { room: Boolean(onRoomKey) }));
  useEffect(
    () =>
      bindViewerKeys(document, {
        canvas: () => viewBox.current,
        key: (name, e) => acting.current(name, e),
      }),
    [],
  );

  // ---- the note beside the view: a new note's composer, or the thread a pin or the list opened
  const { beside, besideDraft, besideThread, drawing } = notes;
  const composing = Boolean(beside?.draft);
  const besideN = besideThread && noteNumbers(notes.besideList, audio.kind).get(besideThread.id);
  const besideContent = composing
    ? besideDraft && (
        <PinComposer
          key={beside.draft}
          draftKey={beside.draft}
          describe={audio.describe}
          fresh={beside.fresh}
          preview={null}
          uploading={false}
          atView={notes.atView}
          tool={drawing}
          onTool={notes.setTool}
          onGoTo={() => notes.goToNote({ anchor: besideDraft.anchor }, 0)}
          onSent={(thread) => notes.sent(thread, 0)}
        />
      )
    : besideThread && (
        <NoteSide
          thread={besideThread}
          n={besideN}
          shown={page.version.number}
          open={open}
          atView={notes.atView}
          onGoTo={() => notes.goToNote(besideThread, 0)}
        />
      );
  // the anchor a pin's note shows at on the view: the composer's, or where the note is carried (placedAnchor)
  const shownAnchor = (pin) => (pin.draft ? pin.anchor : anchorOn(pin.thread, sources[0], { sources, onScreen }));
  // the notes over the view: in Pin mode the press that notes, the marks of the note beside the view, its pins and the
  // notes' ranges and bands
  const notesOver = notesOn && (
    <div className="pointer-events-none absolute inset-0 z-10">
      {notes.pinMode && !drawing && <div data-pin-gestures="" className="pointer-events-auto absolute inset-0 cursor-crosshair touch-none" {...gestures} />}
      <NotesLayer
        shapes={beside?.panel === 0 ? notes.shownMarks : NONE}
        tool={drawing}
        onShape={notes.addMark}
        media={() => audio.media({ view: hosts.current[0] })}
        subscribe={subscribe}
      />
      <Pins
        notes={notes.pins[0]}
        panelOf={() => hosts.current[0]?.panel ?? null}
        hit={(x, y) => audio.hit(hosts.current[0], x, y)}
        subscribe={subscribe}
        selected={beside?.thread ?? beside?.draft}
        onSelect={(id) => id !== beside?.draft && notes.putBeside({ thread: id, panel: 0 })}
      >
        <NoteRegions notes={notes.pins[0]} anchorOf={shownAnchor} layoutOf={handle.layout} subscribe={subscribe} drawing={dragging} />
      </Pins>
    </div>
  );

  const ranged = range !== null;
  return (
    <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_22.5rem]">
      <div className="flex min-w-0 flex-col gap-3">
        {copy && (
          <div className="flex flex-wrap items-center gap-2">
            <Chip size="sm">{COPY_WORDS}</Chip>
            <Button size="sm" variant="tertiary" onPress={onOriginal}>
              {`Load original (${sizeWords(file.size)})`}
            </Button>
          </div>
        )}
        <div ref={viewBox} tabIndex={0} aria-label="Sound" data-audio-view="" className="relative flex min-w-0 flex-col gap-2 rounded-2xl outline-none focus-visible:ring-2 focus-visible:ring-focus">
          <Waveform
            peaks={peaks.data}
            duration={duration}
            media={player}
            height={waveHeight}
            zoom={zoom}
            tools
            range={range}
            minimap={zoomed ? minimap : null}
            onSeek={(seconds) => setT(seconds)}
            onDragStart={() => {
              scrubbing.current = { resume: engine.playing() };
              if (scrubbing.current.resume) engine.pause();
            }}
            onDragEnd={(seconds) => {
              const { resume } = scrubbing.current ?? {};
              scrubbing.current = null;
              engine.seek(Math.min(Math.max(seconds, 0), duration));
              writeAudioAddress({ t: engine.time() });
              if (resume) play();
            }}
            onZoom={(pxPerSecond) => setZoom(pxPerSecond <= fit * 1.001 ? null : pxPerSecond)}
            onView={setShown}
          />
          {spec && (
            <div ref={specView}>
              <Spectrogram hash={file.hash} duration={duration} scale={scale} shown={shown} height={specHeight} />
            </div>
          )}
          <div ref={setMinimap} data-minimap="" hidden={!zoomed} className="h-6" />
          {notesOver}
          {/* where the composer is in the Drawer, which a mark tool closes, the tools stay over the view */}
          {!column && drawing && (
            <div className="absolute bottom-2 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2 rounded-2xl bg-surface p-1 shadow-md">
              <MarkTools tool={drawing} onTool={notes.setTool} />
              <Button size="sm" onPress={() => notes.setTool(null)}>
                Done
              </Button>
            </div>
          )}
        </div>
        <Bar aria-label="Sound transport" className="flex w-full flex-wrap items-center">
          {sounds.length > 1 && <SoundSelect sounds={sounds} file={file} onFile={onFile} />}
          <IconButton label={playing ? "Pause" : "Play"} shortcut="Space" icon={playing ? Pause : Play} onPress={() => act({ type: "play" })} />
          <Keyed label="1 s back" shortcut="←">
            <Button size="sm" variant="tertiary" aria-keyshortcuts="ArrowLeft" onPress={() => act({ type: "skip", by: -1 })}>
              −1 s
            </Button>
          </Keyed>
          <Keyed label="1 s on" shortcut="→">
            <Button size="sm" variant="tertiary" aria-keyshortcuts="ArrowRight" onPress={() => act({ type: "skip", by: 1 })}>
              +1 s
            </Button>
          </Keyed>
          <TimeReadout engine={engine} duration={duration} />
          <div className="flex items-center gap-2">
            <Keyed label="Set In" shortcut="I">
              <Button size="sm" variant="tertiary" aria-keyshortcuts="I" onPress={() => act({ type: "in" })}>
                In
              </Button>
            </Keyed>
            <Keyed label="Set Out" shortcut="O">
              <Button size="sm" variant="tertiary" aria-keyshortcuts="O" onPress={() => act({ type: "out" })}>
                Out
              </Button>
            </Keyed>
            {ranged && (
              <span data-audio-range="" className="font-mono text-sm whitespace-nowrap text-muted tabular-nums">
                {`${inAt === null ? "" : formatTime(inAt)}–${outAt === null ? "" : formatTime(outAt)}`}
              </span>
            )}
            <Keyed label="Loop" shortcut="Shift+L">
              <ToggleButton size="sm" isSelected={loop} onChange={setLoop} aria-keyshortcuts="Shift+L">
                <ArrowRotateRight aria-hidden />
                Loop
              </ToggleButton>
            </Keyed>
          </div>
          <div className="flex items-center gap-1">
            <IconButton label="Zoom out" icon={MagnifierMinus} onPress={() => zoomBy(1 / ZOOM_STEP)} isDisabled={!zoomed} />
            <IconButton label="Zoom in" icon={MagnifierPlus} onPress={() => zoomBy(ZOOM_STEP)} isDisabled={!shown || (zoom ?? fit) >= MAX_ZOOM} />
          </div>
          {onRaw && (
            <Switch size="sm" isSelected={!raw} onChange={(matched) => onRaw(!matched)}>
              <Switch.Content>
                <Switch.Control>
                  <Switch.Thumb />
                </Switch.Control>
                <Label className="text-sm whitespace-nowrap">{raw ? "Raw levels" : "Level-matched"}</Label>
              </Switch.Content>
            </Switch>
          )}
          <div className="ms-auto flex flex-wrap items-center gap-1">
            <Keyed label="Spectrogram" shortcut="S">
              <ToggleButton size="sm" isSelected={spec} onChange={setSpec} aria-keyshortcuts="S">
                <ChartAreaStacked aria-hidden />
                Spectrogram
              </ToggleButton>
            </Keyed>
            {notesOn && (
              <>
                <Keyed label="Pin a note" shortcut="N">
                  <ToggleButton size="sm" isSelected={notes.pinMode} onChange={notes.setPinMode} aria-keyshortcuts="N">
                    <MapPin aria-hidden />
                    Pin
                  </ToggleButton>
                </Keyed>
                <ToggleButton size="sm" isSelected={notes.everyNote} onChange={notes.setEveryNote}>
                  <Comments aria-hidden />
                  Notes
                </ToggleButton>
                <Button size="sm" variant="secondary" onPress={() => notes.screenshot([[0, 1]])}>
                  <Camera aria-hidden />
                  Screenshot
                </Button>
              </>
            )}
          </div>
        </Bar>
      </div>
      <aside aria-label="Details" className="flex min-w-0 flex-col gap-3">
        {notesOn && <NoteList groups={notes.noteGroups} selected={beside?.thread} onSelect={(id) => notes.putBeside({ thread: id, panel: 0 })} />}
        {notesOn && column && (
          <ThreadSide column composing={composing}>
            {besideContent}
          </ThreadSide>
        )}
        <LoudnessCard slug={slug} n={n} role={file.role} name={file.name} derived={derived} onStats={onStats} />
      </aside>
      {notesOn && !column && (
        <ThreadSide hidden={Boolean(drawing)} composing={composing} label={composing ? "New note" : `Note ${besideN}`} onClose={() => notes.putBeside(null)}>
          {besideContent}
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
            return audio.shotPin(anchor, data, screen);
          }}
          onClose={() => notes.setShot(null)}
          onSent={(thread) => {
            notes.setShot(null);
            notes.sent(thread, 0);
          }}
        />
      )}
    </div>
  );
}

// a sound file's state while it cannot be drawn and played, else null: missing, unreadable, its light copy not made
// (yet), or its peaks being made
function FileState({ file, play, peaks }) {
  if (file.missing) return <MissingFile what="file" reason={file.missing} />;
  if (peaks.state === "failed") {
    return (
      <StateCard icon={TriangleExclamation} tone="danger" title="Couldn't read this sound" description={peaks.reason && sentence(peaks.reason)}>
        <Download file={file} />
      </StateCard>
    );
  }
  if (play.state !== "ready") return <MediaState state={play.state} reason={play.reason} originalSize={play.originalSize} downloadUrl={blobUrl(file.hash, file.name)} />;
  if (peaks.state === "measuring") {
    return (
      <div className="flex flex-col gap-3" data-measuring="">
        <Skeleton className="h-24 rounded-2xl" />
        <p className="text-sm text-muted">Measuring the sound</p>
      </div>
    );
  }
  return null;
}

// AudioViewer({asset, version, other, general, derived, comparing, threads, open, goTo}): the Review of an audio asset,
// and of a sound of any asset that ?file= names, with the way back to its own Review on an asset of another kind. It
// takes views/index.js's props; a version compared with it (`other`, {label, version} or {label, error}; `comparing`
// its <slug>@<n>) joins the listening room as column B; `threads`, `open` and `goTo` are the notes' (Player).
export default function AudioViewer({ asset, version, other, general, derived, comparing, threads, open, goTo }) {
  return (
    <div className="flex flex-col gap-10">
      <div className="flex flex-col gap-3">
        {asset.kind !== "audio" && <BackLink kind={asset.kind} />}
        <Sound slug={asset.slug} version={version} other={other} comparing={comparing} derived={derived} threads={threads} open={open} goTo={goTo} />
      </div>
      <GeneralComposer general={general} />
    </div>
  );
}

// what shows instead of a sound when `version` has none to show (its files purged, or none), else null
function noSound(version, sounds) {
  if (version.files.some((f) => f.purged)) return <StateCard icon={FileXmark} title="This version's files were removed" description="Its threads stay." />;
  if (sounds.length === 0) return <StateCard icon={File} title="No sound" description="This version has no sound file." />;
  return null;
}

// <slug>@<n> as [slug, n]
const versionOf = (key) => [key.slice(0, key.lastIndexOf("@")), Number(key.slice(key.lastIndexOf("@") + 1))];

// the media-stats answers of `files` (whose(file) → [slug, n], the version each is of): a Map of file id → answer, read
// again every PENDING_POLL while one is pending and when `derived` grows
function useStats(files, whose, derived) {
  const [answers, setAnswers] = useState(() => new Map());
  const asked = files.map((f) => [f, ...whose(f)]);
  const key = asked.map(([f, slug, n]) => `${f.id}@${slug}/${n}`).join(" ");
  useEffect(() => {
    let live = true;
    let timer;
    async function read() {
      const got = await Promise.all(asked.map(([f, slug, n]) => mediaStats(slug, n, f.role, f.name).catch(() => null)));
      if (!live) return;
      setAnswers(new Map(asked.map(([f], i) => [f.id, got[i]])));
      if (got.some((a) => a?.state === "pending")) timer = setTimeout(read, PENDING_POLL);
    }
    read();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [key, derived]);
  return answers;
}

// The sound of `version` shown and played: the listening room's cell that the address names (audio/room.js; none: the
// address's `file`, else the version's first sound), in its Player once it can play. One engine (engine.js) plays every
// sound for as long as the view shows, through live updates and other versions; nothing is decoded before the first
// play. A cell picked while one plays is switched to at the same moment once decoded, its cell showing a Spinner
// meanwhile; while its peaks are read, the sound before stays drawn. A sound that cannot be fetched or decoded says so in
// a toast, and the cell of the sound still playing is shown again.
function Sound({ slug, version, other, comparing, derived, threads, open, goTo }) {
  const local = useLocal();
  const [address, setAddress] = useState(() => readAudioAddress(location.search));
  const [engine] = useState(() => createEngine({ budgetBytes: window.__spiffaAudioBudget }));
  const [player] = useState(() => new EnginePlayer(engine));
  // the file picked (its id), the one before it (X), Raw levels, the hash whose original was asked for, the file whose
  // sound is being decoded, and the File Select's choices (a new choice starts a new Player)
  const [picked, setPicked] = useState(null);
  const [before, setBefore] = useState(null);
  const [raw, setRaw] = useState(address.raw);
  const [original, setOriginal] = useState(null);
  const [loading, setLoading] = useState(null);
  const [choices, setChoices] = useState(0);
  const viewBox = useRef(null);
  const drawn = useRef(null);
  // the file whose sound plays at the engine's id `id`, for a failure's words
  const fileAt = useRef(() => null);

  useEffect(() => {
    window.__spiffaAudio = engine;
    engine.seek(address.t);
    const onUrl = () => {
      setAddress(readAudioAddress(location.search));
      setPicked(null);
    };
    addEventListener("popstate", onUrl);
    const offError = engine.onError((id, e) => {
      const f = fileAt.current(id);
      toast.danger(`Couldn't play ${f?.name ?? "this sound"}`, { description: sentence(e.message), timeout: 10000 });
    });
    return () => {
      offError();
      removeEventListener("popstate", onUrl);
      player.dispose();
      engine.dispose();
      if (window.__spiffaAudio === engine) delete window.__spiffaAudio;
    };
  }, []);

  const otherVersion = other?.version ?? null;
  const room = useMemo(() => roomOf(version, otherVersion), [version, otherVersion]);
  const grid = room && gridOf(room);
  const sounds = soundsOf(version);
  const files = grid ? filesOf(grid) : sounds;
  const named = fileOf(version, address.file);
  const file = files.find((f) => f.id === picked) ?? (grid ? addressed(grid, address) : sounds.find((f) => f.id === named?.id) || sounds[0]) ?? null;
  const whose = (f) => (otherVersion?.files.includes(f) ? versionOf(comparing) : [slug, version.number]);

  // what a file plays: its light copy or original as light-copy.js says, its original once asked for
  const playOf = (f) => (original === f.hash ? { state: "ready", url: fileToLoad(f, local, { original: true }).url, copy: false } : playable(f, "audio", local));
  const urlOf = (f) => {
    const play = f.missing ? null : playOf(f);
    return play?.state === "ready" ? play.url : null;
  };
  const url = file && urlOf(file);
  fileAt.current = (id) => files.find((f) => urlOf(f) === id) ?? null;

  // level match: each cell's gain from its loudness, all 0 dB with Raw levels
  const stats = useStats(grid ? files : [], whose, derived);
  const levels = files.map((f) => levelSource(f.id, stats.get(f.id)));
  const gains = raw ? new Map(files.map((f) => [f.id, 0])) : matchGains(levels);
  const byPeak = new Set(raw ? [] : levels.filter((l) => l.short).map((l) => l.id));
  useEffect(() => {
    for (const f of files) {
      const u = urlOf(f);
      if (u) engine.setGain(u, gains.get(f.id) ?? 0);
    }
  });

  // the engine to the sound of `f` at `u`, its cell loading until it plays; one that cannot be decoded (the engine's
  // onError toasts it) gives the room back to the cell still playing
  const switchTo = (f, u) => {
    const done = () => setLoading((id) => (id === f.id ? null : id));
    setLoading(f.id);
    // the switch below waits for the same decoding, and answers its failure
    engine.load(u, u).catch(() => {});
    engine.switchTo(u).then(done, () => {
      done();
      const playing = fileAt.current(engine.current());
      if (!playing) return;
      setPicked((id) => (id === f.id ? playing.id : id));
      if (grid && readAudioAddress(location.search).cell === cellAt(grid, f.id).key) writeAudioAddress({ file: fileParam(playing), cell: cellAt(grid, playing.id).key });
    });
  };
  // once something played, the engine follows the sound shown (a cell picked, Load original)
  useEffect(() => {
    if (url && engine.current() !== null && engine.current() !== url) switchTo(file, url);
  }, [url]);
  const play = () => {
    if (url && engine.current() !== url) switchTo(file, url);
    engine.play();
  };

  // a cell picked, with the focus back on the view so the keys go on working; answers whether there was one
  const pick = (f) => {
    if (!f) return false;
    if (f.id !== file?.id) {
      setBefore(file?.id ?? null);
      setPicked(f.id);
    }
    writeAudioAddress({ file: fileParam(f), cell: grid ? cellAt(grid, f.id).key : null });
    viewBox.current?.focus();
    return true;
  };
  const onRoomKey = (action) => {
    if (action.type === "swap") return pick(files.find((f) => f.id === before));
    return pick(moveFrom(grid, file.id, action));
  };
  const onRaw = (on) => {
    setRaw(on);
    writeAudioAddress({ raw: on });
  };
  // the File Select's choice, from its start with no In or Out
  const onFile = (key) => {
    writeAudioAddress({ file: key, t: 0, in: null, out: null });
    engine.seek(0);
    setPicked(fileOf(version, key)?.id ?? null);
    setChoices((n) => n + 1);
  };

  // Go to view of a note on another file of the version (a cell of the room, another sound): that file shown
  const showFile = (role, name) => {
    const of = files.filter((f) => f.role === role && (!name || f.name === name) && whose(f)[1] === version.number && whose(f)[0] === slug);
    if (of.length === 1) pick(of[0]);
  };

  const peaks = usePeaks(file?.media?.peaks);
  const none = noSound(version, sounds);
  if (none) return none;
  const playState = file.missing ? null : playOf(file);
  if (!file.missing && peaks.state === "ready" && playState.state === "ready") drawn.current = { file, peaks: peaks.peaks, copy: playState.copy };
  // a sound whose peaks are made but still being read keeps the one before drawn
  const keep = !file.missing && peaks.state === "measuring" && file.media?.peaks?.state === "done" && playState.state === "ready";
  const shown = drawn.current && (drawn.current.file === file || keep) ? drawn.current : null;
  const [ofSlug, ofN] = whose(shown?.file ?? file);
  return (
    <div className="flex flex-col gap-4">
      {other && !other.version && !other.error && <Skeleton className="h-24 rounded-2xl" />}
      {other?.error && <p className="text-sm text-muted">{other.error}</p>}
      {grid && <Room room={room} current={file.id} gains={gains} loading={loading} onPick={pick} byPeak={byPeak} />}
      {shown ? (
        <Player
          key={choices}
          slug={ofSlug}
          n={ofN}
          file={shown.file}
          copy={shown.copy}
          onOriginal={() => setOriginal(shown.file.hash)}
          peaks={shown.peaks}
          sounds={grid ? [] : sounds}
          onFile={onFile}
          derived={derived}
          engine={engine}
          player={player}
          play={play}
          viewBox={viewBox}
          onRoomKey={grid ? onRoomKey : null}
          raw={raw}
          onRaw={grid ? onRaw : null}
          page={{ slug, version }}
          several={(ofN === version.number && ofSlug === slug ? version : otherVersion).files.filter((f) => f.role === shown.file.role).length > 1}
          threads={threads}
          open={open}
          goTo={goTo}
          showFile={showFile}
        />
      ) : (
        <div className="flex flex-col gap-3">
          {!grid && sounds.length > 1 && <SoundSelect sounds={sounds} file={file} onFile={onFile} />}
          <FileState file={file} play={playState} peaks={peaks} />
        </div>
      )}
    </div>
  );
}
