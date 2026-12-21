import { useCallback, useEffect, useRef, useState } from "react";
import { AlertDialog, Button, toast } from "@heroui/react";
import { api, PENDING_POLL, profileBuilds, sentence, setLevels } from "../../api.js";
import { useLocal } from "../../Chrome.jsx";
import { hookStates, WORDS } from "../../render/detect.js";
import { clayWords } from "../../render/panel-kit.js";
import { useMedia } from "../../ui.jsx";
import { isCandidate } from "../../Verdict.jsx";
import { AdjustCard, AdjustLayer, useAdjust } from "../adjust/Adjust.jsx";
import AnimationBar from "../AnimationBar.jsx";
import { ruledOf, useAnimation } from "../animation.js";
import BuildAlert, { buildState } from "../BuildAlert.jsx";
import { LABELS, PANEL_KINDS } from "../compare.js";
import { useConcept } from "../concept.js";
import { figureAt } from "../fit.js";
import { memberOf } from "../lineup.js";
import LineupLabels from "../LineupLabels.jsx";
import { autoLine, levelName, lodRoles, named, versionLevels } from "../levels.js";
import { gameLine } from "../LodControl.jsx";
import { lookWord, useLook } from "../look.js";
import PanelHeader from "../PanelHeader.jsx";
import PickControl from "../PickControl.jsx";
import { PHONE } from "../renderers.js";
import { cleanSettings, schemaOf, settingsChange } from "../schema-controls.js";
import { sectionPlane } from "../SectionControl.jsx";
import { firstStand, orderLevels, STAND_CAMERA, standSpec } from "../stand.js";
import StandReadout from "../StandReadout.jsx";
import StatsPanel from "../StatsPanel.jsx";
import Toolbar, { VIEW_NAMES } from "../Toolbar.jsx";
import { createTurntable } from "../turntable.js";
import { CONCEPT_OPACITY, DISTANCE } from "../url.js";
import UvLayout from "../UvLayout.jsx";
import XrayLayer from "../XrayLayer.jsx";
import { drawnBuild, fileOf, lookKeyOf, lookOf, settingsOf, viewOf } from "./model-files.js";
import { linkedOf } from "../../links.js";

// A model in the viewer (content.js use): panel A's look (the toolbar's Profile: the address's profile, else the
// asset's own, else its kind's default, else Three.js) with its settings, as its header's Dropdown chooses it too;
// another panel's Dropdown chooses its own (on the phone a second game look asks first). The LOD and Distance, Section
// and Turntable drive every panel through the one rig; the animation bar poses every panel with one clock
// (animation.js); the View select's override views, Ortho, the UV layout, Ghost, the Rig X-ray, the concept picture,
// Adjust and Stats; the Alerts of panel A's look being built, failed or with no build; the words each panel says.
// Toolbar.jsx holds the model's controls with the viewer's (Tools), the pin layer the Rig X-ray (Overlay), the right
// column Stats and Adjust's Card (Side).

// the links whose assets' versions a panel may show
const LINKS = ["made_from", "replaces", "part_of", "related"];
// how many of a profile's newest builds a panel's Dropdown offers
const LAST_BUILDS = 10;
// why Ghost is off beside a panel that shows a picture
const GHOST_PICTURE = (label) => `Panel ${label} shows a picture: Ghost draws a model`;
// why the Rig X-ray is off (ui-spec.md section 26)
const NO_RIG = "This model has no rig";
// why the concept picture is off on a panel of more than one model (ui-spec.md sections 26 and 28), and why Stats and
// Adjust are off on a lineup (section 28)
const ONE_MODEL = "Concept pictures show on one model";
const ONE_AT_A_TIME = "One model at a time";
// why Stand is off for a version with no model file (ui-spec.md section 28)
const NO_MODEL = "No model file in this version";
// why Adjust is off while Size draws the model at another size than published (ui-spec.md section 26)
const PUBLISHED_SIZE = "Adjust works at the published size";

// whether the panels' models have a rig (model.js load: each host's `rigged`): true when one has, false when every
// panel's model is in and none has, null while none is in
function riggedOf(hosts) {
  const shown = hosts.filter((h) => h?.panel && !h.stopped && h.clips);
  return shown.some((h) => h.rigged) ? true : shown.length ? false : null;
}

// The concept picture on panel A (ui-spec.md section 26), a layer in its look's own render call: the front picture while
// the camera is on the model's front side (glTF's +z from its bounds' centre), the back one otherwise (none while it
// has no back), fitted to panel A's model's bounds, at `opacity`; none while `pictures` is null. Drawn again after each
// camera panel A drew that changes the side (subscribe); a picture the panel cannot draw stops panel A (stop).
// onDrawn({panel, pictures, opacity, bounds}) tells once this run's first side is drawn over a model with bounds, or
// has failed and stopped panel A.
function useConceptLayer({ panel, pictures, opacity, bounds, subscribe, stop, onDrawn }) {
  // the panel a picture was last set on, which is told to take it off
  const shownOn = useRef(null);
  useEffect(() => {
    if (!panel) return undefined;
    // the side drawn: undefined until this run's first, null for none
    let side;
    let live = true;
    const drawn = { panel, pictures, opacity, bounds };
    const told = () => live && pictures && bounds && onDrawn(drawn);
    const draw = () => {
      const facing = pictures && bounds && (panel.getCamera().position[2] >= centreOf(bounds)[2] ? "front" : "back");
      const picture = facing ? pictures[facing] : null;
      const next = picture ? facing : null;
      if (next === side) return null;
      side = next;
      if (!picture && shownOn.current !== panel) return Promise.resolve();
      shownOn.current = picture ? panel : null;
      return panel.setConcept(picture && { image: picture.image, box: picture.box, side: facing, bounds, opacity }).catch(stop);
    };
    draw().then(told);
    const off = subscribe(draw);
    return () => {
      live = false;
      off();
    };
  }, [panel, pictures, opacity, bounds, subscribe, stop, onDrawn]);
}

// a note's settings that the look on screen knows (`known`, panel.diagnostics().settings); a toast names the others
function knownSettings(settings, known) {
  const dropped = Object.keys(settings).filter((key) => !known.includes(key));
  if (dropped.length) toast.warning("Settings this look does not know were left out", { description: dropped.join(", ") });
  return Object.fromEntries(Object.entries(settings).filter(([key]) => known.includes(key)));
}

// the look a panel other than A is asked to draw, by its source's profile (three, <id>, <id>:<build>, reviewed: the
// build its version was reviewed in, by the profile that build is of once the panel opened it); null while not known
const wantedOf = (profile, h) => (profile === "reviewed" ? (h?.ref?.id ?? profile) : (profile?.split(":")[0] ?? null));

// the centre of bounds {min, max} (null: the origin), and a camera's distance from it, to the step Distance takes
const centreOf = (bounds) => (bounds ? bounds.min.map((v, i) => (v + bounds.max[i]) / 2) : [0, 0, 0]);
const distanceFrom = (bounds, { position }) => Math.round(Math.hypot(...centreOf(bounds).map((c, i) => position[i] - c)) / DISTANCE.step) * DISTANCE.step;

// why As in the game cannot be turned on for the panels' hosts: none draws a look that chooses LODs (null: one does)
const lodsReason = (hosts) => (hosts.some((h) => h?.panel && !h.stopped && h.choosesLods && h.panel.diagnostics().drawsIn === "profile") ? null : WORDS.lod);

// Panel A's stand (ui-spec.md section 28) for `stand` (stand.js; null: none) on the panel of view h: its levels as its
// slot gave them (model.js load), nearest first, the model then its LOD files by falling triangle count. The order is
// kept for the load once every count is known; while one is still to come (stats being made, a server out of reach)
// the stand is drawn in the order known so far, and the counts are read again every PENDING_POLL, the stand drawn again
// (h.restand) each time, until the order is complete. Draws that overlap share one reading of the counts, so they reach
// the panel in the order they were asked. A panel that draws no stand is left as it is (the toolbar says why).
async function drawStand(h, stand) {
  const d = h.panel.diagnostics();
  if (stand ? d.standReason || !h.levels?.length : !d.stand) return;
  const reading = h.ordered ?? (h.ordering ??= orderLevels(h.levels, h.triangles));
  const order = await reading;
  if (h.ordering === reading) {
    h.ordering = null;
    if (order.complete) h.ordered = order;
    else if (!h.reorder) {
      h.reorder = setTimeout(() => {
        h.reorder = null;
        h.restand();
      }, PENDING_POLL);
    }
  }
  await h.panel.setStand(stand && standSpec(stand, order.levels));
}

// The 1.8 m figure (ui-spec.md section 26), a layer in the look's own render call, on the panel of view h: beside its
// bounds as drawn (model.js load), while `on`; a pixels-only look keeps its render call to itself and draws none (the
// Show popover says why). h.figure says whether it is drawn, which a note made there keeps.
function drawFigure(h, on) {
  const drawn = on && Boolean(h.bounds) && h.panel.diagnostics().renderer.kind !== "pixels";
  h.figure = drawn;
  return h.panel.setFigure(drawn ? { at: figureAt(h.bounds) } : null);
}

// The camera's controls a model has (ui-spec.md section 18, Toolbar): Distance, which dollies the camera from panel A's
// model's centre, and the measure of where the camera rests from it; the Turntable, made on the rig at its first use.
// rig is the viewer's rig (a ref), viewRef its view.
function useModelCamera({ rig, viewRef }) {
  // panel A's model's bounds, which a section runs across and Distance measures from, and the camera's distance from
  // their centre once it rests
  const [bounds, setBounds] = useState(null);
  const boundsRef = useRef(null);
  const [restDistance, setRestDistance] = useState(null);
  const turntable = useRef(null);
  const turning = () => (turntable.current ??= createTurntable(rig.current));
  useEffect(() => () => turntable.current?.stop(), []);

  // the camera `distance` metres from panel A's bounds' centre, along the way it looks (Distance)
  const dolly = useCallback(
    (distance) => {
      const centre = centreOf(boundsRef.current);
      const { position, target } = rig.current.get();
      const way = position.map((p, i) => p - target[i]);
      const length = Math.hypot(...way);
      const along = length > 0 ? way.map((v) => v / length) : [0, 0, 1];
      rig.current.set({ position: centre.map((c, i) => c + along[i] * distance), target: centre });
    },
    [rig],
  );

  return {
    bounds,
    restDistance,
    dolly,
    turning,
    // panel A's model is in: Distance and Section measure its bounds, and the address's distance is taken
    measured(next) {
      boundsRef.current = next;
      setBounds(next);
      const { distance } = viewRef.current;
      if (distance !== null) dolly(distance);
    },
    // the camera came to rest at `now`: its distance for Distance; answers how the view the viewer writes keeps it, a
    // camera that rests at another distance leaving the one Distance chose
    rested(now) {
      const away = distanceFrom(boundsRef.current, now);
      setRestDistance(away);
      return (next) => (next.distance !== null && Math.abs(away - next.distance) > DISTANCE.step / 2 ? { ...next, distance: null } : next);
    },
  };
}

// useModel(host) → the model's state in the viewer (content.js use). `host` is the viewer's (Viewer.jsx): its view,
// viewRef and setView, the panels' count, compare mode, hosts, load states and looks (pairs: on the phone they share
// a canvas by their looks), the rig and whether the camera is placed, the version on screen and its asset, and its
// ways (onView, onSource, write, resolved, sourcesFor, say, stop, moved, rested, setWords, again, panelOf, subscribe).
export function useModel(host) {
  const { view, viewRef, count, cmp, version, slug, asset, derived, chrome, size, notesOn, pairs, looks, hosts, rig, placed, hostsChanged, phases } = host;
  const local = useLocal();
  // panel A's look (the toolbar's Profile) and its build's state; the build it draws (drawnBuild; undefined while the
  // look is read), whose other panels draw the view's settings too
  const look = useLook({ asset, version, value: view.profile });
  const buildA = look.state === "loading" ? undefined : drawnBuild(look.ref);
  const buildARef = useRef(buildA);
  buildARef.current = buildA;
  // the game's or Auto's choice panel A reports (diagnostics().lod: {role, farAt, next} or {key, farAt, next}, or null),
  // the key of the level it draws (diagnostics().levels; null while none is known), and why As in the game cannot be
  // turned on (lodsReason: no panel's look chooses LODs; null: it can)
  const [lod, setLod] = useState(null);
  const [shownLevel, setShownLevel] = useState(null);
  const [gameReason, setGameReason] = useState(WORDS.lod);
  const camera = useModelCamera({ rig, viewRef });
  // the settings of what panel A draws, {schema, defaults}: null until it draws, and again once its look changes
  const [drawnSettings, setDrawnSettings] = useState(null);
  const lookKeyA = lookKeyOf(look, view.profile);
  useEffect(() => setDrawnSettings(null), [lookKeyA]);
  // the override view each panel shows ('none': its look), which the View select goes back to when another fails
  const shownOverride = useRef([]);
  const [uvNode, setUvNode] = useState(null);
  // the linked models and images whose versions a panel may show: [{slug, kind, versions}]
  const [linked, setLinked] = useState([]);
  // each profile's last done builds, which the panels' Dropdowns offer: {id: [api.ProfileBuild]}
  const [builds, setBuilds] = useState({});
  // the look a panel's Dropdown chose on the phone beside another game look, while the AlertDialog asks first
  const [asking, setAsking] = useState(null);
  // a note's look and settings, {look, settings}, to check once panel A shows that look (Go to view)
  const settingsToCheck = useRef(null);

  // the version on screen is in panel A's look as the address or the asset chose it, so a panel added shows it as panel
  // A does (its look null while useLook reads the look the address does not name: such a panel waits, and is not
  // written)
  const word = look.state === "loading" && !view.profile ? null : lookWord(view.profile, look);
  const sources = host.sourcesFor(word);
  const many = count > 1;
  const isOnScreen = (source) => source.asset === slug && source.version === version.number;
  // panel A's file, when it shows the version on screen (the box's name, and Stats' role)
  const shownFile = isOnScreen(sources[0]) ? fileOf(version, sources[0].role) : null;
  // whether panel A draws a lineup of the version on screen (ui-spec.md section 28): its lineup file, or the address's
  // line; a lineup's members as the Lineup menu goes on from them (the line, or the file's once panel A has them in);
  // this version as a member, while it has a model file
  const hasParts = version.files.some((f) => f.role === "parts");
  const lined = isOnScreen(sources[0]) && (Boolean(view.line) || version.files.some((f) => f.role === "lineup"));
  const row = view.line ?? (lined ? (hosts.current[0]?.lineup?.members.map(memberOf) ?? null) : null);
  const self = version.files.some((f) => f.role === "model" && !f.missing) ? { asset: slug, version: version.number, ...(view.role !== "model" && { role: view.role }) } : null;
  const replaced = asset?.links?.find((l) => l.type === "replaces" && l.from === slug)?.to ?? null;

  // Adjust: its handles over the panels, its Card beside the viewer; none on a lineup
  const adjust = useAdjust({ allowed: notesOn && !lined && !view.fit, slug, version, sources, hosts: hosts.current, phases, viewOf: (h) => viewOf(h, viewRef.current) });
  // the clips and shapes, one clock for every panel, under the canvas
  const anim = useAnimation({ view, viewRef, onView: host.onView, hosts, hostsChanged, stop: host.stop, moved: host.moved });
  const phone = useMedia(PHONE);
  // the Rig X-ray: why it cannot be on (null: it can), and whether it is drawn
  const rigged = riggedOf(hosts.current);
  const xrayReason = rigged === false ? NO_RIG : null;
  // panel A's stand as it reports it (diagnostics().stand: its look's StandInfo; null while none is drawn), and why its
  // look draws none (diagnostics().standReason); why Stand is off: no model file, a lineup, or that look
  const [standInfo, setStandInfo] = useState(null);
  const [standRefusal, setStandRefusal] = useState(null);
  const standReason = !self ? NO_MODEL : lined ? ONE_AT_A_TIME : standRefusal;

  // the panel's words, for the lines under the canvas: panel A's game's choice while As in the game is on, why a
  // section shows on clay, then its own words; whether any panel's look chooses LODs; and from panel A the settings of
  // what it draws (the viewer has checked that the panel is the label's, on screen)
  const say = useCallback(
    (label, panel) => {
      const h = hosts.current.find((x) => x?.label === label);
      const d = panel.diagnostics();
      const first = label === LABELS[0];
      host.setWords(label, [
        // the game's choice ({role, …}) or Auto's ({key, …}), named as the levels it draws among name them
        ...(first && d.lod?.role ? [gameLine(d.lod)] : []),
        ...(first && d.lod?.key ? [autoLine(d.lod, h?.itemLevels)] : []),
        // the panel's own words for it are not among those it says (render/panel-kit.js; its renderer's kind is the panel's)
        ...(d.section?.shows === "clay" ? [clayWords(d.renderer)] : []),
        ...panel.features().flatMap((row) => (row.key === "note" ? [row.words] : [])),
      ]);
      setGameReason(lodsReason(hosts.current));
      if (!first) return;
      setStandInfo(d.stand);
      setStandRefusal(d.standReason);
      setLod((old) => (old?.role === d.lod?.role && old?.key === d.lod?.key && old?.farAt === d.lod?.farAt && old?.next === d.lod?.next ? old : d.lod));
      setShownLevel(h?.lineup ? null : (d.levels?.model ?? null));
      const drawn = settingsOf(d.drawsIn, h.found);
      setDrawnSettings((old) => (old?.schema === drawn.schema && old?.defaults === drawn.defaults ? old : drawn));
    },
    // setWords is the viewer's own, and hosts its ref
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  // the linked models' and images' versions, read once more than one panel shows (a linked asset of another kind has
  // nothing for a panel: a text compared with the model shows beside the viewer, Asset.jsx)
  const links = asset?.links;
  useEffect(() => {
    if (!chrome || !many || !links?.length) return undefined;
    let live = true;
    // each by its project and slug (links.js name), so two projects' assets of one slug stay two
    const others = [...new Set(linkedOf(slug, links).filter((r) => LINKS.includes(r.type)).map((r) => r.name))];
    const read = (other) =>
      api("GET", `/api/assets/${other}`).then(
        (a) => PANEL_KINDS.includes(a.kind) && { slug: other, kind: a.kind, versions: a.versions.filter((v) => !v.draft) },
        () => null,
      );
    Promise.all(others.map(read)).then((list) => live && setLinked(list.filter(Boolean)));
    return () => {
      live = false;
    };
  }, [chrome, many, links, slug]);

  // each profile's last done builds, read once more than one panel shows, each build once (a recording of bytes Spiffa has
  // is the same build)
  const profileIds = look.profiles?.map((p) => p.id).join(" ") ?? "";
  useEffect(() => {
    if (!chrome || !many || !profileIds) return undefined;
    let live = true;
    for (const id of profileIds.split(" ")) {
      profileBuilds(id, LAST_BUILDS).then(
        (list) => {
          const seen = new Set();
          const done = list.filter((b) => b.state === "done" && !seen.has(b.build) && seen.add(b.build));
          if (live) setBuilds((old) => ({ ...old, [id]: done }));
        },
        () => {},
      );
    }
    return () => {
      live = false;
    };
  }, [chrome, many, profileIds]);

  // Ghost: B's model as a kit layer in A's look (render/panel.js setGhost), while both panels are in; taken off again
  // when the mode or a source changes
  const [a, b] = [hosts.current[0], hosts.current[1]];
  const aPanel = a?.panel ?? null;
  const ghostUrl = cmp === "ghost" && b?.panel ? b.url : null;
  // placed where B's own panel draws it: at the size asked for (Size, fit.js), else as published
  const ghostPlace = ghostUrl && b.fit ? b.fit.placement : null;
  const ghostPlaced = JSON.stringify(ghostPlace);
  // a pixels-only look keeps its render call to itself: no ghost in it; and a picture is no model to draw or draw over
  const pictured = [a, b].find((h) => h?.picture);
  const pixelsA = aPanel?.diagnostics().renderer.kind === "pixels";
  const ghostReason = pictured ? GHOST_PICTURE(pictured.label) : pixelsA ? WORDS.pictures : null;
  const ghosted = useRef(null);
  useEffect(() => {
    const url = ghostReason ? null : ghostUrl;
    if (!aPanel || (!url && ghosted.current !== aPanel)) return;
    ghosted.current = url ? aPanel : null;
    aPanel.setGhost(url ? { id: "ghost", url, ...ghostPlace } : null).then(
      () => host.say(a.label, aPanel),
      (e) => host.stop(a, e),
    );
    // a names aPanel's host; the viewer's say and stop are its own
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [aPanel, ghostUrl, ghostPlaced, ghostReason]);

  // the concept picture over panel A while it shows this asset's model: why it cannot be on (a pixels-only look, more
  // than one model in the panel, the concept's own reasons; null: it can), and drawn while it is on
  const concept = useConcept({ asset, slug, wanted: view.concept !== null });
  const conceptReason = pixelsA ? WORDS.pictures : lined || aPanel?.objects().roots.length > 1 ? ONE_MODEL : concept.reason;
  const conceptOn = view.concept !== null && !conceptReason && sources[0]?.asset === slug;
  // why the 1.8 m figure cannot be on (null: it can)
  const figureReason = pixelsA ? WORDS.pictures : null;
  const stopView = host.stop;
  const stopA = useCallback((e) => stopView(hosts.current[0], e), [stopView, hosts]);
  const [conceptDrawn, setConceptDrawn] = useState(null);
  useConceptLayer({ panel: aPanel, pictures: conceptOn ? concept.pictures : null, opacity: view.concept, bounds: camera.bounds, subscribe: host.subscribe, stop: stopA, onDrawn: setConceptDrawn });
  // while the picture is on and not drawn yet over panel A (its pictures still read, or not drawn at this opacity),
  // panel A's host's `drawing` holds ready() back (automation.js waitReady), so a capture carries the picture; a panel
  // A that stopped (Viewer.jsx stop, which draws the viewer anew) holds nothing back, as its picture may never be drawn
  const conceptWaits =
    conceptOn &&
    !a?.stopped &&
    !(
      conceptDrawn?.panel === aPanel &&
      conceptDrawn.pictures === concept.pictures &&
      conceptDrawn.opacity === view.concept &&
      conceptDrawn.bounds === camera.bounds
    );
  useEffect(() => {
    if (!a || !conceptWaits) return undefined;
    let done;
    const drawing = new Promise((resolve) => (done = resolve));
    a.drawing = drawing;
    return () => {
      if (a.drawing === drawing) a.drawing = null;
      done();
    };
  }, [a, conceptWaits]);
  // panel A's host keeps the opacity while the picture is on over it, which a note made there keeps (model.js)
  useEffect(() => {
    if (a) a.concept = conceptOn ? view.concept : null;
  }, [a, conceptOn, view.concept]);

  // the other panels keep to panel A's settings: one that draws panel A's build draws the view's settings that its look
  // knows, any other its look's own; after a change of the settings, of panel A's look or of the panels (panel A's own
  // are its slot's and onSettings's)
  useEffect(() => {
    if (buildA === undefined) return;
    hosts.current.forEach((h, index) => {
      if (index === 0 || !h?.panel || h.stopped) return;
      const settings = h.draws === buildA ? cleanSettings(schemaOf(h.own), view.settings) : {};
      const change = settingsChange(h.own.defaults ?? {}, h.settings, settings);
      if (!Object.keys(change).length) return;
      h.settings = settings;
      h.panel.setSettings(change).then(
        () => host.say(h.label, h.panel),
        (e) => host.stop(h, e),
      );
    });
    // the viewer's say and stop are its own, and hosts its ref
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [buildA, view.settings, hostsChanged]);

  // the settings of the look Go to view opened that it does not know are left out, once panel A shows that look
  useEffect(() => {
    const asked = settingsToCheck.current;
    const h = hosts.current[0];
    if (!asked || !h?.panel || (h.ref?.id ?? null) !== (asked.look?.id ?? null) || (h.ref?.build ?? null) !== (asked.look?.build ?? null)) return;
    settingsToCheck.current = null;
    const settings = knownSettings(asked.settings, h.panel.diagnostics().settings);
    if (Object.keys(settings).length !== Object.keys(asked.settings).length) host.onView({ settings });
    // onView writes the view
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [hostsChanged]);

  // Stand on: the stand at its defaults, seen from its own camera; off: none
  function turnStand(on) {
    if (!on) {
      host.onView({ stand: null });
      return;
    }
    host.onView({ stand: firstStand((hosts.current[0]?.levels ?? []).filter((l) => l.role !== "model")), preset: null });
    rig.current.set(STAND_CAMERA);
    host.moved(true);
    host.rested(rig.current.get());
  }

  // the owner's change of the version's levels (Keep these levels, Start <Name> here): the page reads the version again
  // on its version.lod (live.js); a refusal is a toast
  const changeLevels = (change) =>
    setLevels(slug, version.number, change).catch((e) => toast.danger("Couldn't change the levels", { description: sentence(e.message) }));

  // any pointer or key input on the canvas box stops the turntable
  const stopTurning = () => viewRef.current.turn && host.onView({ turn: false });

  // the look chosen in the Profile select, panel A's Dropdown or by Use Three.js: panel A's new look starts from its own
  // settings
  const onLook = (profile) => host.onView({ profile, settings: {} });
  // a look chosen for the panel of that index, in its header's Dropdown or, for panel A, the toolbar's Profile: on the
  // phone a second game look beside another panel's asks first in the AlertDialog (two renderers, and the paint loads
  // twice), as the panels of two looks share no canvas (renderers.js)
  const setLook = (index, profile) => (index === 0 ? onLook(profile) : host.onSource(index, { ...sources[index], profile }));
  function chooseLook(index, profile) {
    const [next, own, other] = [lookOf(profile, version), looks[index], looks[1 - index]];
    if (pairs && next && other && next !== other && next !== own) setAsking({ index, profile });
    else setLook(index, profile);
  }

  // the Settings popover's next settings (those that differ from the defaults of what panel A draws): into the address,
  // and what changed to panel A (the other panels of its build follow them)
  function onSettings(settings) {
    const before = viewRef.current.settings;
    host.onView({ settings });
    const h = hosts.current[0];
    // what panel A draws, which a pin made on it records (viewOf)
    if (h?.panel) h.settings = settings;
    h?.panel?.setSettings(settingsChange(drawnSettings?.defaults ?? {}, before, settings)).then(
      () => host.say(h.label, h.panel),
      (e) => host.stop(h, e),
    );
  }

  // panel A as the profile popover tells of it, read as it opens: {rows, backend, metaSource}
  const about = () => {
    const h = hosts.current[0];
    if (!h?.panel) return null;
    return { rows: h.panel.features(), backend: h.panel.diagnostics().renderer.backend, metaSource: h.found?.meta?.source };
  };

  // what spiffaViewer.info() tells of the panel of view h (docs/automation.md): the level it draws and its version's
  // levels, the look asked for and the one drawing, its build, its hooks, its sun, its probes and its models; `alert`, for a panel
  // drawn in Three.js in place of the look asked for (its probe, or a look Spiffa cannot open), the words that say why
  function info(h, index, source) {
    const d = h?.panel && !h.picture ? h.panel.diagnostics() : null;
    const drawing = d?.drawsIn === "profile" ? h.ref : null;
    const wanted = index === 0 ? (look.state === "loading" ? null : (look.choice?.id ?? "three")) : wantedOf(source.profile, h);
    const ruled = drawing && h.found?.ruled ? ruledOf(h) : null;
    const levels = h?.versionLod;
    return {
      level: d && !h.lineup ? (d.levels?.model ?? null) : null,
      levels: levels ? levels.levels.map((l) => ({ key: l.key, label: levelName(l), file: l.file, source: levels.source })) : [],
      wanted,
      profile: drawing ? drawing.id : "three",
      build: drawing?.build ?? null,
      copy: drawing?.args.copy ?? null,
      source: drawing ? (h.found?.meta?.source ?? null) : null,
      hooks: hookStates(h?.found, { drawsIn: d?.drawsIn ?? "three", probes: d?.probes ?? {} }),
      sun: d?.sun?.direction ?? null,
      // the behaviour probes' answers (render-profiles.md), by probe: {ok, words, error?}
      probes: d?.probes ?? null,
      models: d ? h.panel.models().map((m) => ({ ...m, ...(ruled && { ruledMorphs: ruled }) })) : [],
      alert: d && !drawing && wanted !== "three" ? (d.words.at(-1) ?? null) : null,
    };
  }

  // the candidate a panel shows of the version on screen, which its header picks (null: none)
  const candidateOf = (source) => (isOnScreen(source) && isCandidate(source.role) ? version.files.find((f) => f.role === source.role) : null);
  const uvList = hosts.current[0]?.uvs ?? null;

  return {
    look,
    local,
    word,
    adjust,
    ghostReason,
    // the box's name: panel A's file, when it shows the version on screen
    label: `3D view: ${shownFile ? `${shownFile.role}, ${shownFile.name}` : `${count} panels`}`,
    // the box's keys, in this order: N, O, T, Space (A/B flip), then in Adjust W, E, R, then K while there are clips,
    // X while a model has a rig, C while a linked concept picture can be on
    keys: ({ pin, flip }) => [pin, "O", "T", flip, adjust.on && "W E R", anim.clips.length > 0 && "K", rigged && "X", concept.linked && !conceptReason && "C"],
    // the Rig X-ray over each panel (Overlay)
    xray: view.xray && !xrayReason,
    say,
    // a named view's settings (views.js: Below turns a look's ground off), as Settings sets them
    settings: onSettings,
    // what the model's slots share (model-slot.jsx, model.js load)
    drawStand,
    drawFigure,
    shownOverride: (index, kind) => (shownOverride.current[index] = kind),
    measured: camera.measured,
    // panel A is drawn: the address's turntable turns
    turnIfAsked: () => viewRef.current.turn && camera.turning().start(),
    // whether a panel that draws `build` draws panel A's, and with it the view's settings
    likeA: (build) => build === buildARef.current,
    // panel A's settings that its look knows: the address keeps only those
    keepSettings(settings) {
      viewRef.current = { ...viewRef.current, settings };
      host.setView(viewRef.current);
      host.write(viewRef.current);
    },
    // the panels changed: whether a panel left chooses LODs
    panelsChanged: () => setGameReason(lodsReason(hosts.current)),
    // the rig rests once before anything is placed, at its origin; and after each of the turntable's steps (a set at
    // once), which are not rests: the camera it stops at is one at rest (react)
    resting: () => !camera.turning().running,
    rested: camera.rested,
    // any pointer or key input on the canvas box (a key event; none: a press or the wheel, or a picture to be taken)
    // stops the turntable, but its own key T
    input(e) {
      if (!(e && (e.key === "t" || e.key === "T"))) stopTurning();
    },
    // the pointer over a panel (its index; null: none), and a press on one: the panel Adjust's handles show on
    point: (index) => adjust.on && adjust.point(index),
    leave: () => adjust.point(null),
    press: (index) => adjust.on && adjust.press(index),
    // the viewer's keys a model takes (ui-spec.md section 18): in Adjust W, E, R and Esc, else O ortho, T turntable,
    // X the Rig X-ray and C the concept picture (at its default opacity) while each can be on, and the animation's K
    // and arrows
    key(name, e) {
      if (adjust.key(e)) return true;
      if (name === "o") host.onView({ ortho: !viewRef.current.ortho });
      else if (name === "t") host.onView({ turn: !viewRef.current.turn });
      else if (name === "x" && !xrayReason) host.onView({ xray: !viewRef.current.xray });
      else if (name === "c" && !conceptReason) host.onView({ concept: viewRef.current.concept === null ? CONCEPT_OPACITY : null });
      else return anim.key(name);
      return true;
    },
    // the file the address names now (role: a model file picked in the side panel's Files, Back or Forward), with Auto
    // or As in the game (lod): a level shows on every panel, as the LOD select chooses one; any other file on panel A
    // alone, so a comparison's other panels stay
    showRole(role, lod) {
      const level = versionLevels(version).levels.some((l) => l.key === role);
      const sources = viewRef.current.sources.map((s, i) => (s && (level || i === 0) ? { ...s, role } : s));
      host.onView({ role, lod, sources });
    },
    // a change of the view (Viewer.jsx onView), written already: to the panels or the rig
    react(patch, next) {
      if ("override" in patch) {
        const kind = next.override;
        hosts.current.forEach((h, index) => {
          if (!h?.panel) return;
          h.panel.setOverride(kind).then(
            () => {
              if (hosts.current[index] === h) shownOverride.current[index] = kind;
              host.say(h.label, h.panel);
            },
            (e) => host.stop(h, e, kind),
          );
        });
      }
      if ("ortho" in patch) rig.current.setProjection(next.ortho ? "orthographic" : "perspective");
      if ("figure" in patch) {
        hosts.current.forEach((h) => {
          if (!h?.panel || h.stopped) return;
          drawFigure(h, next.figure).then(
            () => host.say(h.label, h.panel),
            (e) => host.stop(h, e),
          );
        });
      }
      if ("stand" in patch) {
        const h = hosts.current[0];
        if (h?.panel && !h.stopped) {
          drawStand(h, next.stand).then(
            () => host.say(h.label, h.panel),
            (e) => host.stop(h, e),
          );
        }
      }
      // another lineup (or none), or the model at another size (its slot loads it anew), opens at its own first view,
      // unless a camera is set with it (Go to view)
      if ("line" in patch || "fit" in patch) placed.current = false;
      if ("distance" in patch && next.distance !== null) camera.dolly(next.distance);
      if ("cut" in patch) {
        const { cut } = next;
        hosts.current.forEach((h) => {
          if (!h?.panel) return;
          h.panel.setClipping(cut ? [sectionPlane(cut)] : [], { caps: cut?.caps }).then(
            () => host.say(h.label, h.panel),
            (e) => host.stop(h, e),
          );
        });
      }
      if ("turn" in patch) {
        camera.turning()[next.turn ? "start" : "stop"]();
        // where the turntable stopped is a camera at rest (its steps are not)
        if (!next.turn && placed.current) {
          host.moved(true);
          host.rested(rig.current.get());
        }
      }
    },
    // an override view a panel could not make: the View select and the address go back to the one it showed
    stopped(index, override) {
      if (!override || viewRef.current.override !== override) return null;
      return { override: shownOverride.current[index] ?? "none" };
    },
    // what a view that stopped on an override view says (the viewer says a frame that failed)
    stoppedWords: ({ override, message }) => override && `Spiffa couldn't show ${VIEW_NAMES[override]}: ${sentence(message)}`,
    // Go to this note's view, the model's part: the note's projection, override view, Rig X-ray, concept picture, Size,
    // figure, named view, lineup and stand, its pose (the animation's goTo), its file on the panel of `index` (through
    // the panel's source, as the LOD sets a file: panel A's is the toolbar's too), and on panel A its look with the
    // look's settings; settings the look does not know are left out, with a toast. Answers {patch (for onView), anew
    // (panel A draws again for the settings)}.
    goTo({ camera: at, view: then = {}, pose }, index) {
      const h = hosts.current[index];
      anim.goTo(pose, index);
      const patch = {};
      const ortho = at.projection === "orthographic";
      if (ortho !== viewRef.current.ortho) patch.ortho = ortho;
      const override = then.override ?? "none";
      if (override !== viewRef.current.override) patch.override = override;
      const xray = then.xray === true;
      if (xray !== viewRef.current.xray) patch.xray = xray;
      const conceptThen = then.concept ?? null;
      if (conceptThen !== viewRef.current.concept) patch.concept = conceptThen;
      const fitThen = then.fit ?? null;
      if (fitThen !== viewRef.current.fit) patch.fit = fitThen;
      const figureThen = then.figure === true;
      if (figureThen !== viewRef.current.figure) patch.figure = figureThen;
      const presetThen = then.preset ?? null;
      if (presetThen !== viewRef.current.preset) patch.preset = presetThen;
      const lineThen = then.line ?? null;
      if (JSON.stringify(lineThen) !== JSON.stringify(viewRef.current.line)) patch.line = lineThen;
      const standThen = then.stand ?? null;
      if (JSON.stringify(standThen) !== JSON.stringify(viewRef.current.stand)) patch.stand = standThen;
      const { sources: given } = viewRef.current;
      const onPanel = host.resolved({ ...viewRef.current, panels: count }).sources[index];
      // the note's level (a level key, which the address's role names), else its file
      const role = then.level ?? then.role;
      if (role && onPanel && role !== onPanel.role) {
        if (index === 0) patch.role = role;
        // panel A's source, while the address names none, shows the toolbar's file; another panel's is named, so that
        // only it changes
        if (given[index] || index > 0) patch.sources = given.map((s, i) => (i === index ? { ...(s ?? onPanel), role } : s));
      }
      let anew = false;
      if (index === 0) {
        const wanted = then.profile ?? null;
        const shown = h?.ref ?? null;
        if (wanted ? shown?.id !== wanted.id || shown.build !== wanted.build : shown) {
          // another look: its panel opens anew, and its settings are checked once it is on screen; a note taken in
          // Three.js names it, as no look in the address is the asset's own
          Object.assign(patch, { profile: wanted ? `${wanted.id}:${wanted.build}` : "three", settings: wanted?.settings ?? {} });
          settingsToCheck.current = { look: wanted, settings: patch.settings };
        } else if (wanted && h.panel) {
          const settings = knownSettings(wanted.settings ?? {}, h.panel.diagnostics().settings);
          anew = JSON.stringify(settings) !== JSON.stringify(viewRef.current.settings);
          if (anew) patch.settings = settings;
        }
      }
      return { patch, anew };
    },
    // above the canvas box: the Alerts of panel A's look being built, failed or with no build, and that state as the
    // panel's over the one it draws in Three.js (Panels.jsx PanelSlot; docs/automation.md)
    alerts: !size && <BuildAlert look={look} onThree={() => onLook("three")} />,
    panelState(index) {
      const shown = index === 0 ? buildState(look) : null;
      return shown && { state: shown.state, alert: shown.title };
    },
    // spiffaViewer's (Viewer.jsx): what info() tells of a panel, the clock's t and play now, the clip keys setView set,
    // and a step of the clock
    info,
    live: anim.live,
    animate: anim.fromView,
    step: anim.step,
    // a panel's header while more than one panel shows: its source, its LOD and look, a candidate's Pick
    header:
      asset &&
      ((index, source, picture, roles) => (
        <PanelHeader
          label={LABELS[index]}
          source={source}
          asset={asset}
          version={version}
          linked={linked}
          levels={roles}
          picture={picture}
          look={index === 0 ? word : source.profile}
          looks={{ profiles: look.profiles, builds, reviewed: isOnScreen(source) && Boolean(version.build) }}
          onSource={(next) => host.onSource(index, next)}
          onLook={(profile) => chooseLook(index, profile)}
          pick={candidateOf(source) && !lined && <PickControl slug={slug} version={version} file={candidateOf(source)} />}
          note={anim.note(hosts.current[index])}
        />
      )),
    // under the canvas: the animation bar, and the stand's line while one is drawn
    below: (
      <>
        <AnimationBar anim={anim} view={view} phone={phone} />
        {view.stand && standInfo && <StandReadout info={standInfo} />}
      </>
    ),
    // over a panel, under the notes layer: panel A's UV layout
    under: (index) => index === 0 && chrome && view.uv && uvList?.length > 0 && <UvLayout meshes={uvList} selected={uvNode} onSelect={setUvNode} />,
    // over the pins: Adjust's handles
    over: (index) => adjust.on && <AdjustLayer adjust={adjust} index={index} panelOf={host.panelOf[index]} subscribe={host.subscribe} />,
    // on the phone, a second game look asks first
    dialog: (
      <AlertDialog.Backdrop isOpen={Boolean(asking)} onOpenChange={(isOpen) => !isOpen && setAsking(null)} isKeyboardDismissDisabled={false}>
        <AlertDialog.Container placement="center">
          <AlertDialog.Dialog className="sm:max-w-[400px]">
            <AlertDialog.CloseTrigger />
            <AlertDialog.Header>
              <AlertDialog.Icon status="warning" />
              <AlertDialog.Heading>Two looks on a phone</AlertDialog.Heading>
            </AlertDialog.Header>
            <AlertDialog.Body>
              <p className="text-sm text-muted">Two renderers, and the paint loads twice.</p>
            </AlertDialog.Body>
            <AlertDialog.Footer>
              <Button slot="close" variant="tertiary">
                Cancel
              </Button>
              <Button
                onPress={() => {
                  setLook(asking.index, asking.profile);
                  setAsking(null);
                }}
              >
                Load both
              </Button>
            </AlertDialog.Footer>
          </AlertDialog.Dialog>
        </AlertDialog.Container>
      </AlertDialog.Backdrop>
    ),
    // the toolbar's model controls (Tools)
    toolbar: {
      uvReason: uvList?.length === 0 ? "This model has no UVs" : null,
      ghostReason,
      look,
      version,
      onLook: (profile) => chooseLook(0, profile),
      about,
      settings: { look: drawnSettings, ui: look.profile?.ui, values: view.settings, onChange: onSettings },
      // the LOD select, Auto, As in the game and Distance (LodControl.jsx): a level chosen there is every panel's; the
      // owner's Keep these levels and Start <Name> here change the version's levels, which the page then reads again
      lod: {
        lod: versionLevels(version),
        gameReason,
        farAt: lod?.farAt ?? null,
        distance: view.distance ?? camera.restDistance ?? DISTANCE.min,
        shown: isOnScreen(sources[0]) ? (shownLevel ?? view.role) : null,
        owner: chrome,
        onKeep: () => changeLevels({ keep: "detected" }),
        onStart: (key, metres) => changeLevels({ from: { [key]: metres } }),
      },
      onLod: (patch) => host.onView("role" in patch ? { ...patch, sources: viewRef.current.sources.map((s) => s && { ...s, role: patch.role }) } : patch),
      bounds: camera.bounds,
      show: {
        xray: { on: view.xray, reason: xrayReason, onChange: (xray) => host.onView({ xray }) },
        concept: {
          opacity: view.concept,
          reason: conceptReason,
          onChange: (on) => host.onView({ concept: on ? CONCEPT_OPACITY : null }),
          onOpacity: (concept) => host.onView({ concept }),
        },
        figure: { on: view.figure, reason: figureReason, onChange: (figure) => host.onView({ figure }) },
        fit: { value: view.fit, reason: lined ? ONE_AT_A_TIME : null, onChange: (fit) => host.onView({ fit }) },
      },
      // Adjust, while the version has a parts file: on a lineup, off with its reason
      adjust: (lined || view.fit) && hasParts && notesOn ? { on: false, reason: lined ? ONE_AT_A_TIME : PUBLISHED_SIZE, onChange() {} } : adjust.button,
      // the Lineup Dropdown (LineupMenu.jsx), whose row goes into the address, seen from its own first view
      lineup: { row, self, draft: version.draft, lineupFile: version.files.some((f) => f.role === "lineup"), replaces: replaced, line: Boolean(view.line), onLine: (line) => host.onView({ line, camera: null, preset: null }) },
      // Stand (StandControl.jsx): the levels' fields named by the levels drawn, nearest first, else by the LOD select's
      stand: {
        stand: view.stand,
        reason: standReason,
        roles: (standInfo?.levels.map((l) => l.role) ?? lodRoles(version)).slice(1),
        wind: standInfo ? standInfo.wind : null,
        windNote: standInfo?.windNote ?? null,
        onStand: turnStand,
        onChange: (stand) => host.onView({ stand }),
      },
    },
    // the right column: Stats, of the level panel A draws while the version's levels are more than its files (a missing
    // file has none; a lineup says why it has none), and Adjust's Card
    side: { slug, version, derived, shownFile, many, statsReason: lined ? ONE_AT_A_TIME : null, level: named(version.lod) && isOnScreen(sources[0]) ? shownLevel : null },
  };
}

// The viewer's toolbar for a model (ui-spec.md section 18, Toolbar.jsx): the model's controls (own.toolbar) and the
// viewer's (host: the view as it shows, onView, phone, Pin, Notes and Screenshot)
export function Tools({ own, host }) {
  return <Toolbar {...own.toolbar} {...host} />;
}

// What a model draws over a panel, in its pin layer (content.js Overlay): the Rig X-ray while it is on, and a lineup's
// floating names
export function Overlay({ own, view, panelOf, subscribe }) {
  return (
    <>
      {own.xray && <XrayLayer panelOf={panelOf} subscribe={subscribe} />}
      {view?.lineup && <LineupLabels lineup={view.lineup} panelOf={panelOf} subscribe={subscribe} />}
    </>
  );
}

// The right column's cards for a model: Stats, and Adjust's Card while Adjust is on (host.onSent(thread, index) after
// its Send)
export function Side({ own, host }) {
  const { slug, version, derived, shownFile, many, statsReason, level } = own.side;
  const shown = level && version.lod.levels.find((l) => l.key === level);
  return (
    <>
      {!shownFile?.missing && (
        <StatsPanel slug={slug} version={version} role={shownFile?.role ?? "model"} level={shown ? { key: shown.key, name: levelName(shown) } : null} derived={derived} reason={statsReason} />
      )}
      {own.adjust.on && <AdjustCard adjust={own.adjust} many={many} onSent={host.onSent} />}
    </>
  );
}
