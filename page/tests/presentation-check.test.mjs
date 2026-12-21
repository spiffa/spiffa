// checkDefaults() and checkPresentation() (src/check/presentation.js): what `spiffa profile check` says of a look's
// settings and of the owner's presentation config for it.
import assert from "node:assert/strict";
import { test } from "node:test";
import { checkDefaults, checkPresentation } from "../src/check/presentation.js";

const schema = {
  type: "object",
  properties: {
    moment: { type: "string", enum: ["morning", "midday", "dusk"] },
    headlights: { type: "boolean" },
    carDistance: { type: "number", minimum: 2, maximum: 40, multipleOf: 1 },
    post: { type: "boolean" },
    film: { type: "object", properties: { grain: { type: "number", minimum: 0, maximum: 1 } } },
  },
};
const defaults = { moment: "midday", headlights: false, carDistance: 8, post: false, film: { grain: 0.2 } };
const look = { schema, defaults };

test("defaults that fit the schema pass; a missing or unfitting one is a problem", () => {
  assert.deepEqual(checkDefaults(look), { problems: [], notes: [] });
  const { problems } = checkDefaults({ schema, defaults: { ...defaults, moment: "noon", carDistance: undefined, film: { grain: 2 } } });
  assert.deepEqual(problems, ['moment\'s default "noon" does not fit its schema', "carDistance has no default in the look's settings", "film.grain's default 2 does not fit its schema"]);
});

test("a look without a schema has its controls from its defaults, and one without settings has none", () => {
  assert.deepEqual(checkDefaults({ schema: null, defaults }), { problems: [], notes: ["no settingsSchema: the controls come from the types of the defaults"] });
  assert.deepEqual(checkDefaults({ schema: null, defaults: null }), { problems: [], notes: ["the look has no settings"] });
});

test("no presentation config passes, and says so", () => {
  for (const ui of [null, undefined, {}]) assert.deepEqual(checkPresentation(look, ui), { problems: [], notes: ["no presentation config: the settings show in the schema's order"] });
});

test("a config naming only the look's fields passes, and notes the fields in no group", () => {
  const ui = {
    groups: [{ title: "Light", fields: ["moment", "headlights", "carDistance"] }],
    labels: { carDistance: "Car distance", "film.grain": "Grain" },
    visibleWhen: { carDistance: { headlights: [true] }, "film.grain": { post: [true], moment: ["dusk"] } },
    backends: { WebGL2: "the PC look differs in shadow softness" },
  };
  assert.deepEqual(checkPresentation(look, ui), { problems: [], notes: ["in no group, shown first: post, film"] });
});

test("every name the look lacks, a nested field in a group, a field in two groups and a value its field cannot take", () => {
  const ui = {
    groups: [
      { title: "Light", fields: ["moment", "turn", "film.grain"] },
      { title: "Again", fields: ["moment"] },
      { fields: "post" },
    ],
    labels: { lighting: "Lighting", post: "" },
    visibleWhen: { carDistance: { headlights: ["on"], shading: [1] }, handheld: { post: [true] }, post: [true] },
    backends: { WebGL2: 3 },
    sections: [],
  };
  assert.deepEqual(checkPresentation(look, ui).problems, [
    "the presentation config has sections, which Spiffa does not read",
    'group "Light" names turn, which the look\'s settings do not have',
    'group "Light" names film.grain, a nested field: a group takes top-level fields',
    'moment is in group "Light" and in group "Again"',
    "group 3 has no title",
    "group 3's fields are not a list of field names",
    "labels names lighting, which the look's settings do not have",
    'labels gives post "", not words',
    'visibleWhen.carDistance waits for headlights to be "on", which headlights cannot be',
    "visibleWhen.carDistance names shading, which the look's settings do not have",
    "visibleWhen names handheld, which the look's settings do not have",
    "visibleWhen.post is not an object of fields and their values",
    "backends gives WebGL2 3, not words",
  ]);
});

test("a config that is no object is a problem", () => {
  assert.deepEqual(checkPresentation(look, ["groups"]).problems, ['the presentation config is ["groups"], not a JSON object']);
});
