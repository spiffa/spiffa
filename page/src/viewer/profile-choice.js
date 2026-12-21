// Which look the 3D viewer draws a version in (ui-spec.md section 18, "Toolbar" and "States"), and the words that name
// a look and a build. Pure: the viewer reads the profiles and builds (viewer/look.js) and hands them in.

// The reason As reviewed draws Three.js: the version recorded no build of a profile, or one Spiffa no longer has
export const NOT_REVIEWED = "This version records no build of a profile that Spiffa has: Spiffa draws in Three.js";

// chooseProfile(asset, version, profiles, url) → {id, build, reason}: the look to draw `version` of `asset` ({slug,
// kind, meta}, or null) in. The address's `profile` (`url`) comes first, then the asset's own choice (meta.profile, a
// profile's id or "three"), then the first of `profiles` (api.Profile, in the order they were registered) that draws
// the asset's kind and whose defaultFor globs match its slug, then Three.js. id is "three" or a profile's id; build is
// the build to draw: As reviewed (`reviewed`) the one the version recorded (VersionDetail.build), `<id>:<build>` that
// build's id or output hash, for the caller to read, and a profile's id alone its current build (api.Profile.current:
// the newest done build with the default arguments), null while it has none. reason says why Three.js draws in place
// of a look asked for (null: none was, or it draws). `unread` says why the profiles could not be read (null: they
// were): then Three.js draws, with that reason unless the address or the asset chose Three.js, or there is no asset
// and the address names no look.
export function chooseProfile(asset, version, profiles, url, unread = null) {
  const three = (reason = null) => ({ id: "three", build: null, reason });
  if (unread) {
    const asked = url || asset?.meta?.profile || (asset ? null : "three");
    return three(asked === "three" ? null : `Couldn't read the profiles: ${unread}`);
  }
  const value = url || asset?.meta?.profile || defaultFor(asset, profiles) || "three";
  if (value === "three") return three();
  if (value === "reviewed") return version.build ? { id: version.build.profile, build: version.build, reason: null } : three(NOT_REVIEWED);
  const [id, build] = value.split(":");
  const profile = profiles.find((p) => p.id === id);
  if (!profile) return three(asset ? `There is no ${asset.kind} profile ${id}` : `There is no profile ${id}`);
  return { id, build: build ?? profile.current, reason: null };
}

// the id of the first profile that is the default look of the asset's slug, for its kind
function defaultFor(asset, profiles) {
  if (!asset) return null;
  return profiles.find((p) => p.kinds.includes(asset.kind) && p.defaultFor.some((glob) => globMatch(glob, asset.slug)))?.id ?? null;
}

// globMatch(glob, name): whether name matches glob as Go's path.Match has it, which the server checks a default-for
// glob with: * any run of characters but /, ? one character but /, [a-c] and [^a-c] a character in or out of a set,
// and \ takes the next character as it is.
export function globMatch(glob, name) {
  let pattern = "";
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i];
    if (c === "*") pattern += "[^/]*";
    else if (c === "?") pattern += "[^/]";
    else if (c === "\\") pattern += literal(glob[++i] ?? "\\");
    else if (c === "[") {
      const end = glob.indexOf("]", i + 2);
      const set = glob.slice(i + 1, end);
      pattern += set.startsWith("^") ? `[^${set.slice(1).replace(/[\]\\]/g, "\\$&")}]` : `[${set.replace(/[\]\\^]/g, "\\$&")}]`;
      i = end;
    } else pattern += literal(c);
  }
  return new RegExp(`^${pattern}$`).test(name);
}
const literal = (c) => c.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");

// A look's name in words: its title, with "look" after it unless it ends so ("My game look", "game look")
export function lookName(profile) {
  const name = profile.title || profile.id;
  return /\blook$/i.test(name) ? name : `${name} look`;
}

// A build's arguments in words, by name: "copy main", "copy art-props, mode fast"; "" for none
export const argWords = (args) =>
  Object.keys(args ?? {})
    .sort()
    .map((name) => `${name} ${args[name]}`)
    .join(", ");

const pad = (n) => String(n).padStart(2, "0");
// "12-08 14:02", local time
const when = (iso) => {
  const d = new Date(iso);
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
};

// A build's source note for people (api.ProfileBuild's source), as its parts: when it was made ("built 12-08 14:02",
// "recorded 12-08 14:02"), then where from: the module's meta.source (`metaSource`, the module's own while the note has
// none yet), else a recording's note, else the folder's branch and commit ("main c93bd31", "with changes" when dirty).
export function madeWords(build, metaSource) {
  const note = build.source ?? {};
  const told = note.metaSource ?? metaSource ?? note.note;
  const from =
    told !== undefined
      ? typeof told === "string"
        ? told
        : JSON.stringify(told)
      : note.commit
        ? `${note.branch} ${note.commit.slice(0, 7)}${note.dirty ? " with changes" : ""}`
        : null;
  return [build.finished && `${build.recorded ? "recorded" : "built"} ${when(build.finished)}`, from].filter(Boolean);
}

// A build as a panel's Dropdown lists it: its arguments, then madeWords: "copy try-sway · built 12-08 14:02 · mygame
// main c93bd31"
export const buildNote = (build) => [argWords(build.args), ...madeWords(build)].filter(Boolean).join(" · ");
