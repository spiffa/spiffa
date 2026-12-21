// The preview shots' checks (preview.mjs) on the built site, at a phone's width and in both themes: what they find in
// the site as it is, which is nothing, and that each finds what it is for.
//   node --test site/tests/preview.test.mjs        (in the checkout, after make site-deps and make derive)
import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { launch } from "../../page/tests/harness.mjs";
import { serve } from "../lib/serve.mjs";
import { PAGES, THEMES, WIDTHS, checkPage, fileName, openPage } from "../preview.mjs";
import { lockSite, makeSite } from "./site.mjs";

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

// checkAt(path, width, theme, change) → checkPage's answer for a page, after `change` ran in it
async function checkAt(path, width, theme, change) {
  const page = await openPage(browser, server.base, path, { width, theme });
  try {
    if (change) await page.evaluate(change);
    return await checkPage(page, { width, theme });
  } finally {
    await page.context().close();
  }
}

test("the landing and the guide pass at both widths in both themes", async () => {
  for (const path of ["/", "/guide/first-steps/"])
    for (const width of WIDTHS) for (const theme of THEMES) assert.deepEqual(await checkAt(path, width, theme), [], `${path} at ${width} in ${theme}`);
});
test("http-api's tables scroll in their box at 390 px", async () =>
  assert.deepEqual((await checkAt("/http-api/", 390, "dark")).filter((p) => p.startsWith("overflow")), []));
test("a wide element is caught", async () => {
  const problems = await checkAt("/", 390, "dark", () => {
    document.querySelector("main").append(Object.assign(document.createElement("div"), { style: "width: 2000px; height: 10px" }));
  });
  assert.equal(problems.length, 1);
  assert.match(problems[0], /^overflow: \d+ px wide at 390/);
});
test("a picture that does not load, a video that would not play on a phone and pale links are caught", async () => {
  const problems = await checkAt("/", 1440, "light", async () => {
    const main = document.querySelector("main .sl-markdown-content");
    const img = Object.assign(document.createElement("img"), { src: "data:image/png;base64,AAAA", alt: "broken" });
    main.prepend(img);
    main.prepend(Object.assign(document.createElement("video"), { src: "x.mp4" }));
    main.prepend(Object.assign(document.createElement("a"), { href: "#", textContent: "pale", style: "color: #ccc" }));
    await new Promise((done) => (img.onerror = done));
  });
  assert.ok(problems.some((p) => /^a picture does not load: .*broken/.test(p)), problems.join("\n"));
  assert.ok(problems.some((p) => /^a video has no poster/.test(p)), problems.join("\n"));
  assert.ok(problems.some((p) => /^a video has no playsinline/.test(p)), problems.join("\n"));
  assert.ok(problems.some((p) => /^link contrast 1\.\d under 4\.5: pale/.test(p)), problems.join("\n"));
});
test("a console error is caught", async () =>
  assert.ok((await checkAt("/", 1440, "dark", () => console.error("broken on purpose"))).some((p) => /broken on purpose/.test(p))));
test("themed pictures follow the toggle", async () => {
  for (const theme of THEMES) {
    const page = await openPage(browser, server.base, "/", { width: 1440, theme });
    const shown = await page.evaluate(() => ["dark", "light"].map((t) => [...document.querySelectorAll(`img.${t}-only:not(.narrow-only)`)].map((img) => img.offsetParent !== null)));
    await page.context().close();
    const [mine, others] = theme === "dark" ? shown : [shown[1], shown[0]];
    assert.ok(mine.length > 0 && mine.every(Boolean), theme);
    assert.ok(others.length > 0 && !others.some(Boolean), theme);
  }
  const problems = await checkAt("/", 1440, "light", () => document.querySelectorAll(".dark-only").forEach((img) => img.style.setProperty("display", "block", "important")));
  assert.ok(problems.some((p) => /^a dark picture is shown in light/.test(p)), problems.join("\n"));
});
test("each shot has a name of its own", () => {
  assert.equal(fileName("/", 1440, "dark"), "landing-1440-dark.png");
  assert.equal(fileName("/guide/first-steps/", 390, "light"), "guide-first-steps-390-light.png");
  const names = PAGES.flatMap((path) => WIDTHS.flatMap((width) => THEMES.map((theme) => fileName(path, width, theme))));
  assert.equal(new Set(names).size, names.length);
});
