// The checks `spiffa profile check` makes of a look's settings and of its presentation config (render-profiles.md, "The
// export map and the presentation config"), from the look's schema, else the types of its settings' defaults
// (schema-controls.js schemaOf), as the Settings popover reads them. Each answers {problems, notes}: a problem fails the
// check, a note is said with it.
import { controlsOf, schemaOf, validValue, valueAt } from "../viewer/schema-controls.js";

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
const quoted = (v) => JSON.stringify(v);

// every control of the schema by its path, a nested object's fields among them
function controlsByPath(schema) {
  const all = new Map();
  const walk = (controls) => {
    for (const c of controls) {
      all.set(c.path, c);
      if (c.kind === "group") walk(c.children);
    }
  };
  walk(controlsOf(schema, {}));
  return all;
}

// checkDefaults({schema, defaults}): each default of the look's settings fits its field in the schema (a look without
// a schema, whose controls come from its defaults' types, fits by its making)
export function checkDefaults({ schema, defaults }) {
  if (!schema) return { problems: [], notes: [defaults ? "no settingsSchema: the controls come from the types of the defaults" : "the look has no settings"] };
  const problems = [];
  for (const [path, control] of controlsByPath(schema)) {
    if (control.kind === "group") continue;
    const value = valueAt(defaults ?? {}, path);
    if (value === undefined) problems.push(`${path} has no default in the look's settings`);
    else if (!validValue(control, value)) problems.push(`${path}'s default ${quoted(value)} does not fit its schema`);
  }
  return { problems, notes: [] };
}

// checkPresentation({schema, defaults}, ui): the presentation config names only the look's fields, each group's fields
// are top-level ones in at most one group, a visibleWhen lists values its field can take, and labels and backends are
// words. A config with groups notes the top-level fields in none, which the popover shows first, ungrouped.
export function checkPresentation({ schema, defaults }, ui) {
  if (ui == null || (isObject(ui) && Object.keys(ui).length === 0)) return { problems: [], notes: ["no presentation config: the settings show in the schema's order"] };
  if (!isObject(ui)) return { problems: [`the presentation config is ${quoted(ui)}, not a JSON object`], notes: [] };
  const looks = schemaOf({ schema, defaults });
  const controls = looks ? controlsByPath(looks) : new Map();
  const topLevel = looks ? controlsOf(looks, {}).map((c) => c.path) : [];
  const problems = [];
  const notes = [];
  const known = (path, where) => {
    if (controls.has(path)) return true;
    problems.push(`${where} names ${path}, which the look's settings do not have`);
    return false;
  };
  for (const key of Object.keys(ui)) {
    if (!["groups", "labels", "visibleWhen", "backends"].includes(key)) problems.push(`the presentation config has ${key}, which Spiffa does not read`);
  }

  const grouped = new Map();
  if (ui.groups !== undefined) {
    if (!Array.isArray(ui.groups)) problems.push("groups is not a list");
    for (const [i, group] of (Array.isArray(ui.groups) ? ui.groups : []).entries()) {
      const name = isObject(group) && typeof group.title === "string" && group.title ? `group "${group.title}"` : `group ${i + 1}`;
      if (!isObject(group) || typeof group.title !== "string" || !group.title) problems.push(`${name} has no title`);
      if (!isObject(group) || !Array.isArray(group.fields) || !group.fields.every((f) => typeof f === "string")) {
        problems.push(`${name}'s fields are not a list of field names`);
        continue;
      }
      for (const path of group.fields) {
        if (!known(path, name)) continue;
        if (!topLevel.includes(path)) problems.push(`${name} names ${path}, a nested field: a group takes top-level fields`);
        else if (grouped.has(path)) problems.push(`${path} is in ${grouped.get(path)} and in ${name}`);
        else grouped.set(path, name);
      }
    }
  }

  if (ui.labels !== undefined) {
    if (!isObject(ui.labels)) problems.push("labels is not an object");
    else
      for (const [path, label] of Object.entries(ui.labels)) {
        if (known(path, "labels") && (typeof label !== "string" || !label)) problems.push(`labels gives ${path} ${quoted(label)}, not words`);
      }
  }

  if (ui.visibleWhen !== undefined) {
    if (!isObject(ui.visibleWhen)) problems.push("visibleWhen is not an object");
    else
      for (const [path, when] of Object.entries(ui.visibleWhen)) {
        if (!known(path, "visibleWhen")) continue;
        if (!isObject(when)) {
          problems.push(`visibleWhen.${path} is not an object of fields and their values`);
          continue;
        }
        for (const [other, allowed] of Object.entries(when)) {
          if (!known(other, `visibleWhen.${path}`)) continue;
          if (!Array.isArray(allowed) || allowed.length === 0) {
            problems.push(`visibleWhen.${path}.${other} is not a list of values`);
            continue;
          }
          for (const v of allowed) if (!validValue(controls.get(other), v)) problems.push(`visibleWhen.${path} waits for ${other} to be ${quoted(v)}, which ${other} cannot be`);
        }
      }
  }

  if (ui.backends !== undefined) {
    if (!isObject(ui.backends)) problems.push("backends is not an object");
    else
      for (const [backend, words] of Object.entries(ui.backends)) {
        if (typeof words !== "string" || !words) problems.push(`backends gives ${backend} ${quoted(words)}, not words`);
      }
  }

  if (grouped.size) {
    const loose = topLevel.filter((path) => !grouped.has(path));
    if (loose.length) notes.push(`in no group, shown first: ${loose.join(", ")}`);
  }
  return { problems, notes };
}
