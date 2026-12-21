import { useEffect, useRef, useState } from "react";

// A lineup's floating names over its panel (ui-spec.md section 28), in its pin layer's SVG (Pins.jsx children): each
// member's name (its label, else "chair-03 v12"; a member left out says why after it, "… · light copy being made"),
// centred 0.15 m above the top of its bounds as placed, where the panel's camera puts that point (panel.project),
// measured again after each camera the panel drew and when its size changes; a name behind the camera is not drawn.
// 12 px foreground words with a 3 px background halo (section 19's label style); each keeps the point it stands at
// (data-top) and its member's placement (data-place). Its group is one that captures carry
// (data-capture; notes/compose.js composeSvg). Names that would overlap (a long row on a narrow panel) are staggered:
// from the left, each takes the lowest of ROWS rows, each ROW px above the one before, where it overlaps no name already
// there (GAP px apart), each moved in from the panel's sides as far as it must to be whole (EDGE px in); a name that
// fits in no row is left out, so every
// name drawn can be read.
//   lineup: the panel's host's (content/model.js placeLineup: members with their name, `out` and placed `box`);
//   panelOf(): the panel, null while there is none; subscribe(fn): fn after each camera a panel drew, answers the call
//   that stops it

// how far above its bounds a member's name stands, in metres
const ABOVE = 0.15;

// the rows names are staggered over, how far apart they are (px), and the least gap between two names on one row (px)
const ROWS = 3;
const ROW = 15;
const GAP = 6;
const EDGE = 4;

// the width of `text` in px in the font of `element` (12 px), measured on a canvas once per text and font
const widths = new Map();
let measurer = null;
function widthOf(text, element) {
  const font = `12px ${element ? getComputedStyle(element).fontFamily : "sans-serif"}`;
  const key = `${font}|${text}`;
  if (!widths.has(key)) {
    measurer ??= document.createElement("canvas").getContext("2d");
    measurer.font = font;
    widths.set(key, measurer.measureText(text).width);
  }
  return widths.get(key);
}

// each name's row (0: the lowest), or null where it fits in none: names [{x, width}] by member, null for one not drawn
export function stagger(names, { rows = ROWS, gap = GAP } = {}) {
  const taken = Array.from({ length: rows }, () => []);
  const order = names.map((n, i) => (n ? i : -1)).filter((i) => i >= 0).sort((a, b) => names[a].x - names[b].x);
  const out = names.map(() => null);
  for (const i of order) {
    const { x, width } = names[i];
    const from = x - width / 2 - gap / 2;
    const to = x + width / 2 + gap / 2;
    const row = taken.findIndex((spans) => spans.every(([a, b]) => to <= a || from >= b));
    if (row < 0) continue;
    taken[row].push([from, to]);
    out[i] = row;
  }
  return out;
}

// the point a member's name stands at: above the middle of its bounds' top
const topOf = ({ min, max }) => [(min[0] + max[0]) / 2, max[1] + ABOVE, (min[2] + max[2]) / 2];

export default function LineupLabels({ lineup, panelOf, subscribe }) {
  const group = useRef(null);
  const [spots, setSpots] = useState([]);
  // the panel's width in CSS pixels, which keeps each name inside it
  const [across, setAcross] = useState(0);

  useEffect(() => {
    let frame = 0;
    const measure = () => {
      frame = 0;
      const panel = panelOf();
      setSpots(panel ? panel.project(lineup.members.map((m) => topOf(m.box))) : []);
      setAcross(group.current?.ownerSVGElement?.clientWidth ?? 0);
    };
    // one measure a display frame at most
    const ask = () => (frame ||= requestAnimationFrame(measure));
    ask();
    const stop = subscribe(ask);
    const observer = new ResizeObserver(ask);
    observer.observe(group.current.ownerSVGElement);
    return () => {
      stop();
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [lineup, panelOf, subscribe]);

  const words = lineup.members.map((m) => (m.out ? `${m.name} · ${m.out}` : m.name));
  const placed = lineup.members.map((m, i) => {
    if (!spots[i]?.visible) return null;
    const width = widthOf(words[i], group.current);
    const x = across > width + 2 * EDGE ? Math.min(Math.max(spots[i].x, width / 2 + EDGE), across - width / 2 - EDGE) : spots[i].x;
    return { x, width };
  });
  const rows = stagger(placed);
  return (
    <g ref={group} data-lineup data-capture>
      {lineup.members.map((m, i) => {
        const at = spots[i];
        if (!at?.visible || rows[i] === null) return null;
        return (
          <text
            key={m.id}
            data-lineup-label
            data-top={topOf(m.box).join(",")}
            data-place={JSON.stringify(m.placement)}
            data-row={rows[i]}
            x={placed[i].x}
            y={at.y - rows[i] * ROW}
            textAnchor="middle"
            paintOrder="stroke"
            strokeWidth={3}
            strokeLinejoin="round"
            className="fill-foreground stroke-background text-xs"
          >
            {words[i]}
          </text>
        );
      })}
    </g>
  );
}
