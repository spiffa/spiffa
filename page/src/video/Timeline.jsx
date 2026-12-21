import { useEffect, useRef, useState } from "react";
import { blobUrl } from "../api.js";
import { mediaPeaks } from "../media/fetch.js";
import { formatTime, frameAt, frameSeconds } from "../media/time.js";
import Waveform from "../media/Waveform.jsx";

// The video viewer's timeline (ui-spec.md section 33, Timeline) under the transport: the notes' markers
// (TimelineMarkers.jsx), a 48 px filmstrip of the server's tiles with the playhead and the In–Out range, and under it a
// 40 px waveform of the sound track from its peaks, or the muted line "No sound track".

const PREVIEW = 160;
const STRIP = 48;
const WAVE = 40;

// The playhead as wavesurfer's media (media/Waveform.jsx takes a player with a media element's members): its cursor
// shows the frame on screen, which a timeupdate tells it, and it never plays or loads anything itself.
class Playhead extends EventTarget {
  constructor(duration) {
    super();
    Object.assign(this, { duration, paused: true, ended: false, seeking: false, readyState: 4, src: "", currentSrc: "" });
    Object.assign(this, { playbackRate: 1, preservesPitch: true, volume: 1, muted: false, autoplay: false, controls: false });
    this.time = 0;
  }
  get currentTime() {
    return this.time;
  }
  set currentTime(seconds) {
    this.time = seconds;
    this.dispatchEvent(new Event("timeupdate"));
  }
  play() {
    return Promise.resolve();
  }
  pause() {}
  load() {}
  remove() {}
  removeAttribute() {}
  canPlayType() {
    return "";
  }
}

// the sound track's peaks once made and read, else null (a track whose peaks cannot be read shows no waveform)
function usePeaks(view) {
  const hash = view?.state === "done" ? view.hash : null;
  const [peaks, setPeaks] = useState(null);
  useEffect(() => {
    setPeaks(null);
    if (!hash) return undefined;
    let live = true;
    mediaPeaks(hash).then(
      (p) => live && setPeaks(p),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [hash]);
  return peaks;
}

// the filmstrip's tile size in pixels, once its picture is read
function useTileSize(url, tiles) {
  const [size, setSize] = useState(null);
  useEffect(() => {
    setSize(null);
    if (!url) return undefined;
    const img = new Image();
    img.onload = () => setSize([img.naturalWidth / tiles, img.naturalHeight]);
    img.src = url;
    return () => {
      img.onload = null;
    };
  }, [url, tiles]);
  return size;
}

// tile i of the filmstrip at `url` as a background of `tiles` side by side
const tileStyle = (url, i, tiles) => ({
  backgroundImage: `url("${url}")`,
  backgroundSize: `${tiles * 100}% 100%`,
  backgroundPosition: `${tiles > 1 ? (i / (tiles - 1)) * 100 : 0}% 0`,
});

// The filmstrip: `media` the file's (File.Media: filmstrip, filmstripTiles), `count` frames at `rate`, `frame` the one
// on screen, `inAt` and `outAt` the range (null when unset). Hovering shows the nearest tile 160 px wide above the
// pointer with its time; a press and the drag after it (a mouse's or a finger's, touch-action none) scrub, the playhead
// and the tile following it: `onScrub` hears start() at the press, to(n) at the press and at every move, and end(n)
// with the frame where it is let go.
function Filmstrip({ media, count, rate, frame, inAt, outAt, onScrub }) {
  const strip = media?.filmstrip?.state === "done" ? blobUrl(media.filmstrip.hash) : null;
  const tiles = media?.filmstripTiles || 0;
  const tile = useTileSize(strip, tiles);
  const box = useRef(null);
  // the pointer over the strip, {x, width} in CSS pixels, and whether it drags
  const [pointer, setPointer] = useState(null);
  const [dragging, setDragging] = useState(false);

  const fraction = (x, width) => Math.min(Math.max(x / width, 0), 1);
  const frameOf = (p) => Math.min(Math.floor(fraction(p.x, p.width) * count), count - 1);
  const at = (e) => {
    const r = box.current.getBoundingClientRect();
    return { x: e.clientX - r.left, width: r.width };
  };
  const shown = dragging && pointer ? frameOf(pointer) : frame;
  const left = (n) => `${(n / count) * 100}%`;
  const range = inAt !== null || outAt !== null ? [inAt ?? 0, outAt === null ? count : outAt + 1] : null;

  const previewed = pointer && strip && tile && (
    <div
      data-tile-preview={Math.min(Math.floor(fraction(pointer.x, pointer.width) * tiles), tiles - 1)}
      className="pointer-events-none absolute bottom-full z-10 mb-2 flex flex-col items-center gap-1 rounded-xl bg-overlay p-1 shadow-overlay"
      style={{ left: Math.min(Math.max(pointer.x - PREVIEW / 2 - 4, 0), Math.max(pointer.width - PREVIEW - 8, 0)) }}
    >
      <div className="rounded-lg" style={{ width: PREVIEW, height: (PREVIEW * tile[1]) / tile[0], ...tileStyle(strip, Math.min(Math.floor(fraction(pointer.x, pointer.width) * tiles), tiles - 1), tiles) }} />
      <span className="font-mono text-xs tabular-nums">{formatTime(frameSeconds(frameOf(pointer), rate))}</span>
    </div>
  );

  return (
    <div
      ref={box}
      data-filmstrip=""
      className="relative cursor-pointer touch-none rounded-lg bg-surface-secondary select-none"
      style={{ height: STRIP }}
      onPointerDown={(e) => {
        if (e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        const p = at(e);
        setPointer(p);
        setDragging(true);
        onScrub.start();
        onScrub.to(frameOf(p));
      }}
      onPointerMove={(e) => {
        const p = at(e);
        setPointer(p);
        if (dragging) onScrub.to(frameOf(p));
      }}
      onPointerUp={(e) => {
        if (dragging) onScrub.end(frameOf(at(e)));
        setDragging(false);
        if (e.pointerType !== "mouse") setPointer(null);
      }}
      onPointerCancel={() => {
        if (dragging) onScrub.end();
        setDragging(false);
        setPointer(null);
      }}
      onPointerLeave={() => !dragging && setPointer(null)}
    >
      <div className="flex size-full overflow-clip rounded-lg">
        {strip && Array.from({ length: tiles }, (_, i) => <div key={i} data-tile={i} className="h-full min-w-0 flex-1" style={tileStyle(strip, i, tiles)} />)}
      </div>
      {range && <div data-video-in-out="" className="pointer-events-none absolute inset-y-0 bg-accent/15" style={{ left: left(range[0]), width: `${((range[1] - range[0]) / count) * 100}%` }} />}
      <div className="pointer-events-none absolute -inset-y-1 w-0.5 bg-accent" style={{ left: left(shown) }} />
      {previewed}
    </div>
  );
}

// The timeline: `markers` over it (the notes' TimelineMarkers, or null), the Filmstrip, and the waveform of the sound
// track (`media.peaks`) with its cursor at `frame`; "No sound track" when the file has none. A press on the filmstrip
// or the waveform and the drag after it scrub: `onScrub` hears start(), to(n) as the frame under the pointer changes,
// and end(n) with the frame let go (n left out: the last one).
export default function Timeline({ media, count, rate, frame, inAt, outAt, onScrub, markers = null }) {
  const peaks = usePeaks(media?.peaks);
  const [playhead] = useState(() => new Playhead(frameSeconds(count, rate)));
  const at = (seconds) => Math.min(frameAt(seconds, rate), count - 1);
  useEffect(() => {
    playhead.currentTime = frameSeconds(frame, rate);
  }, [playhead, frame, rate]);
  return (
    <div className="flex flex-col gap-2">
      {markers}
      <Filmstrip media={media} count={count} rate={rate} frame={frame} inAt={inAt} outAt={outAt} onScrub={onScrub} />
      {media?.noAudio ? (
        <p className="flex items-center text-sm text-muted" style={{ height: WAVE }}>
          No sound track
        </p>
      ) : peaks ? (
        <Waveform
          peaks={peaks.data}
          duration={peaks.duration}
          media={playhead}
          height={WAVE}
          onDragStart={onScrub.start}
          onSeek={(seconds, dragging) => {
            if (!dragging) onScrub.start();
            onScrub.to(at(seconds));
            if (!dragging) onScrub.end(at(seconds));
          }}
          onDragEnd={(seconds) => onScrub.end(at(seconds))}
        />
      ) : (
        <div style={{ height: WAVE }} />
      )}
    </div>
  );
}
