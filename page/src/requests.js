// What the Requests view (ui-spec.md section 23) shows of a request (api.Request), apart from React.

// a row's id, which a request's address names (/requests#r-<id8>, api.RequestURL)
export const anchorOf = (id) => `r-${id.slice(0, 8)}`;

// what allowing the request does, as a title: "Archive char-06"
export const titleOf = (r) => r.what[0].toUpperCase() + r.what.slice(1);

// "name=value, …" of a map, "" for none
const pairs = (map) =>
  Object.entries(map ?? {})
    .map(([name, value]) => `${name}=${value}`)
    .join(", ");
const list = (values) => (values ?? []).join(", ");
const seconds = (n) => n != null && `${n} s`;
// a build's output hash, as the viewer's look names a build (PanelHeader.jsx)
const shortHash = (hash) => hash?.slice(0, 7);
const fileCount = (n) => (n === 1 ? "1 file" : `${n} files`);

// Look requests are kept history, from when agents registered and changed looks (0.1; a project's spiffa.json gives
// its profiles now): none is filed now, but the decided ones still show, so FIELDS, detailsOf's look part, nowOf,
// replacedWords and buildsLater stay for them.
// A look's fields as a row shows them, in order: the name of each in an add, a set, or a look as registered or as
// allowing an add leaves it (api.LookRequest), its label, and how its value reads (falsy for none)
const FIELDS = [
  ["title", "Title"],
  ["file", "File"],
  ["dir", "Folder"],
  ["build", "Build"],
  ["args", "Arguments", pairs],
  ["out", "Out"],
  ["entry", "Entry"],
  ["module", "Module", shortHash],
  ["names", "Export map", pairs],
  ["argDefaults", "Argument defaults", pairs],
  ["defaultFor", "Default for", list],
  ["kinds", "Kinds", list],
  ["timeoutSec", "Timeout", seconds],
  ["ui", "Settings layout", (ui) => ui && JSON.stringify(ui)],
];
// a field's value in a look, as its row reads it, "" for none
const read = ([name, , as = (value) => value], look) => as(look?.[name]) || "";
const labelOf = (name) => FIELDS.find(([n]) => n === name)?.[1] ?? name;
const rank = (name) => FIELDS.findIndex(([n]) => n === name);

// "1,204", as the page counts (api.js fmt, which needs the page)
const fmt = (n) => n.toLocaleString("en-US");

// An import request's details (api.ImportAsk), kept as history from when Spiffa imported, as [label, value] pairs: Counts,
// what its dry run found as a compact list, each key it found any of with its count and how many are new ("nothing" for
// none), Problems, each kind with its count ("none"), and, allowed, Job, the import job it started.
function importDetails({ counts = [], problems = [], job }) {
  const found = counts.filter((c) => c.found > 0).map((c) => `${c.key} ${fmt(c.found)}${c.new > 0 ? ` (${fmt(c.new)} new)` : ""}`);
  const kinds = problems.map((p) => `${p.kind} ${fmt(p.count)}`);
  const rows = [
    ["Counts", found.join(" · ") || "nothing"],
    ["Problems", kinds.join(" · ") || "none"],
  ];
  if (job) rows.push(["Job", job]);
  return rows;
}

// An assets request's details (api.AssetsInitPlan): Entries, how many it writes by status, in the order a status first
// comes, such as "1 accepted · 2 wip"; then Strips, the prefixes it strips from slugs, when it strips any.
function assetsDetails({ entries, strip = [] }) {
  const counts = Map.groupBy(entries, (e) => e.status);
  const rows = [["Entries", [...counts].map(([status, list]) => `${list.length} ${status}`).join(" · ") || "none"]];
  if (strip.length > 0) rows.push(["Strips", strip.join(", ")]);
  return rows;
}

// An assets request's merges, for the owner to confirm, each "<name> ← <slug>, <slug>"; [] for any other request.
export const mergesOf = (r) => (r.assets?.merges ?? []).map((m) => `${m.name} ← ${m.slugs.join(", ")}`);

// A look request's details as [label, value] pairs, in FIELDS' order, each only when given: an add's Title, its File, or
// Folder, Build, Arguments and Out, then Entry, its stored module's Module (its build's first 7 characters and its file
// count), Default for, Kinds and Timeout; a set's Title, Export map, Argument defaults, Default for ("none" for none),
// Timeout and Settings layout (compact JSON). An add that replaces a registered look shows the look as allowing it
// leaves it, "none" for a row it drops, and nowOf what each row it changes is now. An import gives importDetails, an
// assets request assetsDetails; an archive, a purge or a rename has none: its title says it all.
export function detailsOf(r) {
  if (r.import) return importDetails(r.import);
  if (r.assets) return assetsDetails(r.assets);
  const { add, set, after, registered, module, files = [] } = r.look ?? {};
  if (set) {
    const none = (f) => f[0] === "defaultFor" && set.defaultFor?.length === 0;
    return FIELDS.map((f) => [f[1], none(f) ? "none" : read(f, set)]).filter(([, value]) => value);
  }
  if (!add) return [];
  const look = after ?? { ...add, module };
  return FIELDS.flatMap((f) => {
    const value = read(f, look);
    if (f[0] === "module") return value ? [[f[1], `${value} · ${fileCount(files.length)}`]] : [];
    if (value || read(f, registered)) return [[f[1], value || "none"]];
    return [];
  });
}

// What each row an add that replaces a registered look changes is now, by its label ("none" for none); {} for any other
// request. A folder Spiffa builds has no module of its own, so its Module row is left out, and its module now with it.
export function nowOf(r) {
  const { after, registered } = r.look ?? {};
  if (!after || !registered) return {};
  const changed = FIELDS.filter((f) => read(f, after) !== read(f, registered) && (f[0] !== "module" || read(f, after)));
  return Object.fromEntries(changed.map((f) => [f[1], read(f, registered) || "none"]));
}

// What a request that replaced a pending one says of it (api.Request replaced and changed), null for none: what changed,
// by the rows' labels in their order, or that it asked the same; a settings request's, that it asks other settings.
export function replacedWords(r) {
  if (!r.replaced) return null;
  const changed = (r.changed ?? []).toSorted((a, b) => rank(a) - rank(b)).map(labelOf);
  // Spiffa files a settings request in place of a pending one only for a spiffa.json that asks other settings, which
  // its changes below show
  if (r.kind === "settings") return "Replaces an earlier request for other settings.";
  if (changed.length === 0) return "Replaces an earlier request, which asked the same.";
  return `Replaces an earlier request. Changed: ${changed.join(", ")}.`;
}

// whether allowing the request registers a folder Spiffa builds, whose later builds are then used without asking
export function buildsLater(r) {
  const look = r.look?.after ?? r.look?.add;
  return Boolean(look?.dir && look?.build);
}

// Whether the Requests view of the project `handle` shows the request: the project's own and the machine's (no
// project); outside a project (handle null), the machine's alone.
export const shownIn = (r, handle) => !r.project || r.project === handle;

// Whether Allow all allows the request: not a settings request that widens anything (api.SettingsAsk widens), a new
// folder agents may publish from or a profile's code, which the owner opens and allows on its own.
export const allowedWithAll = (r) => !(r.settings?.widens?.length > 0);

// A widening of a settings request (api.SettingsAsk widens, projectfile.Widening), as its warning line reads.
const PROFILE_CHANGES = { new: "new", command: "its command changed", folder: "its folder changed" };
export const wideningWords = (w) =>
  w.kind === "root" ? `New folder agents may publish from: ${w.root}` : `Profile ${w.profile}: ${PROFILE_CHANGES[w.change]}`;

// spiffa.json's settings, {} when its text is none or no JSON
function settingsOf(text) {
  try {
    return JSON.parse(text || "{}") ?? {};
  } catch {
    return {};
  }
}

// The files of a settings request (api.SettingsAsk) that it changes, each {name, before, after} ("" for none), in the
// order the owner reads them: spiffa.json, then the guide, then each scene style by its name, then any other file
// either snapshot names, by its path.
export function settingsFiles({ before, after }) {
  const named = [before, after].map((snap) => settingsOf(snap.file));
  const order = ["spiffa.json"];
  for (const s of named) if (typeof s.guide === "string") order.push(s.guide);
  for (const s of named) {
    const styles = s.sceneStyles && typeof s.sceneStyles === "object" ? s.sceneStyles : {};
    for (const name of Object.keys(styles).sort()) order.push(styles[name]);
  }
  order.push(...[...Object.keys(before.files ?? {}), ...Object.keys(after.files ?? {})].sort());
  const text = (snap, name) => (name === "spiffa.json" ? snap.file : snap.files?.[name]) ?? "";
  return [...new Set(order)].map((name) => ({ name, before: text(before, name), after: text(after, name) })).filter((f) => f.before !== f.after);
}
