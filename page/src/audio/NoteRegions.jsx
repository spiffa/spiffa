import { useEffect, useState } from "react";
import { MARK } from "../notes/compose.js";
import { toScreenOn } from "../viewer/content/audio.js";

// The sound's notes over the view (ui-spec.md section 34, Notes), SVG children of its pin layer (viewer/Pins.jsx), in
// the view's CSS pixels: each shown note's range shaded on the waveform (the accent at 12 %), its band outlined on the
// spectrogram while it shows, in var(--accent) over an outline in its foreground colour, and the range or band being
// dragged in Pin mode. Its pin, the note's number, is at the range's top left. They are drawn again after each move
// of the view (`subscribe`, as Pins measures its pins).
//   notes: the view's pins as Pins.jsx shows them (each with its `thread`, the composer's with its `anchor`)
//   anchorOf(note): the anchor the note shows at on the view (content/audio.js anchorOn: placedAnchor's when it moved),
//     null for none
//   layoutOf(): the view's layout (content/audio.js), null while it does not show
//   drawing: the drag under way, {from, to}, each [seconds, hz] (hz null on the waveform), or null

// a range's left and right on the view, cut to its width; null for one off it
function across(l, start, end) {
  const [x0] = toScreenOn(l, [start, null]);
  const [x1] = toScreenOn(l, [end, null]);
  const [left, right] = [Math.max(0, Math.min(x0, x1)), Math.min(l.width, Math.max(x0, x1))];
  return right > left ? [left, right] : null;
}

function Region({ id, l, start, end }) {
  const x = across(l, start, end);
  if (!x) return null;
  return <rect data-note-region={id} x={x[0]} y={l.waveTop} width={x[1] - x[0]} height={l.waveHeight} className="fill-accent/12" />;
}

function Band({ id, l, start, end, low, high }) {
  const x = across(l, start, end);
  if (!x || !l.spec) return null;
  const [top, bottom] = [toScreenOn(l, [start, high])[1], toScreenOn(l, [start, low])[1]];
  const [y0, y1] = [Math.max(l.specTop, Math.min(top, bottom)), Math.min(l.specTop + l.specHeight, Math.max(top, bottom))];
  if (!(y1 > y0)) return null;
  const box = { x: x[0], y: y0, width: x[1] - x[0], height: y1 - y0 };
  return (
    <g data-note-band={id} fill="none">
      <rect {...box} className="stroke-accent-foreground" strokeWidth={MARK.outline} />
      <rect {...box} className="stroke-accent" strokeWidth={MARK.stroke} />
    </g>
  );
}

// a note's shapes: its range on the waveform, and its band
function Spot({ id, l, anchor: { start, end, low, high } }) {
  if (end === undefined) return null;
  return (
    <>
      <Region id={id} l={l} start={start} end={end} />
      {low !== undefined && <Band id={id} l={l} start={start} end={end} low={low} high={high} />}
    </>
  );
}

export default function NoteRegions({ notes, anchorOf, layoutOf, subscribe, drawing = null }) {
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
  const l = layoutOf();
  if (!l) return null;
  const spots = notes.flatMap((note) => {
    const anchor = anchorOf(note);
    return anchor ? [{ id: note.draft ? "new" : note.id, anchor }] : [];
  });
  let dragged = null;
  if (drawing) {
    const [[t0, hz0], [t1, hz1]] = [drawing.from, drawing.to];
    const band = hz0 !== null && hz1 !== null ? { low: Math.min(hz0, hz1), high: Math.max(hz0, hz1) } : {};
    dragged = { start: Math.min(t0, t1), end: Math.max(t0, t1), ...band };
  }
  return (
    <>
      {spots.map(({ id, anchor }) => (
        <Spot key={id} id={id} l={l} anchor={anchor} />
      ))}
      {dragged && <Spot id="drawing" l={l} anchor={dragged} />}
    </>
  );
}
