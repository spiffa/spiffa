// Size (ui-spec.md section 26): a model drawn at another size than published, as part of Spiffa's display transform
// (the placement a panel's setModels takes; hits stay in the GLB's own space), and where the 1.8 m figure stands beside
// what a panel draws. No React and no three.

// the heights Size fits a model to, in metres: a 1.668 m figure (fit=figure) or 1 m (fit=unit)
export const FIT_HEIGHTS = { figure: 1.668, unit: 1 };
// the gap between the bounds' right side and the figure, in metres
const FIGURE_GAP = 0.4;

// fitTransform(bounds, fit) → {scale, position}: the placement that makes bounds ({min, max}, the model's own) `fit`'s
// height, centred on x and z, its lowest point at y 0; null for bounds with no height (or none)
export function fitTransform(bounds, fit) {
  const height = bounds ? bounds.max[1] - bounds.min[1] : 0;
  if (!(height > 0) || !FIT_HEIGHTS[fit]) return null;
  const scale = FIT_HEIGHTS[fit] / height;
  const centre = (axis) => (bounds.min[axis] + bounds.max[axis]) / 2;
  // + 0 writes −0 as 0
  return { scale, position: [-centre(0) * scale + 0, -bounds.min[1] * scale + 0, -centre(2) * scale + 0] };
}

// where the figure stands beside bounds ({min, max}, as drawn): right of them, on the ground
export const figureAt = (bounds) => [bounds.max[0] + FIGURE_GAP, 0, 0];
