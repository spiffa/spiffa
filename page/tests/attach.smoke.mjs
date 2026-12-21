// Attach (ui-spec.md section 18, "Attach") in headless Chromium against a seeded server of its own: a reply's
// paperclip opens a file picker that takes several files and asks for no camera; each chosen file uploads at once,
// as a Chip with a ProgressBar while it goes, and Send waits for it; the files are kept in the reply's server draft
// (role attachment, meta.name), so a reload before Send shows both Chips again; a picture of another role kept in the
// same draft (a pin's preview) shows no Chip and stays in the draft; a file over the server's uploadMax (SPIFFA_UPLOAD_MAX,
// 10 MiB here) is refused with a toast and never sent; a Chip's Remove takes its file off the draft; at 390 px the paperclip is in the composer; while the
// reply is on its way the paperclip waits; after Send the reply shows the picture and a link "notes.txt · 1.0 KB",
// and the API has both files with role attachment, and the preview with its role.
//   node page/tests/attach.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go
// to page/tests/out/, to be looked at against the spec.
import { truncateSync, writeFileSync } from "node:fs";
import { createRequire } from "node:module";
import { join } from "node:path";
import { SPIFFA, launch, notOk, ok, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, so there is no tunnel
const PORT = 7769;
const TUNNEL_PORT = 7770;
const METRICS = 7771;
const BASE = `http://127.0.0.1:${PORT}`;
// the uploads (tus) and the replies, which this test holds on their way
const UPLOADS = /\/api\/uploads\//;
const UPLOAD_MAX = 10 << 20;
const REPLIES = /\/api\/threads\/[^/]+\/comments(\?|$)/;
const sharp = createRequire(import.meta.url)(join(SPIFFA, "derive", "node_modules", "sharp"));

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

let server;
let browser;
try {
  server = await startServer("attach-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, env: { SPIFFA_UPLOAD_MAX: String(UPLOAD_MAX) } });
  const { bin, files, owner, home, env } = server;
  writeFileSync(join(files, "sky.png"), await png(480, 320, { r: 70, g: 110, b: 200 }));
  run(bin, ["publish", "sky", "--kind", "image", "--name", "Sky", "--file", `image=${join(files, "sky.png")}`, "--as", "claude-code"], { cwd: home, env });
  const { id: threadId } = await owner("POST", "/api/assets/sky/-/threads", { version: 1, body: "The sky is too flat.", clientId: crypto.randomUUID() });

  // the files the owner picks: a picture, 1 KB of notes, one more picture, and 1 MiB over uploadMax, sparse, so it takes
  // no room
  const shotPng = join(files, "shot.png");
  writeFileSync(shotPng, await png(320, 200, { r: 220, g: 120, b: 60 }));
  const notes = join(files, "notes.txt");
  writeFileSync(notes, "n".repeat(1023) + "\n");
  const extra = join(files, "extra.png");
  writeFileSync(extra, await png(64, 64, { r: 90, g: 160, b: 90 }));
  const big = join(files, "big.bin");
  writeFileSync(big, "");
  truncateSync(big, UPLOAD_MAX + (1 << 20));

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  const uploaded = [];
  page.on("request", (r) => r.method() === "POST" && UPLOADS.test(r.url()) && uploaded.push(Buffer.from(/(?:^|,)name ([^,]*)/.exec(r.headers()["upload-metadata"])[1], "base64").toString()));

  await page.goto(`${BASE}/a/sky/v/1`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const thread = page.locator(`article[data-thread="${threadId}"]`);
  await thread.getByRole("button", { name: "Reply" }).click();
  await thread.getByRole("textbox", { name: "Reply" }).fill("Like this, and the notes say why.");
  const attach = thread.getByRole("button", { name: "Attach files" });
  const send = thread.getByRole("button", { name: "Reply", exact: true });
  const chips = thread.getByRole("list", { name: "Attached files" }).getByRole("listitem");
  const pick = async (...paths) => {
    const [chooser] = await Promise.all([page.waitForEvent("filechooser"), attach.click()]);
    if (!chooser.isMultiple()) throw new Error("the file picker takes one file");
    await chooser.setFiles(paths);
  };
  await attach.waitFor();
  if ((await thread.locator('input[type="file"]').getAttribute("capture")) !== null) throw new Error("the file input asks for the camera");
  ok("the reply composer has Attach files, whose file input asks for no camera, so a phone offers its camera and its files");

  // the uploads held on their way: each Chip has its ProgressBar, and Send waits
  let release;
  const held = new Promise((resolve) => (release = resolve));
  await page.route(UPLOADS, async (route) => {
    await held;
    return route.continue();
  });
  await pick(shotPng, notes);
  await thread.getByRole("progressbar", { name: "Uploading shot.png" }).waitFor();
  await thread.getByRole("progressbar", { name: "Uploading notes.txt" }).waitFor();
  if (!(await send.isDisabled())) throw new Error("Send is enabled while files upload");
  await shot(page, "attach-uploading-1440");
  release();
  await until(async () => (await chips.count()) === 2 && (await thread.getByRole("progressbar").count()) === 0, 5000, "the uploads did not finish");
  await page.unroute(UPLOADS);
  if (await send.isDisabled()) throw new Error("Send stays disabled after the uploads");
  const labels = (await chips.allInnerTexts()).map((s) => s.trim()).sort();
  if (labels[0] !== "notes.txt · 1.0 KB" || !/^shot\.png · [\d.]+ (B|KB)$/.test(labels[1])) throw new Error(`the Chips read ${JSON.stringify(labels)}`);
  ok(`Attach files opens a picker for several files; both upload at once, each a Chip with a ProgressBar while it goes, Send waiting for them: ${labels.join(", ")}`);

  // the reply's server draft keeps them, with role attachment and their names
  const draftKey = `reply:${threadId}`;
  const stored = async () => (await owner("GET", "/api/drafts?asset=sky")).find((d) => d.key === draftKey);
  await until(
    async () => {
      const d = await stored();
      const kept = (d?.attachments ?? []).map((a) => `${a.role}:${a.meta?.name}`).sort();
      return JSON.stringify(kept) === JSON.stringify(["attachment:notes.txt", "attachment:shot.png"]) || JSON.stringify(kept);
    },
    5000,
    "the server draft does not keep both files",
  );
  // a picture the spot keeps in the same draft, as a pin's preview (role preview), is not one the owner attached
  const preview = (await owner("GET", "/api/assets/sky/-/versions/1")).files[0];
  const kept = await stored();
  await owner("PUT", `/api/drafts/${encodeURIComponent(draftKey)}`, {
    body: kept.body,
    asset: kept.asset,
    version: kept.version,
    anchor: kept.anchor,
    data: kept.data,
    attachments: [...kept.attachments.map(({ hash, role, meta }) => ({ hash, role, meta })), { hash: preview.hash, role: "preview" }],
  });
  // the files the owner attached, and the draft's others, by role
  const ofRole = async (role) => ((await stored())?.attachments ?? []).filter((a) => a.role === role).length;
  await page.reload();
  await until(async () => (await chips.count()) === 2, 10000, "a reload lost the Chips");
  if ((await thread.getByRole("textbox", { name: "Reply" }).inputValue()) !== "Like this, and the notes say why.") throw new Error("a reload lost the text");
  const reloaded = (await chips.allInnerTexts()).map((s) => s.trim());
  if (reloaded.some((label) => !/^(notes|shot)\./.test(label))) throw new Error(`the Chips after a reload read ${JSON.stringify(reloaded)}`);
  ok("the reply's server draft keeps both files (role attachment, meta.name), and a reload before Send shows both Chips again, and none for the preview the draft also keeps");

  // a file over uploadMax is refused with a toast, and never sent
  await pick(big);
  await page.getByText("big.bin is 12 MB; Spiffa takes files up to 10 MB").waitFor({ timeout: 3000 });
  await sleep(300);
  if ((await chips.count()) !== 2 || uploaded.includes("big.bin")) throw new Error(`the file over uploadMax was taken: ${await chips.count()} Chips, uploads ${uploaded.join(", ")}`);
  ok("a file over uploadMax is refused with a toast in planUpload's words and never uploaded");

  // a Chip's button takes its file off the draft
  await pick(extra);
  await until(async () => (await chips.count()) === 3 && (await ofRole("attachment")) === 3, 5000, "the third file did not join the draft");
  await thread.getByRole("button", { name: "Remove extra.png" }).click();
  await until(async () => (await chips.count()) === 2, 5000, "Remove left the Chip");
  await until(async () => (await ofRole("attachment")) === 2 || JSON.stringify((await stored())?.attachments.map((a) => a.meta.name)), 5000, "the draft kept the removed file");
  if ((await ofRole("preview")) !== 1) throw new Error("the draft lost its preview");
  ok("Remove takes a file off the composer and off its server draft, and leaves the draft's preview");
  await shot(page, "attach-composer-1440");

  // at 390 px the paperclip is in the composer, between its text and its Send, on the screen
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  await attach.scrollIntoViewIfNeeded();
  const [text, clip, button] = await Promise.all([thread.getByRole("textbox", { name: "Reply" }).boundingBox(), attach.boundingBox(), send.boundingBox()]);
  if (!clip || clip.x < 0 || clip.x + clip.width > 390 || clip.y < text.y + text.height || clip.y + clip.height > button.y + button.height + 1) {
    throw new Error(`the paperclip ${JSON.stringify(clip)} is not between the text ${JSON.stringify(text)} and Send ${JSON.stringify(button)} on a 390 px screen`);
  }
  ok("at 390 px Attach files is in the composer, on the screen");
  await shot(page, "attach-composer-390");

  // Send, held on its way: the paperclip waits for the answer, so no file can join a reply already sent and bring
  // its sent text back as a draft once the composer has closed
  await page.setViewportSize({ width: 1440, height: 900 });
  let answer;
  const answered = new Promise((resolve) => (answer = resolve));
  await page.route(REPLIES, async (route) => {
    if (route.request().method() === "POST") await answered;
    return route.continue();
  });
  await send.click();
  await until(() => attach.isDisabled(), 3000, "Attach files is enabled while the reply is on its way");
  const picker = page.waitForEvent("filechooser", { timeout: 1000 }).catch(() => null);
  await attach.click({ force: true });
  if (await picker) throw new Error("Attach files opened the file picker while the reply was on its way");
  answer();
  const comment = thread.locator("[data-comment]", { hasText: "Like this, and the notes say why." });
  await comment.waitFor();
  await page.unroute(REPLIES);
  ok("while the reply is on its way Attach files is disabled and opens no picker");

  // the answer: the reply shows the picture and the notes' link, and the API has both files with role attachment
  const picture = comment.getByRole("img", { name: "shot.png" });
  await picture.waitFor();
  await until(() => picture.evaluate((img) => img.complete && img.naturalWidth === 320), 5000, "the attached picture did not load");
  const link = comment.getByRole("link", { name: "notes.txt · 1.0 KB" });
  if (!/\/api\/blobs\/[0-9a-f]{64}\?name=notes\.txt$/.test(await link.getAttribute("href"))) throw new Error(`the notes link goes to ${await link.getAttribute("href")}`);
  const sentReply = (await owner("GET", "/api/assets/sky/-/threads")).find((t) => t.id === threadId).comments.at(-1);
  const roles = sentReply.attachments.map((a) => `${a.role}:${a.meta?.name}:${a.mime.split(";")[0]}`).sort();
  const want = ["attachment:notes.txt:text/plain", "attachment:shot.png:image/png", "preview:undefined:image/png"];
  if (JSON.stringify(roles) !== JSON.stringify(want)) throw new Error(`the reply's attachments: ${roles}`);
  await until(async () => (await stored()) === undefined, 5000, "the draft is still stored after Send");
  ok("after Send the reply shows the picture and the link notes.txt · 1.0 KB; the API has both with role attachment, and the draft's preview; the draft is gone");
  await comment.scrollIntoViewIfNeeded();
  await shot(page, "attach-comment-1440");
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(300);
  await comment.scrollIntoViewIfNeeded();
  await shot(page, "attach-comment-390");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
