// Adjust's numbers. Every number is in the GLB's own glTF space (Y up; the model's x is the character's left, z its
// front); an anchor carries Blender's axes (Z up) too: a glTF point (x, y, z) is (x, −z, y)
// in Blender; a Blender point (x, y, z) is (x, z, −y) in glTF. Points and moves are [x, y, z] in metres, turns
// quaternions [x, y, z, w]; a part's change is a delta { t, q, s }: a move, a turn about its pivot and a size.

export const toBlender = ([x, y, z]) => [x, -z, y];

// a point less another, and two directions' dot product
export const minus = (a, b) => a.map((v, i) => v - b[i]);
export const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);

// A quaternion's axis maps like a point, so the turn is the same turn in either axes.
export const quatToBlender = ([x, y, z, w]) => [x, -z, y, w];

const degrees = (radians) => (radians * 180) / Math.PI;

// Below this cosine of Y, Blender takes Y as ±90° (its 16 FLT_EPSILON).
const GIMBAL = 16 * 2 ** -23;

// Blender's XYZ Euler angles in degrees of a quaternion in Blender's axes, read from its rotation matrix as Blender's
// to_euler('XYZ') reads them: X turns first, then Y, then Z, about the fixed axes, so typed into an object's XYZ
// Euler rotation they give the turn. (three's Euler 'XYZ' is the other order: Blender's ZYX.)
export function eulerXYZDeg([x, y, z, w]) {
  const m11 = 1 - 2 * (y * y + z * z), m21 = 2 * (x * y + w * z), m31 = 2 * (x * z - w * y);
  const m22 = 1 - 2 * (x * x + z * z), m23 = 2 * (y * z - w * x);
  const m32 = 2 * (y * z + w * x), m33 = 1 - 2 * (x * x + y * y);
  const cy = Math.hypot(m11, m21);
  // with Y at ±90°, X and Z turn about one axis: Blender reads all of it as X
  if (cy <= GIMBAL) return [Math.atan2(-m23, m22), Math.atan2(-m31, cy), 0].map(degrees);
  // of the turn's two readings Blender shows the one with the smaller angles
  const one = [Math.atan2(m32, m33), Math.atan2(-m31, cy), Math.atan2(m21, m11)];
  const other = [Math.atan2(-m32, -m33), Math.atan2(-m31, -cy), Math.atan2(-m21, -m11)];
  const size = (angles) => angles.reduce((sum, a) => sum + Math.abs(a), 0);
  return (size(one) > size(other) ? other : one).map(degrees);
}

// The partner's delta, mirrored across the body's middle plane (glTF x = 0): it moves the other way sideways and
// turns the mirrored way, at the same size.
export const mirror = ({ t: [tx, ty, tz], q: [x, y, z, w], ...rest }) => ({
  ...rest,
  t: [-tx, ty, tz],
  q: [x, -y, -z, w],
});

export const clampScale = (s) => Math.min(2, Math.max(0.5, s));

// A part's own axes: the principal axes of its points (arrays [x, y, z]), as unit vectors by falling spread. At most
// this many points, evenly spaced through the list, are read.
const MAX_SAMPLES = 4000;
// A part with fewer points than this, or whose points have no spread (their mean squared distance from their middle
// is at most a micrometre squared, or is not a number), has no axes of its own: pcaAxes gives null, and the caller
// turns the part in the body's axes.
const MIN_POINTS = 20, MIN_SPREAD = 1e-12;

export function pcaAxes(points) {
  if (points.length < MIN_POINTS) return null;
  const step = Math.ceil(points.length / MAX_SAMPLES), sample = [];
  for (let i = 0; i < points.length; i += step) sample.push(points[i]);
  const centre = [0, 0, 0];
  for (const p of sample) for (let i = 0; i < 3; i++) centre[i] += p[i] / sample.length;
  const covariance = [[0, 0, 0], [0, 0, 0], [0, 0, 0]];
  for (const p of sample) {
    const d = [p[0] - centre[0], p[1] - centre[1], p[2] - centre[2]];
    for (let i = 0; i < 3; i++) for (let j = 0; j < 3; j++) covariance[i][j] += d[i] * d[j];
  }
  const spread = (covariance[0][0] + covariance[1][1] + covariance[2][2]) / sample.length;
  return spread > MIN_SPREAD ? eigenvectors(covariance) : null;
}

// The eigenvectors of a symmetric 3 × 3 matrix by Jacobi rotations, each zeroing the largest element off the
// diagonal, as unit vectors by falling eigenvalue.
function eigenvectors(matrix) {
  const a = matrix.map((row) => [...row]), v = [[1, 0, 0], [0, 1, 0], [0, 0, 1]];
  for (let rotation = 0; rotation < 50; rotation++) {
    let [p, q] = [0, 1];
    if (Math.abs(a[0][2]) > Math.abs(a[p][q])) [p, q] = [0, 2];
    if (Math.abs(a[1][2]) > Math.abs(a[p][q])) [p, q] = [1, 2];
    if (Math.abs(a[p][q]) <= 1e-12 * (Math.abs(a[0][0]) + Math.abs(a[1][1]) + Math.abs(a[2][2]))) break;
    const angle = 0.5 * Math.atan2(2 * a[p][q], a[q][q] - a[p][p]), c = Math.cos(angle), s = Math.sin(angle);
    for (const m of [a, v]) {
      for (let k = 0; k < 3; k++) [m[k][p], m[k][q]] = [c * m[k][p] - s * m[k][q], s * m[k][p] + c * m[k][q]];
    }
    for (let k = 0; k < 3; k++) [a[p][k], a[q][k]] = [c * a[p][k] - s * a[q][k], s * a[p][k] + c * a[q][k]];
  }
  return [0, 1, 2].sort((i, j) => a[j][j] - a[i][i]).map((i) => [v[0][i], v[1][i], v[2][i]]);
}

// rounded as an Adjust anchor's fields are
const rounded = (digits) => (v) => +v.toFixed(digits);
const r2 = rounded(2), r4 = rounded(4), r6 = rounded(6);

// A part's fields in an Adjust anchor, in their order: its pivot from the parts file and its delta, in
// glTF's and Blender's axes.
export function placementOf(part, { t, q, s }) {
  const qBlender = quatToBlender(q);
  return {
    pivot_gltf: part.pivot.map(r4),
    pivot_blender: toBlender(part.pivot).map(r4),
    t_gltf: t.map(r4),
    t_blender: toBlender(t).map(r4),
    q_gltf: q.map(r6),
    q_blender: qBlender.map(r6),
    euler_blender_deg: eulerXYZDeg(qBlender).map(r2),
    scale: r4(s),
  };
}

// The readout's move in centimetres: forward, up and to the character's left.
export const readoutCm = ([x, y, z]) => ({ forward: z * 100, up: y * 100, left: x * 100 });
