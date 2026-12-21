// What the desktop app's own page (app/ui/index.html) shows, as its script fallback.js has it: run here on the page's
// own elements, read from the HTML; and that the page is what app/tools/ui.mjs draws.
//   node --test tools/app-page.test.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { stale } from "../app/tools/ui.mjs";

const read = (name) => readFileSync(new URL(`../app/ui/${name}`, import.meta.url), "utf8");
const VOID = new Set(["meta", "link", "img", "input", "br"]);
const unescape = (text) => text.replace(/&#x27;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");

// an element as fallback.js uses it
class Element {
  constructor(tag, attributes = {}) {
    Object.assign(this, { tag, attributes, children: [], hidden: "hidden" in attributes, className: attributes.class ?? "" });
    this.dataset = Object.fromEntries(Object.entries(attributes).filter(([name]) => name.startsWith("data-")).map(([name, value]) => [name.slice(5), value]));
  }
  replaceChildren(...children) { this.children = children; }
  get classList() { return { remove: (name) => (this.className = this.className.split(" ").filter((one) => one !== name).join(" ")) }; }
  set textContent(text) { this.children = [text]; }
  all() { return [this, ...this.children.flatMap((child) => (child instanceof Element ? child.all() : []))]; }
  text() { return this.hidden ? "" : this.children.map((child) => (child instanceof Element ? child.text() : child)).join(""); }
  // no more CSS than fallback.js asks for: a tag, an attribute, or both
  querySelectorAll(selectors) {
    const wanted = selectors.split(",").map((one) => /^\s*(\w*)(?:\[([\w-]+)\])?\s*$/.exec(one));
    assert.ok(wanted.every(Boolean), selectors);
    return this.all().filter((e) => wanted.some(([, tag, attribute]) => (!tag || e.tag === tag) && (!attribute || attribute in e.attributes)));
  }
  querySelector(selectors) { return this.querySelectorAll(selectors)[0] ?? null; }
}

// the page's elements: React writes every tag closed
function parse(html) {
  const root = new Element("");
  const open = [root];
  for (const [, comment, close, tag, attributes, text] of html.matchAll(/(<!--.*?-->|<!doctype[^>]*>)|<(\/?)([a-z][\w-]*)([^>]*)>|([^<]+)/gis)) {
    if (comment) continue;
    if (text) open.at(-1).children.push(unescape(text));
    else if (close) assert.equal(open.pop().tag, tag);
    else {
      const element = new Element(tag, Object.fromEntries([...attributes.matchAll(/([\w:-]+)(?:="([^"]*)")?/g)].map(([, name, value = ""]) => [name.toLowerCase(), unescape(value)])));
      open.at(-1).children.push(element);
      if (!VOID.has(tag) && !attributes.endsWith("/")) open.push(element);
    }
  }
  assert.equal(open.length, 1, "every tag is closed");
  return root;
}

// the page opened at `query` and `hash`: what it shows, and go(hash), which changes the fragment as the app does
function open(query, hash) {
  const document = parse(read("index.html"));
  document.createElement = (tag) => new Element(tag);
  const listeners = {};
  const location = { search: query, hash };
  new Function("document", "location", "addEventListener", read("fallback.js"))(document, location, (name, run) => (listeners[name] = run));
  const shown = () => {
    const sections = document.querySelectorAll("section").filter((e) => !e.hidden);
    assert.equal(sections.length, 1, "one state shows");
    const [section] = sections;
    const there = (e) => e.hidden ? [] : [e, ...e.children.filter((child) => child instanceof Element).flatMap(there)];
    const buttons = there(section).filter((e) => e.tag === "form").map((form) => [form.attributes.action, form.text()]);
    return { state: section.dataset.state, text: section.text(), buttons, code: there(section).filter((e) => e.tag === "code").map((e) => e.text()),
      oneLine: there(section).filter((e) => e.tag === "code").map((e) => e.className.split(" ").includes("whitespace-nowrap")) };
  };
  return { shown, go: (to) => { location.hash = to; listeners.hashchange(); } };
}

const WSL_WARNING = "Already use Spiffa in WSL? Don't press this: run spiffa install in WSL, and this app opens that Spiffa. This button sets up a second Spiffa on Windows, with reviews of its own.";
const STATES = ["starting", "setting-up", "not-set-up", "down", "failed", "set-up-failed", "stopped"];
const says = (words) => `?${new URLSearchParams(words)}`;

test("the page is as app/ui-src draws it", async () => {
  assert.deepEqual(await stale(), [], "run: node app/tools/ui.mjs");
});

test("the page shows the state of its fragment, also as that changes, and else that Spiffa is starting", () => {
  const page = open("?os=macos", "#down");
  assert.equal(page.shown().state, "down");
  for (const state of STATES) {
    page.go(`#${state}`);
    assert.equal(page.shown().state, state);
  }
  page.go("#other");
  assert.equal(page.shown().state, "starting");
  assert.equal(open("", "").shown().state, "starting");
});

test("what holds on one system shows there alone", () => {
  for (const state of ["not-set-up", "down", "stopped"]) {
    assert.match(open("?os=windows", `#${state}`).shown().text, /WSL/, state);
    for (const query of ["?os=macos", "?os=linux", ""]) assert.doesNotMatch(open(query, `#${state}`).shown().text, /WSL/, `${state} ${query}`);
  }
});

test("an app with the spiffa command sets Spiffa up by a button, and sends nobody to a terminal", () => {
  for (const os of ["windows", "macos"]) {
    const { text, buttons } = open(`?os=${os}&cli=1`, "#not-set-up").shown();
    assert.deepEqual(buttons, [["setup", "Set up Spiffa"]], os);
    assert.doesNotMatch(text.replace(WSL_WARNING, ""), /terminal|spiffa install/, os);
    assert.equal(text.includes(WSL_WARNING), os === "windows", os);
  }
  const { text, buttons } = open("?os=windows", "#not-set-up").shown();
  assert.deepEqual(buttons, []);
  assert.match(text, /^Spiffa isn't set upInstall Spiffa, then run spiffa install in a terminal\./);
});

test("what a state can do about it is a button", () => {
  const buttons = (state) => open("?os=windows&cli=1", `#${state}`).shown().buttons;
  assert.deepEqual(buttons("down"), [["start", "Try again"]]);
  assert.deepEqual(buttons("failed"), [["start", "Try again"]]);
  // where Windows does not say whether Spiffa runs in WSL, setting it up is the second choice, with the warning
  const unsure = open("?os=windows&cli=1", `#failed${says({ why: "Windows does not say.", setup: "1" })}`).shown();
  assert.deepEqual(unsure.buttons, [["start", "Try again"], ["setup", "Set up Spiffa on Windows"]]);
  assert.ok(unsure.text.endsWith(`Set up Spiffa on Windows${WSL_WARNING}`), unsure.text);
  assert.deepEqual(open("?os=windows", `#failed${says({ why: "W.", setup: "1" })}`).shown().buttons, [["start", "Try again"]]);
  assert.deepEqual(buttons("set-up-failed"), [["setup", "Try again"]]);
  assert.deepEqual(buttons("stopped"), [["start", "Start"]]);
  assert.deepEqual(buttons("starting"), []);
  assert.deepEqual(buttons("setting-up"), []);
});

test("a start that failed says why and what to do, and then the error, as text", () => {
  const words = { why: "port 7531 has <b>another</b> & more", do: "Write `SPIFFA_PORT=7541` into `C:\\a b\\spiffa.env`.", said: "x `y` z" };
  for (const state of ["failed", "set-up-failed"]) {
    const page = open("?os=macos", `#${state}${says(words)}`);
    const { text, code, oneLine } = page.shown();
    assert.ok(text.includes(`${words.why}Write SPIFFA_PORT=7541 into C:\\a b\\spiffa.env.Try againx y z`), text);
    assert.deepEqual(code, ["SPIFFA_PORT=7541", "C:\\a b\\spiffa.env", "y"]);
    // what the app says may be a long path, which wraps, unlike the page's own
    assert.deepEqual(oneLine, [false, false, false]);
    // the next words take the place of these, and none leave nothing
    page.go(`#${state}${says({ why: "no" })}`);
    assert.match(page.shown().text, /noTry again$/);
  }
});

test("the stopped page says how Spiffa stops, WSL on Windows alone", () => {
  assert.match(open("?os=windows", "#stopped").shown().text, /^Spiffa is stoppedIt was stopped with spiffa stop, or WSL stopped \(by wsl --shutdown, or when idle\)\. Press Start to start it again\.Start$/);
  assert.match(open("?os=macos", "#stopped").shown().text, /^Spiffa is stoppedIt was stopped with spiffa stop\. Press Start to start it again\.Start$/);
  assert.deepEqual(open("?os=windows", "#stopped").shown().oneLine, [true, true]);
});

test("setting up says what it does", () => {
  const page = open("?os=windows&cli=1", "#setting-up");
  assert.match(page.shown().text, /previews\.$/);
  page.go(`#setting-up${says({ doing: "Added C:\\x to your PATH: 100 %" })}`);
  assert.match(page.shown().text, /previews\.Added C:\\x to your PATH: 100 %$/);
});

test("the page says that Spiffa is starting before its script has run", () => {
  assert.deepEqual(parse(read("index.html")).querySelectorAll("section").filter((e) => !e.hidden).map((e) => e.dataset.state), ["starting"]);
});

test("the theme is the system's, also as that changes", () => {
  const element = { dataset: {} };
  const dark = { matches: true, addEventListener: (_, run) => (dark.change = run) };
  new Function("document", "matchMedia", read("theme.js"))({ documentElement: element }, (query) => (assert.equal(query, "(prefers-color-scheme: dark)"), dark));
  assert.deepEqual([element.className, element.dataset.theme], ["dark", "dark"]);
  dark.matches = false;
  dark.change();
  assert.deepEqual([element.className, element.dataset.theme], ["light", "light"]);
});

test("the page asks for its own files alone, and has no script of its own in it", () => {
  const root = parse(read("index.html"));
  const asked = root.all().flatMap((e) => (e.tag === "a" ? [] : [e.attributes.src, e.attributes.href])).filter(Boolean);
  for (const [, url] of read("page.css").matchAll(/url\(([^)]*)\)/g)) asked.push(url.replace(/^"|"$/g, ""));
  assert.ok(asked.includes("logo-dark.svg") && asked.includes("inter.woff2"), asked.join(" "));
  for (const name of asked) assert.ok(name.startsWith("data:") || read(name).length > 0, name);
  for (const script of root.querySelectorAll("script")) assert.equal(script.text(), "");
  assert.ok(root.all().every((e) => Object.keys(e.attributes).every((name) => !name.startsWith("on"))));
});
