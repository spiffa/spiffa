// How the asset list groups and filters its rows by category (src/categories.js, ui-spec.md section 37):
//   node --test page/tests/categories.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { categoryOptions, groupRows, inCategory } from "../src/categories.js";

test("a chosen category keeps itself and the categories under it, not one that only starts with its letters", () => {
  assert.equal(inCategory({ category: "environment" }, "environment"), true);
  assert.equal(inCategory({ category: "environment/trees" }, "environment"), true);
  assert.equal(inCategory({ category: "environmental" }, "environment"), false);
  assert.equal(inCategory({ category: "environment" }, "environment/trees"), false);
  assert.equal(inCategory({}, "environment"), false);
  assert.equal(inCategory({ category: "characters/heroes" }, ""), true);
  assert.equal(inCategory({}, ""), true);
});

test("the options are every category and each path above one, sorted, a level deeper per segment", () => {
  const rows = [{ category: "environment/trees" }, { category: "environment/props" }, { category: "characters/heroes" }, {}, { category: "environment/trees" }];
  assert.deepEqual(categoryOptions(rows), [
    { id: "characters", label: "characters", depth: 0 },
    { id: "characters/heroes", label: "heroes", depth: 1 },
    { id: "environment", label: "environment", depth: 0 },
    { id: "environment/props", label: "props", depth: 1 },
    { id: "environment/trees", label: "trees", depth: 1 },
  ]);
  assert.deepEqual(categoryOptions([{}, { slug: "rock" }]), []);
  // a path comes right before those under it, though "-" sorts before "/"
  assert.deepEqual(
    categoryOptions([{ category: "environment-sounds" }, { category: "environment/trees" }]).map((o) => o.id),
    ["environment", "environment/trees", "environment-sounds"],
  );
});

test("the rows group by category path, sorted, No category last, each group's rows in the list's order", () => {
  const rows = [
    { slug: "rock" },
    { slug: "tree", category: "environment/trees" },
    { slug: "char-06", category: "characters/heroes" },
    { slug: "lamp", category: "environment/props" },
    { slug: "char-06/head", category: "characters/heroes" },
    { slug: "stone", category: "" },
  ];
  assert.deepEqual(groupRows(rows), [
    { key: "characters/heroes", label: "characters / heroes", rows: [rows[2], rows[4]] },
    { key: "environment/props", label: "environment / props", rows: [rows[3]] },
    { key: "environment/trees", label: "environment / trees", rows: [rows[1]] },
    { key: "", label: "No category", rows: [rows[0], rows[5]] },
  ]);
});

test("rows with no category make no groups", () => {
  assert.equal(groupRows([{ slug: "rock" }, { slug: "stone", category: "" }]), null);
  assert.equal(groupRows([]), null);
});

test("a part, which carries its root's category, groups with its root", () => {
  const groups = groupRows([{ slug: "char-06/head", category: "characters/heroes" }, { slug: "lamp" }, { slug: "char-06", category: "characters/heroes" }]);
  assert.deepEqual(
    groups.map((g) => [g.key, g.rows.map((r) => r.slug)]),
    [
      ["characters/heroes", ["char-06/head", "char-06"]],
      ["", ["lamp"]],
    ],
  );
});
