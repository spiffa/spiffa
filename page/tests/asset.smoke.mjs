// The asset page in headless Chromium against a seeded server of its own (ui-spec.md sections 4 to 9 and 13 to 15):
// an image's versions and its address, a comment, a request for changes and an agent's reply shown live, a reply whose
// answer was lost sent again as one comment (and as a reply of its own once its text changed), the page's frame and an
// open reply kept while another version loads, comparing with a linked asset, a code review's diff and commits, a
// version's late answer dropped, the verdicts' split button in each state (Approve, Approved, Changes requested, Declined) and its menu, and
// Archive with its confirm and Bring back, an asset's first version shown as it comes, pairing a device remotely
// listener, with a fake cloudflared metrics server naming the tunnel's host, also from a tab on the pairing screen
// already, and a pairing link too long for a QR code.
//   node page/tests/asset.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go
// to page/tests/out/, to be looked at against the spec.
import { copyFileSync, mkdirSync, writeFileSync } from "node:fs";
import { request } from "node:http";
import { join } from "node:path";
import { crc32, deflateSync } from "node:zlib";
import { CHROMIUM, fakeTunnel, fixtures, launch, notOk, ok, OUT, pairDevice, playwright, seedCodeReview, sleep, startServer } from "./harness.mjs";

// the test server's ports, never the real 7531 and 7532, and cloudflared's metrics, which this test fakes; the
// smoke tests keep to 7741-7753, which no Go test uses (they listen on ports the OS gives)
const PORT = 7751;
const TUNNEL_PORT = 7752;
const METRICS = 7753;
const BASE = `http://127.0.0.1:${PORT}`;
// the replies this test cuts off on their way back
const REPLIES = /\/api\/threads\/[^/]+\/comments(\?|$)/;

// a w×h PNG shaded from one colour to a lighter one, so the screenshots show a picture
function png(w, h, [r, g, b]) {
  const chunk = (type, data) => {
    const body = Buffer.concat([Buffer.from(type), data]);
    const out = Buffer.alloc(body.length + 8);
    out.writeUInt32BE(data.length, 0);
    body.copy(out, 4);
    out.writeUInt32BE(crc32(body), body.length + 4);
    return out;
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(w, 0);
  header.writeUInt32BE(h, 4);
  header[8] = 8; // bits per channel
  header[9] = 2; // RGB
  const rows = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      const light = 0.55 + (0.45 * (x + y)) / (w + h);
      const at = y * (w * 3 + 1) + 1 + x * 3;
      rows[at] = r * light;
      rows[at + 1] = g * light;
      rows[at + 2] = b * light;
    }
  }
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(rows)), chunk("IEND", Buffer.alloc(0))]);
}

// a request to the remote listener as a paired device's browser sends it, which fetch could not (its Origin)
function remotely(method, path, body) {
  return new Promise((resolve, reject) => {
    const data = JSON.stringify(body);
    const req = request(
      { host: "127.0.0.1", port: TUNNEL_PORT, method, path, headers: { Host: TUNNEL, Origin: `http://${TUNNEL}`, "X-Spiffa": "1", "Content-Type": "application/json" } },
      (res) => {
        let text = "";
        res.on("data", (d) => (text += d));
        res.on("end", () => resolve({ status: res.statusCode, text }));
      },
    );
    req.on("error", reject);
    req.end(data);
  });
}

// cloudflared's metrics, faked, and the quick tunnel's host they name: the test's tunnel listener, which the browser
// reaches as is
let metrics;
let TUNNEL;
let server;
let browser;
try {
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  TUNNEL = metrics.tunnel;
  server = await startServer("asset-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const { bin, files, owner } = server;
  // the query that publishes into the project of the server's home, a folder of its own; without it a token's publish
  // is in no project
  const IN_HOME = `?project=${encodeURIComponent(server.home)}`;

  // a code review, and an image with two versions and a draft, published by Claude Code with its token, and a part
  const inRepo = seedCodeReview(server);
  const { token } = await owner("POST", "/api/tokens", { agent: "claude-code" });
  const agent = async (method, path, body) => {
    const res = await fetch(BASE + path, { method, headers: { "Content-Type": "application/json", "X-Spiffa": "1", Authorization: `Bearer ${token}` }, body: JSON.stringify(body) });
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
    return res.json();
  };
  for (const [name, colour] of [
    ["hero-v1.png", [70, 110, 200]],
    ["hero-v2.png", [220, 120, 60]],
    ["hero-v3.png", [90, 170, 110]],
  ]) {
    writeFileSync(join(files, name), png(480, 320, colour));
  }
  writeFileSync(join(files, "head.glb"), "glTF");
  const image = (name) => [{ path: join(files, name), role: "image" }];
  await agent("POST", "/api/assets/char-06/-/versions", { kind: "image", name: "Hero 06", files: image("hero-v1.png"), note: "First pass at the hero." });
  await agent("POST", "/api/assets/char-06/-/versions", {
    files: image("hero-v2.png"),
    note: "The cap is smaller now.\nThe brim is darker.",
    source: { tool: "blender 4.2", build: "hero-rig 7" },
  });
  await agent("POST", "/api/assets/char-06/-/versions", { files: image("hero-v3.png"), note: "Trying green.", draft: true });
  inRepo(bin, "publish", "char-06/head", "--kind", "model", "--name", "Hero 06 head", "--file", `model=${join(files, "head.glb")}`, "--link", "part_of=char-06", "--as", "claude-code");
  // a text linked to the head, which a comparison shows beside its viewer
  writeFileSync(join(files, "brief.txt"), "Keep the cap small.\n");
  inRepo(bin, "publish", "head-brief", "--kind", "text", "--name", "Head brief", "--file", `text=${join(files, "brief.txt")}`, "--link", "related=char-06/head", "--as", "claude-code");

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  const watch = (p) => {
    p.on("pageerror", (e) => problems.push(e.message));
    // the replies cut off on purpose are this test's own doing
    p.on("console", (m) => m.type() === "error" && !REPLIES.test(m.location().url) && problems.push(m.text()));
  };
  watch(page);
  mkdirSync(OUT, { recursive: true });

  // the image: v2, the newest that is not a draft, is shown and marked latest
  await page.goto(`${BASE}/a/char-06`);
  await page.getByRole("heading", { level: 1, name: "Hero 06" }).waitFor();
  // the version picker, the first Select (the 2D viewer's Channels Select is below it)
  const picker = page.locator('[data-slot="select-trigger"]').first();
  if ((await picker.innerText()).trim() !== "v2") throw new Error(`the picker shows ${await picker.innerText()}`);
  await picker.click();
  const option = (v) => page.getByRole("option", { name: new RegExp(`^${v} `) });
  if (!(await option("v2").innerText()).includes("latest")) throw new Error(`v2's row: ${await option("v2").innerText()}`);
  if (await option("v3").count()) throw new Error("the draft is listed before Drafts is on");
  await page.getByText("Drafts", { exact: true }).click();
  await option("v3").waitFor();
  if (!(await option("v3").innerText()).includes("Draft")) throw new Error(`v3's row: ${await option("v3").innerText()}`);
  await page.screenshot({ path: join(OUT, "asset-picker-1440-dark.png") });
  ok("an image opens on v2, marked latest; the draft v3 is listed once Drafts is on");

  // v1 through the picker: its own address, without a reload
  await page.evaluate(() => (window.notReloaded = true));
  await option("v1").click();
  await page.waitForURL(`${BASE}/p/-/a/char-06/v/1`);
  await page.getByText("First pass at the hero.").waitFor();
  if ((await picker.innerText()).trim() !== "v1" || !(await page.evaluate(() => window.notReloaded))) throw new Error("v1 is not shown in place");
  await picker.click();
  await option("v2").click();
  await page.waitForURL(`${BASE}/p/-/a/char-06/v/2`);
  ok("picking v1 goes to /a/char-06/v/1 without a reload, and v2 back to /v/2");

  // the verdicts' split button (section 13): its main part, and its arrow, "More decisions", whose menu holds the others
  const verdictMain = (name) => page.getByRole("group", { name: "Verdict" }).getByRole("button", { name, exact: true });
  const moreDecisions = page.getByRole("button", { name: "More decisions", exact: true });
  const decide = async (item) => {
    await moreDecisions.click();
    await page.getByRole("menu", { name: "More decisions" }).getByRole("menuitem", { name: item, exact: true }).click();
  };
  // a state of it: the main part's words and colour (a token: the primary's accent, or the verdict's soft colour, on
  // the arrow too) and the menu's items, read with the keyboard: Enter on the arrow opens it on its first item, the
  // arrow keys go through them, and Escape closes it, focus back on the arrow
  const verdictState = async (label, token, items) => {
    const main = verdictMain(label);
    await main.waitFor({ timeout: 3000 });
    if ((await page.getByRole("group", { name: "Verdict" }).getByRole("button").count()) !== 2) throw new Error(`${label}: the group is not two parts`);
    await sleep(400); // a colour easing into the state's
    const colours = await main.evaluate((b, token) => {
      const probe = document.createElement("span");
      probe.style.background = `var(${token})`;
      document.body.append(probe);
      const want = getComputedStyle(probe).backgroundColor;
      probe.remove();
      const arrow = b.parentElement.querySelector('[aria-label="More decisions"]');
      return { main: getComputedStyle(b).backgroundColor, arrow: getComputedStyle(arrow).backgroundColor, want };
    }, token);
    if (colours.main !== colours.want || colours.arrow !== colours.want) throw new Error(`${label} is drawn ${colours.main} / ${colours.arrow}, not ${token} ${colours.want}`);
    await moreDecisions.focus();
    await page.keyboard.press("Enter");
    const menu = page.getByRole("menu", { name: "More decisions" });
    await menu.waitFor();
    const got = await menu.getByRole("menuitem").allInnerTexts();
    if (got.join("|") !== items.join("|")) throw new Error(`${label}'s menu offers ${got.join(", ")}, not ${items.join(", ")}`);
    const focused = [];
    for (const _ of items) {
      focused.push(await page.evaluate(() => document.activeElement.textContent.trim()));
      await page.keyboard.press("ArrowDown");
    }
    if (focused.join("|") !== items.join("|")) throw new Error(`${label}'s menu by keyboard goes ${focused.join(", ")}`);
    await page.keyboard.press("Escape");
    await menu.waitFor({ state: "detached" });
    if (!(await moreDecisions.evaluate((b) => b === document.activeElement))) throw new Error(`${label}'s menu left focus off the arrow`);
    const names = [label, ...items, ...(await page.getByRole("group", { name: "Verdict" }).getByRole("button").evaluateAll((bs) => bs.map((b) => b.getAttribute("aria-label") ?? b.textContent)))];
    if (names.some((n) => /review/i.test(n))) throw new Error(`a verdict control is labelled Review: ${names.join(", ")}`);
  };

  // a general comment, waiting for the agent
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.getByRole("textbox", { name: "Add a comment" }).fill("The cap is too red.");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  const thread = page.locator("article[data-thread]", { hasText: "The cap is too red." });
  await thread.getByText("Waiting for agent").waitFor();
  ok("a general comment shows as a thread waiting for the agent");

  // Request changes with a summary, from the split button's menu: the Status chip follows live
  await decide("Request changes");
  await page.getByRole("textbox", { name: "Summary" }).fill("Make the cap darker, and keep the brim.");
  const asked = Date.now();
  await page.getByRole("dialog").getByRole("button", { name: "Request changes" }).click();
  await page.locator("dl").getByText("Changes requested").waitFor({ timeout: 3000 });
  await page.getByText("You requested changes on v2").waitFor();
  ok(`Request changes with a summary: the Status chip says so in ${Date.now() - asked} ms, and Conversation lists it`);

  // a reply whose answer is lost on its way back: Try again sends the same clientId, and the thread gets one reply
  let cut = 0;
  await page.route(REPLIES, async (route) => {
    if (cut++ > 0) return route.continue();
    await route.fetch();
    return route.abort("failed");
  });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply" }).fill("And the brim, a little.");
  await thread.getByRole("button", { name: "Reply", exact: true }).last().click();
  await page.getByRole("button", { name: "Try again" }).click();
  await thread.locator("[data-comment]", { hasText: "And the brim, a little." }).waitFor();
  await page.unroute(REPLIES);
  const [stored] = (await owner("GET", "/api/assets/char-06/-/threads")).filter((t) => t.comments[0].body === "The cap is too red.");
  if (cut !== 2 || stored.comments.length !== 2) throw new Error(`${cut} sends made ${stored.comments.length - 1} replies`);
  ok("a reply whose answer was lost, sent again by Try again, is one reply: the same clientId");

  // the same, but the owner changes the text before Try again: the change is a reply of its own, never dropped for the
  // reply that landed (U13)
  const replies = async () => (await owner("GET", "/api/assets/char-06/-/threads")).find((t) => t.id === stored.id).comments.map((c) => c.body);
  const clientIds = [];
  cut = 0;
  await page.route(REPLIES, async (route) => {
    clientIds.push(route.request().postDataJSON().clientId);
    if (cut++ > 0) return route.continue();
    await route.fetch();
    return route.abort("failed");
  });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply" }).fill("The ear too.");
  await thread.getByRole("button", { name: "Reply", exact: true }).last().click();
  await page.getByRole("button", { name: "Try again" }).waitFor();
  await thread.getByRole("textbox", { name: "Reply" }).fill("The ear too, and the nose.");
  await page.getByRole("button", { name: "Try again" }).click();
  await thread.locator("[data-comment]", { hasText: "The ear too, and the nose." }).waitFor({ timeout: 5000 });
  await page.unroute(REPLIES);
  const changed = await replies();
  if (clientIds.length !== 2 || clientIds[0] === clientIds[1] || !changed.includes("The ear too.") || !changed.includes("The ear too, and the nose.")) {
    throw new Error(`the clientIds ${clientIds}, the replies ${changed}`);
  }
  ok("a reply whose answer was lost and whose text changed before Try again goes as a reply of its own, with a new clientId");

  // another version on its way: the header, the side panel and the title stay, and an open reply whose answer was lost
  // keeps its text and goes again from the composer drawn again as the same comment
  cut = 0;
  await page.route(REPLIES, async (route) => {
    if (cut++ > 0) return route.continue();
    await route.fetch();
    return route.abort("failed");
  });
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply" }).fill("Kept across versions.");
  await thread.getByRole("button", { name: "Reply", exact: true }).last().click();
  await page.getByRole("button", { name: "Try again" }).waitFor();
  const V1 = /\/api\/assets\/char-06\/-\/versions\/1(\?|$)/;
  let letV1Through;
  const v1Held = new Promise((resolve) => (letV1Through = resolve));
  await page.route(V1, async (route) => {
    await v1Held;
    await route.continue();
  });
  await picker.click();
  await option("v1").click();
  await page.waitForURL(`${BASE}/p/-/a/char-06/v/1`);
  await page.locator('main[aria-busy="true"]').waitFor();
  const shell = {
    header: await page.locator("header").isVisible(),
    panel: await page.getByRole("navigation", { name: "Asset" }).isVisible(),
    title: await page.getByRole("heading", { level: 1, name: "Hero 06" }).isVisible(),
  };
  // once the picker's popover and the toast have faded out
  await sleep(500);
  await page.screenshot({ path: join(OUT, "asset-switch-1440-dark.png") });
  letV1Through();
  await page.getByText("First pass at the hero.").waitFor();
  await page.unroute(V1);
  if (!shell.header || !shell.panel || !shell.title) throw new Error(`while v1 loaded: ${JSON.stringify(shell)}`);
  const kept = thread.getByRole("textbox", { name: "Reply" });
  if ((await kept.inputValue()) !== "Kept across versions.") throw new Error(`the reply reads ${await kept.inputValue()}`);
  await page.getByRole("button", { name: "Try again" }).waitFor({ state: "detached", timeout: 3000 });
  await thread.getByRole("button", { name: "Reply", exact: true }).last().click();
  await kept.waitFor({ state: "detached" });
  await page.unroute(REPLIES);
  const sentTwice = (await replies()).filter((b) => b === "Kept across versions.").length;
  if (cut !== 2 || sentTwice !== 1) throw new Error(`${cut} sends made ${sentTwice} replies`);
  await picker.click();
  await option("v2").click();
  await page.getByText("The cap is smaller now.").waitFor();
  ok("while v1 loads the header, the side panel and the title stay; the open reply keeps its text, and its lost send goes again as one reply");

  // the agent's answer comes live, and the thread no longer waits for it
  const replied = Date.now();
  await agent("POST", `/api/threads/${stored.id}/comments`, { body: "Darker in v3." });
  await thread.getByText("Darker in v3.").waitFor({ timeout: 2000 });
  await thread.getByText("Waiting for agent").waitFor({ state: "detached" });
  if (!(await page.evaluate(() => window.notReloaded))) throw new Error("the page reloaded");
  ok(`the agent's reply shows in ${Date.now() - replied} ms without a reload, and the thread stops waiting for it`);

  // a thread's address opens Conversation with the thread in view
  await page.getByRole("tab", { name: /^Review/ }).click();
  await page.goto(`${BASE}/a/char-06/v/2#t-${stored.id.slice(0, 8)}`);
  await thread.waitFor();
  if ((await page.getByRole("tab", { name: /^Conversation/ }).getAttribute("aria-selected")) !== "true") throw new Error("a thread's address did not open Conversation");
  ok("a thread's address, #t-<id8>, opens Conversation with the thread");

  // each after the theme's colours have eased in, from the top, where the sticky header and side panel are
  await page.evaluate(() => scrollTo(0, 0));
  await page.screenshot({ path: join(OUT, "asset-1440-dark.png"), fullPage: true });
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await page.screenshot({ path: join(OUT, "asset-1440-light.png"), fullPage: true });
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.getByRole("tab", { name: /^Review/ }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await page.screenshot({ path: join(OUT, "asset-390-dark.png"), fullPage: true });
  const phone = await page.evaluate(() => ({
    sideways: document.documentElement.scrollWidth > innerWidth,
    tabsTop: document.querySelector('[role="tablist"]').getBoundingClientRect().top,
  }));
  if (phone.sideways || phone.tabsTop > 844 * 0.6) throw new Error(`at 390 px: ${JSON.stringify(phone)}`);
  await page.getByRole("button", { name: "Details" }).waitFor();
  ok(`screenshots in ${OUT}; at 390 px the details fold away, the tabs start ${Math.round(phone.tabsTop)} px down, nothing scrolls sideways`);

  // compared with v1: Review shows both in the 2D viewer's panels, and the address keeps it (p2 names v1's picture)
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^v1/ }).click();
  await page.waitForURL((url) => url.pathname === "/p/-/a/char-06/v/2" && url.searchParams.get("panels") === "2" && url.searchParams.get("p2") === "char-06~1~image~~hero-v1.png");
  await page.getByText("Comparing with v1").waitFor();
  await page.locator('[data-panel="A"][data-phase="ready"]').waitFor();
  await page.locator('[data-panel="B"][data-phase="ready"]').waitFor();
  await sleep(300);
  await page.screenshot({ path: join(OUT, "asset-compare-1440-dark.png") });
  ok("Compare with v1 shows both versions side by side in the 2D viewer's panels, at p2=char-06~1~image~~hero-v1.png");

  // a linked asset compared at its newest version: Change marks its row as the one compared. char-06/head is a model and
  // char-06 an image, which opens as the viewer's panel B, its picture fitted (p2); a linked text shows beside the
  // viewer at vs
  await page.goto(`${BASE}/a/char-06/head`);
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^char-06/ }).click();
  // char-06 is in no project, char-06/head in game: the other asset is named with its project, -:char-06
  await page.waitForURL((url) => url.searchParams.get("p2") === "-:char-06~2~image~~hero-v2.png" && url.searchParams.get("panels") === "2" && !url.searchParams.has("vs"));
  await page.getByText("Comparing with char-06 (no project) v2").waitFor();
  // drawn as a 2D panel draws it (image/Panels.jsx FittedPicture)
  await page.locator('[data-panel="B"] [data-picture="image: hero-v2.png"] [data-phase="ready"]').waitFor();
  await page.getByRole("button", { name: "Change", exact: true }).click();
  await page.getByRole("option", { name: /^char-06/ }).getByText("Comparing", { exact: true }).waitFor({ timeout: 3000 });
  await page.getByRole("option", { name: /^head-brief/ }).click();
  await page.waitForURL((url) => url.searchParams.get("vs") === "head-brief@1" && !url.searchParams.has("p2") && !url.searchParams.has("panels"));
  await page.getByText("Comparing with head-brief v1").waitFor();
  await page.locator('section[aria-label^="head-brief v1 · "]').getByText("Keep the cap small.").waitFor();
  await page.locator('section[aria-label^="v1 · "]').getByRole("heading", { name: "head.glb" }).waitFor();
  if (await page.locator('[data-panel="B"]').count()) throw new Error("head-brief v1 (a text) compared with the model opened the viewer's panel B");
  ok("a linked asset compared at its newest version is marked as compared in Change; on a model a linked image's version opens as panel B, its picture by its name (p2=-:char-06~2~image~~hero-v2.png, char-06 being in no project), and a linked text's shows beside the viewer, at ?vs=head-brief@1");

  // with 2 panels, a panel's source offers the model's own versions and the linked image's, and no version of a linked
  // asset of another kind
  // char-06, in no project, is read by its project and slug, -:char-06
  const linkedRead = page.waitForResponse((r) => decodeURIComponent(new URL(r.url()).pathname) === "/api/assets/-:char-06");
  await page.goto(`${BASE}/a/char-06/head?panels=2`);
  const reviewTab = page.getByRole("tab", { name: /^Review/ });
  if ((await reviewTab.getAttribute("aria-selected")) !== "true") await reviewTab.click();
  await linkedRead;
  await sleep(300);
  // head.glb is no model three can read: each panel's card that says so lies over its header, so the keys open it
  await page.locator('[data-panel="B"] [data-slot="select-trigger"]').focus();
  await page.keyboard.press("Enter");
  const sources = (await page.getByRole("listbox", { name: "Panel B sources" }).getByRole("option").allInnerTexts()).map((t) => t.trim());
  await page.keyboard.press("Escape");
  if (!sources.some((t) => t.startsWith("v1")) || !sources.some((t) => t.startsWith("char-06 (no project) v2")) || sources.some((t) => t.includes("head-brief"))) {
    throw new Error(`panel B's sources: ${JSON.stringify(sources)}`);
  }
  ok("with 2 panels a panel's source offers the model's versions and char-06's, an image's, and no version of head-brief, a text");

  // following the newest: a version published later is offered, not forced
  await page.goto(`${BASE}/a/char-06`);
  await page.getByRole("heading", { level: 1, name: "Hero 06" }).waitFor();
  await agent("POST", "/api/assets/char-06/-/versions", { files: image("hero-v3.png"), note: "Green after all.", answers: [stored.id] });
  await page.getByText("v4 is the newest version").waitFor({ timeout: 3000 });
  if ((await picker.innerText()).trim() !== "v2") throw new Error("the page moved to v4 by itself");
  await page.getByRole("button", { name: "Show v4" }).click();
  await page.getByText("Green after all.").waitFor();
  if ((await picker.innerText()).trim() !== "v4" || new URL(page.url()).pathname !== "/p/-/a/char-06") throw new Error(`after Show v4: ${page.url()}`);
  ok("a version published while v2 is followed shows the banner, and Show v4 shows it in place");

  // candidates: Pick in the side panel takes one with a comment, and Approve asks which one first. Hero 07 and Hero 08
  // are in the project of the server's home, whose asset list (/p/<handle>/) the archive below reads
  await agent("POST", `/api/assets/char-07/-/versions${IN_HOME}`, {
    kind: "image",
    name: "Hero 07",
    files: [
      { path: join(files, "hero-v1.png"), role: "variant:a" },
      { path: join(files, "hero-v2.png"), role: "variant:b" },
    ],
    note: "Two caps to choose from.",
  });
  await page.goto(`${BASE}/a/char-07`);
  const pick = page.getByRole("radiogroup", { name: "Pick" });
  await pick.getByText("B", { exact: true }).click();
  await page.getByRole("textbox", { name: "Comment (optional)" }).fill("B, but the ear is too low.");
  // the side panel's Pick: each of the 2D viewer's candidate panels has a Pick of its own once it is drawn
  await page.getByRole("navigation", { name: "Asset" }).getByRole("button", { name: "Pick", exact: true }).click();
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.getByText("You picked variant:b (hero-v2.png)").waitFor({ timeout: 3000 });
  await verdictState("Approve", "--accent", ["Request changes", "Decline"]);
  await verdictMain("Approve").click();
  const which = page.getByRole("dialog");
  await which.getByRole("heading", { name: "Which one do you approve?" }).waitFor();
  if (!(await which.getByRole("radio", { name: "B" }).isChecked())) throw new Error("Approve did not start from the last pick");
  await which.getByRole("button", { name: "Approve" }).click();
  await page.locator("dl").getByText("Approved").waitFor({ timeout: 3000 });
  await page.getByText("You approved v1").waitFor();
  if ((await page.getByText("You picked variant:b").count()) !== 1) throw new Error("approving the candidate picked last picked it again");
  ok("Pick takes candidate B with a comment, and Approve asks which candidate, starting from B, without picking it twice");

  // the verdict given shows on its control (section 13): Approved on success, Changes requested on warning, and a link
  // to the approved version from another one; each screenshot dark and light at 1440 px, and dark at 390 px
  const verdictShots = async (name) => {
    await page.evaluate(() => scrollTo(0, 0));
    await page.screenshot({ path: join(OUT, `verdict-${name}-1440-dark.png`) });
    await page.getByRole("radio", { name: "Light" }).click();
    await sleep(600);
    await page.screenshot({ path: join(OUT, `verdict-${name}-1440-light.png`) });
    await page.getByRole("radio", { name: "Dark" }).click();
    await page.setViewportSize({ width: 390, height: 844 });
    await sleep(600);
    await page.screenshot({ path: join(OUT, `verdict-${name}-390-dark.png`) });
    if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name} at 390 px scrolls sideways`);
    await page.setViewportSize({ width: 1440, height: 900 });
  };
  // the state's menu open, dark and light at 1440 px and dark at 390 px, with no sideways scroll
  const menuShots = async (name) => {
    const shot = async (file) => {
      await moreDecisions.click();
      await page.getByRole("menu", { name: "More decisions" }).waitFor();
      await sleep(400); // the menu's entrance
      await page.screenshot({ path: join(OUT, `verdict-${name}-menu-${file}.png`) });
      if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name}'s menu at ${file} scrolls sideways`);
      await page.keyboard.press("Escape");
      await page.getByRole("menu").waitFor({ state: "detached" });
    };
    await page.evaluate(() => scrollTo(0, 0));
    await shot("1440-dark");
    await page.getByRole("radio", { name: "Light" }).click();
    await sleep(600);
    await shot("1440-light");
    await page.setViewportSize({ width: 390, height: 844 });
    await sleep(600);
    await shot("390-light");
    await page.getByRole("radio", { name: "Dark" }).click();
    await sleep(600);
    await shot("390-dark");
    await page.setViewportSize({ width: 1440, height: 900 });
  };
  const approvedButton = verdictMain("Approved");
  await verdictState("Approved", "--success-soft", ["Request changes", "Decline"]);
  if (await page.getByRole("button", { name: "Approve", exact: true }).count()) throw new Error("an approved version still offers Approve");
  await menuShots("approved");
  await approvedButton.click();
  const approvedBy = page.getByRole("dialog");
  await approvedBy.getByRole("heading", { name: "v1 is approved" }).waitFor();
  const byText = await approvedBy.innerText();
  if (!/approved it (just now|\d+ seconds? ago)/.test(byText) || !byText.includes("picking B (hero-v2.png)")) throw new Error(`the approval's popover: ${byText}`);
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(400); // the popover's entrance
  await page.screenshot({ path: join(OUT, "verdict-approved-popover-1440-dark.png") });
  await page.keyboard.press("Escape");
  await approvedBy.waitFor({ state: "detached" });
  await verdictShots("approved");
  if (await page.getByRole("link", { name: /is approved$/ }).count()) throw new Error("the approved version links to itself");
  ok("an approved version's split button reads Approved on the success colour, opens who approved it, when, and the pick, and its menu offers Request changes and Decline");

  // another version of it: Approve stays, and a quiet link names v1 as approved and shows it in place
  await agent("POST", `/api/assets/char-07/-/versions${IN_HOME}`, { files: [{ path: join(files, "hero-v3.png"), role: "image" }], note: "One cap." });
  await page.goto(`${BASE}/a/char-07`);
  const hint = page.getByRole("link", { name: "v1 is approved" });
  await hint.waitFor({ timeout: 3000 });
  await verdictState("Approve", "--accent", ["Request changes", "Decline"]);
  const hintGap = await hint.evaluate((a) => document.querySelector('[aria-label="Verdict"]').getBoundingClientRect().left - a.getBoundingClientRect().right);
  if (hintGap < 0 || hintGap > 16) throw new Error(`the hint sits ${hintGap} px from the group, not beside it`);
  await menuShots("none");
  await verdictShots("hint");
  await page.evaluate(() => (window.notReloaded = true));
  await hint.click();
  await page.waitForURL(`${BASE}/p/${await server.handle()}/a/char-07/v/1`);
  await approvedButton.waitFor();
  if (!(await page.evaluate(() => window.notReloaded))) throw new Error("the hint reloaded the page");
  ok("another version reads Approve on the accent colour, its menu Request changes and Decline, with a quiet “v1 is approved” link beside it that shows v1 in place");

  // v2 of char-06, whose changes were requested: Changes requested on warning, the summary in its popover
  await page.goto(`${BASE}/a/char-06/v/2`);
  const asked2 = verdictMain("Changes requested");
  await verdictState("Changes requested", "--warning-soft", ["Approve", "Decline"]);
  await menuShots("changes");
  await asked2.click();
  await page.getByRole("dialog").getByText("Make the cap darker, and keep the brim.").waitFor();
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(400); // the popover's entrance
  await page.screenshot({ path: join(OUT, "verdict-changes-popover-1440-dark.png") });
  await page.keyboard.press("Escape");
  await page.getByRole("dialog").waitFor({ state: "detached" });
  await verdictShots("changes");
  ok("a version whose changes were requested reads Changes requested on the warning colour, the summary in its popover, its menu Approve and Decline");

  // Decline with a reason: Declined on the danger colour, the reason in its popover; an approval after it replaces it
  await agent("POST", `/api/assets/char-08/-/versions${IN_HOME}`, { kind: "image", name: "Hero 08", files: image("hero-v1.png"), note: "A blue hero." });
  await page.goto(`${BASE}/a/char-08`);
  await verdictState("Approve", "--accent", ["Request changes", "Decline"]);
  // by keyboard: Enter on the arrow, ↓ to Decline, Enter; the popover takes focus, in its Reason
  await moreDecisions.focus();
  await page.keyboard.press("Enter");
  await page.getByRole("menu", { name: "More decisions" }).waitFor();
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  const declineDialog = page.getByRole("dialog");
  await declineDialog.getByRole("heading", { name: "Decline v1" }).waitFor();
  await sleep(300);
  if (!(await declineDialog.getByRole("textbox", { name: "Reason (optional)" }).evaluate((t) => t === document.activeElement))) {
    throw new Error(`Decline chosen by keyboard left focus on ${await page.evaluate(() => document.activeElement?.outerHTML.slice(0, 80))}`);
  }
  await declineDialog.getByRole("textbox", { name: "Reason (optional)" }).fill("Blue is the wrong direction.");
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(400); // the popover's entrance
  await page.screenshot({ path: join(OUT, "verdict-decline-popover-1440-dark.png") });
  await declineDialog.getByRole("button", { name: "Decline", exact: true }).click();
  const declinedButton = verdictMain("Declined");
  await declinedButton.waitFor({ timeout: 3000 });
  await page.locator("dl").getByText("Declined").waitFor();
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await page.getByText("You declined v1").waitFor();
  await page.getByText("Blue is the wrong direction.").first().waitFor();
  await verdictState("Declined", "--danger-soft", ["Approve", "Request changes"]);
  await menuShots("declined");
  await declinedButton.click();
  const declinedBy = page.getByRole("dialog");
  await declinedBy.getByRole("heading", { name: "v1 is declined" }).waitFor();
  const declinedText = await declinedBy.innerText();
  if (!/declined it (just now|\d+ seconds? ago)/.test(declinedText) || !declinedText.includes("Blue is the wrong direction.")) {
    throw new Error(`the decline's popover: ${declinedText}`);
  }
  await page.evaluate(() => scrollTo(0, 0));
  await sleep(400);
  await page.screenshot({ path: join(OUT, "verdict-declined-popover-1440-dark.png") });
  await page.keyboard.press("Escape");
  await declinedBy.waitFor({ state: "detached" });
  await verdictShots("declined");
  await decide("Approve");
  await verdictState("Approved", "--success-soft", ["Request changes", "Decline"]);
  if (await declinedButton.count()) throw new Error("the approval left Declined on screen");
  await page.locator("dl").getByText("Approved").waitFor();
  ok("Decline from the menu with a reason reads Declined on the danger colour, the reason in its popover and Conversation, its menu Approve and Request changes; Approve from it replaces it");

  // Archive, apart from the verdicts: it asks first; the archived asset leaves the list, and Bring back returns it
  const archiveButton = page.getByRole("button", { name: "Archive", exact: true });
  const gap = await archiveButton.evaluate((b) => {
    const group = document.querySelector('[aria-label="Verdict"]');
    return b.getBoundingClientRect().left - group.getBoundingClientRect().right;
  });
  if (gap < 20) throw new Error(`Archive sits ${gap} px after the verdicts, not apart`);
  await archiveButton.click();
  const confirm = page.getByRole("alertdialog");
  await confirm.getByRole("heading", { name: "Archive Hero 08?" }).waitFor();
  await confirm.getByText("It leaves the asset lists; its versions and threads stay.").waitFor();
  await sleep(400); // the dialog's entrance
  await page.screenshot({ path: join(OUT, "archive-dialog-1440-dark.png") });
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await confirm.waitFor({ state: "detached" });
  if ((await owner("GET", "/api/assets/char-08")).archived) throw new Error("Cancel archived the asset");
  await page.getByRole("radio", { name: "Light" }).click();
  await archiveButton.click();
  await sleep(600);
  await page.screenshot({ path: join(OUT, "archive-dialog-1440-light.png") });
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await confirm.waitFor({ state: "detached" });
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await archiveButton.click();
  await sleep(600);
  await page.screenshot({ path: join(OUT, "archive-dialog-390-dark.png") });
  await confirm.getByRole("button", { name: "Cancel" }).click();
  await confirm.waitFor({ state: "detached" });
  await page.setViewportSize({ width: 1440, height: 900 });
  await archiveButton.click();
  await confirm.getByRole("button", { name: "Archive", exact: true }).click();
  const bringBackButton = page.getByRole("button", { name: "Bring back", exact: true });
  await bringBackButton.waitFor({ timeout: 3000 });
  await page.getByText("Archived", { exact: true }).waitFor();
  await verdictShots("archived");
  const listed = async () => (await owner("GET", "/api/assets")).some((a) => a.slug === "char-08");
  if (await listed()) throw new Error("the archived asset is still listed");
  await page.goto(`${BASE}/p/${await server.handle()}/`);
  await page.getByRole("heading", { level: 1, name: "Assets" }).waitFor();
  await page.getByRole("tab", { name: /^All/ }).click();
  await page.getByRole("rowheader", { name: /Hero 07/ }).waitFor();
  if (await page.getByRole("rowheader", { name: /Hero 08/ }).count()) throw new Error("the list shows the archived asset");
  await page.goto(`${BASE}/a/char-08`);
  await bringBackButton.click();
  await archiveButton.waitFor({ timeout: 3000 });
  if (!(await listed())) throw new Error("Bring back left the asset out of the list");
  ok("Archive sits apart, asks first, and archives: the page shows Archived and Bring back, the list leaves it out; Bring back returns it");
  await page.goto(`${BASE}/a/char-07/v/1`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();

  // a picture attached to a comment shows under its text
  const shot = await fetch(`${BASE}/api/blobs?name=shot.png`, { method: "POST", headers: { "X-Spiffa": "1" }, body: png(240, 160, [200, 60, 90]) }).then((r) => r.json());
  await owner("POST", "/api/assets/char-07/-/threads", { body: "See the shot.", attachments: [{ hash: shot.hash }] });
  await page.locator("article[data-thread]", { hasText: "See the shot." }).locator(`img[src="/api/blobs/${shot.hash}"]`).waitFor({ timeout: 3000 });
  await page.evaluate(() => scrollTo(0, 0));
  await page.screenshot({ path: join(OUT, "asset-pick-1440-dark.png"), fullPage: true });
  ok("a picture attached to a comment shows under its text");

  // the code review, whose branch moved on since v1: the page's read records v2, with its diff and commits
  writeFileSync(join(server.home, "game", "shader.txt"), "paint\nmore paint\n");
  inRepo("git", "commit", "-q", "-am", "more paint");
  const [code] = await owner("GET", "/api/assets?kind=code");
  await page.goto(`${BASE}/a/${code.slug}`);
  await page.getByRole("tab", { name: /^Files changed/ }).click();
  await page.locator("article h2", { hasText: "shader.txt" }).waitFor();
  if ((await picker.innerText()).trim() !== "v2") throw new Error(`the code review shows ${await picker.innerText()}`);
  await page.getByRole("tab", { name: /^Commits/ }).click();
  await page.getByRole("rowheader", { name: "more paint" }).waitFor();
  await page.getByRole("rowheader", { name: "the hero shader" }).waitFor();
  ok("a code review records its moved branch as v2, with its diff in Files changed and its commits in Commits");

  // compared with v1: the address keeps ?from=v1, and Commits lists only what came since
  await page.getByRole("button", { name: "Compare", exact: true }).click();
  await page.getByRole("option", { name: /^v1/ }).click();
  await page.waitForURL((url) => url.search === "?from=v1");
  await page.getByText("Changes since v1").waitFor();
  await page.getByRole("rowheader", { name: "the hero shader" }).waitFor({ state: "detached" });
  await page.getByRole("rowheader", { name: "more paint" }).waitFor();
  await page.getByRole("tab", { name: /^Files changed/ }).click();
  await sleep(400);
  await page.screenshot({ path: join(OUT, "asset-code-1440-dark.png"), fullPage: true });
  ok("Compare from v1 keeps ?from=v1 in the address and shows only what came since");

  // a late answer for the version the reader left is dropped: v2's refresh comes back after v1 is on screen (U9)
  await page.goto(`${BASE}/a/char-06/v/2`);
  await page.getByText("The cap is smaller now.").waitFor();
  const held = [];
  let heldOne;
  const firstHeld = new Promise((resolve) => (heldOne = resolve));
  const V2 = /\/api\/assets\/char-06\/-\/versions\/2(\?|$)/;
  await page.route(V2, (route) => {
    held.push(route);
    heldOne();
  });
  await owner("POST", "/api/assets/char-06/-/threads", { body: "A late answer for v2." });
  await Promise.race([firstHeld, sleep(3000).then(() => Promise.reject(new Error("the live refresh did not read v2")))]);
  await picker.click();
  await option("v1").click();
  await page.waitForURL(`${BASE}/p/-/a/char-06/v/1`);
  await page.getByText("First pass at the hero.").waitFor();
  const late = page.waitForResponse(V2);
  await Promise.all(held.map((route) => route.continue()));
  await late;
  await sleep(500);
  await page.unroute(V2);
  if (!(await page.getByText("First pass at the hero.").isVisible()) || (await picker.innerText()).trim() !== "v1") throw new Error("v2's late answer took v1's place");
  ok("v2's answer that comes back after v1 is on screen is dropped, and v1 stays");

  // an asset with no version yet shows its first version as it is published, without a reload
  await owner("POST", "/api/assets", { slug: "char-09", kind: "image", name: "Hero 09" });
  await page.goto(`${BASE}/a/char-09`);
  await page.getByText("No version yet").waitFor();
  await page.evaluate(() => (window.notReloaded = true));
  await agent("POST", "/api/assets/char-09/-/versions", { files: image("hero-v1.png"), note: "Hero 09's first pass." });
  await page.getByText("Hero 09's first pass.").waitFor({ timeout: 3000 });
  if ((await picker.innerText()).trim() !== "v1" || new URL(page.url()).pathname !== "/p/-/a/char-09" || !(await page.evaluate(() => window.notReloaded)))
    throw new Error(`after the first version: ${page.url()}`);
  ok("an asset's first version, published while its page is open, shows in place of No version yet");

  // pairing: a link made locally, opened remotely in a browser with no cookie
  const deviceContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const device = await deviceContext.newPage();
  watch(device);
  const pairCode = await pairDevice(server, device, {
    tunnel: TUNNEL,
    async onScreen(p) {
      if (new URL(p.url()).hash) throw new Error(`the code stayed in the address: ${p.url()}`);
      await p.screenshot({ path: join(OUT, "pair-390-dark.png") });
    },
  });
  await device.getByRole("heading", { name: "Projects", level: 1 }).waitFor();
  if (!(await deviceContext.cookies()).some((c) => c.name === "__Host-spiffa")) throw new Error("no device cookie");
  ok("a pairing link opened remotely pairs the device: the cookie is set and / loads the project list");

  const again = await remotely("POST", "/api/pair", { code: pairCode, label: "Another device" });
  if (again.status !== 403) throw new Error(`a second claim of the code: ${again.status} ${again.text}`);
  ok("a second claim of the same code is refused (403)");

  // a link opened in a tab that shows the pairing screen already, as after a tunnel restart sent it there: only the
  // fragment changes, so the page is not loaded again, and the screen takes the new code
  const tabContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const tab = await tabContext.newPage();
  watch(tab);
  await tab.goto(`http://${TUNNEL}/`);
  await tab.getByRole("heading", { name: "No pairing code" }).waitFor();
  await tab.evaluate(() => (window.notReloaded = true));
  const next = await owner("POST", "/api/pairing");
  await tab.goto(`http://${TUNNEL}/pair#${new URL(next.url).hash.slice(1)}`);
  await tab.getByRole("heading", { name: "Pair this device" }).waitFor({ timeout: 3000 });
  if (new URL(tab.url()).hash || !(await tab.evaluate(() => window.notReloaded))) throw new Error(`the code stayed in the address, or the page loaded again: ${tab.url()}`);
  await tab.getByRole("button", { name: "Pair this device" }).click();
  // paired, it opens /, which a device that used no project yet leads to the project list
  await tab.waitForURL(`http://${TUNNEL}/projects`);
  await tab.getByRole("heading", { name: "Projects", level: 1 }).waitFor();
  await tabContext.close();
  ok("a pairing link opened in a tab already on the pairing screen, where only the fragment changes, pairs it");

  // the owner's Devices screen lists the paired device
  await page.goto(`${BASE}/devices`);
  await page.getByRole("rowheader", { name: /Smoke device/ }).waitFor();
  await page.screenshot({ path: join(OUT, "devices-1440-dark.png"), fullPage: true });
  ok("Devices lists the paired device");

  // a pairing link too long for a QR code: the link alone, with a line that says so, and no unhandled error
  const PAIRING = /\/api\/pairing$/;
  await page.route(PAIRING, (route) =>
    route.fulfill({ json: { url: `http://${TUNNEL}/pair#${"x".repeat(4000)}`, expires: new Date(Date.now() + 600000).toISOString() } }),
  );
  await page.getByRole("button", { name: "Pair a device" }).click();
  await page.getByText("Couldn't draw the QR code. Open this link on the device.").waitFor({ timeout: 3000 });
  await page.unroute(PAIRING);
  if (await page.locator("canvas").count()) throw new Error("a canvas without its code");
  await sleep(300);
  await page.screenshot({ path: join(OUT, "devices-no-qr-1440-dark.png"), fullPage: true });
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("a pairing link too long for a QR code shows alone, with a line that says so");

  // the side panel's Files (ui-spec.md section 14): each file picked shows that file in Review, one after another. A
  // model with a model file, a level (lod:far), a file that is no level (variant:alt), a picture and two attached
  // pictures: a picture picked shows in the 2D viewer, then the next one picked, then a model file picked shows in the
  // 3D viewer, a level as that level and another model file alone; an image's attached picture too. In a browser that
  // draws WebGL2, which the 3D viewer needs.
  {
    const shelfFiles = join(files, "shelf");
    mkdirSync(shelfFiles, { recursive: true });
    for (const [name, colour] of [
      ["sheet.png", [200, 80, 80]],
      ["near.png", [80, 200, 80]],
      ["far.png", [80, 80, 200]],
    ]) {
      writeFileSync(join(shelfFiles, name), png(320, 200, colour));
    }
    for (const name of ["box.glb", "parts-v1.glb", "names.glb"]) copyFileSync(join(fixtures(), name), join(shelfFiles, name));
    const at = (name, role) => ({ path: join(shelfFiles, name), role });
    await agent("POST", "/api/assets/shelf/-/versions", {
      kind: "model",
      name: "Shelf",
      files: [at("box.glb", "model"), at("parts-v1.glb", "lod:far"), at("names.glb", "variant:alt"), at("sheet.png", "image"), at("near.png", "attachment"), at("far.png", "attachment")],
    });
    const gl = await launch();
    try {
      const filesPage = await (await gl.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
      watch(filesPage);
      const row = (name) => filesPage.getByRole("listbox", { name: "Files" }).getByRole("option").filter({ hasText: name });
      const shows = async (what, name) => {
        const view = filesPage.getByRole("application", { name });
        try {
          await view.waitFor({ timeout: 15000 });
        } catch {
          const on = await filesPage.getByRole("application").evaluateAll((els) => els.map((e) => e.getAttribute("aria-label")));
          throw new Error(`${what}: Review shows ${JSON.stringify(on)}, not "${name}" (${filesPage.url()})`);
        }
      };
      const level = async (key) => {
        await filesPage.waitForFunction(() => window.spiffaViewer, null, { timeout: 30000 });
        await filesPage.evaluate(() => window.spiffaViewer.ready());
        const [a] = (await filesPage.evaluate(() => window.spiffaViewer.info())).panels;
        if (a.level !== key) throw new Error(`the 3D viewer draws ${a.role} at ${a.level}, not ${key}`);
      };
      await filesPage.goto(`${BASE}/a/shelf`);
      await shows("Shelf opens", "3D view: model, box.glb");
      await row("sheet.png").click();
      await shows("sheet.png picked", "2D view: sheet.png");
      await row("near.png").click();
      await shows("near.png picked after sheet.png", "2D view: near.png");
      await row("far.png").getByRole("link", { name: "Open far.png" }).click();
      await shows("far.png's Open after near.png", "2D view: far.png");
      await row("parts-v1.glb").click();
      await shows("lod:far picked after a picture", "3D view: lod:far, parts-v1.glb");
      await level("lod:far");
      await row("box.glb").click();
      await shows("model picked after lod:far", "3D view: model, box.glb");
      await level("model");
      await row("names.glb").click();
      await shows("variant:alt picked after model", "3D view: variant:alt, names.glb");
      await row("parts-v1.glb").click();
      await shows("lod:far picked after variant:alt", "3D view: lod:far, parts-v1.glb");
      await level("lod:far");
      await row("near.png").click();
      await shows("near.png picked after a model file", "2D view: near.png");
      await filesPage.goBack();
      await shows("Back after near.png", "3D view: lod:far, parts-v1.glb");
      // an image's own files: its attached picture picked shows in its 2D viewer, and its picture again
      await agent("POST", "/api/assets/plate/-/versions", {
        kind: "image",
        name: "Plate",
        files: [at("sheet.png", "image"), at("far.png", "attachment")],
      });
      await filesPage.goto(`${BASE}/a/plate`);
      await shows("Plate opens", "2D view: sheet.png");
      await row("far.png").click();
      await shows("the image's attachment picked", "2D view: far.png");
      await row("sheet.png").click();
      await shows("the image's picture picked after it", "2D view: sheet.png");
      await filesPage.screenshot({ path: join(OUT, "asset-files-picked-1440-dark.png") });
    } finally {
      await gl.close();
    }
    ok("each file picked in the side panel's Files shows in Review: pictures one after another, a level as that level, another model file alone");
  }

  // the Assets table at 1440 × 900, its clock later by each of these, so the Updated cells read their longest words:
  // each stays inside its cell and the table
  const later = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const listPage = await later.newPage();
  watch(listPage);
  const shown = [];
  let room = Infinity;
  for (const minutes of [10, 58, 23 * 60, 6 * 1440, 11 * 30 * 1440]) {
    await listPage.clock.setFixedTime(Date.now() + minutes * 60000);
    await listPage.goto(`${BASE}/p/${await server.handle()}/?tab=all`);
    await listPage.locator("tbody tr time").first().waitFor();
    const cells = await listPage.locator("tbody tr").evaluateAll((rows) =>
      rows.map((tr) => {
        const time = tr.querySelector("time").getBoundingClientRect();
        const cell = tr.lastElementChild.getBoundingClientRect();
        const table = tr.closest("table").parentElement.getBoundingClientRect();
        return { words: tr.querySelector("time").textContent, right: time.right, cell: cell.right, table: table.right };
      }),
    );
    const out = cells.find((c) => c.right > c.cell || c.right > c.table);
    if (out) throw new Error(`"${out.words}" in Updated ends at ${out.right} px, past its cell's ${out.cell} px or the table's ${out.table} px`);
    shown.push(cells[0].words);
    room = Math.min(room, ...cells.map((c) => Math.min(c.cell, c.table) - c.right));
  }
  await later.close();
  ok(`at 1440 px the Updated cells stay inside their cells and the table (${Math.floor(room)} px to spare at the least): ${shown.join(", ")}`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
  metrics?.close();
}
