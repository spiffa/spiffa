#!/usr/bin/env node
// Tells whether the published site is what HEAD would publish. make site-status [LIVE=1] runs it, and fails for any
// exit code but 0.
//   node site/status.mjs [--live]
// It fetches gh-pages from origin and compares the manifest the site was published with (finish.mjs) with HEAD, by the
// ids of contents, so another history with the same files is still current. With no gh-pages on origin it reads the one
// staged here. Exit 0: current; 1: stale (a source, the version or what the clips show changed, each named), or with
// --live a live check failed; 2: never published.
// It also says, without changing the exit code, when docs/img was taken from an older page (shoot.mjs writes only the
// pictures that changed, so this can stay after a run), and how big gh-pages is in all its commits.
// --live asks the published address itself: the landing, a page in a folder and a file in _astro/ (so .nojekyll works)
// answer 200, the live manifest is gh-pages' own, and a clip answers a byte range with 206, as Safari needs.
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { LOCAL, PUBLISHED, changed, fetchPublished, fileAt, filesAt, git, idOf, inputsOf, isAncestor, objectsOf, runGit } from "./lib/git.mjs";
import { loadSettings } from "./lib/settings.mjs";
import { SITE, version } from "./sync.mjs";

// the size of gh-pages past which the owner is asked about squashing it, in bytes
const LARGE = 200e6;
const LIVE_TIMEOUT_MS = 15_000;

// sizeLine(bytes) → the line on gh-pages' size
export function sizeLine(bytes) {
  return `gh-pages: ${(bytes / 1e6).toFixed(1)} MB in all its commits${bytes > LARGE ? "; past 200 MB: ask the owner before squashing" : ""}`;
}

// the bytes git stores for every version of every file in ref's commits
const bytesOf = (root, ref) => Number(git(root, "rev-list", "--objects", "--disk-usage", "--filter=object:type=blob", "--filter-provided-objects", ref));

// the paths of a recording ({path: id}) that HEAD holds differently
const since = (root, recorded) => changed(recorded, objectsOf(root, Object.keys(recorded)));

// liveChecks(root, ref, siteUrl) → {ok, lines}: the published address against ref, the gh-pages it serves
async function liveChecks(root, ref, siteUrl) {
  const lines = [];
  let ok = true;
  const ask = async (path, want, { headers, same } = {}) => {
    let problem;
    try {
      const r = await fetch(new URL(path, siteUrl), { headers, cache: "no-store", signal: AbortSignal.timeout(LIVE_TIMEOUT_MS) });
      if (r.status !== want) problem = `answered ${r.status}, not ${want}`;
      else if (same && !Buffer.from(await r.arrayBuffer()).equals(same)) problem = "is not gh-pages' own: Pages takes some minutes to publish a push";
      if (!r.bodyUsed) await r.body?.cancel();
    } catch (err) {
      problem = `did not answer: ${err.cause?.message ?? err.message}`;
    }
    ok &&= !problem;
    lines.push(`live: ${path || "/"}: ${problem ?? want}`);
  };
  const css = filesAt(root, ref, "_astro").find((path) => path.endsWith(".css"));
  await ask("", 200);
  await ask("guide/first-steps/", 200);
  await ask(css ?? "_astro/", 200);
  await ask("manifest.json", 200, { same: fileAt(root, ref, "manifest.json") });
  await ask("media/hero.mp4", 206, { headers: { Range: "bytes=0-1" } });
  return { ok, lines };
}

// status(root, {live}) → {exit, lines}, as the top of this file says
export async function status(root, { live = false } = {}) {
  const lines = [];
  const unreached = fetchPublished(root);
  if (unreached) lines.push(`the site's repository: not reached, so this is as last fetched (${unreached})`);
  const [published, here] = [idOf(root, PUBLISHED), idOf(root, LOCAL)];
  const ref = published ?? here;
  let exit = 0;
  if (!ref) {
    exit = 2;
    lines.push("site: never published: there is no gh-pages, in the site's repository or here");
  } else {
    const where = published ? `published at ${published.slice(0, 12)}` : `staged here at ${here.slice(0, 12)}, not published`;
    const manifest = JSON.parse(fileAt(root, ref, "manifest.json")?.toString() ?? "{}");
    const now = version(root);
    const stale = changed(manifest.inputs ?? {}, inputsOf(root));
    if (manifest.version !== now) stale.push(`the version (${manifest.version}, now ${now})`);
    lines.push(stale.length ? `site: stale: changed since it was ${where}: ${stale.join(", ")}` : `site: current: Spiffa ${now}, ${where}`);
    const shown = manifest.demos && since(root, manifest.demos);
    if (!shown) lines.push("demos: none");
    else lines.push(shown.length ? `demos: stale: changed since they were recorded: ${shown.join(", ")}` : "demos: current");
    if (stale.length || shown?.length) exit = 1;
    if (published && here && here !== published && isAncestor(root, published, here)) lines.push(`staged here, not published: ${here}`);
  }
  const stills = JSON.parse(fileAt(root, "HEAD", "docs/img/manifest.json")?.toString() ?? "{}").recorded;
  const old = stills ? since(root, stills) : [];
  if (old.length) lines.push(`stills: stale: changed since docs/img was taken: ${old.join(", ")} (node tools/screenshots/shoot.mjs)`);
  if (ref) lines.push(sizeLine(bytesOf(root, ref)));
  if (live) {
    if (!published) lines.push("live: nothing is published yet");
    else {
      const checked = await liveChecks(root, published, loadSettings(root).siteUrl);
      lines.push(...checked.lines);
      if (!checked.ok) exit = 1;
    }
  }
  return { exit, lines };
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const args = process.argv.slice(2);
  if (args.some((arg) => arg !== "--live")) {
    console.error("usage: node site/status.mjs [--live]");
    process.exit(2);
  }
  try {
    const { exit, lines } = await status(join(SITE, ".."), { live: args.includes("--live") });
    for (const line of lines) console.log(line);
    process.exitCode = exit;
  } catch (err) {
    console.error(`site/status.mjs: ${err.message}`);
    process.exitCode = 1;
  }
}
