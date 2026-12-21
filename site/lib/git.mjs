// What publishing and its status ask git: what a commit holds at a path, what the site is made from, and where the
// gh-pages branch stands, here and in the site's repository.
import { spawnSync } from "node:child_process";
import { createRequire } from "node:module";
import { posix, resolve } from "node:path";
import { DEMOS, expandNav } from "./nav.mjs";

const require = createRequire(import.meta.url);

// the branch the site is published from, here and as last fetched from the site's repository
export const LOCAL = "refs/heads/gh-pages";
export const PUBLISHED = "refs/remotes/site/gh-pages";

// siteRemote(root) → where the site is published, its branch gh-pages: tools/about.mjs's SITE_REPOSITORY, a
// repository of its own, else the checkout's origin
export function siteRemote(root) {
  return require(resolve(root, "tools", "about.mjs")).SITE_REPOSITORY ?? "origin";
}

// fetchPublished(root) → null once PUBLISHED is the site repository's gh-pages, or gone when it has none; else git's
// words, and PUBLISHED stays as last fetched
export function fetchPublished(root) {
  const r = runGit(root, ["fetch", "--quiet", "--no-tags", siteRemote(root), `+${LOCAL}:${PUBLISHED}`]);
  if (r.status === 0) return null;
  // a branch it does not have is not published, whatever was fetched before
  if (/couldn't find remote ref/.test(r.stderr)) {
    runGit(root, ["update-ref", "-d", PUBLISHED]);
    return null;
  }
  return r.stderr.split("\n")[0];
}

// the files of the repo the site is made from beside its pages and site/: its address and author, and its icon
const ALSO = ["README.md", "CHANGELOG.md", "site", "tools/about.mjs", "app/assets/icon.svg"];

// runGit(dir, args) → {status, stdout, stderr}, stdout a Buffer; git's words stay in English, so they can be matched,
// and it never waits for a password
export function runGit(dir, args) {
  const r = spawnSync("git", args, { cwd: dir, env: { ...process.env, LC_ALL: "C", GIT_TERMINAL_PROMPT: "0" }, maxBuffer: 1 << 28 });
  if (r.error) throw r.error;
  return { status: r.status, stdout: r.stdout, stderr: r.stderr.toString().trim() };
}

// git(dir, ...args) → what git prints, trimmed; it throws git's own words when git fails
export function git(dir, ...args) {
  const r = runGit(dir, args);
  if (r.status !== 0) throw new Error(`git ${args[0]}: ${r.stderr || `exit ${r.status}`}`);
  return r.stdout.toString().trim();
}

// idOf(dir, name) → the id of what name names (a branch, HEAD, HEAD:docs), null when there is no such thing; a whole id
// is given back as it is, there or not
export function idOf(dir, name) {
  const r = runGit(dir, ["rev-parse", "--verify", "--quiet", "--end-of-options", name]);
  return r.status === 0 ? r.stdout.toString().trim() : null;
}

// fileAt(dir, rev, path) → the bytes of the file at path in the commit rev, null when it holds none
export function fileAt(dir, rev, path) {
  const r = runGit(dir, ["cat-file", "blob", `${rev}:${path}`]);
  return r.status === 0 ? r.stdout : null;
}

// filesAt(dir, rev, folder) → the paths of the files the commit rev holds, all or under folder
export function filesAt(dir, rev, folder) {
  return git(dir, "ls-tree", "-r", "-z", "--name-only", rev, ...(folder ? ["--", `${folder}/`] : [])).split("\0").filter(Boolean);
}

// isAncestor(dir, a, b) → whether the commit a is b or in its history
export const isAncestor = (dir, a, b) => runGit(dir, ["merge-base", "--is-ancestor", a, b]).status === 0;

// objectsOf(dir, paths, rev) → {path: the id of the folder or file at that path in rev, "none" when rev has none}
export function objectsOf(dir, paths, rev = "HEAD") {
  return Object.fromEntries(paths.map((path) => [path, idOf(dir, `${rev}:${path}`) ?? "none"]));
}

// changed(a, b) → the paths whose ids differ between two objectsOf answers, sorted
export function changed(a, b) {
  return [...new Set([...Object.keys(a), ...Object.keys(b)])].filter((path) => a[path] !== b[path]).sort();
}

// inputsOf(root, rev) → what the site is made from at the commit rev, as objectsOf gives it: the README, the changelog,
// site/, the address, the icon, and the folder of every other page in rev's menu (docs, page/docs, the skill's folder).
// These are the ids of contents, never of commits, so the same files in another history are the same inputs; and page/
// itself is not one, so a change to the program's page does not make the site stale.
export function inputsOf(root, rev = "HEAD") {
  const paths = new Set(ALSO);
  const nav = fileAt(root, rev, "site/nav.json");
  if (nav) {
    const { sections } = expandNav(JSON.parse(nav.toString()), filesAt(root, rev));
    for (const item of sections.flatMap((section) => section.items)) {
      if (item !== DEMOS) paths.add(item.includes("/") ? posix.dirname(item) : item);
    }
  }
  return objectsOf(root, [...paths].sort(), rev);
}
