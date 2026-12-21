// The website's demo clips, filmed from the lantern story (story.mjs) while it happens in a Spiffa of its own: an agent's
// commands run for real, and the owner's clicks are made on the page. The clips and their posters go to
// site/public/media/ with clips.json, which tells the site about them (site/lib/clips.mjs). None of that is in main: the
// clips are kept in the gh-pages branch only, where site/sync.mjs finds them again.
//
//   node tools/screenshots/film.mjs [--clip hero|code]... [--cut wide|narrow]... [--theme dark|light]... [--draft DIR]
//
// Two clips: `hero`, the review loop on a 3D model, and `code`, a code review. Each is filmed four ways from the same
// beats: in two cuts, wide, on a desktop's screen, and narrow, on a phone's, whose text can be read where the site is
// 390 px wide; and each cut in the page's dark and light themes.
//
// --clip, --cut, --theme
//                 film only these; the others in clips.json stay as they are
// --draft DIR     a quick look: 10 frames a second, drawn small, written to DIR, and clips.json left alone
//
// Run it in the checkout, after `npm ci` in page/ and `make derive`. It runs `make page` and builds spiffa itself, as the
// smoke tests do (page/tests/harness.mjs): each film gets a server of its own, with a temporary SPIFFA_HOME, on the ports
// 8194-8196, never the live server's. It is a maintainer's tool for Linux or WSL: the demo lives in a user namespace where
// the system allows one (demoRoot), and ffmpeg with libx264 and libwebp encodes the clips (reel.mjs). The 3D is drawn
// without a GPU, so a film takes about two minutes.
//
// A clip is told in steps, whose words are the website's, site/steps.json: they are buttons over the clip there, and
// nothing is drawn into the film but a pointer and the agent's window. A film keeps when each step starts, its cues, so the
// words can change without filming. A visitor goes to any step, so each starts on a picture that can be understood alone,
// and the first frame is the poster: the first step is told while a clip waits.
//
// An agent's command is shown as it was typed and ran, its files relative to the repository it ran in and without the --as
// that tells the demo's agents apart; its output is shown as printed, without the lines that say nothing to a viewer, and
// with the demo server's address written as the one a user's Spiffa has.
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { parseArgs } from "node:util";
import { launch, project, SPIFFA } from "../../page/tests/harness.mjs";
import { openReel } from "./reel.mjs";
import { CAM, DAY, demoRoot, HOUR, openDemo, recorded, STORY, tabsTop, tell } from "./story.mjs";

const PORT = 8194;
const MEDIA = join(SPIFFA, "site", "public", "media");
// the address of a user's own Spiffa, shown for the demo server's
const LOCAL = "http://127.0.0.1:7531";

// the screens the clips are filmed on: their size in CSS px, and the clip's width in pixels
const CUTS = {
  wide: { size: { width: 1440, height: 900 }, width: 1920 },
  narrow: { size: { width: 390, height: 720 }, width: 780, touch: true },
};
const THEMES = ["dark", "light"];
// whose window the commands are in: the agent the story tells them of, in the demo's project
const AGENT = { name: "Claude Code", place: "lantern" };

// the lines of a command's output a viewer can use: of `spiffa threads`, where the note is and its words
const KEEP = { threads: (line) => /^(### |- )/.test(line) };

const bodyOf = (id) => STORY.find((s) => s.id === id).body;

// ---- what the beats are filmed with

// The scene of one film: the demo, `told` of its story, the reel and its page, `narrow` on a phone's screen, and
//   open(path)            a page of the demo's project, off camera, in the film's theme
//   agent(fn, {seen})     what fn has an agent do, in the pane: each command, then, once `seen` holds (off camera),
//                         what it printed
//   click(target)         the pointer to target in half a second, then a click there
//   viewer(n, camera)     off camera: until version n's model is drawn, seen from `camera` when one is given
//   canvas()              where the model's canvas is, and the camera it is drawn from
//   thread(slug, body)    the owner's note with this text, once the server has it
function sceneOf({ demo, told, reel, narrow, theme }) {
  const { page } = reel;
  const shown = (text) => text.replaceAll(demo.base, LOCAL).replaceAll(`${demo.repo}/`, "");
  const quoted = (arg) => (/^[\w@%+=:,./-]+$/.test(arg) ? arg : `"${arg.replace(/["\\$`]/g, "\\$&")}"`);
  const scene = {
    demo, told, reel, page, narrow,
    // where the pane is, and how long a command and its answer stand, in seconds
    pane: { at: "right", command: 0.6, answer: 0.6 },

    async open(path) {
      await page.goto(`${demo.base}/p/lantern${path}`);
      await page.evaluate((t) => localStorage.setItem("heroui-theme", t), theme);
      await page.reload();
    },
    async agent(fn, { seen } = {}) {
      const { spiffa } = demo;
      const { pane } = scene;
      demo.spiffa = async (args) => {
        const typed = args.at(-2) === "--as" ? args.slice(0, -2) : args;
        reel.pane([`$ spiffa ${shown(typed.map(quoted).join(" "))}`], pane.at);
        await reel.hold(pane.command);
        // what happens now is not in the page's future, where a machine that films slowly would put it
        await reel.catchUp();
        const said = spiffa(args);
        if (seen) await reel.until(seen);
        const ahead = page.getByText(/^in \d+ (second|minute|hour)s?$/).first();
        if (await ahead.isVisible()) throw new Error(`the page tells a time to come: ${await ahead.textContent()}`);
        const keep = KEEP[args[0]] ?? (() => true);
        reel.pane(shown(said).split("\n").filter((line) => line.trim() && keep(line)));
        await reel.hold(pane.answer);
        return said;
      };
      try {
        return await fn();
      } finally {
        demo.spiffa = spiffa;
      }
    },
    async click(target) {
      await reel.moveTo(target, 0.5);
      await reel.catchUp();
      await reel.click();
    },
    async viewer(n, camera) {
      await reel.until(() => page.evaluate((v) => Number(window.spiffaViewer?.info().panels[0]?.version) === v, n));
      for (const move of camera ? [null, camera] : [null]) {
        await page.evaluate((to) => {
          window.filmed = "waiting";
          const done = to ? window.spiffaViewer.setCamera(to) : window.spiffaViewer.ready();
          done.then(() => (window.filmed = "drawn"), (e) => (window.filmed = String(e)));
        }, move);
        await reel.until(async () => {
          const state = await page.evaluate(() => window.filmed);
          if (state !== "waiting" && state !== "drawn") throw new Error(`the viewer: ${state}`);
          return state === "drawn";
        });
      }
    },
    async canvas() {
      const box = await page.locator('[data-panel="A"] canvas').first().boundingBox();
      return { box, camera: await page.evaluate(() => window.spiffaViewer.getView().camera) };
    },
    async thread(slug, body) {
      let found;
      await reel.until(async () => {
        found = (await demo.owner("GET", `/api/assets/${slug}/-/threads`)).find((t) => t.comments[0].body === body);
        return Boolean(found);
      });
      return found;
    },
  };
  return scene;
}

const visible = (locator) => () => locator.isVisible();
// how far down the page is scrolled when the element is `gap` px under the page's own bar
const pageTop = (locator, gap) => locator.evaluate((el, g) => el.getBoundingClientRect().top + window.scrollY - 56 - g, gap);
// the element around `locator` that scrolls in a direction ("Height" or "Width"), as a phone's toolbar and drawer do;
// the page itself when none does
const scroller = (locator, side) =>
  locator.evaluateHandle((el, s) => {
    const scrolls = (e) => e[`scroll${s}`] > e[`client${s}`] && /auto|scroll/.test(getComputedStyle(e)[s === "Width" ? "overflowX" : "overflowY"]);
    for (let e = el.parentElement; e; e = e.parentElement) if (scrolls(e)) return e;
    return document.scrollingElement;
  }, side);

// ---- the clips. Each has its limit, what is told before it (`before`), and its beats (`film`)

const CLIPS = {
  hero: {
    maxSeconds: 25,
    // a list with something in it: the first assets, and those of other agents, some hours old
    async before(demo, told) {
      await tell(demo, told, { to: "lighthouse-v1" });
      demo.at(1 * DAY);
      await tell(demo, told, { from: "key-art-v1", to: "at-4" });
      demo.at(5 * HOUR);
      await tell(demo, told, { from: "level-plan-v1", to: "at-6" });
    },
    async film(scene) {
      const { demo, told, reel, page, narrow, pane } = scene;
      const toolbar = page.getByRole("toolbar", { name: "3D viewer" });
      const composer = page.getByRole("region", { name: /^New note on / });

      await scene.open("/");
      const row = page.locator("tbody tr", { hasText: "Lighthouse" });
      await reel.until(visible(page.getByText("Foghorn")));

      // an agent publishes a model
      reel.step();
      Object.assign(pane, { command: 1.3, answer: 1.4 });
      await scene.agent(() => tell(demo, told, { from: "lighthouse-v1", to: "key-art-v1" }), {
        seen: () => row.evaluateAll((rows) => rows.some((r) => [...r.querySelectorAll("img")].some((i) => i.complete && i.naturalWidth > 0))),
      });
      reel.pane(null);
      await scene.click(row.getByRole("link", { name: "Lighthouse", exact: true }));

      // a note on the roof: the step starts with the model whole
      await scene.viewer(1);
      await page.evaluate((top) => window.scrollTo(0, top), await tabsTop(page));
      await scene.viewer(1, CAM);
      reel.step();
      await reel.hold(0.6);
      if (!narrow) {
        // a turn of the model, which shows that it is one
        const { box } = await scene.canvas();
        await reel.moveTo({ x: box.x + box.width * 0.62, y: box.y + box.height * 0.4 }, 0.4);
        await page.mouse.down();
        await reel.moveTo({ x: box.x + box.width * 0.75, y: box.y + box.height * 0.41 }, 0.6);
        await page.mouse.up();
      }
      const pin = toolbar.getByRole("button", { name: "Pin" });
      if (narrow) {
        // a phone's toolbar is swiped to its Pin
        const bar = await scroller(pin, "Width");
        const left = await pin.evaluate((el, e) => e.scrollLeft + el.getBoundingClientRect().left - e.getBoundingClientRect().left - 120, bar);
        await reel.scroll({ left }, { box: bar, seconds: 0.4 });
      }
      await scene.click(pin);
      await reel.until(() => page.evaluate(() => document.querySelector('[data-panel="A"]')?.getAttribute("data-hits") === "on"));
      const { box, camera } = await scene.canvas();
      const spot = project(camera, STORY.find((s) => s.id === "roof").point, box);
      await scene.click({ x: box.x + spot.x, y: box.y + spot.y });
      await reel.until(visible(composer.getByRole("img", { name: "The view as the pin was placed" })));
      await reel.type(composer.getByRole("textbox", { name: "Note" }), bodyOf("roof"), 50);
      await reel.hold(0.2);
      await scene.click(composer.getByRole("button", { name: "Send" }));
      told.roof = await scene.thread("lighthouse", bodyOf("roof"));
      const thread = page.locator(`article[data-thread="${told.roof.id}"]`);
      await reel.until(async () => !(await composer.isVisible()) && (await thread.isVisible()));
      await reel.hold(0.5);

      // the agent reads it, fixes it and answers, beside the model, whose pin stays in view
      reel.step();
      Object.assign(pane, { at: "left", command: 0.5, answer: 1.5 });
      await scene.agent(() => demo.as("claude-code", "threads", "lighthouse"));
      Object.assign(pane, { command: 0.7, answer: 0.6 });
      await scene.agent(() => tell(demo, told, { from: "lighthouse-v2", to: "roof-reply" }));
      pane.command = 1.0;
      const fixed = thread.getByText("Fixed in v2");
      await scene.agent(() => tell(demo, told, { from: "roof-reply", to: "key-art-v2" }), { seen: visible(fixed) });
      reel.pane(null);
      await scene.click(thread.getByRole("button", { expanded: false }).first());
      const answer = thread.getByText(bodyOf("roof-reply"));
      await reel.until(visible(answer));
      const around = await scroller(answer, "Height");
      const down = await answer.evaluate((el, e) => e.scrollTop + el.getBoundingClientRect().bottom + 20 - Math.min(innerHeight, e.getBoundingClientRect().bottom), around);
      if (down > (await around.evaluate((e) => e.scrollTop))) await reel.scroll({ top: down }, { box: around, seconds: 0.3 });
      await reel.hold(1.7);
      const drawer = page.getByRole("dialog");
      if (narrow) {
        // on a phone the thread is in a drawer over the page
        await scene.click(drawer.getByRole("button", { name: "Close" }));
        await reel.until(async () => !(await drawer.isVisible()));
        await reel.hold(0.3);
      }

      // the verdict: v2 right after v1, from the same camera and in the same place, so what changed is seen
      const v1 = await scene.canvas();
      await scene.click(page.getByRole("button", { name: "Show v2" }));
      await scene.viewer(2);
      // the banner that said v2 had come is gone: the page is scrolled to have the model's middle where it was
      const moved = (await scene.canvas()).box;
      const by = moved.y + moved.height / 2 - (v1.box.y + v1.box.height / 2);
      await page.evaluate((dy) => window.scrollBy(0, dy), by);
      const v2 = await scene.canvas();
      if (Math.abs(v2.box.y + v2.box.height / 2 - (v1.box.y + v1.box.height / 2)) > 2) throw new Error(`v2 is drawn ${by} px from where v1 was`);
      const { position, target } = v1.camera;
      const nearer = v2.box.height / v1.box.height;
      await scene.viewer(2, { ...v1.camera, position: position.map((v, i) => target[i] + (v - target[i]) * nearer) });
      reel.step();
      await reel.hold(2.6);
      await reel.scroll({ top: 0 }, { seconds: 0.4 });
      await scene.click(page.getByRole("button", { name: "Approve", exact: true }));
      await reel.until(visible(page.getByRole("button", { name: "Approved", exact: true })));
      await reel.hold(1.5);
    },
  },

  code: {
    maxSeconds: 40,
    before: (demo, told) => tell(demo, told, { to: "code-open" }),
    async film(scene) {
      const { demo, told, reel, page, narrow, pane } = scene;
      await scene.open("/");
      const row = page.locator("tbody tr", { hasText: "Beam timing" });
      await reel.until(visible(page.getByText("Title screen")));

      // an agent opens a review of its branch
      reel.step();
      Object.assign(pane, { command: 1.3, answer: 1.4 });
      await scene.agent(() => tell(demo, told, { from: "code-open", to: "at-14" }), { seen: visible(row) });
      reel.pane(null);
      await scene.click(row.getByRole("link", { name: "Beam timing", exact: true }));
      const line = page.locator("tr[data-anchor]", { hasText: "Math.max(0.15" });
      await reel.until(() => line.count().then(Boolean));
      await reel.hold(1.2);
      await reel.scroll({ top: await pageTop(line, narrow ? 220 : 330) }, { seconds: 0.8 });

      // a comment on a line of it
      reel.step();
      await reel.hold(0.6);
      await reel.moveTo(line.locator("td.code"));
      await scene.click(page.locator("button.add-comment"));
      const box = page.getByRole("textbox", { name: /^Comment on new line/ });
      await reel.until(visible(box));
      await reel.type(box, bodyOf("floor"), 45);
      await reel.hold(0.2);
      await scene.click(page.getByRole("button", { name: "Comment", exact: true }).first());
      told.floor = await scene.thread(told["code-open"].slug, bodyOf("floor"));
      const thread = page.locator(`article[data-thread="${told.floor.id}"]`);
      await reel.until(visible(thread));
      await reel.hold(0.8);

      // the agent answers it
      reel.step();
      Object.assign(pane, { command: 0.6, answer: 1.0 });
      await scene.agent(() => demo.as("claude-code", "threads", told["code-open"].slug));
      pane.command = 1.0;
      await scene.agent(() => tell(demo, told, { from: "floor-reply", to: "at-18" }), { seen: visible(thread.getByText(bodyOf("floor-reply"))) });
      reel.pane(null);
      reel.pointer(false);
      await reel.hold(2.2);
    },
  },
};

// ---- the run

const choice = { type: "string", multiple: true };
const { values: opts } = parseArgs({ options: { clip: choice, cut: choice, theme: choice, draft: { type: "string" } } });
for (const [given, known] of [[opts.clip, Object.keys(CLIPS)], [opts.cut, Object.keys(CUTS)], [opts.theme, THEMES]])
  for (const name of given ?? []) if (!known.includes(name)) throw new Error(`there is no ${name}, only ${known.join(", ")}`);
// in the namespace, before anything else
demoRoot();

const out = opts.draft ? resolve(opts.draft) : MEDIA;
mkdirSync(out, { recursive: true });

// a film's name: hero, hero-light, hero-narrow, hero-narrow-light
const nameOf = (clip, cut, theme) => [clip, cut !== "wide" && cut, theme !== "dark" && theme].filter(Boolean).join("-");

// one film of a clip, in a demo of its own → its entry for clips.json
async function film(name, cut, theme) {
  const clip = CLIPS[name];
  const { size, width, touch } = CUTS[cut];
  const file = nameOf(name, cut, theme);
  const from = recorded(SPIFFA);
  const browser = await launch();
  let demo;
  let failed = true;
  try {
    demo = await openDemo({ name: "film", port: PORT, browser });
    const told = {};
    await clip.before(demo, told);
    await demo.backdate();
    demo.filming = true;
    const look = opts.draft ? { fps: 10, scale: touch ? 1.5 : 1, width: touch ? 585 : 1440 } : { scale: width / size.width, width };
    const reel = await openReel(browser, { name: file, size, touch, light: theme === "light", agent: AGENT, ...look });
    reel.page.on("pageerror", (e) => demo.problems.push(e.message));
    await clip.film(sceneOf({ demo, told, reel, narrow: cut === "narrow", theme })).catch(async (e) => {
      // a draft shows the film as far as it came
      if (opts.draft) await reel.finish(join(out, `${file}-failed.mp4`), { maxBytes: Infinity, maxSeconds: Infinity }).catch(() => {});
      throw e;
    });
    const { crf, ...made } = await reel.finish(join(out, `${file}.mp4`), { maxBytes: 3e6, maxSeconds: opts.draft ? 60 : clip.maxSeconds, poster: 0 });
    console.log(`${file}: ${made.seconds} s, ${made.bytes} bytes, CRF ${crf}`);
    if (demo.problems.length) console.log(`# the console said:\n${demo.problems.map((p) => `#   ${p}`).join("\n")}`);
    failed = false;
    const { seconds, bytes, width: w, height, cues, lines } = made;
    return { name: file, clip: name, cut, theme, file: `${file}.mp4`, poster: `${file}.webp`, seconds, bytes, width: w, height, recorded: from, cues, lines };
  } finally {
    await browser.close();
    await demo?.close(failed);
  }
}

// clips.json with this entry in it, in the order of CLIPS, CUTS and THEMES; written after each film, so a run that fails
// later keeps the films it has. Each clip says what it was recorded from, and the file's own `recorded`, which make site-status
// reads, is what the oldest of them was.
function keep(entry) {
  const listing = join(MEDIA, "clips.json");
  const before = existsSync(listing) ? JSON.parse(readFileSync(listing, "utf8")).clips : [];
  const order = Object.keys(CLIPS).flatMap((name) => Object.keys(CUTS).flatMap((cut) => THEMES.map((theme) => nameOf(name, cut, theme))));
  const clips = [...before.filter((c) => c.name !== entry.name && order.includes(c.name)), entry].sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name));
  const older = clips.find((c) => JSON.stringify(c.recorded) !== JSON.stringify(entry.recorded));
  writeFileSync(listing, `${JSON.stringify({ recorded: (older ?? entry).recorded, clips }, null, 2)}\n`);
}

for (const name of opts.clip ?? Object.keys(CLIPS))
  for (const cut of opts.cut ?? Object.keys(CUTS))
    for (const theme of opts.theme ?? THEMES) {
      const entry = await film(name, cut, theme);
      if (!opts.draft) keep(entry);
    }
