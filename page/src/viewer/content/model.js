// A model as the viewer's content (content.js): a version's model file, a candidate or an LOD, drawn in Spiffa's
// own Three.js or the look of a render profile's build, with the kit's override views, a section, As in the game, the
// light copy, Adjust and Stats; its notes are model anchors on Spiffa's own graph (media.js), placed by the server as
// current or outdated. Its state in the viewer is model-view.jsx's, its slots model-slot.jsx's.
import { versionStats } from "../../api.js";
import { screenMedia } from "../../notes/NotesLayer.jsx";
import { firstView } from "../../render/draw.js";
import { planFor } from "../../render/detect.js";
import { candidatesOf } from "../../Verdict.jsx";
import { fitTransform } from "../fit.js";
import { versionLevels } from "../levels.js";
import { reportSource } from "../look.js";
import { placedBounds, placements, placePoint, rowView, unionBounds } from "../lineup.js";
import { hitPin, noteCamera, notePoint, notePose, pinAnchor, pinNode, pinSpot, poseWords, showsPose } from "../media.js";
import { cleanSettings, schemaOf } from "../schema-controls.js";
import { sectionPlane } from "../SectionControl.jsx";
import { uvMeshes } from "../UvLayout.jsx";
import { namedViews, VIEW_GROUPS } from "../views.js";
import { skeletonOf } from "../xray.js";
import { itemLevels } from "./look-files.js";
import { drawnBuild, drawnLevel, openLook, settingsOf, shotLook, viewOf } from "./model-files.js";
import { useModelSlot } from "./model-slot.jsx";
import { Overlay, Side, Tools, useModel } from "./model-view.jsx";

// A version with candidates opens with a panel for each (at most 4; the phone shows 2), unless the address names its
// panels or a source (ui-spec.md section 18, Panels): the view `state` read from `search` with those panels, each
// source named, panel A candidate A, panel B candidate B, and so on, of this asset (asset null) in the view's look
// (profile null). Capture mode (no chrome) opens the address's panels.
function opening(state, { search, version, chrome }) {
  const roles = candidatesOf(version.files).slice(0, 4).map((f) => f.role);
  if (!chrome || roles.length < 2 || new URLSearchParams(search).has("panels") || state.sources.some(Boolean)) return state;
  const sources = state.sources.map((source, i) => (roles[i] ? { asset: null, version: version.number, role: roles[i], profile: null } : source));
  return { ...state, panels: roles.length, sources };
}

// What a model's item (render/panel.js setModels) takes of its version's LOD levels (`lod`, api.Levels; look-files.js
// itemLevels, of its look's files): the level it shows, the one its role names (a level key, ui-spec.md section 18, LOD
// levels) else the level of its file (`url`), drawn at its own file, with every level the panel may draw, which Auto
// (mode 'auto') chooses among; As in the game (`game`) the levels for the look's pickLod, starting from the model file.
// A file that is no level (a candidate) draws alone.
function levelsItem(lod, lookFiles, { role, url, mode, game }) {
  const levels = itemLevels(lod, lookFiles);
  if (game) return { url: lookFiles.model ?? url, lod: "game", ...(levels && { levels }) };
  const level = levels && (levels.find((l) => l.key === role) ?? levels.find((l) => l.file === url));
  if (!level) return {};
  return { url: level.file, levels, level: level.key, ...(mode === "auto" && { lod: "auto" }) };
}

// The model of `source` in view h's panel (content.js load), in the look the slot opens (`look`: panel A's, the
// viewer's; else the source's profile on its version `current`) with the view's settings that look knows, its override
// view and section, and every file of its version the page can load, by role (`lookFiles`, the look's ctx.files), at the
// level its role names (levelsItem); As in the game (`gameRoles`, its model and LOD roles) has a look that chooses LODs
// pick among its levels, and Auto chooses by their rules. Panel A's settings are the address's while it draws the look
// chosen, which the address then keeps alone (Three.js in its place draws its defaults, and the address keeps the
// look's for when it draws); another panel's are the address's while it draws panel A's build (own.likeA), else its
// look's own. Panel A's model's bounds are what Distance and Section measure (own.measured, which takes the address's
// distance), and once it is drawn the address's turntable starts. An override view Spiffa cannot make stops the view
// before the model comes in (null).
async function load(h, source, { signal, open, place, ctx, index, look, current, load: file, lookFiles, gameRoles, filesFor, lineup, standLevels }) {
  const { own } = ctx;
  const opened = await openLook(look, source.profile, current);
  if (signal.aborted) return null;
  const { drawsIn } = planFor(opened);
  const settingsOwn = settingsOf(drawsIn, opened.found);
  const draws = drawnBuild(opened.ref);
  // whether panel A draws the look chosen: the build of a look, or Three.js chosen (not while Three.js draws in place
  // of a look being built, failed, unbuilt or that Spiffa cannot open)
  const chosen = look && (look.ref ? drawsIn === "profile" : look.state === "three" && !look.reason);
  const asked = ctx.view.current.settings;
  const settings = (look ? chosen : own.likeA(draws)) ? cleanSettings(schemaOf(settingsOwn), asked) : {};
  if (chosen && Object.keys(settings).length !== Object.keys(asked).length) own.keepSettings(settings);
  if (look?.ref) reportSource(look.build, opened.found);
  // rules: the look's poseModel poses on top of Spiffa's clips (animation.js)
  Object.assign(h, {
    ref: opened.ref === "three" ? null : opened.ref,
    found: opened.found,
    choosesLods: Boolean(opened.found?.lod),
    rules: drawsIn === "profile" && Boolean(opened.found?.pose),
    settings,
    draws,
    own: settingsOwn,
  });
  const panel = await open(opened, settings);
  if (signal.aborted) return null;
  own.shownOverride(index, "none");
  const { override } = ctx.view.current;
  if (override !== "none") {
    try {
      await panel.setOverride(override);
    } catch (e) {
      if (!signal.aborted) ctx.stop(h, e, override);
      return null;
    }
    own.shownOverride(index, override);
  }
  let info;
  if (lineup) {
    info = await placeLineup(h, panel, lineup, { mode: ctx.view.current.lod, game: ctx.view.current.lod === "game" && h.choosesLods }, signal);
  } else {
    // the model with every file of its version, at its level; As in the game, a look that chooses LODs starts from the
    // model file for its pickLod, and As in the game and Auto give each file they may choose its own role's files for the
    // look (`filesFor`, its own flow map)
    const game = Boolean(gameRoles && h.choosesLods);
    if (game) h.roles = [...new Set([h.role, ...gameRoles])];
    const levelled = levelsItem(current && versionLevels(current), lookFiles, { role: source.role, url: file.url, mode: ctx.view.current.lod, game });
    const item = { id: "model", url: file.url, files: lookFiles, ...levelled, ...(levelled.lod && filesFor && { filesFor }) };
    // the levels the panel draws among (each with its file's role), the one it fixes and, under Auto and As in the game,
    // every one it places, which its pins show at (useNotes.js), and its version's levels (api.Levels)
    Object.assign(h, {
      itemLevels: levelled.levels ?? null,
      level: levelled.level ?? null,
      placing: levelled.lod && levelled.levels ? levelled.levels.map((l) => l.key) : null,
      versionLod: current?.lod ?? null,
    });
    [info] = await panel.setModels([item]);
    // Size (fit.js): the model placed again at the size asked for, its bounds as drawn; its hits and pins stay in its
    // own space (pinPlace places them)
    const { fit } = ctx.view.current;
    const placement = info && fit ? fitTransform(info.bounds, fit) : null;
    h.fit = placement && { kind: fit, placement };
    if (placement && !signal.aborted) {
      [info] = await panel.setModels([{ ...item, ...placement }]);
      info = info && { ...info, bounds: placedBounds(info.bounds, placement) };
    }
  }
  if (signal.aborted || !info) return null;
  h.uvs = uvMeshes(panel.objects());
  // the model's clips and morph names, which the animation bar offers, and whether it has a rig for the X-ray
  Object.assign(h, { clips: info.clips, morphs: info.morphs, rigged: skeletonOf(panel.objects().roots[0]) !== null });
  await place(info);
  if (index === 0) own.measured(info.bounds);
  const { cut, figure } = ctx.view.current;
  if (cut) await panel.setClipping([sectionPlane(cut)], { caps: cut.caps });
  // the 1.8 m figure beside the bounds drawn (model-view.jsx drawFigure)
  h.bounds = info.bounds;
  if (figure) await own.drawFigure(h, true);
  // panel A's stand, of its version's levels (standLevels), nearest first as registered or detected; of plain files,
  // its model and LOD files by their triangles, which its stats read (undefined while they are being made, null once
  // they failed: stand.js orderLevels); `restand` draws the stand the view asks for again, while this load is the
  // panel's, once its levels' order may have changed (model-view.jsx drawStand)
  if (standLevels) {
    const levels = standLevels;
    const triangles = (role) => versionStats(source.asset, source.version, role).then((a) => (a.state === "done" ? a.stats.totals.triangles : a.state === "pending" ? undefined : null));
    const restand = () => {
      const { stand } = ctx.view.current;
      if (signal.aborted || h.stopped || !stand) return;
      own.drawStand(h, stand).then(
        () => !signal.aborted && ctx.say(h.label, h.panel),
        (e) => !signal.aborted && ctx.stop(h, e),
      );
    };
    const ordered = current?.lod && current.lod.source !== "files" ? { levels, complete: true } : null;
    Object.assign(h, { levels, ordering: null, ordered, triangles, restand });
    if (ctx.view.current.stand) await own.drawStand(h, ctx.view.current.stand);
  }
  // a frame the GPU refused (render/gpu-errors.js) stops the view; the model is loaded
  await panel.settle().catch((e) => {
    if (!e?.gpu) throw e;
    ctx.stop(h, e);
  });
  if (index === 0 && !signal.aborted) own.turnIfAsked();
  return info;
}

// A lineup in the panel of view h (ui-spec.md section 28; model-slot.jsx useLineup): every member whose file loads, each
// with every file of its version for the look, at its level (levelsItem; Auto by the view's lod, `mode`) and, As in the
// game (`game`: the view's lod=game on a look that chooses LODs), its own levels for pickLod, which the panel asks for
// each member with that member's size. A row is placed from the members' own bounds (lineup.js placements), so they
// are loaded at the origin first. The host keeps the lineup: each member with its placement and its bounds as placed
// (`box`; a member left out keeps its place in the row, a 1 m one), and `line`, the address's members a note on it
// keeps (none for a lineup file). Answers the first member's info with the row's bounds, which the first view, Distance
// and Section take (null once let go).
async function placeLineup(h, panel, { layout, members, page, line }, { mode, game }, signal) {
  const items = members
    .filter((m) => m.url && !m.out)
    .map((m) => ({
      id: m.id,
      url: m.url,
      files: m.lookFiles,
      ...levelsItem(m.detail && versionLevels(m.detail), m.lookFiles, { role: m.role ?? "model", url: m.url, mode, game: game && Boolean(m.gameRoles) }),
      ...(m.filesFor && { filesFor: m.filesFor }),
    }));
  const infoOf = (infos) => new Map(infos.map((i) => [i.id, i]));
  let shown = new Map();
  if (layout === "row" && items.length) {
    shown = infoOf(await panel.setModels(items));
    if (signal.aborted) return null;
  }
  const placed = placements({ layout, members }, members.map((m) => shown.get(m.id)?.bounds ?? null));
  const at = new Map(members.map((m, i) => [m.id, placed[i]]));
  shown = infoOf(await panel.setModels(items.map((item) => ({ ...item, ...at.get(item.id) }))));
  if (signal.aborted) return null;
  h.lineup = {
    page,
    line,
    members: members.map((m, i) => ({ ...m, placement: placed[i], box: placedBounds(shown.get(m.id)?.bounds ?? null, placed[i]), shown: shown.has(m.id) })),
  };
  const first = members.map((m) => shown.get(m.id)).find(Boolean);
  return { ...(first ?? { clips: [], morphs: [], meshes: [] }), id: "lineup", lineup: true, bounds: unionBounds(h.lineup.members.map((m) => m.box)) };
}

// the file a note is made on ({asset, version, role}: its view's role, else its thread's file, else the model), and
// the members of a lineup (a host's) that show it: its version in that role, or As in the game any role pickLod
// chooses there
const noteFile = (t, anchor = t.anchor) => ({ asset: t.asset, version: t.version, role: anchor.view?.role || t.fileRole || "model" });
const membersShowing = (lineup, at) => lineup.members.flatMap((m, i) => (m.shown && m.asset === at.asset && m.version === at.version && m.roles.includes(at.role) ? [i] : []));
// the file a Screenshot's pin on a lineup's member is on: that member's in its panel's line, null for none
const markFile = (t, mark) => {
  const m = t.anchor.screenshot?.panels[mark.panel]?.line?.[mark.member];
  return m ? { asset: m.asset, version: m.version, role: m.role ?? "model" } : null;
};
// the member of a lineup a pin on the file `at` shows on: the one it was made on (`index`, the anchor's view.member or
// a Screenshot pin's member) while that one shows its file, else the first that shows it (a line that changed since);
// null where none does. Equal members (Four sides) stay apart by their index.
function memberShowing(lineup, at, index) {
  const showing = at ? membersShowing(lineup, at) : [];
  return showing.includes(index) ? index : (showing[0] ?? null);
}
// the drawn file's role of a lineup's member (h a host's lineup member): the one pickLod chose, As in the game
const drawnRole = (h, m) => h.panel.diagnostics().lods[m.id] ?? m.role ?? "model";

// what a note keeps of the panel of view h (model-files.js viewOf), with the Rig X-ray while it is drawn on it, the
// concept picture's opacity while it is on over it (model-view.jsx: the host's `concept`), the size its model is drawn
// at and the figure beside it, the named view chosen, the address's lineup it draws (`line`) and the stand drawn round it
const shownView = (h, state) => ({
  ...viewOf(h, state),
  ...(state.xray && h.rigged && { xray: true }),
  ...(typeof h.concept === "number" && { concept: h.concept }),
  ...(h.fit && { fit: h.fit.kind }),
  ...(state.figure && h.figure && { figure: true }),
  ...(state.preset && { preset: state.preset }),
  ...(h.lineup?.line && { line: h.lineup.line }),
  ...(state.stand && h.panel.diagnostics().stand && { stand: state.stand }),
});

export const model = {
  kind: "model",
  rig: { controls: "orbit" },
  // the notes' words for a model (content.js words)
  words: {
    missed: "Click on the model to pin a note",
    empty: "Nothing shows yet: take the screenshot once the model is in",
    off: "Off the model: what's here",
  },
  // the model's keys are the viewer's own, which url.js reads
  urlKeys: [],
  opening,
  load,
  // the first view of the model, the panel's own (draw.js firstView); of a lineup, its row from the front (lineup.js)
  frame: (info, { aspect }) => (info.lineup ? rowView(info.bounds, aspect) : firstView(info.bounds, aspect)),
  // the named views of the Views Dropdown (views.js): round the model's bounds, sun left, below, and the body views at
  // its rig's joints
  cameras: (info, { skeleton, sun, settings, aspect }) => namedViews(info.bounds, skeleton, sun, settings, aspect),
  camerasLabel: "Views",
  cameraGroups: VIEW_GROUPS,
  // a raycast of Spiffa's own graph of the model (render/panel.js hit); on a lineup the member hit (its index), the point
  // where the member stands (as the pins are), and `own` the point on its model; on a model drawn at another size
  // (h.fit) the point where it is drawn (as its pins are), and `own` the point on its model
  hit(h, x, y) {
    const hit = h.panel.hit(x, y);
    const member = hit && h.lineup ? h.lineup.members.findIndex((m) => m.id === hit.model) : -1;
    if (hit && !h.lineup && h.fit) return { ...hit, own: hit.point, point: placePoint(hit.point, h.fit.placement) };
    if (member < 0) return hit;
    return { ...hit, member, own: hit.point, point: placePoint(hit.point, h.lineup.members[member].placement) };
  },
  // a pin on a lineup's member is a note on that member's version (useNotes.js noteAt)
  noteOn: (hit, h) => (hit.member === undefined ? null : { asset: h.lineup.members[hit.member].asset, version: h.lineup.members[hit.member].version }),
  describe: (anchor) => pinSpot(anchor.pin, anchor.pose),
  // a note keeps the pose its panel shows (animation.js `posed`), none at the rest pose, and the Rig X-ray and concept
  // picture drawn there
  // On a lineup's member, the pin is on its own model, in its file and role (the one the game draws, As in the game),
  // with page the lineup's (its version, or the version on screen with the address's members in view.line) and the
  // member's index in view.member.
  pinAnchor(hit, { camera, view, page, state }) {
    const pose = notePose(view.posed);
    const m = hit.member === undefined ? null : view.lineup.members[hit.member];
    if (!m) return pinAnchor({ hit: { ...hit, point: hit.own ?? hit.point }, file: view.file, camera, view: shownView(view, state), page, pose });
    const shown = { ...shownView(view, state), role: drawnRole(view, m), member: hit.member };
    return pinAnchor({ hit: { ...hit, point: hit.own }, file: m.file, camera, view: shown, page: view.lineup.page, pose });
  },
  // a Screenshot keeps the first panel's pose; a lineup's panel its members in order (`line`, each with the role it
  // draws), which its pins on members name by their index (screenshotMember)
  screenshotAnchor({ camera, view, state, image, panels }) {
    const pose = notePose(view.posed);
    const lineOf = (h) => h.lineup.members.map((m) => ({ asset: m.asset, version: m.version, role: drawnRole(h, m) }));
    return {
      kind: "model",
      camera: noteCamera(camera),
      view: shownView(view, state),
      ...(pose && { pose }),
      screenshot: {
        image,
        panels: panels.map(({ view: h, source, label }) => ({
          label,
          asset: source.asset,
          version: source.version,
          role: h.role,
          ...(drawnLevel(h) && { level: drawnLevel(h) }),
          profile: shotLook(h),
          ...(h.lineup && { line: lineOf(h) }),
        })),
      },
    };
  },
  // a Screenshot's pin on a lineup's member is on that member's own model and file, and names the member
  screenshotPin(hit, { view }) {
    const m = hit.member === undefined ? null : view.lineup.members[hit.member];
    return hitPin({ ...hit, point: hit.own ?? hit.point }, m ? m.file : view.file);
  },
  screenshotMember: (hit) => hit.member,
  // the note being written shows on the panel it was made on, whatever that panel shows now; on a lineup a pin note,
  // and a Screenshot's pin on a member, shows where a member shows its file (pinsOn), a Screenshot's other pins where
  // the lineup stands
  pinPoint(t, source, ctx) {
    if (ctx.draft) return t.anchor.pin?.point ?? null;
    const lineup = ctx.view?.lineup;
    if (lineup && ctx.mark?.member !== undefined) return memberShowing(lineup, markFile(t, ctx.mark), ctx.mark.member) === null ? null : ctx.mark.pin.point;
    if (lineup && !ctx.mark && t.anchor.pin) return memberShowing(lineup, noteFile(t), t.anchor.view?.member) === null ? null : t.anchor.pin.point;
    return notePoint(t, source, ctx);
  },
  // on a lineup a pin note's pin (and the note being written's), and a Screenshot's pin on a member, shows once, on
  // the member it was made on (memberShowing), at that member's place: equal members (Four sides) stay apart
  pinsOn(pins, h) {
    if (!h?.lineup) return pins;
    return pins.flatMap((pin) => {
      if (pin.mark && pin.mark.member === undefined) return [pin];
      let member;
      if (pin.mark) member = memberShowing(h.lineup, markFile(pin.thread, pin.mark), pin.mark.member);
      else if (pin.draft) member = memberShowing(h.lineup, noteFile(pin, pin.anchor), pin.anchor.view?.member);
      else member = memberShowing(h.lineup, noteFile(pin.thread), pin.thread.anchor.view?.member);
      return member === null ? [] : [{ ...pin, member }];
    });
  },
  // a pin shows in front of the surface where the hit at its place is on its node
  pinNode,
  // where a pin shows on the panel of view h now (Pins.jsx place): a pin written at a pose follows its spot of the
  // surface (panel.locate) at the pose shown, and while that is another pose it says the one it was written at; an
  // Outdated or moved pin, one written with no clip on, and one whose node or triangle the model lacks show at their
  // point
  pinPlace(pin, h) {
    const anchor = pin.thread?.anchor ?? pin.anchor;
    const spot = pin.mark ? pin.mark.pin : anchor.pin;
    // on a lineup's member, the spot of its model where the member stands (a Screenshot's pin on no member is where the
    // lineup was); on a model drawn at another size (h.fit), where its spot is drawn
    const m = pin.member === undefined ? null : h?.lineup?.members[pin.member];
    const placement = m ? m.placement : h?.lineup ? null : h?.fit?.placement;
    const placed = (point) => (placement ? placePoint(point, placement) : point);
    if (!anchor.pose || pin.outdated || pin.moved || !spot || !h?.panel || h.stopped || (h.lineup && !m)) return { point: placed(pin.point) };
    const located = h.panel.locate(m ? { ...spot, model: m.id } : spot);
    if (!located) return { point: placed(pin.point) };
    return { point: placed(located.point), written: showsPose(anchor.pose, h.posed) ? null : poseWords(anchor.pose) };
  },
  // a note's marks are in media coordinates of the canvas (media.js), at the note's camera
  media: ({ size }) => screenMedia(size),
  use: useModel,
  useSlot: useModelSlot,
  Tools,
  Overlay,
  Side,
};
