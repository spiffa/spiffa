// What the smoke tests share: playwright-core and its browser, the page built and spiffa with it, a server of their own
// on a temp home and ports, the CLI as the owner or an agent, the owner's requests, the derive tools' test models
// published as model assets, the media fixtures published as assets of any kind, a video frame's number read from its
// pixels, a device paired remotely, and screenshots.
import { execFileSync, spawn } from "node:child_process";
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, openSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { homedir, tmpdir, userInfo } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

export const SPIFFA = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
// where the screenshots go, to be looked at against ui-spec.md
export const OUT = join(SPIFFA, "page", "tests", "out");
// the derive tools' folder, with its pinned node_modules (make derive)
const DERIVE = join(SPIFFA, "derive");
// the caches of the tools a test server runs: the tests' own, never ~/.spiffa
const TEST_CACHE = join(homedir(), ".cache", "spiffa-test", "cache");

// How long a test waits for what is to come, in ms. It only ends a test that hangs: on a busy machine what takes a
// moment may take many seconds. Every wait of playwright's that names no time of its own has it.
export const HANG = 120_000;

// playwright-core from PLAYWRIGHT_CORE, else the copy pinned in derive/ (make derive); it ships no browser of its own
// version, so the headless shell is SPIFFA_CHROMIUM's, else the one it installed for its own version, which it finds
// itself (CHROMIUM undefined)
let core;
export function playwright() {
  if (!core) {
    core = createRequire(import.meta.url)(process.env.PLAYWRIGHT_CORE ?? join(DERIVE, "node_modules", "playwright-core"));
    const start = core.chromium.launch.bind(core.chromium);
    core.chromium.launch = async (options) => patient(await start(options));
  }
  return core;
}

// browser, whose pages wait for HANG
function patient(browser) {
  const [newContext, newPage] = [browser.newContext.bind(browser), browser.newPage.bind(browser)];
  browser.newContext = async (options) => {
    const context = await newContext(options);
    context.setDefaultTimeout(HANG);
    return context;
  };
  browser.newPage = async (options) => {
    const page = await newPage(options);
    page.context().setDefaultTimeout(HANG);
    return page;
  };
  return browser;
}

// While a test runs a command (run), this process hears nothing, so it learns too late that the server closed a
// connection nobody used for a while: each request has a connection of its own.
const fetching = globalThis.fetch;
globalThis.fetch = (url, init) => {
  const headers = new Headers(init?.headers ?? (url instanceof Request ? url.headers : undefined));
  headers.set("connection", "close");
  return fetching(url, { ...init, headers });
};
export const CHROMIUM = process.env.SPIFFA_CHROMIUM || undefined;

// the path of that shell, for a test that starts one itself
export function chromiumPath() {
  return CHROMIUM ?? run(process.execPath, [join(DERIVE, "testfixtures", "headless-shell.mjs")]).trim();
}

// the ffmpeg of the tests that make a file of their own: SPIFFA_FFMPEG's, else the one on the PATH
export const FFMPEG = process.env.SPIFFA_FFMPEG || "ffmpeg";

// the headless shell drawing WebGL2 on SwiftShader, as the server's own pictures are drawn
export function launch() {
  return playwright().chromium.launch({
    executablePath: CHROMIUM,
    headless: true,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader"],
  });
}

// the headless shell with WebGPU on SwiftShader, for Spiffa's shared renderer and its CanvasTargets (launch() draws
// WebGL2 only, where every canvas has a renderer of its own); a page needs a secure origin, which Spiffa's 127.0.0.1 is.
// It reads every WebGPU canvas as transparent black, the one browser known to (render-profiles.md).
export function launchWebGPU() {
  return playwright().chromium.launch({
    executablePath: CHROMIUM,
    headless: true,
    args: ["--enable-unsafe-webgpu", "--use-webgpu-adapter=swiftshader", "--enable-features=Vulkan", "--use-angle=swiftshader", "--enable-unsafe-swiftshader"],
  });
}

// The derive tools' test files (derive/testfixtures/fixtures.mjs: box.glb, parts-v1.glb, …), written once per run into
// a temp folder removed when the run ends.
let fixtureDir;
export function fixtures() {
  if (!fixtureDir) {
    const dir = mkdtempSync(join(tmpdir(), "spiffa-fixtures-"));
    process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
    run(process.execPath, [join(DERIVE, "testfixtures", "fixtures.mjs"), dir]);
    fixtureDir = dir;
  }
  return fixtureDir;
}

// The media test files (derive/testfixtures/media-fixtures.mjs: count-24.mp4, tone-1k.wav, …), written once per run
// into a temp folder removed when the run ends; the same generator makes the Go tests' (derivetest.MediaFixtures).
let mediaDir;
export function mediaFixtures() {
  if (!mediaDir) {
    const dir = mkdtempSync(join(tmpdir(), "spiffa-media-"));
    process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
    run(process.execPath, [join(DERIVE, "testfixtures", "media-fixtures.mjs"), dir]);
    mediaDir = dir;
  }
  return mediaDir;
}

// The number a media fixture's frame carries (media-fixtures.mjs: 8 black or white blocks across its top 40 rows, the
// most significant bit on the left, white a 1), read from the pixels of the canvas or the video `selector` finds in
// `page`, drawn as it is into a 2D canvas of its own size.
export async function frameNumberOf(page, selector) {
  return (await page.locator(selector).evaluate(readFrame)).read;
}

// What the canvas `selector` finds in `page` shows now, while it goes on drawing: {drawn, read, beside}: the frame its
// data-frame says it holds, the one its pixels carry (frameNumberOf), null while it is hidden or says none, and the
// data-frame of the element `beside` finds. All are read in one go. The page says what it drew a moment after it drew it,
// so a read across which data-frame changed is taken again, at most 20 times: a canvas that says another frame than it
// shows, and stays at that, is answered as it is.
export function labelledFrame(page, selector, beside) {
  return page.locator(selector).first().evaluate(readFrame, { beside, again: 20 });
}

// In the page: frameNumberOf's read, or with `again` labelledFrame's.
async function readFrame(source, { beside, again } = {}) {
  const carried = () => {
    const [width, height] = source instanceof HTMLVideoElement ? [source.videoWidth, source.videoHeight] : [source.width, source.height];
    if (!width || !height) throw new Error(`${source.tagName} has no picture yet`);
    const canvas = document.createElement("canvas");
    Object.assign(canvas, { width, height });
    const ctx = canvas.getContext("2d", { willReadFrequently: true });
    ctx.drawImage(source, 0, 0);
    // a row within the blocks of every fixture: 40 rows of a 320-row frame are 12.5 % of its height
    const y = Math.round(height * 0.06);
    let n = 0;
    for (let bit = 0; bit < 8; bit++) {
      const x = Math.round(((bit + 0.5) * width) / 8);
      const [r, g, b] = ctx.getImageData(x, y, 1, 1).data;
      n = n * 2 + ((r + g + b) / 3 > 128 ? 1 : 0);
    }
    return n;
  };
  if (!again) return { read: carried() };
  const said = (el) => (el?.dataset.frame === undefined ? null : Number(el.dataset.frame));
  for (;;) {
    const drawn = said(source);
    const answer = { drawn, read: source.hidden || drawn === null ? null : carried(), beside: said(document.querySelector(beside)) };
    // a frame later React has put in the page what it was told by then
    await new Promise((done) => requestAnimationFrame(() => setTimeout(done)));
    if (said(source) === drawn || !--again) return answer;
  }
}

// A screenshot of page into OUT as <name>.png, to be looked at.
export async function shot(page, name) {
  mkdirSync(OUT, { recursive: true });
  await page.screenshot({ path: join(OUT, `${name}.png`) });
}

// sharp, pinned in derive/ (make derive), which reads the tests' pictures
export const sharp = createRequire(import.meta.url)(join(DERIVE, "node_modules", "sharp"));
// a picture whose grey levels spread less than this is blank
export const BLANK = 4;

// A PNG's size and the standard deviation of its grey levels (0 for a blank picture): {width, height, spread}.
export async function pngInfo(png) {
  const { data, info } = await sharp(png).greyscale().raw().toBuffer({ resolveWithObject: true });
  let sum = 0;
  let squares = 0;
  for (const v of data) {
    sum += v;
    squares += v * v;
  }
  const mean = sum / data.length;
  return { width: info.width, height: info.height, spread: Math.sqrt(squares / data.length - mean * mean) };
}

// The live install's ports, local and tunnel, which no smoke may use.
const LIVE_PORTS = [7531, 7532];

// Throws when home is the real user's home folder or a folder right in it, such as the default home ~/.spiffa or an
// older install's, or when one of ports is a live port. The real user is the one the system names, whatever HOME says.
export function refuseLive(home, ...ports) {
  for (const port of ports) {
    if (LIVE_PORTS.includes(Number(port))) throw new Error(`refusing to test on port ${port}, the live server's: give the test a port of its own`);
  }
  const abs = resolve(home);
  const real = resolve(userInfo().homedir);
  if (abs === real || dirname(abs) === real) throw new Error(`refusing to test on ${abs}, a home of the real user's: give the test a home of its own`);
}

// runs a command quietly; a failure tells what it printed
export function run(cmd, args, options) {
  try {
    return execFileSync(cmd, args, { ...options, stdio: "pipe" }).toString();
  } catch (e) {
    throw new Error(`${cmd} ${args.join(" ")}: ${e.message}\n${e.stdout ?? ""}${e.stderr ?? ""}`);
  }
}

export const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

// A profile fixture of tests/profiles/ built with esbuild into tests/out/profiles/<name>/, with its own copy of three,
// as a profile's build leaves it (the viewer's tests record it as a build): answers the path of its entry file.
export async function buildProfile(name) {
  const { build } = await import("esbuild");
  const outdir = join(OUT, "profiles", name);
  await build({ entryPoints: [join(SPIFFA, "page", "tests", "profiles", name, "index.js")], bundle: true, format: "esm", outdir, logLevel: "warning" });
  return join(outdir, "index.js");
}

// A GLB's bytes: its glTF json and, when given, its BIN chunk.
export function glb(json, bin) {
  const padded = (bytes, fill) => Buffer.concat([bytes, Buffer.alloc((4 - (bytes.length % 4)) % 4, fill)]);
  const chunk = (data, type) => {
    const head = Buffer.alloc(8);
    head.writeUInt32LE(data.length, 0);
    head.writeUInt32LE(type, 4);
    return Buffer.concat([head, data]);
  };
  const chunks = [chunk(padded(Buffer.from(JSON.stringify(json)), 0x20), 0x4e4f534a)];
  if (bin) chunks.push(chunk(padded(Buffer.from(bin), 0), 0x004e4942));
  const body = Buffer.concat(chunks);
  const head = Buffer.alloc(12);
  head.writeUInt32LE(0x46546c67, 0);
  head.writeUInt32LE(2, 4);
  head.writeUInt32LE(12 + body.length, 8);
  return Buffer.concat([head, body]);
}

// What a GLB's bytes hold, as glb() takes them: {json, bin}, bin undefined when it has no BIN chunk.
export function unglb(bytes) {
  const jsonLength = bytes.readUInt32LE(12);
  const json = JSON.parse(bytes.subarray(20, 20 + jsonLength).toString());
  const at = 20 + jsonLength;
  return { json, bin: at < bytes.length ? bytes.subarray(at + 8, at + 8 + bytes.readUInt32LE(at)) : undefined };
}

// where a point in glTF axes lands on a canvas of `size` through `camera` ({position, target, fov, projection?,
// height?, up?}), in CSS pixels from its top left: the projection a panel's project() makes, worked out here on its
// own. An orthographic camera shows `height` metres up and down (a note's camera keeps it), else what the perspective
// one shows at its target; `up` is the way up the screen (a scene's map's +z), +y unless given.
export function project(camera, point, { width, height }) {
  const sub = (a, b) => a.map((v, i) => v - b[i]);
  const dot = (a, b) => a.reduce((sum, v, i) => sum + v * b[i], 0);
  const cross = (a, b) => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];
  const unit = (a) => a.map((v) => v / Math.hypot(...a));
  const forward = unit(sub(camera.target, camera.position));
  const right = unit(cross(forward, camera.up ?? [0, 1, 0]));
  const up = cross(right, forward);
  const v = sub(point, camera.position);
  const t = Math.tan((camera.fov * Math.PI) / 360);
  // the half height the view shows at the point's depth
  const half = camera.projection === "orthographic" ? (camera.height ?? 2 * Math.hypot(...sub(camera.target, camera.position)) * t) / 2 : dot(v, forward) * t;
  const x = dot(v, right) / (half * (width / height));
  const y = dot(v, up) / half;
  return { x: ((x + 1) / 2) * width, y: ((1 - y) / 2) * height };
}

// a drag of the mouse in `page` from one point of the page to another ({x, y} in CSS pixels)
export async function dragFrom(page, from, to) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 10 });
  await page.mouse.up();
}

// From now on the deletes of drafts that `page`'s document sends (DELETE /api/drafts/<key>) are lost on the way, as a
// keepalive DELETE that the browser drops when the page goes to another address right after a Send: so only the server
// can remove a sent note's draft, in the write that makes its thread. It is done in the document, whose fetch answers
// them as a network failure, as Playwright's routes never see a keepalive request sent while a page goes; the next
// document the page opens sends them again.
export function dropDraftDeletes(page) {
  return page.evaluate(() => {
    const send = window.fetch;
    window.fetch = (url, init) =>
      init?.method === "DELETE" && String(url).startsWith("/api/drafts/") ? Promise.reject(new TypeError("Failed to fetch")) : send(url, init);
  });
}

// A draft key the server keeps as the pages of the asset's own project name it (the page's notes/keys.js draftKeyAt):
// general:<handle>:<slug>/<n> and new:<handle>:<slug>/<n>… without their project, as general:<slug>/<n> and
// new:<slug>/<n>… (ui-spec.md section 12); any other key as it is
export const ownKey = (key) => key.replace(/^(general|new):[^:/]+:(?=[^:]+\/\d+(:|$))/, "$1:");

// the answer to the next save of a draft that `page` sends (PUT /api/drafts/<key>) whose body passes `check`; call it
// before what makes the page send it
export function draftSaved(page, check) {
  return page.waitForResponse((r) => r.request().method() === "PUT" && new URL(r.url()).pathname.startsWith("/api/drafts/") && check(r.request().postDataJSON() ?? {}));
}

// the camera the viewer writes into the address (`cam`) once it rests, as project() takes it
export const camOf = (cam) => {
  const v = cam.split(",").map(Number);
  return { position: v.slice(0, 3), target: v.slice(3, 6), fov: v[6] };
};

// The contrast of the text of the element `locator` names against what is behind it, as WCAG 2 counts it: 4.5 and up
// reads as text. Colours are read as the page shows them, the nearest opaque background's behind the text.
export async function contrastOf(locator) {
  return locator.evaluate((el) => {
    const rgba = (colour) => {
      const c = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
      c.fillStyle = colour;
      c.fillRect(0, 0, 1, 1);
      return c.getImageData(0, 0, 1, 1).data;
    };
    const luminance = (c) => {
      const [r, g, b] = [...c].slice(0, 3).map((x) => ((x /= 255) <= 0.04045 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    let behind = el;
    while (behind.parentElement && rgba(getComputedStyle(behind).backgroundColor)[3] < 255) behind = behind.parentElement;
    const [light, dark] = [rgba(getComputedStyle(el).color), rgba(getComputedStyle(behind).backgroundColor)].map(luminance).sort((a, b) => b - a);
    return (light + 0.05) / (dark + 0.05);
  });
}

// TAP-like lines: each check that passed, then the one that failed
let step = 0;
export const ok = (what) => console.log(`ok ${++step} - ${what}`);
export const notOk = (what) => console.log(`not ok ${++step} - ${what}`);

// A test server of its own: `make page`, spiffa built into a temp folder, and `spiffa serve` on the given ports with a
// remote listener on 127.0.0.1:<tunnelPort> in the mode `remote` (SPIFFA_REMOTE; the quick tunnel by default), a
// temp SPIFFA_HOME, files under <home>/files that agents may publish, and the CLI's environment for this home. Its
// binary is not beside derive/, so SPIFFA_DERIVE names it; its browser is CHROMIUM, else playwright's own, and its
// tools' caches the tests' own; `env` adds to or overrides that environment. `restart(env)` stops the server and starts
// it again on the same home and ports with `env` added to its environment (undefined takes a variable out), as the
// owner restarts it with other settings. `stop()` ends the server; the home is removed after a pass and kept after a
// failure, to be looked at.
// `seed` names a spec the seeder (internal/store/storetest/seed) writes into the new home before the server starts:
// what no publish can make, such as missing files, withdrawn versions, imported threads and import requests.
export async function startServer(name, { port, tunnelPort, metrics, remote = "quick-tunnel", env: extra = {}, seed }) {
  const base = `http://127.0.0.1:${port}`;
  const home = mkdtempSync(join(tmpdir(), `spiffa-${name}-`));
  const answers = async () => {
    try {
      return (await fetch(`${base}/api/health`)).ok;
    } catch {
      return false;
    }
  };
  refuseLive(home, port, tunnelPort);
  if (await answers()) throw new Error(`something already answers on port ${port}: stop it first`);
  run("make", ["page"], { cwd: SPIFFA });
  const bin = join(home, "spiffa");
  run("go", ["build", "-trimpath", "-buildvcs=false", "-o", bin, "."], { cwd: SPIFFA, env: { ...process.env, CGO_ENABLED: "0" } });

  const files = join(home, "files");
  mkdirSync(files);
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith("SPIFFA_")));
  Object.assign(env, {
    SPIFFA_HOME: join(home, "home"),
    SPIFFA_PORT: String(port),
    SPIFFA_REMOTE: remote,
    SPIFFA_REMOTE_LISTEN: `127.0.0.1:${tunnelPort}`,
    SPIFFA_TUNNEL_METRICS: `http://127.0.0.1:${metrics}`,
    // no smoke test ever starts, or downloads, the real cloudflared: that would open a tunnel to it from the internet
    SPIFFA_CLOUDFLARED: join(home, "no-cloudflared"),
    SPIFFA_ROOTS: files,
    SPIFFA_DERIVE: DERIVE,
    SPIFFA_CHROMIUM: CHROMIUM,
    SPIFFA_CACHE: TEST_CACHE,
    GIT_AUTHOR_NAME: "Smoke",
    GIT_AUTHOR_EMAIL: "smoke@example.invalid",
    GIT_COMMITTER_NAME: "Smoke",
    GIT_COMMITTER_EMAIL: "smoke@example.invalid",
  });
  // the CLI runs as the owner, even inside an agent's shell: every variable spiffa reads to name an agent goes
  for (const name of JSON.parse(run(bin, ["whoami", "--json"], { env })).markers) delete env[name];
  Object.assign(env, extra);
  // the home and port the server reads, as its help names them, are the test's own
  refuseLive(env.SPIFFA_HOME);
  const help = run(bin, ["help"], { env });
  if (!help.includes(`The server listens on ${base};`) || !help.includes(`Your reviews stay on your machine, in ${resolve(env.SPIFFA_HOME)}.`)) {
    throw new Error(`spiffa does not read the test's home ${env.SPIFFA_HOME} and port ${port}; its help says:\n${help}`);
  }
  if (seed) {
    run("go", ["run", "./internal/store/storetest/seed", "-home", env.SPIFFA_HOME, "-spec", seed], { cwd: SPIFFA, env: { ...process.env, CGO_ENABLED: "0" } });
  }
  const log = openSync(join(home, "server.log"), "a");
  const serve = async () => {
    const started = spawn(bin, ["serve"], { env, stdio: ["ignore", log, log] });
    for (const until = Date.now() + HANG; !(await answers()); ) {
      if (Date.now() > until || started.exitCode !== null) {
        started.kill("SIGTERM");
        throw new Error(`the server did not answer: see ${join(home, "server.log")}`);
      }
      await sleep(100);
    }
    return started;
  };
  const end = async (child) => {
    child.kill("SIGTERM");
    if (child.exitCode === null && child.signalCode === null) await new Promise((resolve) => child.once("exit", resolve));
  };
  let server = await serve();
  return {
    base,
    home,
    bin,
    files,
    env,
    // the owner's request, as the page sends it
    async owner(method, path, body) {
      const res = await fetch(base + path, { method, headers: { "Content-Type": "application/json", "X-Spiffa": "1" }, body: body && JSON.stringify(body) });
      if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
      return res.json();
    },
    // the handle of the project whose main checkout is `main` (the home, where the CLI publishes, unless given; a folder
    // that is not there as a seeded project names it), as the page's addresses name it: /p/<handle>/
    async handle(main = home) {
      const folder = existsSync(main) ? realpathSync(main) : main;
      const p = (await this.owner("GET", "/api/projects")).find((x) => x.main === folder);
      if (!p) throw new Error(`no project has its main checkout at ${folder}`);
      return p.handle;
    },
    async restart(changes) {
      await end(server);
      for (const [key, value] of Object.entries(changes)) {
        if (value === undefined) delete env[key];
        else env[key] = value;
      }
      server = await serve();
    },
    async stop(failed) {
      await end(server);
      if (failed) console.log(`# the server's home is kept: ${home}`);
      else rmSync(home, { recursive: true, force: true });
    },
  };
}

// A repository "game" in the server's home with a branch hero-shader to review, opened as a code review by `spiffa open`.
// Answers `inRepo(cmd, ...args)`, which runs a command there with the server's environment (`spiffa` is `server.bin`).
export function seedCodeReview(server) {
  const repo = join(server.home, "game");
  const inRepo = (cmd, ...args) => run(cmd, args, { cwd: repo, env: server.env });
  mkdirSync(repo);
  inRepo("git", "init", "-q", "-b", "main");
  writeFileSync(join(repo, "README.md"), "# Game\n");
  inRepo("git", "add", "README.md");
  inRepo("git", "commit", "-q", "-m", "start");
  inRepo("git", "switch", "-q", "-c", "hero-shader");
  writeFileSync(join(repo, "shader.txt"), "paint\n");
  inRepo("git", "add", "shader.txt");
  inRepo("git", "commit", "-q", "-m", "the hero shader");
  inRepo(server.bin, "open", "hero-shader", "--no-browser");
  return inRepo;
}

// Registers the render profile `id`, given as a project's spiffa.json gives one with an absolute path, in the server's
// home as a profile every asset in no project sees (internal/store/storetest/putprofiles), as one registered before
// projects gave profiles is; again for an id registered already. A prebuilt one (form file, or a folder with no build)
// then gets its files recorded as its build by the owner (spiffa profile record: a file's folder, a folder's out), unless
// `record` is false.
export function addProfile(server, id, profile, { record = true } = {}) {
  const spec = join(server.home, `profile-${id}.json`);
  writeFileSync(spec, JSON.stringify({ profiles: { [id]: profile } }));
  run("go", ["run", "./internal/store/storetest/putprofiles", "-home", server.env.SPIFFA_HOME, "-spec", spec], { cwd: SPIFFA, env: { ...process.env, CGO_ENABLED: "0" } });
  if (!record || profile.build) return;
  const dir = profile.form === "file" ? dirname(profile.path) : join(profile.path, profile.out ?? ".");
  run(server.bin, ["profile", "record", id, "--dir", dir, "--entry", profile.entry, "--owner"], { cwd: server.home, env: server.env });
}

// Publishes a model asset's next version as Claude Code through the CLI: `files` maps roles to paths (fixtures() or
// elsewhere), copied under the server's files first; `name` names a new asset (default the slug). Answers {slug, n},
// n the version's number.
export function seedModel(server, slug, files, { name = slug } = {}) {
  const dir = join(server.files, slug.replaceAll("/", "-"));
  mkdirSync(dir, { recursive: true });
  const args = ["publish", slug, "--kind", "model", "--name", name, "--as", "claude-code"];
  for (const [role, path] of Object.entries(files)) {
    const copy = join(dir, basename(path));
    copyFileSync(path, copy);
    args.push("--file", `${role}=${copy}`);
  }
  const said = run(server.bin, args, { cwd: server.home, env: server.env });
  const n = said.match(/^Published \S+ v(\d+)/m);
  if (!n) throw new Error(`spiffa publish ${slug} said: ${said}`);
  return { slug, n: Number(n[1]) };
}

// Publishes an asset's next version of `kind` as Claude Code through the CLI: `files` lists [role, path, meta?], each
// copied under the server's files first, a meta given as --file-meta <name>=<json>. Unless `wait` is false it waits
// (within `seconds`) until every video or sound file's media stats are no longer pending and every video's playable
// copy (its view) is made or failed. Answers {slug, n}, n the version's number.
export async function seedMedia(server, slug, kind, files, { wait = true, seconds = 120 } = {}) {
  const dir = join(server.files, slug.replaceAll("/", "-"));
  mkdirSync(dir, { recursive: true });
  const args = ["publish", slug, "--kind", kind, "--name", slug, "--as", "claude-code"];
  for (const [role, path, meta] of files) {
    const copy = join(dir, basename(path));
    copyFileSync(path, copy);
    args.push("--file", `${role}=${copy}`);
    if (meta) args.push("--file-meta", `${basename(path)}=${JSON.stringify(meta)}`);
  }
  const said = run(server.bin, args, { cwd: server.home, env: server.env });
  const n = Number(said.match(/^Published \S+ v(\d+)/m)?.[1]);
  if (!n) throw new Error(`spiffa publish ${slug} said: ${said}`);
  if (wait === false) return { slug, n };
  const version = `/api/assets/${slug}/-/versions/${n}`;
  for (const until = Date.now() + seconds * 1000; ; await sleep(500)) {
    const media = (await server.owner("GET", version)).files.filter((f) => /^(video|audio)\//.test(f.mime));
    const stats = await Promise.all(media.map((f) => server.owner("GET", `${version}/media-stats?${new URLSearchParams({ role: f.role, name: f.name })}`)));
    const copies = media.filter((f) => f.mime.startsWith("video/")).map((f) => f.view?.state);
    if (stats.every((s) => s.state !== "pending") && copies.every((state) => state === "done" || state === "failed")) return { slug, n };
    if (Date.now() > until) throw new Error(`${slug} v${n} after ${seconds} s: stats ${stats.map((s) => s.state)}, copies ${copies}`);
  }
}

// cloudflared's metrics as the server reads them (SPIFFA_TUNNEL_METRICS), faked on the port `metrics`: the quick
// tunnel's host they name is the test's tunnel listener on 127.0.0.1:<tunnelPort>, which the browser reaches as is.
// Answers {tunnel, setHost(host), close()}, tunnel the host; setHost makes the metrics name another host from then
// on, as a restarted quick tunnel gets a new one. Started before startServer, closed at the end.
export async function fakeTunnel({ tunnelPort, metrics }) {
  const tunnel = `127.0.0.1:${tunnelPort}`;
  let hostname = tunnel;
  const fake = createServer((req, res) => {
    if (req.url !== "/quicktunnel") {
      res.statusCode = 404;
      res.end();
      return;
    }
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify({ hostname }));
  });
  await new Promise((resolve) => fake.listen(metrics, "127.0.0.1", resolve));
  return {
    tunnel,
    setHost: (host) => {
      hostname = host;
    },
    close: () => fake.close(),
  };
}

// A cloudflared for the tests' servers to run, built into the folder `dir` (fixtures/cloudflared): {env, set(changes)},
// the environment of a server that runs it. Its quick tunnel leads from `front`, an IP address and a port of this
// machine, to the remote listener, over HTTPS with a certificate the server trusts, `late` ms after it is connected,
// `wait` ms after it starts. `set({wait, late, fails})` changes it from its next start on: with `fails` it writes that
// and ends.
export function fakeCloudflared(dir, { front, wait = 0, late = 0 }) {
  const program = join(dir, "cloudflared");
  const cert = join(dir, "tunnel.pem");
  run("go", ["build", "-buildvcs=false", "-o", program, "./page/tests/fixtures/cloudflared"], { cwd: SPIFFA, env: { ...process.env, CGO_ENABLED: "0" } });
  const is = { front, cert, wait, late, fails: "" };
  const set = (changes) => writeFileSync(`${program}.json`, JSON.stringify(Object.assign(is, changes)));
  set({});
  return { env: { SPIFFA_CLOUDFLARED: program, SSL_CERT_FILE: cert }, set };
}

// Pairs a device at the remote listener: a pairing link the owner makes locally (POST /api/pairing), opened at its host
// `tunnel` in `page`, a tab of a browser context with no device cookie, over `scheme`: http for a listener behind a
// front door, the fake tunnel's, whose TLS the test has none of, https for direct mode's. The pairing screen names the
// device `label` and pairs it, and the page leaves the pairing screen for /. `onScreen(page)` runs on the pairing
// screen before the press. With `url`, a pairing link on a screen, it opens that one. Answers the pairing code.
export async function pairDevice(server, page, { tunnel, scheme = "http", label = "Smoke device", onScreen, url }) {
  const link = new URL(url ?? (await server.owner("POST", "/api/pairing")).url);
  if (link.host !== tunnel) throw new Error(`the pairing link ${link}`);
  const code = link.hash.slice(1);
  await page.goto(`${scheme}://${tunnel}/pair#${code}`);
  await page.getByRole("heading", { name: "Pair this device" }).waitFor();
  await page.getByRole("textbox", { name: "Device name" }).fill(label);
  await onScreen?.(page);
  await page.getByRole("button", { name: "Pair this device" }).click();
  // paired, it opens /, which goes on to the project used last or the project list
  await page.waitForURL((url) => url.protocol === `${scheme}:` && url.host === tunnel && url.pathname !== "/pair");
  return code;
}
