// The turntable's orbit (src/viewer/turntable.js):
//   node --test page/tests/turntable.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { orbit } from "../src/viewer/turntable.js";

const near = (a, b, what) => a.forEach((v, i) => assert.ok(Math.abs(v - b[i]) < 1e-9, `${what}: ${a} is not ${b}`));

test("the camera turns about the vertical through its target, keeping its height and distance", () => {
  const camera = { position: [1, 2, 5], target: [1, 0.5, 1] };
  // a quarter turn by the right-hand rule about +Y takes the target's front (+Z) to its left (+X)
  const quarter = orbit(camera, 90);
  near(quarter.position, [5, 2, 1], "a quarter turn");
  near(quarter.target, camera.target, "the target");
  for (const degrees of [0.3, 20, 135, -50]) {
    const { position } = orbit(camera, degrees);
    assert.equal(position[1], 2);
    assert.ok(Math.abs(Math.hypot(position[0] - 1, position[2] - 1) - 4) < 1e-9, `${degrees}°: distance`);
  }
  near(orbit(orbit(camera, 20), -20).position, camera.position, "there and back");
});
