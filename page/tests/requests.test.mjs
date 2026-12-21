// What the Requests view shows of a request (src/requests.js, ui-spec.md section 23): its title, a look's details and
// what a replace changes, what a request that replaced another changed, a folder's later builds, whether Allow works on
// this listener, and its row's anchor:
//   node --test page/tests/requests.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";
import { allowedWithAll, anchorOf, buildsLater, detailsOf, mergesOf, nowOf, replacedWords, settingsFiles, shownIn, titleOf, wideningWords } from "../src/requests.js";

// an add as the server stores it (Go's AddProfileInput): every field, the ones not given empty or null
const add = (given) => ({
  id: "game",
  title: "",
  file: "",
  dir: "",
  build: "",
  out: "",
  entry: "",
  args: null,
  kinds: null,
  defaultFor: null,
  timeoutSec: null,
  ...given,
});
const lookRequest = (look) => ({ id: "0123456789abcdef", kind: "look", status: "pending", what: "register the look game", look: { files: [], ...look } });
const look = lookRequest({ profile: "mine", add: add({ id: "mine", file: "/p/mine.js" }) });
const archive = { id: "fedcba0123456789", kind: "archive", status: "pending", what: "archive char-06" };
const purge = { id: "aaaabbbbccccdddd", kind: "purge", status: "pending", what: "remove the files of char-06 v2" };

test("a request's title is what it does, with a capital", () => {
  assert.equal(titleOf({ what: "remove the files of char-06 v2" }), "Remove the files of char-06 v2");
  assert.equal(titleOf(look), "Register the look game");
});

test("a folder's add gives its folder, build, arguments and out, then its entry, default for and kinds", () => {
  const folder = add({
    dir: "/p/look-render",
    build: "node build.mjs --copy {copy}",
    args: { copy: "main" },
    out: "dist",
    entry: "look-render.js",
    kinds: ["model"],
    defaultFor: ["char-*"],
  });
  assert.deepEqual(detailsOf(lookRequest({ profile: "game", add: folder })), [
    ["Folder", "/p/look-render"],
    ["Build", "node build.mjs --copy {copy}"],
    ["Arguments", "copy=main"],
    ["Out", "dist"],
    ["Entry", "look-render.js"],
    ["Default for", "char-*"],
    ["Kinds", "model"],
  ]);
});

test("a file's add gives its file alone, nothing it left empty", () => {
  assert.deepEqual(detailsOf(look), [["File", "/p/mine.js"]]);
});

test("several values join with commas, and a timeout is in seconds", () => {
  const folder = add({ dir: "/p/r", args: { copy: "main", mode: "fast" }, kinds: ["model", "scene"], defaultFor: ["char-*", "prop-*"], timeoutSec: 600 });
  assert.deepEqual(detailsOf(lookRequest({ profile: "game", add: folder })), [
    ["Folder", "/p/r"],
    ["Arguments", "copy=main, mode=fast"],
    ["Default for", "char-*, prop-*"],
    ["Kinds", "model, scene"],
    ["Timeout", "600 s"],
  ]);
});

test("a set gives the settings it changes; an empty default for is none, and the layout compact JSON", () => {
  const set = { title: "Game", defaultFor: [], ui: { hide: ["mood"] }, names: null };
  assert.deepEqual(detailsOf(lookRequest({ profile: "game", set })), [
    ["Title", "Game"],
    ["Default for", "none"],
    ["Settings layout", '{"hide":["mood"]}'],
  ]);
  const every = { title: null, names: { createRenderer: "render" }, ui: null, argDefaults: { copy: "main" }, defaultFor: ["char-*"], timeoutSec: 90 };
  assert.deepEqual(detailsOf(lookRequest({ profile: "game", set: every })), [
    ["Export map", "createRenderer=render"],
    ["Argument defaults", "copy=main"],
    ["Default for", "char-*"],
    ["Timeout", "90 s"],
  ]);
});

test("a stored module shows its build's first 7 characters and how many files it has, after the entry", () => {
  const files = [
    { path: "entry.js", hash: "aa", size: 10 },
    { path: "lib/a.js", hash: "bb", size: 20 },
  ];
  const built = add({ id: "built", dir: "/p/built", out: ".", entry: "entry.js" });
  const r = lookRequest({ profile: "built", add: built, module: "0123456789abcdef", files });
  assert.deepEqual(detailsOf(r), [
    ["Folder", "/p/built"],
    ["Out", "."],
    ["Entry", "entry.js"],
    ["Module", "0123456 · 2 files"],
  ]);
  assert.deepEqual(detailsOf({ ...look, look: { ...look.look, module: "fedcba9876", files: [files[0]] } }), [
    ["File", "/p/mine.js"],
    ["Module", "fedcba9 · 1 file"],
  ]);
});

// a look as registered, or as allowing an add leaves it, as the server writes it (Go's lookAs)
const registeredLook = (given) => add({ title: "game", kinds: ["model"], defaultFor: [], timeoutSec: 900, ...given });

test("a replace shows the look as allowing it leaves it, and each row it changes as it is now", () => {
  const folder = { dir: "/home/look-render", build: "node build.mjs", out: "dist", entry: "look-render.js", args: {} };
  const registered = registeredLook({ ...folder, defaultFor: ["char-*"] });
  const after = { ...registered, dir: "/wt/render", build: "node build.mjs --copy {copy}", args: { copy: "main" } };
  const r = { ...lookRequest({ profile: "game", add: add({ id: "game", dir: "/wt/render" }), registered, after }), what: "replace the look game" };
  assert.deepEqual(detailsOf(r), [
    ["Title", "game"],
    ["Folder", "/wt/render"],
    ["Build", "node build.mjs --copy {copy}"],
    ["Arguments", "copy=main"],
    ["Out", "dist"],
    ["Entry", "look-render.js"],
    ["Default for", "char-*"],
    ["Kinds", "model"],
    ["Timeout", "900 s"],
  ]);
  assert.deepEqual(nowOf(r), { Folder: "/home/look-render", Build: "node build.mjs", Arguments: "none" });
  assert.equal(titleOf(r), "Replace the look game");
  assert.deepEqual(nowOf(look), {});
});

test("a replace shows a row it drops as none, a module of other files with its own, and a default-for it changes", () => {
  const folder = { dir: "/home/r", build: "node build.mjs", out: "dist", entry: "r.js", args: {} };
  const registered = registeredLook({ ...folder, defaultFor: ["char-*"], module: "9999999aaaa" });
  const after = registeredLook({ file: "/wt/r.js", defaultFor: ["prop-*"], module: "1111111bbbb" });
  const files = [{ path: "r.js", hash: "cc", size: 1 }];
  const r = lookRequest({ profile: "game", add: add({ id: "game", file: "/wt/r.js" }), registered, after, files });
  assert.deepEqual(detailsOf(r), [
    ["Title", "game"],
    ["File", "/wt/r.js"],
    ["Folder", "none"],
    ["Build", "none"],
    ["Out", "none"],
    ["Entry", "none"],
    ["Module", "1111111 · 1 file"],
    ["Default for", "prop-*"],
    ["Kinds", "model"],
    ["Timeout", "900 s"],
  ]);
  assert.deepEqual(nowOf(r), {
    File: "none",
    Folder: "/home/r",
    Build: "node build.mjs",
    Out: "dist",
    Entry: "r.js",
    Module: "9999999",
    "Default for": "char-*",
  });
  // a folder Spiffa builds has no module of its own: its row is left out, whatever the module now
  const built = { ...r, look: { ...r.look, after: { ...registered, module: undefined }, files: [] } };
  assert.equal(detailsOf(built).find(([label]) => label === "Module"), undefined);
  assert.equal(nowOf(built).Module, undefined);
});

test("a request that replaced another names what changed, in the rows' order, or that it asked the same", () => {
  const changed = { ...look, replaced: "x", changed: ["module", "build", "defaultFor"] };
  assert.equal(replacedWords(changed), "Replaces an earlier request. Changed: Build, Module, Default for.");
  assert.equal(replacedWords({ ...archive, replaced: "x" }), "Replaces an earlier request, which asked the same.");
  assert.equal(replacedWords(look), null);
  // a settings request replaces the pending one only when its spiffa.json asks other settings
  const settings = { id: "5555666677778888", kind: "settings", status: "pending", replaced: "x", settings: { fingerprint: "b", widens: [] } };
  assert.equal(replacedWords(settings), "Replaces an earlier request for other settings.");
});

test("a folder Spiffa builds says that its later builds are used without asking; a module, a set or an archive does not", () => {
  const folder = lookRequest({ profile: "game", add: add({ dir: "/p/r", build: "node build.mjs", out: "dist", entry: "r.js" }) });
  assert.equal(buildsLater(folder), true);
  assert.equal(buildsLater({ ...folder, look: { ...folder.look, after: registeredLook({ dir: "/p/r", build: "node build.mjs" }) } }), true);
  assert.equal(buildsLater(lookRequest({ profile: "built", add: add({ dir: "/p/built", entry: "x.js" }) })), false);
  assert.equal(buildsLater(look), false);
  assert.equal(buildsLater(lookRequest({ profile: "game", set: { title: "R" } })), false);
  assert.equal(buildsLater(archive), false);
});

test("an archive or a purge has no details", () => {
  assert.deepEqual(detailsOf(archive), []);
  assert.deepEqual(detailsOf(purge), []);
});

// an import request, kept as history, as the server answers it (Go's api.ImportAsk): what its dry run found, by key in
// their order
const counts = (found) =>
  ["assets", "versions", "files", "missing", "withdrawn", "links", "builds", "threads", "open", "unread", "read", "picks", "verdicts", "attachments"].map(
    (key) => ({ key, found: found[key]?.[0] ?? 0, new: found[key]?.[1] ?? 0 }),
  );
const importRequest = (given) => ({
  id: "1111222233334444",
  kind: "import",
  status: "pending",
  what: "import the review history",
  import: { dryRunJob: "01a260d5", counts: counts({}), problems: [], snapshot: "/h/snapshots/spiffa-<time>-import.db", ...given },
});

test("an import gives its counts as a compact list, the ones it found and those new, and its problems by kind", () => {
  const r = importRequest({
    counts: counts({ assets: [221, 3], versions: [1204], files: [2022], threads: [87] }),
    problems: [
      { kind: "collision", count: 2 },
      { kind: "build-guess", count: 14 },
    ],
  });
  assert.equal(titleOf(r), "Import the review history");
  assert.deepEqual(detailsOf(r), [
    ["Counts", "assets 221 (3 new) · versions 1,204 · files 2,022 · threads 87"],
    ["Problems", "collision 2 · build-guess 14"],
  ]);
  assert.deepEqual(detailsOf(importRequest({})), [
    ["Counts", "nothing"],
    ["Problems", "none"],
  ]);
  assert.deepEqual(nowOf(r), {});
  assert.equal(buildsLater(r), false);
});

test("an allowed import names its job among its details; one without a job does not", () => {
  const allowed = { ...importRequest({ job: "01a260d5-5f01-7303-947a-ca206e1f4631" }), status: "allowed" };
  assert.deepEqual(detailsOf(allowed), [
    ["Counts", "nothing"],
    ["Problems", "none"],
    ["Job", "01a260d5-5f01-7303-947a-ca206e1f4631"],
  ]);
  assert.deepEqual(detailsOf({ ...importRequest({}), status: "denied" }), [
    ["Counts", "nothing"],
    ["Problems", "none"],
  ]);
});

// an assets request as the server answers it (Go's api.AssetsInitPlan)
const entry = (name, status, version, from) => ({ name, kind: "model", use: "game", status, version, from });
const assetsRequest = {
  id: "5555666677778888",
  kind: "assets",
  status: "pending",
  what: "write assets.json in /w/game",
  assets: {
    folder: "/w/game",
    project: "/w/game/.git",
    path: "/w/game/assets.json",
    strip: ["prop-", "kit-"],
    entries: [
      entry("char-06", "accepted", 1, ["char-06"]),
      entry("char-07", "wip", 0, ["char-07"]),
      entry("spruce-mature", "wip", 0, ["kit-spruce-mature", "prop-spruce-mature"]),
    ],
    merges: [{ name: "spruce-mature", slugs: ["kit-spruce-mature", "prop-spruce-mature"] }],
    kept: [],
    left: [],
  },
};

test("an assets request is worded with its folder and merges", () => {
  assert.equal(titleOf(assetsRequest), "Write assets.json in /w/game");
  assert.deepEqual(detailsOf(assetsRequest), [
    ["Entries", "1 accepted · 2 wip"],
    ["Strips", "prop-, kit-"],
  ]);
  // a fill that strips no prefix has no Strips row
  assert.deepEqual(detailsOf({ ...assetsRequest, assets: { ...assetsRequest.assets, strip: [] } }), [["Entries", "1 accepted · 2 wip"]]);
  assert.deepEqual(mergesOf(assetsRequest), ["spruce-mature ← kit-spruce-mature, prop-spruce-mature"]);
  assert.deepEqual(mergesOf(archive), []);
  assert.deepEqual(nowOf(assetsRequest), {});
});

test("a row's anchor is r- and the id's first 8 characters", () => {
  assert.equal(anchorOf("0123456789ab"), "r-01234567");
});

test("a project's Requests view shows its own requests and the machine's; outside a project, the machine's alone", () => {
  const mine = { project: "runner" };
  const other = { project: "studio" };
  const machine = { project: "" };
  assert.deepEqual([mine, other, machine].map((r) => shownIn(r, "runner")), [true, false, true]);
  assert.deepEqual([mine, other, machine].map((r) => shownIn(r, null)), [false, false, true]);
});

test("a settings request's widenings read as warning lines", () => {
  assert.equal(wideningWords({ kind: "root", root: "/work/runner/art", change: "new" }), "New folder agents may publish from: /work/runner/art");
  assert.equal(wideningWords({ kind: "profile", profile: "paint", change: "new" }), "Profile paint: new");
  assert.equal(wideningWords({ kind: "profile", profile: "paint", change: "command" }), "Profile paint: its command changed");
  assert.equal(wideningWords({ kind: "profile", profile: "paint", change: "folder" }), "Profile paint: its folder changed");
});

test("a settings request's changed files: spiffa.json, then the guide, then each style by its name; unchanged ones left out", () => {
  const before = {
    file: '{"guide": "GUIDE.md", "sceneStyles": {"dusk": "styles/dusk.json", "noon": "styles/noon.json"}}',
    files: { "GUIDE.md": "old", "styles/dusk.json": "{}", "styles/noon.json": "{}" },
  };
  const after = {
    file: '{"guide": "GUIDE.md", "roots": ["art"], "sceneStyles": {"dusk": "styles/dusk.json", "noon": "styles/noon.json"}}',
    files: { "GUIDE.md": "new", "styles/dusk.json": "{}", "styles/noon.json": '{"sun": 1}' },
  };
  assert.deepEqual(
    settingsFiles({ before, after }).map((f) => f.name),
    ["spiffa.json", "GUIDE.md", "styles/noon.json"],
  );
  // a first spiffa.json: every file is new
  const first = settingsFiles({ before: { file: "", files: {} }, after });
  assert.deepEqual(first.map((f) => [f.name, f.before]), [["spiffa.json", ""], ["GUIDE.md", ""], ["styles/dusk.json", ""], ["styles/noon.json", ""]]);
});

test("Allow all leaves out a settings request that widens anything: it is allowed on its own", () => {
  const settings = (widens) => ({ id: "5555666677778888", kind: "settings", status: "pending", what: "change the settings of atlas", settings: { widens } });
  assert.equal(allowedWithAll(settings([])), true);
  assert.equal(allowedWithAll(settings([{ kind: "root", root: "/srv/out" }])), false);
  assert.equal(allowedWithAll(settings([{ kind: "profile", profile: "game", change: "new" }])), false);
  assert.equal(allowedWithAll(archive), true);
  assert.equal(allowedWithAll(purge), true);
});
