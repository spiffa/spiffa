// stand.js: the levels' order, the spec a panel's setStand takes, and the line under the canvas (ui-spec.md section 28)
import assert from "node:assert/strict";
import test from "node:test";
import { firstStand, orderLevels, standLine, standSpec } from "../src/viewer/stand.js";

const level = (role) => ({ role, url: `/api/blobs/${role}` });

test("the levels are the model, then its LOD files by falling triangle count, those not counted yet last", async () => {
  const counts = { "lod:mid": 60, "lod:far": 300, "lod:tiny": null };
  const ordered = await orderLevels(["lod:mid", "lod:tiny", "model", "lod:far"].map(level), async (role) => counts[role]);
  assert.deepEqual(
    ordered.levels.map((l) => l.role),
    ["model", "lod:far", "lod:mid", "lod:tiny"],
  );
  // a count that will not come (stats that failed: null) leaves the order complete
  assert.equal(ordered.complete, true);
});

test("an order with a count still to come (stats being made, a server out of reach) is not complete; a refusal is", async () => {
  const pending = await orderLevels(["model", "lod:2", "lod:1"].map(level), async (role) => (role === "lod:1" ? 900 : undefined));
  assert.deepEqual(
    pending.levels.map((l) => l.role),
    ["model", "lod:1", "lod:2"],
  );
  assert.equal(pending.complete, false);
  const unreachable = await orderLevels(["model", "lod:mid"].map(level), () => Promise.reject(Object.assign(new Error("no server"), { status: 502 })));
  assert.deepEqual(
    unreachable.levels.map((l) => l.role),
    ["model", "lod:mid"],
  );
  assert.equal(unreachable.complete, false);
  const dropped = await orderLevels(["model", "lod:mid"].map(level), () => Promise.reject(new TypeError("Failed to fetch")));
  assert.equal(dropped.complete, false);
  const refused = await orderLevels(["model", "lod:mid"].map(level), () => Promise.reject(Object.assign(new Error("no such file"), { status: 404 })));
  assert.equal(refused.complete, true);
});

test("a stand starts at 160 trees, seed 7, with wind, Mid 36 m and Far 70 m on, whatever levels there are", () => {
  assert.deepEqual(firstStand(["lod:mid", "lod:far"]), { count: 160, from: [36, 70], seed: 7, sway: true });
  assert.deepEqual(firstStand([]).from, []);
  // a single far level starts at Far's 70 m, a single mid at Mid's 36 m
  assert.deepEqual(firstStand(["lod:far"]).from, [70]);
  assert.deepEqual(firstStand(["lod:mid"]).from, [36]);
  // other levels by their place, each past the one before
  assert.deepEqual(firstStand(["lod:1", "lod:2", "lod:3"]).from, [36, 70, 104]);
  assert.deepEqual(firstStand(["lod:far", "lod:low"]).from, [70, 71]);
});

test("a level's registered from is its default, before the defaults by key", () => {
  assert.deepEqual(firstStand([{ role: "lod:far", from: 14 }]).from, [14]);
  assert.deepEqual(firstStand([{ role: "lod:mid" }, { role: "lod:far", from: 50 }]).from, [36, 50]);
  const levels = [{ role: "model" }, { role: "lod:far", from: 14 }];
  assert.deepEqual(standSpec({ count: 12, from: [], seed: 3, sway: false }, levels).from, [14]);
  assert.deepEqual(standSpec({ count: 12, from: [20], seed: 3, sway: false }, levels).from, [20]);
});

test("the spec has a from per level after the first, the stand's or the default, and Spiffa's heights and shadow reach", () => {
  const levels = ["model", "lod:mid", "lod:far"].map(level);
  assert.deepEqual(standSpec({ count: 12, from: [20], seed: 3, sway: false }, levels), {
    levels,
    from: [20, 70],
    count: 12,
    seed: 3,
    height: [6.2, 9.2],
    shadowReach: 50,
    sway: false,
  });
  // a far level alone defaults to Far's 70 m
  assert.deepEqual(standSpec({ count: 12, from: [], seed: 3, sway: false }, ["model", "lod:far"].map(level)).from, [70]);
});

test("the line under the canvas counts each level in view, then the triangles in thousands", () => {
  const info = {
    trees: 160,
    levels: [
      { role: "model", triangles: 5120, view: 42, shadow: 12 },
      { role: "lod:far", triangles: 1240, view: 88, shadow: 30 },
    ],
    viewTriangles: 324160,
    shadowTriangles: 96000,
    wind: true,
  };
  assert.equal(standLine(info), "160 trees · in view 42 × 5,120 + 88 × 1,240 = 324k triangles · shadow 96k");
  assert.equal(standLine({ ...info, trees: 12, viewTriangles: 480, shadowTriangles: 1_240_000 }).split(" = ")[1], "480 triangles · shadow 1.2M");
});
