import { standLine } from "./stand.js";

// The line under the canvas while a stand is drawn (ui-spec.md section 28): what it costs, from its look's StandInfo
// (`info`), in one muted Geist Mono line: "160 trees · in view 42 × 5,120 + 88 × 1,240 = 324k triangles · shadow 96k"
export default function StandReadout({ info }) {
  return <p className="font-mono text-code text-muted tabular-nums">{standLine(info)}</p>;
}
