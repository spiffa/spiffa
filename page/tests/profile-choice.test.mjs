// Which look the 3D viewer draws a version in (src/viewer/profile-choice.js, ui-spec.md section 18, "Toolbar" and
// "States"): the address's `profile`, else the asset's own choice, else the first registered profile that is the
// default for the asset's slug, else Three.js.
//   node --test page/tests/profile-choice.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { argWords, buildNote, chooseProfile, globMatch, lookName, madeWords, NOT_REVIEWED } from "../src/viewer/profile-choice.js";

const done = (profile, build) => ({ id: `row-${build}`, profile, build, state: "done", args: { copy: "main" }, entryUrl: `/api/profiles/${profile}/builds/${build}/files/entry.js` });
const game = { id: "game", title: "Game look", kinds: ["model"], defaultFor: ["char-*", "prop-*"], current: done("game", "aaa"), buildable: true };
const fake = { id: "fake", title: "Fake look", kinds: ["model"], defaultFor: [], current: done("fake", "bbb"), buildable: false };
const sceneLook = { id: "scenes", title: "Scenes", kinds: ["scene"], defaultFor: ["char-*"], current: done("scenes", "ccc"), buildable: false };
const profiles = [game, fake];
const hero = (meta = {}) => ({ slug: "char-06", kind: "model", meta });
const v1 = { number: 1, profile: {}, build: null };
const v2 = { number: 2, profile: { id: "fake", build: "bbb" }, build: done("fake", "bbb") };

test("the address's profile beats the asset's own choice", () => {
  assert.deepEqual(chooseProfile(hero({ profile: "game" }), v1, profiles, "fake"), { id: "fake", build: fake.current, reason: null });
  assert.deepEqual(chooseProfile(hero({ profile: "fake" }), v1, profiles, "three"), { id: "three", build: null, reason: null });
});

test("the asset's own choice, Three.js included, beats a default-for match", () => {
  assert.deepEqual(chooseProfile(hero({ profile: "three" }), v1, profiles, null), { id: "three", build: null, reason: null });
  assert.deepEqual(chooseProfile(hero({ profile: "fake" }), v1, profiles, null), { id: "fake", build: fake.current, reason: null });
});

test("a default-for match needs the asset's kind, and the first registered profile that matches wins", () => {
  assert.deepEqual(chooseProfile(hero(), v1, profiles, null), { id: "game", build: game.current, reason: null });
  // the scene profile names char-* too, but draws scenes; listed first, it is passed over for a model
  assert.deepEqual(chooseProfile(hero(), v1, [sceneLook, game], null).id, "game");
  assert.deepEqual(chooseProfile({ slug: "char-06", kind: "scene", meta: {} }, v1, [sceneLook, game], null).id, "scenes");
  const second = { ...fake, defaultFor: ["char-0?"] };
  assert.equal(chooseProfile(hero(), v1, [second, game], null).id, "fake");
});

test("nothing chosen and no default-for match is Three.js", () => {
  assert.deepEqual(chooseProfile({ slug: "house", kind: "model", meta: {} }, v1, profiles, null), { id: "three", build: null, reason: null });
  assert.deepEqual(chooseProfile(hero(), v1, [], null), { id: "three", build: null, reason: null });
  assert.deepEqual(chooseProfile(null, v1, profiles, null), { id: "three", build: null, reason: null });
});

test("As reviewed draws the build the version recorded, and Three.js with a reason when it recorded none", () => {
  assert.deepEqual(chooseProfile(hero(), v2, profiles, "reviewed"), { id: "fake", build: v2.build, reason: null });
  assert.deepEqual(chooseProfile(hero(), v1, profiles, "reviewed"), { id: "three", build: null, reason: NOT_REVIEWED });
  // a version whose recorded build Spiffa no longer has
  assert.deepEqual(chooseProfile(hero(), { number: 3, profile: { id: "fake", build: "gone" }, build: null }, profiles, "reviewed").reason, NOT_REVIEWED);
});

test("a profile id alone takes its current build, which is null while it has no done one; <id>:<build> names a build", () => {
  assert.equal(chooseProfile(hero(), v1, profiles, "game").build, game.current);
  const unbuilt = { ...game, current: null };
  assert.deepEqual(chooseProfile(hero(), v1, [unbuilt], "game"), { id: "game", build: null, reason: null });
  assert.deepEqual(chooseProfile(hero(), v1, profiles, "game:0123abcd"), { id: "game", build: "0123abcd", reason: null });
});

test("a profile that is not registered for the asset's kind is Three.js, with a reason", () => {
  assert.deepEqual(chooseProfile(hero(), v1, profiles, "gone"), { id: "three", build: null, reason: "There is no model profile gone" });
  assert.deepEqual(chooseProfile(hero({ profile: "gone" }), v1, profiles, null).reason, "There is no model profile gone");
  assert.deepEqual(chooseProfile(hero(), v1, profiles, "gone:0123abcd").reason, "There is no model profile gone");
});

test("profiles that could not be read are not none: Three.js draws and says so, unless nothing but Three.js could be chosen", () => {
  const unread = "The Spiffa server isn't reachable.";
  const why = { id: "three", build: null, reason: `Couldn't read the profiles: ${unread}` };
  assert.deepEqual(chooseProfile(hero(), v1, [], "game", unread), why);
  assert.deepEqual(chooseProfile(hero({ profile: "game" }), v1, [], null, unread), why);
  assert.deepEqual(chooseProfile(hero(), v2, [], "reviewed", unread), why);
  // a default-for match it cannot see
  assert.deepEqual(chooseProfile(hero(), v1, [], null, unread), why);
  // Three.js asked for, or a comparison's side with no profile in the address
  assert.deepEqual(chooseProfile(hero({ profile: "game" }), v1, [], "three", unread), { id: "three", build: null, reason: null });
  assert.deepEqual(chooseProfile(hero({ profile: "three" }), v1, [], null, unread), { id: "three", build: null, reason: null });
  assert.deepEqual(chooseProfile(null, v1, [], null, unread), { id: "three", build: null, reason: null });
});

test("default-for globs match slugs as the server's path.Match checks them: * and ? never cross a slash", () => {
  assert.equal(globMatch("char-*", "char-06"), true);
  assert.equal(globMatch("char-*", "char-06/head"), false);
  assert.equal(globMatch("char-*/*", "char-06/head"), true);
  assert.equal(globMatch("char-0?", "char-06"), true);
  assert.equal(globMatch("char-0?", "char-6"), false);
  assert.equal(globMatch("prop-[a-c]*", "prop-barn"), true);
  assert.equal(globMatch("prop-[^a-c]*", "prop-barn"), false);
  assert.equal(globMatch("prop.x", "propax"), false);
  assert.equal(globMatch("a\\*", "a*"), true);
  assert.equal(globMatch("a\\*", "ab"), false);
});

test("a look is named by its title, and a build by its arguments", () => {
  assert.equal(lookName(game), "Game look");
  assert.equal(lookName({ id: "game", title: "" }), "game look");
  assert.equal(lookName({ id: "x", title: "Paint" }), "Paint look");
  assert.equal(argWords({ copy: "main" }), "copy main");
  assert.equal(argWords({ mode: "fast", copy: "art-props" }), "copy art-props, mode fast");
  assert.equal(argWords({}), "");
  assert.equal(argWords(undefined), "");
});

test("a build is listed by its source note: its arguments, when it was made, then the module's meta.source, else a recording's note, else the folder's branch and commit", () => {
  const at = new Date(2026, 11, 8, 14, 2).toISOString();
  const built = {
    profile: "game",
    args: { copy: "try-sway" },
    recorded: false,
    finished: at,
    source: { commit: "c93bd3174aa", branch: "main", dirty: false, metaSource: "mygame main c93bd31" },
  };
  assert.equal(buildNote(built), "copy try-sway · built 12-08 14:02 · mygame main c93bd31");
  assert.equal(
    buildNote({ ...built, source: { commit: "c93bd3174aa", branch: "main", dirty: true } }),
    "copy try-sway · built 12-08 14:02 · main c93bd31 with changes",
  );
  const recording = { profile: "fake", args: {}, recorded: true, finished: at, source: { note: "frozen November paint" } };
  assert.equal(buildNote(recording), "recorded 12-08 14:02 · frozen November paint");
  assert.equal(buildNote({ ...recording, source: { note: "frozen November paint", metaSource: { copy: "main" } } }), 'recorded 12-08 14:02 · {"copy":"main"}');
  // the profile popover's note leads with the profile, and takes the module's meta.source while the note has none
  assert.deepEqual(madeWords(recording, "page/tests/profiles/fake"), ["recorded 12-08 14:02", "page/tests/profiles/fake"]);
  assert.deepEqual(madeWords({ profile: "fake", args: {}, recorded: true, finished: "", source: null }), []);
});
