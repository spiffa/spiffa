import { useEffect, useState } from "react";
import { api, blobUrl, PENDING_POLL, sentence } from "../../api.js";
import { MissingFile, missingWords } from "../../ui.jsx";
import { lodRoles, versionLevels } from "../levels.js";
import { memberId, memberName, membersIn, parseLineup } from "../lineup.js";
import { COPY_FAILED, COPY_MAKING, CopyCard, CopyChip, useLightCopy } from "../LightCopy.jsx";
import { fileToLoad, fileWord, leftOutWords } from "../light-copy.js";
import { itemLevels, lookFilesByRole, lookFilesOf } from "./look-files.js";
import { fileOf, lookKeyOf, lookOf, lookOfA } from "./model-files.js";
import { absoluteName } from "../../project.js";

// the state of a panel whose light copy is being made or failed, with its card's title (LightCopy.jsx CopyCard)
const copyState = (load) =>
  load.state === "copy-failed" ? { state: "model-failed", alert: COPY_FAILED } : { state: "loading", alert: COPY_MAKING };

// the version's lineup file, which the server checked at publish (none once its bytes are gone)
const lineupFileOf = (version) => version?.files.find((f) => f.role === "lineup" && !f.missing) ?? null;
const versionKey = (m) => `${m.asset}@${m.version}`;

// useLineup({file, line, local, copy, lod, of}) → the lineup a panel draws, `of` the asset whose version it is (ui-spec.md section 28), null for none: the
// members of its version's lineup `file` (read and parsed: lineup.js parseLineup), or of the address's `line` (a row),
// each with its version read: {error (the file could not be read), ready (every member's version is in), layout,
// members}. Each member is the file's or the line's ({asset, version, role?, label?, …}) with its id (lineup.js
// memberId), its name, its version as read (detail: api.VersionDetail, or {error}), and what it loads as a panel's
// model does: the file in its role through its light copy (load, light-copy.js fileToLoad: remotely a member whose
// copy is not made is left out, `out` the words after its name until it is), its url, the file hit ('original', or
// 'view' for the copy), its look's files, and the roles it shows (roles: its own, or As in the game, lod 'game', the
// model and LOD roles pickLod chooses among, gameRoles, with each one's files, filesFor). The versions of members whose
// copies are being made are read again every PENDING_POLL, so each loads once its copy is done.
function useLineup({ file, line, local, copy, lod, of }) {
  // the lineup file as read: {of: its hash, lineup} or {of, error}
  const [read, setRead] = useState(null);
  const hash = line ? null : (file?.hash ?? null);
  useEffect(() => {
    if (!hash) return undefined;
    let live = true;
    fetch(blobUrl(hash))
      .then((r) => (r.ok ? r.text() : Promise.reject(new Error(`the lineup file answered ${r.status}`))))
      .then(parseLineup)
      .then(
        (lineup) => live && setRead({ of: hash, lineup }),
        (error) => live && setRead({ of: hash, error }),
      );
    return () => {
      live = false;
    };
  }, [hash]);
  const fromFile = hash && read?.of === hash ? read.lineup : null;
  const lineup = line ? { layout: "row", members: line } : fromFile && membersIn(fromFile, of);

  // the members' versions by versionKey: the version, or {error}
  const [versions, setVersions] = useState({});
  const keys = [...new Set((lineup?.members ?? []).map(versionKey))];
  const wanted = keys.join(" ");
  useEffect(() => {
    let live = true;
    for (const key of wanted ? wanted.split(" ") : []) {
      if (versions[key]) continue;
      const at = key.lastIndexOf("@");
      api("GET", `/api/assets/${key.slice(0, at)}/-/versions/${key.slice(at + 1)}`).then(
        (v) => live && setVersions((old) => ({ ...old, [key]: v })),
        (error) => live && setVersions((old) => ({ ...old, [key]: { error } })),
      );
    }
    return () => {
      live = false;
    };
    // versions only tells which are read already
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted]);

  const members = (lineup?.members ?? []).map((m, i) => {
    const detail = versions[versionKey(m)];
    const role = m.role ?? "model";
    const base = { ...m, id: memberId(m, i), name: memberName(m) };
    if (!detail || detail.error) return { ...base, detail, out: detail?.error ? "couldn't be read" : null };
    const own = detail.files.find((f) => f.role === role) ?? null;
    const loadOf = (f) => fileToLoad(f, local, { copy });
    const load = own ? loadOf(own) : { state: "missing", url: null };
    const urlOf = (f) => loadOf(f).url;
    const lookFiles = lookFilesOf(detail.files, role, urlOf);
    const gameRoles = lod === "game" && load.url ? lodRoles(detail).filter((r) => lookFiles[r]) : null;
    return {
      ...base,
      detail,
      load,
      url: load.url,
      file: load.state === "copy" ? "view" : "original",
      out: load.state === "waiting" ? null : leftOutWords(load),
      lookFiles,
      roles: gameRoles?.length ? gameRoles : [role],
      ...(gameRoles?.length && { gameRoles, filesFor: lookFilesByRole(detail.files, gameRoles, urlOf) }),
    };
  });

  // the versions of the members whose copies are being made, read again until they are done
  const pending = members.filter((m) => m.load?.state === "copy-pending").map(versionKey);
  const pendingKey = [...new Set(pending)].join(" ");
  useEffect(() => {
    if (!pendingKey) return undefined;
    let live = true;
    const timer = setInterval(() => {
      for (const key of pendingKey.split(" ")) {
        const at = key.lastIndexOf("@");
        api("GET", `/api/assets/${key.slice(0, at)}/-/versions/${key.slice(at + 1)}`).then(
          (v) => live && setVersions((old) => ({ ...old, [key]: v })),
          () => {},
        );
      }
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [pendingKey]);

  if (!line && !hash) return null;
  const error = hash && read?.of === hash ? (read.error ?? null) : null;
  // every member's version is in, and the listener is known for those that wait on it
  const ready = Boolean(lineup) && members.every((m) => m.detail && (m.detail.error || m.load.state !== "waiting"));
  return { error, ready, layout: lineup?.layout ?? "row", members };
}

// A model panel's slot (content.js useSlot; Panels.jsx PanelSlot draws it): the file its source shows of its version
// (model-files.js fileOf), a linked image's picture with no panel, the light copy and its cards (LightCopy.jsx), a file
// Spiffa has no bytes of (a missing file, ui-spec.md section 21: "This model file was …", or "This picture was …" for a
// linked image's), the look it opens and the files its look is given.
//
// Panel A (ctx.own.look, look.js useLook's) draws the viewer's look in place of its source's profile, waiting while it
// is read. On every panel the model is placed with every file of its version the page can load, by role, for the look's
// prepareModel (render-profiles.md, ctx.files: flow maps, LODs, parts and the rest); As in the game (the view's lod) has
// the look's pickLod choose among its model and LOD files when the look chooses LODs (else the panel shows its source's
// file).
export function useModelSlot({ index, source, version, base, read, wanted, onScreen, view, ctx }) {
  const { own } = ctx;
  const look = index === 0 ? own.look : null;
  const copy = useLightCopy({ source, base, local: own.local, copy: view.copy, fileOf: (v) => fileOf(v, source.role, source.name) });
  const { current, file, picture, load } = copy;
  // the lineup the panel draws: its version's lineup file, else on panel A, while it shows the version on screen, the
  // address's line (ui-spec.md section 28)
  const line = index === 0 && onScreen ? view.line : null;
  const lineupFile = lineupFileOf(current);
  const lineup = useLineup({ file: lineupFile, line, local: own.local, copy: view.copy, lod: view.lod, of: source.asset });
  const missing = (!onScreen && read?.of === wanted && (read.error ?? (!file && !lineupFile && new Error(`${source.asset} v${source.version} has no model`)))) || null;
  // every file of the version that the page can load, by role, for the look of a panel that draws a model (remotely,
  // one whose copy is not made yet is left out), the flow map that paints its file's model as its flow
  // (look-files.js); As in the game chooses among its model and LOD files
  const urlOf = (f) => copy.loadOf(f).url;
  const lookFiles = current && !picture ? lookFilesOf(current.files, file?.role, urlOf) : null;
  const choosing = (view.lod === "game" || view.lod === "auto") && lookFiles ? lodRoles(current).filter((role) => lookFiles[role]) : null;
  const gameRoles = view.lod === "game" ? choosing : null;
  // As in the game and Auto, the files for each model or LOD role a level may be drawn from, each with its own role's
  // flow map, which the panel gives the look as it swaps to that file
  const filesFor = choosing ? lookFilesByRole(current.files, choosing, urlOf) : null;
  // panel A's stand's levels (ui-spec.md section 28): the version's levels the page can load (its model and LOD files
  // when it has no others), each with the node paths it shows, where it starts when registered, and the files its look
  // is given for its file (model.js load orders those of plain files)
  const standLevels =
    index === 0 && lookFiles
      ? (itemLevels(versionLevels(current), lookFiles) ?? []).map((l) => ({ role: l.key, url: l.file, files: lookFilesOf(current.files, l.role, urlOf), paths: l.paths, ...(l.from !== undefined && { from: l.from }) }))
      : null;
  // the look the panel opens: panel A's once read (a look chosen anew opens with its own settings, even on the build
  // drawn already, as As reviewed in place of its profile), another panel's its source's profile; a picture has none
  const lookKey = picture ? "picture" : look ? lookKeyOf(look, view.profile) : source.profile;
  const loads = picture ? `picture:${file.hash}` : `${load?.state}:${load?.url}`;
  const copyCard = load?.state === "copy-pending" || load?.state === "copy-failed";
  // the file has no bytes: its `missing` says why
  const gone = load?.state === "missing";
  const role = file?.role ?? source.role;
  const lookOfSlot = missing ? null : look ? lookOfA(look, view.profile, version) : current && source.profile !== null ? lookOf(source.profile, current) : undefined;
  if (lineup) {
    const lookKeyLineup = look ? lookKeyOf(look, view.profile) : source.profile;
    // what each member loads, which the panel loads anew when it changes
    const loads = lineup.members.map((m) => [m.id, m.label ?? null, m.position ?? null, m.yaw ?? null, m.scale ?? null, m.url ?? null, m.out, m.lookFiles ?? null, m.filesFor ?? null, m.detail?.lod ?? null]);
    const failed = missing ?? (lineup.error && new Error(`Spiffa couldn't read the lineup: ${sentence(lineup.error.message)}`));
    return {
      key: `lineup:${lineup.layout}:${JSON.stringify(loads)}:${lookKeyLineup}:${view.lod}`,
      role: source.role,
      look: lookOfSlot,
      wait: !lineup.ready || lookKeyLineup === null,
      refusal: failed || null,
      missing: failed || null,
      phase: failed ? "failed" : null,
      picture: null,
      // the versions of its members, whose notes made on the lineup show on it (useNotes.js)
      host: { url: null, file: "original", ref: null, parts: null, inner: lineup.members.map(({ asset, version: n }) => ({ asset, version: n })) },
      options: { index, look, current, lineup: { layout: lineup.layout, members: lineup.members, page: { asset: absoluteName(source.asset), version: source.version }, line } },
      canvas: `Lineup: ${lineup.members.length} models`,
      card: null,
      foot: null,
      failure: (e) => ({ title: "Couldn't load this lineup", description: sentence(e.message) }),
      loading: "Loading models",
      roles: null,
    };
  }
  return {
    // the size the model is drawn at (Size), the version's levels and the level its role names (a level of nodes draws
    // the same file) place it anew
    key: `${loads}:${JSON.stringify([lookFiles, filesFor, current?.lod ?? null])}:${source.role}:${lookKey}:${view.lod}:${view.fit}`,
    role,
    // the slot's look, once its version and its source's look are known (none for a source that has no model, or
    // shows a picture); panel A's the look it opens (lookOfA)
    look: picture ? null : lookOfSlot,
    // nothing loads while the version, the listener or panel A's look is not known yet, and spiffaViewer.ready() fails
    // while the light copy is made, after it failed, for a source with no model, or for a missing file
    wait: !picture && (!load?.url || lookKey === null),
    refusal: missing || (gone && new Error(`This ${fileWord(file)} was ${file.missing}.`)) || (copyCard && new Error("The light copy is not loaded.")) || null,
    missing,
    phase: missing || gone ? "failed" : copyCard ? "copy" : null,
    // the panel's state while its card shows (docs/automation.md, Panel states): a file with no bytes, its light copy
    // being made or failed
    state: missing ? null : gone ? { state: "purged", alert: missingWords(fileWord(file), file.missing) } : copyCard ? copyState(load) : null,
    picture: picture ? { file, of: { asset: source.asset, version: source.version }, local: own.local, alt: `${file.role}: ${file.name}` } : null,
    // for a pin made on it, what the panel shows: its file's url, 'original' or 'view' (the light copy), its look's
    // build (set as it opens), and for Adjust its version's parts file (null for none)
    host: {
      url: load?.url ?? null,
      file: load?.state === "copy" ? "view" : "original",
      ref: null,
      parts: current?.files.find((f) => f.role === "parts") ?? null,
    },
    options: { index, look, current, load, lookFiles, gameRoles, filesFor, standLevels },
    canvas: `${role}: ${file?.name ?? "no model"}`,
    card: copyCard ? <CopyCard load={load} onOriginal={copy.loadOriginal} /> : gone ? <MissingFile what={fileWord(file)} reason={file.missing} /> : null,
    foot: load?.state === "copy" ? <CopyChip load={load} onOriginal={copy.loadOriginal} /> : null,
    failure: (e) => ({
      title: picture ? "Couldn't show this picture" : "Couldn't load this model",
      description: `Spiffa couldn't read ${file?.name ?? `${source.asset} v${source.version}`}: ${sentence(e.message)}`,
    }),
    loading: "Loading model",
    // the header's LOD choices: its version's levels (levels.js versionLevels)
    roles: current && versionLevels(current),
  };
}
