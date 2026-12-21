import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import { spectrogramUrl } from "../media/fetch.js";
import { AXIS_HZ, hzLabel, hzToY } from "./scale.js";
import { TileQueue, spectrogramRev, tileFor, tileKey, visibleTiles } from "./tiles.js";

// A sound's spectrogram (ui-spec.md section 34): our own canvas of the server's tiles, never a decode in the page,
// which a phone must not do for a whole sound. It shows the seconds the waveform shows (`shown`: {start, end, width},
// Waveform.jsx onView's), from tiles of the length tiles.js picks for that scale, fetched by its TileQueue (at most 4
// at once, in the order they are seen, at most TILE_BUDGET decoded); a tile not made yet leaves the
// bg-surface-secondary block under the canvas in its place, and is asked for again. The Hz axis at its left names
// AXIS_HZ on `scale` ({low, high}, scale.js scaleOf's). `hash` is the sound's, `duration` its length, `height` the
// canvas's in CSS pixels. Its ref is {canvas()}, the canvas drawn.

const Spectrogram = forwardRef(function Spectrogram({ hash, duration, scale, shown, height }, ref) {
  const canvas = useRef(null);
  // the sound's tile fetches and decoded tiles (tiles.js TileQueue), new with each sound and closed with it
  const queue = useRef(null);
  // tiles fetched so far, drawn as they come
  const [fetched, setFetched] = useState(0);
  useImperativeHandle(ref, () => ({ canvas: () => canvas.current }), []);

  const dpr = typeof devicePixelRatio === "number" ? devicePixelRatio : 1;
  const span = shown ? shown.end - shown.start : 0;
  const { s } = tileFor(shown?.start ?? 0, span > 0 ? (shown.width * dpr) / span : 1);
  const wanted = shown && span > 0 ? visibleTiles(shown.start, shown.end, s, duration) : [];
  const wantedKey = wanted.join(",");

  // a new sound starts with no tiles; the last one's close, bitmaps and all
  useEffect(() => {
    const q = new TileQueue({
      fetchTile: (s, index) =>
        fetch(spectrogramUrl(hash, index, s, spectrogramRev)).then(async (res) => {
          if (res.status === 200) return { bitmap: await createImageBitmap(await res.blob()) };
          const answer = await res.json().catch(() => ({}));
          return res.status === 202 && answer.state !== "failed" ? null : { failed: answer.error || res.statusText };
        }),
      onTile: () => setFetched((n) => n + 1),
    });
    queue.current = q;
    return () => {
      q.close();
      if (queue.current === q) queue.current = null;
    };
  }, [hash]);

  // the visible tiles, asked for from the left
  useEffect(() => {
    queue.current?.want(s, wanted);
  }, [hash, s, wantedKey]);

  // the tiles drawn across the canvas, each over the seconds it holds
  useEffect(() => {
    const c = canvas.current;
    if (!c || !shown) return;
    const [w, h] = [Math.round(shown.width * dpr), Math.round(height * dpr)];
    if (c.width !== w || c.height !== h) Object.assign(c, { width: w, height: h });
    const ctx = c.getContext("2d");
    ctx.clearRect(0, 0, w, h);
    if (span <= 0) return;
    const perSecond = w / span;
    for (const index of wanted) {
      const tile = queue.current?.cache.get(tileKey(s, index));
      // each tile's edges on whole pixels, so no column between two tiles is left half drawn
      const [left, right] = [index, index + 1].map((i) => Math.round((i * s - shown.start) * perSecond));
      if (tile?.bitmap) ctx.drawImage(tile.bitmap, left, 0, right - left, h);
    }
  });

  return (
    <div className="relative bg-surface-secondary" style={{ height }} data-spectrogram="" data-tile-seconds={s} data-tiles-fetched={fetched}>
      <canvas ref={canvas} className="absolute inset-0 size-full" />
      <div aria-hidden className="pointer-events-none absolute inset-y-0 start-0 w-10">
        {AXIS_HZ.filter((hz) => hz < scale.high).map((hz) => (
          <span
            key={hz}
            className="absolute start-1 -translate-y-1/2 rounded bg-background/70 px-1 font-mono text-[10px] leading-4 text-muted tabular-nums"
            style={{ top: hzToY(hz, height, scale) }}
          >
            {hzLabel(hz)}
          </span>
        ))}
      </div>
    </div>
  );
});

export default Spectrogram;
