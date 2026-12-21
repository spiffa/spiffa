#!/usr/bin/env node
// Pictures of the built site for its review, and what is wrong with the pages in them; make site-shots builds the site
// first.
//   node site/preview.mjs [--out DIR]
// It serves site/dist (lib/serve.mjs) and takes each page of PAGES at a desktop's and a phone's width in both themes,
// whole (down to MAX_HEIGHT), into DIR (site/.preview, not in git) as <page>-<width>-<theme>.png. It needs the smoke
// tests' browser (make derive).
// Exit 0: the pages are well; 1: checkPage's problems, on stderr, one line each with the page they are on.
import { existsSync, mkdirSync, rmSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { launch } from "../page/tests/harness.mjs";
import { serve } from "./lib/serve.mjs";

const SITE = dirname(fileURLToPath(import.meta.url));
// the install page for people, once there is one
const LATER = ["/download/"];
export const PAGES = ["/", "/guide/what-is-spiffa/", "/guide/first-steps/", "/commands/", "/http-api/", "/changelog/", "/demos/",
  ...LATER.filter((path) => existsSync(join(SITE, "dist", path, "index.html")))];
export const WIDTHS = [1440, 390];
export const THEMES = ["dark", "light"];
// a browser draws no taller picture in one piece
const MAX_HEIGHT = 12_000;
// what WCAG 2 asks of text
const CONTRAST = 4.5;

// openPage(browser, base, path, {width, theme, ...context}) → the site's page at path in a context of its own, in the
// theme Starlight's toggle stores, every picture on it loaded; its console's errors are kept for checkPage
const errors = new WeakMap();
export async function openPage(browser, base, path, { width, theme, ...context }) {
  const c = await browser.newContext({ viewport: { width, height: width < 800 ? 844 : 900 }, ...context });
  await c.addInitScript((t) => localStorage.setItem("starlight-theme", t), theme);
  const page = await c.newPage();
  const said = [];
  errors.set(page, said);
  page.on("console", (m) => m.type() === "error" && said.push(m.text()));
  page.on("pageerror", (e) => said.push(e.message));
  await page.goto(`${base}${path}`, { waitUntil: "load" });
  await page.evaluate(async () => {
    await document.fonts.ready;
    // a picture further down loads when the page comes near it
    const images = [...document.images].filter((img) => img.checkVisibility());
    for (const img of images) img.loading = "eager";
    await Promise.all(images.filter((img) => !img.complete).map((img) => new Promise((done) => (img.onload = img.onerror = done))));
  });
  return page;
}

// checkPage(page, {width, theme}) → what is wrong with a page openPage opened: wider than its window, an error in the
// console, a picture that did not load, a video a phone would not play in its place or that shows nothing before it
// plays, a link too pale for its background, a screenshot of the other theme
export async function checkPage(page, { width, theme }) {
  const found = await page.evaluate(([contrast, other]) => {
    const problems = [];
    const shown = (el) => el.checkVisibility();
    const name = (el) => (el.getAttribute("alt") || el.getAttribute("aria-label") || el.textContent || "").trim().slice(0, 60) || el.outerHTML.slice(0, 80);
    const wide = document.documentElement.scrollWidth;
    if (wide > document.documentElement.clientWidth) problems.push(`overflow: ${wide} px wide at`);
    for (const img of document.images) if (shown(img) && img.naturalWidth === 0) problems.push(`a picture does not load: ${img.src.slice(0, 80)} (${name(img)})`);
    for (const video of document.querySelectorAll("video")) {
      if (!shown(video)) continue;
      for (const attribute of ["poster", "playsinline"]) if (!video.hasAttribute(attribute)) problems.push(`a video has no ${attribute}: ${name(video)}`);
    }
    for (const img of document.querySelectorAll(`img.${other}-only`)) if (shown(img)) problems.push(`a ${other} picture is shown in ${other === "dark" ? "light" : "dark"}: ${name(img)}`);

    // any CSS colour as [r, g, b, alpha], 0-255, through a canvas
    const ctx = Object.assign(document.createElement("canvas"), { width: 1, height: 1 }).getContext("2d", { willReadFrequently: true });
    const rgba = (color) => {
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 1, 1);
      return [...ctx.getImageData(0, 0, 1, 1).data];
    };
    const luminance = (color) => {
      const [r, g, b] = rgba(color).slice(0, 3).map((v) => ((v /= 255) <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
      return 0.2126 * r + 0.7152 * g + 0.0722 * b;
    };
    const pale = new Map();
    // the main button is the review page's own, its words in white on the accent
    for (const a of document.querySelectorAll("a[href]:not(.sl-link-button.primary)")) {
      if (!shown(a) || !a.textContent.trim()) continue;
      let behind = a;
      while (behind && rgba(getComputedStyle(behind).backgroundColor)[3] < 255) behind = behind.parentElement;
      const pair = [getComputedStyle(a).color, behind ? getComputedStyle(behind).backgroundColor : "white"];
      const [light, dark] = pair.map(luminance).sort((x, y) => y - x);
      const ratio = (light + 0.05) / (dark + 0.05);
      // one line for each pair of colours
      if (ratio < contrast && !pale.has(pair.join())) pale.set(pair.join(), `link contrast ${ratio.toFixed(1)} under ${contrast}: ${name(a)}`);
    }
    return [...problems, ...pale.values()];
  }, [CONTRAST, theme === "dark" ? "light" : "dark"]);
  return [...found.map((p) => (p.startsWith("overflow") ? `${p} ${width}` : p)), ...(errors.get(page) ?? []).map((text) => `console: ${text}`)];
}

// fileName(path, width, theme) → a shot's file: landing-1440-dark.png, guide-first-steps-390-light.png
export const fileName = (path, width, theme) => `${path.replace(/^\/|\/$/g, "").replaceAll("/", "-") || "landing"}-${width}-${theme}.png`;

// shoot(page, file): the page from its top to its end, each clip at its poster, as it waits for its reader
async function shoot(page, file) {
  await page.evaluate(() => Promise.all([...document.querySelectorAll("video[poster]")].filter((v) => v.checkVisibility()).map((v) => Object.assign(new Image(), { src: v.poster }).decode())));
  const { width } = page.viewportSize();
  const height = Math.min(MAX_HEIGHT, await page.evaluate(() => document.documentElement.scrollHeight));
  await page.screenshot({ path: file, fullPage: true, clip: { x: 0, y: 0, width, height } });
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const { values } = parseArgs({ options: { out: { type: "string" } } });
  const out = values.out ? resolve(values.out) : join(SITE, ".preview");
  // the folder of its own starts empty, so a page that is gone leaves no shot
  if (!values.out) rmSync(out, { recursive: true, force: true });
  mkdirSync(out, { recursive: true });
  const server = await serve();
  const browser = await launch();
  let problems = 0;
  let shots = 0;
  try {
    for (const path of PAGES) {
      for (const width of WIDTHS) {
        for (const theme of THEMES) {
          // for who wants less motion no clip starts by itself
          const page = await openPage(browser, server.base, path, { width, theme, reducedMotion: "reduce" });
          for (const problem of await checkPage(page, { width, theme })) {
            problems++;
            console.error(`${path} at ${width} px in ${theme}: ${problem}`);
          }
          await shoot(page, join(out, fileName(path, width, theme)));
          shots++;
          await page.context().close();
        }
      }
    }
  } finally {
    await browser.close();
    await server.stop();
  }
  console.log(`${shots} pictures of ${PAGES.length} pages in ${out}${problems ? `, ${problems} problems` : ""}`);
  process.exitCode = problems ? 1 : 0;
}
