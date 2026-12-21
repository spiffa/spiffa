// The Settings popover's controls (ui-spec.md section 18, "Settings popover"), from a look's plain JSON Schema (its
// settingsSchema; Three.js's in render/defaults.js), or from the types of its settings' defaults when it has none, and
// Spiffa's presentation config for the profile (api.Profile.ui, `ui` in the project's spiffa.json), which the module never sees:
//   groups       [{title, fields: [path…]}]: Disclosure groups of those fields, in that order, after the fields in none
//   labels       {path: label}: a field's label in place of its schema title
//   visibleWhen  {path: {otherPath: [values]}}: the field shows only while each other field has one of the values
// A field's path is its key, and a nested object's fields are `<key>.<field>`. Values are checked against the schema
// before they go to the panel; only those that differ from the defaults go in the address.

// schemaOf({schema, defaults}) → the look's schema, else one from the types of its defaults, else null (no settings)
export function schemaOf({ schema, defaults }) {
  if (schema) return schema;
  if (!defaults) return null;
  const typed = (value) => {
    if (value && typeof value === "object" && !Array.isArray(value)) {
      return { type: "object", properties: Object.fromEntries(Object.entries(value).map(([key, v]) => [key, typed(v)])) };
    }
    return { type: typeof value };
  };
  return typed(defaults);
}

const isNumber = (field) => field.type === "number" || field.type === "integer";

// one field of the schema as a control: {kind, path, key, label, description, …}; kind is switch, slider (min, max,
// step), number (min?, max?, step?), select (options [{value, label}]), text or group (children). A number's
// multipleOf and integer are the schema's rules for its values; its step is the control's, which a slider without
// either takes as a hundredth of its range, and no value is held to.
function controlOf(key, field, path, ui) {
  const base = { key, path, label: ui.labels?.[path] ?? field.title ?? key, description: field.description ?? null };
  if (field.type === "object") return { ...base, kind: "group", children: fieldsOf(field, `${path}.`, ui) };
  if (field.oneOf || field.enum) {
    const options = field.oneOf ? field.oneOf.map((o) => ({ value: o.const, label: o.title ?? String(o.const) })) : field.enum.map((v) => ({ value: v, label: String(v) }));
    return { ...base, kind: "select", options };
  }
  if (field.type === "boolean") return { ...base, kind: "switch" };
  if (isNumber(field)) {
    const integer = field.type === "integer";
    const rules = { multipleOf: field.multipleOf, integer };
    const step = field.multipleOf ?? (integer ? 1 : undefined);
    const bounded = Number.isFinite(field.minimum) && Number.isFinite(field.maximum);
    return bounded
      ? { ...base, kind: "slider", min: field.minimum, max: field.maximum, step: step ?? (field.maximum - field.minimum) / 100, ...rules }
      : { ...base, kind: "number", min: field.minimum, max: field.maximum, step, ...rules };
  }
  return { ...base, kind: "text" };
}

// an object schema's fields as controls, in its order
const fieldsOf = (schema, prefix, ui) => Object.entries(schema.properties ?? {}).map(([key, field]) => controlOf(key, field, `${prefix}${key}`, ui));

// controlsOf(schema, ui) → the popover's controls: the top-level fields in no group of the presentation config, then
// its groups ({kind: 'group', label, children}) with their fields in the order it lists them
export function controlsOf(schema, ui = {}) {
  const fields = fieldsOf(schema, "", ui);
  const groups = (ui.groups ?? []).map((g) => ({ kind: "group", label: g.title, children: g.fields.flatMap((path) => fields.filter((f) => f.path === path)) }));
  const grouped = new Set(groups.flatMap((g) => g.children.map((f) => f.path)));
  return [...fields.filter((f) => !grouped.has(f.path)), ...groups];
}

// valueAt(values, path): the value at a path of the settings; withValue(values, path, value): the settings with
// another value there
export const valueAt = (values, path) => path.split(".").reduce((v, key) => v?.[key], values);
export function withValue(values, path, value) {
  const [key, ...rest] = path.split(".");
  return { ...values, [key]: rest.length ? withValue(values[key] ?? {}, rest.join("."), value) : value };
}

// optionAt(control, value): the place of value among a select's options, -1 for none
export const optionAt = (control, value) => control.options.findIndex((o) => same(o.value, value));

// shows(control, values, ui): whether the presentation config shows the control with these settings
export function shows(control, values, ui = {}) {
  const when = control.path && ui.visibleWhen?.[control.path];
  return !when || Object.entries(when).every(([other, allowed]) => allowed.some((v) => same(v, valueAt(values, other))));
}

// validValue(control, value): whether value fits the control's field: its type, range and multipleOf, or one of its
// choices
export function validValue(control, value) {
  switch (control.kind) {
    case "switch":
      return typeof value === "boolean";
    case "select":
      return optionAt(control, value) >= 0;
    case "text":
      return typeof value === "string";
    case "group":
      return isObject(value) && Object.entries(value).every(([key, v]) => control.children.some((c) => c.key === key && validValue(c, v)));
    default: {
      if (typeof value !== "number" || !Number.isFinite(value)) return false;
      if ((control.min !== undefined && value < control.min) || (control.max !== undefined && value > control.max)) return false;
      if (control.integer && !Number.isInteger(value)) return false;
      // multipleOf, to within the error of its binary fraction; a slider's own step is no rule
      const steps = control.multipleOf ? value / control.multipleOf : 0;
      return Math.abs(steps - Math.round(steps)) < 1e-6;
    }
  }
}

// cleanSettings(schema, settings): the settings the schema knows, with values that fit it ({} without a schema)
export function cleanSettings(schema, settings) {
  if (!schema) return {};
  const controls = fieldsOf(schema, "", {});
  return Object.fromEntries(Object.entries(settings).filter(([key, value]) => controls.some((c) => c.key === key && validValue(c, value))));
}

// nonDefault(defaults, values): the top-level settings whose values differ from the defaults (a nested object whole)
export const nonDefault = (defaults, values) => Object.fromEntries(Object.entries(values).filter(([key, value]) => !same(value, defaults[key])));

// settingsChange(defaults, before, after): what the panel's setSettings takes to go from the settings `before` to
// `after` (each the values that differ from the defaults): every key that changed, one back at its default included
export function settingsChange(defaults, before, after) {
  const keys = new Set([...Object.keys(before), ...Object.keys(after)]);
  return Object.fromEntries([...keys].filter((key) => !same(before[key], after[key])).map((key) => [key, key in after ? after[key] : defaults[key]]));
}

const isObject = (v) => v !== null && typeof v === "object" && !Array.isArray(v);
// whether two JSON values are the same
function same(a, b) {
  if (isObject(a) && isObject(b)) {
    const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
    return [...keys].every((key) => same(a[key], b[key]));
  }
  if (Array.isArray(a) && Array.isArray(b)) return a.length === b.length && a.every((v, i) => same(v, b[i]));
  return a === b;
}
