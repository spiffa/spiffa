// A freehand mark's outline on the notes layer: perfect-freehand's stroke around the points drawn, as an SVG
// path to fill, with the path its README gives (quadratic curves through the outline's midpoints).
import { getStroke } from "perfect-freehand";

// a pen 6 px wide that thins a little with speed
const PEN = { size: 6, thinning: 0.5, smoothing: 0.5, streamline: 0.5 };

const mid = (a, b) => ((a + b) / 2).toFixed(2);

// freehandPath(points): the closed outline of a stroke through points [[x, y], …] in screen pixels; "" for none
export function freehandPath(points) {
  const outline = getStroke(points, PEN);
  if (outline.length < 4) return "";
  const [a, b, c] = outline;
  let d = `M${a[0].toFixed(2)},${a[1].toFixed(2)} Q${b[0].toFixed(2)},${b[1].toFixed(2)} ${mid(b[0], c[0])},${mid(b[1], c[1])} T`;
  for (let i = 2; i < outline.length - 1; i++) d += `${mid(outline[i][0], outline[i + 1][0])},${mid(outline[i][1], outline[i + 1][1])} `;
  return `${d}Z`;
}
