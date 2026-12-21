// The README's screenshots, taken again after a change to the page: a Spiffa of its own with made-up demo content, and
// the four pictures docs/img/assets.webp, model.webp, conversation.webp and code.webp, each also as *-light.webp, and the
// same four on a phone's screen, *-phone.webp and *-phone-light.webp, which a README or the website read on a phone shows
// instead. Each is taken in a viewport of its own (1040 to 1280 CSS px wide, a phone's 390, at device scale 2), cut at the
// end of what it shows, so it stays readable where it is shown; the page's clock stands at the story's end, so dark and
// light read alike.
//
//   node tools/screenshots/shoot.mjs [--png DIR] [--dark-only] [--hold]
//
// Run it in the checkout, after `npm ci` in page/ and `make derive`; it runs `make page` and builds spiffa itself, as
// the smoke tests do (page/tests/harness.mjs): the server gets a temporary SPIFFA_HOME and the ports 8190-8192, never
// the live server's, and nothing of yours is read: no ~/.spiffa, no repository but the demo's. It is a maintainer's tool
// for Linux or WSL: the demo lives in a user namespace where the system allows one, and ffmpeg makes its video and sound.
//
// The demo is the lantern story (story.mjs), told whole, its times then moved onto the story's five days.
//
// A picture is written only when it changed: when more than 0.1 % of its pixels differ by more than 8 in a channel from
// the picture there, both decoded from WebP. From run to run the browser's drawing varies by a few pixels, and so does
// the branch's commit id (its commits are dated from the run's clock). A run that changes no picture leaves docs/img as
// it was, so a change there means the page's look did change. The file docs/img/manifest.json records what the
// pictures were taken from (story.mjs's recorded()); it is written with any changed picture, or when it is missing.
//
// --png DIR      keep the full-size PNGs in DIR, to be looked at
// --dark-only    leave the light theme's pictures out
// --hold         keep the server running after the pictures, until Ctrl-C, to look around (its address is printed)
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { parseArgs } from "node:util";
import { CHROMIUM, playwright, sharp, sleep, SPIFFA } from "../../page/tests/harness.mjs";
import { CAM, camParam, demoRoot, openDemo, recorded, STORY, tell, toTabs } from "./story.mjs";

const { values: opts } = parseArgs({ options: { png: { type: "string" }, "dark-only": { type: "boolean" }, hold: { type: "boolean" } } });
// in the namespace, before anything else
demoRoot();

const PORT = 8190;
const IMG = join(SPIFFA, "docs", "img");
// a picture changed: more than this share of its pixels moved by more than MOVED in a channel
const CHANGED = 0.001;
const MOVED = 8;

const write = (path, data) => {
  mkdirSync(dirname(path), { recursive: true });
  writeFileSync(path, data);
  return path;
};

// The share of a picture's pixels that moved by more than MOVED in a channel between the WebP at `path` and the WebP
// `webp`, both decoded: 1 when there is none at `path` or its size differs.
async function moved(path, webp) {
  if (!existsSync(path)) return 1;
  const [a, b] = await Promise.all([readFileSync(path), webp].map((bytes) => sharp(bytes).ensureAlpha().raw().toBuffer({ resolveWithObject: true })));
  if (a.info.width !== b.info.width || a.info.height !== b.info.height) return 1;
  let n = 0;
  for (let i = 0; i < a.data.length; i += 4) {
    for (let c = i; c < i + 4; c++) {
      if (Math.abs(a.data[c] - b.data[c]) > MOVED) {
        n++;
        break;
      }
    }
  }
  return n / (a.info.width * a.info.height);
}

let browser;
let demo;
let page;
let phone;

try {
  // the harness's browser (WebGL2 on SwiftShader), which leaves Ctrl-C to this script while --hold waits
  browser = await playwright().chromium.launch({
    executablePath: CHROMIUM,
    headless: true,
    handleSIGINT: false,
    args: ["--use-gl=angle", "--use-angle=swiftshader", "--enable-unsafe-swiftshader"],
  });
  demo = await openDemo({ name: "shots", port: PORT, browser });
  // the pictures' tab, and the phone's
  page = await demo.tab({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
  phone = await demo.tab({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true });

  // ---- the story, five days of it, its times then moved onto the story's clock

  const told = await tell(demo);
  const end = await demo.backdate();
  const { rail, boat: boatNote, windows, floor } = told;
  const code = told["code-open"];
  const boatReply = STORY.find((s) => s.id === "boat-reply").body;
  const BASE = demo.base;

  // ---- the pictures

  const handle = await demo.server.handle(demo.repo);
  // the page's clock stopped at the story's end, so a time reads the same in every picture and in both themes (timers
  // still run, so the viewer keeps drawing)
  for (const tab of [page, phone]) await tab.clock.setFixedTime(end);
  const pictures = [];
  // The picture `name` in the tab `page`: the page at `path` in a viewport `size` (CSS px; each picture its own, so the page fills it
  // rather than a wide screen's margins), once `ready` has it drawn and scrolled; `ready` may resize the viewport, and
  // answers how much of the viewport's height to keep, else all of it.
  const take = async (page, theme, name, path, size, ready) => {
    await page.setViewportSize(size);
    // the theme, and no tab remembered from the page before (an asset page opens the tab chosen last in the session)
    await page.goto(BASE + path);
    await page.evaluate((t) => {
      localStorage.setItem("heroui-theme", t);
      sessionStorage.clear();
    }, theme);
    await page.reload();
    const keep = await ready();
    const { width, height } = page.viewportSize();
    if (page !== phone) await page.mouse.move(width - 2, height - 2);
    // the theme's colours ease in, toasts go
    await sleep(800);
    const file = `${name}${theme === "light" ? "-light" : ""}`;
    const shot = await page.screenshot({ clip: { x: 0, y: 0, width, height: Math.min(height, Math.ceil(keep ?? height)) } });
    if (opts.png) write(join(opts.png, `${file}.png`), shot);
    pictures.push([file, shot]);
  };

  // every picture loaded, and the page's height steady for 600 ms (a note's crop comes in after its thread)
  const loaded = (page) => page.waitForFunction(() => [...document.images].every((i) => i.complete && i.naturalWidth > 0), null, { timeout: 30_000 });
  const settled = async (page) => {
    await loaded(page);
    await page.evaluate(
      () =>
        new Promise((resolve) => {
          let last = -1;
          let same = 0;
          const tick = () => {
            const h = document.documentElement.scrollHeight;
            same = h === last ? same + 1 : 0;
            last = h;
            if (same >= 4) resolve();
            else setTimeout(tick, 150);
          };
          tick();
        }),
    );
    await loaded(page);
  };
  // the lowest bottom of what `selector` finds, in the viewport, plus a margin
  const bottomOf = (page, selector, margin = 24) =>
    page.evaluate(([sel, m]) => Math.max(...[...document.querySelectorAll(sel)].map((el) => el.getBoundingClientRect().bottom)) + m, [selector, margin]);
  // `scroll` places the page; then the viewport grows, if it must, to `bottom()`, and the page is placed again
  const fit = async (page, scroll, bottom) => {
    await scroll();
    const want = Math.ceil(await bottom());
    const size = page.viewportSize();
    if (want > size.height) {
      await page.setViewportSize({ ...size, height: want });
      await settled(page);
      await scroll();
      return bottom();
    }
    return want;
  };
  // the element `selector` finds just under the sticky top bar
  const under = (page, selector, gap) =>
    page.evaluate(
      ([sel, g]) => {
        const el = document.querySelector(sel);
        const bar = document.querySelector("header")?.getBoundingClientRect().height ?? 56;
        window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - bar - g);
      },
      [selector, gap],
    );

  for (const theme of opts["dark-only"] ? ["dark"] : ["dark", "light"]) {
    // the asset list: every asset, thumbnails of each kind, down to the table's end
    await take(page, theme, "assets", `/p/${handle}/?tab=all`, { width: 1040, height: 900 }, async () => {
      await page.locator("tbody tr").nth(7).waitFor();
      await settled(page);
      return bottomOf(page, "table", 32);
    });

    // The lighthouse in the 3D viewer under its heading (the version picker, Approve, the agent's note), the railing
    // note's pin (the one open pin on v3) open with its thread. The viewer's height follows the viewport's, so it is
    // fixed first; then the viewport grows to hold the page from its top to the canvas and the thread.
    await take(page, theme, "model", `/p/${handle}/a/lighthouse/v/3?cam=${camParam}`, { width: 1280, height: 900 }, async () => {
      await page.waitForFunction(() => window.spiffaViewer, null, { timeout: 60_000 });
      await page.evaluate(() => window.spiffaViewer.ready());
      await toTabs(page);
      const pin = page.locator('[data-panel="A"] [data-pin]').first();
      await pin.click();
      const thread = page.getByRole("complementary", { name: "Details" }).locator(`[data-thread="${rail.id}"]`);
      await thread.waitFor();
      await settled(page);
      // the viewer as tall as the thread's column beside it (600 to 800 px), its camera drawn back as it grows past
      // 640 px, so the model keeps its margins in the taller box
      const box = page.locator('[role="application"][aria-label^="3D view"]');
      const height = await box.evaluate((el, id) => {
        const column = document.querySelector(`aside[aria-label="Details"] [data-thread="${id}"]`);
        const h = Math.round(Math.min(800, Math.max(600, column.getBoundingClientRect().bottom - el.getBoundingClientRect().top)));
        el.style.height = `${h}px`;
        return h;
      }, rail.id);
      const k = Math.max(1, height / 640);
      const back = { ...CAM, position: CAM.position.map((v, i) => CAM.target[i] + (v - CAM.target[i]) * k) };
      await page.evaluate((camera) => window.spiffaViewer.setCamera(camera), back);
      await page.evaluate(() => window.spiffaViewer.ready());
      await settled(page);
      const keep = await fit(
        page,
        () => page.evaluate(() => window.scrollTo(0, 0)),
        () => bottomOf(page, `[role="application"][aria-label^="3D view"], aside[aria-label="Details"] [data-thread="${rail.id}"]`, 8),
      );
      await page.evaluate(() => window.spiffaViewer.ready());
      return keep;
    });

    // The key art's conversation on v1: the verdict (changes requested), then the notes, the boat note open with its
    // crop, the agent's answer and Fixed in v2, the windows note under it.
    await take(page, theme, "conversation", `/p/${handle}/a/key-art/v/1`, { width: 1200, height: 960 }, async () => {
      await page.getByRole("tab", { name: /^Conversation/ }).click();
      await page.getByText(boatNote.comments[0].body).first().click();
      const thread = page.locator(`article[data-thread="${boatNote.id}"]`);
      await thread.getByText(boatReply).waitFor();
      await thread.locator("img").first().waitFor();
      await settled(page);
      return fit(
        page,
        () => under(page, "#history-title", 20),
        () => bottomOf(page, `article[data-thread="${windows.id}"]`, 16),
      );
    });

    // The code review's Files changed under its tabs: config.ts marked Viewed (folded), beam.ts with the line comment
    // and its answer, down to beam.ts's end.
    await take(page, theme, "code", `/p/${handle}/a/${code.slug}/v/1`, { width: 1200, height: 900 }, async () => {
      const thread = page.locator(`article[data-thread="${floor.id}"]`);
      await thread.waitFor();
      // the Viewed marks are the browser's (localStorage): the light picture finds it marked already
      const config = page.locator('article[id^="file-"]', { has: page.locator("h2", { hasText: "config.ts" }) });
      if (!(await config.getByRole("checkbox").isChecked())) await config.getByText("Viewed", { exact: true }).click();
      await config.locator('[id$="-body"][hidden]').waitFor({ state: "attached" });
      await settled(page);
      return fit(
        page,
        () => toTabs(page),
        () => thread.evaluate((el) => el.closest('article[id^="file-"]').getBoundingClientRect().bottom + 12),
      );
    });

    // ---- on a phone

    // the asset list's first rows
    await take(phone, theme, "assets-phone", `/p/${handle}/?tab=all`, { width: 390, height: 844 }, async () => {
      await phone.locator("tbody tr").nth(7).waitFor();
      await settled(phone);
      return phone.locator("tbody tr").nth(4).evaluate((el) => Math.floor(el.getBoundingClientRect().bottom));
    });

    // the lighthouse in the 3D viewer with the railing note's pin, the note in the list under it; from a little further
    // off than on a desktop, as the canvas is narrow
    const far = [...CAM.position.map((v, i) => CAM.target[i] + (v - CAM.target[i]) * 1.2), ...CAM.target, CAM.fov].map((v) => v.toFixed(3)).join(",");
    await take(phone, theme, "model-phone", `/p/${handle}/a/lighthouse/v/3?cam=${far}`, { width: 390, height: 844 }, async () => {
      await phone.waitForFunction(() => window.spiffaViewer, null, { timeout: 60_000 });
      await phone.evaluate(() => window.spiffaViewer.ready());
      await settled(phone);
      const note = phone.getByText("The railing gets lost").first();
      await note.waitFor();
      const keep = await fit(
        phone,
        () => toTabs(phone),
        () => note.evaluate((el) => el.closest('[data-slot="card"]').getBoundingClientRect().bottom + 12),
      );
      await phone.evaluate(() => window.spiffaViewer.ready());
      return keep;
    });

    // the key art's boat note with its crop, the agent's answer and Fixed in v2
    await take(phone, theme, "conversation-phone", `/p/${handle}/a/key-art/v/1`, { width: 390, height: 844 }, async () => {
      await phone.getByRole("tab", { name: /^Conversation/ }).click();
      await phone.getByText(boatNote.comments[0].body).first().click();
      const thread = `article[data-thread="${boatNote.id}"]`;
      await phone.locator(thread).getByText(boatReply).waitFor();
      await phone.locator(`${thread} img`).first().waitFor();
      await settled(phone);
      return fit(
        phone,
        () => under(phone, thread, 16),
        () => bottomOf(phone, thread, 16),
      );
    });

    // the code review's line comment under its line, with the agent's answer
    await take(phone, theme, "code-phone", `/p/${handle}/a/${code.slug}/v/1`, { width: 390, height: 844 }, async () => {
      const thread = `article[data-thread="${floor.id}"]`;
      await phone.locator(thread).waitFor();
      await settled(phone);
      return fit(
        phone,
        () => under(phone, thread, 261),
        () => bottomOf(phone, thread, 24),
      );
    });
  }

  // WebP, under 400 KB each, written where the picture changed
  mkdirSync(IMG, { recursive: true });
  let changed = false;
  for (const [file, shot] of pictures) {
    let quality = 85;
    let webp = await sharp(shot).webp({ quality }).toBuffer();
    while (webp.length > 400 * 1024 && quality > 60) {
      quality -= 5;
      webp = await sharp(shot).webp({ quality }).toBuffer();
    }
    const path = join(IMG, `${file}.webp`);
    const share = await moved(path, webp);
    const percent = `${(share * 100).toFixed(3)} % of its pixels`;
    if (share <= CHANGED) {
      console.log(`docs/img/${file}.webp  unchanged: ${percent} moved`);
      continue;
    }
    writeFileSync(path, webp);
    changed = true;
    console.log(`docs/img/${file}.webp  ${Math.round(webp.length / 1024)} KB, quality ${quality}${share < 1 ? `: ${percent} changed` : ""}`);
  }
  const manifest = join(IMG, "manifest.json");
  if (changed || !existsSync(manifest)) {
    writeFileSync(manifest, `${JSON.stringify({ recorded: recorded(SPIFFA) }, null, 2)}\n`);
    console.log("docs/img/manifest.json  what the pictures were taken from");
  }
  if (demo.problems.length) console.log(`# the console said:\n${demo.problems.map((p) => `#   ${p}`).join("\n")}`);

  if (opts.hold) {
    console.log(`# holding the server at ${BASE}/p/${handle}/ (Ctrl-C ends it)`);
    await new Promise((resolve) => {
      process.once("SIGINT", resolve);
      process.once("SIGTERM", resolve);
    });
  }
} catch (e) {
  console.error(e);
  process.exitCode = 1;
  // what the page showed when it failed
  if (opts.png) {
    await page?.screenshot({ path: join(opts.png, "failed.png") }).catch(() => {});
    await demo?.seeding?.screenshot({ path: join(opts.png, "failed-seeding.png") }).catch(() => {});
  }
} finally {
  await browser?.close();
  await demo?.close(process.exitCode);
}
