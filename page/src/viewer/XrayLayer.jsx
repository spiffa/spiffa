import { useEffect, useRef, useState } from "react";
import { skeletonOf } from "./xray.js";

// The Rig X-ray over a panel (ui-spec.md section 26), in its pin layer's SVG (Pins.jsx children), over every look and
// override view: each bone a 2 px line, each joint a 5 px dot, the left side danger, the right accent, the centre
// warning; within 8 px of the pointer a joint's name, 12 px foreground words with a 3 px background halo. The skeleton
// is the panel's model's in Spiffa's original graph (xray.js skeletonOf), placed where the panel's camera puts it
// (panel.project), measured again after each camera and each pose the panel drew (subscribe) and when its size changes.
// Its group is one that captures carry (data-capture; notes/compose.js composeSvg).
//   panelOf(): the panel, null while there is none; subscribe(fn): fn after each camera or pose a panel drew, answers
//   the call that stops it

// the strokes and fills of a joint's side, and how near the pointer names a joint, in CSS pixels
const STROKE = { L: "stroke-danger", R: "stroke-accent", C: "stroke-warning" };
const FILL = { L: "fill-danger", R: "fill-accent", C: "fill-warning" };
const NEAR = 8;

const minus = (a, b) => a.map((v, i) => v - b[i]);
const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);

// the panel's skeleton on its screen: its joints, each with {x, y, front} (front: before the camera, which an
// orthographic one sees all of), and its bones; null for a model with none
function measured(panel) {
  const skeleton = skeletonOf(panel.objects().roots[0]);
  if (!skeleton) return null;
  const { position, target, projection } = panel.getCamera();
  const way = minus(target, position);
  const at = panel.project(skeleton.joints.map((j) => j.world));
  const joints = skeleton.joints.map((j, i) => ({ ...j, x: at[i].x, y: at[i].y, front: projection === "orthographic" || dot(minus(j.world, position), way) > 0 }));
  return { joints, bones: skeleton.bones };
}

export default function XrayLayer({ panelOf, subscribe }) {
  const group = useRef(null);
  const [drawn, setDrawn] = useState(null);
  const drawnRef = useRef(null);
  drawnRef.current = drawn;
  // the index of the joint the pointer is near, null for none
  const [near, setNear] = useState(null);

  useEffect(() => {
    let frame = 0;
    const measure = () => {
      frame = 0;
      const panel = panelOf();
      setDrawn(panel ? measured(panel) : null);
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
  }, [panelOf, subscribe]);

  // the pointer anywhere on the page: the nearest joint before the camera within NEAR of it on this layer
  useEffect(() => {
    const onMove = (e) => {
      const layer = group.current?.ownerSVGElement.getBoundingClientRect();
      const [x, y] = layer ? [e.clientX - layer.left, e.clientY - layer.top] : [];
      let nearest = null;
      let distance = NEAR;
      drawnRef.current?.joints.forEach((j, i) => {
        const d = Math.hypot(j.x - x, j.y - y);
        if (j.front && d <= distance) [nearest, distance] = [i, d];
      });
      setNear(nearest);
    };
    window.addEventListener("pointermove", onMove);
    return () => window.removeEventListener("pointermove", onMove);
  }, []);

  const joints = drawn?.joints ?? [];
  const named = near !== null ? joints[near] : null;
  return (
    <g ref={group} data-xray data-capture>
      {drawn?.bones.map(([from, to]) => {
        const [a, b] = [joints[from], joints[to]];
        if (!a.front || !b.front) return null;
        return <line key={`${from}-${to}`} data-bone x1={a.x} y1={a.y} x2={b.x} y2={b.y} strokeWidth={2} strokeLinecap="round" className={STROKE[b.side]} />;
      })}
      {joints.map(
        (j, i) =>
          j.front && <circle key={i} data-joint={j.name} cx={j.x} cy={j.y} r={1.5} strokeWidth={2} className={`${STROKE[j.side]} ${FILL[j.side]}`} />,
      )}
      {named?.front && (
        <text
          data-joint-label
          x={named.x}
          y={named.y}
          dy={-8}
          textAnchor="middle"
          paintOrder="stroke"
          strokeWidth={3}
          strokeLinejoin="round"
          className="fill-foreground stroke-background text-xs"
        >
          {named.name}
        </text>
      )}
    </g>
  );
}
