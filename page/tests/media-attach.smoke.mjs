// Attached clips and dropped media (ui-spec.md sections 32 and 33, "Attached clips") in headless Chromium against a
// server of its own:
//   - a reply with a 2 s video and a WAV attached shows both inline, each with its name and size, and asks for neither
//     until ▶; both then play;
//   - a reply with hlg.mp4 attached (HEVC, which this Chromium cannot decode) shows its name, its size, "This browser
//     can't play this clip" and Download, which fetches the blob, decided by canPlayType before ▶ or by the media
//     error after it, with no spinner;
//   - tone-1k.wav dropped on the Assets list makes an audio asset whose Review tab is the sound view;
//   - a file over the server's uploadMax (SPIFFA_UPLOAD_MAX, 10 MiB here) dropped on the Assets list and one attached to
//     a reply are refused in the same words (the Drop dialog's row and the Attach toast, uploads.js planUpload), and no
//     request carries it;
//   - at 390 px the clip fits the conversation's column; the console stays clean.
//   node page/tests/media-attach.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Screenshots go to page/tests/out/ (media-attach-*.png).
import { mkdirSync, readFileSync, statSync, truncateSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { FFMPEG, launch, mediaFixtures, notOk, ok, run, sharp, shot, sleep, startServer } from "./harness.mjs";

const PORTS = { port: 8012, tunnelPort: 8013, metrics: 8014 };
// the requests that start an upload (tus)
const UPLOADS = /\/api\/uploads\/$/;
const UPLOAD_MAX = 10 << 20;
const BIG = UPLOAD_MAX + (1 << 20);
const TOO_LARGE = "big.bin is 12 MB; Spiffa takes files up to 10 MB";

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

// Drags `files` over the page as from the desktop and drops them: each {name, type} with its `bytes`, or `size`
// zero bytes made in the page (no large file crosses into it). Answers what the overlay read.
async function dropFiles(page, files) {
  const data = await page.evaluateHandle(
    (list) => {
      const dt = new DataTransfer();
      for (const f of list) {
        const body = f.b64 ? Uint8Array.from(atob(f.b64), (c) => c.charCodeAt(0)) : new Uint8Array(f.size);
        dt.items.add(new File([body], f.name, { type: f.type }));
      }
      return dt;
    },
    files.map((f) => ({ name: f.name, type: f.type, size: f.size, b64: f.bytes?.toString("base64") })),
  );
  await page.dispatchEvent("body", "dragenter", { dataTransfer: data });
  await page.dispatchEvent("body", "dragover", { dataTransfer: data });
  await sleep(200);
  const zone = page.locator("[data-drop-zone]");
  const words = (await zone.count()) ? (await zone.innerText()).trim() : null;
  await page.dispatchEvent("body", "drop", { dataTransfer: data });
  return words;
}

let server;
let browser;
try {
  server = await startServer("media-attach-smoke", { ...PORTS, env: { SPIFFA_UPLOAD_MAX: String(UPLOAD_MAX) } });
  const { bin, files, owner, home, env } = server;
  const media = mediaFixtures();

  // the files the owner attaches: a 2 s H.264 clip with sound, the WAV, the HEVC clip and 1 MiB over uploadMax, sparse
  const clip = join(files, "clip.mp4");
  run(FFMPEG, ["-nostdin", "-hide_banner", "-loglevel", "error", "-y", "-i", join(media, "count-24.mp4"), "-t", "2", "-c:v", "libx264", "-crf", "20", "-pix_fmt", "yuv420p", "-c:a", "aac", clip]);
  const wav = join(media, "tone-1k.wav");
  const hlg = join(media, "hlg.mp4");
  const big = join(files, "big.bin");
  writeFileSync(big, "");
  truncateSync(big, BIG);

  // an asset in a project, so a dropped file has a project to go into, and a thread on it
  const repo = join(home, "studio");
  mkdirSync(repo);
  const inRepo = (cmd, ...args) => run(cmd, args, { cwd: repo, env });
  inRepo("git", "init", "-q", "-b", "main");
  writeFileSync(join(repo, "README.md"), "# Studio\n");
  inRepo("git", "add", "README.md");
  inRepo("git", "commit", "-q", "-m", "start");
  writeFileSync(join(files, "sky.png"), await sharp({ create: { width: 480, height: 320, channels: 3, background: { r: 70, g: 110, b: 200 } } }).png().toBuffer());
  inRepo(bin, "publish", "sky", "--kind", "image", "--name", "Sky", "--file", `image=${join(files, "sky.png")}`, "--as", "claude-code");
  const { id: threadId } = await owner("POST", "/api/assets/sky/-/threads", { version: 1, body: "The sky needs a sound.", clientId: crypto.randomUUID() });

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  const asked = [];
  page.on("request", (r) => asked.push(r));
  const blobAsked = (hash) => asked.filter((r) => new URL(r.url()).pathname === `/api/blobs/${hash}`).length;

  await page.goto(`${server.base}/a/sky/v/1`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  const thread = page.locator(`article[data-thread="${threadId}"]`);
  // a reply with `paths` attached, sent: answers its comment and the files the API holds on it
  const reply = async (text, paths) => {
    await thread.getByRole("button", { name: "Reply" }).click();
    await thread.getByRole("textbox", { name: "Reply" }).fill(text);
    const [chooser] = await Promise.all([page.waitForEvent("filechooser"), thread.getByRole("button", { name: "Attach files" }).click()]);
    await chooser.setFiles(paths);
    const chips = thread.getByRole("list", { name: "Attached files" }).getByRole("listitem");
    await until(async () => (await chips.count()) === paths.length && (await thread.getByRole("progressbar").count()) === 0, 15000, "the uploads did not finish");
    await thread.getByRole("button", { name: "Reply", exact: true }).click();
    const comment = thread.locator("[data-comment]", { hasText: text });
    await comment.waitFor();
    const sent = (await owner("GET", "/api/assets/sky/-/threads")).find((t) => t.id === threadId).comments.at(-1);
    return [comment, Object.fromEntries(sent.attachments.map((a) => [a.meta.name, a]))];
  };

  // a 2 s clip and a WAV play inline, and nothing is fetched until ▶
  const [both, held] = await reply("The clip and its sound.", [clip, wav]);
  const video = both.locator("video");
  const audio = both.locator("audio");
  await video.waitFor();
  await audio.waitFor();
  for (const [el, name] of [
    [video, "clip.mp4"],
    [audio, "tone-1k.wav"],
  ]) {
    if ((await el.getAttribute("preload")) !== "none" || (await el.getAttribute("controls")) === null) throw new Error(`${name}'s element is not controls preload="none"`);
  }
  const labels = (await both.locator("p").allInnerTexts()).filter((t) => t.includes(" · "));
  if (!labels.some((t) => /^clip\.mp4 · [\d.]+ KB$/.test(t)) || !labels.includes("tone-1k.wav · 768 KB")) throw new Error(`the clips are named ${JSON.stringify(labels)}`);
  await sleep(1000);
  if (blobAsked(held["clip.mp4"].hash) || blobAsked(held["tone-1k.wav"].hash)) throw new Error("a clip was fetched before ▶");
  ok(`a reply with a 2 s clip and a WAV shows both inline, controls preload="none", named ${labels.join(", ")}, and fetches neither before ▶`);
  await both.scrollIntoViewIfNeeded();
  await shot(page, "media-attach-clips-1440");
  for (const [el, name, past] of [
    [video, "clip.mp4", 1],
    [audio, "tone-1k.wav", 1],
  ]) {
    await el.evaluate((m) => m.play());
    await page.waitForFunction(([m, s]) => m.currentTime > s, [await el.elementHandle(), past], { timeout: 20_000 });
    await el.evaluate((m) => m.pause());
    if (!blobAsked(held[name].hash)) throw new Error(`${name} played without asking for its blob`);
  }
  if ((await video.evaluate((v) => v.videoWidth)) !== 320) throw new Error("the clip has no picture");
  ok("▶ plays each of them past 1 s from its blob");

  // the HEVC clip: its name, its size, why, and Download, with no spinner
  const [hevc, heldHevc] = await reply("A clip from a phone.", [hlg]);
  const cannot = hevc.getByText("This browser can't play this clip");
  let decided = "canPlayType";
  if (!(await cannot.count())) {
    decided = "the media error";
    await hevc.locator("video").evaluate((m) => m.play().catch(() => {}));
  }
  await cannot.waitFor({ timeout: 20_000 });
  const size = heldHevc["hlg.mp4"].size;
  const hevcText = await hevc.innerText();
  if (!/hlg\.mp4 · [\d.]+ KB/.test(hevcText)) throw new Error(`the clip reads ${JSON.stringify(hevcText)}`);
  if (await hevc.locator("video").count()) throw new Error("the clip it cannot play keeps its <video>");
  if (await hevc.locator('[data-slot="spinner-icon"]').count()) throw new Error("a spinner shows for the clip it cannot play");
  const [download] = await Promise.all([page.waitForEvent("download"), hevc.getByRole("link", { name: "Download" }).click()]);
  if (download.suggestedFilename() !== "hlg.mp4" || statSync(await download.path()).size !== size || !download.url().includes(heldHevc["hlg.mp4"].hash)) {
    throw new Error(`Download fetched ${download.url()} as ${download.suggestedFilename()}`);
  }
  if (!readFileSync(await download.path()).equals(readFileSync(hlg))) throw new Error("Download fetched other bytes");
  ok(`hlg.mp4 shows its name and size, "This browser can't play this clip" and Download (decided by ${decided}), which fetches the blob; no spinner`);
  await hevc.scrollIntoViewIfNeeded();
  await shot(page, "media-attach-cannot-1440");

  // at 390 px the clip fits the column
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(400);
  await video.scrollIntoViewIfNeeded();
  const [box, column] = await Promise.all([video.boundingBox(), both.boundingBox()]);
  if (box.x < column.x - 0.5 || box.x + box.width > column.x + column.width + 0.5 || box.x + box.width > 390) {
    throw new Error(`the clip ${JSON.stringify(box)} leaves its column ${JSON.stringify(column)} at 390 px`);
  }
  if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  ok(`at 390 px the clip, ${Math.round(box.width)} px wide, fits the column`);
  await shot(page, "media-attach-clips-390");
  await page.setViewportSize({ width: 1440, height: 900 });

  // a file over uploadMax attached is refused with a toast in planUpload's words, and never sent
  await thread.getByRole("button", { name: "Reply" }).click();
  const [chooser] = await Promise.all([page.waitForEvent("filechooser"), thread.getByRole("button", { name: "Attach files" }).click()]);
  await chooser.setFiles(big);
  const toast = page.getByText(TOO_LARGE);
  await toast.waitFor({ timeout: 5000 });
  const toastWords = (await toast.innerText()).trim();
  await shot(page, "media-attach-too-large-toast-1440");
  await thread.getByRole("button", { name: "Cancel" }).click();

  // dropped on the Assets list: refused in its row in the same words
  await page.goto(`${server.base}/p/${await server.handle(repo)}/`);
  await page.getByRole("link", { name: "Sky" }).waitFor();
  await dropFiles(page, [{ name: "big.bin", type: "", size: BIG }]);
  const fresh = page.getByRole("dialog", { name: "New asset" });
  const row = fresh.getByText(TOO_LARGE);
  await row.waitFor();
  const rowWords = (await row.innerText()).trim();
  if (rowWords !== toastWords || rowWords !== TOO_LARGE) throw new Error(`the row reads ${JSON.stringify(rowWords)}, the toast ${JSON.stringify(toastWords)}`);
  const sentBig = asked.filter((r) => UPLOADS.test(r.url()) && /(?:^|,)name YmlnLmJpbg==(?:,|$)/.test(r.headers()["upload-metadata"] ?? ""));
  if (sentBig.length) throw new Error("the file over uploadMax was sent");
  ok(`a file over uploadMax is refused in the same words by the Attach toast and the Drop dialog's row, and never sent: ${TOO_LARGE}`);
  await shot(page, "media-attach-too-large-drop-1440");
  await fresh.getByRole("button", { name: "Cancel" }).click();
  await fresh.waitFor({ state: "detached" });

  // tone-1k.wav dropped on the Assets list makes an audio asset whose Review tab is the sound view
  const overlay = await dropFiles(page, [{ name: "tone-1k.wav", type: "audio/wav", bytes: readFileSync(wav) }]);
  if (overlay !== "Drop to add a new asset") throw new Error(`the overlay read ${JSON.stringify(overlay)}`);
  const dialog = page.getByRole("dialog", { name: "New asset" });
  await dialog.waitFor();
  const kind = (await dialog.getByRole("button", { name: /Kind$/ }).innerText()).trim();
  if (!kind.startsWith("Audio")) throw new Error(`the dialog guessed the kind ${JSON.stringify(kind)}`);
  const create = dialog.getByRole("button", { name: "Create" });
  await until(async () => (await dialog.getByRole("progressbar").count()) === 0 && !(await create.isDisabled()), 15000, "Create stayed disabled");
  await create.click();
  await page.waitForURL(/\/a\/tone-1k\/v\/1$/);
  const made = await owner("GET", "/api/assets/tone-1k/-/versions/1");
  if ((await owner("GET", "/api/assets/tone-1k")).kind !== "audio" || made.files[0]?.role !== "audio") throw new Error(`tone-1k v1 holds ${JSON.stringify(made.files.map((f) => f.role))}`);
  await page.getByRole("tab", { name: /^Review/ }).click();
  await page.locator("[data-audio-view] [data-waveform]").waitFor({ timeout: 20_000 });
  ok("tone-1k.wav dropped on the Assets list makes an audio asset whose Review tab is the sound view");
  await shot(page, "media-attach-dropped-sound-1440");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
