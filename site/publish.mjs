#!/usr/bin/env node
// Publishes the built site, site/dist, on the gh-pages branch, in two steps: the commit is made and shown first, and
// only the commit whose id is given back is pushed.
//   node site/publish.mjs              commits site/dist to gh-pages here, and prints the commit's id
//   node site/publish.mjs --push ID    pushes gh-pages to the site's repository when ID is the commit it is at
// make site-publish [PUBLISH=ID] builds and checks the site before either.
// gh-pages shares no history with main: it holds only built sites, one commit each, checked out in site/.publish. The
// push sends that one branch, never a tag, and is never forced.
import { createHash } from "node:crypto";
import { cpSync, existsSync, readFileSync, readdirSync, realpathSync, rmSync } from "node:fs";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { checkSymlinks, filesIn } from "./check.mjs";
import { LOCAL, PUBLISHED, fetchPublished, git, idOf, isAncestor, runGit, siteRemote } from "./lib/git.mjs";
import { SITE } from "./sync.mjs";

const BRANCH = "gh-pages";

// it throws unless every change in the checkout at root is committed: a published site names its sources by what HEAD
// holds
function mustBeClean(root) {
  const changes = git(root, "status", "--porcelain");
  if (changes) throw new Error(`the checkout has changes that are not committed:\n${changes}`);
}

// the worktree of gh-pages at `tree`, made when it is not there: on the branch here, else from the site repository's, else a new
// branch with no history (git 2.42 or later)
function openWorktree(root, tree) {
  if (existsSync(join(tree, ".git"))) {
    // in any other repository the steps after this would empty and commit the wrong folder
    const top = git(tree, "rev-parse", "--show-toplevel");
    const on = runGit(tree, ["symbolic-ref", "--quiet", "HEAD"]).stdout.toString().trim();
    if (realpathSync(top) !== realpathSync(tree) || on !== LOCAL)
      throw new Error("site/.publish is not a worktree on gh-pages: remove it (git worktree remove --force site/.publish) and run this again");
    return;
  }
  // a worktree whose folder was deleted is still on git's list; only this one is taken off it
  runGit(root, ["worktree", "remove", "--force", tree]);
  if (idOf(root, LOCAL)) git(root, "worktree", "add", "--quiet", tree, BRANCH);
  else if (idOf(root, PUBLISHED)) git(root, "worktree", "add", "--quiet", "-b", BRANCH, tree, PUBLISHED);
  else git(root, "worktree", "add", "--quiet", "--orphan", "-b", BRANCH, tree);
}

// stage(root) → {commit, files}: commits root's site/dist to the gh-pages branch here and gives the commit's id (null
// when gh-pages already holds this very site) and how many files the site has. It fetches gh-pages from the site's
// repository first, and the commit follows the site published there, so one staged earlier and never pushed is
// replaced: what was not approved never becomes public as the history of what was.
export function stage(root) {
  const [dist, tree] = [join(root, "site", "dist"), join(root, "site", ".publish")];
  if (!existsSync(join(dist, "manifest.json"))) throw new Error("site/dist holds no finished site: run make site-check");
  const links = checkSymlinks(dist);
  if (links.length) throw new Error(links.join("\n"));
  mustBeClean(root);
  const unreached = fetchPublished(root);
  if (unreached) throw new Error(`the site's repository, ${siteRemote(root)}, was not reached: ${unreached}`);
  openWorktree(root, tree);
  for (const name of readdirSync(tree)) if (name !== ".git") rmSync(join(tree, name), { recursive: true, force: true });
  cpSync(dist, tree, { recursive: true });
  // the files as they are: no ignore rule of this machine's leaves one out, and no line ending changes
  git(tree, "-c", "core.autocrlf=false", "add", "--all", "--force", ".");

  const files = filesIn(dist).length;
  const site = git(tree, "write-tree");
  const [here, published] = [idOf(root, LOCAL), idOf(root, PUBLISHED)];
  const holds = (commit) => commit && idOf(root, `${commit}^{tree}`) === site;
  if (holds(here) && (!published || isAncestor(root, published, here))) return { commit: null, files };
  if (holds(published)) {
    git(tree, "update-ref", LOCAL, published);
    return { commit: null, files };
  }
  const { version, inputs } = JSON.parse(readFileSync(join(dist, "manifest.json"), "utf8"));
  const digest = createHash("sha256").update(JSON.stringify(inputs)).digest("hex").slice(0, 12);
  const commit = git(tree, "commit-tree", site, ...(published ? ["-p", published] : []), "-m", `Site of Spiffa ${version} (inputs ${digest})`);
  git(tree, "update-ref", LOCAL, commit);
  return { commit, files };
}

// push(root, commit): pushes gh-pages to the site's repository (siteRemote). It throws unless commit is the one gh-pages
// is at, the checkout is clean, and its HEAD is on origin's main, so that the published site names sources anyone can
// read.
export function push(root, commit) {
  const here = idOf(root, LOCAL);
  if (!here) throw new Error("there is no gh-pages branch here: run node site/publish.mjs first");
  if (commit !== here) throw new Error(`gh-pages is at ${here}, not ${commit}: only the commit that was approved is pushed, by its whole id`);
  mustBeClean(root);
  if (!isAncestor(root, "HEAD", "refs/remotes/origin/main")) throw new Error("HEAD is not on origin/main: push main first");
  const r = runGit(root, ["push", "--porcelain", "--no-follow-tags", siteRemote(root), `${LOCAL}:${LOCAL}`]);
  if (r.status === 0) return void runGit(root, ["update-ref", PUBLISHED, commit]);
  if (/\[rejected\]/.test(r.stdout.toString())) throw new Error("gh-pages moved in the site's repository: stage again (node site/publish.mjs)");
  throw new Error(`git push: ${r.stderr || r.stdout.toString().trim()}`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const args = process.argv.slice(2);
  const root = join(SITE, "..");
  if (args.length && !(args.length === 2 && args[0] === "--push")) {
    console.error("usage: node site/publish.mjs [--push ID]");
    process.exit(2);
  }
  try {
    if (args.length) {
      push(root, args[1]);
      console.log(`pushed gh-pages at ${args[1]}`);
    } else {
      const { commit, files } = stage(root);
      const here = idOf(root, LOCAL);
      if (commit) console.log(`gh-pages is at ${commit}: ${files} files, checked out in site/.publish`);
      else console.log(`nothing to commit: gh-pages already holds this site, at ${here}`);
      if (here !== idOf(root, PUBLISHED)) console.log(`push with: make site-publish PUBLISH=${here}`);
    }
  } catch (err) {
    console.error(`site/publish.mjs: ${err.message}`);
    process.exitCode = 1;
  }
}
