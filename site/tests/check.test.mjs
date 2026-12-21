// make site-check's checks, each on a small built site in a temp folder: the base path, the media budget, symbolic
// links, the copies of the site's address, and the leak scan. The shapes the leak scan and the address check look for
// are joined at run time, so that this file holds none.
//   node --test site/tests/check.test.mjs        (in the checkout, after make site-deps)
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, test } from "node:test";
import { LIMITS, checkAddress, checkBase, checkMedia, checkPlaceholders, checkSymlinks, scanLeaks } from "../check.mjs";

const temps = [];
after(() => temps.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

// dist(files) → a temp folder holding files ({path: text or bytes})
function dist(files) {
  const dir = mkdtempSync(join(tmpdir(), "site-check-"));
  temps.push(dir);
  for (const [path, data] of Object.entries(files)) {
    mkdirSync(dirname(join(dir, path)), { recursive: true });
    writeFileSync(join(dir, path), data);
  }
  return dir;
}
const bytes = (n) => Buffer.alloc(n);
// clipsJson(name, seconds, {cues, poster}) → media/clips.json listing one clip, and its poster unless poster is false
const clipsJson = (name, seconds, { cues = [{ start: 0, end: 1 }], poster = true } = {}) => ({
  "media/clips.json": JSON.stringify({ clips: [{ name, clip: name, file: `${name}.mp4`, poster: `${name}.webp`, seconds, cues }] }),
  ...(poster && { [`media/${name}.webp`]: bytes(10) }),
});

test("root-relative paths carry the base", () => {
  const p = checkBase(dist({ "index.html": '<a href="/commands/">c</a><img src="/spiffa/x.webp"><video data-poster="/x.webp"></video><a href="#a">a</a><a href="https://e.org/">e</a>' }), "/spiffa");
  assert.deepEqual(p, ["index.html: /commands/ lacks the base /spiffa/", "index.html: /x.webp lacks the base /spiffa/"]);
});
test("each page is named, each address once a page", () => {
  const p = checkBase(dist({
    "a/index.html": '<a href="/b/">b</a> <a class="x" href=\'/b/\'>b</a>\n<script src="/s.js"></script>',
    "b/index.html": '<img srcset="/spiffa/1.webp 1x, /2.webp 2x"><a href="/spiffa-old/">o</a><a title="a > b" href="/">home</a>',
  }), "/spiffa");
  assert.deepEqual(p, [
    "a/index.html: /b/ lacks the base /spiffa/",
    "a/index.html: /s.js lacks the base /spiffa/",
    "b/index.html: /2.webp lacks the base /spiffa/",
    "b/index.html: /spiffa-old/ lacks the base /spiffa/",
    "b/index.html: / lacks the base /spiffa/",
  ]);
});
test("what is not an address of the page passes", () => {
  const html = '<a href="/spiffa">r</a><a href="/spiffa/#a">a</a><a href="//e.org/x">p</a><code>&lt;a href="/shown/"&gt;</code>' +
    '<button data-code=\'<a href="/copied/">\'>copy</button><!-- <a href="/gone/"> --><script>const s = \'<a href="/made/">\';</script>';
  assert.deepEqual(checkBase(dist({ "index.html": html }), "/spiffa"), []);
  // a site at the root of its own domain has no base to carry
  assert.deepEqual(checkBase(dist({ "index.html": '<a href="/commands/">c</a>' }), ""), []);
});

test("media limits", () => {
  assert.ok(checkMedia(dist({ "media/hero.mp4": bytes(3_000_001), ...clipsJson("hero", 20) }), LIMITS)
    .includes("media/hero.mp4: 3000001 bytes, over 3000000"));
  assert.ok(checkMedia(dist({ ...clipsJson("hero", 26) }), LIMITS).includes("media/hero.mp4: 26 s, over 25"));
  assert.ok(checkMedia(dist({ ...clipsJson("code", 10, { cues: [] }) }), LIMITS).includes("media/code.mp4 has no steps"));
  assert.ok(checkMedia(dist({ ...clipsJson("code", 10, { poster: false }) }), LIMITS).includes("media/code.webp: no such file"));
  assert.ok(checkMedia(dist({ "docs/img/a.webp": bytes(25_000_001) }), LIMITS).some((l) => /over 25000000 in all.*docs\/img\/a\.webp/.test(l)));
  assert.ok(checkMedia(dist({}), LIMITS).includes("no demo clips: record them (node tools/screenshots/film.mjs)"));
});
test("clips within their limits pass; one not listed does not", () => {
  const clip = { "media/code.mp4": bytes(3_000_000), ...clipsJson("code", 40) };
  assert.deepEqual(checkMedia(dist(clip), LIMITS), []);
  assert.deepEqual(checkMedia(dist({ ...clip, "media/old.mp4": bytes(1) }), LIMITS), ["media/old.mp4: not in media/clips.json"]);
  assert.deepEqual(checkMedia(dist(clipsJson("code", 40)), LIMITS), ["media/code.mp4: no such file"]);
});

test("a film has the limits of its clip, and is listed", () => {
  const entry = (name, clip) => ({ name, clip, file: `${name}.mp4`, poster: `${name}.webp`, seconds: 26, cues: [{ start: 0, end: 1 }] });
  const files = (...clips) => ({ "media/clips.json": JSON.stringify({ clips }), ...Object.fromEntries(clips.flatMap((c) => [[`media/${c.file}`, bytes(1)], [`media/${c.poster}`, bytes(1)]])) });
  assert.deepEqual(checkMedia(dist(files(entry("hero-narrow-light", "hero"), entry("code-narrow", "code"))), LIMITS), ["media/hero-narrow-light.mp4: 26 s, over 25"]);
});

test("no symlinks", () => {
  const dir = dist({ "index.html": "", "a/b.html": "" });
  symlinkSync("../index.html", join(dir, "a", "x"));
  assert.deepEqual(checkSymlinks(dir), ["a/x: a symlink (Pages without Actions drops it)"]);
  assert.deepEqual(checkSymlinks(dist({ "index.html": "" })), []);
});

test("placeholders GitHub would drop are named, with how to write them", () => {
  const dir = dist({ "docs/a.md": "# A\n\nIt says <URL> and \\<URL>.\n", "README.md": "`<id>`\n", "b.txt": "<URL>", "internal/x.md": "v<n>\n" });
  execFileSync("git", ["-c", "init.defaultBranch=main", "init", "-q", dir]);
  assert.deepEqual(checkPlaceholders(dir), ["docs/a.md:3: GitHub shows nothing for <URL>: write \\<URL>, or as code"]);
});
test("copies of the address agree", () => {
  const settings = { repo: "https://github.com/alex/spiffa", siteUrl: `https://alex${".github.io"}/spiffa/` };
  const at = (host, path) => `https://${host}${".github.io"}${path}`;
  const repo = dist({
    "package.json": `{\n  "homepage": "${at("x", "/other/")}"\n}\n`,
    "Cargo.toml": `homepage = "${at("alex", "/spiffa/")}"\n`,
    "docs/a.md": `Read [it](${at("alex", "/spiffa-old/")}).\n\nAnd ${at("alex", "/spiffa/b/#x")}, or ${at("moved", "/spiffa/b/")}.\n`,
    "docs/b.md": `Another project's docs: ${at("block", "/goose/docs/")}.\n`,
    ".gitignore": "ignored.md\n",
    "ignored.md": at("alex", "/gone/"),
  });
  execFileSync("git", ["-c", "init.defaultBranch=main", "init", "-q", repo]);
  execFileSync("git", ["-C", repo, "add", "package.json"]);
  const why = `is not under the site's address, ${settings.siteUrl} (tools/about.mjs)`;
  assert.deepEqual(checkAddress(repo, settings), [
    `docs/a.md:1: ${at("alex", "/spiffa-old/")} ${why}`,
    `docs/a.md:3: ${at("moved", "/spiffa/b/")} ${why}`,
    `package.json:2: ${at("x", "/other/")} ${why}`,
  ]);
});

test("the leak scan reads the built HTML", () => {
  const home = ["", "home", "bob", "x"].join("/");
  const tunnel = `${["quick", "brown", "fox", "jumps"].join("-")}.trycloudflare.com`;
  const found = scanLeaks(dist({
    "index.html": "<p>/home/alex/lantern</p>",
    "a/index.html": `<p>\n${home}</p>`,
    "media/clips.json": JSON.stringify({ lines: [`Remote: https://${tunnel}/`] }),
  }));
  assert.equal(found.length, 2, found.join("\n"));
  assert.match(found[0], /^a\/index\.html:2:1: home-path: /);
  assert.match(found[1], /^media\/clips\.json:1:\d+: tunnel-host: /);
});
test("the search box's translators may be named in a script, no one else", () => {
  const address = (...parts) => parts.join("@");
  const translator = address("jan", "cloudcannon.com");
  const found = scanLeaks(dist({ "pagefind/ui.js": `"${translator}", "${address("someone", "corp.io")}"`, "index.html": translator }));
  assert.deepEqual(found.map((line) => line.replace(/:\d+:\d+/, "")), [`index.html: email: ${translator}`, `pagefind/ui.js: email: ${address("someone", "corp.io")}`]);
});
test("a leak scan that cannot run is a problem, not a pass", () => {
  const [problem, ...rest] = scanLeaks(join(tmpdir(), "site-check-no-such-folder"));
  assert.match(problem, /is not a folder/);
  assert.deepEqual(rest, []);
});
