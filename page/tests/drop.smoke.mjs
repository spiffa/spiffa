// Adding files (ui-spec.md section 32) in headless Chromium against a server of its own: an agent publishes an asset
// from a git repository; files held over the Assets list show the overlay on a backdrop, its words readable, in the
// light theme and the dark; files dropped on the Assets list, under a search that hides that asset, show the overlay and
// open the dialog with the guessed name, kind, slug, roles and Project (that repository), and its slug is taken; Create makes a new image asset whose v1 holds both files and whose
// project is the agent's asset's, so the owner's note on it is in `spiffa inbox` run in that repository; a drop on the
// asset page publishes v2 with the new picture (another name) in place of v1's and v1's other file kept, a refused upload waiting for Try
// again; a file over the server's uploadMax (SPIFFA_UPLOAD_MAX, 10 MiB here) is refused in its row and Create stays disabled; a code review shows no overlay; at 390 px Add files opens
// the dialog through the file picker.
//   node page/tests/drop.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go
// to page/tests/out/, to be looked at against the spec.
import { mkdirSync, truncateSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { launch, notOk, ok, run, seedCodeReview, sharp, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, so there is no tunnel
const PORT = 7935;
const TUNNEL_PORT = 7936;
const METRICS = 7937;
const BASE = `http://127.0.0.1:${PORT}`;
// the requests that start an upload (tus), and the file each names in its Upload-Metadata
const UPLOADS = /\/api\/uploads\/$/;
const UPLOAD_MAX = 10 << 20;
const uploadName = (r) => Buffer.from(/(?:^|,)name ([^,]*)/.exec(r.headers()["upload-metadata"] ?? "")?.[1] ?? "", "base64").toString();

// a w×h PNG of one colour
const png = (w, h, background) => sharp({ create: { width: w, height: h, channels: 3, background } }).png().toBuffer();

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

// Drags `files` ({name, type, bytes}) over the page, as from the desktop: answers whether the overlay showed and what
// it read, then drops them unless `drop` is false (the drag then leaves).
async function dragFiles(page, files, { drop = true } = {}) {
  const data = await page.evaluateHandle(
    (list) => {
      const dt = new DataTransfer();
      for (const f of list) dt.items.add(new File([Uint8Array.from(atob(f.b64), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
      return dt;
    },
    files.map((f) => ({ name: f.name, type: f.type, b64: f.bytes.toString("base64") })),
  );
  await page.dispatchEvent("body", "dragenter", { dataTransfer: data });
  await page.dispatchEvent("body", "dragover", { dataTransfer: data });
  await sleep(200);
  const zone = page.locator("[data-drop-zone]");
  const words = (await zone.count()) ? (await zone.innerText()).trim() : null;
  await page.dispatchEvent("body", drop ? "drop" : "dragleave", { dataTransfer: data });
  return words;
}

// A colour as the browser paints it, [r, g, b, a] each 0 to 1: any CSS colour, oklch too, through a 1 px canvas.
const COLOUR = `(css) => {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = 1;
  const g = canvas.getContext("2d");
  g.fillStyle = css;
  g.fillRect(0, 0, 1, 1);
  return [...g.getImageData(0, 0, 1, 1).data].map((v) => v / 255);
}`;

// Holds a drag of `files` over the page, writes a screenshot named `name` and measures the overlay: its backdrop's
// alpha, its words' surface's alpha and the contrast of the words on that surface (WCAG); then the drag leaves.
async function holdOverlay(page, files, name) {
  const data = await page.evaluateHandle(
    (list) => {
      const dt = new DataTransfer();
      for (const f of list) dt.items.add(new File([f.text], f.name, { type: f.type }));
      return dt;
    },
    files.map((f) => ({ name: f.name, type: f.type, text: "x" })),
  );
  await page.dispatchEvent("body", "dragenter", { dataTransfer: data });
  await page.dispatchEvent("body", "dragover", { dataTransfer: data });
  const zone = page.locator("[data-drop-zone]");
  await zone.waitFor();
  await sleep(200);
  await shot(page, name);
  const read = await zone.evaluate((el, colour) => {
    const paint = eval(colour);
    const words = el.querySelector("p");
    const backdrop = paint(getComputedStyle(el).backgroundColor);
    const surface = paint(getComputedStyle(words).backgroundColor);
    const text = paint(getComputedStyle(words).color);
    const lum = ([r, g, b]) => {
      const c = (v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
      return 0.2126 * c(r) + 0.7152 * c(g) + 0.0722 * c(b);
    };
    const [hi, lo] = [lum(text), lum(surface)].sort((a, b) => b - a);
    const round = (v) => Math.round(v * 100) / 100;
    return { backdrop: round(backdrop[3]), surface: round(surface[3]), contrast: round((hi + 0.05) / (lo + 0.05)) };
  }, COLOUR);
  await page.dispatchEvent("body", "dragleave", { dataTransfer: data });
  await zone.waitFor({ state: "detached" });
  return read;
}

let server;
let browser;
try {
  server = await startServer("drop-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, env: { SPIFFA_UPLOAD_MAX: String(UPLOAD_MAX) } });
  const { bin, files, owner, home, env } = server;

  // a repository whose agent publishes an asset from it
  const repo = join(home, "studio");
  mkdirSync(repo);
  const inRepo = (cmd, ...args) => run(cmd, args, { cwd: repo, env });
  inRepo("git", "init", "-q", "-b", "main");
  writeFileSync(join(repo, "README.md"), "# Studio\n");
  inRepo("git", "add", "README.md");
  inRepo("git", "commit", "-q", "-m", "start");
  writeFileSync(join(files, "sky.png"), await png(480, 320, { r: 70, g: 110, b: 200 }));
  inRepo(bin, "publish", "sky", "--kind", "image", "--name", "Sky", "--file", `image=${join(files, "sky.png")}`, "--as", "claude-code");
  const agentProject = (await owner("GET", "/api/assets/sky")).project;
  // the list of the repository's project
  const LIST = `${BASE}/p/${await server.handle(repo)}/`;
  if (!agentProject.endsWith("/studio/.git")) throw new Error(`the agent's asset has project ${agentProject}`);

  const concept = { name: "Kesä konsepti.png", type: "image/png", bytes: await png(640, 400, { r: 200, g: 150, b: 60 }) };
  const mood = { name: "mood.png", type: "image/png", bytes: await png(320, 200, { r: 60, g: 160, b: 90 }) };
  // v2's picture under a new name, as an owner re-exports it: it replaces v1's, it does not join it
  const concept2 = { name: "Kesä konsepti v2.png", type: "image/png", bytes: await png(640, 400, { r: 90, g: 40, b: 160 }) };

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  // the failed upload this test makes on purpose is a console error of its own
  page.on("console", (m) => m.type() === "error" && !/status of 413/.test(m.text()) && problems.push(m.text()));

  // a search that hides Sky: the dialog still knows its slug and its project
  const searched = page.waitForResponse((r) => /\/api\/assets\?q=moo/.test(r.url()));
  await page.goto(`${LIST}?q=moo`);
  await searched;
  if (await page.getByRole("link", { name: "Sky" }).count()) throw new Error("the search for moo shows Sky");

  // the overlay held over the list in each theme: a backdrop that hides the table under it, and its words on an
  // opaque surface with a readable contrast
  for (const theme of ["Light", "Dark"]) {
    await page.getByRole("radio", { name: theme }).click();
    const read = await holdOverlay(page, [mood], `drop-overlay-${theme.toLowerCase()}-1440`);
    if (read.backdrop < 0.75 || read.surface < 0.99 || read.contrast < 4.5)
      throw new Error(`the overlay in ${theme}: ${JSON.stringify(read)}`);
    ok(`the drop overlay in ${theme} has a backdrop (alpha ${read.backdrop}) and its words a contrast of ${read.contrast} on an opaque surface`);
  }

  // a drop of two pictures on the Assets list: the overlay, then the dialog with what Spiffa guessed
  const overlay = await dragFiles(page, [concept, mood]);
  if (overlay !== "Drop to add a new asset") throw new Error(`the overlay read ${JSON.stringify(overlay)}`);
  const dialog = page.getByRole("dialog", { name: "New asset" });
  await dialog.waitFor();
  const field = (name) => dialog.getByRole("textbox", { name });
  const create = dialog.getByRole("button", { name: "Create" });
  // a Select's trigger, named by its value and its label
  const chosen = async (label) => (await dialog.getByRole("button", { name: new RegExp(`${label}$`) }).innerText()).trim();
  // the projects are the assets there are, read as the dialog opens: the Project Select is off until they are
  await until(async () => !(await dialog.getByRole("button", { name: /Project$/ }).isDisabled()), 10000, "the projects did not load");
  const guessed = {
    name: await field("Name").inputValue(),
    slug: await field("Slug").inputValue(),
    kind: await chosen("Kind"),
    project: await chosen("Project"),
    roles: [await chosen("Role of Kesä konsepti.png"), await chosen("Role of mood.png")],
  };
  // the Project's trigger reads its label, then its folder
  guessed.project = guessed.project.split(/\s+/)[0];
  const want = { name: "Kesä konsepti", slug: "kesa-konsepti", kind: "Image", project: "studio", roles: ["image", "reference"] };
  if (JSON.stringify(guessed) !== JSON.stringify(want)) throw new Error(`the dialog guessed ${JSON.stringify(guessed)}`);
  await until(async () => (await dialog.getByRole("progressbar").count()) === 0 && !(await create.isDisabled()), 10000, "the uploads did not finish");
  ok(`dropping two pictures on the Assets list shows "Drop to add a new asset" and opens the dialog: ${JSON.stringify(guessed)}`);
  await shot(page, "drop-dialog-1440");

  // the slug is checked as it is typed
  await field("Slug").fill("Kesä");
  await dialog.getByText("Use lowercase letters").waitFor();
  if (!(await create.isDisabled())) throw new Error("Create is enabled with a slug the server refuses");
  await field("Slug").fill("sky");
  await dialog.getByText("Another asset has this slug").waitFor();
  await field("Slug").fill("kesa-konsepti");
  ok("the slug is checked live: a character outside the pattern, or another asset's slug (one the search hides), disables Create");

  // Create: a new image asset whose v1 holds both files, in the agent's project
  await create.click();
  await page.waitForURL(/\/a\/kesa-konsepti\/v\/1$/);
  const made = await owner("GET", "/api/assets/kesa-konsepti");
  const v1 = await owner("GET", "/api/assets/kesa-konsepti/-/versions/1");
  const v1Files = v1.files.map((f) => `${f.role}:${f.name}`).sort();
  if (made.kind !== "image" || made.name !== "Kesä konsepti" || JSON.stringify(v1Files) !== JSON.stringify(["image:Kesä konsepti.png", "reference:mood.png"])) {
    throw new Error(`Create made ${made.kind} ${made.name} with ${v1Files}`);
  }
  if (made.project !== agentProject) throw new Error(`the new asset's project is ${made.project}, the agent's ${agentProject}`);
  ok(`Create makes an image asset whose v1 holds both files, in the agent's project ${made.project}`);

  // the owner's note on it reaches that repository's agents
  await owner("POST", "/api/assets/kesa-konsepti/-/threads", { version: 1, body: "Warmer light, please.", clientId: crypto.randomUUID() });
  const inbox = inRepo(bin, "inbox", "--as", "claude-code");
  if (!/- kesa-konsepti: 1 thread/.test(inbox)) throw new Error(`spiffa inbox in the repository said: ${inbox}`);
  ok("the owner's note on the dropped asset is in spiffa inbox run in the agent's repository");

  // a drop on the asset page publishes v2: the new picture, v1's reference kept; an upload the server refuses (a 4xx,
  // which tus does not try again) waits for Try again
  await page.getByRole("tab", { name: /^Review/ }).waitFor();
  let failOnce = true;
  await page.route(UPLOADS, (route) => {
    if (!failOnce) return route.continue();
    failOnce = false;
    return route.fulfill({ status: 413, contentType: "text/plain", body: "ERR_UPLOAD_SIZE_EXCEEDED: upload's size exceeded\n" });
  });
  const onAsset = await dragFiles(page, [concept2]);
  if (onAsset !== "Drop to publish v2") throw new Error(`the overlay on the asset read ${JSON.stringify(onAsset)}`);
  const next = page.getByRole("dialog", { name: "New version of Kesä konsepti" });
  await next.waitFor();
  await next.getByText("Couldn't upload Kesä konsepti v2.png").waitFor();
  const publish = next.getByRole("button", { name: "Publish v2" });
  if (!(await publish.isDisabled())) throw new Error("Publish is enabled while an upload failed");
  await sleep(300);
  await shot(page, "drop-retry-1440");
  await next.getByRole("button", { name: "Try again" }).click();
  const keep = next.getByRole("switch", { name: "Keep the other files of v1" });
  if (!(await keep.isChecked())) throw new Error("Keep the other files of v1 is off");
  await until(async () => !(await publish.isDisabled()), 10000, "Publish v2 stays disabled after Try again");
  await page.unroute(UPLOADS);
  ok("a drop on the asset page opens Publish v2 with Keep the other files of v1 on; a refused upload keeps the dialog open with Try again");
  await shot(page, "drop-version-1440");
  await publish.click();
  await page.waitForURL(/\/a\/kesa-konsepti\/v\/2$/);
  const v2 = await owner("GET", "/api/assets/kesa-konsepti/-/versions/2");
  const v2Files = v2.files.map((f) => `${f.role}:${f.name}`).sort();
  const newImage = v2.files.find((f) => f.role === "image");
  const kept = v2.files.find((f) => f.role === "reference");
  if (JSON.stringify(v2Files) !== JSON.stringify(["image:Kesä konsepti v2.png", "reference:mood.png"])) throw new Error(`v2 holds ${v2Files}`);
  if (newImage.hash === v1.files.find((f) => f.role === "image").hash || kept.hash !== v1.files.find((f) => f.role === "reference").hash) {
    throw new Error("v2 did not take the new picture and keep v1's reference");
  }
  ok("Publish v2 makes v2 with the new picture in place of v1's (another name) and v1's reference kept");

  // a new asset made on /assets, the list of the assets in no project, goes into the project chosen in the dialog
  await page.goto(`${BASE}/assets`);
  await dragFiles(page, [mood]);
  const loose = page.getByRole("dialog", { name: "New asset" });
  await loose.waitFor();
  await until(async () => !(await loose.getByRole("button", { name: /Project$/ }).isDisabled()), 10000, "the projects did not load on /assets");
  await loose.getByRole("textbox", { name: "Name" }).fill("Mood board");
  await loose.getByRole("textbox", { name: "Slug" }).fill("mood-board");
  const looseCreate = loose.getByRole("button", { name: "Create" });
  await until(async () => (await loose.getByRole("progressbar").count()) === 0 && !(await looseCreate.isDisabled()), 10000, "Create stayed disabled on /assets");
  await looseCreate.click();
  await page.waitForURL(/\/a\/mood-board\/v\/1$/);
  const board = await owner("GET", `/api/assets/mood-board?project=${encodeURIComponent(repo)}`);
  if (board.project !== agentProject) throw new Error(`the asset made on /assets is in ${JSON.stringify(board.project)}, not the chosen ${agentProject}`);
  if (!new URL(page.url()).pathname.startsWith(`/p/${await server.handle(repo)}/`)) throw new Error(`the asset made on /assets opened at ${page.url()}`);
  ok(`a new asset made on /assets goes into the project chosen in the dialog (${board.project}) and opens there`);

  // a file over uploadMax is refused in its row, and Create stays disabled while it is there
  await page.goto(LIST);
  await page.getByRole("link", { name: "Sky" }).waitFor();
  const big = join(files, "big.bin");
  writeFileSync(big, "");
  truncateSync(big, UPLOAD_MAX + (1 << 20));
  const small = join(files, "small.png");
  writeFileSync(small, mood.bytes);
  const uploaded = [];
  page.on("request", (r) => r.method() === "POST" && UPLOADS.test(r.url()) && uploaded.push(uploadName(r)));
  const addFiles = page.getByRole("button", { name: "Add files" });
  const pick = async (...paths) => {
    const [chooser] = await Promise.all([page.waitForEvent("filechooser"), addFiles.click()]);
    if (!chooser.isMultiple()) throw new Error("the file picker takes one file");
    await chooser.setFiles(paths);
  };
  await pick(small, big);
  const fresh = page.getByRole("dialog", { name: "New asset" });
  await fresh.getByText("big.bin is 12 MB; Spiffa takes files up to 10 MB").waitFor();
  await until(async () => (await fresh.getByRole("progressbar").count()) === 0, 10000, "small.png did not upload");
  await sleep(300);
  if (!(await fresh.getByRole("button", { name: "Create" }).isDisabled())) throw new Error("Create is enabled with a file over uploadMax in the dialog");
  if (!uploaded.includes("small.png") || uploaded.includes("big.bin")) throw new Error(`the uploads started: ${uploaded.join(", ")}`);
  ok("a file over uploadMax is refused in its row in planUpload's words, never sent, and Create stays disabled");
  await shot(page, "drop-too-large-1440");
  await fresh.getByRole("button", { name: "Cancel" }).click();
  await fresh.waitFor({ state: "detached" });

  // at 390 px Add files opens the dialog through the file picker, whose input asks for no camera
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  if ((await page.locator('input[type="file"]').first().getAttribute("capture")) !== null) throw new Error("the file input asks for the camera");
  await pick(small);
  const phone = page.getByRole("dialog", { name: "New asset" });
  await phone.waitFor();
  await until(async () => (await phone.getByRole("progressbar").count()) === 0, 10000, "the upload did not finish at 390 px");
  const box = await phone.boundingBox();
  if (!box || box.x < 0 || box.x + box.width > 390) throw new Error(`the dialog ${JSON.stringify(box)} does not fit 390 px`);
  ok("at 390 px Add files opens the dialog through the file picker, which asks for no camera");
  await shot(page, "drop-dialog-390");
  await phone.getByRole("button", { name: "Cancel" }).click();
  await page.setViewportSize({ width: 1440, height: 900 });

  // a code review shows no overlay
  seedCodeReview(server);
  const review = (await owner("GET", "/api/assets")).find((a) => a.kind === "code");
  await page.goto(`${BASE}/a/${review.slug}`);
  await page.getByRole("tab", { name: /^Conversation/ }).waitFor();
  const onCode = await dragFiles(page, [mood], { drop: false });
  if (onCode !== null) throw new Error(`a code review shows the overlay ${JSON.stringify(onCode)}`);
  ok("a drag over a code review shows no overlay");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
