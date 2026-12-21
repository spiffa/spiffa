// The look the 3D viewer draws a version in, and the state of its build (ui-spec.md section 18, "Toolbar" and
// "States"): useLook reads the profiles for the asset's kind and the build that profile-choice.js's choice names, polls
// a build that is being made, and builds and sets the asset's own look for the owner. A look with no build to draw
// draws in Three.js meanwhile. Asset.jsx's live updates bring a fresh version (and with it As reviewed's build); the
// viewer opens no socket of its own.
import { useEffect, useMemo, useState } from "react";
import { toast } from "@heroui/react";
import { PENDING_POLL, profileBuild, profileBuilds, profilesFor, reportBuildSource, requestBuild, setAssetProfile } from "../api.js";
import { argWords, chooseProfile, lookName } from "./profile-choice.js";

const pending = (build) => build?.state === "queued" || build?.state === "running";
// whether a build has the profile's default arguments, as its current build has (a build's are stored filled in)
const byDefault = (profile, build) => argWords(build.args) === argWords(profile.argDefaults);

// the build a choice names that the profiles list does not hold: `<id>:<build>`'s, or, for a profile with no current
// build, its newest build with the default arguments (null: none)
async function readBuild(profile, choice) {
  if (typeof choice.build === "string") return profileBuild(profile.id, choice.build);
  return (await profileBuilds(profile.id)).find((b) => byDefault(profile, b)) ?? null;
}

// the word for the look useLook chose, as the address's `profile` names a look: the address's own (`value`), else the
// chosen look's id, else "three". A panel added takes it for its source, and the phone pairs panel A by it
// (viewer/Panels.jsx lookOf).
export const lookWord = (value, look) => value ?? look.choice?.id ?? "three";

// what a panel opens for a done build (render/panel.js openProfile): {entryUrl, names, id, title, build, args, legacy};
// title is the profile's as registered (a stand's words name it where the module has no meta.title); args the build's
// arguments (spiffaViewer.info() gives its copy); legacy marks a recorded legacy build (its build row's meta.legacy,
// which Spiffa's import sets: it is never detected)
export const buildRef = (profile, build) => ({
  entryUrl: build.entryUrl,
  names: profile?.names ?? {},
  id: build.profile,
  title: profile?.title ?? null,
  build: build.build,
  args: build.args ?? {},
  legacy: build.meta?.legacy === true,
});

// panelLook(value, version, kind) → the look a panel that does not draw the toolbar's (panels B–D) opens for the
// address's word `value` (three, <id>, <id>:<build>, reviewed) on `version` of an asset of `kind`, by useLook's one
// rule (profile-choice.js chooseProfile, then the build the choice names, as readBuild reads it): {ref (what the panel
// opens, buildRef; null: Three.js), reason (why Three.js draws in place of the look asked for; null: none)}. It fails,
// with words, when the profiles or the build cannot be read.
export async function panelLook(value, version, kind) {
  if (value === "three") return { ref: null, reason: null };
  const profiles = await profilesFor(kind);
  const choice = chooseProfile(null, version, profiles, value);
  if (choice.id === "three") return { ref: null, reason: choice.reason };
  const profile = profiles.find((p) => p.id === choice.id) ?? null;
  const build = typeof choice.build === "object" && choice.build ? choice.build : await readBuild(profile, choice);
  if (build?.state !== "done") return { ref: null, reason: `${lookName(profile ?? { id: choice.id })} has no build to draw` };
  return { ref: buildRef(profile, build), reason: null };
}

// the builds whose module's meta.source this page has reported, so each is reported once
const reported = new Set();

// The page reports a done build's meta.source for its note once, when the module it opened (`found`, detect.js) has
// one and the build's note has none (the first report stays on the server).
export function reportSource(build, found) {
  const source = found?.meta?.source;
  if (source === undefined || !build?.build || build.source?.metaSource !== undefined || reported.has(build.build)) return;
  reported.add(build.build);
  reportBuildSource(build.profile, build.build, source).catch(() => reported.delete(build.build));
}

// useLook({asset, version, value}) → the look:
//   profiles        the profiles for the asset's kind, in the order they were registered (null while read, or while
//                   they cannot be read)
//   unread          why the profiles could not be read (null: they were, or are being read); they are read again every
//                   PENDING_POLL until they are, and Three.js draws meanwhile, with that reason
//   choice          profile-choice.js chooseProfile's {id, build, reason} (null while the profiles are read)
//   profile         the chosen profile (null: Three.js, or a recorded build's profile that is no longer registered)
//   build           the build shown: the one drawn, or the one whose state shows (null: none)
//   state           loading, three, done (the build draws), queued, running, failed or none (no build yet)
//   reason          why Three.js draws in place of the look asked for (null: none)
//   ref             what the panel opens (buildRef) while state is done, else null: Three.js
//   own             the asset's own look (its meta.profile, as this page last set it), null for none
//   startBuild()    asks for a build with the default arguments (the owner's Build), which then shows
//   useAsOwn()      makes the look chosen the asset's own (Use as this asset's default)
// value is the address's `profile`; with asset null (a side of a comparison) only the address chooses.
export function useLook({ asset, version, value }) {
  const kind = asset?.kind;
  // the profiles for the asset's kind as read, {list, error}: list null and error the reason while they cannot be read
  // (null while read)
  const [listed, setListed] = useState(null);
  // the asset's own look as this page set it, over the asset's meta until a new asset comes (undefined: as it says)
  const [own, setOwn] = useState(undefined);
  // the build read for a choice the profiles list does not settle: {key, build, error}
  const [read, setRead] = useState(null);

  useEffect(() => {
    if (!kind) {
      setListed({ list: [], error: null });
      return undefined;
    }
    let live = true;
    let timer;
    const readList = () =>
      profilesFor(kind).then(
        (list) => live && setListed({ list, error: null }),
        (e) => {
          if (!live) return;
          // the first failure's reason stays while the reads fail, so the view is not opened again for each
          setListed((was) => (was?.error ? was : { list: null, error: e.message }));
          timer = setTimeout(readList, PENDING_POLL);
        },
      );
    readList();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [kind]);
  useEffect(() => setOwn(undefined), [asset]);

  const profiles = listed?.list ?? null;
  const unread = listed?.error ?? null;
  const ownLook = own === undefined ? (asset?.meta?.profile ?? null) : own;
  const choice = useMemo(() => {
    if (!listed) return null;
    const chosen = asset && { ...asset, meta: { ...asset.meta, profile: ownLook ?? undefined } };
    return chooseProfile(chosen, version, listed.list ?? [], value, listed.error);
  }, [asset, version, listed, value, ownLook]);
  const looked = Boolean(choice) && choice.id !== "three";
  const profile = looked ? (profiles.find((p) => p.id === choice.id) ?? null) : null;
  // the choice's build when the profiles list or the version holds it, else the key of the one to read
  const given = looked && typeof choice.build === "object" ? choice.build : null;
  const key = looked && !given ? `${choice.id}:${choice.build ?? "newest"}` : null;
  const fetched = key && read?.key === key ? read : null;

  // the build to read, once per choice
  useEffect(() => {
    if (!key) return undefined;
    let live = true;
    readBuild(profile, choice).then(
      (build) => live && setRead({ key, build, error: null }),
      (e) => live && setRead({ key, build: null, error: e.message }),
    );
    return () => {
      live = false;
    };
    // the key names the profile and the build it reads
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  // a build being made is read again every PENDING_POLL until it is done or failed
  const polled = pending(fetched?.build) ? fetched.build : null;
  useEffect(() => {
    if (!polled) return undefined;
    let live = true;
    const timer = setInterval(() => {
      profileBuild(polled.profile, polled.id).then(
        (build) => live && build.state !== polled.state && setRead({ key, build, error: null }),
        () => {},
      );
    }, PENDING_POLL);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, [polled, key]);

  const build = given ?? fetched?.build ?? null;
  const reason = choice?.reason ?? fetched?.error ?? null;
  const state = !choice || (key && !fetched) ? "loading" : !looked || fetched?.error ? "three" : (build?.state ?? "none");
  return {
    profiles,
    unread,
    choice,
    profile,
    build,
    state,
    reason,
    ref: state === "done" ? buildRef(profile, build) : null,
    own: ownLook,
    async startBuild() {
      try {
        setRead({ key, build: await requestBuild(profile.id), error: null });
      } catch (e) {
        toast.danger("Couldn't start the build", { description: e.message, timeout: 10000 });
      }
    },
    async useAsOwn() {
      try {
        await setAssetProfile(asset.slug, choice.id);
        setOwn(choice.id);
      } catch (e) {
        toast.danger("Couldn't make it this asset's look", { description: e.message, timeout: 10000 });
      }
    },
  };
}
