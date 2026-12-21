// The 2D compare spike's page script (image-compare.smoke.mjs builds it with esbuild and serves it on its test Spiffa's
// own origin; a phone reaches the same page on a test server): two OpenSeadragon viewers of one picture's zoom tiles
// (?dzi=<its image.dzi>) in two containers of one size, B's stacked over A's (image/stack.js) and its view synced to
// A's (image/sync.js), as the 2D viewer draws a compare mode. window.spike measures it:
//   measure(mode, action) → frames per second over 2 s while A pans in a circle (action "pan") or the wipe divider
//     sweeps (action "drag"), in mode wipe, onion, diff, or alpha (side by side, the alpha channel's filter on both);
//   pinch() → how far apart, in CSS pixels, one picture point lands on the two canvases after a pinch's zoom on A.
import OpenSeadragon from "openseadragon";
import { createRoot } from "react-dom/client";
import { ChannelFilters, channelFilter } from "../../src/image/channels.jsx";
import { openViewer } from "../../src/image/osd.js";
import { stackPanels } from "../../src/image/stack.js";
import { syncViews } from "../../src/image/sync.js";

const dzi = new URLSearchParams(location.search).get("dzi");
const root = document.getElementById("root");
createRoot(root.appendChild(document.createElement("div"))).render(<ChannelFilters />);

// the two containers in one cell, B over A, and each one's canvas element
const stage = root.appendChild(document.createElement("div"));
Object.assign(stage.style, { display: "grid", width: "100%", height: "80vh" });
const [a, b] = ["A", "B"].map((label) => {
  const el = stage.appendChild(document.createElement("div"));
  Object.assign(el.style, { gridArea: "1 / 1", position: "relative", overflow: "hidden" });
  el.dataset.panel = label;
  const canvas = el.appendChild(document.createElement("div"));
  Object.assign(canvas.style, { position: "absolute", inset: "0" });
  return { el, canvas };
});

const opened = (panel) =>
  new Promise((resolve) => {
    const handle = openViewer(panel.canvas, { type: "dzi", url: dzi });
    handle.viewer.addOnceHandler("open", () => handle.viewer.world.getItemAt(0).whenFullyLoaded(() => resolve(handle)));
  });
const [ha, hb] = await Promise.all([opened(a), opened(b)]);
syncViews(ha.viewer, [hb.viewer]);

const pixels = (x, y) => new OpenSeadragon.Point(x, y);
const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
const SECONDS = 2;

async function measure(mode, action) {
  const alpha = mode === "alpha";
  for (const { canvas } of [a, b]) canvas.style.filter = alpha ? channelFilter("a") : "";
  stackPanels(a.el, b.el, alpha ? "off" : mode, { wipe: 0.5, onion: 0.5 });
  ha.viewer.viewport.zoomTo(ha.viewer.viewport.getZoom() * 4, null, true);
  await frame();
  let frames = 0;
  const start = performance.now();
  for (let t = 0; t < SECONDS * 1000; t = performance.now() - start) {
    if (action === "drag") stackPanels(a.el, b.el, "wipe", { wipe: 0.5 + 0.4 * Math.sin(t / 300) });
    else ha.viewer.viewport.panBy(ha.viewer.viewport.deltaPointsFromPixels(pixels(6 * Math.cos(t / 200), 6 * Math.sin(t / 200))), true);
    await frame();
    frames += 1;
  }
  ha.viewer.viewport.goHome(true);
  return frames / ((performance.now() - start) / 1000);
}

// a pinch's end state on A: a zoom by 2.7 about a point off the middle, then the two canvases' places of one point
async function pinch() {
  stackPanels(a.el, b.el, "onion", { onion: 0.5 });
  const { viewport } = ha.viewer;
  viewport.zoomBy(2.7, viewport.pointFromPixel(pixels(120, 90)), true);
  viewport.panBy(viewport.deltaPointsFromPixels(pixels(37, -21)), true);
  await frame();
  await frame();
  const [x1, y1] = ha.imageToScreen([0.31, 0.62]);
  const [x2, y2] = hb.imageToScreen([0.31, 0.62]);
  return Math.hypot(x1 - x2, y1 - y2);
}

window.spike = { ready: true, measure, pinch };
