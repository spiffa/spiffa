// A lineup's members and their places in one panel (src/viewer/lineup.js; ui-spec.md section 28):
//   node --test page/tests/lineup.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import {
  decodeLine,
  encodeLine,
  fourSides,
  memberId,
  memberName,
  membersIn,
  parseLineup,
  placedBounds,
  placements,
  placePoint,
  rowView,
  withMember,
} from "../src/viewer/lineup.js";

// a box 1 m on each side standing on the ground at its origin, as a model file's bounds give it
const BOX = { min: [-0.5, 0, -0.5], max: [0.5, 1, 0.5] };
const close = (a, b) => a.every((v, i) => Math.abs(v - b[i]) < 1e-9);

test("parseLineup reads a lineup file's layout and members, the role defaulting to model", () => {
  const text = JSON.stringify({ spiffaLineup: 1, layout: "row", members: [{ asset: "a", version: 2 }, { asset: "b", version: 1, role: "lod:far", label: "B" }] });
  assert.deepEqual(parseLineup(text), {
    layout: "row",
    members: [
      { asset: "a", version: 2, role: "model" },
      { asset: "b", version: 1, role: "lod:far", label: "B" },
    ],
  });
  assert.throws(() => parseLineup('{"spiffaLineup": 2, "layout": "row", "members": [{"asset": "a", "version": 1}]}'), /not a lineup file/);
  assert.throws(() => parseLineup('{"spiffaLineup": 1, "layout": "row", "members": []}'), /not a lineup file/);
});

test("a row: three 1 m boxes side by side 0.3 m apart, centred on 0, feet on the ground", () => {
  const members = ["a", "b", "c"].map((asset) => ({ asset, version: 1 }));
  const placed = placements({ layout: "row", members }, [BOX, BOX, BOX]);
  assert.deepEqual(
    placed.map((p) => p.position.map((v) => Math.round(v * 1000) / 1000)),
    [
      [-1.3, 0, 0],
      [0, 0, 0],
      [1.3, 0, 0],
    ],
  );
  assert.deepEqual(
    placed.map(({ yaw, scale }) => [yaw, scale]),
    [
      [0, 1],
      [0, 1],
      [0, 1],
    ],
  );
});

test("a row keeps each member's turn and size, measured as placed, and lifts a model whose feet are below 0", () => {
  const low = { min: [-1, -0.25, -0.25], max: [1, 0.75, 0.25] };
  const members = [
    { asset: "a", version: 1, yaw: 90 },
    { asset: "b", version: 1, scale: 2 },
  ];
  const placed = placements({ layout: "row", members }, [low, BOX]);
  // turned 90°, the first is 0.5 m wide along x; the second, twice its size, 2 m: 2.8 m with the gap, from −1.4
  assert.ok(close(placed[0].position, [-1.15, 0.25, 0]), JSON.stringify(placed[0]));
  assert.ok(close(placed[1].position, [0.4, 0, 0]), JSON.stringify(placed[1]));
  assert.deepEqual([placed[0].yaw, placed[1].scale], [90, 2]);
  const bounds = placedBounds(low, placed[0]);
  assert.ok(close(bounds.min, [-1.4, 0, -1]) && close(bounds.max, [-0.9, 1, 1]), JSON.stringify(bounds));
});

test("given keeps the file's places; a member with no bounds takes a 1 m place in a row", () => {
  const members = [
    { asset: "a", version: 1, position: [3, 0, -2], yaw: 45 },
    { asset: "b", version: 1, position: [0, 1, 0], scale: 0.5 },
  ];
  assert.deepEqual(placements({ layout: "given", members }, [BOX, null]), [
    { position: [3, 0, -2], yaw: 45, scale: 1 },
    { position: [0, 1, 0], yaw: 0, scale: 0.5 },
  ]);
  const row = placements({ layout: "row", members: [{ asset: "a", version: 1 }, { asset: "b", version: 1 }] }, [BOX, null]);
  assert.ok(close(row[0].position, [-0.65, 0, 0]) && close(row[1].position, [0.65, 0, 0]), JSON.stringify(row));
});

test("encodeLine and decodeLine round-trip members, and a value that is no line reads as none", () => {
  const line = [
    { asset: "chair-03", version: 12, label: "Fän ö" },
    { asset: "prop/x", version: 1, role: "lod:far", yaw: -90, scale: 0.5, position: [1, 0, 2] },
  ];
  const encoded = encodeLine(line);
  assert.match(encoded, /^[A-Za-z0-9_-]+$/);
  assert.deepEqual(decodeLine(encoded), line);
  for (const bad of ["", "e30", "not base64!", encodeLine([]), encodeLine([{ asset: "a" }])]) assert.equal(decodeLine(bad), null, bad);
  assert.equal(decodeLine(encodeLine(Array.from({ length: 17 }, () => ({ asset: "a", version: 1 })))), null);
});

test("Four sides gives four members of the version, turned 0, 90, 180 and −90, each with an id of its own", () => {
  const sides = fourSides({ asset: "chair-03", version: 12, role: "model" });
  assert.deepEqual(
    sides.map((m) => m.yaw),
    [0, 90, 180, -90],
  );
  const ids = sides.map(memberId);
  assert.deepEqual(ids, ["0:chair-03@12:model", "1:chair-03@12:model", "2:chair-03@12:model", "3:chair-03@12:model"]);
  assert.equal(new Set(ids).size, 4);
});

test("a member's name, and a member added at the row's end", () => {
  assert.equal(memberName({ asset: "chair-03", version: 12 }), "chair-03 v12");
  assert.equal(memberName({ asset: "chair-03", version: 12, label: "Tall one" }), "Tall one");
  const line = withMember([{ asset: "a", version: 1 }], { asset: "a", version: 1 });
  assert.deepEqual(line.map(memberId), ["0:a@1:model", "1:a@1:model"]);
  assert.equal(withMember(Array.from({ length: 16 }, () => ({ asset: "a", version: 1 })), { asset: "b", version: 1 }).length, 16);
});

test("a point of a member's own model, where its placement puts it", () => {
  assert.ok(close(placePoint([1, 2, 0], { position: [10, 0, 0], yaw: 90, scale: 2 }), [10, 4, -2]));
});

// where a camera {position, target, fov} puts a world point in a view of `aspect`: [x, y] in −1…1 of the view's half width
// and half height
function ndc({ position, target, fov }, aspect, point) {
  const sub = (a, b) => a.map((v, i) => v - b[i]);
  const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);
  const norm = (a) => a.map((v) => v / Math.hypot(...a));
  const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
  const forward = norm(sub(target, position));
  const right = norm(cross(forward, [0, 1, 0]));
  const up = cross(right, forward);
  const rel = sub(point, position);
  const depth = dot(rel, forward);
  const tanV = Math.tan((fov * Math.PI) / 360);
  return [dot(rel, right) / (depth * tanV * aspect), dot(rel, up) / (depth * tanV)];
}
// how much of the view's width and height a box's corners span from that camera
function extent(view, aspect, { min, max }) {
  const corners = [];
  for (const x of [min[0], max[0]]) for (const y of [min[1], max[1]]) for (const z of [min[2], max[2]]) corners.push(ndc(view, aspect, [x, y, z]));
  const span = (axis) => (Math.max(...corners.map((c) => c[axis])) - Math.min(...corners.map((c) => c[axis]))) / 2;
  // the corner farthest from the view's centre, in half widths or half heights
  const reach = Math.max(...corners.map(([x, y]) => Math.max(Math.abs(x), Math.abs(y))));
  return { width: span(0), height: span(1), reach };
}

test("a lineup's first view: from the front, 10° above its centre, the row filling about 85–88 % of the view's width or height, whichever binds, for any aspect", () => {
  const rows = {
    "eight figures": { min: [-4.6, 0, -0.3], max: [4.6, 1.8, 0.3] },
    "five cars": { min: [-5.4, 0, -2.1], max: [5.4, 1.4, 2.1] },
    "a tall narrow row": { min: [-0.5, 0, 0], max: [0.5, 4, 0] },
    "four sides of a chair": { min: [-2.2, 0, -0.5], max: [2.2, 1, 0.5] },
  };
  for (const [name, bounds] of Object.entries(rows))
    for (const aspect of [0.46, 0.75, 1, 1.6, 2.4]) {
      const view = rowView(bounds, aspect);
      const centre = bounds.min.map((v, i) => (v + bounds.max[i]) / 2);
      assert.ok(close(view.target, centre), `${name} at ${aspect}: the target ${view.target}`);
      assert.equal(view.fov, 28);
      const way = view.position.map((v, i) => v - view.target[i]);
      assert.ok(Math.abs(way[0]) < 1e-9 && Math.abs(Math.atan2(way[1], way[2]) - Math.PI / 18) < 1e-9, `${name} at ${aspect}: not from the front, 10° above`);
      // the binding corner at 88 % of the half width or height; the row's span, its near corners larger than its far ones
      // and its top and bottom at other depths, 83–88 %
      const { width, height, reach } = extent(view, aspect, bounds);
      const fill = Math.max(width, height);
      assert.ok(Math.abs(reach - 0.88) < 1e-9 && fill >= 0.83 && fill <= 0.88 + 1e-9, `${name} at ${aspect}: reaches ${reach.toFixed(3)}, fills ${width.toFixed(3)} of the width, ${height.toFixed(3)} of the height`);
    }
});

test("a lineup file's members are its asset's project's: a lineup named <project>:<slug> names them so too", () => {
  const lineup = { layout: "row", members: [{ asset: "chair", version: 2, role: "model" }] };
  assert.equal(membersIn(lineup, "line"), lineup);
  assert.deepEqual(membersIn(lineup, "harbor:line").members, [{ asset: "harbor:chair", version: 2, role: "model" }]);
  assert.deepEqual(membersIn(lineup, "-:line").members, [{ asset: "-:chair", version: 2, role: "model" }]);
  assert.equal(memberName({ asset: "harbor:chair", version: 2 }), "chair (harbor) v2");
});
