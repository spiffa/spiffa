// Uploads (ui-spec.md section 35) in headless Chromium against a server of its own, its uploadMax 128 MiB
// (SPIFFA_UPLOAD_MAX): every file the owner attaches goes through tus at /api/uploads.
//   - a 1 KB file is one POST, and after Send the reply has it as an attachment;
//   - a 120 MiB file whose PATCH is dropped once still completes, as the file's SHA-256, with less than twice its bytes
//     sent;
//   - a reload in the middle of a 120 MiB upload, and the same file picked again, continues where Spiffa stopped
//     ("Continuing from"), and Send waits for it;
//   - a 129 MiB file is a toast, and no request;
//   - an upload whose every byte arrived but which Spiffa couldn't store ("Spiffa didn't store", its blobs/ read-only) is
//     deleted on the server, and Try again uploads it afresh; a 1 KB file in the same state ends in "Couldn't upload",
//     and Try again completes it;
//   - remotely, a device revoked during an upload, and a tunnel restarted during one (the old address
//     unreachable), each end in the pair-again state, with nothing attached.
// Screenshots at 1440 and 390, dark and light, go to page/tests/out/ (upload-*.png), to be looked at against the spec.
//   node page/tests/upload.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser.
import { createHash, randomBytes } from "node:crypto";
import { chmodSync, closeSync, mkdirSync, openSync, readdirSync, statSync, truncateSync, writeFileSync, writeSync } from "node:fs";
import { join } from "node:path";
import { fakeTunnel, launch, notOk, ok, pairDevice, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532
const PORT = 8103;
const TUNNEL_PORT = 8104;
const METRICS = 8105;
const BASE = `http://127.0.0.1:${PORT}`;
const MiB = 1 << 20;
const UPLOAD_MAX = 128 * MiB;
// an upload's creation (POST), and one upload's own address (HEAD, PATCH, DELETE)
const CREATE = /\/api\/uploads\/$/;
const ONE = /\/api\/uploads\/[^/]+$/;

// waits until `check()` answers true, for up to `ms`; else throws `what` with what `check` saw last
async function until(check, ms, what) {
  const end = Date.now() + ms;
  let last;
  for (;;) {
    last = await check();
    if (last === true) return;
    if (Date.now() > end) throw new Error(`${what}${last !== false && last !== undefined ? `: ${last}` : ""}`);
    await sleep(100);
  }
}

// a file of `size` random bytes at `path`, so no two are one blob; answers its path and SHA-256
function randomFile(path, size) {
  const hash = createHash("sha256");
  const fd = openSync(path, "w");
  for (let left = size; left > 0; ) {
    const piece = randomBytes(Math.min(left, 8 * MiB));
    hash.update(piece);
    writeSync(fd, piece);
    left -= piece.length;
  }
  closeSync(fd);
  return { path, sha: hash.digest("hex") };
}

// every folder under `root`, itself first
const folders = (root) => [root, ...readdirSync(root, { recursive: true }).map((name) => join(root, name)).filter((path) => statSync(path).isDirectory())];

// The requests a page sends to /api/uploads, each {method, url, offset (its Upload-Offset), status}, and the bytes the
// server got in their bodies.
function watchUploads(page) {
  const seen = { requests: [], bytes: 0 };
  page.on("request", (r) => {
    if (!/\/api\/uploads\//.test(r.url())) return;
    seen.requests.push({ method: r.method(), url: r.url(), offset: r.headers()["upload-offset"], request: r });
  });
  page.on("requestfinished", async (r) => {
    if (/\/api\/uploads\//.test(r.url())) seen.bytes += (await r.sizes()).requestBodySize;
  });
  page.on("response", (res) => {
    const sent = seen.requests.find((s) => s.request === res.request());
    if (sent) sent.status = res.status();
  });
  return {
    seen,
    // the requests since `mark` (a count of them), of `method`, to `pattern`
    since: (mark, method, pattern) => seen.requests.slice(mark).filter((s) => s.method === method && pattern.test(s.url)),
  };
}

// The quick tunnel ends TLS in Cloudflare's edge, so Spiffa's Location there is https://<tunnel host>/…; the fake tunnel
// has no TLS, so this rewrites the scheme of the Location `page` gets from the remote listener back to http.
async function tunnelLocations(page, tunnel) {
  const cdp = await page.context().newCDPSession(page);
  cdp.on("Fetch.requestPaused", ({ requestId, responseStatusCode, responseHeaders = [] }) =>
    cdp
      .send("Fetch.continueResponse", {
        requestId,
        responseCode: responseStatusCode,
        responseHeaders: responseHeaders.map((h) => (h.name.toLowerCase() === "location" ? { ...h, value: h.value.replace(/^https:/, "http:") } : h)),
      })
      .catch(() => {}),
  );
  await cdp.send("Fetch.enable", { patterns: [{ urlPattern: `http://${tunnel}/api/uploads/`, requestStage: "Response" }] });
}

// screenshots of `page` at 1440 and 390 px, in dark and light, as upload-<name>-<width>-<theme>.png; it ends at 1440 px
// in dark
async function shots(page, name, scrollTo) {
  for (const theme of ["Dark", "Light"]) {
    await page.getByRole("radio", { name: theme }).click();
    for (const width of [1440, 390]) {
      await page.setViewportSize({ width, height: width === 1440 ? 900 : 844 });
      await sleep(600);
      await scrollTo?.scrollIntoViewIfNeeded();
      if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error(`${name} at ${width} px in ${theme} scrolls sideways`);
      await shot(page, `upload-${name}-${width}-${theme.toLowerCase()}`);
    }
  }
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("radio", { name: "Dark" }).click();
}

let server;
let browser;
let metrics;
// gives blobs/ back its modes, also after a failure, so the kept home can be removed
let writable = () => {};
try {
  metrics = await fakeTunnel({ tunnelPort: TUNNEL_PORT, metrics: METRICS });
  server = await startServer("upload", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, env: { SPIFFA_UPLOAD_MAX: String(UPLOAD_MAX) } });
  const { bin, files, owner, home, env } = server;
  const blobs = join(env.SPIFFA_HOME, "blobs");
  writeFileSync(join(files, "sky.txt"), "The sky.\n");
  run(bin, ["publish", "sky", "--kind", "text", "--name", "Sky", "--file", `text=${join(files, "sky.txt")}`, "--as", "claude-code"], { cwd: home, env });
  const { id: threadId } = await owner("POST", "/api/assets/sky/-/threads", { version: 1, body: "Is the sky right?", clientId: crypto.randomUUID() });
  const draftKey = `reply:${threadId}`;
  // the reply's server draft, and its attachments
  const draft = async () => (await owner("GET", "/api/drafts?asset=sky")).find((d) => d.key === draftKey);
  const attachments = async () => (await draft())?.attachments ?? [];

  // the files the owner picks, in the test home, each its own folder where two share a name
  const picked = join(home, "picked");
  mkdirSync(join(picked, "again"), { recursive: true });
  const notes = join(picked, "notes.txt");
  writeFileSync(notes, "n".repeat(1023) + "\n");
  const dropped = randomFile(join(picked, "dropped.bin"), 120 * MiB);
  const reloaded = randomFile(join(picked, "reloaded.bin"), 120 * MiB);
  const unstored = randomFile(join(picked, "unstored.bin"), 60 * MiB);
  const notesAgain = randomFile(join(picked, "again", "notes.txt"), 1024);
  const deviceFile = randomFile(join(picked, "device.bin"), 120 * MiB);
  const big = join(picked, "big.bin");
  writeFileSync(big, "");
  truncateSync(big, 129 * MiB);

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  const uploads = watchUploads(page);

  // The reply composer of the thread on `on`, opened, with its text: the one its server draft brings back when
  // `restored`, else a new one, once the draft of the one before is gone (a sent reply's or a cancelled one's draft
  // goes as the page does, so a page loaded before would bring it back, and open).
  const openReply = async (on, base, { restored = false } = {}) => {
    if (!restored) await until(async () => (await draft()) === undefined, 5000, "the reply before left its draft");
    await on.goto(`${base}/a/sky/v/1`);
    await on.getByRole("tab", { name: /^Conversation/ }).click();
    const thread = on.locator(`article[data-thread="${threadId}"]`);
    if (!restored) await thread.getByRole("button", { name: "Reply" }).click();
    await thread.getByRole("textbox", { name: "Reply" }).fill("The files say why.");
    const attach = thread.getByRole("button", { name: "Attach files" });
    return {
      thread,
      send: thread.getByRole("button", { name: "Reply", exact: true }),
      chip: (name) => thread.locator(`[data-upload="${name}"]`),
      pick: async (path) => {
        const [chooser] = await Promise.all([on.waitForEvent("filechooser"), attach.click()]);
        await chooser.setFiles(path);
      },
    };
  };
  // the attachment the draft has of `name`, once it has it
  const attached = async (name, ms) => {
    let file;
    await until(
      async () => {
        file = (await attachments()).find((f) => f.meta?.name === name);
        return Boolean(file);
      },
      ms,
      `the draft has no ${name}`,
    );
    return file;
  };

  // 1. a 1 KB file is one POST, and the reply has it
  let reply = await openReply(page, BASE);
  let mark = uploads.seen.requests.length;
  await reply.pick(notes);
  await attached("notes.txt", 10000);
  const posts = uploads.since(mark, "POST", CREATE);
  if (posts.length !== 1 || uploads.seen.requests.length - mark !== 1) throw new Error(`a 1 KB file sent ${uploads.seen.requests.slice(mark).map((s) => s.method)}`);
  await reply.send.click();
  const comment = reply.thread.locator("[data-comment]", { hasText: "The files say why." });
  await comment.getByRole("link", { name: "notes.txt · 1.0 KB" }).waitFor();
  const sent = (await owner("GET", "/api/assets/sky/-/threads")).find((t) => t.id === threadId).comments.at(-1);
  if (JSON.stringify(sent.attachments.map((a) => `${a.role}:${a.meta?.name}`)) !== '["attachment:notes.txt"]') throw new Error(`the reply has ${JSON.stringify(sent.attachments)}`);
  ok("a 1 KB file is one POST /api/uploads/; after Send the reply shows notes.txt · 1.0 KB, role attachment");

  // 2. a 120 MiB file with one PATCH dropped still completes, with less than twice its bytes sent
  reply = await openReply(page, BASE);
  mark = uploads.seen.requests.length;
  const before = uploads.seen.bytes;
  let droppedOne = false;
  await page.route(ONE, (route) => {
    if (route.request().method() !== "PATCH" || droppedOne) return route.fallback();
    droppedOne = true;
    return route.abort("connectionfailed");
  });
  await reply.pick(dropped.path);
  const droppedFile = await attached("dropped.bin", 60000);
  await page.unroute(ONE);
  if (!droppedOne) throw new Error("no PATCH was dropped");
  if (droppedFile.hash !== dropped.sha) throw new Error(`dropped.bin was stored as ${droppedFile.hash}, its SHA-256 is ${dropped.sha}`);
  const sentBytes = uploads.seen.bytes - before;
  if (sentBytes >= 2 * 120 * MiB) throw new Error(`dropped.bin took ${sentBytes} bytes`);
  ok(`a 120 MiB file with a PATCH dropped completes as its SHA-256, after ${uploads.since(mark, "PATCH", ONE).length} PATCHes and ${sentBytes} bytes (less than twice its size)`);
  await reply.thread.getByRole("button", { name: "Cancel" }).click();

  // 3. a reload in the middle of a 120 MiB upload; picked again, it continues where Spiffa stopped, and Send waits
  reply = await openReply(page, BASE);
  let release;
  let held = new Promise((resolve) => (release = resolve));
  // each PATCH held until released: [Upload-Offset]
  const patches = [];
  await page.route(ONE, async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    patches.push(Number(route.request().headers()["upload-offset"]));
    await held;
    return route.fallback();
  });
  await reply.pick(reloaded.path);
  await until(() => patches.length === 1, 30000, "the first PATCH did not come");
  // the held PATCH goes on, and the reload stops it on its way
  await page.unrouteAll({ behavior: "ignoreErrors" });
  release();
  held = new Promise((resolve) => (release = resolve));
  patches.length = 0;
  await page.route(ONE, async (route) => {
    if (route.request().method() !== "PATCH") return route.fallback();
    patches.push(Number(route.request().headers()["upload-offset"]));
    await held;
    return route.fallback();
  });
  // the reload: the reply's draft brings its composer back
  reply = await openReply(page, BASE, { restored: true });
  if ((await reply.thread.locator("[data-upload]").count()) !== 0) throw new Error("a reload kept the unfinished upload's chip");
  await reply.pick(reloaded.path);
  await until(() => patches.length === 1, 30000, "no PATCH came after the file was picked again");
  if (!(patches[0] > 0)) throw new Error(`the first PATCH after the reload has Upload-Offset ${patches[0]}`);
  const going = reply.chip("reloaded.bin");
  await going.getByText(/^Continuing from \d+ MB$/).waitFor();
  await going.getByText(/^Uploading \d+ MB of 126 MB$/).waitFor();
  if (!(await reply.send.isDisabled())) throw new Error("Send is enabled while a file uploads");
  // its tooltip opens on hover once the pointer is in use: a press on the thread's first comment first
  await reply.thread.getByText("Is the sky right?").click();
  const sendBox = await reply.send.boundingBox();
  await page.mouse.move(sendBox.x + sendBox.width / 2, sendBox.y + sendBox.height / 2);
  await page.getByRole("tooltip").filter({ hasText: "Wait for the uploads to finish" }).waitFor({ timeout: 5000 });
  ok(`a reload in the middle of an upload drops its chip; picked again, the file's first PATCH has Upload-Offset ${patches[0]}, the chip says "${(await going.getByText(/^Continuing/).innerText()).trim()}", and Send is disabled with "Wait for the uploads to finish"`);
  await shots(page, "continuing", going);
  release();
  await page.unroute(ONE);
  const reloadedFile = await attached("reloaded.bin", 60000);
  if (reloadedFile.hash !== reloaded.sha) throw new Error(`reloaded.bin was stored as ${reloadedFile.hash}, its SHA-256 is ${reloaded.sha}`);
  await until(async () => !(await reply.send.isDisabled()), 5000, "Send stays disabled after the upload");
  ok("the continued upload completes as the file's SHA-256, and Send is enabled again");

  // 4. a file over uploadMax is a toast, and no request
  mark = uploads.seen.requests.length;
  await reply.pick(big);
  await page.getByText("big.bin is 135 MB; Spiffa takes files up to 134 MB").waitFor({ timeout: 5000 });
  await sleep(500);
  if (uploads.seen.requests.length !== mark || (await reply.chip("big.bin").count())) throw new Error("the file over uploadMax was taken");
  ok("a 129 MiB file is refused with the toast big.bin is 135 MB; Spiffa takes files up to 134 MB, and sends nothing");
  await reply.thread.getByRole("button", { name: "Cancel" }).click();

  // 5. Spiffa couldn't store the file: blobs/ read-only
  const modes = folders(blobs).map((path) => [path, statSync(path).mode & 0o777]);
  const readOnly = () => modes.forEach(([path]) => chmodSync(path, 0o555));
  writable = () => modes.forEach(([path, mode]) => chmodSync(path, mode));
  readOnly();
  reply = await openReply(page, BASE);
  mark = uploads.seen.requests.length;
  await reply.pick(unstored.path);
  const unstoredChip = reply.chip("unstored.bin");
  await unstoredChip.getByText("Spiffa didn't store unstored.bin").waitFor({ timeout: 60000 });
  await until(() => uploads.since(mark, "DELETE", ONE).length === 1 || uploads.since(mark, "DELETE", ONE).length, 5000, "the upload was not deleted once");
  const deleted = uploads.since(mark, "DELETE", ONE)[0].url;
  if ((await attachments()).some((f) => f.meta?.name === "unstored.bin")) throw new Error("the draft has the file Spiffa didn't store");
  ok(`an upload Spiffa didn't store says so, and is deleted on the server with one DELETE; the draft has no attachment (${uploads.since(mark, "POST", CREATE).length} POST, ${uploads.since(mark, "PATCH", ONE).length} PATCHes)`);
  await shots(page, "not-stored", unstoredChip);
  writable();
  mark = uploads.seen.requests.length;
  await unstoredChip.getByRole("button", { name: "Try again" }).click();
  const unstoredFile = await attached("unstored.bin", 60000);
  if (uploads.since(mark, "POST", CREATE).length !== 1 || uploads.seen.requests.slice(mark).some((s) => s.url === deleted)) {
    throw new Error(`Try again sent ${uploads.seen.requests.slice(mark).map((s) => `${s.method} ${s.url}`)}`);
  }
  if (unstoredFile.hash !== unstored.sha) throw new Error(`unstored.bin was stored as ${unstoredFile.hash}, its SHA-256 is ${unstored.sha}`);
  ok("Try again with blobs/ writable uploads the file afresh (a new POST, nothing to the old address) and completes as its SHA-256");

  // a 1 KB file in the same state fails its one POST each try, and ends in "Couldn't upload"
  readOnly();
  await reply.pick(notesAgain.path);
  const notesChip = reply.chip("notes.txt");
  await notesChip.getByText("Waiting for the connection", { exact: false }).waitFor({ timeout: 10000 });
  await notesChip.getByText("Couldn't upload notes.txt").waitFor({ timeout: 100000 });
  if ((await attachments()).some((f) => f.meta?.name === "notes.txt")) throw new Error("the draft has the notes Spiffa didn't store");
  if (await reply.send.isDisabled()) throw new Error("a failed chip holds Send back");
  ok("a 1 KB file Spiffa can't store waits for the connection while its tries go, then says Couldn't upload notes.txt; it holds Send back no more");
  await shots(page, "failed", notesChip);
  writable();
  await notesChip.getByRole("button", { name: "Try again" }).click();
  const notesFile = await attached("notes.txt", 10000);
  if (notesFile.hash !== notesAgain.sha) throw new Error(`notes.txt was stored as ${notesFile.hash}`);
  ok("Try again with blobs/ writable completes it");
  await reply.thread.getByRole("button", { name: "Cancel" }).click();

  // 6. remotely: a device revoked during an upload
  const deviceContext = await browser.newContext({ viewport: { width: 390, height: 844 } });
  let device = await deviceContext.newPage();
  device.on("pageerror", (e) => problems.push(e.message));
  await pairDevice(server, device, { tunnel: metrics.tunnel, label: "Revoked device" });
  await tunnelLocations(device, metrics.tunnel);
  // a paired device whose connection changed has lost its socket: the revocation's close never reaches the page, and the
  // upload's own 401 must tell
  await device.routeWebSocket(/\/api\/ws/, (ws) => ws.connectToServer().onClose(() => {}));
  let deviceUploads = watchUploads(device);
  const TUNNEL = `http://${metrics.tunnel}`;
  reply = await openReply(device, TUNNEL);
  held = new Promise((resolve) => (release = resolve));
  let first = true;
  await device.route(ONE, async (route) => {
    if (route.request().method() !== "PATCH" || !first) return route.fallback();
    first = false;
    await held;
    return route.fallback();
  });
  await reply.pick(deviceFile.path);
  const deviceChip = reply.chip("device.bin");
  await until(() => !first, 30000, "the paired device's first PATCH did not come");
  const posted = deviceUploads.since(0, "POST", CREATE)[0];
  if (!posted || posted.status !== 201) throw new Error(`the paired device's POST: ${posted?.status}`);
  const row = (await owner("GET", "/api/devices")).find((d) => d.label === "Revoked device");
  await owner("DELETE", `/api/devices/${row.id}`);
  const revokedAt = Date.now();
  release();
  await deviceChip.getByText("Couldn't reach Spiffa").waitFor({ timeout: 10000 });
  await deviceChip.getByText("Pair this device again from Spiffa on the local machine, then pick the file again").waitFor();
  const refused = deviceUploads.seen.requests.filter((s) => s.status === 401);
  if (refused.length !== 1) throw new Error(`the requests after the revocation: ${deviceUploads.seen.requests.map((s) => `${s.method} ${s.status}`)}`);
  if ((await attachments()).some((f) => f.meta?.name === "device.bin")) throw new Error("the draft has device.bin");
  ok(`remotely, a device revoked during an upload gets a 401 on its next request, and the chip asks to pair again ${Date.now() - revokedAt} ms later; the draft has no attachment`);
  await shots(device, "pair-again", deviceChip);
  await device.unrouteAll({ behavior: "ignoreErrors" });
  await device.close();
  // the revoked device's reply stays a draft, which the owner takes off
  const removed = await fetch(`${BASE}/api/drafts/${encodeURIComponent(draftKey)}`, { method: "DELETE", headers: { "X-Spiffa": "1" } });
  if (!removed.ok) throw new Error(`removing the revoked device's draft: ${removed.status}`);

  // 7. remotely: the tunnel restarted during an upload, its old address unreachable
  const deviceContext2 = await browser.newContext({ viewport: { width: 390, height: 844 } });
  device = await deviceContext2.newPage();
  device.on("pageerror", (e) => problems.push(e.message));
  await pairDevice(server, device, { tunnel: metrics.tunnel, label: "Restarted device" });
  await tunnelLocations(device, metrics.tunnel);
  // Spiffa revokes the devices paired at the old address when the tunnel restarts; their sockets went with that address
  await device.routeWebSocket(/\/api\/ws/, (ws) => ws.connectToServer().onClose(() => {}));
  deviceUploads = watchUploads(device);
  reply = await openReply(device, TUNNEL);
  held = new Promise((resolve) => (release = resolve));
  first = true;
  await device.route(ONE, async (route) => {
    if (route.request().method() !== "PATCH" || !first) return route.fallback();
    first = false;
    await held;
    return route.abort("connectionfailed");
  });
  await reply.pick(deviceFile.path);
  const restartedChip = reply.chip("device.bin");
  await until(() => !first, 30000, "the paired device's first PATCH did not come");
  // a new quick tunnel: Cloudflare stops routing the old address, the page's every request there, and the metrics
  // name another host, which the browser still reaches
  await device.route(`${TUNNEL}/**`, (route) => route.abort("connectionfailed"));
  metrics.setHost(`localhost:${TUNNEL_PORT}`);
  const restartedAt = Date.now();
  release();
  await restartedChip.getByText("Waiting for the connection", { exact: false }).waitFor({ timeout: 10000 });
  await restartedChip.getByText("Couldn't reach Spiffa").waitFor({ timeout: 100000 });
  const waited = Math.round((Date.now() - restartedAt) / 1000);
  if (waited < 60) throw new Error(`the chip asked to pair again after ${waited} s, before the retries were used up`);
  if ((await attachments()).some((f) => f.meta?.name === "device.bin")) throw new Error("the draft has device.bin");
  if (await reply.send.isDisabled()) throw new Error("the pair-again chip holds Send back");
  // Send, which the old address doesn't answer either, carries the text and no file
  const [sendRequest] = await Promise.all([device.waitForRequest((r) => r.method() === "POST" && /\/api\/threads\/[^/]+\/comments(\?|$)/.test(r.url())), reply.send.click()]);
  const body = sendRequest.postDataJSON();
  if (body.body !== "The files say why." || (body.attachments ?? []).length) throw new Error(`Send sent ${JSON.stringify(body)}`);
  ok(`remotely, with the tunnel restarted and its old address unreachable, the chip waits, then asks to pair again once the retries are used up (${waited} s); the draft has no attachment, and Send sends none`);
  await device.close();

  if (problems.length) throw new Error(`the page's errors: ${problems.join(" | ")}`);
  ok("no page errors");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  writable();
  await browser?.close();
  await server?.stop(process.exitCode === 1);
  metrics?.close();
}
