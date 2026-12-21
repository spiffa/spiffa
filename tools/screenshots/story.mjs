// The lantern story, which both the README's screenshots (shoot.mjs) and the website's demo clips (film.mjs) tell: a
// small game studio's repository, "lantern", made from scratch on every run, with a low-poly lighthouse in three
// versions (lighthouse.mjs), key art, a palette and an app icon, a title loop video, a foghorn sound (art.mjs), a level
// plan, and a branch with a code review (repo.mjs). Claude Code and Codex publish and answer as agents, and the owner's
// notes and verdicts go through the page's own requests. The story covers five days; its times are moved onto that
// story afterwards (backdate/), so the pages read "yesterday" rather than "just now".
//
// The story is data. STORY lists its steps in order, each {id, act, ...data}, with the texts, points, anchors and files
// the step needs. tell() runs a slice of it through a Demo, a Spiffa of its own with the demo's people acting in it
// (openDemo). A step tell() is given in `onCamera` is performed by the caller instead, with the same data, so a film can
// show it happening.
//
// A tool that tells the story calls demoRoot() first. The repository is shown at /home/alex/lantern: demoRoot() runs
// the tool again in a user and mount namespace (unshare) where an empty /home/alex exists, the real homes bound back in.
// Where user namespaces are not allowed it is /tmp/studio/lantern instead (refused when /tmp/studio is there already: the
// run removes it at the end).
import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, rmdirSync, rmSync, writeFileSync } from "node:fs";
import { userInfo } from "node:os";
import { dirname, join, resolve } from "node:path";
import { project, run, sleep, SPIFFA, startServer } from "../../page/tests/harness.mjs";
import { foghorn, iconSvg, paletteSvg, png, seaSvg, titleLoop } from "./art.mjs";
import { lighthouse } from "./lighthouse.mjs";
import { BRANCH, MAIN, PLAN } from "./repo.mjs";

// the demo's person, and git without the user's own config (no signing key, hooks or templates of theirs)
export const PERSON = {
  GIT_AUTHOR_NAME: "Alex Rivera",
  GIT_AUTHOR_EMAIL: "alex@example.com",
  GIT_COMMITTER_NAME: "Alex Rivera",
  GIT_COMMITTER_EMAIL: "alex@example.com",
  GIT_CONFIG_GLOBAL: "/dev/null",
  GIT_CONFIG_NOSYSTEM: "1",
};
export const MINUTE = 60_000;
export const HOUR = 60 * MINUTE;
export const DAY = 24 * HOUR;
// the model's camera in its pictures and notes: a three-quarter view from the front right, a little above
export const CAM = { position: [10.1, 7.55, 14.0], target: [0, 2.5, 0], fov: 30 };
export const camParam = [...CAM.position, ...CAM.target, CAM.fov].map((v) => v.toFixed(3)).join(",");
// what the story's pictures and clips show of this repository: when one of these changes, they may have to be taken
// again
export const DEMOED = ["page/src", "tools/screenshots", "internal/service/words.go"];

// ---- the namespace: /home/alex exists there, empty, on a tmpfs; every real home is bound back in

const DEMO_USER = "alex";
const STUDIO = "/tmp/studio";
const NAMESPACE = `set -e
hold="$1"; shift
mount --rbind /home "$hold"
mount -t tmpfs -o mode=0755 demo /home
for d in "$hold"/*; do
  [ -d "$d" ] || continue
  n=$(basename "$d"); [ "$n" = ${DEMO_USER} ] && continue
  mkdir "/home/$n"; mount --rbind "$d" "/home/$n"
done
mkdir /home/${DEMO_USER}
exec "$@"`;
// set in the namespace's run: "home" when /home/alex is there, and the user's real home, as the harness's refuseLive
// knows it (in the namespace this process is root, so it is told)
const INSIDE = "SPIFFA_DEMO_INSIDE";
const REAL_HOME = "SPIFFA_DEMO_REAL_HOME";

let root;
// The folder the demo repository goes in: /home/alex, or /tmp/studio where no user namespace is allowed. The first call
// runs this tool again in the namespace and exits with its status, so a tool calls it before anything else.
export function demoRoot() {
  if (root) return root;
  if (!process.env[INSIDE]) {
    const ns = ["--user", "--map-root-user", "--mount"];
    if (spawnSync("unshare", [...ns, "true"]).status === 0) {
      // outside /home, which the tmpfs covers
      const hold = mkdtempSync("/tmp/spiffa-demo-");
      const child = spawnSync("unshare", [...ns, "sh", "-c", NAMESPACE, "sh", hold, process.execPath, ...process.argv.slice(1)], {
        stdio: "inherit",
        env: { ...process.env, [INSIDE]: "home", [REAL_HOME]: userInfo().homedir },
      });
      rmdirSync(hold);
      process.exit(child.status ?? 1);
    }
    console.log(`# no user namespace here: the demo repository goes under ${STUDIO}`);
  }
  root = process.env[INSIDE] === "home" ? `/home/${DEMO_USER}` : STUDIO;
  return root;
}

// ---- the story's clock

// The marks of the story's clock: [real time, how long before the story's end it stands for], each a millisecond of its
// own at least, so no mark is lost to the next one. While `filming` is true, at() marks nothing: what a film shows
// happens now.
export function storyClock() {
  const clock = {
    filming: false,
    marks: [],
    at(ago) {
      if (clock.filming) return;
      while (Date.now() <= (clock.marks.at(-1)?.[0] ?? 0));
      clock.marks.push([Date.now(), ago]);
    },
  };
  return clock;
}

const iso = (ms) => new Date(ms).toISOString();

// how far down the page is scrolled when the asset's tabs are under the sticky top bar: the 3D viewer's canvas is then
// wholly in view; and the page scrolled there
export const tabsTop = (p) =>
  p.evaluate(() => {
    const tabs = document.querySelector('[role="tablist"]').getBoundingClientRect();
    const bar = document.querySelector("header")?.getBoundingClientRect().height ?? 56;
    return tabs.top + window.scrollY - bar - 12;
  });
export const toTabs = async (p) => p.evaluate((top) => window.scrollTo(0, top), await tabsTop(p));

// ---- the demo: the server, the repository, and how the demo's people act

// A Spiffa of its own for the story (the harness's startServer on `port` and the two after it, never the live server's;
// remote access off, as a new install has it), the demo repository's folder, and the demo's people acting in them.
// `browser` places the owner's pins.
//   at(ago)                    a mark of the story's clock
//   write(path, content)       a file in the repository (a path relative to it, or absolute); `content` is its text or
//                              bytes, or a function of the file's path that answers them, or writes the file itself
//   inRepo(cmd, args, ago?)    a command in the repository; `ago` dates a commit that long before now
//   spiffa(args)               the spiffa command in the repository, which every act of the story below goes through; a
//                              film puts one of its own here, which shows the command, and may answer a promise
//   as(agent, ...args)         the spiffa command as an agent
//   publish(agent, slug, files, {kind, name, note})
//                              an agent's publish; files are [role, path, content?], content made by write() first;
//                              answers the version's number
//   reply(agent, thread, body, {fixedIn})
//   note(slug, n, anchor, body), verdict(slug, n, value, body), pin(slug, n, point, body)
//                              the owner's note, verdict and pin note, through the page's requests; pin places it as
//                              the page does, in a headless tab of its own; a note answers its thread
//   tab(options)               a new tab in `browser`, whose errors go to `problems`
//   backdate()                 the times onto the story's clock, once the list's thumbnails are there; the server
//                              restarts to read them. Answers the story's end, the real time "now" stands for
//   close(failed)              the server stopped, the repository's folder removed
export async function openDemo({ name, port, browser }) {
  const folder = demoRoot();
  const repo = join(folder, "lantern");
  // /tmp/studio is this run's own, removed at the end: never one that was there before
  const ours = folder === STUDIO ? folder : repo;
  if (existsSync(ours)) throw new Error(`${ours} is there already: another run, or one that failed; remove it first`);
  const server = await startServer(name, { port, tunnelPort: port + 1, metrics: port + 2, remote: "off", env: PERSON });
  // the harness's check of the home against the real user's, which in the namespace compares with root's
  const realHome = resolve(process.env[REAL_HOME] ?? userInfo().homedir);
  for (const home of [server.home, server.env.SPIFFA_HOME].map((h) => resolve(h))) {
    if (home === realHome || dirname(home) === realHome) {
      await server.stop(true);
      throw new Error(`refusing to seed ${home}, a home of the real user's`);
    }
  }

  const demo = Object.assign(storyClock(), {
    server,
    repo,
    base: server.base,
    owner: server.owner,
    problems: [],
    // the tab the owner's pins are placed in, once one is
    seeding: undefined,

    inRepo(cmd, args, ago) {
      const dates = ago === undefined ? {} : { GIT_AUTHOR_DATE: iso(Date.now() - ago), GIT_COMMITTER_DATE: iso(Date.now() - ago) };
      return run(cmd, args, { cwd: repo, env: { ...server.env, ...PERSON, ...dates } });
    },
    spiffa(args) {
      return demo.inRepo(server.bin, args);
    },
    as(agent, ...args) {
      return demo.spiffa([...args, "--as", agent]);
    },
    async write(path, content) {
      const file = resolve(repo, path);
      mkdirSync(dirname(file), { recursive: true });
      const data = typeof content === "function" ? await content(file) : content;
      if (data !== undefined) writeFileSync(file, data);
      return file;
    },
    async publish(agent, slug, files, { kind, name, note } = {}) {
      const args = ["publish", slug];
      if (kind) args.push("--kind", kind, "--name", name);
      for (const [role, path, content] of files) args.push("--file", `${role}=${content === undefined ? resolve(repo, path) : await demo.write(path, content)}`);
      if (note) args.push("--note", note);
      const said = await demo.as(agent, ...args);
      const n = Number(said.match(/^Published \S+ v(\d+)/m)?.[1]);
      if (!n) throw new Error(`spiffa publish ${slug} said: ${said}`);
      return n;
    },
    reply(agent, thread, body, { fixedIn } = {}) {
      // the thread by its id's first part, as spiffa threads prints it
      return demo.as(agent, "reply", thread.id.slice(0, 8), body, ...(fixedIn ? ["--resolve", "--fixed-in", String(fixedIn)] : []));
    },
    note(slug, version, anchor, body) {
      return server.owner("POST", `/api/assets/${slug}/-/threads`, { version, anchor, body });
    },
    verdict(slug, n, value, body = "") {
      return server.owner("POST", `/api/assets/${slug}/-/versions/${n}/verdict`, { value, body });
    },
    async tab(options) {
      const p = await (await browser.newContext(options)).newPage();
      p.on("pageerror", (e) => demo.problems.push(e.message));
      p.on("console", (m) => m.type() === "error" && demo.problems.push(m.text()));
      return p;
    },
    // An owner's pin note on a model, placed as the page places one: Pin, then a click where `point` (glTF metres) is on
    // the canvas, from the demo's camera. Its tab is a wide screen, whose pictures of the view (a pin's preview) are
    // wide, so a note's picture leaves room in the viewer's column for its thread.
    async pin(slug, n, point, body) {
      demo.seeding ??= await demo.tab({ viewport: { width: 1920, height: 900 } });
      const seeding = demo.seeding;
      await seeding.goto(`${demo.base}/a/${slug}/v/${n}?cam=${camParam}`);
      const tab = seeding.getByRole("tab", { name: /^Review/ });
      await tab.waitFor();
      if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
      await seeding.waitForFunction(() => window.spiffaViewer, null, { timeout: 60_000 });
      await seeding.evaluate(() => window.spiffaViewer.ready());
      await toTabs(seeding);
      const panel = seeding.getByRole("application", { name: /^3D view/ }).locator('[data-panel="A"]');
      await seeding.getByRole("toolbar", { name: "3D viewer" }).getByRole("button", { name: "Pin" }).click();
      await seeding.waitForFunction(() => document.querySelector('[data-panel="A"]')?.getAttribute("data-hits") === "on", null, { timeout: 30_000 });
      const canvas = await panel.locator("canvas").first().boundingBox();
      const spot = project(CAM, point, canvas);
      await seeding.mouse.click(canvas.x + spot.x, canvas.y + spot.y);
      const composer = seeding.getByRole("region", { name: /^New note on / });
      await composer.waitFor({ timeout: 10_000 });
      await composer.getByRole("img", { name: "The view as the pin was placed" }).waitFor();
      await composer.getByRole("textbox", { name: "Note" }).fill(body);
      await composer.getByRole("button", { name: "Send" }).click();
      await composer.waitFor({ state: "detached", timeout: 15_000 });
      const threads = await server.owner("GET", `/api/assets/${slug}/-/threads`);
      const t = threads.find((x) => x.comments[0].body === body);
      if (!t) throw new Error(`the note "${body}" on ${slug} v${n} was not made`);
      return t;
    },
    async backdate() {
      // the derived files the list shows: the thumbnail of every picture, model and video
      const until = Date.now() + 5 * MINUTE;
      for (;;) {
        const list = await server.owner("GET", "/api/assets");
        const missing = list.filter((a) => ["image", "model", "video"].includes(a.kind) && !a.thumb).map((a) => a.slug);
        if (!missing.length) break;
        if (Date.now() > until) throw new Error(`no thumbnails for ${missing.join(", ")} after 5 minutes`);
        await sleep(1000);
      }
      // each mark at its time before the end, the end 20 minutes after the story's last step
      await sleep(50);
      const end = Date.now();
      const pairs = [...demo.marks, [end, 20 * MINUTE]].map(([real, ago]) => [iso(real), iso(end - ago)]);
      console.log(run("go", ["run", "./tools/screenshots/backdate", "-db", join(server.env.SPIFFA_HOME, "spiffa.db"), "-map", JSON.stringify(pairs)], { cwd: SPIFFA, env: { ...process.env, CGO_ENABLED: "0" } }).trim());
      await server.restart({});
      return end;
    },
    async close(failed) {
      await server.stop(failed);
      rmSync(ours, { recursive: true, force: true });
    },
  });
  return demo;
}

// ---- the story, five days of it

// the level plan's third beat, which the owner's pacing note quotes
const QUOTE = "The fog rolls in: find the foghorn and guide the last boat home.";
const BEAT = PLAN[0].indexOf("3. The fog rolls in");
// the line of the branch's beam.ts that the owner's code note is on
const FLOOR = BRANCH[1].files["src/lighthouse/beam.ts"].split("\n").findIndex((l) => l.includes("Math.max(0.15")) + 1;

// The steps, in the order they happen. `mark` is a mark of the story's clock; the other acts are named for what the
// step makes. The film (film.mjs) tells slices of it by their ids, and takes the owner's words on camera from roof and
// floor, so the ids it names stay (story.test.mjs lists them).
//   repo      files written in the repository; `init` makes it a git repository on that branch, `commit` commits them
//   publish   an agent's publish of `files` ([role, path, content?]), with `kind` and `name` on an asset's first
//   verdict, pin, note
//             the owner's; a note on the asset another step made names that step as `asset`
//   reply     an agent's answer in the thread step `thread` made, `fixedIn` resolving it
//   request   an agent's request (spiffa request `args`)
//   branch    a branch from `from`, each of `commits` written and committed `ago` before now; then back on `from`
//   open      spiffa open: the branch as a code review; the step's result is the review's asset
export const STORY = [
  // day 1: the repository, the palette and the icon
  { id: "at-1", act: "mark", ago: 5 * DAY },
  { id: "repo", act: "repo", files: MAIN, init: "main", commit: "Start the lighthouse prototype", ago: 5 * DAY },
  {
    id: "palette",
    act: "publish",
    agent: "claude-code",
    slug: "palette",
    files: [["image", "exports/palette.png", () => png(paletteSvg(), 1600)]],
    kind: "image",
    name: "Harbour palette",
    note: "Six colours for the lighthouse and the sea, taken from the dusk key art mood board.",
  },
  { id: "at-2", act: "mark", ago: 4 * DAY + 20 * HOUR },
  { id: "palette-approved", act: "verdict", slug: "palette", n: 1, value: "approved", body: "Lovely. Use these everywhere." },
  {
    id: "app-icon",
    act: "publish",
    agent: "claude-code",
    slug: "app-icon",
    files: [["image", "exports/app-icon.png", () => png(iconSvg(), 1024)]],
    kind: "image",
    name: "App icon",
    note: "The lighthouse at dusk on the icon tile, readable down to 48 px.",
  },

  // day 2: the lighthouse, the key art
  { id: "at-3", act: "mark", ago: 4 * DAY },
  { id: "app-icon-approved", act: "verdict", slug: "app-icon", n: 1, value: "approved" },
  {
    id: "lighthouse-v1",
    act: "publish",
    agent: "claude-code",
    slug: "lighthouse",
    files: [["model", "exports/lighthouse.glb", () => lighthouse(1)]],
    kind: "model",
    name: "Lighthouse",
    note: "First pass: the tower on its rock, a gallery and the lamp room. 1.2k triangles.",
  },
  {
    id: "key-art-v1",
    act: "publish",
    agent: "claude-code",
    slug: "key-art",
    files: [["image", "exports/key-art.png", () => png(seaSvg({ n: 1 }), 1920)]],
    kind: "image",
    name: "Key art: dusk",
    note: "The lighthouse at dusk, the beam crossing the sky toward the sunset.",
  },
  { id: "at-4", act: "mark", ago: 3 * DAY + 22 * HOUR },
  { id: "roof", act: "pin", slug: "lighthouse", n: 1, point: [0.12, 6.0, 0.3], body: "The roof looks squat next to the lamp room. Can it be taller, with a little finial on top?" },
  {
    id: "boat",
    act: "note",
    slug: "key-art",
    n: 1,
    anchor: { kind: "image", name: "key-art.png", rect: [0.42, 0.7, 0.11, 0.17] },
    body: "The boat pulls the eye away from the lighthouse. Smaller, and further out?",
  },
  { id: "key-art-changes", act: "verdict", slug: "key-art", n: 1, value: "changes_requested", body: "The boat first, then it's close." },

  // day 3: the agents answer; the plan and the foghorn come
  { id: "at-5", act: "mark", ago: 3 * DAY },
  {
    id: "lighthouse-v2",
    act: "publish",
    agent: "claude-code",
    slug: "lighthouse",
    files: [["model", "exports/lighthouse.glb", () => lighthouse(2)]],
    note: "A taller roof with a finial, red bands on the tower, and a rowboat by the rock.",
  },
  { id: "roof-reply", act: "reply", agent: "claude-code", thread: "roof", body: "Made the roof 80 % taller and put an iron finial on it. Published v2.", fixedIn: 2 },
  {
    id: "key-art-v2",
    act: "publish",
    agent: "claude-code",
    slug: "key-art",
    files: [["image", "exports/key-art.png", () => png(seaSvg({ n: 2 }), 1920)]],
    note: "The boat smaller and out near the horizon, so the beam leads the eye.",
  },
  {
    id: "boat-reply",
    act: "reply",
    agent: "claude-code",
    thread: "boat",
    body: "Shrank the boat by 60 % and moved it out toward the horizon, under the beam. Published v2.",
    fixedIn: 2,
  },
  {
    id: "level-plan-v1",
    act: "publish",
    agent: "codex",
    slug: "level-plan",
    files: [["text", "docs/plan.md", PLAN[0]]],
    kind: "text",
    name: "Level plan: The North Light",
    note: "The first level, beat by beat.",
  },
  {
    id: "foghorn-v1",
    act: "publish",
    agent: "codex",
    slug: "foghorn",
    files: [["audio", "exports/foghorn.wav", (path) => foghorn(path, 1)]],
    kind: "audio",
    name: "Foghorn",
    note: "Two tones a fifth apart, with the sea under them.",
  },

  // day 4: the owner reads; the agents answer again
  { id: "at-6", act: "mark", ago: 2 * DAY },
  { id: "door", act: "pin", slug: "lighthouse", n: 2, point: [0, 1.12, 0.9], body: "The door is too wide for the tower. Narrow it so it reads as a door, not a garage." },
  {
    id: "windows",
    act: "note",
    slug: "key-art",
    n: 2,
    anchor: { kind: "image", name: "key-art.png", point: [0.7125, 0.52] },
    body: "The windows read as holes at dusk. Light them like the lamp?",
  },
  {
    id: "pacing",
    act: "note",
    slug: "level-plan",
    n: 1,
    anchor: { kind: "text", name: "plan.md", quote: QUOTE, start: BEAT + 3, end: BEAT + 3 + QUOTE.length },
    body: "This is a lot for the first night. Could the fog wait for a second night?",
  },
  { id: "foghorn-changes", act: "verdict", slug: "foghorn", n: 1, value: "changes_requested", body: "Too bright. It should feel lower and longer, more like a sigh." },
  { id: "at-7", act: "mark", ago: 36 * HOUR },
  {
    id: "level-plan-v2",
    act: "publish",
    agent: "codex",
    slug: "level-plan",
    files: [["text", "docs/plan.md", PLAN[1]]],
    note: "Says what the level teaches; the boats answer with light patterns.",
  },
  { id: "at-8", act: "mark", ago: 30 * HOUR },
  {
    id: "level-plan-v3",
    act: "publish",
    agent: "codex",
    slug: "level-plan",
    files: [["text", "docs/plan.md", PLAN[2]]],
    note: "Two nights: a clear one to learn the lamp, then the fog.",
  },
  {
    id: "pacing-reply",
    act: "reply",
    agent: "codex",
    thread: "pacing",
    body: "Split it over two nights: the first teaches the lamp, the fog comes on the second. Published v3.",
    fixedIn: 3,
  },
  { id: "at-9", act: "mark", ago: 26 * HOUR },
  { id: "level-plan-approved", act: "verdict", slug: "level-plan", n: 3, value: "approved" },
  // the sound made before a mark of its own, so the time it takes to make does not move the publish
  { id: "foghorn-v2-sound", act: "repo", files: { "exports/foghorn.wav": (path) => foghorn(path, 2) } },
  { id: "at-10", act: "mark", ago: 25 * HOUR },
  { id: "foghorn-v2", act: "publish", agent: "codex", slug: "foghorn", files: [["audio", "exports/foghorn.wav"]], note: "A tone lower, five seconds, a slower swell." },
  { id: "foghorn-purge", act: "request", agent: "codex", args: ["purge", "foghorn", "1", "--reason", "v2 replaces it"] },
  { id: "at-11", act: "mark", ago: 24 * HOUR },

  // day 5: the morning's work, the code review, the last notes
  { id: "at-12", act: "mark", ago: 6 * HOUR },
  {
    id: "lighthouse-v3",
    act: "publish",
    agent: "claude-code",
    slug: "lighthouse",
    files: [["model", "exports/lighthouse.glb", () => lighthouse(3)]],
    note: "A narrower door with a stone step.",
  },
  { id: "door-reply", act: "reply", agent: "claude-code", thread: "door", body: "Narrowed the door from 62 to 42 cm and gave it a stone step. Published v3.", fixedIn: 3 },
  {
    id: "key-art-v3",
    act: "publish",
    agent: "claude-code",
    slug: "key-art",
    files: [["image", "exports/key-art.png", () => png(seaSvg({ n: 3 }), 1920)]],
    note: "The tower's windows lit with the lamp's yellow.",
  },
  {
    id: "windows-reply",
    act: "reply",
    agent: "claude-code",
    thread: "windows",
    body: "Lit the three windows with the lamp's yellow, a little dimmer than the lamp. Published v3.",
    fixedIn: 3,
  },
  {
    id: "title-loop",
    act: "publish",
    agent: "claude-code",
    slug: "title-loop",
    files: [["video", "exports/title-loop.mp4", (path) => titleLoop(path, join(dirname(path), "work"))]],
    kind: "video",
    name: "Title screen loop",
    note: "Three seconds that loop: the beam sweeps, the stars twinkle.",
  },
  { id: "at-13", act: "mark", ago: 4 * HOUR },
  { id: "branch", act: "branch", name: "feat/beam-timing", from: "main", commits: BRANCH.map((commit, i) => ({ ...commit, ago: (4 - i * 0.5) * HOUR })) },
  { id: "code-open", act: "open", branch: "feat/beam-timing", title: "Beam timing", note: "The beam sweeps by the clock, not by frames, and dims in fog." },
  { id: "at-14", act: "mark", ago: 3 * HOUR },
  {
    id: "floor",
    act: "note",
    asset: "code-open",
    n: 1,
    anchor: { kind: "code", item: 0, file: "src/lighthouse/beam.ts", side: "new", line: FLOOR },
    body: "At full fog this leaves 15 %. Is that enough to find the harbour on the second night?",
  },
  { id: "at-15", act: "mark", ago: 2 * HOUR },
  { id: "rail", act: "pin", slug: "lighthouse", n: 3, point: [0.6, 4.8, 0.8], body: "The railing gets lost against the lamp. Thicker posts?" },
  { id: "at-16", act: "mark", ago: 1 * HOUR },
  { id: "title-loop-changes", act: "verdict", slug: "title-loop", n: 1, value: "changes_requested", body: "The beam sweeps too fast for a title screen. Half the speed?" },
  { id: "at-17", act: "mark", ago: 50 * MINUTE },
  {
    id: "floor-reply",
    act: "reply",
    agent: "claude-code",
    thread: "floor",
    body: "In fog 15 % reads as off. I'll raise the floor to 30 % and move it to config as beam.minThroughFog.",
  },
  { id: "at-18", act: "mark", ago: 35 * MINUTE },
  { id: "rail-reply", act: "reply", agent: "claude-code", thread: "rail", body: "Doubled the posts to 8 cm and darkened the rail. Coming in v4." },
];

// what an earlier step made, which this one needs
function earlier(told, step, id, what) {
  if (told[id] === undefined) throw new Error(`${step.id}: the ${what} "${id}" was not told`);
  return told[id];
}

// how each act is performed through a demo: (demo, step, told) → the step's result
const ACTS = {
  mark: (demo, s) => demo.at(s.ago),
  async repo(demo, s) {
    for (const [path, content] of Object.entries(s.files)) await demo.write(path, content);
    if (s.init) demo.inRepo("git", ["init", "-q", "-b", s.init]);
    if (s.commit) {
      demo.inRepo("git", ["add", ...Object.keys(s.files)]);
      demo.inRepo("git", ["commit", "-q", "-m", s.commit], s.ago);
    }
  },
  publish: (demo, s) => demo.publish(s.agent, s.slug, s.files, { kind: s.kind, name: s.name, note: s.note }),
  verdict: (demo, s) => demo.verdict(s.slug, s.n, s.value, s.body),
  pin: (demo, s) => demo.pin(s.slug, s.n, s.point, s.body),
  note: (demo, s, told) => demo.note(s.slug ?? earlier(told, s, s.asset, "asset").slug, s.n, s.anchor, s.body),
  reply: (demo, s, told) => demo.reply(s.agent, earlier(told, s, s.thread, "thread"), s.body, { fixedIn: s.fixedIn }),
  request: (demo, s) => demo.as(s.agent, "request", ...s.args),
  async branch(demo, s) {
    demo.inRepo("git", ["switch", "-q", "-c", s.name]);
    for (const commit of s.commits) {
      for (const [path, text] of Object.entries(commit.files)) await demo.write(path, text);
      demo.inRepo("git", ["add", ...Object.keys(commit.files)]);
      demo.inRepo("git", ["commit", "-q", "-m", commit.message], commit.ago);
    }
    demo.inRepo("git", ["switch", "-q", s.from]);
  },
  async open(demo, s) {
    await demo.spiffa(["open", s.branch, "--no-browser", "--title", s.title, "--note", s.note]);
    const [code] = await demo.owner("GET", "/api/assets?kind=code");
    return code;
  },
};

// The story's steps from `from` (inclusive, else the first) to `to` (exclusive, else to the end), told through `demo`.
// `told` keeps each step's result by its id: a thread, a version's number, the code review's asset, or true for a step
// that makes nothing to keep; a slice told later finds the earlier slices' results there. A step whose id is in
// `onCamera` runs onCamera[id](demo, step, told) instead, and what it answers is kept as the step's result.
export async function tell(demo, told = {}, { from, to, onCamera = {} } = {}) {
  const index = (id) => {
    const i = STORY.findIndex((s) => s.id === id);
    if (i < 0) throw new Error(`no step "${id}" in the story`);
    return i;
  };
  for (const id of Object.keys(onCamera)) index(id);
  const steps = STORY.slice(from === undefined ? 0 : index(from), to === undefined ? STORY.length : index(to));
  for (const step of steps) {
    const result = step.id in onCamera ? await onCamera[step.id](demo, step, told) : await ACTS[step.act](demo, step, told);
    told[step.id] = result ?? true;
  }
  return told;
}

// The objects of DEMOED at the commit `root` has checked out: a tree's id for a folder, a blob's for a file, "none" for
// a path not there. A picture or clip records them, so a later run can tell whether what it shows has changed since.
export function recorded(root) {
  return Object.fromEntries(
    DEMOED.map((path) => {
      const r = spawnSync("git", ["rev-parse", "--verify", "--quiet", `HEAD:${path}`], { cwd: root, encoding: "utf8" });
      return [path, r.status === 0 ? r.stdout.trim() : "none"];
    }),
  );
}
