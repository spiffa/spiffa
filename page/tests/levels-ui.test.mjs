// A version's LOD levels in the viewer's words and choices (ui-spec.md section 18, LOD levels; "Pins"): a level's name
// and its line in the LOD select, Auto's line under the canvas, the pins a panel shows at the level it draws, and the
// address's lod and role:
//   node --test page/tests/levels-ui.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { autoLine, autoReason, detectedLine, levelLine, levelName, versionLevels } from "../src/viewer/levels.js";
import { notePoint, pinShows } from "../src/viewer/media.js";
import { readViewState } from "../src/viewer/url.js";

// a version's registered levels: Model and Far of one file, Far from 14 m
const CAR = [
  { key: "model", file: "model", nodes: ["body", "wheel_*"], paths: ["body", "wheel_a"] },
  { key: "lod:far", file: "model", nodes: ["body_far", "wheel_*"], paths: ["body_far", "wheel_a"], from: 14 },
];

test("a level's name and its line", () => {
  assert.equal(levelName("model"), "Model");
  assert.equal(levelName({ key: "lod:mid" }), "Mid");
  assert.equal(levelName({ key: "lod:far" }), "Far");
  assert.equal(levelName({ key: "lod:2" }), "2");
  assert.equal(levelName({ key: "lod:far", label: "Distant" }), "Distant");
  assert.equal(levelLine({ key: "lod:far", from: 14 }), "Far · from 14 m");
  assert.equal(levelLine({ key: "lod:far", from: 14.5 }), "Far · from 14.5 m");
  // the constraints' naming rule: another lod:<n> is named <n>
  assert.equal(levelLine({ key: "lod:2", size: 0.04 }), "2 · under 4 % of the view");
  assert.equal(levelLine({ key: "model" }), "Model");
});

test("plain files are levels in the order Model, Mid, Far, whatever order they were published in", () => {
  const files = [{ key: "lod:far", file: "lod:far" }, { key: "model", file: "model" }, { key: "lod:mid", file: "lod:mid" }];
  assert.deepEqual(versionLevels({ lod: { source: "files", levels: files, warnings: [] } }).levels.map((l) => l.key), ["model", "lod:mid", "lod:far"]);
  // registered and detected levels keep the server's order
  assert.deepEqual(versionLevels({ lod: { source: "registered", levels: CAR, warnings: [] } }).levels, CAR);
  const version = { files: [{ role: "lod:far" }, { role: "model" }, { role: "texture:a" }] };
  assert.deepEqual(versionLevels(version).levels, [{ key: "model", file: "model" }, { key: "lod:far", file: "lod:far" }]);
});

test("Auto's line under the canvas", () => {
  assert.equal(autoLine({ key: "model", farAt: 14, next: "lod:far" }, CAR), "Auto draws Model at this distance (Far from 14.0 m)");
  assert.equal(autoLine({ key: "lod:far", farAt: null, next: null }, CAR), "Auto draws Far at this distance");
  // a label names the level
  assert.equal(autoLine({ key: "model", farAt: 9.25, next: "lod:far" }, [CAR[0], { ...CAR[1], label: "Distant" }]), "Auto draws Model at this distance (Distant from 9.3 m)");
});

test("Auto is greyed while a level after the first has no rule", () => {
  assert.equal(autoReason(CAR), null);
  assert.equal(autoReason([CAR[0], { ...CAR[1], from: undefined }]), "These levels have no switch distances");
  assert.equal(autoReason([CAR[0], { key: "lod:2", file: "lod:2", size: 0.04 }]), null);
  assert.equal(autoReason([CAR[0]]), "These levels have no switch distances");
});

test("the detected line names the file, then each level's nodes", () => {
  const detected = { source: "detected", levels: [{ key: "model", file: "model", nodes: ["body"] }, { key: "lod:far", file: "model", nodes: ["body_far"] }] };
  assert.equal(detectedLine(detected), "Detected in Model: body / body_far");
  assert.equal(detectedLine({ ...detected, source: "registered" }), null);
  assert.equal(detectedLine(null), null);
});

test("a pin on a level shows on a panel at that level of its version", () => {
  const pin = { level: "lod:far" };
  assert.equal(pinShows(pin, { level: "lod:far" }, CAR), true);
  assert.equal(pinShows(pin, { level: "model" }, CAR), false);
  // a panel in Auto or As in the game shows each level it places
  assert.equal(pinShows(pin, { level: "model", placing: ["model", "lod:far"] }, CAR), true);
});

test("a pin whose level is gone shows on each level of its file", () => {
  const pin = { level: "lod:mid" };
  assert.equal(pinShows(pin, { level: "model" }, CAR), true);
  assert.equal(pinShows(pin, { level: "lod:far" }, CAR), true);
});

test("a pin with no level shows on each level of its file", () => {
  for (const level of ["model", "lod:far"]) assert.equal(pinShows({}, { level }, CAR), true);
});

test("a note's pin shows on the panels of its version, file and level", () => {
  const t = {
    asset: "bodies",
    version: 2,
    placement: "current",
    anchor: { kind: "model", pin: { point: [0, 1, 0] }, view: { role: "model", level: "lod:far" } },
  };
  const panel = (version, level) => ({ asset: "bodies", version, role: "model", level, levels: CAR });
  const onScreen = { asset: "bodies", version: 2 };
  const at = (source, sources = [source]) => notePoint(t, source, { sources, onScreen });
  assert.deepEqual(at(panel(2, "lod:far")), [0, 1, 0]);
  assert.equal(at(panel(2, "model")), null);
  // panel B on v1 Far beside A on v2 Model: the pin is made on v2, so B never shows it, and A does not show Far
  assert.equal(at(panel(1, "lod:far"), [panel(2, "model"), panel(1, "lod:far")]), null);
  // a Screenshot's pin is on its panel's level
  const shot = { ...t, anchor: { kind: "model", screenshot: { panels: [{ asset: "bodies", version: 2, role: "model", level: "model" }] } } };
  const mark = { panel: 0, pin: { point: [1, 1, 1] } };
  assert.deepEqual(notePoint(shot, panel(2, "model"), { sources: [panel(2, "model")], onScreen, mark }), [1, 1, 1]);
  assert.equal(notePoint(shot, panel(2, "lod:far"), { sources: [panel(2, "lod:far")], onScreen, mark }), null);
});

test("the address's lod takes auto and game, and role a level key", () => {
  assert.equal(readViewState("?lod=auto").lod, "auto");
  assert.equal(readViewState("?lod=game").lod, "game");
  assert.equal(readViewState("?lod=far").lod, null);
  assert.equal(readViewState("?role=lod:far").role, "lod:far");
});
