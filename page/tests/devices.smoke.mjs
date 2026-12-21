// Devices (ui-spec.md section 15) in headless Chromium against a server of its own, in every mode of remote access:
// /devices?pair=1, the address the tray's Pair a device opens, with the quick tunnel up (a fake cloudflared metrics
// server naming its host) waits for the health answer, then makes one pairing link at once, as Pair a device would,
// and drops ?pair=1, so a reload makes none; with no tunnel, remote access off, or the remote listener's address held
// by another program it makes none, says why and drops ?pair=1 all the same. In url and direct mode it says how devices
// come in, with a self-signed certificate's fingerprint to check. With remote access off one press turns it on, by a
// stand-in for cloudflared that the server runs, and the pairing code is on the screen; Turn off asks first and cuts
// the paired device off; on and off again; and a turn on that fails, is cancelled or was cut short says so. Screenshots
// at 1440 and 390, dark and light.
//   node page/tests/devices.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/devices.smoke.lock node page/tests/devices.smoke.mjs
// Screenshots go to page/tests/out/.
import { copyFileSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { join } from "node:path";
import { CHROMIUM, contrastOf, fakeCloudflared, fakeTunnel, notOk, ok, pairDevice, playwright, shot, sleep, startServer } from "./harness.mjs";
import { REMOTE_ACCESS_DOC } from "../src/about.js";

// this test's ports, never the real 7531 and 7532, and cloudflared's metrics, which this test fakes
const PORT = 8100;
const TUNNEL_PORT = 8101;
const METRICS = 8102;
// the address of the stand-in's quick tunnel
const FRONT = "127.0.0.1:8103";
const BASE = `http://127.0.0.1:${PORT}`;
// how long the page's health reads are held, so a pairing link made before the answer would show
const HELD = 600;

let metrics;
let server;
let browser;
// the program that holds the remote listener's address
let holder;
const problems = [];
try {
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  server = await startServer("devices-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  // the server's first read of the tunnel's address, which health then tells
  for (let i = 0; (await server.owner("GET", "/api/health")).remote.host !== metrics.tunnel; i++) {
    if (i > 50) throw new Error("health never named the fake tunnel");
    await sleep(100);
  }

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  // what the page asks, in order: each health answer it gets, and each pairing link it asks for with its X-Spiffa
  const events = [];
  const pairings = () => events.filter((e) => e.startsWith("pairing"));
  await page.route(/\/api\/health$/, async (route) => {
    await sleep(HELD);
    await route.continue();
  });
  page.on("response", (res) => new URL(res.url()).pathname === "/api/health" && events.push("health"));
  page.on("request", (req) => {
    if (req.method() === "POST" && new URL(req.url()).pathname === "/api/pairing") events.push(`pairing X-Spiffa=${req.headers()["x-spiffa"]}`);
  });
  const qr = page.getByRole("img", { name: "QR code of the pairing link" });

  // 1. the tunnel up: one pairing link, made after the health answer, its QR code and link on screen
  await page.goto(`${BASE}/devices?pair=1`);
  await qr.waitFor({ timeout: 5000 });
  const link = page.locator("p.font-mono");
  if (new URL(await link.innerText()).host !== metrics.tunnel) throw new Error(`the link on screen: ${await link.innerText()}`);
  await sleep(500);
  if (pairings().length !== 1 || pairings()[0] !== "pairing X-Spiffa=1") throw new Error(`the pairing requests: ${events.join(", ")}`);
  if (events.indexOf("health") < 0 || events.indexOf("health") > events.indexOf(pairings()[0])) throw new Error(`the pairing link came before the health answer: ${events.join(", ")}`);
  ok("/devices?pair=1 with the tunnel up makes one pairing link (X-Spiffa: 1) after the health answer, and shows its QR code and link");

  const search = await page.evaluate(() => location.search);
  if (search !== "" || new URL(page.url()).pathname !== "/devices") throw new Error(`the address kept ?pair=1: ${page.url()}`);
  ok("the address drops ?pair=1: /devices");

  // the screenshots, each after the theme's colours have eased in
  for (const theme of ["Dark", "Light"]) {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.getByRole("radio", { name: theme }).click();
    await sleep(600);
    await shot(page, `devices-pair-1440-${theme.toLowerCase()}`);
    await page.setViewportSize({ width: 390, height: 844 });
    await sleep(600);
    if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`at 390 px in ${theme} the page scrolls sideways`);
    await shot(page, `devices-pair-390-${theme.toLowerCase()}`);
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("radio", { name: "Dark" }).click();
  ok("screenshots at 1440 and 390, dark and light; nothing scrolls sideways at 390 px");

  // 2. a reload makes no further pairing link
  const before = events.length;
  await page.reload();
  await page.getByRole("button", { name: "Pair a device" }).waitFor();
  for (let i = 0; !events.slice(before).includes("health"); i++) {
    if (i > 50) throw new Error("the reload got no health answer");
    await sleep(100);
  }
  await sleep(500);
  if (pairings().length !== 1 || (await qr.count())) throw new Error(`after a reload: ${events.join(", ")}`);
  ok("a reload of /devices makes no further pairing link");

  // 3. no tunnel: a second server on the same ports, whose metrics nothing answers; the page leaves the first before it
  //    stops, so nothing of it fails in the console
  await page.goto("about:blank");
  await server.stop();
  server = undefined;
  metrics.close();
  metrics = undefined;
  server = await startServer("devices-smoke-down", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  events.length = 0;
  await page.goto(`${BASE}/devices?pair=1`);
  await page.getByRole("heading", { name: "Remote access is down" }).waitFor();
  await page.getByText("Your devices cannot reach Spiffa: the quick tunnel is not running or restarting.").waitFor();
  for (let i = 0; !events.includes("health"); i++) {
    if (i > 50) throw new Error("no health answer with the tunnel down");
    await sleep(100);
  }
  await page.waitForFunction(() => location.search === "", null, { timeout: 3000 }).catch(async () => {
    throw new Error(`with the tunnel down the address kept ?pair=1: ${page.url()}`);
  });
  await sleep(500);
  if (pairings().length || (await qr.count())) throw new Error(`with the tunnel down: ${events.join(", ")}`);
  if (await page.getByText("Couldn't make a pairing link").count()) throw new Error("with the tunnel down an Alert shows");
  await shot(page, "devices-pair-down-1440-dark");
  ok("/devices?pair=1 with the tunnel down makes no pairing link, says that the quick tunnel is down, and drops ?pair=1");

  // the page opened as the tray opens it, once the server runs in another mode: its health answered, it asked for `links`
  // pairing links, dropped ?pair=1 and never scrolls sideways at 390 px
  const remotely = async (name, changes, text, links) => {
    await page.goto("about:blank");
    await server.restart(changes);
    events.length = 0;
    await page.goto(`${BASE}/devices?pair=1`);
    await page.getByText(text, { exact: true }).waitFor();
    await page.waitForFunction(() => location.search === "", null, { timeout: 3000 });
    await sleep(500);
    if (pairings().length !== links) throw new Error(`${name}: the page asked for ${pairings().length} pairing links, want ${links}`);
    if (await page.getByText("Couldn't make a pairing link").count()) throw new Error(`${name}: an Alert shows`);
    for (const theme of ["Light", "Dark"]) {
      await page.getByRole("radio", { name: theme }).click();
      await sleep(400);
      const contrast = await contrastOf(page.getByText(text, { exact: true }));
      if (contrast < 4.5) throw new Error(`${name}: "${text}" has a contrast of ${contrast.toFixed(2)}:1 in ${theme}, want 4.5 and up`);
      await shot(page, `devices-${name}-1440-${theme.toLowerCase()}`);
    }
    await page.setViewportSize({ width: 390, height: 844 });
    await sleep(400);
    if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name}: at 390 px the page scrolls sideways`);
    await shot(page, `devices-${name}-390-dark`);
    await page.setViewportSize({ width: 1440, height: 900 });
  };
  const remote = async () => (await server.owner("GET", "/api/health")).remote;
  const button = page.getByRole("button", { name: "Pair a device" });
  const LISTEN = `127.0.0.1:${TUNNEL_PORT}`;
  const turnedOn = page.getByRole("heading", { name: "Remote access is on" });

  // the page's link to the documentation of remote access, or a section of it, which opens in a tab of its own
  const documented = async (section = "") => {
    const doc = page.getByRole("link", { name: "The documentation" }).first();
    if ((await doc.getAttribute("href")) !== `${REMOTE_ACCESS_DOC}${section}` || (await doc.getAttribute("target")) !== "_blank") throw new Error(`the link to the documentation: ${await doc.getAttribute("href")}`);
    const contrast = await contrastOf(doc);
    if (contrast < 4.5) throw new Error(`the link to the documentation has a contrast of ${contrast.toFixed(2)}:1`);
  };

  // 4. remote access off, as the environment says, which goes before a button
  await remotely("off-fixed", { SPIFFA_REMOTE: "off" }, "Remote access is off", 0);
  await page.getByText(/^It is not turned on here: SPIFFA_REMOTE=off is set in the environment Spiffa's server started with, which goes before .*spiffa\.env\.$/).waitFor();
  await documented();
  const on = page.getByRole("button", { name: "Turn on remote access" });
  if ((await button.count()) || (await on.count())) throw new Error("with remote access off by the environment there is a button");
  ok("with remote access off by the environment Devices says so, with no button, and ?pair=1 makes no pairing link");

  // 5. through the owner's own front door
  await remotely("url", { SPIFFA_REMOTE: "url", SPIFFA_REMOTE_URL: "https://spiffa.example.test" }, "The remote address is https://spiffa.example.test", 1);
  await turnedOn.waitFor();
  await page.getByText("It leads through your own HTTPS front door. Only devices you pair get in.").waitFor();
  await page.getByText(/^It is not turned off here: SPIFFA_REMOTE=url is set in the environment/).waitFor();
  if (!(await link.innerText()).startsWith("https://spiffa.example.test/pair#")) throw new Error(`the link on screen: ${await link.innerText()}`);
  ok("in url mode Devices names the front door's address, and the pairing link is there");

  // 6. direct, with a self-signed certificate: its fingerprint, to check on the device
  await remotely("direct-self-signed", { SPIFFA_REMOTE: "direct", SPIFFA_REMOTE_URL: undefined }, `The remote address is https://${LISTEN}`, 1);
  await page.getByText("Direct, with a self-signed certificate: safe on your own network only.").waitFor();
  const { certificate } = await remote();
  if (!certificate.selfSigned || !/^([0-9A-F]{2}:){31}[0-9A-F]{2}$/.test(certificate.fingerprint)) throw new Error(`health's certificate: ${JSON.stringify(certificate)}`);
  const fingerprint = page.getByLabel("Certificate fingerprint (SHA-256)");
  if ((await fingerprint.textContent()) !== certificate.fingerprint) throw new Error(`the fingerprint on screen: ${await fingerprint.textContent()}`);
  await page.getByText("Before you accept it there, check that the browser shows this fingerprint.").waitFor();
  if (!(await page.locator("p.font-mono").last().innerText()).startsWith(`https://${LISTEN}/pair#`)) throw new Error("no pairing link to the direct address");
  ok("in direct mode with a self-signed certificate Devices shows health's fingerprint, and the pairing link is to the listener itself");

  // 7. direct, with the owner's own certificate: the one Spiffa made, as files of the owner's
  const own = { SPIFFA_REMOTE_CERT: join(server.files, "cert.pem"), SPIFFA_REMOTE_KEY: join(server.files, "key.pem") };
  copyFileSync(join(server.env.SPIFFA_HOME, "remote", "self-signed.crt"), own.SPIFFA_REMOTE_CERT);
  copyFileSync(join(server.env.SPIFFA_HOME, "remote", "self-signed.key"), own.SPIFFA_REMOTE_KEY);
  await remotely("direct-own-certificate", own, `The remote address is https://${LISTEN}`, 1);
  const until = await page.evaluate((iso) => new Date(iso).toLocaleDateString([], { dateStyle: "long" }), (await remote()).certificate.notAfter);
  await page.getByText(`Direct, with your certificate, valid until ${until}.`).waitFor();
  if (await fingerprint.count()) throw new Error("the owner's own certificate shows a fingerprint to check");
  ok("in direct mode with the owner's certificate Devices says until when it is valid, and asks for no fingerprint check");

  //    and once it ended, as health then tells
  const ended = async (route) => {
    const answer = await route.fetch();
    const h = await answer.json();
    h.remote.certificate = { ...h.remote.certificate, notAfter: "2026-03-01T12:00:00Z", expired: true };
    await route.fulfill({ response: answer, json: h });
  };
  await page.route(/\/api\/health$/, ended);
  await page.reload();
  await page.getByText("Direct, but your certificate expired on March 1, 2026: browsers warn about it until you renew it.").waitFor();
  await shot(page, "devices-direct-own-certificate-expired-1440-dark");
  await page.unroute(/\/api\/health$/, ended);
  ok("once the owner's certificate ended Devices says so, and when");

  //    and on every address of the machine, which other networks may reach
  await remotely("direct-on-every-address", { SPIFFA_REMOTE_CERT: undefined, SPIFFA_REMOTE_KEY: undefined, SPIFFA_REMOTE_LISTEN: `0.0.0.0:${TUNNEL_PORT}`,
    SPIFFA_REMOTE_URL: "https://spiffa.example.test" }, "The remote address is https://spiffa.example.test", 1);
  await page.getByText(`The remote listener answers on 0.0.0.0:${TUNNEL_PORT}`).waitFor();
  await page.getByText("Other networks may reach it; only pairing keeps them out. The documentation explains the risk.").waitFor();
  await documented();
  ok("on every address of the machine Devices warns that other networks may reach it, and links to the documentation");

  // 8. the remote listener's address held by another program
  await page.goto("about:blank");
  await server.restart({ SPIFFA_REMOTE: "off", SPIFFA_REMOTE_LISTEN: LISTEN, SPIFFA_REMOTE_URL: undefined });
  holder = createServer();
  await new Promise((resolve) => holder.listen(TUNNEL_PORT, "127.0.0.1", resolve));
  await server.restart({ SPIFFA_REMOTE: "direct" });
  const { why } = await remote();
  if (!why.startsWith(`the remote listener could not take ${LISTEN}: `)) throw new Error(`health's reason: ${why}`);
  await remotely("listener-down", {}, `Your devices cannot reach Spiffa: ${why}.`, 0);
  // pressed, it asks the server, which answers a 409
  const errors = problems.length;
  await button.click();
  await page.getByText("Couldn't make a pairing link").waitFor();
  await sleep(300);
  if (await qr.count()) throw new Error("a pairing link while the listener is down");
  // Chromium logs the 409 itself
  const logged = problems.splice(errors);
  if (logged.some((m) => !m.includes("409"))) throw new Error(`the console: ${logged.join(" | ")}`);
  ok("while another program holds the remote listener's address Devices says why, readable on both themes, ?pair=1 makes no pairing link, and pressed, Pair a device shows the server's refusal");

  // 9. remote access turned on with one press, through a stand-in for cloudflared that the server runs
  await page.goto("about:blank");
  holder.close();
  holder = undefined;
  const cloudflared = fakeCloudflared(server.home, { front: FRONT, wait: 1000, late: 2000 });
  // with a variable that cloudflared would read as a flag, and must never get: the stand-in ends when it does
  await server.restart({ SPIFFA_REMOTE: undefined, SPIFFA_REMOTE_LISTEN: LISTEN, SPIFFA_TUNNEL_METRICS: `http://127.0.0.1:${METRICS}`, TUNNEL_BASTION: "false",
    ...cloudflared.env });
  // what GET /api/remote is to answer in place of the server, for the states that no stand-in makes; null for the server's
  let faked = null;
  await page.route(/\/api\/remote$/, (route) => (faked && route.request().method() === "GET" ? route.fulfill({ json: { mode: "off", step: "", done: 0, total: 0, why: "", detail: "", help: "", unfinished: false, download: 0, fixed: "", settings: "", ...faked } }) : route.continue()));
  // the page as it is, at 1440 and 390, dark and light
  const shots = async (name) => {
    for (const [width, height] of [[1440, 900], [390, 844]]) {
      await page.setViewportSize({ width, height });
      for (const theme of ["Light", "Dark"]) {
        await page.getByRole("radio", { name: theme }).click();
        await sleep(350);
        await shot(page, `devices-${name}-${width}-${theme.toLowerCase()}`);
      }
      if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name}: at ${width} px the page scrolls sideways`);
    }
    await page.setViewportSize({ width: 1440, height: 900 });
  };
  const MEANS = "Opens an address on the internet through Cloudflare, and lets in only devices you pair, which can do nearly everything you can. Cloudflare can read the traffic. You need no account there.";
  faked = { download: 40733367 };
  await page.goto(`${BASE}/devices?pair=1`);
  await page.getByText(`${MEANS} Downloads Cloudflare's program for it, cloudflared (about 41 MB).`).waitFor();
  for (const theme of ["Light", "Dark"]) {
    await page.getByRole("radio", { name: theme }).click();
    await sleep(400);
    const contrast = await contrastOf(page.getByText(MEANS));
    if (contrast < 4.5) throw new Error(`what turning it on means has a contrast of ${contrast.toFixed(2)}:1 in ${theme}`);
  }
  await page.getByText("No paired devices yet. Press Turn on remote access above, and scan the code with the device you want to review on.").waitFor();
  // everything in the card starts on the title's edge
  const aligned = async (...locators) => {
    const edges = await Promise.all(locators.map(async (l) => Math.round((await l.boundingBox()).x)));
    if (new Set(edges).size !== 1) throw new Error(`the card's lines start at ${edges.join(", ")} px`);
  };
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await aligned(page.getByRole("heading", { name: "Remote access is off" }), page.getByText(MEANS), on);
    const line = await page.getByText("No paired devices yet.").boundingBox();
    if (line.x < 16 || line.x + line.width > width - 16) throw new Error(`at ${width} px the empty list's words go from ${line.x} to ${line.x + line.width}`);
  }
  await shots("1-off");
  faked = null;
  events.length = 0;
  await page.goto(`${BASE}/devices`);
  await page.getByText(MEANS, { exact: true }).waitFor();
  ok("with remote access off Devices says what turning it on gives and means, before its one button, and what it downloads when it must; the empty list says which button to press");

  // the header's sign that remote access is on: a dot on the device icon, and its name
  const sign = page.locator("header [data-remote-on]");
  const named = (name) => page.getByRole("banner").getByRole("link", { name, exact: true });
  await named("Devices").waitFor();
  if (await sign.count()) throw new Error("with remote access off the header has its sign");

  // one press, and the code is on the screen
  const pressed = Date.now();
  await on.click();
  await page.getByRole("heading", { name: "Turning on remote access" }).waitFor();
  await page.getByText("Connecting to Cloudflare…").waitFor({ timeout: 5000 });
  // connected, but the address does not answer yet: no code, and no link is asked for, until it does
  await page.getByText("Waiting until the address answers…").waitFor({ timeout: 5000 });
  if (pairings().length || (await qr.count())) throw new Error("a pairing code before the address answers");
  await qr.waitFor({ timeout: 15000 });
  const took = Date.now() - pressed;
  if (took < 3000) throw new Error(`the code was on the screen after ${took} ms, before the address answered`);
  if (pairings().length !== 1) throw new Error(`turning it on asked for ${pairings().length} pairing links`);
  if (new URL(await link.innerText()).host !== FRONT) throw new Error(`the link on screen: ${await link.innerText()}`);
  ok(`one press on Turn on remote access, and ${(took / 1000).toFixed(1)} s later (3 s of them the stand-in's) the pairing code is on the screen, with no other press, and not before its address answers`);

  // that it is on is said in the same card and place, with the address and what it means
  const ON_MEANS = "Anyone can open this address, but only devices you pair get in. It goes through Cloudflare, which can read the traffic.";
  await turnedOn.waitFor();
  await page.getByText(`The remote address is https://${FRONT}`, { exact: true }).waitFor();
  await page.getByText(ON_MEANS).waitFor();
  await page.getByText("No paired devices yet. Press Pair a device above, and scan the code with the device you want to review on.").waitFor();
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await aligned(turnedOn, page.getByText(ON_MEANS), button);
  }
  for (const theme of ["Light", "Dark"]) {
    await page.getByRole("radio", { name: theme }).click();
    await sleep(400);
    const contrast = await contrastOf(page.getByText(ON_MEANS));
    if (contrast < 4.5) throw new Error(`what the address means has a contrast of ${contrast.toFixed(2)}:1 in ${theme}`);
  }
  await shots("4-on");
  ok("Devices says that remote access is on, at which address and what that means, where it said that it was off");

  // and every local page's header says so for as long as it is
  await named("Devices: remote access is on").waitFor();
  await sign.waitFor();
  const other = await context.newPage();
  await other.goto(`${BASE}/projects`);
  const there = other.getByRole("banner").getByRole("link", { name: "Devices: remote access is on", exact: true });
  await there.waitFor();
  // a tooltip opens on hover once the page has seen a pointer press
  await other.getByRole("heading", { name: "Projects" }).first().click();
  await there.hover();
  await other.getByRole("tooltip").filter({ hasText: "Devices: remote access is on" }).waitFor();
  for (const theme of ["Light", "Dark"]) {
    await other.getByRole("radio", { name: theme }).click();
    await sleep(400);
    // its colour as a text's, which contrastOf reads
    const dot = other.locator("header [data-remote-on]");
    await dot.evaluate((el) => Object.assign(el.style, { color: getComputedStyle(el).backgroundColor, backgroundColor: "transparent" }));
    const contrast = await contrastOf(dot);
    await dot.evaluate((el) => el.removeAttribute("style"));
    if (contrast < 3) throw new Error(`the header's dot has a contrast of ${contrast.toFixed(2)}:1 in ${theme}`);
    for (const width of [1440, 390]) {
      await other.setViewportSize({ width, height: 900 });
      await other.mouse.move(5, 500);
      await there.hover();
      await sleep(600);
      await shot(other, `devices-10-header-${width}-${theme.toLowerCase()}`);
    }
  }
  await other.close();
  ok("while it is on every local page's header has a dot on the device icon, whose name and tooltip say so");

  // a device pairs with the code on the screen, and Devices answers by itself
  const device = await (await browser.newContext({ viewport: { width: 390, height: 844 }, ignoreHTTPSErrors: true })).newPage();
  const used = await link.innerText();
  // its screen says what pairing gives the device, readable on both themes, at 1440 and 390
  const onScreen = async () => {
    const gives = device.getByText("This device can then do nearly everything you can in Spiffa: read, comment, approve and delete files. Pair only devices that are yours.", { exact: true });
    for (const [width, height] of [[1440, 900], [390, 844]]) {
      await device.setViewportSize({ width, height });
      for (const theme of ["Light", "Dark"]) {
        await device.getByRole("radio", { name: theme }).click();
        await sleep(400);
        const contrast = await contrastOf(gives);
        if (contrast < 4.5) throw new Error(`what pairing gives the device has a contrast of ${contrast.toFixed(2)}:1 in ${theme}`);
        await shot(device, `devices-11-pairing-screen-${width}-${theme.toLowerCase()}`);
      }
      if (await device.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`at ${width} px the pairing screen scrolls sideways`);
    }
  };
  await pairDevice(server, device, { tunnel: FRONT, scheme: "https", url: used, onScreen });
  ok("the pairing screen says that the device can then do nearly everything the owner can, readable on both themes");
  const row = page.getByRole("row", { name: /Smoke device/ });
  await page.getByRole("heading", { name: "Smoke device is paired" }).waitFor({ timeout: 4000 });
  await row.waitFor({ timeout: 1000 });
  if ((await qr.count()) || (await page.getByText(used).count())) throw new Error("the used code stays on the screen");
  await row.getByText("just now").first().waitFor();
  await row.getByText("Never").waitFor({ state: "detached", timeout: 8000 });
  await shots("4b-paired");
  ok("after the scan, with no reload, the device is in the list, seen just now, and the used code gives way to its name");

  // another code, which runs out on the screen
  await page.route(/\/api\/pairing$/, async (route) => {
    const answer = await route.fetch();
    await route.fulfill({ response: answer, json: { ...(await answer.json()), expires: new Date(Date.now() + 5000).toISOString() } });
  });
  await page.getByRole("button", { name: "Pair another device" }).click();
  await qr.waitFor();
  if ((await link.innerText()) === used) throw new Error("the used code is shown again");
  await page.getByRole("heading", { name: "This code no longer works" }).waitFor({ timeout: 6000 });
  await page.getByText("A code works for 10 minutes, and no device used this one.").waitFor();
  if ((await qr.count()) || (await link.count())) throw new Error("a code that ran out stays on the screen");
  await shots("4c-run-out");
  await page.unroute(/\/api\/pairing$/);
  // and one whose address is no longer Spiffa's
  await page.getByRole("button", { name: "Make a new code" }).click();
  await qr.waitFor();
  const moved = async (route) => {
    const answer = await route.fetch();
    const h = await answer.json();
    await route.fulfill({ response: answer, json: { ...h, remote: { ...h.remote, host: "127.0.0.1:8104" } } });
  };
  await page.route(/\/api\/health$/, moved);
  await page.getByText("The remote address is a new one since it was made.").waitFor({ timeout: 6000 });
  if (await qr.count()) throw new Error("the code of the address before stays on the screen");
  await shots("4d-moved");
  await page.unroute(/\/api\/health$/, moved);
  await page.getByRole("button", { name: "Make a new code" }).click();
  await qr.waitFor();
  ok("a code that runs out, or whose address moved, gives way to a line that says so and one button for a new one");

  // the tunnel gone while the page is open
  const gone = async (route) => {
    const answer = await route.fetch();
    const h = await answer.json();
    await route.fulfill({ response: answer, json: { ...h, remote: { ...h.remote, host: "", why: "the quick tunnel is not running or restarting" } } });
  };
  await page.route(/\/api\/health$/, gone);
  await page.getByText("Your devices cannot reach Spiffa: the quick tunnel is not running or restarting. If it stays so, turn remote access off and on again.").waitFor({ timeout: 8000 });
  if (await qr.count()) throw new Error("a code that leads nowhere stays on the screen");
  await shots("4e-down");
  await page.unroute(/\/api\/health$/, gone);
  await turnedOn.waitFor({ timeout: 8000 });
  await qr.waitFor({ timeout: 1000 });
  ok("remote access that goes down, and comes back, is told without a reload, and its code goes and comes back with it");

  // turned off, which asks first, the device is cut off
  const off = page.getByRole("button", { name: "Turn off remote access" });
  const dialog = page.getByRole("alertdialog", { name: "Turn off remote access?" });
  // the dialog covers the theme's buttons
  for (const theme of ["Light", "Dark"]) {
    await page.getByRole("radio", { name: theme }).click();
    await off.click();
    await dialog.getByText("Paired devices are cut off at once. They pair again once remote access is back on, as its address is a new one then.").waitFor();
    for (const [width, height] of [[1440, 900], [390, 844]]) {
      await page.setViewportSize({ width, height });
      await sleep(400);
      await shot(page, `devices-5-turn-off-asks-${width}-${theme.toLowerCase()}`);
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await dialog.waitFor({ state: "detached" });
  }
  if ((await remote()).mode !== "quick-tunnel") throw new Error("Cancel turned remote access off");
  await off.click();
  await dialog.getByRole("button", { name: "Turn off", exact: true }).click();
  await page.getByRole("heading", { name: "Remote access is off" }).waitFor();
  await dialog.waitFor({ state: "detached" });
  if (await qr.count()) throw new Error("the pairing code stays with remote access off");
  const reached = await device.evaluate(() => fetch("/api/health").then((r) => r.status, () => "no answer"));
  if (reached !== "no answer") throw new Error(`the paired device still reaches Spiffa: ${reached}`);
  await device.context().close();
  ok("Turn off remote access asks first; Cancel changes nothing, and Turn off cuts the paired device off and takes the code away");

  // on and off once more
  events.length = 0;
  await on.click();
  await qr.waitFor({ timeout: 15000 });
  if (pairings().length !== 1) throw new Error("turned on again it made no pairing link of its own");

  // a line of spiffa.env that does not read: said where, and Turn off works all the same
  const settings = join(server.env.SPIFFA_HOME, "spiffa.env");
  const held = readFileSync(settings, "utf8");
  writeFileSync(settings, `${held}ROOTS=/srv\n`);
  const unread = page.getByText(new RegExp(`spiffa\\.env line ${held.split("\n").length}: give NAME=VALUE`));
  await unread.waitFor({ timeout: 8000 });
  await shots("4f-settings-unread");
  await off.click();
  await dialog.getByRole("button", { name: "Turn off", exact: true }).click();
  await page.getByRole("heading", { name: "Remote access is off" }).waitFor();
  await unread.waitFor({ timeout: 8000 });
  if (await on.count()) throw new Error("with settings that do not read there is a button to turn it on");
  await shots("1b-settings-unread");
  if (readFileSync(settings, "utf8") !== `${held.replace("SPIFFA_REMOTE=quick-tunnel", "SPIFFA_REMOTE=off")}ROOTS=/srv\n`) throw new Error(`spiffa.env holds ${readFileSync(settings, "utf8")}`);
  writeFileSync(settings, held.replace("SPIFFA_REMOTE=quick-tunnel", "SPIFFA_REMOTE=off"));
  await on.waitFor({ timeout: 8000 });
  ok("a line of the settings that does not read is said, with its place, and keeps nobody from turning remote access off; the line stays, and turning it on waits until it is mended");
  await on.click();
  await qr.waitFor({ timeout: 15000 });
  await server.owner("POST", "/api/remote", { mode: "off" });
  await page.getByRole("heading", { name: "Remote access is off" }).waitFor({ timeout: 8000 });
  if (await qr.count()) throw new Error("the pairing code stays with remote access turned off elsewhere");
  await named("Devices").waitFor();
  if (await sign.count()) throw new Error("with remote access off again the header keeps its sign");
  ok("turned on again it works the same, and turned off elsewhere, as by spiffa remote off, the page says so by itself");

  // another way in written into the settings meanwhile: Turn off ends what runs all the same
  await on.click();
  await qr.waitFor({ timeout: 15000 });
  writeFileSync(settings, readFileSync(settings, "utf8").replace("SPIFFA_REMOTE=quick-tunnel", "SPIFFA_REMOTE=url\nSPIFFA_REMOTE_URL=https://spiffa.example.com"));
  if (!(await server.owner("GET", "/api/remote")).fixed) throw new Error("the settings' own mode is not told");
  await sleep(6000); // longer than the page waits between two looks
  if (await page.getByText("It is not turned off here").count()) throw new Error("with another mode in the settings the page says that it is not turned off here");
  await off.click();
  await dialog.getByRole("button", { name: "Turn off", exact: true }).click();
  await page.getByRole("heading", { name: "Remote access is off" }).waitFor({ timeout: 15000 });
  if (!/^SPIFFA_REMOTE=off$/m.test(readFileSync(settings, "utf8"))) throw new Error(`spiffa.env holds ${readFileSync(settings, "utf8")}`);
  await on.waitFor({ timeout: 8000 });
  ok("another mode written into the settings while the tunnel runs keeps nobody from turning it off");

  // cancelled on its way
  await on.click();
  await page.getByText("Connecting to Cloudflare…").waitFor({ timeout: 5000 });
  await page.getByRole("button", { name: "Cancel" }).click();
  await on.waitFor({ timeout: 10000 });
  if ((await page.getByText("Remote access was not turned on").count()) || (await remote()).mode !== "off") throw new Error("Cancel left remote access on, or tells of a failure");
  ok("Cancel, while it is turned on, leaves it off without a word of failure");

  // the steps that a stand-in passes too fast: the download, as it goes
  faked = { step: "download", done: 17.4e6, total: 40733367 };
  await page.reload();
  await page.getByText("Downloading cloudflared, 17 MB of 41 MB…").waitFor();
  await shots("2-downloading");
  faked = { mode: "quick-tunnel", step: "address" };
  await page.getByText("Connecting to Cloudflare…").waitFor();
  await shots("3-connecting");
  faked = { mode: "quick-tunnel", step: "answer" };
  await page.getByText("Waiting until the address answers…").waitFor();
  await shots("3b-answering");
  // each failure in plain words, then the technical line, small; the names of settings are not for this page
  const failure = async (why, detail, section) => {
    await page.getByText(why).waitFor({ timeout: 15000 });
    const alert = page.getByRole("alert").filter({ hasText: "Remote access was not turned on" });
    const text = (await alert.count()) ? await alert.innerText() : await page.locator("main section").first().innerText();
    if (!text.includes(`${why}${section ? " The documentation has a way round." : ""}`) || (detail && !text.includes(detail))) throw new Error(`the failure reads: ${text}`);
    if (/SPIFFA_|\bPATH\b/.test(text)) throw new Error(`the failure names a setting: ${text}`);
    if (detail) {
      const [size, plain] = await Promise.all([page.getByText(detail), page.getByText(why)].map((l) => l.evaluate((el) => parseFloat(getComputedStyle(el).fontSize))));
      if (size >= plain) throw new Error(`the technical line is ${size} px, the plain words ${plain} px`);
      for (const theme of ["Light", "Dark"]) {
        await page.getByRole("radio", { name: theme }).click();
        await sleep(400);
        const contrast = await contrastOf(page.getByText(detail));
        if (contrast < 4.5) throw new Error(`the technical line has a contrast of ${contrast.toFixed(2)}:1 in ${theme}`);
      }
    }
    if (section) await documented(`#${section}`);
    await page.getByRole("button", { name: "Try again" }).waitFor();
  };
  faked = { why: "Spiffa stopped before it was done." };
  await failure("Spiffa stopped before it was done.", "", "");
  await shots("6-cut-short");
  const lookup = "github.com cannot be reached: is this machine on the internet? (lookup github.com: no such host)";
  faked = { why: "This network does not let Spiffa download Cloudflare's program.", detail: lookup, help: "when-the-download-is-blocked", download: 40733367 };
  await page.reload();
  await failure("This network does not let Spiffa download Cloudflare's program.", lookup, "when-the-download-is-blocked");
  await shots("7-download-failed");
  // its link leads to the section, on a page that is there
  const [docs] = await Promise.all([context.waitForEvent("page"), page.getByRole("link", { name: "The documentation" }).first().click()]);
  const heading = docs.getByRole("heading", { name: "When the download is blocked" });
  await heading.waitFor();
  await sleep(300);
  const { y } = await heading.boundingBox();
  if (y < 56 || y > 300) throw new Error(`the documentation opened with its section at ${y} px`);
  await docs.setViewportSize({ width: 390, height: 844 });
  if (await docs.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("at 390 px the documentation scrolls sideways");
  const tall = await docs.locator("thead").evaluateAll((heads) => Math.max(...heads.map((head) => head.offsetHeight)));
  if (tall > 80) throw new Error(`at 390 px a table's words are broken: its heads are ${tall} px tall`);
  // a link of its own leads to the section
  await docs.getByRole("link", { name: "three ways in" }).first().click();
  for (let i = 0; ; i++) {
    const { y: at } = await docs.getByRole("heading", { name: "Three ways in" }).boundingBox();
    if (docs.url().endsWith("#three-ways-in") && at >= 56 && at < 300) break;
    if (i > 20) throw new Error(`the documentation's own link leads to ${docs.url()}, its section at ${at} px`);
    await sleep(100);
  }
  for (const width of [1440, 390]) {
    for (const theme of ["Light", "Dark"]) {
      await docs.setViewportSize({ width: 1440, height: 900 });
      await docs.getByRole("radio", { name: theme }).click();
      await docs.setViewportSize({ width, height: 900 });
      await docs.evaluate(() => scrollTo(0, 0));
      await sleep(350);
      await shot(docs, `devices-9-documentation-${width}-${theme.toLowerCase()}`);
    }
  }
  await docs.close();
  const left = "Remote access is off, and no device gets in, but its tunnel may still run.";
  faked = { why: left, detail: "stopping cloudflared (pid 4711): operation not permitted", unfinished: true };
  await page.reload();
  await page.getByText("Remote access was not turned off completely").waitFor();
  await page.getByText(left).waitFor();
  const asks = page.waitForRequest((r) => r.method() === "POST" && new URL(r.url()).pathname === "/api/remote");
  await shots("5b-not-off");
  await page.getByRole("button", { name: "Try again" }).click();
  if ((await asks).postDataJSON().mode !== "off") throw new Error("Try again does not turn it off");
  faked = { why: "This machine seems to be offline. Connect it to the internet and try again.", detail: lookup };
  await page.reload();
  await failure("This machine seems to be offline. Connect it to the internet and try again.", lookup, "");
  await shots("7b-offline");
  faked = null;
  ok("Devices shows the download as it goes, the waits for Cloudflare, and a turn that was cut short, offline or blocked, in plain words first; the documentation it names is there, at the section");

  // a cloudflared that ends, with the words the real one has for Cloudflare's refusal
  cloudflared.set({ fails: "quick tunnel provisioning failed with status 429" });
  await page.reload();
  await on.click();
  await failure("Cloudflare is giving out no new addresses right now. Try again in a few minutes.", "cloudflared: quick tunnel provisioning failed with status 429", "");
  if ((await remote()).mode !== "off") throw new Error("a tunnel that failed left remote access on");
  await shots("8-tunnel-failed");
  ok("a cloudflared that Cloudflare refuses says so within seconds, remote access stays off, and the button tries again");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors, and the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  // a tunnel the server ran outlives it
  await server?.owner("POST", "/api/remote", { mode: "off" }).catch(() => {});
  await server?.stop(process.exitCode);
  holder?.close();
  metrics?.close();
}
