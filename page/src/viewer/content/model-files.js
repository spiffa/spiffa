// What a model's panel shows (ui-spec.md section 18): the file of its version in its role, the look it draws (Three.js
// or a render profile's build) and that look's settings, and what a note's anchor keeps of a panel. No React.
import { mediaOf } from "../../api.js";
import { threeSettings, threeSettingsSchema } from "../../render/defaults.js";
import { WORDS } from "../../render/detect.js";
import { openProfile } from "../../render/panel.js";
import { candidatesOf } from "../../Verdict.jsx";
import { named } from "../levels.js";
import { lookWord, panelLook } from "../look.js";

// the file a panel shows of a version (api.VersionDetail): the one its source names (a picture's, compare.js
// parseSource), else the one in its role, else the model, else its first candidate (a round's has no model), else a
// picture (a linked image's version); null for none
export function fileOf(version, role, name = null) {
  const { files } = version;
  return (
    (name ? files.find((f) => f.role === role && f.name === name) : null) ??
    files.find((f) => f.role === role) ??
    files.find((f) => f.role === "model") ??
    candidatesOf(files)[0] ??
    files.find((f) => mediaOf(f.mime) === "image") ??
    null
  );
}

// what a panel's look opens, as render/panel.js openProfile opens it (renderers.js open's profile): panel A the
// viewer's look (look.js useLook), another panel its source's profile on its version, a model's, by the same rule
// (look.js panelLook); a look with no build to draw is Three.js, with its reason, and one Spiffa cannot open draws
// Three.js and says why
export async function openLook(look, profile, version) {
  const three = (why) => ({ ref: null, found: null, why });
  try {
    const { ref, reason } = look ?? (await panelLook(profile, version, "model"));
    return reason ? three(reason) : await openProfile(ref);
  } catch (e) {
    return three(WORDS.notLoaded(e.message));
  }
}

// the settings of what a panel draws, for the Settings popover and the address's: Three.js's, or its profile's schema
// and defaults (`found`, detect.js)
const THREE_SETTINGS = { schema: threeSettingsSchema, defaults: threeSettings };
export const settingsOf = (drawsIn, found) => (drawsIn === "three" ? THREE_SETTINGS : { schema: found?.schema ?? null, defaults: found?.settings ?? null });

// the build a panel draws, as the viewer tells the panels of one look's build apart: its look's entry (a profile
// build's ref, look.js buildRef), "three" for Three.js (none, or render/panel.js openProfile's 'three')
export const drawnBuild = (ref) => ref?.entryUrl ?? "three";

// the look a source's panel draws, as far as its profile and version tell: null for Three.js (and a reviewed look the
// version has no build of), else the same for two panels that draw one build. `reviewed` is the version's own build,
// <id> the profile's current one, <id>:<build> that one; two words for one build (<id> and <id>:<current>) read as two
// looks, which only costs the sharing (renderers.js: on the phone 2 panels of one look share one canvas).
export function lookOf(profile, version) {
  if (!profile || profile === "three" || !version) return null;
  if (profile === "reviewed") return version.build?.state === "done" ? version.build.entryUrl : null;
  return profile;
}

// panel A's look as lookOf gives it: the look it opens, the toolbar's (look.js useLook, of the version on screen, with
// the address's profile `value`), in the word a panel added takes for it (look.js lookWord); undefined while that look
// is read, null for Three.js. Its source's profile may name another.
export const lookOfA = (look, value, version) => (look.state === "loading" ? undefined : look.ref ? lookOf(lookWord(value, look), version) : null);

// what panel A's look opens, the toolbar's (look.js useLook) with the address's profile `value`, as a key that changes
// whenever it is chosen anew, even on the build drawn already (As reviewed in place of its profile); null while it is
// read
export const lookKeyOf = (look, value) => (look.state === "loading" ? null : `${value}:${look.ref?.entryUrl ?? `three:${look.reason ?? ""}`}`);

// the key of the LOD level the panel of view h draws its model at, while its version's levels are more than its plain
// files (levels.js named; the level of a plain file says no more than its role): null for none, and on a lineup
export const drawnLevel = (h) => (!h.lineup && named(h.versionLod) ? (h.panel.diagnostics().levels?.model ?? null) : null);

// what the panel of view h shows, as a note's anchor keeps it (its view) with the viewer's state `state`: its file's
// role and the level it draws (drawnLevel: the one Auto or the game chose, while either is on), the backend, its slot's
// size, and the override view and the look while it shows them
export function viewOf(h, state) {
  const shown = h.panel.diagnostics();
  const level = drawnLevel(h);
  const role = h.itemLevels?.find((l) => l.key === level)?.role ?? shown.lod?.role ?? h.role;
  const view = { role, ...(level && { level }), backend: shown.renderer.backend, size: [h.box.clientWidth, h.box.clientHeight] };
  if (state.override !== "none") view.override = state.override;
  if (h.ref && shown.drawsIn === "profile") view.profile = { id: h.ref.id, build: h.ref.build, settings: h.settings };
  return view;
}

// the look a panel drew, as a Screenshot's panel names it: its build, <id>:<build>, or three for Spiffa's Three.js
export const shotLook = (h) => (h.ref && h.panel.diagnostics().drawsIn === "profile" ? `${h.ref.id}:${h.ref.build}` : "three");
