// Adjust's numbers (ui-spec.md, Adjust): glTF and Blender axes, mirroring, size, a part's own axes and the fields
// an Adjust anchor carries per part, with the page's own math:
//   node --test page/tests/adjust-math.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import {
  clampScale,
  eulerXYZDeg,
  mirror,
  pcaAxes,
  placementOf,
  quatToBlender,
  readoutCm,
  toBlender,
} from "../src/viewer/adjust/math.js";

const closeTo = (actual, expected, eps = 1e-9) => {
  assert.equal(actual.length, expected.length, `${actual} is not ${expected}`);
  actual.forEach((v, i) => assert.ok(Math.abs(v - expected[i]) <= eps, `${actual} is not ${expected}`));
};
const deg = Math.PI / 180;
const dot = (a, b) => a[0] * b[0] + a[1] * b[1] + a[2] * b[2];
const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
// the turn by angle about a unit axis, as a quaternion [x, y, z, w]
const turn = (axis, angle) => [...axis.map((v) => v * Math.sin(angle / 2)), Math.cos(angle / 2)];
// a then b, as one quaternion (b turns first, as three's multiply)
const times = ([ax, ay, az, aw], [bx, by, bz, bw]) => [
  aw * bx + ax * bw + ay * bz - az * by,
  aw * by - ax * bz + ay * bw + az * bx,
  aw * bz + ax * by - ay * bx + az * bw,
  aw * bw - ax * bx - ay * by - az * bz,
];
// Blender's XYZ Euler turn, in degrees, as a quaternion: X first, then Y, then Z, about the fixed axes
const blenderXYZ = ([ex, ey, ez]) =>
  times(times(turn([0, 0, 1], ez * deg), turn([0, 1, 0], ey * deg)), turn([1, 0, 0], ex * deg));
// a point turned by a unit quaternion
const rotate = ([x, y, z, w], p) => {
  const u = [x, y, z], t = cross(u, p).map((v) => 2 * v), ut = cross(u, t);
  return [0, 1, 2].map((i) => p[i] + w * t[i] + ut[i]);
};
// the points of a w × h × d grid filling a box of those sizes centred on the origin, n points along each side
const boxGrid = ([w, h, d], n = 5) => {
  const points = [], at = (size, i) => size * (i / (n - 1) - 0.5);
  for (let i = 0; i < n; i++) {
    for (let j = 0; j < n; j++) for (let k = 0; k < n; k++) points.push([at(w, i), at(h, j), at(d, k)]);
  }
  return points;
};
// count points spread at random through a w × h × d box centred on the origin, from a fixed seed
const randomBox = ([w, h, d], count) => {
  let seed = 7;
  const random = () => (seed = (seed * 16807) % 2147483647) / 2147483647 - 0.5;
  return Array.from({ length: count }, () => [w * random(), h * random(), d * random()]);
};
// Blender 5.2's own XYZ angles of turns in its axes, shared with the Go twin in internal/parts
const blender = JSON.parse(readFileSync(new URL("../../testdata/adjust/euler-blender.json", import.meta.url), "utf8"));

test("a point in glTF's axes (Y up) is (x, −z, y) in Blender's (Z up)", () => {
  assert.deepEqual(toBlender([1, 2, 3]), [1, -3, 2]);
});

test("a quaternion's axis maps like a point, so a turn moves a point to the same place in either axes", () => {
  assert.deepEqual(quatToBlender([0.1, 0.2, 0.3, 0.9]), [0.1, -0.3, 0.2, 0.9]);
  const q = turn([1, 2, 3].map((v) => v / Math.sqrt(14)), 40 * deg), p = [0.3, -0.2, 0.5];
  closeTo(toBlender(rotate(q, p)), rotate(quatToBlender(q), toBlender(p)));
});

test("Blender's XYZ angles in degrees: a 90° turn about Blender Z, which is glTF's up", () => {
  closeTo(eulerXYZDeg(turn([0, 0, 1], 90 * deg)), [0, 0, 90]);
  closeTo(eulerXYZDeg(quatToBlender(turn([0, 1, 0], 90 * deg))), [0, 0, 90]);
});

test("Blender's XYZ angles read back the X, Y and Z of Blender's XYZ Euler turn", () => {
  closeTo(eulerXYZDeg(blenderXYZ([30, 20, 10])), [30, 20, 10]);
});

test("Blender's XYZ angles are what Blender 5.2's to_euler('XYZ') reads, gimbal and two readings included", () => {
  assert.ok(blender.tolerance > 0 && blender.cases.some((c) => c.case.startsWith("gimbal")), "euler-blender.json");
  for (const { case: name, q_blender: q, euler_blender_deg: angles } of blender.cases) {
    const got = eulerXYZDeg(q);
    assert.ok(
      got.every((v, i) => Math.abs(v - angles[i]) <= blender.tolerance),
      `${name}: ${got} is not Blender's ${angles}`,
    );
  }
});

test("the mirrored partner moves the other way sideways and turns the mirrored way, at the same size", () => {
  assert.deepEqual(mirror({ t: [0.01, 0.02, 0.03], q: [0.1, 0.2, 0.3, 0.9], s: 1.25 }), {
    t: [-0.01, 0.02, 0.03],
    q: [0.1, -0.2, -0.3, 0.9],
    s: 1.25,
  });
  // across the body's middle plane (glTF x = 0): the partner's turn of a mirrored point mirrors the turned point
  const flip = ([x, y, z]) => [-x, y, z], p = [0.1, 0.4, -0.2];
  const q = turn([2, -1, 3].map((v) => v / Math.sqrt(14)), 25 * deg);
  closeTo(rotate(mirror({ t: [0, 0, 0], q }).q, flip(p)), flip(rotate(q, p)));
});

test("a size stays from 0.5 to 2", () => {
  assert.equal(clampScale(0.4), 0.5);
  assert.equal(clampScale(3), 2);
  assert.equal(clampScale(1.25), 1.25);
});

test("a part's own axes by falling spread: a 4 × 1 × 1 box's first axis is along X", () => {
  const [first] = pcaAxes(boxGrid([4, 1, 1]));
  closeTo([Math.abs(dot(first, [1, 0, 0]))], [1]);
});

test("a part's own axes follow a turned box away from the origin: long, middle and short side", () => {
  const q = turn([0, 1, 0], 30 * deg), place = (p) => rotate(q, p).map((v, i) => v + [0.5, 1, -2][i]);
  const axes = pcaAxes(boxGrid([4, 2, 1]).map(place));
  [[1, 0, 0], [0, 1, 0], [0, 0, 1]].forEach((side, i) => closeTo([Math.abs(dot(axes[i], rotate(q, side)))], [1]));
  axes.forEach((axis) => closeTo([dot(axis, axis)], [1]));
});

test("a part's own axes read at most 4,000 of its points", () => {
  // 99,999 points (a count 4,000 does not divide) spread through a turned 4 × 2 × 1 box
  const q = turn([0, 0, 1], 20 * deg), cloud = randomBox([4, 2, 1], 99_999).map((p) => rotate(q, p));
  let read = 0;
  const counted = new Proxy(cloud, {
    get: (target, key) => {
      if (typeof key === "string" && /^\d+$/.test(key)) read++;
      return target[key];
    },
  });
  const [first] = pcaAxes(counted);
  assert.ok(read <= 4000, `read ${read} points`);
  assert.ok(Math.abs(dot(first, rotate(q, [1, 0, 0]))) > 0.999, `first axis ${first}`);
});

test("a part with fewer than 20 points has no axes of its own, so the caller uses the body's", () => {
  const points = randomBox([4, 2, 1], 20);
  assert.equal(pcaAxes(points.slice(0, 19)), null);
  assert.equal(pcaAxes(points).length, 3);
});

test("a part whose points have no spread has no axes of its own, so the caller uses the body's", () => {
  // every point at one spot
  assert.equal(pcaAxes(Array.from({ length: 100 }, () => [0.3, 1.2, -0.4])), null);
  // all within a micrometre of their middle
  assert.equal(pcaAxes(randomBox([1e-6, 1e-6, 1e-6], 100).map((p) => p.map((v, i) => v + [0.3, 1.2, -0.4][i]))), null);
  // a point that is not a number
  assert.equal(pcaAxes([...randomBox([4, 2, 1], 99), [NaN, 0, 0]]), null);
  // a 4 × 2 × 1 mm part still has its own
  const [first] = pcaAxes(randomBox([0.004, 0.002, 0.001], 100));
  assert.ok(Math.abs(dot(first, [1, 0, 0])) > 0.99, `first axis ${first}`);
});

test("a part's anchor fields are in glTF and Blender axes, rounded as an Adjust anchor's are", () => {
  const part = { name: "shoe_R", nodes: ["shoe_R"], pivot: [-0.09, 0.05, 0.02], axes: "pca", mirror: "shoe_L" };
  const placement = placementOf(part, { t: [0, 0.01, 0.0031234], q: turn([0, 1, 0], 12 * deg), s: 1.23456 });
  assert.deepEqual(Object.keys(placement), [
    "pivot_gltf",
    "pivot_blender",
    "t_gltf",
    "t_blender",
    "q_gltf",
    "q_blender",
    "euler_blender_deg",
    "scale",
  ]);
  assert.deepEqual(placement, {
    pivot_gltf: [-0.09, 0.05, 0.02],
    pivot_blender: [-0.09, -0.02, 0.05],
    t_gltf: [0, 0.01, 0.0031],
    t_blender: [0, -0.0031, 0.01],
    q_gltf: [0, 0.104528, 0, 0.994522],
    q_blender: [0, 0, 0.104528, 0.994522],
    euler_blender_deg: [0, 0, 12],
    scale: 1.2346,
  });
});

test("the readout is centimetres forward (glTF z), up (glTF y) and to the left (glTF x)", () => {
  const { forward, up, left } = readoutCm([-0.004, 0.0005, 0.012]);
  closeTo([forward, up, left], [1.2, 0.05, -0.4]);
});
