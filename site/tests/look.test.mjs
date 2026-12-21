// The site's look in a browser: Spiffa's fonts, links readable in both themes, the logo that follows the theme toggle,
// the og image, and how the demo clips play (when this checkout holds them, site/public/media/). It builds the site
// (make site), serves it (lib/serve.mjs) and reads it in the headless shell the smoke tests use (page/tests/harness.mjs).
//   node --test site/tests/look.test.mjs        (in the checkout, after make site-deps and make derive)
import assert from "node:assert/strict";
import { existsSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { after, before, test } from "node:test";
import sharp from "sharp";
import { launch } from "../../page/tests/harness.mjs";
import { serve } from "../lib/serve.mjs";
import { ROOT, SITE, lockSite, makeSite } from "./site.mjs";

const CLIPS = !existsSync(join(SITE, "public", "media", "clips.json")) && "no clips recorded in this checkout";

let release, server, browser;
before(async () => {
  release = await lockSite();
  const r = makeSite();
  assert.equal(r.status, 0, `make site failed:\n${r.stdout}\n${r.stderr}`);
  server = await serve();
  browser = await launch();
});
after(async () => {
  await browser?.close();
  await server?.stop();
  release?.();
});

// open(path, theme) → a page at the site's path, in the theme Starlight's toggle stores, when one is given
async function open(path = "/", theme) {
  const page = await browser.newPage();
  await page.goto(`${server.base}${path}`);
  if (theme) {
    await page.evaluate((t) => localStorage.setItem("starlight-theme", t), theme);
    await page.reload();
  }
  return page;
}
// css(selector, property, path) → the computed value of a property of the first element selector finds at path
async function css(selector, property, path = "/") {
  const page = await open(path);
  try {
    return await page.$eval(selector, (el, p) => getComputedStyle(el)[p], property);
  } finally {
    await page.close();
  }
}
// linkContrast(theme) → the WCAG contrast ratio of a content link's colour against the background behind it
async function linkContrast(theme) {
  const page = await open("/commands/", theme);
  try {
    assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), theme);
    return await page.$eval(".sl-markdown-content p a", (a) => {
      // any CSS colour as [r, g, b, alpha], 0-255, through a canvas
      const rgba = (color) => {
        const ctx = Object.assign(document.createElement("canvas"), { width: 1, height: 1 }).getContext("2d");
        ctx.fillStyle = color;
        ctx.fillRect(0, 0, 1, 1);
        return [...ctx.getImageData(0, 0, 1, 1).data];
      };
      let el = a.parentElement;
      while (el && rgba(getComputedStyle(el).backgroundColor)[3] === 0) el = el.parentElement;
      const luminance = (color) => {
        const [r, g, b] = rgba(color).slice(0, 3).map((v) => {
          const c = v / 255;
          return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r + 0.7152 * g + 0.0722 * b;
      };
      const [fg, bg] = [luminance(getComputedStyle(a).color), luminance(el ? getComputedStyle(el).backgroundColor : "white")];
      return (Math.max(fg, bg) + 0.05) / (Math.min(fg, bg) + 0.05);
    });
  } finally {
    await page.close();
  }
}

test("Spiffa's fonts", async () => {
  assert.match(await css("body", "fontFamily"), /^"?Inter Variable/);
  assert.match(await css("pre code", "fontFamily", "/commands/"), /^"?Geist Mono Variable/);
});
for (const theme of ["dark", "light"]) test(`links readable in ${theme}`, async () =>
  assert.ok((await linkContrast(theme)) >= 4.5));
test("the theme toggle is the review page's: three buttons, the chosen one pressed, kept for the next page", async () => {
  const page = await open("/", "light");
  const group = page.getByRole("group", { name: "Theme" }).first();
  const pressed = () => group.getByRole("button").evaluateAll((bs) => bs.map((b) => `${b.getAttribute("aria-label")} ${b.getAttribute("aria-pressed")}`));
  assert.deepEqual(await pressed(), ["Dark false", "Light true", "System false"]);
  await group.getByRole("button", { name: "Dark" }).focus();
  await page.keyboard.press("Enter");
  assert.equal(await page.evaluate(() => document.documentElement.dataset.theme), "dark");
  await page.emulateMedia({ colorScheme: "light" });
  await group.getByRole("button", { name: "System" }).click();
  assert.equal(await page.evaluate(() => [document.documentElement.dataset.theme, localStorage.getItem("starlight-theme")].join()), "light,");
  await page.goto(`${server.base}/commands/`);
  assert.deepEqual(await pressed(), ["Dark false", "Light false", "System true"]);
  await page.close();
});
test("the landing leads to the docs: a Docs button beside Install, and Docs in the header", async () => {
  const page = await open("/");
  assert.deepEqual(await page.locator(".hero .actions a").allTextContents().then((t) => t.map((x) => x.trim())), ["Install", "Docs", "GitHub"]);
  for (const docs of [page.locator(".hero .actions a", { hasText: "Docs" }), page.locator("header .docs-link")]) assert.match(await docs.getAttribute("href"), /\/guide\/what-is-spiffa\/$/);
  await page.close();
});
test("the logo follows the toggle", async () => {
  for (const theme of ["dark", "light"]) {
    const page = await open("/", theme);
    const shown = await page.$$eval("header .site-title img", (imgs) => imgs.filter((img) => img.checkVisibility()).map((img) => img.getAttribute("src")));
    await page.close();
    assert.equal(shown.length, 1, `${theme}: ${shown}`);
    assert.match(shown[0], new RegExp(`/logo-${theme}(\\.[\\w-]+)?\\.svg$`), theme);
  }
});
test("the og image", async () => {
  const og = join(ROOT, "site/public/og.png");
  const m = await sharp(og).metadata();
  assert.equal(m.width, 1200);
  assert.equal(m.height, 630);
  assert.ok(statSync(og).size <= 300_000);
});

// ---- the demo clips, on the landing unless `path` says otherwise. clips() opens a page and gives what a visitor does and
// sees there: read() is the clip's state, the step it tells, its button's name, and each film in sight with its moment and
// its place in the page; asked() the films and posters the page loaded.
async function clips(options, { theme = "dark", path = "/", nth = 0 } = {}) {
  const context = await browser.newContext(options);
  await context.addInitScript((t) => localStorage.getItem("starlight-theme") ?? localStorage.setItem("starlight-theme", t), theme);
  const page = await context.newPage();
  const asked = new Set();
  page.on("request", (q) => /\/media\/[\w-]+\.(mp4|webp)$/.test(q.url()) && asked.add(q.url().split("/").at(-1)));
  await page.goto(`${server.base}${path}`);
  const clip = page.locator(".clip").nth(nth);
  const read = () =>
    clip.evaluate((el) => {
      const told = [...el.querySelectorAll(".told > span")].filter((span) => span.checkVisibility({ visibilityProperty: true }));
      const current = [...el.querySelectorAll("[aria-current]")];
      const films = [...el.querySelectorAll(".films video")].filter((v) => v.checkVisibility({ opacityProperty: true }));
      return {
        state: el.dataset.state,
        button: el.querySelector(".toggle").getAttribute("aria-label"),
        current: current.map((b) => `${b.getAttribute("aria-current")} ${b.querySelector(".num").textContent}`).join(),
        step: [...el.querySelectorAll(".steps button")].indexOf(current[0]) + 1,
        told: told.map((span) => span.textContent).join(),
        film: films.map((v) => v.dataset.src.split("/").at(-1)).join(),
        paused: films.every((v) => v.paused),
        time: films[0]?.currentTime,
        starts: films[0]?.dataset.starts.split(",").map(Number),
        seconds: films[0]?.duration,
      };
    });
  // waits until what read() gives passes `what`, for at most 10 s
  const until = async (what, passes) => {
    for (let tries = 0; ; tries++) {
      const now = await read();
      if (passes(now)) return now;
      assert.ok(tries < 100, `${what}: ${JSON.stringify(now)}`);
      await page.waitForTimeout(100);
    }
  };
  return {
    page, clip, read, until,
    plays: (film, time = 0) => until(`${film} does not play`, (now) => now.film === film && !now.paused && now.time > time),
    step: (n) => clip.locator(".steps button").nth(n - 1),
    toggle: clip.locator(".toggle"),
    // the film set to a moment, as time passing would
    skipTo: (time) => clip.locator("video:visible").evaluate((v, t) => void (v.currentTime = t), time),
    theme: (name) => page.getByRole("group", { name: "Theme" }).getByRole("button", { name: name === "dark" ? "Dark" : "Light" }).first().click(),
    asked: () => [...asked].sort(),
    close: () => context.close(),
  };
}
const DESKTOP = { viewport: { width: 1440, height: 900 } };
const PHONE = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };
// whether a moment is in a step's beginning, as a press puts it
const begins = (now, step) => now.time >= now.starts[step - 1] && now.time < now.starts[step - 1] + 1;

test("the hero plays by itself, and loads the one film it shows", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP);
  const now = await c.plays("hero.mp4");
  assert.deepEqual([now.state, now.button, now.current], ["playing", "Pause", "step 1"]);
  assert.deepEqual(c.asked(), ["hero.mp4", "hero.webp"]);
  await c.close();
});
test("a step that is pressed is told from its start, and the film plays on", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP);
  await c.plays("hero.mp4");
  for (const n of [3, 2, 4, 1]) {
    await c.step(n).click();
    const now = await c.read();
    assert.ok(begins(now, n) && now.current === `step ${n}`, JSON.stringify(now));
    await c.plays("hero.mp4", now.starts[n - 1] + 0.2);
  }
  await c.close();
});
test("the chosen step follows the film, also after it starts over", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP);
  const { starts, seconds } = await c.plays("hero.mp4");
  for (const [time, before, after] of [[starts[1] - 0.4, 1, 2], [starts[3] - 0.4, 3, 4], [seconds - 0.4, 4, 1]]) {
    await c.skipTo(time);
    await c.until(`step ${before} is not told`, (now) => now.step === before);
    await c.until(`step ${after} does not follow`, (now) => now.step === after && !now.paused);
  }
  await c.close();
});
test("pause and play, by the button and on the film", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP);
  await c.plays("hero.mp4", 0.3);
  for (const press of [() => c.toggle.click(), () => c.clip.locator(".films").click()]) {
    await press();
    const still = await c.until("it does not pause", (now) => now.paused);
    assert.deepEqual([still.state, still.button], ["paused", "Play"]);
    await c.page.waitForTimeout(300);
    assert.equal((await c.read()).time, still.time);
    await press();
    await c.plays("hero.mp4", still.time);
    assert.equal((await c.read()).button, "Pause");
  }
  // a step pressed while it stands plays on from there
  await c.toggle.click();
  await c.step(4).click();
  await c.until("the step does not play", (now) => now.step === 4 && !now.paused && now.state === "playing");
  await c.close();
});
test("the keyboard reaches every button, each with its name and a ring", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP);
  const { steps } = JSON.parse(readFileSync(join(SITE, "steps.json"), "utf8")).hero;
  const group = c.page.getByRole("group", { name: "The review loop, step by step" });
  for (const [i, text] of steps.entries()) assert.equal(await group.getByRole("button", { name: new RegExp(`^Step\\s${i + 1}\\s?: ${text}$`) }).count(), 1, text);
  await c.toggle.focus();
  for (const n of [1, 2, 3]) {
    await c.page.keyboard.press("Tab");
    assert.equal(await c.step(n).evaluate((b) => b === document.activeElement), true, `Tab does not reach step ${n}`);
  }
  assert.deepEqual(await c.step(3).evaluate((b) => [getComputedStyle(b).outlineStyle, getComputedStyle(b).outlineWidth]), ["solid", "2px"]);
  await c.page.keyboard.press("Enter");
  assert.ok(begins(await c.read(), 3));
  await c.close();
});
test("who wants less motion sees the first step, still, until a step or play is pressed", { skip: CLIPS }, async () => {
  const c = await clips({ ...DESKTOP, reducedMotion: "reduce" });
  await c.page.waitForTimeout(1000);
  const now = await c.read();
  assert.deepEqual([now.state, now.paused, now.time, now.current, now.button], ["waiting", true, 0, "step 1", "Play"]);
  // its first frame is the poster, so no film is loaded
  assert.deepEqual(c.asked(), ["hero.webp"]);
  await c.step(2).click();
  await c.until("the step does not play", (n) => n.step === 2 && !n.paused && n.time > n.starts[1]);
  await c.close();
});
test("a clip in a text waits with its poster", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP, { path: "/demos/", nth: 1 });
  const now = await c.read();
  assert.deepEqual([now.state, now.paused, now.current, now.film], ["waiting", true, "step 1", "code.mp4"]);
  assert.deepEqual(c.asked(), ["code.webp", "hero.webp"]);
  await c.step(3).click();
  await c.until("the step does not play", (n) => n.step === 3 && !n.paused && n.time > n.starts[2]);
  assert.equal(await c.page.locator(".clip").first().getAttribute("data-state"), "waiting");
  await c.close();
});
test("the theme changes the film in its place, at the same moment of the same step", { skip: CLIPS }, async () => {
  const c = await clips(DESKTOP, { theme: "light" });
  await c.plays("hero-light.mp4");
  assert.deepEqual(c.asked(), ["hero-light.mp4", "hero-light.webp"]);
  // playing, it plays on
  await c.step(3).click();
  await c.until("step 3 does not play", (now) => now.time > now.starts[2] + 0.5);
  await c.theme("dark");
  const dark = await c.plays("hero.mp4");
  assert.ok(dark.step === 3 && dark.time > dark.starts[2] + 0.4 && dark.time < dark.starts[2] + 4, JSON.stringify(dark));
  // there is never a moment without a film; one that seeks shows the picture it had
  await c.toggle.click();
  const before = await c.until("it does not pause", (now) => now.paused);
  await c.clip.evaluate((el) => {
    window.gaps = [];
    const look = () => {
      const films = [...el.querySelectorAll(".films video")].filter((v) => v.checkVisibility({ opacityProperty: true }) && (v.readyState >= 2 || v.seeking));
      if (films.length !== 1) window.gaps.push(films.length);
      requestAnimationFrame(look);
    };
    look();
  });
  // paused, it stays so
  await c.theme("light");
  const light = await c.until("the light film is not shown", (now) => now.film === "hero-light.mp4");
  const into = (now) => now.time - now.starts[now.step - 1];
  assert.ok(light.paused && light.step === before.step && Math.abs(into(light) - into(before)) < 0.1, JSON.stringify([before, light]));
  assert.equal(light.state, "paused");
  // there and back at once
  await c.theme("dark");
  await c.theme("light");
  await c.page.waitForTimeout(500);
  const end = await c.read();
  assert.ok(end.film === "hero-light.mp4" && end.paused && Math.abs(end.time - light.time) < 0.1, JSON.stringify([light, end]));
  assert.deepEqual(await c.page.evaluate(() => window.gaps), []);
  await c.close();
});
test("a phone gets the narrow cut alone, the words of the step that is told, and numbers a finger can press", { skip: CLIPS }, async () => {
  const { steps } = JSON.parse(readFileSync(join(SITE, "steps.json"), "utf8")).hero;
  const c = await clips(PHONE);
  await c.plays("hero-narrow.mp4");
  assert.deepEqual(c.asked(), ["hero-narrow.mp4", "hero-narrow.webp"]);
  for (const n of [1, 2, 3, 4]) {
    await c.step(n).tap();
    assert.equal((await c.read()).told, `${n}${steps[n - 1]}`);
    const { width, height } = await c.step(n).boundingBox();
    assert.ok(width >= 44 && height >= 44, `${n}: ${width} × ${height}`);
  }
  // it is turned: the other cut takes over at the same step
  await c.page.setViewportSize({ width: 844, height: 390 });
  assert.equal((await c.plays("hero.mp4")).step, 4);
  await c.close();
});
test("the layout stands still whatever is told, at any width, and nothing scrolls sideways", { skip: CLIPS }, async () => {
  for (const path of ["/", "/demos/"])
    for (const width of [320, 390, 700, 1100, 1440, 1920]) {
      const c = await clips({ viewport: { width, height: 900 }, reducedMotion: "reduce" }, { path });
      const boxes = () => c.clip.evaluate((el) => JSON.stringify([el, ...el.querySelectorAll(".bar, .told, .toggle, .steps button, .films")].map((e) => (({ x, y, width: w, height: h }) => [x, y + scrollY, w, h])(e.getBoundingClientRect()))));
      const before = await boxes();
      const count = await c.clip.locator(".steps button").count();
      for (let n = 1; n <= count; n++) {
        await c.step(n).click();
        await c.until("the step does not play", (now) => now.step === n && !now.paused);
        assert.equal(await boxes(), before, `${path} at ${width}, step ${n}`);
        // every word that is told fits
        assert.ok(await c.clip.evaluate((el) => [...el.querySelectorAll(".told > span, .steps button")].every((e) => e.scrollWidth <= e.clientWidth)), `${path} at ${width}: words cut off`);
      }
      assert.equal(await c.page.evaluate(() => document.documentElement.scrollWidth - innerWidth), 0, `${path} at ${width}`);
      const inside = await c.clip.evaluate((el) => {
        const frame = el.getBoundingClientRect();
        return [...el.querySelectorAll(".bar button")].every((b) => b.getBoundingClientRect().left >= frame.left + 8 && b.getBoundingClientRect().right <= frame.right - 8);
      });
      assert.ok(inside, `${path} at ${width}: a button touches the frame`);
      await c.close();
    }
});
test("without scripts: the steps as a list, and the film with the browser's controls", { skip: CLIPS }, async () => {
  const { steps } = JSON.parse(readFileSync(join(SITE, "steps.json"), "utf8")).hero;
  for (const [options, film] of [[DESKTOP, "hero.mp4"], [PHONE, "hero-narrow.mp4"]]) {
    const context = await browser.newContext({ ...options, javaScriptEnabled: false });
    const page = await context.newPage();
    await page.goto(`${server.base}/`);
    assert.deepEqual(await page.locator(".clip li:visible").allTextContents(), steps);
    const video = page.locator(".clip video:visible");
    assert.equal(await video.count(), 1);
    assert.match(await video.getAttribute("src"), new RegExp(`/media/${film}$`));
    assert.notEqual(await video.getAttribute("controls"), null);
    assert.equal(await page.locator(".clip button:visible").count(), 0);
    await context.close();
  }
});
