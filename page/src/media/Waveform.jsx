import { useEffect, useRef } from "react";
import WaveSurfer from "wavesurfer.js";
import HoverPlugin from "wavesurfer.js/dist/plugins/hover.esm.js";
import MinimapPlugin from "wavesurfer.js/dist/plugins/minimap.esm.js";
import RegionsPlugin from "wavesurfer.js/dist/plugins/regions.esm.js";
import TimelinePlugin from "wavesurfer.js/dist/plugins/timeline.esm.js";
import ZoomPlugin from "wavesurfer.js/dist/plugins/zoom.esm.js";
import { tokenColour } from "../notes/compose.js";

// A sound's waveform (ui-spec.md sections 33 and 34): wavesurfer.js drawing the server's peaks, given with the
// duration, so it never fetches or decodes the sound. `media` plays it, an HTMLMediaElement or a player with
// its members: the cursor follows it, and a click or a drag on the waveform seeks it and calls onSeek(seconds,
// dragging). A drag seeks all the time, not only where it is let go: onDragStart(seconds) hears its start, onSeek(seconds,
// true) every move, and onDragEnd(seconds) its release.
// `peaks` are the channels' [max, min, …] (media/fetch.js mediaPeaks's data), `height` in CSS pixels, `zoom` in pixels
// a second (none: the waveform fits its width). `children` draw over it.
//
// With `tools` (the audio viewer's) it has a time ruler over it, the time under the pointer, the wheel's and a pinch's
// zoom, which calls onZoom(pxPerSecond), the In–Out `range` ([start, end] seconds, or null) as a shaded region, and a
// minimap drawn into the element `minimap` while that is given. onView({start, end, width}) tells the seconds the
// waveform shows across its `width` CSS pixels whenever they change.
//
// wavesurfer is made once and destroyed only when the waveform unmounts: new peaks load into it, a new media or height
// are set on it.

// the most pixels a second the wheel zooms to, where a spectrogram tile is 0.5 s (audio/tiles.js)
const MAX_ZOOM = 2000;
const RULER = 20;
const MINIMAP = 24;
// the In–Out range's shade, the accent at 12 % (bg-accent/12)
const RANGE = "color-mix(in oklab, var(--accent) 12%, transparent)";

// the waveform's colours in the page's theme now, as its canvases take them
const colours = () => ({ waveColor: tokenColour("--muted"), progressColor: tokenColour("--accent"), cursorColor: tokenColour("--accent") });

// a load that a newer load took over rejects with an AbortError, which is no failure
const ignoreSuperseded = (e) => {
  if (e?.name !== "AbortError") throw e;
};

// the seconds the waveform shows, from its scroll and its full width
function shownOf(ws) {
  const duration = ws.getDuration();
  const width = ws.getWidth();
  const full = ws.getWrapper().scrollWidth || width;
  const start = (ws.getScroll() / full) * duration;
  return { start, end: start + (width / full) * duration, width };
}

export default function Waveform({ peaks, duration, media, height = 96, zoom, onSeek, onDragStart, onDragEnd, tools = false, range = null, minimap = null, onZoom, onView, children }) {
  const box = useRef(null);
  const surfer = useRef(null);
  const regions = useRef(null);
  const calls = useRef({});
  calls.current = { onSeek, onDragStart, onDragEnd, onZoom, onView };
  const made = useRef({ peaks, duration, media, height, zoom });

  useEffect(() => {
    const first = made.current;
    const plugins = [];
    if (tools) {
      const muted = "var(--muted)";
      plugins.push(
        TimelinePlugin.create({ height: RULER, insertPosition: "beforebegin", style: { color: muted, fontSize: "11px" } }),
        HoverPlugin.create({ lineColor: muted, labelColor: "var(--foreground)", labelBackground: "var(--surface-secondary)", labelSize: "11px" }),
        ZoomPlugin.create({ maxZoom: MAX_ZOOM, exponentialZooming: true }),
      );
      regions.current = RegionsPlugin.create();
      plugins.push(regions.current);
    }
    const ws = WaveSurfer.create({
      container: box.current,
      peaks: first.peaks,
      duration: first.duration,
      media: first.media,
      height: first.height,
      minPxPerSec: first.zoom ?? 0,
      hideScrollbar: tools,
      // a drag seeks the media on every move, at once
      dragToSeek: { debounceTime: 0 },
      plugins,
      ...colours(),
    });
    surfer.current = ws;
    let dragging = false;
    ws.on("dragstart", (x) => {
      dragging = true;
      calls.current.onDragStart?.(x * ws.getDuration());
    });
    ws.on("interaction", (seconds) => calls.current.onSeek?.(seconds, dragging));
    ws.on("dragend", (x) => {
      dragging = false;
      calls.current.onDragEnd?.(x * ws.getDuration());
    });
    ws.on("zoom", (pxPerSecond) => calls.current.onZoom?.(pxPerSecond));
    const shown = () => ws.getDecodedData() && calls.current.onView?.(shownOf(ws));
    for (const event of ["ready", "scroll", "zoom", "redrawcomplete", "resize"]) ws.on(event, shown);
    // the theme's colours again when the page's theme changes (Chrome.jsx's theme switch sets the root's class)
    const theme = new MutationObserver(() => ws.setOptions(colours()));
    theme.observe(document.documentElement, { attributes: true, attributeFilter: ["class", "data-theme", "style"] });
    return () => {
      theme.disconnect();
      surfer.current = null;
      regions.current = null;
      ws.destroy();
    };
  }, [tools]);

  // new peaks load into the same wavesurfer, its media's own address kept (with peaks it fetches nothing)
  useEffect(() => {
    const ws = surfer.current;
    if (made.current.peaks === peaks && made.current.duration === duration) return;
    made.current = { ...made.current, peaks, duration };
    ws.load(ws.getMediaElement()?.currentSrc || ws.getMediaElement()?.src || "", peaks, duration).catch(ignoreSuperseded);
  }, [peaks, duration]);

  useEffect(() => {
    if (made.current.media === media) return;
    made.current = { ...made.current, media };
    surfer.current.setMediaElement(media);
  }, [media]);

  useEffect(() => {
    if (made.current.height === height) return;
    made.current = { ...made.current, height };
    surfer.current.setOptions({ height });
  }, [height]);

  useEffect(() => {
    // wavesurfer zooms once it has drawn: before that, it starts at the zoom it was made with
    if (zoom !== undefined && surfer.current?.getDecodedData()) surfer.current.zoom(zoom ?? 0);
  }, [zoom]);

  // the minimap while its element is given: made on it, and removed with it
  useEffect(() => {
    const ws = surfer.current;
    if (!minimap || !ws) return undefined;
    const map = ws.registerPlugin(MinimapPlugin.create({ container: minimap, height: MINIMAP, overlayColor: RANGE, ...colours() }));
    return () => map.destroy();
  }, [minimap]);

  // the In–Out range as the one region
  const [start, end] = range ?? [];
  useEffect(() => {
    const plugin = regions.current;
    if (!plugin || start === undefined) return undefined;
    const draw = () => {
      plugin.clearRegions();
      plugin.addRegion({ id: "in-out", start, end, color: RANGE, drag: false, resize: false });
    };
    if (surfer.current.getDecodedData()) draw();
    const off = surfer.current.on("ready", draw);
    return () => {
      off();
      plugin.clearRegions();
    };
  }, [start, end]);

  return (
    <div className="relative" style={{ height: tools ? height + RULER : height }}>
      <div ref={box} data-waveform="" className="h-full" />
      {children}
    </div>
  );
}
