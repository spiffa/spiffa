// Publishing and its status, in temp repos: a bare origin and a clone of it holding the fixture repo, with a small
// built site in site/dist. Every push here goes to that temp origin.
//   node --test site/tests/publish.test.mjs        (in the checkout, after make site-deps)
import assert from "node:assert/strict";
import { copyFileSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, test } from "node:test";
import { finish } from "../finish.mjs";
import { fileAt, git, idOf, inputsOf, objectsOf } from "../lib/git.mjs";
import { push, stage } from "../publish.mjs";
import { sizeLine, status } from "../status.mjs";
import { SITE, restoreMedia } from "../sync.mjs";

// no setting of this machine's git applies, and every commit has a name
Object.assign(process.env, {
  GIT_CONFIG_GLOBAL: "/dev/null",
  GIT_CONFIG_NOSYSTEM: "1",
  GIT_AUTHOR_NAME: "Alex",
  GIT_AUTHOR_EMAIL: "alex@example.com",
  GIT_COMMITTER_NAME: "Alex",
  GIT_COMMITTER_EMAIL: "alex@example.com",
});

const temps = [];
after(() => temps.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

function write(dir, path, data) {
  mkdirSync(dirname(join(dir, path)), { recursive: true });
  writeFileSync(join(dir, path), data);
}
// commit(repo, files) → writes files and commits them by name; commitAndPush pushes main too
function commit(repo, files, message = "A change") {
  for (const [path, data] of Object.entries(files)) write(repo, path, data);
  git(repo, "add", "--", ...Object.keys(files));
  git(repo, "commit", "-q", "-m", message);
}
function commitAndPush(repo, files) {
  commit(repo, files);
  git(repo, "push", "-q", "origin", "main");
}
// build(repo, files) → a built site in site/dist, the page saying what files say, finished as make site does
function build(repo, files = {}) {
  const dist = join(repo, "site", "dist");
  rmSync(dist, { recursive: true, force: true });
  for (const [path, data] of Object.entries({ "index.html": "<h1>Spiffa</h1>", "_astro/a.css": "a{}", ...files })) write(dist, path, data);
  finish(repo);
}
// makeRepo(files) → {repo, origin}: the fixture repo committed on main and pushed to a bare origin, with its site built
function makeRepo(files = {}) {
  const top = mkdtempSync(join(tmpdir(), "site-publish-"));
  temps.push(top);
  const [origin, repo] = [join(top, "origin.git"), join(top, "repo")];
  git(top, "-c", "init.defaultBranch=main", "init", "-q", "--bare", origin);
  cpSync(join(SITE, "tests", "fixtures", "repo"), repo, { recursive: true });
  copyFileSync(join(SITE, ".gitignore"), join(repo, "site", ".gitignore"));
  for (const [path, data] of Object.entries(files)) write(repo, path, data);
  git(repo, "-c", "init.defaultBranch=main", "init", "-q");
  git(repo, "remote", "add", "origin", origin);
  git(repo, "add", "--all");
  git(repo, "commit", "-q", "-m", "The repo");
  git(repo, "push", "-q", "origin", "main");
  build(repo);
  return { repo, origin };
}
const manifestOf = (repo) => JSON.parse(readFileSync(join(repo, "site/dist/manifest.json"), "utf8"));

test("finish: .nojekyll, CNAME only off github.io, a manifest with no times, the same bytes twice", () => {
  const { repo } = makeRepo();
  const dist = join(repo, "site", "dist");
  assert.equal(readFileSync(join(dist, ".nojekyll"), "utf8"), "");
  assert.ok(!existsSync(join(dist, "CNAME")));
  const first = readFileSync(join(dist, "manifest.json"), "utf8");
  assert.deepEqual(JSON.parse(first), { version: "1.2.3", inputs: inputsOf(repo), demos: null, stills: null });
  build(repo);
  assert.equal(readFileSync(join(dist, "manifest.json"), "utf8"), first);

  const own = makeRepo({ "tools/about.mjs": 'export const AUTHOR = "Alex";\nexport const REPOSITORY = "https://github.com/alex/spiffa";\nexport const HOMEPAGE = "https://spiffa.example.org/";\n' }).repo;
  assert.equal(readFileSync(join(own, "site/dist/CNAME"), "utf8"), "spiffa.example.org\n");
});
test("finish: what the clips and the stills were recorded from", () => {
  const { repo } = makeRepo({ "docs/img/manifest.json": '{"recorded": {"page/src": "1"}}' });
  build(repo, { "media/clips.json": '{"recorded": {"page/src": "2"}, "clips": []}' });
  const { demos, stills } = manifestOf(repo);
  assert.deepEqual([demos, stills], [{ "page/src": "2" }, { "page/src": "1" }]);
});

test("the inputs: the README, the changelog, site/ and the folder of every page, never page/ itself", () => {
  const { repo } = makeRepo();
  const inputs = inputsOf(repo);
  assert.deepEqual(Object.keys(inputs), ["CHANGELOG.md", "README.md", "app/assets/icon.svg", "docs", "docs/guide", "page/docs", "site", "skills/spiffa", "tools/about.mjs"]);
  assert.equal(inputs.docs, git(repo, "rev-parse", "HEAD:docs"));
  git(repo, "rm", "-q", "-r", "docs/guide");
  git(repo, "commit", "-q", "-m", "No guide");
  assert.equal(inputsOf(repo)["page/docs"], inputs["page/docs"]);
  assert.deepEqual(objectsOf(repo, ["docs/guide"]), { "docs/guide": "none" });
});

test("the first stage makes an orphan gh-pages", () => {
  const { repo } = makeRepo();
  const { commit, files } = stage(repo);
  assert.ok(commit);
  assert.equal(files, 4);
  assert.ok(existsSync(join(repo, "site/.publish/.nojekyll")));
  assert.equal(idOf(repo, "gh-pages"), commit);
  assert.throws(() => git(repo, "merge-base", "main", "gh-pages"));
  assert.match(git(repo, "log", "--format=%s", "gh-pages"), /^Site of Spiffa 1\.2\.3 \(inputs [0-9a-f]{12}\)$/);
  assert.equal(git(repo, "status", "--porcelain"), "");
});
test("an unchanged build stages nothing", () => {
  const { repo } = makeRepo();
  stage(repo);
  assert.equal(stage(repo).commit, null);
  build(repo);
  assert.equal(stage(repo).commit, null);
});
test("the stage is the build's files exactly: ignored names kept, files gone from the build gone", () => {
  const { repo } = makeRepo();
  write(repo, ".git/info/exclude", "*.log\n");
  git(repo, "config", "core.autocrlf", "true");
  build(repo, { "a.log": "kept\r\n", "old/index.html": "old" });
  stage(repo);
  assert.equal(fileAt(repo, "gh-pages", "a.log").toString(), "kept\r\n");
  build(repo);
  stage(repo);
  assert.deepEqual(git(repo, "ls-tree", "-r", "--name-only", "gh-pages").split("\n"), [".nojekyll", "_astro/a.css", "index.html", "manifest.json"]);
});
test("a stage never pushed leaves nothing in what is pushed later", () => {
  const { repo, origin } = makeRepo();
  build(repo, { "index.html": "not approved" });
  const rejected = stage(repo).commit;
  build(repo, { "index.html": "approved" });
  const { commit } = stage(repo);
  push(repo, commit);
  assert.equal(git(origin, "rev-list", "gh-pages"), commit);
  build(repo, { "index.html": "not approved either" });
  stage(repo);
  build(repo, { "index.html": "the next one" });
  const next = stage(repo).commit;
  push(repo, next);
  assert.deepEqual(git(origin, "rev-list", "gh-pages").split("\n"), [next, commit]);
  assert.throws(() => git(origin, "cat-file", "-e", rejected));
  // a build back at the published site needs no commit, and drops the one staged
  build(repo, { "index.html": "staged" });
  stage(repo);
  build(repo, { "index.html": "the next one" });
  assert.equal(stage(repo).commit, null);
  assert.equal(idOf(repo, "gh-pages"), next);
});
test("stage refuses a symlink, an unfinished build and a dirty tree", () => {
  const { repo } = makeRepo();
  const dist = join(repo, "site", "dist");
  symlinkSync("index.html", join(dist, "x"));
  assert.throws(() => stage(repo), /x: a symlink/);
  rmSync(join(dist, "x"));
  rmSync(join(dist, "manifest.json"));
  assert.throws(() => stage(repo), /run make site-check/);
  build(repo);
  write(repo, "docs/a.md", "# A\n\nChanged.\n");
  assert.throws(() => stage(repo), /not committed:\n.*docs\/a\.md/);
  assert.equal(idOf(repo, "gh-pages"), null);
});
test("a lost worktree is made again, on the branch here or origin's", () => {
  const { repo } = makeRepo();
  const { commit } = stage(repo);
  rmSync(join(repo, "site/.publish"), { recursive: true });
  assert.equal(stage(repo).commit, null);
  push(repo, commit);
  git(repo, "worktree", "remove", "--force", "site/.publish");
  git(repo, "branch", "-q", "-D", "gh-pages");
  assert.equal(stage(repo).commit, null);
  assert.equal(idOf(repo, "gh-pages"), commit);
  // a folder that is another repository's, or on another branch, is never emptied
  git(join(repo, "site/.publish"), "checkout", "-q", "--detach");
  assert.throws(() => stage(repo), /not a worktree on gh-pages/);
});

test("push refuses a wrong id, a dirty tree, an unpushed HEAD", () => {
  const { repo, origin } = makeRepo();
  assert.throws(() => push(repo, "0".repeat(40)), /no gh-pages branch here/);
  const { commit } = stage(repo);
  assert.throws(() => push(repo, git(repo, "rev-parse", "HEAD")), new RegExp(`gh-pages is at ${commit}`));
  assert.throws(() => push(repo, commit.slice(0, 12)), /by its whole id/);
  write(repo, "docs/new.md", "# New\n");
  assert.throws(() => push(repo, commit), /not committed:\n.*docs\/new\.md/);
  git(repo, "add", "docs/new.md");
  git(repo, "commit", "-q", "-m", "Not pushed");
  assert.throws(() => push(repo, commit), /HEAD is not on origin\/main/);
  assert.equal(idOf(origin, "gh-pages"), null);
});
test("push sends gh-pages only, no tags, never forced", () => {
  const { repo, origin } = makeRepo();
  const first = stage(repo).commit;
  git(repo, "config", "push.followTags", "true");
  git(repo, "tag", "-a", "v1", "-m", "v1", first);
  push(repo, first);
  assert.equal(git(origin, "rev-parse", "gh-pages"), git(repo, "rev-parse", "gh-pages"));
  assert.equal(git(origin, "tag", "--list"), "");
  assert.deepEqual(git(origin, "for-each-ref", "--format=%(refname)").split("\n"), ["refs/heads/gh-pages", "refs/heads/main"]);

  // another clone publishes between this one's stage and its push
  build(repo, { "index.html": "from here" });
  const mine = stage(repo).commit;
  const other = join(dirname(repo), "other");
  git(dirname(repo), "clone", "-q", "--branch", "gh-pages", origin, other);
  commit(other, { "index.html": "from elsewhere" });
  git(other, "push", "-q", "origin", "gh-pages");
  const theirs = git(origin, "rev-parse", "gh-pages");
  assert.throws(() => push(repo, mine), /gh-pages moved in the site's repository: stage again/);
  assert.equal(git(origin, "rev-parse", "gh-pages"), theirs);
  // as it says: stage again, which fetches, then push
  const again = stage(repo).commit;
  push(repo, again);
  assert.deepEqual(git(origin, "rev-list", "gh-pages").split("\n"), [again, theirs, first]);
});

test("with a SITE_REPOSITORY the site goes there, and origin gets no gh-pages", () => {
  const top = mkdtempSync(join(tmpdir(), "site-repository-"));
  temps.push(top);
  const site = join(top, "site.git");
  git(top, "-c", "init.defaultBranch=main", "init", "-q", "--bare", site);
  const about = readFileSync(join(SITE, "tests", "fixtures", "repo", "tools", "about.mjs"), "utf8");
  const { repo, origin } = makeRepo({ "tools/about.mjs": `${about}export const SITE_REPOSITORY = ${JSON.stringify(site)};\n` });
  const { commit } = stage(repo);
  push(repo, commit);
  assert.equal(git(site, "rev-parse", "gh-pages"), commit);
  assert.equal(idOf(origin, "gh-pages"), null);
});
test("status: 2 never published, 0 current, 1 after a docs commit naming docs", async () => {
  const { repo } = makeRepo();
  const none = await status(repo);
  assert.equal(none.exit, 2);
  assert.match(none.lines[0], /^site: never published/);
  const { commit } = stage(repo);
  const staged = await status(repo);
  assert.equal(staged.exit, 0);
  assert.match(staged.lines[0], /^site: current: Spiffa 1\.2\.3, staged here at [0-9a-f]{12}, not published$/);
  push(repo, commit);
  const current = await status(repo);
  assert.equal(current.exit, 0, current.lines.join("\n"));
  assert.match(current.lines[0], /^site: current: Spiffa 1\.2\.3, published at /);
  assert.ok(current.lines.some((line) => /^gh-pages: \d+\.\d MB in all its commits$/.test(line)), current.lines.join("\n"));
  commitAndPush(repo, { "docs/a.md": "# A\n\nChanged.\n" });
  const stale = await status(repo);
  assert.equal(stale.exit, 1);
  assert.match(stale.lines[0], /^site: stale: changed since it was published at [0-9a-f]{12}: docs$/);
  commitAndPush(repo, { Makefile: readFileSync(join(repo, "Makefile"), "utf8").replace("1.2.3", "1.3.0") });
  assert.match((await status(repo)).lines[0], /: docs, the version \(1\.2\.3, now 1\.3\.0\)$/);
});
test("status reads origin: a site published elsewhere, a branch gone, an origin not reached", async () => {
  const { repo, origin } = makeRepo();
  push(repo, stage(repo).commit);
  const other = join(dirname(repo), "other");
  git(dirname(repo), "clone", "-q", origin, other);
  assert.equal((await status(other)).exit, 0);
  git(origin, "update-ref", "-d", "refs/heads/gh-pages");
  assert.equal((await status(other)).exit, 2);
  git(repo, "remote", "set-url", "origin", join(dirname(repo), "nowhere.git"));
  const { exit, lines } = await status(repo);
  assert.equal(exit, 0);
  assert.match(lines[0], /^the site's repository: not reached, so this is as last fetched \(/);
});
test("status survives a fresh history with the same trees", async () => {
  const { repo } = makeRepo();
  push(repo, stage(repo).commit);
  git(repo, "checkout", "-q", "--orphan", "fresh");
  git(repo, "commit", "-q", "-m", "One commit");
  git(repo, "branch", "-M", "main");
  assert.equal(git(repo, "rev-list", "--count", "HEAD"), "1");
  const { exit, lines } = await status(repo);
  assert.equal(exit, 0, lines.join("\n"));
});
test("demos stale when page/src changed since recording", async () => {
  const { repo } = makeRepo({ "page/src/app.js": "1\n", "tools/screenshots/film.mjs": "1\n" });
  const recorded = objectsOf(repo, ["page/src", "tools/screenshots"]);
  build(repo, { "media/clips.json": JSON.stringify({ recorded, clips: [] }) });
  push(repo, stage(repo).commit);
  const before = await status(repo);
  assert.equal(before.exit, 0);
  assert.ok(before.lines.includes("demos: current"), before.lines.join("\n"));
  commitAndPush(repo, { "page/src/app.js": "2\n" });
  const after = await status(repo);
  assert.equal(after.exit, 1);
  assert.match(after.lines[0], /^site: current/);
  assert.ok(after.lines.includes("demos: stale: changed since they were recorded: page/src"), after.lines.join("\n"));
});
test("stills taken from an older page are named, and leave the site current", async () => {
  const { repo } = makeRepo({ "page/src/app.js": "1\n", "docs/img/manifest.json": '{"recorded": {"page/src": "older"}}' });
  push(repo, stage(repo).commit);
  const { exit, lines } = await status(repo);
  assert.equal(exit, 0);
  assert.ok(lines.includes("stills: stale: changed since docs/img was taken: page/src (node tools/screenshots/shoot.mjs)"), lines.join("\n"));
});
test("a gh-pages past 200 MB asks for the owner", () => {
  assert.equal(sizeLine(200e6), "gh-pages: 200.0 MB in all its commits");
  assert.equal(sizeLine(200_100_000), "gh-pages: 200.1 MB in all its commits; past 200 MB: ask the owner before squashing");
});
test("--live asks the published address: pages, _astro/, the manifest and a byte range", async () => {
  // a server as Pages should be, of what origin's gh-pages holds; `break` a path to answer it wrongly
  const answers = new Map();
  let broken = null;
  const server = createServer((req, res) => {
    const path = req.url.replace(/^\/spiffa\//, "");
    const body = path === broken ? undefined : answers.get(path);
    if (body === undefined) return void res.writeHead(404).end();
    if (!req.headers.range) return void res.writeHead(200).end(body);
    res.writeHead(206, { "Content-Range": `bytes 0-1/${body.length}` }).end(body.subarray(0, 2));
  });
  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  try {
    const home = `http://127.0.0.1:${server.address().port}/spiffa/`;
    const { repo } = makeRepo({ "tools/about.mjs": `export const AUTHOR = "Alex";\nexport const REPOSITORY = "https://github.com/alex/spiffa";\nexport const HOMEPAGE = "${home}";\n` });
    assert.ok((await status(repo, { live: true })).lines.includes("live: nothing is published yet"));
    const files = { "guide/first-steps/index.html": "steps", "media/hero.mp4": "0123456789" };
    build(repo, files);
    push(repo, stage(repo).commit);
    for (const path of ["index.html", "_astro/a.css", "manifest.json", "guide/first-steps/index.html", "media/hero.mp4"])
      answers.set(path.replace(/index\.html$/, ""), readFileSync(join(repo, "site/dist", path)));
    const good = await status(repo, { live: true });
    assert.equal(good.exit, 0, good.lines.join("\n"));
    assert.deepEqual(good.lines.filter((line) => line.startsWith("live:")),
      ["live: /: 200", "live: guide/first-steps/: 200", "live: _astro/a.css: 200", "live: manifest.json: 200", "live: media/hero.mp4: 206"]);
    broken = "_astro/a.css";
    answers.set("manifest.json", Buffer.from("{}"));
    const bad = await status(repo, { live: true });
    assert.equal(bad.exit, 1);
    assert.ok(bad.lines.includes("live: _astro/a.css: answered 404, not 200"), bad.lines.join("\n"));
    assert.ok(bad.lines.some((line) => /^live: manifest\.json: is not gh-pages' own/.test(line)), bad.lines.join("\n"));
  } finally {
    server.close();
  }
});

test("restoreMedia brings back a clip from gh-pages", () => {
  const { repo, origin } = makeRepo();
  assert.deepEqual(restoreMedia(repo), []);
  const clips = { clips: [{ name: "hero", file: "hero.mp4", poster: "hero.webp" }, { name: "code", file: "code.mp4", poster: "code.webp" }] };
  const media = { "media/clips.json": JSON.stringify(clips), "media/hero.mp4": Buffer.from([0, 255, 13, 10]), "media/hero.webp": "h", "media/code.mp4": "c", "media/code.webp": "w" };
  build(repo, media);
  push(repo, stage(repo).commit);
  // a fresh clone, which has only origin's branch
  const other = join(dirname(repo), "other");
  git(dirname(repo), "clone", "-q", origin, other);
  const at = (name) => join(other, "site/public/media", name);
  assert.deepEqual(restoreMedia(other), Object.keys(media).sort());
  assert.deepEqual(readFileSync(at("hero.mp4")), media["media/hero.mp4"]);
  // a clip recorded here stays, and one its clips.json dropped does not come back
  write(other, "site/public/media/hero.mp4", "recorded here");
  write(other, "site/public/media/clips.json", JSON.stringify({ clips: clips.clips.slice(0, 1) }));
  for (const name of ["hero.webp", "code.mp4", "code.webp"]) rmSync(at(name));
  assert.deepEqual(restoreMedia(other), ["media/hero.webp"]);
  assert.equal(readFileSync(at("hero.mp4"), "utf8"), "recorded here");
  assert.ok(!existsSync(at("code.mp4")));
});
