// What the tests of the built site share: make site, and a lock so that one test file at a time builds or serves the
// site. node --test runs its files side by side, and build.test.mjs builds the fixture repo into site/ for a while, so
// a file that reads site/dist or serves it holds the lock from its first build to its end. A lock whose process has
// gone is taken over.
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

export const SITE = join(dirname(fileURLToPath(import.meta.url)), "..");
export const ROOT = join(SITE, "..");
// a folder holding the pid of the process that holds the lock; node_modules/.cache is gitignored, and npm ci empties
// it only with the rest of node_modules
const LOCK = join(SITE, "node_modules", ".cache", "site-tests.lock");
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// whether the process with this pid runs (on this machine)
function alive(pid) {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (err) {
    return err.code === "EPERM";
  }
}

// lockSite() → release(): waits until this process holds the lock. The lock is a folder renamed into place with the
// pid already in it, so it is never seen without its holder.
export async function lockSite() {
  mkdirSync(dirname(LOCK), { recursive: true });
  for (;;) {
    const mine = mkdtempSync(`${LOCK}.new-`);
    writeFileSync(join(mine, "pid"), String(process.pid));
    try {
      renameSync(mine, LOCK);
      return () => rmSync(LOCK, { recursive: true, force: true });
    } catch (err) {
      rmSync(mine, { recursive: true, force: true });
      if (err.code !== "ENOTEMPTY" && err.code !== "EEXIST") throw err;
    }
    let holder = NaN;
    try {
      holder = Number(readFileSync(join(LOCK, "pid"), "utf8"));
    } catch {
      continue; // released just now
    }
    if (!alive(holder)) rmSync(LOCK, { recursive: true, force: true });
    else await sleep(500);
  }
}

// makeSite(env) → make site's answer {status, stdout, stderr}, run in the checkout as a person runs it
export function makeSite(env = {}) {
  const clean = { ...process.env, ...env };
  for (const name of ["MAKEFLAGS", "MAKELEVEL", "MFLAGS"]) delete clean[name];
  return spawnSync("make", ["--no-print-directory", "site"], { cwd: ROOT, env: clean, encoding: "utf8", maxBuffer: 64 << 20 });
}
