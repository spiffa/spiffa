import { useEffect, useImperativeHandle, useRef, useState } from "react";
import { blobUrl } from "../api.js";
import { flatPanel } from "../viewer/flat-panel.js";
import { openFrames } from "./frames.js";
import { latestOnly } from "./scrub.js";

// One video's frame area (ui-spec.md section 33, Place): its playable copy in a <video>, letterboxed, and over it,
// while paused, a canvas with the exact frame `frame` (frames.js). Its parent keys it by the copy's hash, so a reload of
// the version, its threads or its asset with the same files never replaces the <video>.

// the frame area's shape until the first frame is drawn
const SHAPE = [16, 9];
// the frame area's height: section 18's viewer block less the transport row (2.75rem) and the 88 px timeline, at least
// 280 px, and at most 60dvh on the phone (ui-spec.md section 33, Place)
const AREA = "min-h-[280px] max-h-[calc(100dvh-var(--spiffa-sticky-h)-14.5rem)] max-md:max-h-[60dvh]";
// how far into the last frame of a loop, in frames, playback turns back to its first
const LOOP_AT = 0.25;

// a promise and its resolve
const promised = () => {
  let resolve;
  const promise = new Promise((r) => {
    resolve = r;
  });
  return { promise, resolve };
};

// VideoPanel({file, rate, frame, playing, held, speed, range, onFrame, onFrames, onDrawn, onEnded, onPress, frameRef,
// overlay, ref}): `file` the video file (its view, the playable copy, done), `rate` its review rate ([num, den],
// File.Media.rate; without it, while its stats are not read, the proxy's own), `frame` the frame shown while paused
// (drawn one request at a time, the newest next), unless `held` (a scrub draws through the ref's paint meanwhile),
// `playing` whether the <video> plays (from `frame` on) at `speed` (its playbackRate), looping between the frames
// `range` ([first, last]) when given, else ending at the last frame with onEnded(); `onFrame(n)` hears the frame on
// screen as it changes, and `onFrames({count, rate, mode})` the frames once they are open, and `onDrawn(n)` each exact
// frame drawn on the canvas. `onPress()` hears a click or a tap on the frame area, which `frameRef` gets: the box that
// takes the focus for ← and → (touch-action pan-y, so a vertical swipe scrolls the page). `overlay(size)` draws over
// the frame area, `size` the frame's [w, h] pixels (the guides, a comparison's label and Difference, the notes). `ref`
// gets {panel, handle, video, frameAt, paint, pixels, box}: panel the notes' flat panel handle (viewer/flat-panel.js:
// project(points), capture({width, height}) → {blob}), handle the frame's transform (imageToScreen and screenToImage, a
// point of the frame in 0–1 on the element in CSS pixels, and back; size, the frame's [w, h] pixels), video the <video>
// (a comparison keeps another in time with it, sync.js), frameAt(n) frame n's bitmap (frames.js frame), paint(n,
// bitmap) that bitmap put on the canvas, pixels() the exact frame drawn on the canvas as ImageData, box the frame area.
// While mounted it sets the tests' hooks window.__spiffaVideo (a video has no window.spiffaViewer): ready() resolves once
// the first exact frame is drawn, show(n) once frame n is, mode() is the frames' 'decode' or 'seek' and cacheBytes()
// what their decoded frames hold.
export default function VideoPanel({ file, rate, frame = 0, playing = false, held = false, speed = 1, range = null, onFrame, onFrames, onDrawn, onEnded, onPress, frameRef, overlay, ref }) {
  const url = blobUrl(file.view.hash);
  const box = useRef(null);
  const video = useRef(null);
  const canvas = useRef(null);
  const [frames, setFrames] = useState(null);
  const [drawn, setDrawn] = useState(null);
  const [size, setSize] = useState(SHAPE);
  const [failure, setFailure] = useState(null);
  // the frame last asked to be drawn, and the one on the canvas
  const wanted = useRef(null);
  const onCanvas = useRef(null);
  const first = useRef(promised());
  const heard = useRef(onFrame);
  heard.current = onFrame;
  const heardFrames = useRef(onFrames);
  heardFrames.current = onFrames;
  const heardDrawn = useRef(onDrawn);
  heardDrawn.current = onDrawn;
  const ended = useRef(onEnded);
  ended.current = onEnded;
  const looped = useRef(range);
  looped.current = range;
  const speeding = useRef(speed);
  speeding.current = speed;
  // whether the canvas still holds a frame from before the last playback, hidden until the frame it stopped on is drawn
  const [stale, setStale] = useState(false);
  // the rate frames are counted at: the one they were opened with, the review rate given or else the proxy's (made at
  // the review rate, so stats read later agree and never reopen them)
  const [num, den] = frames?.rate ?? rate ?? [];
  const opening = useRef(rate);
  opening.current = rate;

  useEffect(() => {
    const abort = new AbortController();
    openFrames(url, { rate: opening.current, signal: abort.signal, video: video.current }).then(setFrames, (e) => {
      if (!abort.signal.aborted) setFailure(e.message);
    });
    return () => abort.abort();
  }, [url]);

  // puts frame n's bitmap on the canvas, the frame then wanted
  const paint = (n, bitmap) => {
    wanted.current = n;
    const c = canvas.current;
    if (c.width !== bitmap.width || c.height !== bitmap.height) {
      Object.assign(c, { width: bitmap.width, height: bitmap.height });
      setSize([bitmap.width, bitmap.height]);
    }
    c.getContext("2d").drawImage(bitmap, 0, 0);
    onCanvas.current = n;
    setDrawn(n);
    setStale(false);
    heardDrawn.current?.(n);
    first.current.resolve();
  };
  // draws frame n on the canvas unless another was asked for meanwhile; resolves once that is done
  const draw = (n) => {
    wanted.current = n;
    return frames.frame(n).then((bitmap) => {
      if (wanted.current === n) paint(n, bitmap);
    });
  };
  const fail = (e) => setFailure(e.message);
  // the frames `frame` asks for, drawn one at a time, the newest next (scrub.js): ← held down or J never queue up
  const drawing = useRef(draw);
  drawing.current = draw;
  const [drawLatest] = useState(() => latestOnly((n) => drawing.current(n).catch((e) => setFailure(e.message))));

  useEffect(() => {
    if (!frames || playing || held || (onCanvas.current === frame && !stale)) return;
    drawLatest(frame);
  }, [frames, frame, playing, held, stale]);

  // playback from `frame` on, each frame presented heard, so the last heard is the one it stops on; within `range`,
  // once its last frame has shown for a quarter of its time, the <video> pauses on it, seeks the first and plays on, so
  // no frame outside it shows: a timer set as the frame before the last is presented turns it, and a check on every
  // animation frame or a frame presented past the range catches a late timer
  useEffect(() => {
    const v = video.current;
    if (!playing || !v || !num) return;
    const at = (n) => (n * den) / num;
    let call = null;
    let tick = null;
    let turn = null;
    let seeking = false;
    let stopped = false;
    const play = () =>
      v.play().catch((e) => {
        // a pause before the play began (K at once, or a loop's seek) is no failure
        if (e.name !== "AbortError") fail(e);
      });
    const presented = (_, { mediaTime }) => {
      const n = Math.round((mediaTime * num) / den);
      heard.current?.(n);
      call = v.requestVideoFrameCallback(presented);
      const r = looped.current;
      if (!r || seeking || turn !== null) return;
      if (n > r[1] || n < r[0]) loopBack(r[0]);
      else if (n >= r[1] - 1) turn = setTimeout(() => loopBack(r[0]), (Math.max(0, at(r[1] + LOOP_AT) - mediaTime) * 1000) / v.playbackRate);
    };
    const loopBack = (first) => {
      clearTimeout(turn);
      turn = null;
      if (seeking) return;
      seeking = true;
      v.pause();
      v.currentTime = at(first + 0.5);
      v.addEventListener(
        "seeked",
        () => {
          seeking = false;
          if (!stopped) play();
        },
        { once: true },
      );
    };
    const watch = () => {
      const r = looped.current;
      if (r && v.currentTime >= at(r[1] + LOOP_AT)) loopBack(r[0]);
      tick = requestAnimationFrame(watch);
    };
    const onEnded = () => (looped.current ? loopBack(looped.current[0]) : ended.current?.());
    v.addEventListener("ended", onEnded);
    v.playbackRate = speeding.current;
    v.currentTime = at(frame + 0.5);
    call = v.requestVideoFrameCallback(presented);
    tick = requestAnimationFrame(watch);
    setStale(true);
    play();
    return () => {
      v.removeEventListener("ended", onEnded);
      v.cancelVideoFrameCallback(call);
      cancelAnimationFrame(tick);
      clearTimeout(turn);
      stopped = true;
      v.pause();
    };
    // `frame` is where playing starts, not what it follows
  }, [playing, num, den]);

  useEffect(() => {
    if (video.current) video.current.playbackRate = speed;
  }, [speed]);

  useEffect(() => {
    if (frames) heardFrames.current?.({ count: frames.count, rate: frames.rate, mode: frames.mode });
  }, [frames]);

  // the frame's transform: where a point of the frame ([x, y], 0–1) is on the element, as the canvas is letterboxed
  const fitted = () => {
    const { width, height } = box.current.getBoundingClientRect();
    const scale = Math.min(width / size[0], height / size[1]);
    return { width, height, scale, left: (width - size[0] * scale) / 2, top: (height - size[1] * scale) / 2 };
  };
  const handle = {
    imageToScreen([x, y]) {
      const f = fitted();
      return [f.left + x * size[0] * f.scale, f.top + y * size[1] * f.scale];
    },
    screenToImage([sx, sy]) {
      const f = fitted();
      return [(sx - f.left) / (size[0] * f.scale), (sy - f.top) / (size[1] * f.scale)];
    },
    // the frame's own size in pixels, [w, h]
    size,
    viewer: {
      viewport: {
        getContainerSize() {
          const { width, height } = fitted();
          return { x: width, y: height };
        },
      },
    },
    // the frame on screen, scaled to width × height, as a PNG
    capture({ width, height }) {
      const out = Object.assign(document.createElement("canvas"), { width, height });
      out.getContext("2d").drawImage(playing ? video.current : canvas.current, 0, 0, width, height);
      return new Promise((resolve, reject) => out.toBlob((blob) => (blob ? resolve({ blob }) : reject(new Error("The frame could not be captured."))), "image/png"));
    },
  };
  useImperativeHandle(ref, () => ({
    panel: flatPanel(handle),
    handle,
    box: box.current,
    video: video.current,
    frameAt: (n) => (frames ? frames.frame(n) : Promise.reject(new Error("The frames are not open yet."))),
    paint,
    pixels: () => canvas.current.getContext("2d").getImageData(0, 0, canvas.current.width, canvas.current.height),
  }));

  useEffect(() => {
    if (!frames) return;
    const hooks = {
      ready: () => first.current.promise,
      show: (n) =>
        draw(n).then(() => {
          heard.current?.(n);
        }),
      mode: () => frames.mode,
      cacheBytes: () => frames.cacheBytes(),
    };
    window.__spiffaVideo = hooks;
    return () => {
      if (window.__spiffaVideo === hooks) delete window.__spiffaVideo;
    };
  }, [frames]);

  return (
    <div className="flex flex-col gap-2">
      <div
        ref={(el) => {
          box.current = el;
          if (frameRef) frameRef.current = el;
        }}
        data-video-box=""
        role="application"
        aria-label={`Video: ${file.name}`}
        aria-keyshortcuts="Space K J L ArrowLeft ArrowRight Home End I O N"
        tabIndex={0}
        onClick={() => onPress?.()}
        className={`relative w-full touch-pan-y overflow-clip rounded-3xl bg-surface-secondary outline-none focus-visible:status-focused ${AREA}`}
        style={{ aspectRatio: `${size[0]} / ${size[1]}` }}
      >
        <video ref={video} src={url} playsInline preload="none" className="absolute inset-0 size-full object-contain" />
        <canvas ref={canvas} data-frame={drawn ?? undefined} hidden={playing || stale || drawn === null} className="absolute inset-0 size-full object-contain" />
        {overlay?.(size)}
      </div>
      {failure && <p className="text-sm text-muted">{`Couldn't read the exact frames: ${failure}`}</p>}
    </div>
  );
}
