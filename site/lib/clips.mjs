// The demo clips on the site. tools/screenshots/film.mjs records them into site/public/media/ with clips.json, which
// lists the films: {name, clip, cut, theme, file, poster, seconds, bytes, width, height, recorded, cues, lines}. A clip
// is the same story filmed several ways: its cut is `wide`, a desktop's screen, or `narrow`, a phone's, so its text is
// read on one, and its theme `dark` or `light`. The page shows the film that fits it and loads no other.
//
// A clip is told in steps. Their words, and the clip's title, are in site/steps.json alone, so they change without
// filming; a film's `cues` say when each step starts, [{start, end}] in seconds. On the page they are buttons over the
// film, in the look of the review page's own tabs (src/styles/theme.css): the step that is told is the chosen one, and a
// press goes to another. `lines` are what the agent's window in the film shows, a transcript for who cannot read it there.
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

// where the page has room for the wide cut, as the theme's styles have it (src/styles/theme.css)
const WIDE = "(min-width: 50rem)";

const escapeHtml = (text) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

// loadClips(site) → {films, problems}: the films clips.json lists in public/media/ of the site's folder `site`, each
// with the title and the steps of its clip as steps.json beside them has them (the films are this checkout's, filmed from
// its story), and where the two disagree. No films when nothing was recorded.
export function loadClips(site) {
  const listing = join(site, "public", "media", "clips.json");
  const films = existsSync(listing) ? (JSON.parse(readFileSync(listing, "utf8")).clips ?? []) : [];
  if (!films.length) return { films, problems: [] };
  const source = join(site, "steps.json");
  const words = existsSync(source) ? JSON.parse(readFileSync(source, "utf8")) : {};
  const problems = [];
  const told = films.map((film) => {
    const { title = film.clip, steps = [] } = words[film.clip] ?? {};
    if (steps.length !== film.cues.length) problems.push(`site/steps.json: ${film.clip} has ${steps.length} steps, the film ${film.file} ${film.cues.length}`);
    return { ...film, title, steps };
  });
  return { films: told, problems };
}

// clipOf(films, name) → the clip of that name, {name, title, steps, films}, undefined when there is none
export function clipOf(films, name) {
  const mine = films.filter((film) => film.clip === name);
  return mine.length ? { name, title: mine[0].title, steps: mine[0].steps, films: mine } : undefined;
}

// the review page's play and pause, gravity-ui's play-fill and pause-fill
const PLAY = "M14.642 6.285c1.294.777 1.294 2.653 0 3.43l-9.113 5.468c-1.333.8-3.028-.16-3.029-1.715V2.532C2.5.978 4.196.018 5.53.818z";
const PAUSE = "M5 1.5A1.5 1.5 0 0 1 6.5 3v10A1.5 1.5 0 0 1 5 14.5H3A1.5 1.5 0 0 1 1.5 13V3A1.5 1.5 0 0 1 3 1.5zm8 0A1.5 1.5 0 0 1 14.5 3v10a1.5 1.5 0 0 1-1.5 1.5h-2A1.5 1.5 0 0 1 9.5 13V3A1.5 1.5 0 0 1 11 1.5z";
const icon = (name, d) => `<svg class="${name}" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><path d="${d}"/></svg>`;

// clipHtml(clip, settings, {plays}) → the clip in one frame: the bar of its steps over its films, one <video> for each
// way it was filmed, of which the page's width and theme show one. A film's addresses are in data-src and data-poster and
// its steps' starts in data-starts: playback, below, loads the one that is shown and makes the bar work. With `plays` the
// clip starts by itself, muted; any other waits for its play button. Where scripts do not run, the steps are a plain list
// under the film, which has the browser's controls.
export function clipHtml(clip, settings, { plays = false } = {}) {
  const at = (file) => `${settings.base}/media/${file}`;
  const { films, steps } = clip;
  const title = escapeHtml(clip.title);
  const words = steps.map(escapeHtml);
  const classOf = ({ cut, theme }) => [
    films.some((film) => film.cut !== cut) && `${cut}-only`,
    films.some((film) => film.cut === cut && film.theme !== theme) && `${theme}-only`,
  ].filter(Boolean).join(" ");
  const video = (film, attributes, classes = classOf(film)) =>
    `<video${classes && ` class="${classes}"`} muted playsinline width="${film.width}" height="${film.height}" ${attributes} aria-label="${title}"></video>`;
  // the one film of each cut for a page without scripts, whose theme never changes
  const plain = films.filter((film, i) => films.findIndex(({ cut }) => cut === film.cut) === i);
  return [
    `<div class="clip" data-state="waiting"${plays ? " data-plays" : ""}>`,
    `<div class="bar" role="group" aria-label="${title}, step by step">`,
    `<p class="told" aria-hidden="true">${words.map((text, i) => `<span${i ? "" : ` class="on"`}><span class="num">${i + 1}</span>${text}</span>`).join("")}</p>`,
    `<button type="button" class="toggle" aria-label="Play">${icon("play", PLAY)}${icon("pause", PAUSE)}</button>`,
    `<ol class="steps">${words.map((text, i) => `<li><button type="button"${i ? "" : ` aria-current="step"`}><span class="sr-only">Step </span><span class="num">${i + 1}</span><span class="sr-only">: </span><span class="words">${text}</span></button></li>`).join("")}</ol>`,
    `</div>`,
    `<div class="films">`,
    ...films.map((film) => video(film, `loop preload="none" data-seconds="${film.seconds}" data-starts="${film.cues.map((cue) => cue.start).join()}" data-poster="${at(film.poster)}" data-src="${at(film.file)}"`)),
    `</div>`,
    `<noscript>${plain.map((film) => video(film, `controls preload="none" poster="${at(film.poster)}" src="${at(film.file)}"`, classOf(film).split(" ")[0].replace(/^(?:dark|light)-only$/, ""))).join("")}<ol>${words.map((text) => `<li>${text}</li>`).join("")}</ol></noscript>`,
    `</div>`,
  ].join("\n");
}

// transcript(clip) → what the agent's window in the clip shows, as text, folded under it; nothing when there is none
export function transcript(clip) {
  const { lines } = clip.films[0];
  if (!lines.length) return "";
  const shown = lines.map((line) => `<span${line.startsWith("$ ") ? ` class="command"` : ""}>${escapeHtml(line)}</span>`);
  return `<details class="transcript"><summary>What the agent's window shows</summary><pre>${shown.join("")}</pre></details>`;
}

// playback: the script every page has in its head, for its clips (astro.config.mjs). It gives each clip the film that the
// page's width and theme ask for, and moves the chosen step with the film. A clip that plays by itself stands still at its
// first step for a visitor who wants less motion, as the others do for everyone, until somebody presses a step or play.
// When the theme changes, or the width crosses WIDE, as on a phone that is turned, the other film takes over at the same
// moment of the same step, playing or paused as the first was; the first stays in sight until the other has its picture,
// unless their shapes differ.
function play(wide) {
  document.documentElement.classList.add("scripted");
  addEventListener("DOMContentLoaded", () => {
    const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
    const room = matchMedia(wide);
    const fits = (video) =>
      !video.classList.contains(room.matches ? "narrow-only" : "wide-only") &&
      !video.classList.contains(document.documentElement.dataset.theme === "light" ? "dark-only" : "light-only");
    const shows = [...document.querySelectorAll(".clip")].map((clip) => {
      const films = clip.querySelector(".films");
      const videos = [...films.children];
      const steps = [...clip.querySelectorAll(".steps button")];
      const told = [...clip.querySelector(".told").children];
      const toggle = clip.querySelector(".toggle");
      // the film that is shown, whether it is to play, and whether it ever has
      let video;
      let plays = false;
      let begun = false;
      let changes = 0;
      let frame;

      const startsOf = (v) => v.dataset.starts.split(",").map(Number);
      const stepOf = (v) => Math.max(0, startsOf(v).findLastIndex((start) => start <= v.currentTime));
      const follow = () => {
        cancelAnimationFrame(frame);
        const step = stepOf(video);
        if (!steps[step].hasAttribute("aria-current")) {
          steps.forEach((button, i) => (i === step ? button.setAttribute("aria-current", "step") : button.removeAttribute("aria-current")));
          told.forEach((text, i) => text.classList.toggle("on", i === step));
        }
        if (plays) frame = requestAnimationFrame(follow);
      };
      const settle = () => {
        clip.dataset.state = plays ? "playing" : begun ? "paused" : "waiting";
        toggle.setAttribute("aria-label", plays ? "Pause" : "Play");
        follow();
      };
      const start = () => {
        const v = video;
        plays = true;
        settle();
        // the browser may not let it start
        v.play().then(() => (begun = true), () => {
          if (v !== video || !v.paused) return;
          plays = false;
          settle();
        });
      };
      const turn = () => {
        if (!plays) return start();
        plays = false;
        video.pause();
        settle();
      };
      // the middle of the step's first frame, so that the browser shows that one
      const goTo = (step) => {
        begun = true;
        video.preload = "auto";
        video.currentTime = startsOf(video)[step] + 1 / 60;
        start();
      };

      const load = (v) => {
        if (v.getAttribute("src")) return;
        if (!begun) v.poster = v.dataset.poster;
        if (begun || plays) v.preload = "auto";
        v.src = v.dataset.src;
      };
      const show = () => {
        const before = video;
        const next = videos.find(fits);
        if (next === before) return;
        video = next;
        load(next);
        if (!before || !begun) {
          before?.pause();
          before?.classList.remove("on");
          next.classList.add("on");
          if (before && plays) start();
          return;
        }
        before.pause();
        const step = stepOf(before);
        const starts = startsOf(next);
        const length = (starts[step + 1] ?? Number(next.dataset.seconds)) - starts[step];
        const moment = starts[step] + Math.max(1 / 60, Math.min(before.currentTime - startsOf(before)[step], length - 0.05));
        // the last change counts, when the reader goes there and back at once
        const mine = ++changes;
        const swap = () => {
          if (mine !== changes) return;
          for (const v of videos) {
            v.classList.toggle("on", v === next);
            v.classList.remove("coming");
          }
        };
        next.addEventListener("seeked", swap, { once: true });
        next.currentTime = moment;
        if (plays) start();
        if (next.width !== before.width) return swap();
        next.classList.add("coming");
        setTimeout(swap, 4000);
      };

      steps.forEach((button, i) => button.addEventListener("click", () => goTo(i)));
      toggle.addEventListener("click", turn);
      films.addEventListener("click", turn);
      // what the browser does to the film by itself, as when a phone goes to sleep
      for (const v of videos) v.addEventListener("pause", () => {
        if (v !== video || !v.paused || !plays) return;
        plays = false;
        settle();
      });
      plays = "plays" in clip.dataset && !still;
      show();
      films.dataset.ready = "";
      if (plays) start();
      return show;
    });
    const showAll = () => shows.forEach((show) => show());
    room.addEventListener("change", showAll);
    new MutationObserver(showAll).observe(document.documentElement, { attributeFilter: ["data-theme"] });
  });
}
export const playback = `(${String(play).replace(/^\s*\/\/.*\n/gm, "")})(${JSON.stringify(WIDE)});`;

// the marker a page has where it shows a clip
const MARKER = /<!--\s*clip:\s*([\w-]+)\s*-->/g;

// markersIn(text) → the names in the markers of text, an HTML node's or a page's
export const markersIn = (text) => [...text.matchAll(MARKER)].map((m) => m[1]);

// figure(clip, settings, {plays}) → a clip in a page, its transcript under it: one block of HTML in Markdown, so without
// a blank line, and out of the reach of Starlight's styles for a page's text (not-content)
export const figure = (clip, settings, options) =>
  ["<figure class=\"demo not-content\">", clipHtml(clip, settings, options), transcript(clip), "</figure>"].filter(Boolean).join("\n");

// demosPage(films, settings) → the Demos page's Markdown, each clip under its title
export function demosPage(films, settings) {
  return [...new Set(films.map((film) => film.clip))].map((name) => {
    const clip = clipOf(films, name);
    return `## ${clip.title}\n\n${figure(clip, settings)}\n`;
  }).join("\n");
}
