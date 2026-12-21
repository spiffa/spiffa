// The site as `make site` builds it from this checkout: the landing from the README, GitHub's heading ids, the search,
// the files Pages needs, and a dead anchor that fails the build. The dead anchor is built from a copy of the fixture repo
// (SPIFFA_SITE_ROOT), which replaces the site's content for a while, so the repo's site is built again at the end.
//   node --test site/tests/build.test.mjs        (in the checkout, after make site-deps; it runs make site)
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, before, test } from "node:test";
import { inputsOf } from "../lib/git.mjs";
import { headingIds, parse, plainText } from "../lib/links.mjs";
import { loadNav } from "../lib/nav.mjs";
import { sitePath } from "../lib/paths.mjs";
import { readmeSections } from "../lib/readme.mjs";
import { context } from "../sync.mjs";
import { ROOT, SITE, lockSite, makeSite } from "./site.mjs";

const FIXTURE = join(SITE, "tests", "fixtures", "repo");
const read = (path) => readFileSync(join(ROOT, path), "utf8");

const built = (r) => assert.equal(r.status, 0, `make site failed:\n${r.stdout}\n${r.stderr}`);

let release;
const temps = [];
before(async () => {
  release = await lockSite();
  built(makeSite());
});
after(() => {
  try {
    built(makeSite());
  } finally {
    temps.forEach((dir) => rmSync(dir, { recursive: true, force: true }));
    release?.();
  }
});

test("the landing has the README's bold first line as its headline, and under it the paragraph after", () => {
  const html = read("site/dist/index.html").replace(/\s+/g, " ");
  const [bold, pitch] = readmeSections(read("README.md")).get("").split("\n\n").filter((p) => !p.startsWith("<")).map((p) => p.replace(/\s+/g, " "));
  assert.match(html, new RegExp(`<h1[^>]*>\\s*${bold.replace(/\*\*/g, "").replace(/[.]/g, "\\.")}\\s*</h1>`));
  assert.ok(html.includes(pitch.slice(0, 60)), pitch);
});
test("GitHub-style anchors", () => assert.match(read("site/dist/data/index.html"), /id="spiffa_home-and-the-machine-settings"/));
test("every heading keeps the id GitHub gives it", () => {
  const ctx = context(ROOT);
  const missing = [];
  for (const page of ctx.pages) {
    const html = read(`site/dist${sitePath(page)}index.html`);
    const ids = new Set([...html.matchAll(/\sid="([^"]*)"/g)].map((m) => m[1]));
    // the landing shows the README's sections nav.json names; a page's title (its H1) is the page's own
    let want = page === "README.md" ? ctx.landingIds : headingIds(read(page));
    const h1 = parse(read(page)).children.find((node) => node.type === "heading" && node.depth === 1);
    if (page !== "README.md" && h1) want = [...want].filter((id) => id !== [...headingIds(`# ${plainText(h1)}`)][0]);
    for (const id of want) if (!ids.has(id)) missing.push(`${page}#${id}`);
  }
  assert.deepEqual(missing, []);
});
test("the build is finished for Pages: .nojekyll, and a manifest of what HEAD makes it from", () => {
  assert.equal(read("site/dist/.nojekyll"), "");
  const { version, inputs } = JSON.parse(read("site/dist/manifest.json"));
  assert.deepEqual([version, inputs], [JSON.parse(read("site/src/generated/meta.json")).version, inputsOf(ROOT)]);
});
test("search is built", () => assert.ok(existsSync(join(ROOT, "site/dist/pagefind/pagefind.js"))));
test("a dead anchor fails the build, naming it", () => {
  const copy = mkdtempSync(join(tmpdir(), "site-build-"));
  temps.push(copy);
  cpSync(FIXTURE, copy, { recursive: true });
  writeFileSync(join(copy, "docs/a.md"), `${readFileSync(join(copy, "docs/a.md"), "utf8")}\nSee [no such part of B](b.md#nope).\n`);
  execFileSync("git", ["-c", "init.defaultBranch=main", "init", "-q", copy]);
  const r = makeSite({ SPIFFA_SITE_ROOT: copy });
  assert.notEqual(r.status, 0, `the build passed:\n${r.stdout}`);
  assert.match(r.stdout + r.stderr, /#nope/);
});
