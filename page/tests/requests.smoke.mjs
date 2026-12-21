// The Requests view and the asset list's "Requests · n" and its status filter's Archived (ui-spec.md sections 10, 23
// and 38) in headless Chromium against a seeded server of its own: an agent's own untouched asset archived and brought
// back, an agent's archive of an asset the owner wrote on, a purge asked while the list is open, the requests newest
// first, Allow all on a device paired remotely (with a fake cloudflared metrics server naming its
// host) allowing the two, Decided, a Deny, and a request's address marking its row.
//   node page/tests/requests.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/requests.smoke.lock node page/tests/requests.smoke.mjs
// Screenshots go to page/tests/out/.
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { CHROMIUM, fakeTunnel, notOk, ok, pairDevice, playwright, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532, and cloudflared's metrics, which this test fakes to pair a device
const PORT = 7800;
const TUNNEL_PORT = 7801;
const METRICS = 7802;
const BASE = `http://127.0.0.1:${PORT}`;
// a 1×1 PNG
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
// the two requests of steps 3 and 4, newest first
const ASKED = ["Remove the files of char-06 v1", "Archive char-06"];

// the request rows a page shows, a row by its title, and the titles in order
const rows = (p) => p.locator("main li[id^='r-']");
const row = (p, title) => rows(p).filter({ hasText: title });
const titles = (p) => rows(p).evaluateAll((lis) => lis.map((li) => li.querySelector("span").textContent));

// waits until a page lists the request titles `want`, in order
async function listed(p, want, timeout = 3000) {
  const read = () => [...document.querySelectorAll("main li[id^='r-']")].map((li) => li.querySelector("span").textContent).join("|");
  await p.waitForFunction(`(${read})() === ${JSON.stringify(want.join("|"))}`, null, { timeout }).catch(async () => {
    throw new Error(`the requests read ${(await titles(p)).join("|") || "nothing"}, not ${want.join("|")}`);
  });
}

let metrics;
let server;
let browser;
const problems = [];
try {
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  server = await startServer("requests-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const { bin, files, owner } = server;
  const agent = (...args) => run(bin, [...args, "--as", "claude-code"], { cwd: server.home, env: server.env }).trim();
  writeFileSync(join(files, "scratch.md"), "# A test run\n");
  writeFileSync(join(files, "hero.png"), Buffer.from(PNG, "base64"));

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const watch = (p) => {
    p.on("pageerror", (e) => problems.push(e.message));
    p.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  };
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  watch(page);
  const requestsLink = (name) => page.getByRole("link", { name, exact: true });

  // 1. an agent's own asset, which nothing of the owner's is on, is archived at once
  agent("publish", "scratch", "--kind", "text", "--name", "scratch", "--file", `text=${join(files, "scratch.md")}`);
  const archivedScratch = agent("archive", "scratch");
  if (archivedScratch !== "Archived scratch.") throw new Error(`spiffa archive scratch said: ${archivedScratch}`);
  ok("an agent archives its own untouched asset: Archived scratch.");
  // the addresses of the project of the server's home, where the agent works: /p/<handle>/…
  const at = `/p/${await server.handle()}`;
  const P = `${BASE}${at}`;

  // 2. the status filter's Archived, the one way to the archived assets, and Bring back
  await page.goto(`${P}/?tab=all`);
  await page.getByRole("button", { name: /Status/ }).click();
  await page.getByRole("option", { name: "Archived", exact: true }).click();
  await page.getByText("Archived just now").waitFor();
  await page.getByRole("button", { name: "Bring back scratch", exact: true }).click();
  await page.getByRole("heading", { name: "No assets with status Archived" }).waitFor({ timeout: 3000 });
  await page.getByRole("button", { name: /Status/ }).click();
  await page.getByRole("option", { name: "All statuses", exact: true }).click();
  await page.locator("tbody tr", { has: page.getByRole("link", { name: "scratch", exact: true }) }).waitFor({ timeout: 3000 });
  ok("Status: Archived lists scratch; Bring back puts it back in All, and Archived is empty");

  // 3. an archive of an asset the owner wrote on asks, and the header's count says so live
  agent("publish", "char-06", "--kind", "image", "--name", "char-06", "--file", `image=${join(files, "hero.png")}`);
  await owner("POST", "/api/assets/char-06/-/threads", { body: "the cap is too red" });
  await requestsLink("Requests · 0").waitFor();
  await page.evaluate(() => (window.notReloaded = true));
  const asked = agent("archive", "char-06", "--reason", "old round");
  const askedUrl = asked.match(/^Asked the owner: request [0-9a-f]{8} · (\S+)$/)?.[1];
  if (!askedUrl) throw new Error(`spiffa archive char-06 said: ${asked}`);
  await requestsLink("Requests · 1").waitFor({ timeout: 3000 });
  if (!(await page.evaluate(() => window.notReloaded))) throw new Error("the page reloaded");
  ok("an agent's archive of char-06, which the owner wrote on, asks: Requests · 1, with no reload");

  // 4. a purge asked
  agent("request", "purge", "char-06", "1");
  await requestsLink("Requests · 2").waitFor({ timeout: 3000 });
  ok("a purge asked makes it Requests · 2");

  // 5. the Requests view lists them newest first, and the reason
  await requestsLink("Requests · 2").click();
  await page.waitForURL(`${P}/requests`);
  await listed(page, ASKED);
  await row(page, ASKED[1]).getByText("old round", { exact: true }).waitFor();
  await shot(page, "requests-local");
  ok(`${at}/requests lists ${ASKED.join(", ")}: the archive with its reason`);

  // 6. on a paired device, the purge has Allow and Deny as every row has, and Allow all allows the two.
  // The agent's calls above block this process, where the fake metrics answer, so the server's reads of the tunnel's
  // host may have failed, and it reads again at most once in 5 s: first it knows the host again
  for (const until = Date.now() + 15000; !(await owner("GET", "/api/link")).remote; await sleep(500)) {
    if (Date.now() > until) throw new Error("the server does not learn the tunnel's host");
  }
  const deviceContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  const device = await deviceContext.newPage();
  watch(device);
  await pairDevice(server, device, { tunnel: metrics.tunnel });
  await device.goto(`http://${metrics.tunnel}${at}/requests`);
  await listed(device, ASKED);
  const devicePurge = row(device, ASKED[0]);
  await devicePurge.getByRole("button", { name: `Allow ${ASKED[0]}`, exact: true }).waitFor();
  await devicePurge.getByRole("button", { name: `Deny ${ASKED[0]}`, exact: true }).waitFor();
  await shot(device, "requests-device");
  await device.getByRole("button", { name: "Allow all", exact: true }).click();
  await device.getByText("Allowed 2", { exact: true }).waitFor({ timeout: 3000 });
  await device.getByRole("heading", { name: "No requests" }).waitFor({ timeout: 3000 });
  ok("on the paired device the purge has Allow and Deny; Allow all toasts Allowed 2, and No requests");

  // 7. the local list follows: No requests
  await page.getByRole("heading", { name: "No requests" }).waitFor({ timeout: 3000 });
  ok("the local Requests view follows live: No requests");

  // 8. Decided lists the two, each Allowed
  await page.getByRole("tab", { name: /^Decided/ }).click();
  if (new URL(page.url()).searchParams.get("tab") !== "decided") throw new Error(`the address ${page.url()}`);
  await page.waitForFunction(() => document.querySelectorAll("main li[id^='r-']").length === 2, null, { timeout: 3000 });
  if ((await titles(page)).toSorted().join("|") !== ASKED.toSorted().join("|")) throw new Error(`Decided: ${await titles(page)}`);
  for (const title of ASKED) {
    const text = (await row(page, title).innerText()).replace(/\s+/g, " ");
    if (!text.includes("Allowed by You")) throw new Error(`the decided row ${title}: ${text}`);
  }
  ok("Decided lists the two, each Allowed by You");

  // 9. a new request, denied, moves to Decided as Denied
  await page.getByRole("tab", { name: /^Pending/ }).click();
  agent("request", "purge", "scratch", "1", "--reason", "a test run");
  const denied = "Remove the files of scratch v1";
  await listed(page, [denied]);
  await row(page, denied).getByRole("button", { name: /^Deny/ }).click();
  await page.getByRole("heading", { name: "No requests" }).waitFor({ timeout: 3000 });
  await page.getByRole("tab", { name: /^Decided/ }).click();
  await row(page, denied).getByText("Denied", { exact: true }).waitFor({ timeout: 3000 });
  if ((await titles(page))[0] !== denied) throw new Error(`Decided: ${await titles(page)}`);
  ok("a new request Denied locally moves to Decided as Denied, decided last, first");

  // 10. the asset list's counts, then the address an agent's ask answered marks its row, on the tab that holds it
  await page.goto(`${P}/`);
  await requestsLink("Requests · 0").waitFor();
  await page.goto(`${P}/?tab=all&status=archived`);
  await page.getByRole("list", { name: "Archived assets" }).getByRole("listitem").first().waitFor();
  if ((await page.getByRole("tab", { name: /^All/ }).locator(".tabular-nums").textContent()) !== "1") throw new Error("Archived does not count 1");
  await shot(page, "assets-requests");
  const { pathname, hash } = new URL(askedUrl);
  await page.goto(`${BASE}${pathname}${hash}`);
  const marked = page.locator(hash);
  await marked.waitFor();
  if ((await marked.locator("span").first().textContent()) !== ASKED[1]) throw new Error(`${hash} is ${await marked.innerText()}`);
  if ((await page.getByRole("tab", { name: /^Decided/ }).getAttribute("aria-selected")) !== "true") throw new Error("the decided row's tab did not open");
  // the row's box, which the mark colours
  const isMarked = async () => (await marked.locator(":scope > div").getAttribute("class")).split(" ").includes("bg-default");
  if (!(await isMarked())) throw new Error(`${hash} is not marked`);
  await sleep(1000);
  if (!(await isMarked())) throw new Error(`${hash} lost its mark within a second`);
  await page.waitForFunction((id) => !document.getElementById(id).firstElementChild.classList.contains("bg-default"), hash.slice(1), { timeout: 2000 });
  ok(`${pathname}${hash} opens Decided and marks the archive's row for 2 s`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors, and the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
  metrics?.close();
}
