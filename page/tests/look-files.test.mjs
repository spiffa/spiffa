// The files a model's look is given (src/viewer/content/look-files.js), ctx.files: by role, and of several flow maps
// the one whose meta.models names the model drawn:
//   node --test page/tests/look-files.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { lookFilesByRole, lookFilesOf } from "../src/viewer/content/look-files.js";

const file = (role, name, meta = {}) => ({ role, name, meta });
const urlOf = (f) => (f.name === "pending.png" ? null : `/blob/${f.name}`);

test("every file the page can load is given by its role", () => {
  const files = [file("model", "hero.glb"), file("parts", "parts.json"), file("texture:base", "pending.png")];
  assert.deepEqual(lookFilesOf(files, "model", urlOf), { model: "/blob/hero.glb", parts: "/blob/parts.json" });
});

test("of several flow maps, the one whose meta.models names the model drawn is the look's flow", () => {
  const files = [
    file("model", "hero.glb"),
    file("lod:far", "far.glb"),
    file("flow", "flow-5k.png", { models: ["model"] }),
    file("flow", "flow-far.png", { models: ["lod:far"] }),
    file("flow:shirt", "shirt.png"),
  ];
  assert.equal(lookFilesOf(files, "model", urlOf).flow, "/blob/flow-5k.png");
  assert.equal(lookFilesOf(files, "lod:far", urlOf).flow, "/blob/flow-far.png");
  assert.equal(lookFilesOf(files, "model", urlOf)["flow:shirt"], "/blob/shirt.png");
  // a model no flow map names gets the role's last, as without meta
  assert.equal(lookFilesOf(files, "variant:a", urlOf).flow, "/blob/flow-far.png");
});

test("a flow map that names the model drawn but cannot load leaves the role to one that can", () => {
  const files = [file("model", "hero.glb"), file("flow", "flow.png"), file("flow", "pending.png", { models: ["model"] })];
  assert.equal(lookFilesOf(files, "model", urlOf).flow, "/blob/flow.png");
});

test("As in the game, each model or LOD role the look may draw gets the files with its own flow map", () => {
  const files = [
    file("model", "hero.glb"),
    file("lod:far", "far.glb"),
    file("flow", "flow-5k.png", { models: ["model"] }),
    file("flow", "flow-far.png", { models: ["lod:far"] }),
  ];
  const byRole = lookFilesByRole(files, ["model", "lod:far"], urlOf);
  assert.deepEqual(Object.keys(byRole), ["model", "lod:far"]);
  assert.equal(byRole.model.flow, "/blob/flow-5k.png");
  assert.equal(byRole["lod:far"].flow, "/blob/flow-far.png");
  assert.equal(byRole["lod:far"]["lod:far"], "/blob/far.glb");
});
