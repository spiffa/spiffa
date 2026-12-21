// The site's sync: a page's address from its repo path, the one address setting, the menu, links rewritten by their
// position in the source, the pages it writes and the problems it names. The fixture repo in fixtures/repo is copied
// into a temp folder made a git checkout, as sync lists a checkout's files through git.
//   node --test site/tests/sync.test.mjs
import { sitePath, slugOf } from "../lib/paths.mjs";
import { cnameFor, loadSettings } from "../lib/settings.mjs";
import { expandNav, loadNav, sidebar, unmapped } from "../lib/nav.mjs";
import { labelCells, placeholders, rewrite } from "../lib/links.mjs";
import { landingMarkdown, readmeSections } from "../lib/readme.mjs";
import { context, landingOf, sync } from "../sync.mjs";
import YAML from "yaml";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";

const SITE = join(dirname(fileURLToPath(import.meta.url)), "..");
const ROOT = join(SITE, "..");
const FIXTURE = join(SITE, "tests", "fixtures", "repo");

const temps = [];
after(() => temps.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

// copyFixture({add, edit}) → a temp copy of the fixture repo, a git checkout whose files are all untracked; add writes
// files ({path: text}), edit changes them ({path: (text) => text})
function copyFixture({ add = {}, edit = {} } = {}) {
  const dir = mkdtempSync(join(tmpdir(), "site-sync-"));
  temps.push(dir);
  cpSync(FIXTURE, dir, { recursive: true });
  for (const [path, text] of Object.entries(add)) {
    mkdirSync(dirname(join(dir, path)), { recursive: true });
    writeFileSync(join(dir, path), text);
  }
  for (const [path, change] of Object.entries(edit)) writeFileSync(join(dir, path), change(readFileSync(join(dir, path), "utf8")));
  execFileSync("git", ["-c", "init.defaultBranch=main", "init", "-q", dir]);
  return dir;
}
// syncFixture(changes, options) → sync's answer on a changed copy of the fixture (by default writing nothing)
const syncFixture = (changes, { check = true } = {}) => sync(copyFixture(changes), { check });

const REPO = copyFixture();
const CTX = context(REPO);
// rw(text, from) → rewrite with the fixture repo's pages, files, settings and landing
const rw = (text, from) => rewrite(text, from, CTX);

test("sitePath", () => {
  assert.equal(sitePath("README.md"), "/");
  assert.equal(sitePath("docs/guide/first-steps.md"), "/guide/first-steps/");
  assert.equal(sitePath("docs/commands.md"), "/commands/");
  assert.equal(sitePath("CHANGELOG.md"), "/changelog/");
  assert.equal(sitePath("skills/spiffa/SKILL.md"), "/skills/spiffa/");
  assert.equal(sitePath("skills/spiffa/references/models.md"), "/skills/spiffa/references/models/");
  assert.equal(sitePath("page/docs/automation.md"), "/page/docs/automation/");
});
test("slugOf is the content id", () => {
  assert.equal(slugOf("README.md"), "index");
  assert.equal(slugOf("docs/guide/first-steps.md"), "guide/first-steps");
  assert.equal(slugOf("skills/spiffa/SKILL.md"), "skills/spiffa");
  assert.equal(slugOf("CHANGELOG.md"), "changelog");
});

test("the settings come from tools/about.mjs", () =>
  assert.deepEqual(loadSettings(REPO), {
    url: "https://spiffa.github.io",
    base: "/spiffa",
    repo: "https://github.com/spiffa/spiffa",
    author: { name: "Timo Korkalainen", url: "https://github.com/timokorkalainen" },
    siteUrl: "https://spiffa.github.io/spiffa/",
  }));
const REAL_ABOUT = join(ROOT, "tools", "about.mjs");
test("the fixture's tools/about.mjs holds the real one's values", { skip: !existsSync(REAL_ABOUT) && "tools/about.mjs is not in this checkout yet" }, async () => {
  const real = await import(pathToFileURL(REAL_ABOUT).href);
  const copy = await import(pathToFileURL(join(FIXTURE, "tools", "about.mjs")).href);
  for (const name of ["AUTHOR", "AUTHOR_URL", "REPOSITORY"]) assert.equal(copy[name], real[name], name);
});
test("a CNAME only off github.io", () => {
  assert.equal(cnameFor({ url: "https://spiffa.github.io" }), null);
  assert.equal(cnameFor({ url: "https://spiffa.example.org" }), "spiffa.example.org");
});

test("a doc link keeps its GitHub anchor", () =>
  assert.equal(rw("[x](b.md#spiffa_home-and-the-machine-settings)", "docs/a.md").text,
    "[x](/spiffa/b/#spiffa_home-and-the-machine-settings)"));
test("links up and across folders", () => {
  assert.equal(rw("[c](../page/docs/c.md)", "docs/a.md").text, "[c](/spiffa/page/docs/c/)");
  assert.equal(rw("[a](../../docs/a.md)", "page/docs/c.md").text, "[a](/spiffa/a/)");
});
test("a file not on the site goes to GitHub", () => {
  assert.equal(rw("[g](../internal/x.go)", "docs/a.md").text, "[g](https://github.com/spiffa/spiffa/blob/main/internal/x.go)");
  assert.equal(rw("[l](../LICENSE)", "docs/a.md").text, "[l](https://github.com/spiffa/spiffa/blob/main/LICENSE)");
  assert.equal(rw("[i](../internal/)", "docs/a.md").text, "[i](https://github.com/spiffa/spiffa/tree/main/internal/)");
});
test("README anchors: on the landing, else GitHub's README", () => {
  assert.equal(rw("[h](../README.md#how-it-works)", "docs/a.md").text, "[h](/spiffa/#how-it-works)");
  assert.equal(rw("[i](../README.md#install)", "docs/a.md").text, "[i](https://github.com/spiffa/spiffa#install)");
  assert.equal(rw("[r](README.md)", "CHANGELOG.md").text, "[r](/spiffa/)");
  assert.equal(rw("[i](#install)", "README.md").text, "[i](https://github.com/spiffa/spiffa#install)");
});
test("a README anchor with no heading is a problem, on the landing or not", () => {
  assert.deepEqual(rw("[i](../README.md#instal)", "docs/a.md").problems, ["docs/a.md: ../README.md#instal: no heading #instal in README.md"]);
  assert.deepEqual(rw("[n](#nope)", "README.md").problems, ["README.md: #nope: no heading #nope in README.md"]);
  // an anchor written percent-encoded is the heading's id decoded
  assert.deepEqual(rw("[i](../README.md#%69nstall)", "docs/a.md").problems, []);
});
test("a missing target is a problem", () =>
  assert.deepEqual(rw("[n](nope.md)", "docs/a.md").problems, ["docs/a.md: nope.md: no such file"]));
test("the site's own address is checked like a relative link", () => {
  assert.equal(rw("[c](https://spiffa.github.io/spiffa/b/#x)", "docs/a.md").text, "[c](/spiffa/b/#x)");
  assert.match(rw("[c](https://spiffa.github.io/spiffa/gone/)", "docs/a.md").problems[0], /no page/);
  assert.match(rw("See https://spiffa.github.io/spiffa/gone/ there.", "docs/a.md").problems[0], /no page/);
});
test("other addresses, same-page anchors and mail links stay", () => {
  const src = "[w](https://example.org/a.md) [s](#here) [m](mailto:alex@example.com) <https://example.org/>";
  assert.deepEqual(rw(src, "docs/a.md"), { text: src, problems: [], copies: [] });
});
test("a picture becomes two themed images and their copies", () => {
  const r = rw('<picture>\n  <source media="(prefers-color-scheme: dark)" srcset="docs/img/p.webp">\n  <img src="docs/img/p-light.webp" alt="A">\n</picture>', "README.md");
  assert.match(r.text, /<div class="still">\n<a class="dark-only" href="\/spiffa\/docs\/img\/p\.webp"><img src="\/spiffa\/docs\/img\/p\.webp" alt="A" width="4" height="4" loading="lazy" class="dark-only"><\/a>/);
  // with sources for a phone there is one more of each, each shown at its width
  const four = rw('<picture>\n  <source media="(max-width: 640px) and (prefers-color-scheme: dark)" srcset="docs/img/model.webp">\n  <source media="(max-width: 640px)" srcset="docs/img/p.webp">\n  <source media="(prefers-color-scheme: dark)" srcset="docs/img/p.webp">\n  <img src="docs/img/p-light.webp" alt="A">\n</picture>', "README.md");
  assert.deepEqual([...four.text.matchAll(/<img src="\/spiffa\/docs\/img\/([^"]*)"[^>]*class="([^"]*)"/g)].map((m) => m.slice(1, 3)),
    [["p.webp", "wide-only dark-only"], ["p-light.webp", "wide-only light-only"], ["model.webp", "narrow-only dark-only"], ["p.webp", "narrow-only light-only"]]);
  assert.match(four.text, /model\.webp" alt="A" width="16" height="10"/);
  // one in a line of text stays in the line, without a link of its own
  assert.equal(rw('See <picture><source media="(prefers-color-scheme: dark)" srcset="docs/img/p.webp"><img src="docs/img/p-light.webp" alt="A"></picture> here.', "README.md").text,
    'See <img src="/spiffa/docs/img/p.webp" alt="A" class="dark-only">\n<img src="/spiffa/docs/img/p-light.webp" alt="A" class="light-only"> here.');
  assert.match(r.text, /<img src="\/spiffa\/docs\/img\/p-light\.webp" alt="A" [^>]*class="light-only">/);
  assert.deepEqual(r.copies.sort(), ["docs/img/p-light.webp", "docs/img/p.webp"]);
});
test("pictures and HTML links elsewhere", () => {
  const r = rw('![P](img/p.webp)\n\n<a href="b.md">B</a> <img src="img/p-light.webp" alt="L">\n\n[ref]: ../LICENSE\n', "docs/a.md");
  assert.equal(r.text, '![P](/spiffa/docs/img/p.webp)\n\n<a href="/spiffa/b/">B</a> <img src="/spiffa/docs/img/p-light.webp" alt="L">\n\n[ref]: https://github.com/spiffa/spiffa/blob/main/LICENSE\n');
  assert.deepEqual(r.copies.sort(), ["docs/img/p-light.webp", "docs/img/p.webp"]);
  assert.deepEqual(rw("![G](../internal/x.go)", "docs/a.md").problems, ["docs/a.md: ../internal/x.go: the site shows pictures from docs/ only"]);
});
test("a definition a picture uses is a picture", () => {
  const r = rw("![L][l]\n\n[l]: img/p.webp\n", "docs/a.md");
  assert.equal(r.text, "![L][l]\n\n[l]: /spiffa/docs/img/p.webp\n");
  assert.deepEqual(r.copies, ["docs/img/p.webp"]);
  // the reference is matched as CommonMark matches it (case and spaces folded), before or after the definition
  assert.equal(rw("[My  Logo]: img/p.webp\n\n![x][my logo]\n", "docs/a.md").text, "[My  Logo]: /spiffa/docs/img/p.webp\n\n![x][my logo]\n");
  assert.deepEqual(rw("![G][g]\n\n[g]: ../internal/x.go\n", "docs/a.md").problems, ["docs/a.md: ../internal/x.go: the site shows pictures from docs/ only"]);
});
test("a heading swallowed by an HTML block is a problem, naming the heading", () => {
  const src = '<picture>\n  <img src="img/p.webp" alt="P">\n</picture>\n## Also\n\nText.\n';
  assert.deepEqual(rw(src, "docs/a.md").problems, ["docs/a.md: ## Also: a heading inside an HTML block: put a blank line before it"]);
  // a comment, a <pre> or a <script> may hold a # line on purpose
  assert.deepEqual(rw("<!--\n## Hidden\n-->\n\n<pre>\n# a shell comment\n</pre>\n\n<div>\n<!--\n# note\n-->\n</div>\n", "docs/a.md").problems, []);
});
test("a placeholder in angle brackets is shown, not taken for a tag", () => {
  assert.equal(rw('It says "Local: <URL>", then "<remote URL> (v<n>)".', "docs/a.md").text, 'It says "Local: &lt;URL>", then "&lt;remote URL> (v&lt;n>)".');
  assert.equal(rw("| <main> | `<main>` |\n|---|---|", "docs/a.md").text, "| &lt;main> | `<main>` |\n|---|---|");
  // the HTML the docs are written with stays, and so does a tag with attributes
  const html = 'Press <kbd>N</kbd>.<br>\n<details>\n<summary>More</summary>\n\nText <sup id="x">1</sup>.\n\n</details>';
  assert.equal(rw(html, "docs/a.md").text, html);
});
test("placeholders() finds what GitHub shows nothing for, by its line", () =>
  assert.deepEqual(placeholders("# A\n\nIt says <URL>, \\<URL>, `<URL>` and <kbd>N</kbd>.\n\n| <why not> |\n|---|\n\n```\n<id>\n```\n"),
    [{ line: 3, text: "<URL>" }, { line: 5, text: "<why not>" }]));
test("a table's cells get their column's name, for a screen too narrow for columns", () => {
  const md = "| Kind | What *you* see | Where |\n|---|---|---|\n| Text | [Plain](a.md) text | A passage |\n| Sound | | A moment |\n";
  assert.equal(labelCells(md), '| Kind | What *you* see | Where |\n|---|---|---|\n| Text | <span class="cell-label">What you see</span> [Plain](a.md) text | <span class="cell-label">Where</span> A passage |\n| Sound | | <span class="cell-label">Where</span> A moment |\n');
  assert.match(landingOf(CTX).text, /\| Text \| <span class="cell-label">Where a note goes<\/span> \[A passage\]/);
});
test("code, tables and mermaid", () => {
  const src = "| a | [b](b.md) |\n|---|---|\n\n```\n[x](nope.md)\n```\n\n`[y](nope.md)`\n\n```mermaid\nflowchart LR\n```\n";
  const r = rw(src, "docs/a.md");
  assert.ok(r.text.includes("| a | [b](/spiffa/b/) |\n|---|---|"));
  assert.ok(r.text.includes("```\n[x](nope.md)\n```") && r.text.includes("`[y](nope.md)`"));
  assert.ok(!r.text.includes("mermaid"));
  assert.deepEqual(r.problems, []);
});

test("the README's intro and sections", () => {
  const sections = readmeSections(readFileSync(join(FIXTURE, "README.md"), "utf8"));
  assert.deepEqual([...sections.keys()], ["", "How it works", "What you can review", "Install"]);
  assert.match(sections.get(""), /^\*\*What it is, in short\.\*\*\n\nSpiffa is the program these pages describe\./);
  assert.ok(!sections.get("").includes("<h1>"));
  assert.match(sections.get("Install"), /^## Install\n\nBuild it from source/);
});
test("the landing: the intro, the sections named, then the README's definitions written outside them", () => {
  const readme = "# T\n\nIntro [page A][a] and ![P][p].\n\n## How it works\n\nSee [b][].\n\n[c]: docs/b.md\n\n## Install\n\nX [c][].\n\n[a]: docs/a.md\n[p]: docs/img/p.webp\n[b]: docs/nope.md\n";
  const md = landingMarkdown(readme, ["How it works", "Gone"]);
  assert.equal(md, "Intro [page A][a] and ![P][p].\n\n## How it works\n\nSee [b][].\n\n[c]: docs/b.md\n\n[a]: docs/a.md\n[p]: docs/img/p.webp\n[b]: docs/nope.md");
  const r = rw(md, "README.md");
  assert.deepEqual(r.problems, ["README.md: docs/nope.md: no such file"]);
  assert.deepEqual(r.copies, ["docs/img/p.webp"]);
  assert.ok(r.text.includes("[a]: /spiffa/a/"), r.text);
  assert.equal(landingMarkdown("Intro.\n", []), "Intro.");
});
test("the landing: a splash page with the README's bold first line as its headline, the paragraph after it under it, its picture the hero's", () => {
  const r = landingOf(CTX);
  assert.deepEqual(r.problems, []);
  assert.deepEqual(r.copies.sort(), ["docs/img/p-light.webp", "docs/img/p.webp"]);
  const [, front, body] = /^---\n([\s\S]*?)\n---\n\n([\s\S]*)$/.exec(r.text);
  assert.deepEqual(YAML.parse(front), {
    title: "Spiffa",
    description: "Spiffa is the program these pages describe.",
    template: "splash",
    head: [{ tag: "title", content: "Spiffa" }],
    hero: {
      title: "What it is, in short.",
      tagline: "Spiffa is the program these pages describe. The intro links page A.",
      image: {
        html: '<div class="still">\n<a class="dark-only" href="/spiffa/docs/img/p.webp"><img src="/spiffa/docs/img/p.webp" alt="A picture of the program" width="4" height="4" loading="lazy" class="dark-only"></a>\n' +
          '<a class="light-only" href="/spiffa/docs/img/p-light.webp"><img src="/spiffa/docs/img/p-light.webp" alt="A picture of the program" width="4" height="4" loading="lazy" class="light-only"></a>\n</div>',
      },
      actions: [
        { text: "Install", link: `${CTX.settings.repo}#install` },
        { text: "GitHub", link: CTX.settings.repo, variant: "secondary", icon: "external" },
      ],
    },
  });
  // the rest: the sections nav.json names, the mermaid block dropped, never the tagline, the picture or Install
  assert.match(body, /^## How it works\n+1\. \*\*An agent publishes\.\*\*/);
  assert.ok(body.includes("## What you can review") && !body.includes("## Install") && !body.includes("mermaid") && !body.includes("<picture"), body);
  // the tagline is text in HTML
  const amp = landingOf(context(copyFixture({ edit: { "README.md": (t) => t.replace("these pages describe.", "these pages (a < b & c) describe.") } })));
  assert.match(amp.text, /tagline: Spiffa is the program these pages \(a &lt; b &amp; c\) describe\./);
});

// a recorded clip, as film.mjs lists one in clips.json, and the words of its step, as steps.json has them
const clip = (name) => ({ name, clip: name, cut: "wide", theme: "dark", file: `${name}.mp4`, poster: `${name}.webp`, seconds: 1, width: 1440, height: 900, cues: [{ start: 0, end: 1 }], lines: [`$ spiffa get ${name}`] });
const words = (names) => Object.fromEntries(names.map((name) => [name, { title: `The ${name} clip`, steps: [`In ${name}`] }]));
// the fixture with clips of these names recorded
const filmed = (names, { add, ...changes } = {}) =>
  copyFixture({ ...changes, add: { "site/public/media/clips.json": JSON.stringify({ clips: names.map(clip) }), "site/steps.json": JSON.stringify(words(names)), ...add } });
test("the landing with clips: the hero clip plays in the hero, and the README's picture stays in the text", () => {
  const r = landingOf(context(filmed(["hero", "code"])));
  const [, front, body] = /^---\n([\s\S]*?)\n---\n\n([\s\S]*)$/.exec(r.text);
  const { html } = YAML.parse(front).hero.image;
  assert.match(html, /^<figure class="demo not-content">\n<div class="clip" data-state="waiting" data-plays>\n/);
  assert.match(html, /<button type="button" aria-current="step">.*In hero<\/span><\/button>/);
  assert.match(html, /<video muted playsinline .*data-src="\/spiffa\/media\/hero\.mp4"/);
  assert.match(html, /<details class="transcript">.*\$ spiffa get hero/);
  assert.match(body, /^<div class="still">\n<a [^>]*><img src="\/spiffa\/docs\/img\/p\.webp" alt="A picture of the program" [^>]*class="dark-only">/);
});
test("a marker becomes the clip; an unknown one is a problem", () => {
  const page = "# A\n\nBefore.\n\n<!-- clip: code -->\n\nAfter.\n\n```\n<!-- clip: nope -->\n```\n";
  const edit = { "docs/a.md": () => page };
  const root = filmed(["hero", "code"], { edit });
  assert.deepEqual(sync(root).problems, []);
  const text = readFileSync(join(root, "site/src/content/docs/a.md"), "utf8");
  const made = /Before\.\n\n(<figure class="demo not-content">\n[\s\S]*\n<\/figure>)\n\nAfter\./.exec(text)?.[1];
  assert.ok(made?.includes('data-src="/spiffa/media/code.mp4"') && made.includes("In code") && !made.includes("\n\n"), text);
  // in a text it waits for its reader
  assert.doesNotMatch(made, /data-plays/);
  assert.ok(text.includes("```\n<!-- clip: nope -->\n```"), "a marker in a code block is code");
  // the clip has the page's whole width
  assert.match(text, /^tableOfContents: false$/m);
  assert.deepEqual(sync(filmed(["hero"], { edit }), { check: true }).problems, ['docs/a.md: clip "code" is not in clips.json']);
  // while nothing is recorded a marker shows nothing, and the page is as any other
  const bare = copyFixture({ edit });
  assert.deepEqual(sync(bare).problems, []);
  const plain = readFileSync(join(bare, "site/src/content/docs/a.md"), "utf8");
  assert.match(plain, /Before\.\n+After\./);
  assert.doesNotMatch(plain, /tableOfContents|clip: code/);
});
test("a film whose steps are not steps.json's stops the sync", () => {
  const add = { "site/steps.json": JSON.stringify({ hero: { title: "The hero clip", steps: ["One", "Two"] } }) };
  assert.deepEqual(sync(filmed(["hero"], { add }), { check: true }).problems, ["site/steps.json: hero has 2 steps, the film hero.mp4 1"]);
});
test("the Demos page: the clips, else the README's screenshots", () => {
  const demos = (root) => {
    assert.deepEqual(sync(root).problems, []);
    return readFileSync(join(root, "site/src/content/docs/demos.md"), "utf8");
  };
  const clips = demos(filmed(["hero", "code"]));
  assert.match(clips, /^title: Demos$/m);
  assert.deepEqual(clips.match(/^## .*$/gm), ["## The hero clip", "## The code clip"]);
  const root = copyFixture();
  const stills = demos(root);
  assert.equal(stills.match(/<img [^>]*class="dark-only"/g).length, 1, "the README's one screenshot, never its logo");
  assert.ok(existsSync(join(root, "site/public/docs/img/p.webp")));
});
test("the menu: patterns expanded and sorted, the demos kept, every page in a section", () => {
  const files = ["docs/guide/b.md", "docs/guide/a.md", "docs/a.md", "docs/b.md", "page/docs/c.md", "skills/spiffa/SKILL.md", "CHANGELOG.md", "README.md", "LICENSE"];
  const expanded = expandNav(loadNav(FIXTURE), files);
  assert.deepEqual(expanded.sections[0], { label: "Guide", items: ["docs/guide/a.md", "docs/guide/b.md", "@demos"] });
  assert.deepEqual(expanded.github, ["LICENSE"]);
  assert.deepEqual(expanded.landing, { sections: ["How it works", "What you can review"], install: "README.md#install" });
  assert.deepEqual(unmapped(expanded, [...files, "docs/new.md", "skills/spiffa/references/r.md", "page/docs/d.md", "docs/img/x.webp"]),
    ["docs/new.md", "page/docs/d.md", "skills/spiffa/references/r.md"]);
  assert.deepEqual(sidebar(expanded)[0], { label: "Guide", items: [{ slug: "guide/a" }, { slug: "guide/b" }, { slug: "demos" }] });
});

test("frontmatter: title from the H1, description from the first paragraph, editUrl, no H1", () => {
  const dir = copyFixture();
  assert.deepEqual(sync(dir, { check: false }).problems, []);
  const page = (slug) => readFileSync(join(dir, "site", "src", "content", "docs", `${slug}.md`), "utf8");
  const a = page("a");
  assert.ok(a.startsWith("---\ntitle: A\ndescription: The first paragraph of A, with a link to B and code, as plain text in the page's description.\neditUrl: https://github.com/spiffa/spiffa/edit/main/docs/a.md\n---\n"), a);
  assert.ok(!/^# A$/m.test(a));
  assert.ok(a.includes("[link to B](/spiffa/b/)"));
  const skill = page("skills/spiffa");
  assert.ok(skill.startsWith("---\ntitle: The skill\ndescription: Use when a result should be reviewed. The skill's own description becomes the page's description.\n"), skill);
  assert.ok(!skill.includes("name: spiffa") && !skill.includes("# The skill"));
});
test("a long first paragraph is cut to 160 characters", () => {
  const long = "word ".repeat(60).trim() + ".";
  const dir = copyFixture({ edit: { "docs/b.md": (t) => t.replace("The settings of B.", long) } });
  assert.deepEqual(sync(dir, { check: false }).problems, []);
  const description = readFileSync(join(dir, "site/src/content/docs/b.md"), "utf8").match(/^description: (.*)$/m)[1];
  assert.ok(description.length <= 160 && description.endsWith("…"), description);
});
test("sync writes the pages, the pictures they use, the icon, the logos and the version", () => {
  const dir = copyFixture();
  const { pages, problems } = sync(dir, { check: false });
  assert.deepEqual(problems, []);
  assert.deepEqual(pages.sort(), ["CHANGELOG.md", "README.md", "docs/a.md", "docs/b.md", "docs/guide/x.md", "page/docs/c.md", "skills/spiffa/SKILL.md"]);
  for (const f of ["src/content/docs/a.md", "src/content/docs/guide/x.md", "src/content/docs/page/docs/c.md", "src/content/docs/changelog.md",
    "public/docs/img/p.webp", "public/docs/img/p-light.webp", "public/favicon.svg", "src/generated/logo-dark.svg", "src/generated/logo-light.svg"])
    assert.ok(existsSync(join(dir, "site", f)), f);
  assert.deepEqual(JSON.parse(readFileSync(join(dir, "site/src/generated/meta.json"), "utf8")), { version: "1.2.3" });
});
test("a page has its label in the menu, and no two pages one name", () => {
  const labels = (map) => ({ edit: { "site/nav.json": (t) => JSON.stringify({ ...JSON.parse(t), labels: map }) } });
  const expanded = expandNav({ ...loadNav(FIXTURE), labels: { "docs/a.md": "Short" } }, ["docs/a.md", "docs/b.md", "page/docs/c.md"]);
  assert.deepEqual(sidebar(expanded)[1].items, [{ slug: "a", label: "Short" }, { slug: "b" }, { slug: "page/docs/c" }]);
  assert.deepEqual(syncFixture(labels({ "docs/a.md": "Short" })).problems, []);
  assert.deepEqual(syncFixture(labels({ "docs/nope.md": "Short" })).problems, ["site/nav.json: labels: docs/nope.md: not in the menu"]);
  const same = syncFixture({ edit: { "docs/b.md": (t) => t.replace(/^# .*$/m, "# A") } }).problems;
  assert.deepEqual(same.filter((p) => /twice/.test(p)), ['site/nav.json: "A" is in the menu twice, for docs/a.md and docs/b.md: give one of them a label']);
});
test("a doc in no menu fails, naming the fix", () =>
  assert.ok(syncFixture({ add: { "docs/new.md": "# New\n" } }).problems.includes("docs/new.md is in no menu: add it to site/nav.json")));
test("a menu entry with no file fails", () =>
  assert.ok(syncFixture({ edit: { "site/nav.json": (t) => t.replace('"docs/b.md"', '"docs/b.md", "docs/gone.md"') } }).problems
    .includes("site/nav.json: docs/gone.md: no such file")));
test("a landing without a headline fails", () =>
  assert.deepEqual(syncFixture({ edit: { "README.md": (t) => t.replace("**What it is, in short.**\n\n", "") } }).problems, ["README.md: the landing has no headline: the README starts with a line all in bold"]));
test("a missing landing heading fails", () =>
  assert.ok(syncFixture({ edit: { "README.md": (t) => t.replace("## How it works", "## How it runs") } }).problems
    .includes('README.md has no heading "How it works": update site/nav.json landing.sections')));
test("a broken link in a page fails, naming the page", () =>
  assert.ok(syncFixture({ edit: { "docs/b.md": (t) => t + "\nSee [the gone page](gone.md).\n" } }).problems
    .includes("docs/b.md: gone.md: no such file")));
test("a dead README anchor in landing.install fails", () =>
  assert.ok(syncFixture({ edit: { "site/nav.json": (t) => t.replace('"README.md#install"', '"README.md#nope"') } }).problems
    .includes("site/nav.json: landing.install: README.md#nope: no heading #nope in README.md")));
test("a reference on the landing is checked through the definition at the README's end", () => {
  const changes = (to) => ({ edit: { "README.md": (t) => `${t.replace("[page A](docs/a.md)", "[page A][a]")}\n[a]: ${to}\n` } });
  assert.deepEqual(syncFixture(changes("docs/nope.md")).problems, ["README.md: docs/nope.md: no such file"]);
  assert.deepEqual(syncFixture(changes("docs/a.md")).problems, []);
});
test("a heading swallowed by an HTML block on the landing fails, naming it", () =>
  assert.ok(syncFixture({ edit: { "README.md": (t) => t.replace("</picture>\n\n## How it works", "</picture>\n## How it works") } }).problems
    .includes("README.md: ## How it works: a heading inside an HTML block: put a blank line before it")));
test("--check writes nothing", () => {
  const dir = copyFixture();
  assert.deepEqual(sync(dir, { check: true }).problems, []);
  for (const f of ["src/content/docs", "src/generated", "public"]) assert.ok(!existsSync(join(dir, "site", f)), f);
});
