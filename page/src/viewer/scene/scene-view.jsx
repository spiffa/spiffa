import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Chip, Description, Header, Label, ListBox, ScrollShadow, Select, toast, ToggleButton, ToggleButtonGroup, Toolbar as Bar } from "@heroui/react";
import { api } from "../../api.js";
import { threeSettings, threeSettingsSchema } from "../../render/defaults.js";
import { versionWords } from "../../VersionPicker.jsx";
import { SLOTS } from "../bookmarks.js";
import { LABELS, MODES_OF } from "../compare.js";
import { settingsChange } from "../schema-controls.js";
import SettingsPopover from "../SettingsPopover.jsx";
import { CompareControl, PanelsControl } from "../CompareControls.jsx";
import { AdjustLayer } from "./AdjustProp.jsx";
import { adjustAnchor, areaAnchor, noteContext, noteMode, spanAnchor } from "./anchors.js";
import { cameraGroups, isCameraId, modeOf, NOT_IN_DATA } from "./cameras.js";
import { drawListLabel, drawListOf, drawListsOf, heightAt } from "./drawlist.js";
import { LayersMenu, LayersOverlay } from "./Layers.jsx";
import { layerDefs, layersAddress, layersOn, rolesOf } from "./overlays.js";
import { hitScene } from "./pick.js";
import Readout, { createReadout, readoutWords } from "./Readout.jsx";
import SceneShapes from "./SceneShapes.jsx";
import { NO_PATH, NotesControls, ToolGroup } from "./SceneTools.jsx";
import SeedStrip from "./SeedStrip.jsx";

// A scene in the viewer (content.js use; ui-spec.md sections 19 and 20): Map or 3D (the address's mode, key M), each
// its own controls on the viewer's one rig, which change live; the named cameras (the host's preset, chosen in its
// Cameras Dropdown, each in its own mode); the layers drawn over each panel; the seed strip of the version's draw
// lists; Settings, the Three.js default's with the scene's own light in place of Spiffa's neutral light; the readout
// under the pointer, and the lines of the kits that did not load and of the unmapped props, under the canvas. A scene
// compares with 2 panels at most, each a version or a draw list of its asset. Its notes' tools (the address's tool): Look selects a prop,
// Pin is the viewer's Pin mode, Span takes two clicks by the path (on a scene with one), Area a click for each corner (Enter, or a click on
// the first, closes it; Backspace takes the last back, Esc drops it), Adjust starts on the prop selected in Look; each
// note is the viewer's (content.js use's host.note), drawn with its shapes over the panel (SceneShapes.jsx).

// the Three.js settings a scene draws with: Spiffa's neutral light off, the scene's own lights in its place
export const SCENE_SETTINGS = { ...threeSettings, environment: false };
const SETTINGS = { schema: threeSettingsSchema, defaults: SCENE_SETTINGS };
// why a scene has no Ghost
const NO_GHOST = "Ghost draws a model: compare scenes with Wipe or A/B flip";
// the tools the address names (tool=…; none is Look)
const TOOL_IDS = ["pin", "span", "area", "adjust"];
// how near the path's edge a span's first click must be, in metres (internal/scene NearPath); the shortest span; how
// near an area's first corner on the screen a click closes it, in CSS pixels
const NEAR_PATH = 15;
const SHORTEST_SPAN = 0.5;
const CLOSE = 10;
// an Adjust as it starts: no change
const NO_CHANGE = { along: 0, toward: 0, turn: 0 };
// a point on the ground kept to a centimetre
const cm = (v) => Math.round(v * 100) / 100 + 0;

// a camera of a note, a bookmark or the address that the data does not define, in words
const cameraMissing = (id) => `${id}: ${NOT_IN_DATA}`;

// A panel's header while 2 panels show (ui-spec.md section 18, Panels): its label Chip, and its source: another version
// of the asset (in the panel's draw list's role), or a draw list of the version on screen
function SceneHeader({ index, source, asset, version, onSource }) {
  const label = LABELS[index];
  const others = asset.versions.filter((v) => v.number !== version.number && (!v.draft || v.number === source.version));
  const onScreen = source.asset === asset.slug && source.version === version.number;
  const selected = onScreen ? `list:${drawListOf(version, source.role)?.role}` : `version:${source.version}`;
  const choose = (key) => {
    if (key === null || key === selected) return;
    const [kind, value] = [String(key).slice(0, String(key).indexOf(":")), String(key).slice(String(key).indexOf(":") + 1)];
    onSource(kind === "list" ? { ...source, asset: asset.slug, version: version.number, role: value } : { ...source, asset: asset.slug, version: Number(value) });
  };
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Chip size="sm" variant="secondary" className="shrink-0">
        <Chip.Label>{label}</Chip.Label>
      </Chip>
      <Select aria-label={`Panel ${label} source`} selectedKey={selected} onSelectionChange={choose} className="w-44 max-w-full min-w-0">
        <Select.Trigger className="h-8 min-h-0 items-center py-0">
          <Select.Value />
          <Select.Indicator />
        </Select.Trigger>
        <Select.Popover className="w-72">
          <ListBox aria-label={`Panel ${label} sources`}>
            <ListBox.Section>
              <Header>{`v${version.number}`}</Header>
              {drawListsOf(version).map((f) => (
                <ListBox.Item key={f.role} id={`list:${f.role}`} textValue={`v${version.number} · ${drawListLabel(f.role)}`}>
                  <Label elementType="span">{drawListLabel(f.role)}</Label>
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox.Section>
            {others.length > 0 && (
              <ListBox.Section>
                <Header>Versions</Header>
                {others.map((v) => (
                  <ListBox.Item key={v.number} id={`version:${v.number}`} textValue={`v${v.number}`}>
                    <div className="flex min-w-0 flex-col">
                      <Label elementType="span">{`v${v.number}`}</Label>
                      <Description>{versionWords(v)}</Description>
                    </div>
                    <ListBox.ItemIndicator />
                  </ListBox.Item>
                ))}
              </ListBox.Section>
            )}
          </ListBox>
        </Select.Popover>
      </Select>
    </div>
  );
}

// useScene(host) → the scene's state in the viewer (content.js use); `host` is the viewer's (Viewer.jsx)
export function useScene(host) {
  const { view, viewRef, hosts, rig, placed, count, version, asset, subscribe, notesOn, note } = host;
  const mode = view.mode === "3d" ? "3d" : "map";
  const tool = TOOL_IDS.includes(view.tool) ? view.tool : null;
  // the prop selected in Look ({index (its panel's), id}), the span or the area being made ({kind: "span", index,
  // along, side}: its first click; {kind: "area", index, corners}), and the Adjust started here (its draft's key)
  const [selected, setSelected] = useState(null);
  const [progress, setProgress] = useState(null);
  const [adjustKey, setAdjustKey] = useState(null);
  const adjusting = useSyncExternalStore(api.drafts.subscribe, () => Boolean(adjustKey && api.drafts.peek(adjustKey)));
  // panel A's host once its draw list is in: its draw list, cameras and magenta boxes
  const a = hosts.current[0]?.drawList ? hosts.current[0] : null;
  // the ground a 3D camera stays above, panel A's; and the rig of each mode, the one on screen given to the viewer
  const ground = useRef(null);
  ground.current = a?.drawList ?? null;
  const floor = useCallback((x, z) => (ground.current ? heightAt(ground.current, x, z) : -Infinity), []);
  const rigOf = (m) => (m === "map" ? { controls: "map" } : { controls: "orbit", floor });
  // the mode the rig has now: the address's when the viewer made it
  const rigMode = useRef(mode);
  // the layers on: the address's, else the data's that are on by default (overlays.js layersOn)
  const shownList = a?.drawList ?? null;
  const layers = useMemo(() => layersOn(shownList, view.layers ?? null), [shownList, view.layers]);
  // the definitions of panel A's cameras, once its draw list is in (cameras.js cameraDefs)
  const defs = a?.cameraDefs ?? null;
  const knows = (id) => Boolean(defs?.some((d) => d.id === id));

  // the readout of the spot under the pointer ({index, x, y}: its panel and the point on it, Viewer.jsx panelAt), read
  // once a display frame, and again after each camera a panel drew; and the spot itself ({index, hit}), in a store of
  // the same kind, which the span or area being made follows (SceneShapes.jsx)
  const readout = useMemo(() => createReadout(), []);
  const hover = useMemo(() => createReadout(), []);
  const pointer = useRef(null);
  const frame = useRef(0);
  const read = useCallback(() => {
    frame.current ||= requestAnimationFrame(() => {
      frame.current = 0;
      const at = pointer.current;
      const hit = at && hitScene(hosts.current[at.index], at.x, at.y);
      readout.set(at ? (hit ? readoutWords(hit) : null) : null);
      hover.set(at && hit ? { index: at.index, hit } : null);
    });
  }, [hosts, readout, hover]);
  useEffect(() => subscribe(() => pointer.current && read()), [subscribe, read]);
  useEffect(() => () => cancelAnimationFrame(frame.current), []);

  // the Adjust started here is over once its draft is gone (sent or cancelled): the tool goes back to Look
  useEffect(() => {
    if (!adjustKey || adjusting) return;
    setAdjustKey(null);
    if (viewRef.current.tool === "adjust") host.onView({ tool: null });
    // host.onView writes the view as it is then
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [adjustKey, adjusting]);

  // a tool chosen (Look: none): what was begun is dropped, and the prop selected in Look stays only for Adjust
  const setTool = (next) => host.onView({ tool: next === "look" ? null : next });
  // a mode or a named camera chosen: the rig's controls for the mode, and its camera (the named one, else the mode's
  // first: the map or the overview), once panel A's draw list is in; a named camera chosen in another mode than its
  // own (an orthographic one's Map, any other's 3D) changes the mode first. A bookmark's number (1–9, bookmarks.js
  // SLOTS) names no camera: its recall has already set its mode and camera (Go to view), so it moves nothing here
  function react(patch, next) {
    if ("tool" in patch) {
      setProgress(null);
      if (patch.tool && patch.tool !== "adjust") setSelected(null);
    }
    // a preset dropped (null) moves nothing: the camera stays where it is
    const slot = SLOTS.includes(patch.preset);
    if (!("mode" in patch) && (!("preset" in patch) || slot || patch.preset === null)) return;
    const named = SLOTS.includes(next.preset) ? null : next.preset;
    const namedMode = named && (modeOf(hosts.current[0]?.cameraDefs ?? null, named) === "map" ? null : "3d");
    if (named && "preset" in patch && namedMode !== (next.mode === "3d" ? "3d" : null)) {
      host.onView({ mode: namedMode });
      return;
    }
    const r = rig.current;
    if (!r) return;
    const nextMode = next.mode === "3d" ? "3d" : "map";
    if (nextMode !== rigMode.current) {
      rigMode.current = nextMode;
      r.setControls(rigOf(nextMode));
      r.setProjection(nextMode === "map" ? "orthographic" : "perspective");
    }
    const cameras = hosts.current[0]?.cameras;
    const camera = cameras && ((named && cameras[named]) || (nextMode === "map" ? cameras.map : cameras.overview));
    if (!camera) return;
    placed.current = true;
    r.set(camera);
  }

  // panel A's draw list in: the address's named camera in its own mode, as the data defines it (the address opened in
  // Spiffa's guess, content.js opening), or, where the data defines no camera of that id, dropped, with why
  useEffect(() => {
    const named = viewRef.current.preset;
    if (!defs || !named || SLOTS.includes(named)) return;
    if (!knows(named)) {
      toast(cameraMissing(named));
      host.onView({ preset: null });
      return;
    }
    const want = modeOf(defs, named);
    if (want !== (viewRef.current.mode === "3d" ? "3d" : "map")) host.onView({ mode: want === "3d" ? "3d" : null });
    // once for each draw list panel A takes in
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [defs]);

  const onMode = (m) => host.onView({ mode: m === "3d" ? "3d" : null, preset: null });
  // the draw list `role` on every panel, as the seed strip shows the version on screen's
  const onDrawList = (role) => host.onView({ role, sources: viewRef.current.sources.map((s) => s && { ...s, role }) });
  function onSettings(settings) {
    const change = settingsChange(SCENE_SETTINGS, viewRef.current.settings, settings);
    host.onView({ settings });
    for (const h of hosts.current) h?.panel?.setSettings(change).catch((e) => host.stop(h, e));
  }

  // the span's second click (`hit` on the panel of `index`) after its first, or its first near the path; a span to
  // that distance along it is the viewer's note, and the tool goes back to Look
  function spanClick(index, hit, dl) {
    if (!hit.path) {
      toast(NO_PATH);
      return;
    }
    if (progress?.kind !== "span" || progress.index !== index) {
      if (hit.path.fromEdge > NEAR_PATH) toast("Start a span near the path");
      else setProgress({ kind: "span", index, along: hit.path.along, side: hit.path.side });
      return;
    }
    if (Math.abs(hit.path.along - progress.along) < SHORTEST_SPAN) return;
    const { along, side } = progress;
    setTool("look");
    note(index, "span", (ctx) => spanAnchor(dl, along, hit.path.along, side, noteContext(ctx)));
  }
  // the area of `corners` on the panel of `index` closed: the viewer's note, and the tool goes back to Look
  function closeArea(index, corners, dl) {
    setTool("look");
    note(index, "area", (ctx) => areaAnchor(dl, corners, noteContext(ctx)));
  }
  // a corner at the spot clicked (`at` on the panel of view h, `hit` there), or, near the first of 3 or more, the
  // area closed
  function areaClick(at, hit, h) {
    const dl = h.drawList;
    const corners = progress?.kind === "area" && progress.index === at.index ? progress.corners : [];
    if (corners.length >= 3) {
      const [x, z] = corners[0];
      const [first] = h.panel.project([[x, heightAt(dl, x, z), z]]);
      if (Math.hypot(first.x - at.x, first.y - at.y) <= CLOSE) {
        closeArea(at.index, corners, dl);
        return;
      }
    }
    setProgress({ kind: "area", index: at.index, corners: [...corners, [cm(hit.point[0]), cm(hit.point[2])]] });
  }
  // Adjust on the prop selected in Look: the viewer's note, whose draft the gizmo and the composer's fields change
  async function startAdjust() {
    const h = selected && hosts.current[selected.index];
    const prop = h?.drawList?.props?.find((p) => p.id === selected.id);
    if (!prop) return;
    host.onView({ tool: "adjust" });
    const key = await note(selected.index, "adjust", (ctx) => adjustAnchor(h.drawList, prop, NO_CHANGE, noteContext(ctx)));
    if (key) setAdjustKey(key);
    else host.onView({ tool: null });
  }
  function onTool(next) {
    if (next === "adjust") startAdjust();
    else setTool(next);
  }

  const shown = drawListOf(version, view.role);
  return {
    rig: rigOf(mode),
    label: shown ? `${mode === "map" ? "Scene map" : "Scene in 3D"}: ${shown.role}, ${shown.name}` : `${count} panels`,
    keys: ({ pin, flip }) => [pin, "M", notesOn && "S A J", flip],
    // M: Map and 3D; with the notes, S Span, A Area, J Adjust, and while an area is made Enter closes it and Backspace
    // takes its last corner back; Esc drops what was begun, else goes back to Look, else lets the prop go
    key(k) {
      if (k === "m") {
        onMode(mode === "map" ? "3d" : "map");
        return true;
      }
      if (!notesOn) return false;
      const area = progress?.kind === "area" ? progress : null;
      if (k === "a" || (k === "s" && a?.drawList.path)) setTool(k === "s" ? "span" : "area");
      else if (k === "j" && selected) startAdjust();
      else if (k === "Enter" && area?.corners.length >= 3) closeArea(area.index, area.corners, hosts.current[area.index]?.drawList);
      else if (k === "Backspace" && area) setProgress({ ...area, corners: area.corners.slice(0, -1) });
      else if (k === "Escape" && (progress || tool || selected)) {
        if (progress) setProgress(null);
        else if (tool) setTool("look");
        else setSelected(null);
      } else return false;
      return true;
    },
    // a click on a panel out of Pin mode: Span's and Area's clicks, and Look's, which selects the prop clicked (or
    // none)
    click(at) {
      const h = at && hosts.current[at.index];
      const hit = h?.drawList && hitScene(h, at.x, at.y);
      if (!hit && tool !== null) return;
      if (tool === "span") spanClick(at.index, hit, h.drawList);
      else if (tool === "area") areaClick(at, hit, h);
      else if (!tool) setSelected(hit?.target.id && h.drawList.props?.some((p) => p.id === hit.target.id) ? { index: at.index, id: hit.target.id } : null);
    },
    react,
    // a named view's settings (none for a scene's cameras): as Settings sets them
    settings: onSettings,
    point(index, at) {
      pointer.current = index === null ? null : { index, x: at.x, y: at.y };
      read();
    },
    leave() {
      pointer.current = null;
      read();
    },
    layers,
    tool,
    progress,
    hover,
    selected,
    // over a panel's pins: the gizmo of the Adjust being written on it
    over(index, notes = []) {
      const pin = notes.find((p) => p.draft && p.anchor?.shape === "adjust");
      return pin && <AdjustLayer key={pin.id} view={hosts.current[index] ?? null} pin={pin} panelOf={host.panelOf[index]} subscribe={subscribe} />;
    },
    // Go to this note's view, the scene's part: its mode, its named camera, and its draw list on every panel (as the
    // seed strip chooses one)
    goTo(anchor, index) {
      const { camera, view: then = {} } = anchor;
      const now = viewRef.current;
      const patch = {};
      const notedMode = noteMode(anchor) === "3d" ? "3d" : null;
      if (notedMode !== (now.mode === "3d" ? "3d" : null)) patch.mode = notedMode;
      // a camera of the data keeps its id as the preset; one the data does not define is named, with why, and the
      // note's own camera shows
      const named = isCameraId(camera.name) ? camera.name : null;
      const preset = named && (!defs || knows(named)) ? named : null;
      if (named && !preset) toast(cameraMissing(named));
      if (preset !== (now.preset ?? null)) patch.preset = preset;
      const onPanel = host.resolved({ ...now, panels: count }).sources[index];
      if (then.role && onPanel && then.role !== onPanel.role) Object.assign(patch, { role: then.role, sources: now.sources.map((s) => s && { ...s, role: then.role }) });
      return { patch };
    },
    // the Cameras Dropdown's cameras, the data's (viewer/content.js cameraGroups), once panel A's draw list is in; and a
    // camera's words where the data does not define its id (a bookmark's, bookmarks.js bookmarkWords)
    cameraGroups: defs ? cameraGroups(defs) : undefined,
    unknownCamera: (id) => (defs && isCameraId(id) && !knows(id) ? `${id} (${NOT_IN_DATA})` : null),
    // a panel's header while 2 panels show
    header: (index, source) => <SceneHeader index={index} source={source} asset={asset} version={version} onSource={(next) => host.onSource(index, next)} />,
    // under the canvas: the readout, panel A's kits that did not load and its unmapped props
    below: <Readout readout={readout} unmapped={a?.built.info.unmapped ?? []} failed={a?.built.info.failed ?? []} />,
    toolbar: {
      settings: { look: SETTINGS, ui: null, values: view.settings, onChange: onSettings },
      mode,
      onMode,
      roles: a ? rolesOf(a.drawList) : [],
      // the layers on that the data does not define, as the address names them
      missing: a ? [...layers].filter((id) => !layerDefs(a.drawList).some((d) => d.id === id)) : [],
      layers,
      onLayers: (ids) => host.onView({ layers: layersAddress(a?.drawList ?? null, ids) }),
      // the version on screen's draw lists, and the one the view shows of it
      drawLists: drawListsOf(version),
      drawList: shown?.role ?? null,
      onDrawList,
      // the notes' tools (SceneTools.jsx)
      tool,
      onTool,
      canAdjust: Boolean(selected) && (!tool || tool === "adjust"),
      canSpan: !a || Boolean(a.drawList.path),
    },
  };
}

// The scene's toolbar (ui-spec.md section 19, Toolbar): Settings, Map | 3D, the host's Cameras (host.views), Layers
// and, with the notes, the tools, then at the right Panels (1-2), Compare, Notes and Screenshot; under it the seed strip
export function Tools({ own, host }) {
  const { view, onView, onPin } = host;
  const t = own.toolbar;
  return (
    <div className="flex flex-col gap-1">
      <ScrollShadow orientation="horizontal" hideScrollBar size={24} className="-mx-1 overflow-x-auto px-1 py-1">
        <Bar aria-label="Scene viewer" className="flex w-max min-w-full sm:w-full sm:flex-wrap">
          <SettingsPopover {...t.settings} />
          <ToggleButtonGroup
            aria-label="Map or 3D"
            size="sm"
            selectionMode="single"
            disallowEmptySelection
            selectedKeys={[t.mode]}
            onSelectionChange={(keys) => {
              const [next] = [...keys];
              if (next) t.onMode(next);
            }}
          >
            <ToggleButton id="map" aria-keyshortcuts="M">
              Map
            </ToggleButton>
            <ToggleButton id="3d" aria-keyshortcuts="M">
              <ToggleButtonGroup.Separator />
              3D
            </ToggleButton>
          </ToggleButtonGroup>
          {host.views}
          <LayersMenu roles={t.roles} missing={t.missing} selected={t.layers} onChange={t.onLayers} />
          {onPin && <ToolGroup tool={t.tool} canAdjust={t.canAdjust} canSpan={t.canSpan} onTool={t.onTool} pin={host.pin} onPin={onPin} />}
          <div className="ms-auto flex items-center gap-2 sm:flex-wrap sm:justify-end">
            <PanelsControl panels={view.panels} most={2} onView={onView} />
            {view.panels === 2 && <CompareControl modes={MODES_OF.model} cmp={view.cmp} reasons={{ ghost: NO_GHOST }} onView={onView} />}
            {onPin && <NotesControls notes={host.notes} onNotes={host.onNotes} onScreenshot={host.onScreenshot} />}
          </div>
        </Bar>
      </ScrollShadow>
      <SeedStrip files={t.drawLists} chosen={t.drawList} onChoose={t.onDrawList} />
    </div>
  );
}

// a panel's layers, its notes' spans and areas, what is being made on it and the prop selected there, in its pin layer
// (content.js Overlay)
export function Overlay({ own, index, view, source, notes, panelOf, subscribe }) {
  const drawList = view?.drawList ?? null;
  return (
    <>
      <LayersOverlay drawList={drawList} layers={own.layers} panelOf={panelOf} subscribe={subscribe} />
      <SceneShapes
        drawList={drawList}
        notes={notes}
        source={source}
        index={index}
        progress={own.progress?.index === index ? own.progress : null}
        hover={own.hover}
        selected={own.selected?.index === index ? own.selected.id : null}
        panelOf={panelOf}
        subscribe={subscribe}
      />
    </>
  );
}
