// The Settings popover's controls (src/viewer/schema-controls.js, ui-spec.md section 18, "Settings popover"): drawn
// from a profile's plain JSON Schema, or from the types of its settings' defaults, with Spiffa's presentation config for
// the profile on top (groups, labels and when a field shows); values are checked against the schema before they go to
// the panel, and only those that differ from the defaults go in the address.
//   node --test page/tests/schema-controls.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { cleanSettings, controlsOf, nonDefault, schemaOf, settingsChange, shows, validValue } from "../src/viewer/schema-controls.js";

// the fake profile's (tests/profiles/fake)
const fakeDefaults = { tint: "none", ignoreClipping: false, vignette: 0.3 };
const fakeSchema = {
  type: "object",
  properties: {
    tint: {
      type: "string",
      title: "Tint",
      oneOf: [
        { const: "none", title: "None" },
        { const: "red", title: "Red" },
      ],
    },
    ignoreClipping: { type: "boolean", title: "Ignore clipping", description: "Every ClippingGroup off" },
    vignette: { type: "number", title: "Vignette", minimum: 0, maximum: 1, multipleOf: 0.05 },
  },
};
// a field of the controls by its path
const field = (controls, path) => controls.flatMap((c) => (c.kind === "group" ? c.children : [c])).find((c) => c.path === path);

test("a schema's fields: a boolean is a Switch, a bounded number a Slider stepped by multipleOf, a choice a Select labelled by its titles", () => {
  const controls = controlsOf(fakeSchema, {});
  assert.deepEqual(
    controls.map((c) => [c.path, c.kind, c.label]),
    [
      ["tint", "select", "Tint"],
      ["ignoreClipping", "switch", "Ignore clipping"],
      ["vignette", "slider", "Vignette"],
    ],
  );
  assert.deepEqual(field(controls, "tint").options, [
    { value: "none", label: "None" },
    { value: "red", label: "Red" },
  ]);
  assert.deepEqual([field(controls, "vignette").min, field(controls, "vignette").max, field(controls, "vignette").step], [0, 1, 0.05]);
  assert.equal(field(controls, "ignoreClipping").description, "Every ClippingGroup off");
});

test("enum gives a Select of its values; an unbounded number a number field; a string a text field; an object a group", () => {
  const schema = {
    type: "object",
    properties: {
      mood: { type: "string", enum: ["warm", "cool"] },
      height: { type: "number" },
      name: { type: "string" },
      light: { type: "object", title: "Light", properties: { on: { type: "boolean" } } },
    },
  };
  const controls = controlsOf(schema, {});
  assert.deepEqual(
    controls.map((c) => [c.path, c.kind, c.label]),
    [
      ["mood", "select", "mood"],
      ["height", "number", "height"],
      ["name", "text", "name"],
      ["light", "group", "Light"],
    ],
  );
  assert.deepEqual(field(controls, "mood").options, [
    { value: "warm", label: "warm" },
    { value: "cool", label: "cool" },
  ]);
  assert.deepEqual(controls[3].children.map((c) => [c.path, c.kind]), [["light.on", "switch"]]);
});

test("without a schema, the defaults' types give one", () => {
  const schema = schemaOf({ schema: null, defaults: { environment: true, exposure: 1, toneMapping: "none", light: { on: false } } });
  const controls = controlsOf(schema, {});
  assert.deepEqual(
    controls.map((c) => [c.path, c.kind]),
    [
      ["environment", "switch"],
      ["exposure", "number"],
      ["toneMapping", "text"],
      ["light", "group"],
    ],
  );
  assert.equal(schemaOf({ schema: fakeSchema, defaults: fakeDefaults }), fakeSchema);
  assert.equal(schemaOf({ schema: null, defaults: null }), null);
});

test("the presentation config groups fields, labels them, and shows a field only while another has one of the values it names", () => {
  const ui = {
    groups: [{ title: "Look", fields: ["vignette", "tint"] }],
    labels: { ignoreClipping: "Clipping off" },
    visibleWhen: { vignette: { tint: ["red"] } },
  };
  const controls = controlsOf(fakeSchema, ui);
  assert.deepEqual(
    controls.map((c) => [c.path ?? c.label, c.kind]),
    [
      ["ignoreClipping", "switch"],
      ["Look", "group"],
    ],
  );
  assert.equal(controls[0].label, "Clipping off");
  assert.deepEqual(
    controls[1].children.map((c) => c.path),
    ["vignette", "tint"],
  );
  const vignette = field(controls, "vignette");
  assert.equal(shows(vignette, { ...fakeDefaults }, ui), false);
  assert.equal(shows(vignette, { ...fakeDefaults, tint: "red" }, ui), true);
  assert.equal(shows(field(controls, "tint"), fakeDefaults, ui), true);
});

test("a value is checked against its field: type, range, step and choices", () => {
  const controls = controlsOf(fakeSchema, {});
  const vignette = field(controls, "vignette");
  assert.equal(validValue(vignette, 0.35), true);
  assert.equal(validValue(vignette, 0.3), true);
  assert.equal(validValue(vignette, 1.5), false);
  assert.equal(validValue(vignette, 0.33), false);
  assert.equal(validValue(vignette, "0.3"), false);
  assert.equal(validValue(field(controls, "tint"), "red"), true);
  assert.equal(validValue(field(controls, "tint"), "purple"), false);
  assert.equal(validValue(field(controls, "ignoreClipping"), 1), false);
});

test("a bounded number without multipleOf takes any number in its range: the Slider's step is the Slider's alone", () => {
  const schema = {
    type: "object",
    properties: {
      mood: { type: "number", minimum: 1, maximum: 4 },
      carDistance: { type: "number", minimum: 5, maximum: 80 },
      count: { type: "integer", minimum: 1, maximum: 9 },
    },
  };
  const controls = controlsOf(schema, {});
  const distance = field(controls, "carDistance");
  // a hundredth of the range, for the Slider, which steps from its minimum
  assert.deepEqual([distance.kind, distance.step], ["slider", 0.75]);
  for (const value of [5, 5.75, 20, 33.3, 80]) assert.equal(validValue(distance, value), true, `carDistance ${value}`);
  for (const value of [4.9, 80.1]) assert.equal(validValue(distance, value), false, `carDistance ${value}`);
  for (const value of [1, 1.03, 2, 4]) assert.equal(validValue(field(controls, "mood"), value), true, `mood ${value}`);
  assert.deepEqual(cleanSettings(schema, { mood: 2, carDistance: 20 }), { mood: 2, carDistance: 20 });
  // an integer's values are still whole
  assert.equal(validValue(field(controls, "count"), 3), true);
  assert.equal(validValue(field(controls, "count"), 2.5), false);
});

test("settings from the address keep only known keys with valid values", () => {
  const given = { tint: "purple", vignette: 0.5, ignoreClipping: true, unknown: 1 };
  assert.deepEqual(cleanSettings(fakeSchema, given), { vignette: 0.5, ignoreClipping: true });
  assert.deepEqual(cleanSettings(null, given), {});
});

test("only the values that differ from the defaults are kept; a change gives the panel every key it changed, a key back at its default included", () => {
  assert.deepEqual(nonDefault(fakeDefaults, { ...fakeDefaults, tint: "red" }), { tint: "red" });
  assert.deepEqual(nonDefault({ light: { on: false } }, { light: { on: false } }), {});
  assert.deepEqual(nonDefault({ light: { on: false } }, { light: { on: true } }), { light: { on: true } });
  assert.deepEqual(settingsChange(fakeDefaults, { tint: "red" }, { vignette: 0.5 }), { tint: "none", vignette: 0.5 });
  assert.deepEqual(settingsChange(fakeDefaults, { tint: "red" }, { tint: "red" }), {});
});
