import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { pointAt } from "./drawlist.js";
import { projector } from "./Layers.jsx";
import { drape, pathOf, rectangle } from "./overlays.js";
import { turnOf } from "./style.js";

// A scene's notes drawn as shapes in a panel's pin layer (ui-spec.md section 20; Pins.jsx children, beside the layers):
// each span shown as a 6 px band along its path edge (both edges for both sides), each area as an outline with a
// light fill, in the open note's accent (a resolved note's muted while Notes shows it; an outdated one never shows,
// content.js pinPoint), the composer's among them; the span or area being made, to the pointer (its first click's distance along the path, its
// corners so far); and the prop selected in Look, its footprint dashed. Their numbered pins are Pins.jsx's own. Drawn
// again after each camera the panel drew and when its size changes.

// how far apart a span's points are along the path, in metres
const STEP = 2;
// a prop's box with no fit: a metre each side, standing on its place (pick.js)
const METRE = [0.5, 0.5, 0.5];
// a shape's stroke and fill by its note's state
const TONES = {
  open: { stroke: "stroke-accent", fill: "fill-accent/12" },
  resolved: { stroke: "stroke-muted", fill: "fill-muted/12" },
};
const toneOf = (pin) => TONES[pin.resolved ? "resolved" : "open"];

// the distances from `from` to `to`, STEP metres apart, both ends in
function distancesOf(from, to) {
  const out = [];
  for (let s = from; s < to; s += STEP) out.push(s);
  out.push(to);
  return out;
}

// a span's path edges, each its [x, z] corners: its side's edge, or both; none on a scene without a path
function spanEdges(dl, { from, to, side }) {
  if (!dl.path) return [];
  return (side === "both" ? ["left", "right"] : [side]).map((edge) =>
    distancesOf(from, to).map((along) => {
      const [x, , z] = pointAt(dl, along, edge, 0);
      return [x, z];
    }),
  );
}

// the anchor a note's pin shows on the panel of `source`: the composer's own; a note on the version the panel shows,
// its own; one carried from another version (media.js shownAs), where its placement on the version on screen puts it
// (placedAnchor, when it moved)
export function shownAnchor(pin, source) {
  if (pin.draft) return pin.anchor;
  const t = pin.thread;
  if (t.asset === source.asset && t.version === source.version) return t.anchor;
  return (t.placement === "moved" && t.placedAnchor) || t.anchor;
}

// noteShapes(dl, project, notes, source) → [{key, kind: "span" | "area", d, tone}]: the paths of the spans and areas of
// a panel's pins (Pins.jsx notes), through project(points) → [{x, y, front}] (Layers.jsx projector)
export function noteShapes(dl, project, notes, source) {
  const shapes = [];
  for (const pin of notes) {
    const a = shownAnchor(pin, source);
    const tone = toneOf(pin);
    if (a.shape === "span") {
      spanEdges(dl, a.span).forEach((corners, i) => shapes.push({ key: `${pin.id}:${i}`, kind: "span", d: pathOf(project(drape(dl, corners)), false), tone }));
    } else if (a.shape === "area") {
      shapes.push({ key: pin.id, kind: "area", d: pathOf(project(drape(dl, a.area, true)), true), tone });
    }
  }
  return shapes;
}

// a prop's footprint on the ground, its fit's (a metre's without), turned as it is drawn (by its kind's turn in the
// scene's style too)
function footprint(dl, p) {
  const half = p.fit ?? METRE;
  const yaw = (p.yaw ?? 0) + turnOf(dl, p.kind);
  return drape(dl, rectangle({ center: p.position, size: [2 * half[0], 2 * half[2]], yaw }), true);
}

// the span or area being made (scene-view.jsx progress) on this panel, to the spot under the pointer (`hover`, its
// panel's index and hit, scene-view.jsx), through `project`
function Progress({ drawList, progress, hover, index, project }) {
  const at = useSyncExternalStore(hover.subscribe, hover.get);
  const pointer = at?.index === index ? at.hit : null;
  if (progress.kind === "span") {
    const end = pointer?.path ? pointer.path.along : progress.along;
    if (Math.abs(end - progress.along) < 0.01) return null;
    const span = { from: Math.min(end, progress.along), to: Math.max(end, progress.along), side: progress.side };
    return spanEdges(drawList, span).map((corners, i) => (
      <path
        key={i}
        data-note-shape="span-draft"
        d={pathOf(project(drape(drawList, corners)), false)}
        fill="none"
        strokeWidth={6}
        strokeLinecap="round"
        strokeLinejoin="round"
        className="stroke-accent opacity-60"
      />
    ));
  }
  const corners = pointer ? [...progress.corners, [pointer.point[0], pointer.point[2]]] : progress.corners;
  return (
    <g data-note-shape="area-draft">
      {corners.length > 1 && <path d={pathOf(project(drape(drawList, corners)), false)} fill="none" strokeWidth={2} strokeLinejoin="round" className="stroke-accent" />}
      {progress.corners.map(([x, z], i) => {
        const [spot] = project(drape(drawList, [[x, z]]));
        return spot.front !== false && <circle key={i} cx={spot.x} cy={spot.y} r={i === 0 ? 5 : 3.5} className="fill-accent stroke-background" strokeWidth={1.5} />;
      })}
    </g>
  );
}

// The shapes over a panel of `drawList` (null while it has none in): its notes' (Pins.jsx notes, the panel showing
// `source`), the span or area being made on it (`progress`, with `hover`, the pointer's spot), and the prop selected in
// Look (`selected`, its id)
export default function SceneShapes({ drawList, notes, source, index, progress, hover, selected, panelOf, subscribe }) {
  const group = useRef(null);
  const [, setMoves] = useState(0);
  useEffect(() => {
    let frame = 0;
    const draw = () => {
      frame = 0;
      setMoves((n) => n + 1);
    };
    const ask = () => (frame ||= requestAnimationFrame(draw));
    const stop = subscribe(ask);
    const observer = new ResizeObserver(ask);
    observer.observe(group.current.ownerSVGElement);
    return () => {
      stop();
      observer.disconnect();
      cancelAnimationFrame(frame);
    };
  }, [subscribe]);
  const panel = drawList && panelOf();
  const project = panel && projector(panel);
  const prop = project && selected && drawList.props?.find((p) => p.id === selected);
  return (
    <g ref={group} data-note-shapes>
      {project &&
        noteShapes(drawList, project, notes, source).map((s) =>
          s.kind === "span" ? (
            <path
              key={s.key}
              data-note-shape="span"
              d={s.d}
              fill="none"
              strokeWidth={6}
              strokeLinecap="round"
              strokeLinejoin="round"
              className={s.tone.stroke}
            />
          ) : (
            <path key={s.key} data-note-shape="area" d={s.d} strokeWidth={2} strokeLinejoin="round" className={`${s.tone.stroke} ${s.tone.fill}`} />
          ),
        )}
      {prop && (
        <path
          data-selected-prop={prop.id}
          d={pathOf(project(footprint(drawList, prop)), true)}
          fill="none"
          strokeWidth={2}
          strokeDasharray="4 3"
          className="stroke-accent"
        />
      )}
      {project && progress && <Progress drawList={drawList} progress={progress} hover={hover} index={index} project={project} />}
    </g>
  );
}
