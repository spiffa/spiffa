// The asset page's finer behaviour in headless Chromium against a seeded server of its own (ui-spec.md sections 4 to
// 6, 9, 10 and 12): a composer that opened before its draft came takes it, text typed while a comment is on its way
// stays, a send that failed after its composer went is sent by Try again from the stored draft, a live resolve keeps
// the open reply with its text and focus, a draft in a resolved thread or a Viewed file shows after a reload, the
// version picker marks the versions that hold drafts, the heading's repository, Spiffa's avatar and a long note's
// Show more, the asset list's "Spiffa", a thread's address that waits for its version and its diff, comparing with a
// linked asset's newest while it is read, and the actions row while another version loads. A comment sent right after
// it was typed leaves its box and its draft, with its files, whichever composers came and went since, and on every
// other device that shows it; one whose send failed stays on all of them; and a draft cancelled just before its page
// is left is gone.
//   node page/tests/review.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// PLAYWRIGHT_CORE names playwright-core (else derive/'s pinned copy), SPIFFA_CHROMIUM the browser. Screenshots go
// to page/tests/out/, to be looked at against the spec.
import { mkdirSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { crc32, deflateSync } from "node:zlib";
import { CHROMIUM, notOk, ok, OUT, playwright, run, seedCodeReview, sleep, startServer } from "./harness.mjs";

// the test server's ports, never the real 7531 and 7532; the smoke tests keep to 7741-7753, which no Go test uses
const PORT = 7744;
const TUNNEL_PORT = 7745;
const METRICS = 7746;
const BASE = `http://127.0.0.1:${PORT}`;

// a w×h PNG of one colour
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
  header[8] = 8;
  header[9] = 2;
  const rows = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) rows.set([r, g, b], y * (w * 3 + 1) + 1 + x * 3);
  }
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk("IHDR", header), chunk("IDAT", deflateSync(rows)), chunk("IEND", Buffer.alloc(0))]);
}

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

// holds the page's requests matching `pattern` (and `method`) until the answer's release() is called
async function hold(page, pattern, method = "GET") {
  let release;
  const held = new Promise((resolve) => (release = resolve));
  await page.route(pattern, async (route) => {
    if (route.request().method() !== method) return route.continue();
    await held;
    return route.continue().catch(() => {});
  });
  return async () => {
    release();
    await sleep(50);
    await page.unroute(pattern);
  };
}

let server;
let browser;
try {
  server = await startServer("review-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS });
  const { bin, files, owner, home, env } = server;
  const inRepo = seedCodeReview(server);
  const { token } = await owner("POST", "/api/tokens", { agent: "claude-code" });
  const agent = async (method, path, body) => {
    const res = await fetch(BASE + path, { method, headers: { "Content-Type": "application/json", "X-Spiffa": "1", Authorization: `Bearer ${token}` }, body: JSON.stringify(body) });
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
    return res.json();
  };
  writeFileSync(join(files, "a.png"), png(240, 160, [70, 110, 200]));
  writeFileSync(join(files, "b.png"), png(240, 160, [220, 120, 60]));
  const image = (name) => [{ path: join(files, name), role: "image" }];
  const LONG_NOTE = Array.from({ length: 10 }, (_, i) => `Change ${i + 1}.`).join("\n");
  await agent("POST", "/api/assets/char-08/-/versions", { kind: "image", name: "Hero 08", files: image("a.png"), note: "First." });
  await agent("POST", "/api/assets/char-08/-/versions", { files: image("b.png"), note: LONG_NOTE });
  inRepo(bin, "publish", "char-08/head", "--kind", "image", "--name", "Hero 08 head", "--file", `image=${join(files, "a.png")}`, "--link", "part_of=char-08", "--as", "claude-code");
  inRepo(bin, "publish", "char-08/head", "--file", `image=${join(files, "b.png")}`, "--as", "claude-code");
  const draftUrl = (key) => `/api/drafts/${key.split("/").map(encodeURIComponent).join("/")}`;
  // the key of char-08's general draft on version n, as the server keeps it: named by its project (ui-spec.md section 12)
  const charHandle = (await owner("GET", "/api/assets/char-08")).handle || "-";
  const generalKey = (n) => `general:${charHandle}:char-08/${n}`;
  const threadsOf = (slug) => owner("GET", `/api/assets/${slug}/-/threads`);

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  mkdirSync(OUT, { recursive: true });
  const problems = [];
  // the requests this test fails on purpose are its own doing
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && !/\/api\/assets\/char-08\/-\/threads(\?|$)/.test(m.location().url) && problems.push(m.text()));
  const picker = page.locator('[data-slot="select-trigger"]');
  const option = (v) => page.getByRole("option", { name: new RegExp(`^${v} `) });
  const add = page.locator('section[aria-labelledby="add-title"]');
  const box = add.getByRole("textbox", { name: "Add a comment" });
  // One check, `what` after the finding it checks: a failure is reported, its routes dropped, and the next check
  // runs, so each finding's check tells on its own.
  const step = async (what, body) => {
    try {
      await body();
      ok(what);
    } catch (e) {
      notOk(`${what}: ${e.message.split("\n")[0]}`);
      process.exitCode = 1;
      await page.unrouteAll({ behavior: "ignoreErrors" });
    }
  };
  // what the checks share: the requests they hold, the first thread and its reply field, and the code review
  let release;
  const THREADS = /\/api\/assets\/char-08\/-\/threads(\?|$)/;
  const REPLIES = /\/api\/threads\/[^/]+\/comments(\?|$)/;
  const t1 = page.locator("article[data-thread]", { hasText: "first words" });
  const reply = t1.getByRole("textbox", { name: "Reply" });
  const repo = join(home, "game");
  const [code] = await owner("GET", "/api/assets?kind=code");
  const inView = (id) => async () =>
    page.evaluate((id) => {
      const top = document.querySelector(`article[data-thread="${id}"]`)?.getBoundingClientRect().top;
      return top !== undefined && top >= 0 && top < innerHeight ? true : `top ${top}, scrolled ${scrollY}`;
    }, id);

  // the general composer drawn before the drafts read answered takes its stored draft when it comes
  await step("a composer drawn before its draft came from the server takes it when it comes", async () => {
    await owner("PUT", draftUrl(generalKey(2)), { asset: "char-08", version: 2, anchor: null, body: "MY OLD DRAFT" });
    release = await hold(page, /\/api\/drafts\?asset=char-08(&|$)/);
    await page.goto(`${BASE}/a/char-08/v/2`);
    await page.getByRole("tab", { name: /^Conversation/ }).click();
    await box.waitFor();
    if ((await box.inputValue()) !== "") throw new Error("the drafts read answered before the composer was drawn");
    await release();
    await until(async () => (await box.inputValue()) === "MY OLD DRAFT" || (await box.inputValue()), 3000, "the composer did not take its draft");
    await add.getByRole("button", { name: "Cancel" }).click();
  });

  // text typed while a comment is on its way stays, as the draft, in the general composer and in a reply
  await step("text typed while a comment or a reply is on its way stays, as the draft, and the reply composer stays open", async () => {
    release = await hold(page, THREADS, "POST");
    await box.fill("first words");
    await box.press("Control+Enter");
    await sleep(200);
    await box.pressSequentially(" AND MORE");
    await release();
    await t1.waitFor();
    await sleep(300);
    if ((await box.inputValue()) !== "first words AND MORE") throw new Error(`the general composer reads "${await box.inputValue()}"`);
    await until(
      async () => (await owner("GET", "/api/drafts?asset=char-08")).find((d) => d.key === generalKey(2))?.body === "first words AND MORE",
      3000,
      "the draft is not the text typed during the send",
    );
    release = await hold(page, REPLIES, "POST");
    await t1.getByRole("button", { name: "Reply" }).click();
    await reply.fill("a reply");
    await reply.press("Control+Enter");
    await sleep(200);
    await reply.pressSequentially(" and more");
    await release();
    await t1.locator("[data-comment]", { hasText: "a reply" }).waitFor();
    await sleep(300);
    if (!(await reply.isVisible()) || (await reply.inputValue()) !== "a reply and more") throw new Error("the reply composer closed, or lost what was typed during the send");
    await reply.press("Escape");
    await add.getByRole("button", { name: "Cancel" }).click();
  });

  // a send that fails after its composer went (another version) shows its toast, whose Try again sends the draft
  await step("a comment whose send failed after its composer went is sent by Try again from its draft, on its version, once", async () => {
    await page.route(THREADS, async (route) => {
      if (route.request().method() !== "POST") return route.continue();
      await sleep(1000);
      return route.abort("failed");
    });
    await box.fill("sent from v2");
    await box.press("Control+Enter");
    await picker.click();
    await option("v1").click();
    await page.waitForURL(`${BASE}/p/-/a/char-08/v/1`);
    await page.getByRole("button", { name: "Try again" }).waitFor({ timeout: 5000 });
    await page.unroute(THREADS);
    await page.getByRole("button", { name: "Try again" }).click();
    await until(async () => (await threadsOf("char-08")).some((t) => t.comments[0].body === "sent from v2"), 3000, "Try again sent nothing");
    const fromV2 = (await threadsOf("char-08")).filter((t) => t.comments[0].body === "sent from v2");
    if (fromV2.length !== 1 || fromV2[0].version !== 2) throw new Error(`the threads sent: ${JSON.stringify(fromV2.map((t) => t.version))}`);
    await until(async () => !(await owner("GET", "/api/drafts?asset=char-08")).some((d) => d.key === generalKey(2)), 3000, "the sent draft stayed");
  });

  // an agent's live resolve keeps the open reply on screen with its text and the focus; after a reload the reply
  // draft opens the resolved thread
  await step("a live resolve keeps the open reply, its text and the focus; its draft opens the resolved thread after a reload", async () => {
    const [first] = (await threadsOf("char-08")).filter((t) => t.comments[0].body === "first words");
    await t1.getByRole("button", { name: "Reply" }).click();
    await reply.fill("typing while");
    await agent("PATCH", `/api/threads/${first.id}`, { resolved: true });
    await t1.getByText("Resolved", { exact: true }).waitFor({ timeout: 3000 });
    await sleep(300);
    if (!(await reply.isVisible()) || !(await reply.evaluate((el) => el === document.activeElement))) throw new Error("the reply composer went, or lost the focus");
    await page.keyboard.type(" and on");
    if ((await reply.inputValue()) !== "typing while and on") throw new Error(`the reply reads "${await reply.inputValue()}"`);
    await sleep(800);
    await page.reload();
    await until(async () => (await reply.isVisible()) && (await reply.inputValue()) === "typing while and on", 5000, "the resolved thread hides its reply draft after a reload");
    await reply.press("Escape");
  });

  // a line draft in a Viewed file opens the file after a reload
  await step("a line draft in a Viewed file opens the file after a reload", async () => {
    await page.goto(`${BASE}/a/${code.slug}`);
    await page.getByRole("tab", { name: /^Files changed/ }).click();
    const card = page.locator("article", { has: page.locator("h2", { hasText: "shader.txt" }) });
    await card.locator("tr[data-i] td.num").first().click();
    const line = card.getByRole("textbox", { name: /^Comment on new line 1/ });
    await line.fill("line draft");
    await sleep(800);
    await card.getByText("Viewed", { exact: true }).click();
    await line.waitFor({ state: "detached" });
    await page.reload();
    await until(async () => (await line.isVisible()) && (await line.inputValue()) === "line draft", 5000, "the Viewed file hides its line draft after a reload");
    await line.press("Escape");
    await card.getByText("Viewed", { exact: true }).click();
  });

  // the version picker marks a version that holds an unsent general comment, and its trigger while it is another
  await step("the version picker marks v1, which holds an unsent comment, and its trigger on v2", async () => {
    await owner("PUT", draftUrl(generalKey(1)), { asset: "char-08", version: 1, anchor: null, body: "begun on the paired device" });
    await page.goto(`${BASE}/a/char-08/v/2`);
    await until(async () => (await picker.innerText()).includes("v1 has your unsent comments"), 3000, "the trigger has no mark");
    await picker.click();
    await option("v1").waitFor();
    await sleep(300);
    await page.screenshot({ path: join(OUT, "review-picker-drafts-1440-dark.png") });
    if (!(await option("v1").innerText()).includes("v1 has your unsent comments") || (await option("v2").innerText()).includes("unsent")) {
      throw new Error(`the rows: ${await option("v1").innerText()} | ${await option("v2").innerText()}`);
    }
    await page.keyboard.press("Escape");
    await owner("DELETE", draftUrl(generalKey(1)));
  });

  // a long note is clamped to 6 lines with Show more
  await step("a 10-line note shows 6 lines and Show more, then all 10 and Show less", async () => {
    const note = page.locator("p", { hasText: "Change 1." });
    const lines = async () => note.evaluate((el) => Math.round(el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight)));
    if ((await lines()) !== 6) throw new Error(`the note takes ${await lines()} lines`);
    await page.screenshot({ path: join(OUT, "review-note-1440-dark.png") });
    await page.getByRole("button", { name: "Show more" }).click();
    await page.getByRole("button", { name: "Show less" }).waitFor();
    if ((await lines()) !== 10) throw new Error(`the open note takes ${await lines()} lines`);
  });

  // a review opened in a worktree names the repository; Spiffa is its author, with an S avatar, here and in the list
  const hat = join(dirname(repo), "game-hat");
  inRepo("git", "worktree", "add", "-q", "-b", "hero-hat", hat);
  run(bin, ["open", "hero-hat", "--no-browser"], { cwd: hat, env });
  const review = (await owner("GET", "/api/assets?kind=code")).find((a) => a.repo === hat);
  await step("a review opened in a worktree reads Code · game, its repository", async () => {
    await page.goto(`${BASE}/a/${review.slug}`);
    const kicker = page.locator('section[aria-labelledby="asset-title"] p').first();
    await kicker.waitFor();
    if ((await kicker.innerText()) !== "Code · game") throw new Error(`the kicker reads "${await kicker.innerText()}"`);
  });
  await step("its Author Spiffa has the avatar with an S", async () => {
    const author = await page.evaluate(() => {
      const dd = [...document.querySelectorAll("dl dd")].find((d) => d.textContent.includes("Spiffa"));
      return dd ? [...dd.querySelectorAll("*")].some((el) => el.children.length === 0 && el.textContent === "S") : null;
    });
    if (!author) throw new Error(`Author: ${author === null ? "no Spiffa" : "Spiffa without its avatar"}`);
  });
  await step("the asset list's Latest of the review says Spiffa", async () => {
    // the list of the repository's project
    await page.goto(`${BASE}/p/${await server.handle(repo)}/?tab=all`);
    const row = page.getByRole("row", { name: new RegExp(review.name) }).first();
    await until(async () => (await row.innerText()).includes("· Spiffa"), 3000, "the list's Latest has no author");
  });

  // a thread's address waits for the version on screen: twelve threads at 390 px, the version read held 1.5 s
  await step("a thread's address whose version comes 1.5 s late still brings the thread into view", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await agent("POST", "/api/assets/char-10/-/versions", { kind: "image", name: "Char 10", files: image("a.png"), note: "Ten." });
    for (let i = 1; i <= 12; i++) await owner("POST", "/api/assets/char-10/-/threads", { body: `Thread ${i} of twelve.` });
    const last = (await threadsOf("char-10")).find((t) => t.comments[0].body === "Thread 12 of twelve.");
    await page.route(/\/api\/assets\/char-10\/-\/versions\/1(\?|$)/, async (route) => {
      await sleep(1500);
      return route.continue().catch(() => {});
    });
    await page.goto(`${BASE}/a/char-10/v/1#t-${last.id.slice(0, 8)}`);
    await until(inView(last.id), 5000, "the thread is not in view");
    await page.unroute(/\/api\/assets\/char-10\/-\/versions\/1(\?|$)/);
  });

  // a code review's line thread is brought into view where the diff puts it: git lists Zeta.txt before alpha.txt,
  // which the threads' order before the diff has the other way round, so alpha.txt's thread moves down past Zeta.txt's
  await step("a code review's line thread is in view after the diff moved it down", async () => {
    writeFileSync(join(repo, "Zeta.txt"), Array.from({ length: 8 }, (_, i) => `zeta ${i + 1}`).join("\n") + "\n");
    writeFileSync(join(repo, "alpha.txt"), "alpha\n");
    inRepo("git", "add", "Zeta.txt", "alpha.txt");
    inRepo("git", "commit", "-q", "-m", "zeta and alpha");
    await owner("GET", `/api/assets/${code.slug}`);
    const onLine = (file, n) => ({ version: 2, anchor: { kind: "code", item: 0, file, side: "new", line: n }, body: `On ${file} line ${n}.` });
    for (let i = 1; i <= 8; i++) await owner("POST", `/api/assets/${code.slug}/-/threads`, onLine("Zeta.txt", i));
    const alpha = await owner("POST", `/api/assets/${code.slug}/-/threads`, onLine("alpha.txt", 1));
    await page.goto(`${BASE}/a/${code.slug}/v/2#t-${alpha.id.slice(0, 8)}`);
    await page.getByText("Line comments").waitFor();
    await sleep(1500);
    await until(inView(alpha.id), 3000, "the line thread is not in view once the diff came");
  });

  // while another version loads, the actions row keeps its size: the verdicts' split button drawn disabled
  await step("at 390 px the actions row keeps its height while v1 loads, the verdicts' split button (Approve and More decisions) and a code review's Compare disabled", async () => {
    await page.goto(`${BASE}/a/char-08/v/2`);
    const heading = page.locator('section[aria-labelledby="asset-title"] > div').first();
    await page.getByRole("button", { name: "Approve" }).waitFor();
    const height = await heading.evaluate((el) => el.getBoundingClientRect().height);
    release = await hold(page, /\/api\/assets\/char-08\/-\/versions\/1(\?|$)/);
    await picker.click();
    await option("v1").click();
    await page.locator('main[aria-busy="true"]').waitFor();
    const during = await heading.evaluate((el) => el.getBoundingClientRect().height);
    await sleep(300);
    await page.screenshot({ path: join(OUT, "review-loading-390-dark.png") });
    const disabled = async (name) => page.getByRole("button", { name, exact: true }).isDisabled();
    const buttons = [await disabled("Approve"), await disabled("More decisions")];
    await release();
    await page.locator('main[aria-busy="true"]').waitFor({ state: "detached" });
    if (during !== height || !buttons.every(Boolean)) throw new Error(`the row was ${height} px, ${during} px while v1 loaded; disabled: ${buttons}`);
    await page.goto(`${BASE}/a/${code.slug}/v/2`);
    await page.getByRole("button", { name: "Compare", exact: true }).waitFor();
    release = await hold(page, new RegExp(`/api/assets/${code.slug.replace(/[.]/g, "\\.")}/-/versions/1(\\?|$)`));
    await picker.click();
    await option("v1").click();
    await page.locator('main[aria-busy="true"]').waitFor();
    const compareDisabled = await disabled("Compare");
    await release();
    if (!compareDisabled) throw new Error("a code review's Compare went while v1 loaded");
  });

  // comparing with a linked asset's newest shows the Alert at once while it is read, and a later pick wins
  await step("comparing with a linked asset's newest shows the Alert at once; its late answer does not replace a later pick", async () => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${BASE}/a/char-08/head/v/2`);
    // char-08 is in no project, char-08/head in the repository's: the page names it -:char-08
    release = await hold(page, /\/api\/assets\/(-:)?char-08(\?|$)/);
    await page.getByRole("button", { name: "Compare", exact: true }).click();
    await page.getByRole("option", { name: /^char-08/ }).click();
    await page.getByText("Finding char-08 (no project)'s newest version.").waitFor({ timeout: 1000 });
    await sleep(300);
    await page.screenshot({ path: join(OUT, "review-compare-finding-1440-dark.png") });
    await page.locator("[data-compare-change]").click();
    await option("v1").click();
    // two pictures compare in the 2D viewer's panels, v1's picture as panel B (p2)
    const v1 = (url) => url.searchParams.get("p2") === "char-08/head~1~image~~a.png" && url.searchParams.get("panels") === "2" && !url.searchParams.has("vs");
    await page.waitForURL(v1);
    await page.getByText("Comparing with v1").waitFor();
    const entries = await page.evaluate(() => history.length);
    await release();
    await sleep(700);
    if (!v1(new URL(page.url())) || (await page.evaluate(() => history.length)) !== entries || !(await page.getByText("Comparing with v1").isVisible())) {
      throw new Error(`after the late answer: ${page.url()}`);
    }
  });

  // Review's view, read as the owner goes on to Conversation, draws its own composer of the same draft in the panel on
  // its way out, after Conversation's: the one that stays still hears that its comment was sent
  const drafted = async (key) => (await owner("GET", "/api/drafts?asset=char-08")).find((d) => d.key === key)?.body;
  const commentsOf = async (body) => (await threadsOf("char-08")).flatMap((t) => t.comments).filter((c) => c.body === body);
  const boxOf = (on) => on.getByRole("textbox", { name: "Add a comment" });
  // a new tab of the browser at char-08 v2, on Conversation
  const tab = async () => {
    const on = await context.newPage();
    on.on("pageerror", (e) => problems.push(e.message));
    on.on("console", (m) => m.type() === "error" && !/\/api\/assets\/char-08\/-\/threads(\?|$)/.test(m.location().url) && problems.push(m.text()));
    await on.goto(`${BASE}/a/char-08/v/2`);
    await on.getByRole("tab", { name: /^Conversation/ }).click();
    await boxOf(on).waitFor();
    return on;
  };
  await step("a comment sent at once leaves the box, its files and its draft, also when Review's own composer came and went after the one it was typed in; a failed one stays", async () => {
    // without the service worker, whose own requests for the page's files no route holds
    const on = await (await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" })).newPage();
    on.on("pageerror", (e) => problems.push(e.message));
    release = await hold(on, /\/dist\/Image-[^/]*\.js$/);
    await on.goto(`${BASE}/a/char-08/v/2`);
    await on.addStyleTag({ content: "@keyframes leaving { to { opacity: 0.9 } } [data-exiting] { animation: leaving 1.5s }" });
    await on.getByRole("tab", { name: /^Conversation/ }).click();
    await boxOf(on).waitFor();
    await release();
    const composers = on.locator('section[aria-labelledby="add-title"]');
    await until(async () => (await composers.count()) === 2, 1400, "Review's composer was not drawn as its panel went");
    await until(async () => (await composers.count()) === 1, 5000, "Review's composer stayed");
    const left = async (what) => {
      await until(async () => (await boxOf(on).inputValue()) === "" || `the box reads "${await boxOf(on).inputValue()}"`, 3000, `${what} stayed in its box`);
      if ((await on.getByRole("button", { name: /^Remove / }).count()) || !(await on.getByRole("button", { name: "Comment", exact: true }).isDisabled())) throw new Error(`${what}: its files stayed`);
      if (!(await boxOf(on).evaluate((el) => el === document.activeElement))) throw new Error(`${what}: the box lost the focus`);
      await until(async () => (await drafted(generalKey(2))) === undefined, 3000, `${what} stayed as the draft`);
      if ((await commentsOf(what)).length !== 1) throw new Error(`${what}: ${(await commentsOf(what)).length} comments`);
    };
    await boxOf(on).fill("sent at once");
    await boxOf(on).press("Control+Enter");
    await left("sent at once");
    const [chooser] = await Promise.all([on.waitForEvent("filechooser"), on.getByRole("button", { name: "Attach files" }).click()]);
    await chooser.setFiles(join(files, "a.png"));
    await on.getByRole("button", { name: /^Remove / }).waitFor();
    await boxOf(on).fill("sent with a file");
    await on.getByRole("button", { name: "Comment", exact: true }).click();
    await left("sent with a file");
    if ((await commentsOf("sent with a file"))[0].attachments.length !== 1) throw new Error("the comment has no file");
    await on.route(THREADS, (route) => (route.request().method() === "POST" ? route.abort("failed") : route.continue()));
    await boxOf(on).fill("failed at first");
    await boxOf(on).press("Control+Enter");
    await on.getByRole("button", { name: "Try again" }).waitFor();
    await sleep(700);
    if ((await boxOf(on).inputValue()) !== "failed at first" || (await drafted(generalKey(2))) !== "failed at first") throw new Error("a comment whose send failed did not stay");
    await on.unroute(THREADS);
    await on.getByRole("button", { name: "Try again" }).click();
    await left("failed at first");
    await on.context().close();
  });

  await step("a reply and a line comment sent at once close their composers, and a reload opens none again", async () => {
    const on = await tab();
    const thread = on.locator("article[data-thread]", { hasText: "sent at once" });
    await thread.getByRole("button", { name: "Reply" }).click();
    await thread.getByRole("textbox", { name: "Reply" }).fill("replied at once");
    await thread.getByRole("textbox", { name: "Reply" }).press("Control+Enter");
    await thread.locator("[data-comment]", { hasText: "replied at once" }).waitFor();
    await thread.getByRole("textbox", { name: "Reply" }).waitFor({ state: "detached", timeout: 3000 });
    await on.reload();
    await boxOf(on).waitFor();
    await sleep(500);
    if (await on.getByRole("textbox", { name: "Reply" }).count()) throw new Error("the reply's composer opened again after a reload");
    if ((await commentsOf("replied at once")).length !== 1) throw new Error("the reply is not one comment");
    await on.goto(`${BASE}/a/${code.slug}`);
    await on.getByRole("tab", { name: /^Files changed/ }).click();
    const card = on.locator("article", { has: on.locator("h2", { hasText: "shader.txt" }) });
    const line = card.getByRole("textbox", { name: /^Comment on new line 1/ });
    await card.locator("tr[data-i] td.num").first().click();
    await line.fill("a line at once");
    await line.press("Control+Enter");
    await card.locator("[data-comment]", { hasText: "a line at once" }).waitFor();
    await line.waitFor({ state: "detached", timeout: 3000 });
    await on.reload();
    await card.locator("[data-comment]", { hasText: "a line at once" }).waitFor();
    await sleep(500);
    if (await line.count()) throw new Error("the line's composer opened again after a reload");
    await on.close();
  });

  // Cancel, then another page at once: four times, as a browser may or may not let a request out as its page goes
  await step("a cancelled draft is gone from the server also when its page is left at once", async () => {
    const on = await tab();
    for (let i = 1; i <= 4; i++) {
      await owner("PUT", draftUrl(generalKey(2)), { asset: "char-08", version: 2, anchor: null, body: `never mind ${i}` });
      await on.goto(`${BASE}/a/char-08/v/2`);
      await until(async () => (await boxOf(on).count()) === 1 && (await boxOf(on).inputValue()) === `never mind ${i}`, 5000, "the box did not take the draft");
      await boxOf(on).press("Escape");
      await on.goto(`${BASE}/`);
      await until(async () => (await drafted(generalKey(2))) === undefined, 1500, `cancelled draft ${i} stayed`);
    }
    await on.close();
  });

  // the same draft on two devices: this browser's tab, and another browser with storage of its own
  await step("a comment and a reply sent on one device leave the other, also when only their beginning was there, and its reply's composer closes; a send that failed keeps both", async () => {
    const first = await tab();
    const second = await (await browser.newContext({ viewport: { width: 1440, height: 900 } })).newPage();
    second.on("pageerror", (e) => problems.push(e.message));
    const open = async () => {
      await second.goto(`${BASE}/a/char-08/v/2`);
      await second.getByRole("tab", { name: /^Conversation/ }).click();
      await boxOf(second).waitFor();
    };
    const reads = async (on, text, what) =>
      until(async () => (await boxOf(on).inputValue()) === text || `it reads "${await boxOf(on).inputValue()}"`, 3000, what);
    const saved = async (key, text) => until(async () => (await drafted(key)) === text, 3000, `"${text}" was not saved`);
    const general = generalKey(2);

    await boxOf(first).fill("open on two devices");
    await saved(general, "open on two devices");
    await open();
    await reads(second, "open on two devices", "the second device did not take the draft");
    await first.route(THREADS, (route) => (route.request().method() === "POST" ? route.abort("failed") : route.continue()));
    await boxOf(first).press("Control+Enter");
    await first.getByRole("button", { name: "Try again" }).waitFor();
    await sleep(700);
    for (const on of [first, second]) if ((await boxOf(on).inputValue()) !== "open on two devices") throw new Error("a send that failed took the text away");
    await first.unroute(THREADS);
    await first.getByRole("button", { name: "Try again" }).click();
    await reads(first, "", "the sent comment stayed on the first device");
    await reads(second, "", "the sent comment stayed on the second device");
    if (!(await second.getByRole("button", { name: "Comment", exact: true }).isDisabled())) throw new Error("the second device can send it again");
    if ((await drafted(general)) !== undefined) throw new Error("the sent draft stayed");

    // begun on both, finished and sent on the first; the second's own words on the other comment stay
    const thread = (on) => on.locator("article[data-thread]", { hasText: "sent at once" });
    const replyIn = (on) => thread(on).getByRole("textbox", { name: "Reply" });
    const replyKey = `reply:${(await threadsOf("char-08")).find((t) => t.comments[0].body === "sent at once").id}`;
    await thread(first).getByRole("button", { name: "Reply" }).click();
    await replyIn(first).fill("begun");
    await boxOf(first).fill("on both");
    await saved(replyKey, "begun");
    await saved(general, "on both");
    await open();
    await until(async () => (await replyIn(second).count()) === 1 && (await replyIn(second).inputValue()) === "begun", 5000, "the second device did not open the reply");
    await boxOf(second).press("End");
    await boxOf(second).pressSequentially(", and more here");
    await saved(general, "on both, and more here");
    await replyIn(first).press("End");
    await replyIn(first).pressSequentially(" here, finished there");
    await saved(replyKey, "begun here, finished there");
    await replyIn(first).press("Control+Enter");
    await replyIn(second).waitFor({ state: "detached", timeout: 3000 });
    await boxOf(first).press("Control+Enter");
    await reads(first, "", "the sent comment stayed on the first device");
    await second.locator("[data-comment]", { hasText: /^.*on both$/s }).waitFor();
    await sleep(700);
    if ((await boxOf(second).inputValue()) !== "on both, and more here") throw new Error(`the second device's own text reads "${await boxOf(second).inputValue()}"`);
    if ((await drafted(general)) !== "on both, and more here") throw new Error("the second device's own text is no draft on the server");
    for (const body of ["open on two devices", "begun here, finished there", "on both"]) {
      if ((await commentsOf(body)).length !== 1) throw new Error(`"${body}" was sent ${(await commentsOf(body)).length} times`);
    }
    await second.locator('section[aria-labelledby="add-title"]').getByRole("button", { name: "Cancel" }).click();
    await first.close();
    await second.context().close();
  });

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
