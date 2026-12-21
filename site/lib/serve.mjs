// The built site, site/dist, served on this machine for what reads it in a browser: the look's tests and the preview
// shots. For a person, make site-preview serves the same.
import { spawn } from "node:child_process";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { loadSettings } from "./settings.mjs";

const SITE = join(dirname(fileURLToPath(import.meta.url)), "..");
const PORT = 4321;
const sleep = (ms) => new Promise((done) => setTimeout(done, ms));

// serve() → {base, stop()}: astro preview at base, http://127.0.0.1:4321 and the site's base path, until stop()
export async function serve() {
  const child = spawn(join(SITE, "node_modules", ".bin", "astro"), ["preview", "--host", "127.0.0.1", "--port", String(PORT)], {
    cwd: SITE,
    // in the foreground, as a person's terminal runs it: Astro would move it into the background when it finds an agent
    env: { ...process.env, ASTRO_TELEMETRY_DISABLED: "1", ASTRO_PREVIEW_BACKGROUND: "0" },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let said = "";
  child.stdout.on("data", (chunk) => (said += chunk));
  child.stderr.on("data", (chunk) => (said += chunk));
  const exited = new Promise((done) => child.once("exit", done));
  const stop = async () => {
    if (child.exitCode === null) child.kill();
    await exited;
  };
  const base = `http://127.0.0.1:${PORT}${loadSettings(join(SITE, "..")).base}`;
  for (let tries = 0; ; tries++) {
    if (child.exitCode !== null) throw new Error(`astro preview exited:\n${said}`);
    // astro names its address once it listens, so another server's answer on the port is never taken for its own
    if (said.includes(String(PORT)) && (await fetch(`${base}/`).then((r) => r.ok, () => false))) return { base, stop };
    if (tries >= 120) {
      await stop();
      throw new Error(`astro preview never answered at ${base}/:\n${said}`);
    }
    await sleep(250);
  }
}
