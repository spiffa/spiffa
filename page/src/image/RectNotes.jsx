import { useEffect, useState } from "react";
import { MARK } from "../notes/compose.js";

// The outlines of a panel's rectangle notes (ui-spec.md section 29, Notes), SVG children of its pin layer
// (viewer/Pins.jsx), in the panel's CSS pixels: each shown note whose spot is a rectangle of the picture, the composer's
// too, in var(--accent) over an outline in its foreground colour, and the rectangle being drawn in Pin mode. They are
// drawn again after each move of the view (`subscribe`, as Pins measures its pins).
//   notes: the panel's pins as Pins.jsx shows them (each with its `thread`, the composer's with its `anchor`)
//   handleOf(): the panel's osd.js handle, null while there is none; drawing: [x, y, w, h] in picture units, or null

// the corners of a rectangle of the picture on the panel, [left, top, width, height] in CSS pixels
function onPanel(handle, [x, y, w, h]) {
  const [left, top] = handle.imageToScreen([x, y]);
  const [right, bottom] = handle.imageToScreen([x + w, y + h]);
  return [Math.min(left, right), Math.min(top, bottom), Math.abs(right - left), Math.abs(bottom - top)];
}

function Outline({ rect, ...attributes }) {
  const [x, y, width, height] = rect;
  return (
    <g fill="none" {...attributes}>
      <rect x={x} y={y} width={width} height={height} className="stroke-accent-foreground" strokeWidth={MARK.outline} />
      <rect x={x} y={y} width={width} height={height} className="stroke-accent" strokeWidth={MARK.stroke} />
    </g>
  );
}

export default function RectNotes({ notes, handleOf, subscribe, drawing = null }) {
  const [, setMoves] = useState(0);
  useEffect(() => {
    let frame = 0;
    const stop = subscribe(() => {
      frame ||= requestAnimationFrame(() => {
        frame = 0;
        setMoves((n) => n + 1);
      });
    });
    return () => {
      stop();
      cancelAnimationFrame(frame);
    };
  }, [subscribe]);
  const handle = handleOf();
  if (!handle) return null;
  const rects = notes.flatMap((note) => {
    const rect = (note.draft ? note.anchor : (note.thread?.placedAnchor ?? note.thread?.anchor))?.rect;
    return rect ? [{ key: note.key ?? note.id, rect }] : [];
  });
  return (
    <>
      {rects.map(({ key, rect }) => (
        <Outline key={key} data-rect-note={key} rect={onPanel(handle, rect)} />
      ))}
      {drawing && <Outline data-rect-drawing rect={onPanel(handle, drawing)} />}
    </>
  );
}
