// Direct mode's self-signed HTTPS in headless Chromium (ui-spec.md section 15), against a server of its own that serves
// remote access itself. A browser that does not trust the certificate refuses the page. One that accepts it, as the
// owner does once by hand, pairs with its Secure cookie on a page that is a secure context, comments, gets the owner's
// reply live over wss and uploads a file it drops; where its socket is refused, as a browser may over a certificate
// accepted by hand, the replies come by polling. The certificate is the one whose fingerprint Spiffa tells the owner to
// check, and plain HTTP gets no page.
//   node page/tests/remote-tls.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/remote-tls.smoke.lock node page/tests/remote-tls.smoke.mjs
// The page needs no service worker there: Chromium refuses its script over such a certificate even where it accepted
// the page's (Playwright's ignoreHTTPSErrors), so the test says whether one registered and needs neither. What a browser
// does after a real click through its warning it cannot tell.
import { once } from "node:events";
import { writeFileSync } from "node:fs";
import { join } from "node:path";
import { connect } from "node:tls";
import { CHROMIUM, notOk, ok, pairDevice, playwright, run, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's, which direct mode never asks
const PORT = 8180;
const REMOTE_PORT = 8181;
const METRICS = 8182;
const HOST = `127.0.0.1:${REMOTE_PORT}`;
const ORIGIN = `https://${HOST}`;
// Chromium's own line when it refuses the service worker's script
const WORKER_REFUSED = "An SSL certificate error occurred when fetching the script.";

let server;
let browser;
try {
  server = await startServer("remote-tls", { port: PORT, tunnelPort: REMOTE_PORT, metrics: METRICS, remote: "direct" });
  const { bin, files, owner, home, env } = server;
  writeFileSync(join(files, "sky.png"), await sharp({ create: { width: 480, height: 320, channels: 3, background: "#466ec8" } }).png().toBuffer());
  run(bin, ["publish", "sky", "--kind", "image", "--name", "Sky", "--file", `image=${join(files, "sky.png")}`, "--as", "claude-code"], { cwd: home, env });
  const threads = () => owner("GET", "/api/assets/sky/-/threads");

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });

  // a browser that does not trust the certificate
  const strangers = await browser.newContext();
  const refused = await (await strangers.newPage()).goto(`${ORIGIN}/pair`).then(() => null, (e) => e);
  if (!/ERR_CERT_/.test(refused?.message ?? "")) throw new Error(`a browser that does not trust the certificate: ${refused?.message ?? "it opened the page"}`);
  await strangers.close();
  ok("a browser that does not trust the self-signed certificate refuses the page");

  // what it shows to check is what Spiffa shows
  const { certificate } = (await owner("GET", "/api/health")).remote;
  const socket = connect({ host: "127.0.0.1", port: REMOTE_PORT, rejectUnauthorized: false });
  await once(socket, "secureConnect");
  const served = socket.getPeerCertificate().fingerprint256;
  const protocol = socket.getProtocol();
  socket.destroy();
  if (!certificate.selfSigned || certificate.fingerprint !== served) throw new Error(`the listener serves ${served}, Spiffa tells ${certificate.fingerprint}`);
  const plain = await fetch(`http://${HOST}/pair`);
  if (plain.status !== 400 || (await plain.text()) !== "Client sent an HTTP request to an HTTPS server.\n") throw new Error(`plain HTTP: ${plain.status}`);
  ok(`the certificate served (${protocol}) has the fingerprint Spiffa tells the owner, and plain HTTP gets no page`);

  // a browser whose owner accepted it
  const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  const sockets = [];
  const uploads = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && m.text() !== WORKER_REFUSED && problems.push(`${m.text()} (${m.location().url})`));
  page.on("websocket", (ws) => sockets.push(ws.url()));
  page.on("response", (res) => res.request().method() === "POST" && new URL(res.url()).pathname.startsWith("/api/uploads") && uploads.push(res));

  const link = (await owner("POST", "/api/pairing")).url;
  if (!link.startsWith(`${ORIGIN}/pair#`)) throw new Error(`the pairing link: ${link}`);
  await pairDevice(server, page, { tunnel: HOST, scheme: "https", label: "A tablet", onScreen: (p) => shot(p, "remote-tls-pair-1440-dark") });
  const cookie = (await context.cookies()).find((c) => c.name === "__Host-spiffa");
  if (!cookie?.secure || !cookie.httpOnly || cookie.sameSite !== "Lax" || cookie.path !== "/") throw new Error(`the device's cookie: ${JSON.stringify(cookie)}`);
  if (!(await page.evaluate(() => isSecureContext))) throw new Error("the page is no secure context");
  await page.reload();
  if (new URL(page.url()).pathname === "/pair") throw new Error("a reload lost the pairing");
  ok("a pairing link over https pairs the device: its cookie is __Host-, Secure, HttpOnly and Lax and lasts a reload, and the page is a secure context");

  // a comment from there, and the owner's reply live over wss
  const conversation = async (on) => {
    await on.goto(`${ORIGIN}/a/sky`);
    await on.getByRole("tab", { name: /^Conversation/ }).click();
  };
  await conversation(page);
  await page.getByRole("textbox", { name: "Add a comment" }).fill("The sky is too blue.");
  await page.getByRole("button", { name: "Comment", exact: true }).click();
  const comment = (on, text) => on.locator("[data-comment]", { hasText: text });
  await comment(page, "The sky is too blue.").waitFor();
  const [thread] = await threads();
  if (thread?.comments[0].body !== "The sky is too blue.") throw new Error(`the owner's threads: ${JSON.stringify(thread)}`);
  await sleep(500);
  await owner("POST", `/api/threads/${thread.id}/comments`, { body: "Bluer than the concept?", clientId: crypto.randomUUID() });
  await comment(page, "Bluer than the concept?").waitFor({ timeout: 3000 });
  if (!sockets.length || sockets.some((url) => !url.startsWith(`wss://${HOST}/api/ws`))) throw new Error(`the page's sockets: ${sockets.join(", ") || "none"}`);
  await shot(page, "remote-tls-comment-1440-dark");
  ok("a comment from the remote page is stored, and the owner's reply shows there live, over wss");

  // a file dropped on it
  const data = await page.evaluateHandle(() => {
    const dt = new DataTransfer();
    dt.items.add(new File(["The sky, in words.\n"], "sky.txt", { type: "text/plain" }));
    return dt;
  });
  for (const type of ["dragenter", "dragover", "drop"]) await page.dispatchEvent("body", type, { dataTransfer: data });
  for (let i = 0; !uploads.length; i++) {
    if (i > 100) throw new Error("the dropped file was not uploaded");
    await sleep(100);
  }
  const { location, "spiffa-blob": blob } = await uploads[0].allHeaders();
  if (uploads[0].status() !== 201 || !location?.startsWith(`${ORIGIN}/api/uploads/`)) throw new Error(`the upload: ${uploads[0].status()}, Location ${location}`);
  if (!blob || JSON.parse(blob).size !== 19) throw new Error(`the stored file: ${blob}`);
  await page.getByRole("dialog").getByText("sky.txt").first().waitFor();
  await page.keyboard.press("Escape");
  ok("a file dropped on the remote page uploads, its Location https on the same address");

  const worker = await page.evaluate(() => navigator.serviceWorker.getRegistration().then((r) => Boolean(r), () => false));
  console.log(`# service worker: ${worker ? "registered" : "not registered"}`);
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean, but for Chromium's own line when it refuses the service worker's script");

  // the socket refused: the replies come by polling, every 4 seconds
  const polling = await context.newPage();
  const errors = [];
  polling.on("pageerror", (e) => errors.push(e.message));
  // Chromium's own line on a socket that did not open is this test's doing
  polling.on("console", (m) => m.type() === "error" && m.text() !== WORKER_REFUSED && !/\/api\/ws/.test(m.text() + m.location().url) && errors.push(m.text()));
  let closed = 0;
  await polling.routeWebSocket(/\/api\/ws/, (ws) => {
    closed++;
    ws.close();
  });
  await conversation(polling);
  await comment(polling, "Bluer than the concept?").waitFor();
  await owner("POST", `/api/threads/${thread.id}/comments`, { body: "Take the concept's blue.", clientId: crypto.randomUUID() });
  const start = Date.now();
  await comment(polling, "Take the concept's blue.").waitFor({ timeout: 10000 });
  if (!closed) throw new Error("the page opened no socket to refuse");
  if (errors.length) throw new Error(`the console: ${errors.join(" | ")}`);
  ok(`with every socket refused the owner's reply shows by polling, ${((Date.now() - start) / 1000).toFixed(1)} s after it`);
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
