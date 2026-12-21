// The demo clips on the site (lib/clips.mjs): the frame a clip becomes, with the bar of its steps and its films, the
// transcript of the agent's window, the Demos page, and what the recorded clips themselves must keep to, when this
// checkout holds them (site/public/media/, never in main). How they play in a browser is in look.test.mjs.
//   node --test site/tests/clips.test.mjs
import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { after, test } from "node:test";
import { LIMITS, limitsOf } from "../check.mjs";
import { clipHtml, clipOf, demosPage, figure, loadClips, transcript } from "../lib/clips.mjs";
import { SITE } from "./site.mjs";

const MEDIA = join(SITE, "public", "media");
const CLIPS = join(MEDIA, "clips.json");

const settings = { base: "/spiffa" };
// one film of a clip as clips.json lists it: its cut and its theme
const film = (clip, cut = "wide", theme = "dark") => {
  const name = [clip, cut === "narrow" && "narrow", theme === "light" && "light"].filter(Boolean).join("-");
  const [width, height] = cut === "wide" ? [1920, 1200] : [780, 1440];
  return { name, clip, cut, theme, file: `${name}.mp4`, poster: `${name}.webp`, seconds: 3, bytes: 10, width, height, cues: [{ start: 0, end: 1.2 }, { start: 1.2, end: 3 }], lines: ["$ spiffa reply 1a2b \"It's <fixed>\"", "thread 1a2b updated"] };
};
const all = (clip) => ["wide", "narrow"].flatMap((cut) => ["dark", "light"].map((theme) => film(clip, cut, theme)));
const WORDS = { hero: { title: "The review loop", steps: ["It starts", "Then <it> ends"] }, code: { title: "A code review", steps: ["One", "Two"] } };

const temps = [];
after(() => temps.forEach((dir) => rmSync(dir, { recursive: true, force: true })));
// the films, loaded from a repo whose clips.json lists `films` and whose steps.json is `words`
function loaded(films, words = WORDS) {
  const root = mkdtempSync(join(tmpdir(), "site-clips-"));
  temps.push(root);
  mkdirSync(join(root, "site", "public", "media"), { recursive: true });
  writeFileSync(join(root, "site", "public", "media", "clips.json"), JSON.stringify({ clips: films }));
  if (words) writeFileSync(join(root, "site", "steps.json"), JSON.stringify(words));
  return loadClips(join(root, "site"));
}
const FILMS = loaded([...all("hero"), ...all("code")]).films;
// the films of a clip's HTML, and what a page without scripts shows
const filmsOf = (html) => html.slice(0, html.indexOf("<noscript>")).match(/<video[\s\S]*?<\/video>/g);
const noscriptOf = (html) => /<noscript>(.*)<\/noscript>/.exec(html)[1];
const textsOf = (html) => [...html.matchAll(/<span class="words">(.*?)<\/span>/g)].map((m) => m[1]);

test("the words are steps.json's alone, the times the films'", () => {
  const { films, problems } = loaded(all("hero"));
  assert.deepEqual(problems, []);
  const before = clipOf(films, "hero");
  assert.deepEqual([before.title, before.steps], ["The review loop", ["It starts", "Then <it> ends"]]);
  // other words, the same films
  const after = clipOf(loaded(all("hero"), { hero: { title: "Another name", steps: ["A", "B"] } }).films, "hero");
  assert.deepEqual([after.title, after.steps, after.films.map((f) => f.cues)], ["Another name", ["A", "B"], before.films.map((f) => f.cues)]);
});
test("a clip with more steps than words is a problem, named", () => {
  assert.deepEqual(loaded([film("hero")], { hero: { title: "T", steps: ["One"] } }).problems, ["site/steps.json: hero has 1 steps, the film hero.mp4 2"]);
  assert.deepEqual(loaded([film("hero")], null).problems, ["site/steps.json: hero has 0 steps, the film hero.mp4 2"]);
  // nothing recorded, nothing to tell
  assert.deepEqual(loaded([], null), { films: [], problems: [] });
});
test("each step is a button with its number and words, the first one told, and play and pause are one more", () => {
  const html = clipHtml(clipOf(FILMS, "hero"), settings);
  assert.match(html, /<div class="bar" role="group" aria-label="The review loop, step by step">/);
  assert.match(html, /<button type="button" class="toggle" aria-label="Play">/);
  assert.deepEqual(textsOf(html), ["It starts", "Then &lt;it&gt; ends"]);
  assert.deepEqual([...html.matchAll(/<li><button type="button"( aria-current="step")?>/g)].map((m) => Boolean(m[1])), [true, false]);
  assert.ok(!html.includes("\n\n"), "a blank line would end the HTML block in Markdown");
});
test("only a clip that is told to plays by itself", () => {
  assert.match(clipHtml(clipOf(FILMS, "hero"), settings, { plays: true }), /^<div class="clip" data-state="waiting" data-plays>/);
  assert.match(clipHtml(clipOf(FILMS, "hero"), settings), /^<div class="clip" data-state="waiting">/);
});
test("a clip is a video for each cut and theme, each shown by its classes and loading nothing by itself", () => {
  const videos = filmsOf(clipHtml(clipOf(FILMS, "hero"), settings));
  assert.deepEqual(videos.map((v) => /class="([^"]*)"/.exec(v)[1]), ["wide-only dark-only", "wide-only light-only", "narrow-only dark-only", "narrow-only light-only"]);
  assert.deepEqual(videos.map((v) => /data-src="([^"]*)"/.exec(v)[1]), ["hero", "hero-light", "hero-narrow", "hero-narrow-light"].map((n) => `/spiffa/media/${n}.mp4`));
  assert.match(videos[1], /data-poster="\/spiffa\/media\/hero-light\.webp"/);
  // the place it takes before it has loaded anything, its name, and when its steps start
  assert.match(videos[2], /width="780" height="1440"/);
  assert.match(videos[0], /data-seconds="3" data-starts="0,1\.2".* aria-label="The review loop"/);
  for (const video of videos) {
    assert.doesNotMatch(video, /\s(?:src|poster|controls|autoplay)\b/);
    assert.match(video, / muted playsinline .* loop preload="none"/);
  }
});
test("without scripts: the film of each cut with the browser's controls, and the steps as a plain list", () => {
  const html = noscriptOf(clipHtml(clipOf(FILMS, "hero"), settings));
  assert.deepEqual([...html.matchAll(/<video class="([^"]*)" [^>]* controls [^>]* src="([^"]*)"/g)].map((m) => [m[1], m[2]]), [["wide-only", "/spiffa/media/hero.mp4"], ["narrow-only", "/spiffa/media/hero-narrow.mp4"]]);
  assert.match(html, /<ol><li>It starts<\/li><li>Then &lt;it&gt; ends<\/li><\/ol>$/);
});
test("what was filmed one way only is shown everywhere", () => {
  const classes = (films) => filmsOf(clipHtml(clipOf(loaded(films).films, "hero"), settings)).map((v) => /^<video(?: class="([^"]*)")?/.exec(v)[1]);
  assert.deepEqual(classes([film("hero")]), [undefined]);
  assert.deepEqual(classes([film("hero"), film("hero", "narrow")]), ["wide-only", "narrow-only"]);
  assert.deepEqual(classes([film("hero"), film("hero", "wide", "light"), film("hero", "narrow")]), ["wide-only dark-only", "wide-only light-only", "narrow-only"]);
});
test("the transcript is what the agent's window shows, its commands marked", () => {
  const html = transcript(clipOf(FILMS, "hero"));
  assert.match(html, /^<details class="transcript"><summary>What the agent's window shows<\/summary><pre>/);
  assert.deepEqual([...html.matchAll(/<span( class="command")?>(.*?)<\/span>/g)].map((m) => [Boolean(m[1]), m[2]]), [[true, "$ spiffa reply 1a2b &quot;It's &lt;fixed&gt;&quot;"], [false, "thread 1a2b updated"]]);
  // a film in which no agent works has none
  const silent = clipOf(loaded([{ ...film("hero"), lines: [] }]).films, "hero");
  assert.equal(transcript(silent), "");
  assert.ok(!figure(silent, settings).includes("\n\n"));
});
test("clipOf gathers a clip's films; there is none for a film's own name", () => {
  assert.deepEqual(clipOf(FILMS, "hero").films.map((f) => f.name), ["hero", "hero-light", "hero-narrow", "hero-narrow-light"]);
  assert.equal(clipOf(FILMS, "hero-light"), undefined);
  assert.equal(clipOf(FILMS, "nope"), undefined);
});
test("the Demos page: each clip once, under its title, with its steps and its transcript", () => {
  const md = demosPage(FILMS, settings);
  assert.deepEqual(md.match(/^## .*$/gm), ["## The review loop", "## A code review"]);
  assert.deepEqual(textsOf(md), ["It starts", "Then &lt;it&gt; ends", "One", "Two"]);
  assert.equal(md.match(/<details/g).length, 2);
  // no clip starts by itself there: two at once is one too many
  assert.doesNotMatch(md, /data-plays/);
  assert.ok(md.indexOf("hero.mp4") < md.indexOf("code.mp4"));
});

test("the recorded clips keep their limits and leak nothing", { skip: !existsSync(CLIPS) && "no clips recorded in this checkout" }, () => {
  const { films, problems } = loadClips(SITE);
  assert.deepEqual(problems, []);
  const main = films.find((c) => c.name === "hero");
  assert.ok(main.bytes <= 3e6 && main.seconds <= 25);
  // each was filmed every way
  for (const clip of ["hero", "code"]) assert.deepEqual(films.filter((c) => c.clip === clip).map((c) => `${c.cut} ${c.theme}`), ["wide dark", "wide light", "narrow dark", "narrow light"], clip);
  for (const c of films) {
    const { bytes, seconds } = limitsOf(c, LIMITS);
    assert.ok(c.bytes <= bytes && c.seconds <= seconds, `${c.name}: ${c.bytes} bytes, ${c.seconds} s`);
    assert.equal(statSync(join(MEDIA, c.file)).size, c.bytes, `${c.file} is not the file clips.json tells of`);
    assert.ok(existsSync(join(MEDIA, c.poster)));
    // the steps follow one another from the first frame to the last
    assert.deepEqual([c.cues[0].start, ...c.cues.map((cue) => cue.end)], [...c.cues.map((cue) => cue.start), c.seconds], c.name);
    // their words are not the film's
    assert.deepEqual(Object.keys(c.cues[0]), ["start", "end"]);
    for (const l of c.lines) {
      assert.doesNotMatch(l, /127\.0\.0\.1:819\d/);
      assert.doesNotMatch(l, /\/home\/(?!alex\b)\w+/);
    }
  }
});
