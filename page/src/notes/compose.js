// How marks are drawn, and the Screenshot's picture (ui-spec.md section 18, "Screenshot"): an arrow's path
// and the marks' sizes, which the notes layer's SVG and the burned picture share; the panels shown, side by side on the
// --background token's colour with their labels; the marks burned into it; the words its Send says; and the SVG
// layers a capture carries (composeSvg). No three, no React.
//
// A Screenshot's marks are its draft's data, then its first comment's: {pins: [{n, screen: [x, y], text, panel, pin}],
// shapes: [{type, points, text?}]} in the picture's pixels from its top left, each pin numbered from 1 on the panel of
// that index in its anchor's screenshot.panels, with its hit on that panel's model (viewer/media.js hitPin), null off
// the model; each shape a notes layer mark (NotesLayer.jsx).
import { freehandPath } from "./freehand.js";

// the marks' sizes in CSS pixels, as the notes layer draws them: a stroke's accent line over its wider outline in the
// accent's foreground colour, a text's size, weight and outline, and a numbered pin's circle and number
export const MARK = { outline: 5, stroke: 3, text: 14, weight: 500, textOutline: 3, pin: 24, pinText: 12 };

// an arrow from its tail to its tip, [[x0, y0], [x1, y1]], as an SVG path: its line, and its head, two strokes back from
// its tip, a third of its length at most
export function arrowPath([[x0, y0], [x1, y1]]) {
  const angle = Math.atan2(y1 - y0, x1 - x0);
  const head = Math.min(16, Math.hypot(x1 - x0, y1 - y0) / 3);
  const wing = (turn) => `${x1 - head * Math.cos(angle + turn)},${y1 - head * Math.sin(angle + turn)}`;
  return `M${x0},${y0}L${x1},${y1}M${wing(0.45)}L${x1},${y1}L${wing(-0.45)}`;
}

// the least width of each panel in the picture, and of the picture, the panels side by side, in pixels
const PANEL_LEAST = 700;
export const PICTURE_LEAST = 1400;

// shotSize([width, height], n): each of n panels' size in the picture, all of one CSS size [width, height] (the grid's
// cells are, and stacked panels share one), with its shape, at least 700 px wide and the n side by side at least
// 1400 px wide, so the picture's long side is at least 1400 px too: {width, height} in pixels
export function shotSize([width, height], n) {
  const each = Math.max(PANEL_LEAST, PICTURE_LEAST / n);
  return { width: Math.round(each), height: Math.round((height * each) / width) };
}

// shotPanelAt(anchor, [x, y]): the panel under a point of a Screenshot's picture (its anchor's), {panel, x, y}: its
// index in screenshot.panels, side by side in the picture, and the point in that panel's CSS pixels then (view.size)
export function shotPanelAt({ view, screenshot }, [x, y]) {
  const [width, height] = screenshot.image;
  const each = width / screenshot.panels.length;
  const panel = Math.min(screenshot.panels.length - 1, Math.max(0, Math.floor(x / each)));
  return { panel, x: ((x - panel * each) / each) * view.size[0], y: (y / height) * view.size[1] };
}

// a token's colour (ui-spec.md section 1) in the page's theme now, as a canvas takes it
export function tokenColour(name) {
  const probe = document.createElement("span");
  probe.style.color = `var(${name})`;
  document.body.append(probe);
  const colour = getComputedStyle(probe).color;
  probe.remove();
  return colour;
}
const fontOf = (size) => `${MARK.weight} ${size}px ${getComputedStyle(document.body).fontFamily}`;

// composePanels(images, labels, scale) → HTMLCanvasElement: the panels' pictures (ImageBitmaps of one size) side by side
// on the --background token's colour; with more than one, each with its label ("A · v12") at its top left (burnLabels)
export function composePanels(images, labels, scale = 1) {
  const canvas = document.createElement("canvas");
  canvas.width = images.reduce((sum, image) => sum + image.width, 0);
  canvas.height = Math.max(...images.map((image) => image.height));
  const ctx = canvas.getContext("2d");
  ctx.fillStyle = tokenColour("--background");
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  const lefts = [];
  let left = 0;
  images.forEach((image) => {
    ctx.drawImage(image, left, 0);
    lefts.push(left);
    left += image.width;
  });
  if (images.length > 1) burnLabels(ctx, labels, lefts, scale);
  return canvas;
}

// burnLabels(ctx, labels, lefts, scale): each panel's label ("A · v12") at the top left of its part of a picture, which
// starts `lefts[i]` pixels in, drawn as the panel's header Chip shows it, `scale` picture pixels to a CSS pixel
export function burnLabels(ctx, labels, lefts, scale = 1) {
  const [chip, words] = [tokenColour("--default"), tokenColour("--default-foreground")];
  labels.forEach((label, i) => {
    // a 24 px Chip, 8 px in from the panel's corner, its 12 px words 8 px in from its ends
    ctx.save();
    ctx.translate(lefts[i], 0);
    ctx.scale(scale, scale);
    ctx.font = fontOf(MARK.pinText);
    const width = ctx.measureText(label).width + 16;
    ctx.fillStyle = chip;
    ctx.beginPath();
    ctx.roundRect(8, 8, width, 24, 12);
    ctx.fill();
    ctx.fillStyle = words;
    ctx.textBaseline = "middle";
    ctx.fillText(label, 16, 20);
    ctx.restore();
  });
}

// burnMarks(canvas, data, unit): a Screenshot's marks (data's pins and shapes, in the canvas's pixels) drawn onto its
// picture in the accent tokens, as the notes layer and the overlay's pins show them over the picture at `unit` picture
// pixels to a CSS pixel
export function burnMarks(canvas, { pins = [], shapes = [] }, unit = 1) {
  const ctx = canvas.getContext("2d");
  const [accent, on] = [tokenColour("--accent"), tokenColour("--accent-foreground")];
  const css = (points) => points.map(([x, y]) => [x / unit, y / unit]);
  const stroked = (path) => {
    ctx.strokeStyle = on;
    ctx.lineWidth = MARK.outline;
    ctx.stroke(path);
    ctx.strokeStyle = accent;
    ctx.lineWidth = MARK.stroke;
    ctx.stroke(path);
  };
  ctx.save();
  ctx.scale(unit, unit);
  ctx.lineCap = "round";
  ctx.lineJoin = "round";
  for (const { type, points, text } of shapes) {
    const p = css(points);
    if (type === "arrow") stroked(new Path2D(arrowPath(p)));
    if (type === "rect" || type === "ellipse") {
      const [[x0, y0], [x1, y1]] = p;
      const path = new Path2D();
      if (type === "rect") path.rect(Math.min(x0, x1), Math.min(y0, y1), Math.abs(x1 - x0), Math.abs(y1 - y0));
      else path.ellipse((x0 + x1) / 2, (y0 + y1) / 2, Math.abs(x1 - x0) / 2, Math.abs(y1 - y0) / 2, 0, 0, 2 * Math.PI);
      stroked(path);
    }
    if (type === "text") {
      const [[x, y]] = p;
      ctx.font = fontOf(MARK.text);
      ctx.textBaseline = "middle";
      ctx.strokeStyle = on;
      ctx.lineWidth = MARK.textOutline;
      ctx.strokeText(text, x, y);
      ctx.fillStyle = accent;
      ctx.fillText(text, x, y);
    }
    if (type === "freehand") {
      const path = new Path2D(freehandPath(p));
      ctx.fillStyle = accent;
      ctx.fill(path);
      ctx.strokeStyle = on;
      ctx.lineWidth = 1;
      ctx.stroke(path);
    }
  }
  ctx.font = fontOf(MARK.pinText);
  ctx.textAlign = "center";
  ctx.textBaseline = "middle";
  for (const { n, screen } of pins) {
    const [[x, y]] = css([screen]);
    ctx.fillStyle = accent;
    ctx.beginPath();
    ctx.arc(x, y, MARK.pin / 2, 0, 2 * Math.PI);
    ctx.fill();
    ctx.fillStyle = on;
    ctx.fillText(String(n), x, y);
  }
  ctx.restore();
}

// the SVG presentation properties a layer's elements take from the page's CSS (its HeroUI tokens' classes), written
// onto a copy of them, which a picture of the SVG alone draws without the page's styles
const PAINT = ["fill", "fill-opacity", "stroke", "stroke-width", "stroke-opacity", "stroke-linejoin", "stroke-linecap", "paint-order", "opacity", "font-family", "font-size", "font-weight"];
const SVG_NS = "http://www.w3.org/2000/svg";

// a copy of an SVG element and its children with the properties PAINT names as they are drawn now
function painted(element) {
  const copy = element.cloneNode(true);
  const from = [element, ...element.querySelectorAll("*")];
  const to = [copy, ...copy.querySelectorAll("*")];
  from.forEach((e, i) => {
    const style = getComputedStyle(e);
    to[i].removeAttribute("class");
    to[i].setAttribute("style", PAINT.map((name) => `${name}:${style.getPropertyValue(name)}`).join(";"));
  });
  return copy;
}

// composeSvg(png, svg, size) → Promise<Blob>: a capture's picture (a Blob, `size` {width, height} pixels) with the
// layers of a panel's pin layer `svg` that captures carry (its elements marked data-capture: the Rig X-ray, a lineup's
// names; never pins or marks) drawn over it, in the picture's type. The layer is in the panel's CSS pixels; the
// picture's camera keeps the panel's vertical view at another size (render/draw.js aim), so the layer is scaled by the
// heights about the middle. A picture with no such layer drawn is answered as it is.
export async function composeSvg(png, svg, { width, height }) {
  const layers = [...svg.querySelectorAll("[data-capture]")].filter((layer) => layer.childElementCount > 0);
  const box = svg.getBoundingClientRect();
  if (!layers.length || !box.width || !box.height) return png;
  const out = document.createElementNS(SVG_NS, "svg");
  out.setAttribute("width", String(width));
  out.setAttribute("height", String(height));
  const group = document.createElementNS(SVG_NS, "g");
  group.setAttribute("transform", `translate(${width / 2} ${height / 2}) scale(${height / box.height}) translate(${-box.width / 2} ${-box.height / 2})`);
  group.append(...layers.map(painted));
  out.append(group);
  const layer = new Image();
  layer.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(new XMLSerializer().serializeToString(out))}`;
  const [picture] = await Promise.all([createImageBitmap(png), layer.decode()]);
  const canvas = new OffscreenCanvas(width, height);
  const ctx = canvas.getContext("2d");
  ctx.drawImage(picture, 0, 0, width, height);
  ctx.drawImage(layer, 0, 0, width, height);
  picture.close();
  return canvas.convertToBlob({ type: png.type || "image/png" });
}

// What a Screenshot's Send says, so its first comment is never blank: its note; else its pins' texts, "1. …" a line;
// else "Screenshot with 2 pins", or "Screenshot with marks" for marks alone
export function shotBody(note, pins, shapes) {
  if (note.trim()) return note;
  const texts = pins.filter((p) => p.text?.trim()).map((p) => `${p.n}. ${p.text.trim()}`);
  if (texts.length) return texts.join("\n");
  if (pins.length) return `Screenshot with ${pins.length} ${pins.length === 1 ? "pin" : "pins"}`;
  return shapes.length ? "Screenshot with marks" : "";
}
