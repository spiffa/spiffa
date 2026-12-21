// The panel source Asset.jsx compareWith writes as p2 (src/viewer/compare.js panelSource): one place, by the view's kind
// and the compared asset's, so a picture's source is filled in without touching Asset.jsx:
//   node --test page/tests/compare-with.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { PANEL_KINDS_OF, panelSource, parseSource } from "../src/viewer/compare.js";

const never = () => assert.fail("no version is read for this source");

test("a model in the model viewer is its panel B, in the role model", async () => {
  assert.equal(await panelSource({ view: "model", asset: "char-06", version: 3, kind: "model" }, never), "char-06~3~model~three");
});

test("a scene shows in the draw list's role on screen, the scene's own by default", async () => {
  assert.equal(await panelSource({ view: "scene", asset: "yard", version: 2, kind: "scene", role: "lineup" }, never), "yard~2~lineup~three");
  assert.equal(await panelSource({ view: "scene", asset: "yard", version: 2, kind: "scene", role: null }, never), "yard~2~scene~three");
});

test("a picture in the model viewer is its panel B by its name too (a compared version is panel B in both viewers)", async () => {
  const read = async () => ({ files: [{ role: "image", name: "front~1.png", mime: "image/png" }] });
  const source = await panelSource({ view: "model", asset: "concept-char-06", version: 1, kind: "image" }, read);
  assert.equal(source, "concept-char-06~1~image~~front%7E1.png");
});

test("a picture in the 2D viewer is its panel B by its name: the version's first picture, read through readVersion", async () => {
  const read = async (asset, version) => {
    assert.deepEqual([asset, version], ["concept-char-06", 1]);
    return {
      files: [
        { role: "reference", name: "back view.png", mime: "image/png" },
        { role: "image", name: "front~1.png", mime: "image/png" },
      ],
    };
  };
  const source = await panelSource({ view: "image", asset: "concept-char-06", version: 1, kind: "image" }, read);
  assert.equal(source, "concept-char-06~1~image~~front%7E1.png");
  assert.deepEqual(parseSource(source), { asset: "concept-char-06", version: 1, role: "image", profile: "", name: "front~1.png" });
  assert.equal(await panelSource({ view: "image", asset: "plan", version: 1, kind: "text" }, never), null);
});

test("a kind the view does not show as a panel, or a view without panels in compare.js, is null: it shows beside (?vs=)", async () => {
  assert.equal(await panelSource({ view: "model", asset: "notes", version: 1, kind: "text" }, never), null);
  assert.equal(await panelSource({ view: "scene", asset: "char-06", version: 1, kind: "model" }, never), null);
  assert.equal(await panelSource({ view: "text", asset: "plan", version: 1, kind: "text" }, never), null);
  for (const view of Object.keys(PANEL_KINDS_OF)) assert.ok(Array.isArray(PANEL_KINDS_OF[view]));
});
