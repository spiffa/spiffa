// A version's LOD levels in the viewer's words (ui-spec.md section 18, LOD levels): each level's name and its line in
// the LOD select, Auto's line under the canvas and why it cannot be on, the line of detected levels. No React, so that
// node's tests read it.

// a level's name: its label, else Model, Mid and Far for model, lod:mid and lod:far, else the name after lod:; `level`
// is a level ({key, label?}) or its key
const NAMES = { model: "Model", "lod:mid": "Mid", "lod:far": "Far" };
export function levelName(level) {
  const { key, label } = typeof level === "string" ? { key: level } : level;
  return label || NAMES[key] || key.replace(/^lod:/, "");
}

// the order of model and LOD roles: Model, Mid, Far, then the others as they are listed
const KNOWN = Object.keys(NAMES);
const rank = (role) => (KNOWN.includes(role) ? KNOWN.indexOf(role) : KNOWN.length);

// the roles of a version's model and LOD files, in that order
export function lodRoles(version) {
  return version.files
    .map((f) => f.role)
    .filter((r) => r === "model" || r.startsWith("lod:"))
    .sort((a, b) => rank(a) - rank(b));
}

// a version's levels as the viewer offers them (api.Levels): registered or detected ones as the server orders them;
// plain files, which the server lists as the version does, in lodRoles' order; with none from the server, its model
// and LOD files as levels, whole files with no rule ({levels, source: 'files'})
export function versionLevels(version) {
  const { lod } = version;
  if (lod?.levels?.length) return lod.source === "files" ? { ...lod, levels: lod.levels.toSorted((a, b) => rank(a.key) - rank(b.key)) } : lod;
  return { levels: lodRoles(version).map((role) => ({ key: role, file: role })), source: "files", warnings: [] };
}

// whether a version's levels are more than its plain files: registered or detected
export const named = (lod) => Boolean(lod) && lod.source !== "files";

// metres and percents as the levels' lines say them: at most one decimal, none when whole
const number = (v) => String(Math.round(v * 10) / 10);

// a level's line in the LOD select: its name, with its rule when it has one ("Far · from 14 m", "2 · under 4 % of the
// view")
export function levelLine(level) {
  const rule = typeof level.from === "number" ? `from ${number(level.from)} m` : typeof level.size === "number" ? `under ${number(level.size * 100)} % of the view` : null;
  return rule ? `${levelName(level)} · ${rule}` : levelName(level);
}

// The muted line under the canvas while Auto is on, from panel A's diagnostics().lod {key, farAt, next}: the level drawn
// here, then the level Auto's choice first changes to from the one at 1 m and where (none, when it does not change
// within reach), each named as `levels` name it: "Auto draws Model at this distance (Far from 14.0 m)"
export function autoLine({ key, farAt, next }, levels) {
  const nameOf = (k) => levelName(levels?.find((l) => l.key === k) ?? k);
  const from = farAt === null || farAt === undefined ? "" : ` (${nameOf(next)} from ${farAt.toFixed(1)} m)`;
  return `Auto draws ${nameOf(key)} at this distance${from}`;
}

// why Auto cannot be on for `levels` (null: it can): a level after the first has neither from nor size
export const autoReason = (levels) =>
  levels.length > 1 && levels.slice(1).every((l) => typeof l.from === "number" || typeof l.size === "number") ? null : "These levels have no switch distances";

// where the last level with a from starts, which the Distance slider reaches past under Auto (null: none has one)
export const lastFrom = (levels) => levels.findLast((l) => typeof l.from === "number")?.from ?? null;

// the muted line of detected levels (api.Levels with source 'detected'): each file, then each level's nodes there,
// "Detected in Model: body / body_far"; null for levels that are not detected
export function detectedLine(lod) {
  if (lod?.source !== "detected") return null;
  const files = [...new Set(lod.levels.map((l) => l.file))];
  const inFile = (file) => lod.levels.filter((l) => l.file === file && l.nodes?.length).map((l) => l.nodes.join(", "));
  return `Detected in ${files.map((file) => `${levelName(file)}: ${inFile(file).join(" / ")}`).join("; ")}`;
}
