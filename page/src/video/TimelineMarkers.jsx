import { Fragment, useEffect, useRef, useState } from "react";
import { rowsOf } from "./markers.js";

// The timeline's thread markers (ui-spec.md section 33, Timeline), over the filmstrip: each note on the video a
// numbered 20 px circle at its first frame, with a 4 px bar to its last, in its pin's colours (section 18's pins): open
// bg-accent, resolved bg-default, outdated with a border-warning ring, moved with a dashed border-accent ring. Markers
// that would cover one another (two notes from one frame, a circle on another's bar) go in rows of their own, so each
// can be chosen.
//   markers: [{id, n, first, last, state}] (content/video.js markersOf), `count` the video's frames; `selected` the id
//   of the note beside the viewer; onSelect(marker)

const ROW = 24;
const TONE = {
  open: "bg-accent text-accent-foreground",
  moved: "bg-accent text-accent-foreground",
  outdated: "bg-accent text-accent-foreground border-2 border-warning",
  resolved: "bg-default text-muted",
};
const BAR = { open: "bg-accent", moved: "bg-accent", outdated: "bg-warning", resolved: "bg-default" };
const WORDS = { open: "", moved: ", moved", outdated: ", outdated", resolved: ", resolved" };

export default function TimelineMarkers({ markers, count, selected, onSelect }) {
  const box = useRef(null);
  const [width, setWidth] = useState(0);
  // the row is drawn, and measured, while there are markers
  const shown = markers.length > 0;
  useEffect(() => {
    const el = box.current;
    if (!el) return undefined;
    const observer = new ResizeObserver(() => setWidth(el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, [shown]);
  if (!shown) return null;
  // the middle of frame n across the row
  const at = (n) => `${((n + 0.5) / count) * 100}%`;
  const rows = rowsOf(markers, count, width);
  const top = (i) => rows[i] * ROW + ROW / 2;
  return (
    <div ref={box} data-video-markers="" className="relative" style={{ height: ROW * (Math.max(0, ...rows) + 1) }}>
      {markers.map((m, i) => (
        <Fragment key={m.id}>
          {m.last > m.first && (
            <div
              data-marker-bar={m.n}
              aria-hidden
              className={`pointer-events-none absolute h-1 -translate-y-1/2 rounded-full ${BAR[m.state]}`}
              style={{ top: top(i), left: at(m.first), width: `${((m.last - m.first) / count) * 100}%` }}
            />
          )}
          <button
            type="button"
            data-marker={m.n}
            data-first={m.first}
            data-last={m.last}
            aria-label={`Note ${m.n}${WORDS[m.state]}, ${m.first === m.last ? `frame ${m.first}` : `frames ${m.first}–${m.last}`}`}
            aria-current={m.id === selected || undefined}
            onClick={() => onSelect(m)}
            className={`absolute grid size-5 -translate-1/2 cursor-pointer place-items-center rounded-full text-xs font-medium tabular-nums shadow-sm outline-none focus-visible:status-focused ${TONE[m.state]} ${m.id === selected ? "status-focused" : ""}`}
            style={{ top: top(i), left: at(m.first) }}
          >
            {m.n}
            {m.state === "moved" && <span data-moved-ring aria-hidden className="pointer-events-none absolute -inset-[4px] rounded-full border-2 border-dashed border-accent" />}
          </button>
        </Fragment>
      ))}
    </div>
  );
}
