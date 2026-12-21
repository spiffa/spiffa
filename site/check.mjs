#!/usr/bin/env node
// Checks the built site, site/dist, for what the build itself does not refuse; make site-check builds the site first.
//   node site/check.mjs
// The sync and the build already stop at a link to nothing, naming the page and the link. This finds, one line each:
// - an address in a page that lacks the site's base, so it works on this machine and is a 404 on Pages;
// - what the leak scan (tools/leak-scan.mjs) finds in the built files;
// - demo clips that are missing, too big, too long, or without steps or a poster, and too many media in all;
// - a symbolic link, which Pages drops;
// - a placeholder such as <URL> in any Markdown file of the repo, for which GitHub shows nothing;
// - a copy of the site's address, in any file of the repo, that tools/about.mjs does not agree with.
// Exit 0: none of these; 1: problems, on stderr.
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { join, resolve, sep } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { git, runGit } from "./lib/git.mjs";
import { attributes, candidates, placeholders } from "./lib/links.mjs";
import { loadSettings } from "./lib/settings.mjs";
import { ROOT, SITE } from "./sync.mjs";

// the media budget, in bytes (a megabyte is 1,000,000) and seconds
export const LIMITS = { heroBytes: 3e6, heroSeconds: 25, clipBytes: 3e6, clipSeconds: 40, totalBytes: 25e6 };

const SCANNER = fileURLToPath(new URL("../tools/leak-scan.mjs", import.meta.url));
// the search box's own source, whose translators' addresses end up in the built scripts
const SEARCH_SOURCE = join(SITE, "node_modules", "@pagefind", "default-ui", "npm_dist", "mjs", "ui-core.mjs");
const MEDIA = /\.(?:mp4|webm|mov|webp|png|jpe?g|gif|avif)$/i;

// limitsOf(film, limits) → {bytes, seconds}, the most a film of media/clips.json may take: its clip's
export function limitsOf(film, limits) {
  const hero = film.clip === "hero";
  return hero ? { bytes: limits.heroBytes, seconds: limits.heroSeconds } : { bytes: limits.clipBytes, seconds: limits.clipSeconds };
}

// filesIn(dir) → [{path, link}]: every file under dir by its path from dir, with /, sorted; link when it is a symbolic
// link, which is never followed
export function filesIn(dir) {
  const out = [];
  const walk = (folder) => {
    for (const entry of readdirSync(join(dir, folder), { withFileTypes: true })) {
      const path = folder ? `${folder}/${entry.name}` : entry.name;
      if (entry.isDirectory()) walk(path);
      else out.push({ path, link: entry.isSymbolicLink() });
    }
  };
  walk("");
  return out.sort((a, b) => (a.path < b.path ? -1 : 1));
}

const TAG = /<[a-z][a-z0-9-]*(?:"[^"]*"|'[^']*'|[^"'>])*>/gi;

// checkBase(dist, base) → "<page>: <address> lacks the base <base>/" for every root-relative href, src, srcset and
// poster (and a clip's data-src and data-poster) in dist's pages that is not under base, each once a page. Code that shows HTML is text, not a tag, and the
// contents of scripts and comments are not read.
export function checkBase(dist, base) {
  const problems = [];
  const under = (url) => url === base || ["/", "?", "#"].some((next) => url.startsWith(base + next));
  for (const { path, link } of filesIn(dist)) {
    if (link || !path.endsWith(".html")) continue;
    const html = readFileSync(join(dist, path), "utf8")
      .replace(/<!--[\s\S]*?-->/g, "")
      .replace(/(<(script|style)\b[^>]*>)[\s\S]*?<\/\2\s*>/gi, "$1");
    const wrong = new Set();
    for (const [tag] of html.matchAll(TAG)) {
      for (const { name, value } of attributes(tag)) {
        if (value === undefined || !["href", "src", "srcset", "poster", "data-src", "data-poster"].includes(name)) continue;
        for (const url of name === "srcset" ? candidates(value).map((c) => c.url) : [value.trim()]) {
          if (url.startsWith("/") && !url.startsWith("//") && !under(url)) wrong.add(url);
        }
      }
    }
    for (const url of wrong) problems.push(`${path}: ${url} lacks the base ${base}/`);
  }
  return problems;
}

// checkMedia(dist, limits) → what is wrong with the demo clips media/clips.json lists (their size, length, steps and
// poster), files in media/ it does not list, and the size of all the site's media together
export function checkMedia(dist, limits) {
  const problems = [];
  const sizes = new Map(filesIn(dist).filter(({ path, link }) => !link && MEDIA.test(path)).map(({ path }) => [path, statSync(join(dist, path)).size]));
  let clips = [];
  if (existsSync(join(dist, "media", "clips.json"))) {
    try {
      clips = JSON.parse(readFileSync(join(dist, "media", "clips.json"), "utf8")).clips ?? [];
    } catch (err) {
      problems.push(`media/clips.json: ${err.message}`);
    }
  }
  if (!clips.length) problems.push("no demo clips: record them (node tools/screenshots/film.mjs)");
  const listed = new Set();
  for (const clip of clips) {
    const { bytes, seconds } = limitsOf(clip, limits);
    const [file, poster] = [`media/${clip.file}`, `media/${clip.poster}`];
    listed.add(file).add(poster);
    if (!sizes.has(file)) problems.push(`${file}: no such file`);
    else if (sizes.get(file) > bytes) problems.push(`${file}: ${sizes.get(file)} bytes, over ${bytes}`);
    if (!(clip.seconds <= seconds)) problems.push(`${file}: ${clip.seconds} s, over ${seconds}`);
    if (!clip.cues?.length) problems.push(`${file} has no steps`);
    if (!sizes.has(poster)) problems.push(`${poster}: no such file`);
  }
  for (const path of sizes.keys()) if (path.startsWith("media/") && !listed.has(path)) problems.push(`${path}: not in media/clips.json`);
  const total = [...sizes.values()].reduce((sum, size) => sum + size, 0);
  if (total > limits.totalBytes) {
    const largest = [...sizes].sort((a, b) => b[1] - a[1]).slice(0, 3).map(([path, size]) => `${path} ${size}`);
    problems.push(`media: ${total} bytes, over ${limits.totalBytes} in all; the largest: ${largest.join(", ")}`);
  }
  return problems;
}

// checkSymlinks(dist) → a line for every symbolic link in dist
export function checkSymlinks(dist) {
  return filesIn(dist).filter(({ link }) => link).map(({ path }) => `${path}: a symlink (Pages without Actions drops it)`);
}

// checkAddress(root, settings) → "<file>:<line>: <address> is not under …" for every github.io address in root's files
// (tracked, and new ones git does not ignore) that names the site and is not under settings.siteUrl, so moving the site
// lists every copy to change. An address names the site when it is a manifest's homepage, on the repository owner's
// host, or at the repository's name; any other is another project's.
export function checkAddress(root, settings) {
  const found = runGit(root, ["grep", "-lzIF", "--untracked", "-e", ".github.io/"]);
  if (found.status > 1) throw new Error(`git grep: ${found.stderr}`);
  const [owner, name] = new URL(settings.repo).pathname.toLowerCase().split("/").filter(Boolean);
  const problems = [];
  for (const file of found.stdout.toString().split("\0").filter(Boolean).sort()) {
    readFileSync(join(root, file), "utf8").split("\n").forEach((line, i) => {
      for (const m of line.matchAll(/(https?:\/\/)?([a-z0-9-]+)\.github\.io(\/[^\s"'`<>()[\]{}|\\]*)/gi)) {
        const [, scheme = "https://", host, rest] = m;
        const path = rest.replace(/[.,;:!?]+$/, "");
        if (`${scheme}${host}.github.io${path}`.toLowerCase().startsWith(settings.siteUrl.toLowerCase())) continue;
        const ours = host.toLowerCase() === owner || path.split("/")[1].toLowerCase() === name || /homepage["']?\s*[:=]\s*["']?$/i.test(line.slice(0, m.index));
        if (ours) problems.push(`${file}:${i + 1}: ${m[1] ?? ""}${host}.github.io${path} is not under the site's address, ${settings.siteUrl} (tools/about.mjs)`);
      }
    });
  }
  return problems;
}

// the files whose placeholders are not found, until they are escaped there too
const UNESCAPED = ["docs/install.md", "docs/desktop-app.md", "docs/operations.md"];

// checkPlaceholders(root) → a line for every placeholder in angle brackets in root's Markdown files (tracked, and new ones
// git does not ignore) that GitHub takes for an HTML tag and shows nothing for. The Markdown under internal/ is no page:
// the program says it to agents, as it is.
export function checkPlaceholders(root) {
  const list = runGit(root, ["ls-files", "-z", "--cached", "--others", "--exclude-standard", "*.md", ":!internal/"]);
  if (list.status !== 0) throw new Error(`git ls-files: ${list.stderr}`);
  const files = [...new Set(list.stdout.toString().split("\0").filter(Boolean))].filter((file) => !UNESCAPED.includes(file) && existsSync(join(root, file))).sort();
  return files.flatMap((file) => placeholders(readFileSync(join(root, file), "utf8")).map(({ line, text }) => `${file}:${line}: GitHub shows nothing for ${text}: write \\${text}, or as code`));
}

// scanLeaks(dist) → the leak scan's findings in dist, "<file>:<line>:<column>: <rule>: <text>" with paths from dist;
// the scan's own complaint when it could not read them. The translators' addresses the search box is published with
// are left out: an email address in a script, when the search box's own source holds it.
export function scanLeaks(dist) {
  const r = spawnSync(process.execPath, [SCANNER, "--dir", dist], { encoding: "utf8", maxBuffer: 1 << 28 });
  const lines = (r.stdout ?? "").split("\n").filter(Boolean);
  if (r.status !== 0 && (r.status !== 1 || !lines.length)) return [r.stderr?.trim() || `leak scan: ${r.error?.message ?? `exit ${r.status}`}`];
  for (const note of r.stderr.split("\n")) if (note.includes("skipped:")) console.error(note);
  const credits = existsSync(SEARCH_SOURCE) ? readFileSync(SEARCH_SOURCE, "utf8") : "";
  return lines
    .map((line) => (line.startsWith(dist + sep) ? line.slice(dist.length + 1) : line))
    .filter((line) => {
      const address = /^[^:]+\.js:\d+:\d+: email: (.+)$/.exec(line)?.[1];
      return !(address && credits.includes(`<${address}>`));
    });
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const dist = join(SITE, "dist");
  if (!existsSync(join(dist, "index.html"))) {
    console.error("site/dist holds no built site: run make site");
    process.exit(1);
  }
  const settings = loadSettings(ROOT);
  const problems = [...checkBase(dist, settings.base), ...scanLeaks(dist), ...checkSymlinks(dist), ...checkAddress(ROOT, settings), ...checkPlaceholders(ROOT), ...checkMedia(dist, LIMITS)];
  for (const problem of problems) console.error(problem);
  const pages = filesIn(dist).filter(({ path }) => path.endsWith(".html")).length;
  console.error(problems.length ? `site-check: ${problems.length} problem${problems.length === 1 ? "" : "s"}` : `site-check: ${pages} pages, no problems`);
  process.exitCode = problems.length ? 1 : 0;
}
