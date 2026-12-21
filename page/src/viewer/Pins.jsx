import { useEffect, useRef, useState } from "react";
import { Tooltip } from "@heroui/react";

// The pins over a panel (ui-spec.md section 18, "Pins"): a 24 px numbered circle (as wide as a Screenshot's "4.1" needs)
// at each pin's point, where the panel's camera puts it (panel.project), measured again whenever the panel has drawn a
// new camera and once the camera rests. A pin whose point is behind the surface (the content's hit at its place on the
// screen hides it: by the content's rule, `hides`, else when the hit is another node's or more than 1 cm nearer) shows
// at 40 %, checked once the camera rests; a panel without a camera (a picture's) is flat and hides none. A pin whose
// spot moved with its content shows a dashed ring and says since which version. A pin the content places at another pose than the one it was written at (a model's clip and time)
// shows at 50 % and says which. A click on one selects its note. Under the pins, the pin layer's SVG holds `children`
// (the content's overlay, viewer/content.js Overlay), drawn in the panel's CSS pixels.
//   notes: [{id, key, n, point, node, resolved, outdated, moved, draft}] (id the note's; key the pin's, when a note
//     has more than one (media.js pinsOf); n the number it shows; point where the content places it (content.js
//     pinPoint), node the node it is on when the content names one (content.js pinNode); moved: the version it was made
//     on, when its spot moved since; draft: the pin of the note being written, not sent yet)
//   place(note): where the content places it on the panel now, measured with the camera (content.js pinPlace): {point,
//     written (the pose it was written at in words, while the panel shows another; null: none)}; without, its point;
//   panelOf(): the panel, null while there is none; hit(x, y): the content's hit on it (content.js hit); hides(hit,
//   note, nearer): whether that hit at a note's place hides it, nearer whether it is more than 1 cm nearer (content.js
//   hides; surfaceHides without);
//   subscribe(fn): fn(rest) after each camera the panel drew (rest: once the camera rests, or the panel came on
//   screen), answers the call that stops it
//   selected: the id of the note open beside the viewer; onSelect(id)

// how much nearer than the pin the surface may be at its place on the screen before the pin is behind it, in metres
const NEARER = 0.01;
// the opacity of a pin behind the surface, and of one written at another pose
const BEHIND = 0.4;
const OTHER_POSE = 0.5;
// a pin where its note puts it, written at no pose of its own
const atPoint = (note) => ({ point: note.point, written: null });

// a pin's colours (ui-spec.md section 18, "Pins"), on the model and in the list of notes beside the viewer: open,
// resolved, outdated
export const pinTone = ({ resolved, outdated }) =>
  `${resolved ? "bg-default text-muted" : "bg-accent text-accent-foreground"} ${outdated ? "border-2 border-warning" : ""}`;

// a pin's own key among a panel's
const keyOf = (note) => note.key ?? note.id;

const minus = (a, b) => a.map((v, i) => v - b[i]);
const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);

// whether the hit at a note's place on the screen hides it, `nearer` whether it is more than NEARER nearer: the
// surface of another node, or the note's own nearer than its point (a model's)
const surfaceHides = (there, note, nearer) => there.node !== note.node || nearer;

// which notes the surface hides from the camera, by id, of those `at` puts on screen, by the rule `hides` (the
// content's hit is in the panel's world, where its pins are: a model's is a raycast of Spiffa's own graph, placed where
// its glTF scene is)
function hidden(panel, hit, hides, notes, at) {
  const { position, target } = panel.getCamera();
  const way = minus(target, position);
  const depth = (point) => dot(minus(point, position), way) / Math.hypot(...way);
  const behind = new Set();
  notes.forEach((note, i) => {
    if (!at[i].visible) return;
    const there = hit(at[i].x, at[i].y);
    if (there && hides(there, note, depth(there.point) < depth(note.point) - NEARER)) behind.add(keyOf(note));
  });
  return behind;
}

// a pin's place and look as a button's classes: open, resolved or outdated, and selected
const PIN = "grid h-6 min-w-6 cursor-pointer place-items-center rounded-full px-1 text-xs font-medium tabular-nums shadow-sm outline-none focus-visible:status-focused";
const AT_SPOT = "absolute -translate-x-1/2 -translate-y-1/2";

export default function Pins({ notes, place = atPoint, panelOf, hit, hides = surfaceHides, subscribe, selected, onSelect, children }) {
  const box = useRef(null);
  // each pin's place, {x, y, visible, written}, by its key, and the keys of those behind the surface
  const [spots, setSpots] = useState(() => new Map());
  const [behind, setBehind] = useState(() => new Set());

  useEffect(() => {
    let frame = 0;
    let rest = false;
    const measure = () => {
      frame = 0;
      const panel = panelOf();
      if (!panel) return;
      const placed = notes.map((note) => ({ ...note, ...place(note) }));
      const at = panel.project(placed.map((note) => note.point));
      setSpots(new Map(placed.map((note, i) => [keyOf(note), { ...at[i], written: note.written }])));
      // a flat surface (a picture's panel, which has no camera) hides no pin
      if (rest && panel.getCamera) setBehind(hidden(panel, hit, hides, placed, at));
      rest = false;
    };
    // one measure a display frame at most; a rest asked meanwhile is kept
    const ask = (resting) => {
      rest ||= resting;
      frame ||= requestAnimationFrame(measure);
    };
    ask(true);
    const unsubscribe = subscribe(ask);
    const observer = new ResizeObserver(() => ask(true));
    observer.observe(box.current);
    return () => {
      unsubscribe();
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [notes, place, panelOf, hit, hides, subscribe]);

  return (
    <div ref={box} className="absolute inset-0">
      <svg data-pin-layer aria-hidden className="pointer-events-none absolute inset-0 size-full overflow-visible">
        {children}
      </svg>
      {notes.map((note) => {
        const spot = spots.get(keyOf(note));
        if (!spot?.visible) return null;
        const back = behind.has(keyOf(note));
        const words = [
          note.draft ? "New note" : `Note ${note.n}`,
          note.resolved && "resolved",
          note.outdated && "outdated",
          note.moved && `moved since v${note.moved}`,
          spot.written && `written at ${spot.written}`,
          back && "behind the surface",
        ];
        const tips = [note.moved && `Moved with the scene since v${note.moved}`, spot.written && `Written at ${spot.written}`].filter(Boolean);
        const tone = `${pinTone(note)} ${note.id === selected ? "status-focused" : ""}`;
        const at = { left: spot.x, top: spot.y, opacity: back ? BEHIND : spot.written ? OTHER_POSE : 1 };
        const button = (
          <button
            key={keyOf(note)}
            type="button"
            data-pin={note.draft ? "new" : note.n}
            data-moved={note.moved ? "" : undefined}
            aria-label={words.filter(Boolean).join(", ")}
            aria-current={note.id === selected || undefined}
            className={`pointer-events-auto ${tips.length ? "relative" : AT_SPOT} ${PIN} ${tone}`}
            style={tips.length ? undefined : at}
            onClick={() => onSelect(note.id)}
          >
            {note.n}
            {/* the moved ring: 2 px, dashed, 3 px outside the circle */}
            {note.moved && <span data-moved-ring aria-hidden className="pointer-events-none absolute -inset-[5px] rounded-full border-2 border-dashed border-accent" />}
          </button>
        );
        if (!tips.length) return button;
        return (
          <Tooltip key={keyOf(note)} delay={300}>
            <Tooltip.Trigger role="presentation" tabIndex={-1} className={`${AT_SPOT} pointer-events-auto`} style={at}>
              {button}
            </Tooltip.Trigger>
            <Tooltip.Content>
              {tips.map((tip) => (
                <p key={tip}>{tip}</p>
              ))}
            </Tooltip.Content>
          </Tooltip>
        );
      })}
    </div>
  );
}
