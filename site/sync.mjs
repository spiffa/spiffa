#!/usr/bin/env node
// Makes the site's content from the repo's own Markdown, so each fact has one source; nothing it writes is edited by
// hand, and all of it is gitignored (site/.gitignore).
//   node site/sync.mjs           (in the checkout; writes the content, or prints its problems and exits 1)
//   node site/sync.mjs --check   (writes nothing: prints the problems and exits 1, else exits 0 in silence)
// It reads the repo at SPIFFA_SITE_ROOT when that is set (a test's copy of a repo), else this checkout, and always
// writes into this checkout's site/:
// - src/content/docs/<slug>.md for every page the menu (site/nav.json) names: frontmatter with the title (the H1), the
//   description (the skill's own, else the first paragraph as plain text) and the GitHub edit link; the H1 and any
//   frontmatter of the file removed, its links rewritten (lib/links.mjs);
// - src/content/docs/index.md, the landing (a splash page): the README's bold first line, the paragraph after it under
//   it, the clip "hero" as the hero's image (without clips the intro's first themed picture), the Install and GitHub
//   actions, then the rest of the intro and the README sections site/nav.json names;
// - src/content/docs/demos.md, when the menu has @demos: every demo clip (without clips the README's themed pictures);
// - public/<repo path> for every picture a page or the landing shows;
// - public/favicon.svg from app/assets/icon.svg, and src/generated/logo-dark.svg and logo-light.svg from docs/img/;
// - src/generated/meta.json, {version} as `make -s version` prints it;
// - public/og.png, the picture a shared link shows (og.mjs);
// - public/media/, the demo clips this checkout lacks, from the gh-pages branch, the only place in git that holds them.
// A comment <!-- clip: NAME --> in a page, which GitHub hides, is that demo clip on the site (lib/clips.mjs), and
// nothing while no clips are recorded; a page with one has no table of contents, so the clip has the room to be read.
// The problems: a doc in no menu, a menu entry with no file, two entries with one name, a landing section the README
// lacks, a link to nothing, a clip that was not recorded, one with more or fewer steps than site/steps.json has words for.
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import YAML from "yaml";
import { clipOf, demosPage, figure, loadClips, markersIn } from "./lib/clips.mjs";
import { LOCAL, PUBLISHED, fetchPublished, fileAt, filesAt, idOf } from "./lib/git.mjs";
import { headingIds, labelCells, parse, plainText, resolveUrl, rewrite } from "./lib/links.mjs";
import { DEMOS, DEMOS_SLUG, expandNav, loadNav, navProblems, sameNames, unmapped } from "./lib/nav.mjs";
import { slugOf } from "./lib/paths.mjs";
import { isThemedPicture, landingMarkdown, readmePictures, readmeSections } from "./lib/readme.mjs";
import { loadSettings } from "./lib/settings.mjs";
import { OG_SOURCES, makeOg } from "./og.mjs";

// the site's Astro project, where the CLI writes
export const SITE = dirname(fileURLToPath(import.meta.url));
// the repo the site is made from: SPIFFA_SITE_ROOT, else this checkout. astro.config.mjs reads the same.
export const ROOT = process.env.SPIFFA_SITE_ROOT ? resolve(process.env.SPIFFA_SITE_ROOT) : join(SITE, "..");
// the site's name: its title, the landing's and the footer's
export const TITLE = "Spiffa";
// a page's description, as search engines show it
const DESCRIPTION_MAX = 160;
// what sync writes, beside the pages and pictures: [repo file, where it goes in site/, what it is]
const FIXED = [
  ["app/assets/icon.svg", "public/favicon.svg", "icon"],
  ["docs/img/logo-dark.svg", "src/generated/logo-dark.svg", "dark logo"],
  ["docs/img/logo-light.svg", "src/generated/logo-light.svg", "light logo"],
];
// the folders of site/ sync fills, emptied before it writes so a page gone from the menu is gone from the site
const GENERATED = ["src/content/docs", "src/generated", "public/docs"];
// the og image, in site/
const OG = "public/og.png";

// listFiles(root) → the checkout's files as repo paths, sorted: tracked, and new ones git does not ignore (so a new doc
// is checked before it is added), each still on disk
export function listFiles(root) {
  const out = execFileSync("git", ["-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard"], { encoding: "utf8", maxBuffer: 64 << 20 });
  return [...new Set(out.split("\0").filter(Boolean))].filter((file) => existsSync(join(root, file))).sort();
}

// context(root, {out}) → what the rewrite of every page needs, and what sync checks: {pages, files, settings,
// landingIds, readmeIds, clips, sizeOf} (lib/links.mjs), plus nav (site/nav.json as written), expanded (its patterns
// expanded), readme (the README's parts), pictures (its themed pictures), landing (the landing's Markdown,
// lib/readme.mjs) and clipProblems (where the clips and the words of their steps disagree, lib/clips.mjs). The clips are
// the films in out, the site's folder (by default root's site/), with the words of its steps.json. It throws an Error
// naming the file when a source of the site is missing or unreadable.
export function context(root, { out: site = join(root, "site") } = {}) {
  if (!existsSync(join(root, "tools", "about.mjs"))) throw new Error("tools/about.mjs: no such file: the site's address, repository and author come from it");
  const settings = loadSettings(root);
  const files = listFiles(root);
  let nav;
  try {
    nav = loadNav(root);
  } catch (err) {
    throw new Error(`site/nav.json: ${err.code === "ENOENT" ? "no such file" : err.message}`);
  }
  const expanded = expandNav(nav, files);
  if (!files.includes("README.md")) throw new Error("README.md: no such file: the landing comes from it");
  const text = readFileSync(join(root, "README.md"), "utf8");
  const landing = landingMarkdown(text, nav.landing?.sections ?? []);
  const sizes = new Map();
  const sizeOf = (path) => {
    if (!sizes.has(path)) sizes.set(path, webpSize(readFileSync(join(root, path))));
    return sizes.get(path);
  };
  const clips = loadClips(site);
  const pages = new Set(["README.md", ...expanded.sections.flatMap((s) => s.items).filter((item) => item !== DEMOS && files.includes(item))]);
  return {
    pages, files: new Set(files), settings, landingIds: headingIds(landing), readmeIds: headingIds(text), clips: clips.films, clipProblems: clips.problems, sizeOf,
    nav, expanded, readme: readmeSections(text), pictures: readmePictures(text), landing,
  };
}

// webpSize(bytes) → {width, height} a WebP's header gives, undefined for any other file
function webpSize(bytes) {
  if (bytes.toString("latin1", 0, 4) !== "RIFF" || bytes.toString("latin1", 8, 12) !== "WEBP") return undefined;
  const kind = bytes.toString("latin1", 12, 16);
  if (kind === "VP8 ") return { width: bytes.readUInt16LE(26) & 0x3fff, height: bytes.readUInt16LE(28) & 0x3fff };
  if (kind === "VP8L") return { width: (bytes.readUInt32LE(21) & 0x3fff) + 1, height: ((bytes.readUInt32LE(21) >>> 14) & 0x3fff) + 1 };
  if (kind === "VP8X") return { width: bytes.readUIntLE(24, 3) + 1, height: bytes.readUIntLE(27, 3) + 1 };
  return undefined;
}

// a description of at most DESCRIPTION_MAX characters: whole words, then an ellipsis
function short(text) {
  const flat = text.replace(/\s+/g, " ").trim();
  if (flat.length <= DESCRIPTION_MAX) return flat;
  const cut = flat.slice(0, DESCRIPTION_MAX).lastIndexOf(" ");
  return `${flat.slice(0, cut > 0 ? cut : DESCRIPTION_MAX - 1).replace(/[\s,;:.]+$/, "")}…`;
}

// the fields of a file's frontmatter: YAML, else (as agent tools read a skill's frontmatter, whose description may hold
// an unquoted ": ") each "key: value" line, indented lines continuing the value
function fields(frontmatter) {
  try {
    const data = YAML.parse(frontmatter);
    if (data && typeof data === "object") return data;
  } catch {
    // read line by line below
  }
  const data = {};
  let key = null;
  for (const line of frontmatter.split("\n")) {
    const m = /^([A-Za-z_][\w-]*):(?:\s+(.*))?$/.exec(line);
    if (m) data[(key = m[1])] = (m[2] ?? "").trim();
    else if (key && /^\s+\S/.test(line)) data[key] = `${data[key]} ${line.trim()}`.trim();
  }
  return data;
}

// pageOf(text, from, ctx) → {text, title, problems, copies}: the content file for the repo file `from`
export function pageOf(text, from, ctx) {
  const top = parse(text).children;
  const front = top[0]?.type === "yaml" ? top[0] : null;
  const h1 = top.find((node) => node.type === "heading" && node.depth === 1);
  if (!h1) return { text: "", problems: [`${from} has no # title: the page's title comes from it`], copies: [] };
  const data = front ? fields(front.value) : {};
  const paragraph = top.find((node) => node.type === "paragraph" && node.position.start.offset >= h1.position.end.offset);
  const description = short(typeof data.description === "string" ? data.description : paragraph ? plainText(paragraph) : "");
  let body = text;
  for (const node of [h1, front].filter(Boolean).sort((a, b) => b.position.start.offset - a.position.start.offset))
    body = body.slice(0, node.position.start.offset) + body.slice(node.position.end.offset);
  const r = rewrite(body.replace(/^\s+/, ""), from, ctx);
  const matter = {
    title: plainText(h1).trim(),
    ...(description && { description }),
    editUrl: `${ctx.settings.repo}/edit/main/${from}`,
    ...(ctx.clips.length && markersIn(body).length && { tableOfContents: false }),
  };
  return { text: `---\n${YAML.stringify(matter, { lineWidth: 0 })}---\n\n${r.text}`, title: matter.title, problems: r.problems, copies: r.copies };
}

const escapeHtml = (text) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

// landingOf(ctx) → {text, problems, copies}: the landing's content file, a splash page made of ctx.landing (the README's
// intro and the sections nav.json names). The hero's title is the README's first paragraph, a line all in bold, and its
// tagline the paragraph after it, as text (a link in it shows as its words); that paragraph's first sentence is the page's
// description. The hero's picture is the clip "hero"; without clips it is the intro's first themed <picture>, taken out
// of the body. The rest follows as the page's body.
export function landingOf(ctx) {
  const md = ctx.landing;
  const top = parse(md).children;
  const end = top.find((node) => node.type === "heading" && node.depth === 2)?.position.start.offset ?? md.length;
  const intro = top.filter((node) => node.position.end.offset <= end);
  const paragraphs = intro.filter((node) => node.type === "paragraph");
  const bold = paragraphs[0]?.children.length === 1 && paragraphs[0].children[0].type === "strong" ? paragraphs[0] : null;
  const paragraph = bold ? paragraphs[1] : paragraphs[0];
  const clip = clipOf(ctx.clips, "hero");
  const picture = !clip && intro.find(isThemedPicture);
  const span = (node) => [node.position.start.offset, node.position.end.offset];
  const problems = [];
  const copies = new Set();
  const rewritten = (text) => {
    const r = rewrite(text, "README.md", ctx);
    problems.push(...r.problems);
    r.copies.forEach((c) => copies.add(c));
    return r.text;
  };

  // the body: the landing without the hero's words and picture, one blank line where each stood
  let body = md;
  for (const [start, stop] of [bold, paragraph, picture].filter(Boolean).map(span).sort((a, b) => b[0] - a[0]))
    body = [body.slice(0, start).trimEnd(), body.slice(stop).trimStart()].filter(Boolean).join("\n\n");
  const pitch = paragraph ? plainText(paragraph).replace(/\s+/g, " ").trim() : "";
  const first = /^.*?[.!?](?=\s|$)/.exec(pitch)?.[0] ?? pitch;
  const headline = bold ? plainText(bold).replace(/\s+/g, " ").trim() : "";
  if (!headline) problems.push("README.md: the landing has no headline: the README starts with a line all in bold");
  const { install, docs } = ctx.nav.landing ?? {};
  const hero = {
    title: escapeHtml(headline),
    ...(pitch && { tagline: escapeHtml(pitch) }),
    ...(clip && { image: { html: figure(clip, ctx.settings, { plays: true }) } }),
    ...(picture && { image: { html: rewritten(md.slice(...span(picture))) } }),
    actions: [
      ...(install ? [{ text: "Install", link: resolveUrl(install, "README.md", ctx).url ?? install }] : []),
      ...(docs ? [{ text: "Docs", link: resolveUrl(docs, "README.md", ctx).url ?? docs, variant: "secondary" }] : []),
      { text: "GitHub", link: ctx.settings.repo, variant: "secondary", icon: "external" },
    ],
  };
  // the tab says the site's name once, where Starlight would put the page's title before it
  const matter = { title: TITLE, ...(first && { description: short(first) }), template: "splash", head: [{ tag: "title", content: TITLE }], hero };
  const text = `---\n${YAML.stringify(matter, { lineWidth: 0 })}---\n\n${rewritten(labelCells(body))}\n`;
  return { text, problems, copies: [...copies] };
}

// demosOf(ctx) → {text, problems, copies}: the Demos page's content file: every clip, or while none is recorded the
// README's themed pictures, each under its words
export function demosOf(ctx) {
  const filmed = ctx.clips.length > 0;
  const shown = filmed
    ? { text: demosPage(ctx.clips, ctx.settings), problems: [], copies: [] }
    : rewrite(ctx.pictures.map(({ html, alt }) => `${alt}:\n\n${html}`).join("\n\n"), "README.md", ctx);
  const description = filmed ? "Spiffa filmed at work in a made-up game project, lantern." : "Spiffa at work in a made-up game project, lantern.";
  const matter = { title: "Demos", description, editUrl: false, tableOfContents: false };
  return { ...shown, text: `---\n${YAML.stringify(matter, { lineWidth: 0 })}---\n\n${description}\n\n${shown.text}\n` };
}

// version(root) → the version the checkout builds, as `make -s version` prints it (the Makefile's VERSION)
export function version(root) {
  const env = { ...process.env };
  delete env.MAKEFLAGS;
  delete env.MAKELEVEL;
  delete env.MFLAGS;
  return execFileSync("make", ["-s", "--no-print-directory", "version"], { cwd: root, env, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();
}

// sync(root, {check, out}) → {pages, problems}: the repo paths of the site's pages, and what stops the site being made.
// Unless check is set and when there are no problems, it writes the content (see the top of this file) into out, the
// site's folder (by default root's site/), all but the og image, which writeOg makes.
export function sync(root, { check = false, out: site = join(root, "site") } = {}) {
  let ctx;
  try {
    ctx = context(root, { out: site });
  } catch (err) {
    return { pages: [], problems: [err.message] };
  }
  const { nav, expanded, readme, files } = ctx;
  const problems = [...navProblems(nav, files), ...unmapped(expanded, files).map((file) => `${file} is in no menu: add it to site/nav.json`)];
  for (const name of nav.landing?.sections ?? [])
    if (!readme.has(name)) problems.push(`README.md has no heading "${name}": update site/nav.json landing.sections`);
  problems.push(...ctx.clipProblems);
  for (const key of ["install", "docs"]) {
    if (!nav.landing?.[key]) continue;
    const r = resolveUrl(nav.landing[key], "README.md", ctx);
    if (r.problem) problems.push(`site/nav.json: landing.${key}: ${nav.landing[key]}: ${r.problem}`);
  }

  const out = new Map();
  const copies = new Set();
  const titles = new Map();
  for (const page of ctx.pages) {
    if (page === "README.md") continue;
    const r = pageOf(readFileSync(join(root, page), "utf8"), page, ctx);
    problems.push(...r.problems);
    r.copies.forEach((c) => copies.add(c));
    titles.set(page, r.title);
    out.set(`src/content/docs/${slugOf(page)}.md`, r.text);
  }
  problems.push(...sameNames(expanded, titles));
  const made = [[slugOf("README.md"), landingOf(ctx)]];
  if (expanded.sections.some((section) => section.items.includes(DEMOS))) made.push([DEMOS_SLUG, demosOf(ctx)]);
  for (const [slug, page] of made) {
    problems.push(...page.problems);
    page.copies.forEach((c) => copies.add(c));
    out.set(`src/content/docs/${slug}.md`, page.text);
  }
  for (const [from, , what] of FIXED) if (!files.has(from)) problems.push(`${from}: no such file: the site's ${what} comes from it`);
  for (const from of Object.values(OG_SOURCES))
    if (!files.has(from) && !FIXED.some(([fixed]) => fixed === from)) problems.push(`${from}: no such file: the og image comes from it`);
  let meta;
  try {
    meta = { version: version(root) };
    if (!/^\S+$/.test(meta.version)) problems.push(`make -s version printed ${JSON.stringify(meta.version)}, not one version`);
  } catch (err) {
    problems.push(`make -s version failed: ${(err.stderr || err.message).trim().split("\n")[0]}`);
  }

  const pages = [...ctx.pages];
  if (check || problems.length) return { pages, problems };
  for (const dir of GENERATED) rmSync(join(site, dir), { recursive: true, force: true });
  const write = (path, data) => {
    mkdirSync(dirname(join(site, path)), { recursive: true });
    writeFileSync(join(site, path), data);
  };
  for (const [path, text] of out) write(path, text);
  for (const file of copies) write(join("public", file), readFileSync(join(root, file)));
  for (const [from, to] of FIXED) write(to, readFileSync(join(root, from)));
  write("src/generated/meta.json", `${JSON.stringify(meta)}\n`);
  return { pages, problems };
}

// writeOg(root, {out}): makes the og image of the repo at root into out (the site's folder, by default root's site/)
export async function writeOg(root, { out: site = join(root, "site") } = {}) {
  mkdirSync(dirname(join(site, OG)), { recursive: true });
  await makeOg(root, join(site, OG));
}

// restoreMedia(root, {out}) → the files it brings back into public/media/ of out (the site's folder, by default root's
// site/) from the gh-pages branch, this checkout's, else the site repository's (fetched when this checkout has none of
// it; a fetch that fails brings nothing): each one missing there, as media/<name>. A clip recorded here is never replaced, and when public/media/ has a clips.json of its own, only the files that one names
// come back, so a clip dropped from it stays gone.
export function restoreMedia(root, { out: site = join(root, "site") } = {}) {
  if (!idOf(root, LOCAL) && !idOf(root, PUBLISHED)) fetchPublished(root);
  const ref = [LOCAL, PUBLISHED].find((name) => idOf(root, name));
  if (!ref) return [];
  const listing = join(site, "public", "media", "clips.json");
  const named = existsSync(listing) && new Set((JSON.parse(readFileSync(listing, "utf8")).clips ?? []).flatMap((clip) => [`media/${clip.file}`, `media/${clip.poster}`]));
  const restored = [];
  for (const path of filesAt(root, ref, "media")) {
    const to = join(site, "public", path);
    if (existsSync(to) || (named && !named.has(path))) continue;
    mkdirSync(dirname(to), { recursive: true });
    // whole or not at all: a file cut short would pass for this checkout's own
    writeFileSync(`${to}.part`, fileAt(root, ref, path));
    renameSync(`${to}.part`, to);
    restored.push(path);
  }
  return restored;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const args = process.argv.slice(2);
  if (args.some((arg) => arg !== "--check")) {
    console.error("usage: node site/sync.mjs [--check]");
    process.exit(2);
  }
  const check = args.includes("--check");
  const problems = [];
  if (!check) {
    try {
      for (const path of restoreMedia(ROOT, { out: SITE })) console.log(`${path}: restored from gh-pages`);
    } catch (err) {
      problems.push(`site/public/media: ${err.message}`);
    }
  }
  problems.push(...sync(ROOT, { check, out: SITE }).problems);
  if (!check && !problems.length) {
    try {
      await writeOg(ROOT, { out: SITE });
    } catch (err) {
      problems.push(`site/${OG}: ${err.message}`);
    }
  }
  if (!check && !problems.length && !loadClips(SITE).films.length) console.log("no demo clips yet: the site shows screenshots");
  for (const problem of problems) console.error(problem);
  process.exitCode = problems.length ? 1 : 0;
}
