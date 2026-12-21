import { useEffect, useRef, useState } from "react";
import { Input } from "@heroui/react";
import { groundPicture, toMedia, toScreen } from "../viewer/media.js";
import { arrowPath, MARK } from "./compose.js";
import { freehandPath } from "./freehand.js";

// The notes layer (ui-spec.md section 18, "New pin"): marks over a picture or a viewer's canvas, as SVG in
// the accent tokens. A mark is {type: 'arrow' | 'rect' | 'ellipse' | 'text' | 'freehand', points: [[x, y], …], text?,
// space?}: an arrow, a rectangle and an ellipse from their first point to their second (the ellipse's box), a text at
// its point, a freehand stroke through all of them; its points in its space's coordinates, by default 'screen', media
// coordinates (viewer/media.js). A layer's media (viewer/content.js media) is the space its marks are kept in there and
// how they are drawn: a pin's preview and a model's canvas the screen's at the size they are drawn at, a scene's Map's
// the ground's (world-xz, metres), and the 2D viewer's the picture's own (image, 0–1 of its width and height), which
// the camera, or a zoom and a pan, moves on the screen.

// the drawing tools, in the order the tool group shows them
export const TOOLS = [
  ["arrow", "Arrow"],
  ["rect", "Rectangle"],
  ["ellipse", "Ellipse"],
  ["text", "Text"],
  ["freehand", "Freehand"],
];
// a drag shorter than this, in CSS pixels, makes no mark
const LEAST = 6;

// a stroke drawn twice: an outline in the accent's foreground colour, then the accent over it, each as wide however
// large the picture shows (compose.js MARK); `as` the SVG element, with its own attributes
function Stroked({ shape, as: Element, ...attributes }) {
  return (
    <g data-shape={shape} fill="none" strokeLinecap="round" strokeLinejoin="round">
      <Element {...attributes} className="stroke-accent-foreground" strokeWidth={MARK.outline} vectorEffect="non-scaling-stroke" />
      <Element {...attributes} className="stroke-accent" strokeWidth={MARK.stroke} vectorEffect="non-scaling-stroke" />
    </g>
  );
}

// the media of a picture or a model's canvas drawn at `size` ({width, height}): marks in media coordinates
export const screenMedia = (size) => ({ toScreen: (p) => toScreen(p, size), toMedia: (p) => toMedia(p, size), space: "screen" });

// one mark at screen points `p` (its points through toScreen)
function Mark({ type, p, text }) {
  if (type === "arrow") return <Stroked shape="arrow" as="path" d={arrowPath(p)} />;
  if (type === "rect" || type === "ellipse") {
    const [[x0, y0], [x1, y1]] = p;
    const [x, y, width, height] = [Math.min(x0, x1), Math.min(y0, y1), Math.abs(x1 - x0), Math.abs(y1 - y0)];
    if (type === "rect") return <Stroked shape="rect" as="rect" x={x} y={y} width={width} height={height} />;
    return <Stroked shape="ellipse" as="ellipse" cx={x + width / 2} cy={y + height / 2} rx={width / 2} ry={height / 2} />;
  }
  if (type === "text") {
    const [[x, y]] = p;
    return (
      <text
        data-shape="text"
        x={x}
        y={y}
        className="fill-accent stroke-accent-foreground text-sm font-medium"
        strokeWidth={MARK.textOutline}
        paintOrder="stroke"
        dominantBaseline="middle"
      >
        {text}
      </text>
    );
  }
  if (type === "freehand") return <path data-shape="freehand" d={freehandPath(p)} className="fill-accent stroke-accent-foreground" strokeWidth={1} />;
  return null;
}

// marks drawn at `size` ({width, height}, the picture's or the canvas's), in an SVG's coordinates: those kept in the
// space of `media` (screenMedia unless given), through it
export function Marks({ shapes, size, media = screenMedia }) {
  const m = media(size);
  return shapes.map((shape, i) =>
    (shape.space ?? "screen") === m.space ? <Mark key={i} type={shape.type} p={shape.points.map(m.toScreen)} text={shape.text} /> : null,
  );
}

// A picture with marks over it (a pin note's preview), drawn at `size`, the canvas's when the picture was taken (the
// anchor's view.size): the picture's own size when it has none. Marks kept on the ground (a scene's Map note's,
// world-xz) are drawn where the note's `camera` (its anchor's, orthographic) put them on the picture, others in media
// coordinates. `className` sizes it (its largest width).
export function MarkedPicture({ src, alt, shapes = [], size, camera = null, className = "max-w-full" }) {
  const [natural, setNatural] = useState(null);
  const at = size ? { width: size[0], height: size[1] } : natural;
  const onGround = camera?.projection === "orthographic" && camera.height > 0 && shapes.some((shape) => shape.space === "world-xz");
  const media = onGround ? (s) => groundPicture(camera, s) : screenMedia;
  return (
    <div className={`relative w-fit ${className}`}>
      <img
        src={src}
        alt={alt}
        loading="lazy"
        onLoad={(e) => setNatural({ width: e.currentTarget.naturalWidth, height: e.currentTarget.naturalHeight })}
        className="block max-w-full rounded-2xl bg-surface-secondary"
      />
      {shapes.length > 0 && at && (
        <svg viewBox={`0 0 ${at.width} ${at.height}`} preserveAspectRatio="none" className="pointer-events-none absolute inset-0 size-full" aria-hidden>
          <Marks shapes={shapes} size={at} media={media} />
        </svg>
      )}
    </div>
  );
}

// The layer over a canvas: `shapes` drawn at the layer's own size through `media` (size → the media there; screenMedia
// unless given), and while `tool` is on, a drag over it draws a mark of that kind (a click places a text), which
// onShape(shape) takes in the media's space; with the tool "pin" (the Screenshot's) a press is a pin there, onPin([x,
// y]) in media coordinates. While no tool is on it lets every pointer through to what is under it. A layer over a
// viewer's panel gets `subscribe` (fn after each camera the panel drew, or each move of a picture's view; answers the
// call that stops it), so its marks kept in the world, or on the picture, are drawn again where the view puts them.
export default function NotesLayer({ shapes, tool, onShape, onPin, media = screenMedia, subscribe = null }) {
  const svg = useRef(null);
  const field = useRef(null);
  const [size, setSize] = useState(null);
  // the mark being drawn: {type, points} in screen pixels; and a text's place while it is typed
  const [drawing, setDrawing] = useState(null);
  const [typing, setTyping] = useState(null);
  // the cameras drawn since, which draw the marks kept in the world again
  const [, setMoves] = useState(0);

  useEffect(() => {
    const el = svg.current;
    const observer = new ResizeObserver(() => setSize({ width: el.clientWidth, height: el.clientHeight }));
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  const inWorld = shapes.some((shape) => (shape.space ?? "screen") !== "screen");
  useEffect(() => {
    if (!subscribe || !inWorld) return undefined;
    let frame = 0;
    const draw = () => {
      frame = 0;
      setMoves((n) => n + 1);
    };
    const stop = subscribe(() => (frame ||= requestAnimationFrame(draw)));
    return () => {
      stop();
      cancelAnimationFrame(frame);
    };
  }, [subscribe, inWorld]);
  // another tool, or none, drops what was begun
  useEffect(() => {
    setDrawing(null);
    setTyping(null);
  }, [tool]);

  const at = (e) => {
    const box = svg.current.getBoundingClientRect();
    return [e.clientX - box.left, e.clientY - box.top];
  };
  const onPointerDown = (e) => {
    if (!tool || !size || e.button !== 0) return;
    e.preventDefault();
    if (tool === "pin") {
      onPin(toMedia(at(e), size));
      return;
    }
    if (tool === "text") {
      // a press elsewhere while a text is typed places that text first
      if (typing) place(field.current?.value ?? "");
      else setTyping(at(e));
      return;
    }
    e.currentTarget.setPointerCapture(e.pointerId);
    setDrawing({ type: tool, points: [at(e)] });
  };
  const onPointerMove = (e) => {
    if (!drawing) return;
    const point = at(e);
    setDrawing((d) => d && { ...d, points: d.type === "freehand" ? [...d.points, point] : [d.points[0], point] });
  };
  const onPointerUp = () => {
    if (!drawing) return;
    const { type, points } = drawing;
    setDrawing(null);
    const [first] = points;
    const far = Math.max(...points.map(([x, y]) => Math.hypot(x - first[0], y - first[1])));
    if (points.length > 1 && far > LEAST) onShape(kept({ type, points }));
  };
  // a mark drawn at screen points, as the media keeps it (a mark in another space than the screen's says which)
  const kept = ({ type, points, ...rest }) => {
    const m = media(size);
    return { type, points: points.map(m.toMedia), ...rest, ...(m.space !== "screen" && { space: m.space }) };
  };
  // a text typed at its place is a mark once, on Enter or as the field loses focus; empty, none
  const place = (text) => {
    if (!typing) return;
    if (text.trim()) onShape(kept({ type: "text", points: [typing], text: text.trim() }));
    setTyping(null);
  };

  return (
    <div className="absolute inset-0">
      <svg
        ref={svg}
        data-notes
        className={`absolute inset-0 size-full ${tool ? "pointer-events-auto cursor-crosshair touch-none" : "pointer-events-none"}`}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={() => setDrawing(null)}
        aria-hidden
      >
        {size && <Marks shapes={shapes} size={size} media={media} />}
        {drawing && drawing.points.length > 1 && <Mark type={drawing.type} p={drawing.points} />}
      </svg>
      {typing && (
        <Input
          ref={field}
          aria-label="Text"
          autoFocus
          className="pointer-events-auto absolute w-48 -translate-y-1/2"
          style={{ left: typing[0], top: typing[1] }}
          onKeyDown={(e) => {
            if (e.key === "Enter") place(e.currentTarget.value);
            if (e.key === "Escape") {
              e.stopPropagation();
              setTyping(null);
            }
          }}
          onBlur={(e) => place(e.currentTarget.value)}
        />
      )}
    </div>
  );
}
