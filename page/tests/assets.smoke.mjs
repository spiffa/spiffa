// The asset list in headless Chromium against a seeded server of its own (ui-spec.md sections 10 and 11):
// the table, its tabs, parts and search, live updates over the socket and, with the socket cut, by polling, and rows
// that come in above the others or move up live.
//   node page/tests/assets.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots of the
// list go to page/tests/out/, to be looked at against the spec.
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { CHROMIUM, notOk, ok, OUT, playwright, seedCodeReview, sleep, startServer } from "./harness.mjs";

// the test server's ports, never the real 7531 and 7532; nothing listens on DEAD, cloudflared's metrics and
// where a cut socket goes. The smoke tests keep to 7741-7753, which no Go test uses: the Go tests listen on ports
// the OS gives (its ephemeral range, 32768-60999 on Linux)
const PORT = 7741;
const TUNNEL_PORT = 7742;
const DEAD = 7743;
const BASE = `http://127.0.0.1:${PORT}`;
// the search this test makes the server fail
const FAILING = /\/api\/assets\?q=story(&|$)/;

let server;
let browser;
try {
  server = await startServer("assets-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: DEAD });
  const { bin, files, owner } = server;

  // A repository with a branch to review, and agents' work in its project: char-06 with a part, and a story
  const inRepo = seedCodeReview(server);
  // a 1×1 PNG
  writeFileSync(join(files, "hero.png"), Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==", "base64"));
  writeFileSync(join(files, "head.glb"), "glTF");
  writeFileSync(join(files, "story.md"), "# The story\n");
  const publish = (...args) => inRepo(bin, "publish", ...args);
  publish("char-06", "--kind", "image", "--name", "Hero 06", "--file", `image=${join(files, "hero.png")}`, "--as", "claude-code");
  publish("char-06", "--file", `image=${join(files, "hero.png")}`, "--note", "the cap", "--as", "claude-code");
  publish("char-06/head", "--kind", "model", "--name", "Hero 06 head", "--file", `model=${join(files, "head.glb")}`, "--as", "claude-code");
  publish("story", "--kind", "text", "--name", "The story", "--file", `text=${join(files, "story.md")}`, "--as", "codex");
  await owner("POST", "/api/assets/story/-/versions/1/verdict", { value: "approved" });

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  // a switch that cuts the page's sockets, and sends the new ones where nothing answers, as a network without them
  await context.addInitScript((dead) => {
    const Socket = window.WebSocket;
    const open = new Set();
    let cut = false;
    window.spiffaSockets = {
      // sockets that closed without having opened: failed connects
      failed: 0,
      cut() {
        cut = true;
        for (const s of open) s.close();
      },
      restore() {
        cut = false;
      },
    };
    window.WebSocket = class extends Socket {
      constructor(url, protocols) {
        super(cut ? `ws://127.0.0.1:${dead}/` : url, protocols);
        open.add(this);
        let opened = false;
        this.addEventListener("open", () => (opened = true));
        this.addEventListener("close", () => {
          open.delete(this);
          if (!opened) window.spiffaSockets.failed += 1;
        });
      }
    };
  }, DEAD);
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  // the cut sockets' failures, and the search failed on purpose, are this test's own doing
  page.on(
    "console",
    (m) => m.type() === "error" && !m.text().includes(`:${DEAD}/`) && !FAILING.test(m.location().url) && problems.push(m.text()),
  );
  let polls = 0;
  page.on("request", (r) => r.url().startsWith(`${BASE}/api/events`) && polls++);

  const row = (name) => page.locator("tbody tr", { has: page.getByRole("link", { name, exact: true }) });
  const names = () => page.locator("tbody tr a").allTextContents();

  // the list of the repository "game", where the assets were published
  await page.goto(`${BASE}/p/${await server.handle(join(server.home, "game"))}/`);
  await row("Hero 06").waitFor();
  const tab = page.getByRole("tab", { name: /^Waiting for you/ });
  if ((await tab.getAttribute("aria-selected")) !== "true") throw new Error("the list did not open on Waiting for you");
  let shown = await names();
  if (shown.join("|") !== "Hero 06|Hero 06 head|hero-shader") throw new Error(`waiting for you: ${shown}`);
  ok("the list opens on Waiting for you: the versions in review, the approved story left out");

  if ((await row("Hero 06 head").locator("td div").first().getAttribute("class")).split(" ").includes("ps-7") !== true) {
    throw new Error("char-06/head is not indented under char-06");
  }
  const hero = (await row("Hero 06").innerText()).replace(/\s+/g, " ");
  if (!hero.includes("v2 · just now · Claude Code In review 0")) throw new Error(`the char-06 row: ${hero}`);
  ok("char-06/head follows char-06, indented; a row tells its latest version, status and threads");

  await page.getByRole("tab", { name: /^All/ }).click();
  await row("The story").waitFor();
  if (new URL(page.url()).searchParams.get("tab") !== "all") throw new Error(`the address ${page.url()}`);
  if (!(await row("The story").innerText()).includes("Approved")) throw new Error("the story is not approved");
  await page.getByRole("searchbox", { name: "Search assets" }).fill("story");
  await page.waitForFunction(() => document.querySelectorAll("tbody tr").length === 1);
  shown = await names();
  if (shown.join("|") !== "The story" || new URL(page.url()).searchParams.get("q") !== "story") throw new Error(`searching story: ${shown}, ${page.url()}`);
  await page.getByRole("searchbox", { name: "Search assets" }).fill("zebra");
  await page.getByRole("heading", { name: "No assets match “zebra”" }).waitFor();
  await page.getByRole("searchbox", { name: "Search assets" }).fill("");
  await row("Hero 06").waitFor();
  ok("All lists every asset; a search asks the server, keeps ?q= and ?tab= in the address, and says when nothing matches");

  // a search the server fails after a list showed: its message in place of the earlier rows, until one gets through
  await page.route(FAILING, (route) => route.fulfill({ status: 500, contentType: "application/json", body: '{"error":"database is locked"}' }));
  await page.getByRole("searchbox", { name: "Search assets" }).fill("story");
  await page.getByRole("heading", { name: "Couldn't load the assets" }).waitFor();
  await page.getByText("Database is locked.").waitFor();
  if ((await page.locator("tbody tr").count()) !== 0) throw new Error("the earlier rows stayed under the failed search");
  await page.unroute(FAILING);
  await page.getByRole("button", { name: "Try again" }).click();
  await page.waitForFunction(() => document.querySelectorAll("tbody tr").length === 1);
  if ((await names()).join("|") !== "The story") throw new Error(`searching story again: ${await names()}`);
  await page.getByRole("searchbox", { name: "Search assets" }).fill("");
  await row("Hero 06").waitFor();
  ok("a failed search shows the server's message in place of the earlier rows, and Try again brings the answer");

  // live: an owner's thread awaits the agent, and the list says so without a reload
  await page.evaluate(() => (window.notReloaded = true));
  const waiting = async (name, n, within) => {
    const start = Date.now();
    await row(name).getByText(`${n} waiting for agent`).waitFor({ timeout: within });
    if (!(await page.evaluate(() => window.notReloaded))) throw new Error("the page reloaded");
    return Date.now() - start;
  };
  await owner("POST", "/api/assets/char-06/-/threads", { body: "the cap is too red" });
  ok(`an owner's comment shows as 1 waiting for agent in ${await waiting("Hero 06", 1, 2000)} ms, over the socket`);

  // the socket cut: the warning comes after 2 failed connects, not after the first, and polling keeps the list current
  const cutAt = Date.now();
  polls = 0;
  await page.evaluate(() => window.spiffaSockets.cut());
  await page.waitForFunction(() => window.spiffaSockets.failed === 1, null, { timeout: 5000 });
  await sleep(300);
  if (await page.getByText("Retrying every 4 seconds.").isVisible()) throw new Error("the warning shows after the first failed connect");
  await page.getByText("Retrying every 4 seconds.").waitFor({ timeout: 10000 });
  await page.getByText("Live updates are paused").waitFor();
  ok(`with the socket cut the warning shows after ${Date.now() - cutAt} ms`);
  mkdirSync(OUT, { recursive: true });
  await page.screenshot({ path: join(OUT, "assets-1440-polling.png") });
  await owner("POST", "/api/assets/char-06/-/threads", { body: "and the brim" });
  const polled = await waiting("Hero 06", 2, 6000);
  if (polls < 1) throw new Error("no poll of /api/events");
  ok(`polling (${polls} polls) shows the next comment as 2 waiting for agent in ${polled} ms`);

  // the socket back: live comes back by itself
  await page.evaluate(() => window.spiffaSockets.restore());
  await page.getByText("Retrying every 4 seconds.").waitFor({ state: "detached", timeout: 12000 });
  await owner("POST", "/api/assets/char-06/head/-/threads", { body: "the ears" });
  ok(`live again: the warning goes, and a comment on the part shows in ${await waiting("Hero 06 head", 1, 2000)} ms`);

  // live rows that come in above the others and move up: a new asset on top, then char-06 with its part above it
  const order = async (want, within) => {
    const shown = () => [...document.querySelectorAll("tbody tr a")].map((a) => a.textContent).join("|");
    await page.waitForFunction(`(${shown})() === ${JSON.stringify(want)}`, null, { timeout: within }).catch(async () => {
      throw new Error(`the rows read ${await page.evaluate(shown)}, not ${want}; the console: ${problems.join(" | ")}`);
    });
  };
  publish("char-08", "--kind", "image", "--name", "Hero 08", "--file", `image=${join(files, "hero.png")}`, "--as", "claude-code");
  await order("Hero 08|The story|Hero 06|Hero 06 head|hero-shader", 3000);
  publish("char-06", "--file", `image=${join(files, "hero.png")}`, "--note", "the brim", "--as", "claude-code");
  await order("Hero 06|Hero 06 head|Hero 08|The story|hero-shader", 3000);
  if (!(await page.evaluate(() => window.notReloaded))) throw new Error("the page reloaded");
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("a new asset shows on top and an updated one moves up, live, with a clean console");

  await page.screenshot({ path: join(OUT, "assets-1440-dark.png"), fullPage: true });
  // each after the theme's colours have eased in
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await page.screenshot({ path: join(OUT, "assets-1440-light.png"), fullPage: true });
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await page.screenshot({ path: join(OUT, "assets-390-dark.png"), fullPage: true });
  ok(`screenshots in ${OUT}`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
