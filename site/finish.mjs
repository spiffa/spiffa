#!/usr/bin/env node
// Makes the built site ready for GitHub Pages; make site runs it after the build.
//   node site/finish.mjs
// It writes into site/dist:
// - .nojekyll, empty: Pages then serves the files as they are, _astro/ included;
// - CNAME, when the site's address (tools/about.mjs) is on a domain of its own;
// - manifest.json, what the site was made from: {version, inputs, demos, stills}. inputs are the ids of the sources at
//   HEAD (lib/git.mjs's inputsOf), demos and stills what the clips and the screenshots were recorded from, as
//   media/clips.json and docs/img/manifest.json say, or null. It holds no time and no commit id, so building the same
//   sources again gives the same bytes; make site-status compares it with HEAD.
// As sync.mjs, it reads the repo at SPIFFA_SITE_ROOT when that is set, and writes into this checkout's site/.
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { inputsOf } from "./lib/git.mjs";
import { cnameFor, loadSettings } from "./lib/settings.mjs";
import { ROOT, SITE, version } from "./sync.mjs";

// the "recorded" ids of a JSON file, null when there is no such file or it has none
const recordedIn = (file) => (existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")).recorded ?? null) : null);

// finish(root, {out}): writes the three files into dist/ of out, the site's folder (by default root's site/)
export function finish(root, { out: site = join(root, "site") } = {}) {
  const dist = join(site, "dist");
  if (!existsSync(join(dist, "index.html"))) throw new Error("site/dist holds no built site: run make site");
  const host = cnameFor(loadSettings(root));
  const manifest = {
    version: version(root),
    inputs: inputsOf(root),
    demos: recordedIn(join(dist, "media", "clips.json")),
    stills: recordedIn(join(root, "docs", "img", "manifest.json")),
  };
  writeFileSync(join(dist, ".nojekyll"), "");
  if (host) writeFileSync(join(dist, "CNAME"), `${host}\n`);
  writeFileSync(join(dist, "manifest.json"), `${JSON.stringify(manifest, null, 2)}\n`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    finish(ROOT, { out: SITE });
  } catch (err) {
    console.error(`site/finish.mjs: ${err.message}`);
    process.exitCode = 1;
  }
}
