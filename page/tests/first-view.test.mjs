// The first view (ui-spec.md section 18), one source for the panel's first frame and the viewer's camera rig
// (src/render/draw.js firstView): 3/4 front-left, 35° round and 10° up, fitted to the bounds with a 1.15 margin:
//   node --test page/tests/first-view.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { FOV, firstView } from "../src/render/draw.js";

const deg = Math.PI / 180;
const near = (actual, expected, what, eps = 1e-9) => assert.ok(Math.abs(actual - expected) <= eps, `${what}: ${actual} is not ${expected}`);
// the way from the target to the camera: its length, and its angles round from the front (+Z) towards +X and up
const way = ({ position, target }) => {
  const [x, y, z] = position.map((v, i) => v - target[i]);
  const distance = Math.hypot(x, y, z);
  return { distance, azimuth: Math.atan2(x, z) / deg, elevation: Math.asin(y / distance) / deg };
};
// the distance that shows a sphere of this radius whole, with the margin, in a view of this aspect
const fitted = (radius, aspect) => {
  const vertical = (28 / 2) * deg;
  return (radius / Math.sin(Math.min(vertical, Math.atan(Math.tan(vertical) * aspect)))) * 1.15;
};

test("the first view looks at the bounds' centre from 35° round towards +X and 10° up, with fov 28", () => {
  const view = firstView({ min: [-1, 0, -0.5], max: [3, 2, 0.5] }, 16 / 9);
  assert.equal(FOV, 28);
  assert.equal(view.fov, 28);
  assert.deepEqual(view.target, [1, 1, 0]);
  const { azimuth, elevation } = way(view);
  near(azimuth, 35, "azimuth");
  near(elevation, 10, "elevation");
});

test("the bounds' sphere fits the narrower of the view's height and width, with a 1.15 margin", () => {
  const bounds = { min: [0, 0, 0], max: [2, 2, 1] };
  // its radius: half the box's diagonal, 1.5
  near(way(firstView(bounds, 16 / 9)).distance, fitted(1.5, 16 / 9), "a wide view: by its height");
  near(way(firstView(bounds, 1)).distance, fitted(1.5, 1), "a square view: by its height");
  near(way(firstView(bounds, 0.5)).distance, fitted(1.5, 0.5), "a tall view: by its width");
  assert.ok(way(firstView(bounds, 0.5)).distance > way(firstView(bounds, 1)).distance);
});

test("nothing to bound, or a box of no size, is fitted as a metre round its centre", () => {
  for (const [bounds, centre] of [
    [null, [0, 0, 0]],
    [{ min: [0, 0, 0], max: [0, 0, 0] }, [0, 0, 0]],
    [{ min: [1, 2, 3], max: [1, 2, 3] }, [1, 2, 3]],
  ]) {
    const view = firstView(bounds, 4 / 3);
    assert.deepEqual(view.target, centre);
    near(way(view).distance, fitted(1, 4 / 3), `${JSON.stringify(bounds)}: distance`);
    near(way(view).elevation, 10, `${JSON.stringify(bounds)}: elevation`);
  }
});
