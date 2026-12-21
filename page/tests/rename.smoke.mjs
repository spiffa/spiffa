// Renames (ui-spec.md sections 3 and 23) in headless Chromium against a seeded server of its own: an agent's rename of
// char-06, with its part char-06/head, asked and allowed in the Requests view; the list showing char-07 with its part
// under it; an old address with a version, a comparison and a thread, and a part's old address, leading to the new
// ones; and a pending rename to a slug published meanwhile, whose Allow fails with the taken words.
//   node page/tests/rename.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/rename.smoke.lock node page/tests/rename.smoke.mjs
// Screenshots go to page/tests/out/.
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { launch, notOk, ok, shot, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532
const PORT = 8153;
const TUNNEL_PORT = 8154;
const BASE = `http://127.0.0.1:${PORT}`;

// the request rows a page shows, and a row by its title
const row = (p, title) => p.locator("main li[id^='r-']").filter({ hasText: title });

let server;
let browser;
let failed = false;
const cache = mkdtempSync(join(tmpdir(), "spiffa-rename-cache-"));
try {
  server = await startServer("rename-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1, env: { SPIFFA_CACHE: cache } });
  const { files, owner } = server;
  const { token } = await owner("POST", "/api/tokens", { agent: "claude-code" });
  // the agent works in the project of the server's home, a folder of its own
  const agent = async (method, path, body) => {
    const res = await fetch(`${BASE}${path}?project=${encodeURIComponent(server.home)}`, {
      method,
      headers: { "Content-Type": "application/json", "X-Spiffa": "1", Authorization: `Bearer ${token}` },
      body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
    return res.json();
  };
  const publishText = async (slug, n) => {
    const path = join(files, `${slug.replace("/", "-")}-v${n}.md`);
    writeFileSync(path, `# ${slug}\n\nThe text, take ${n}.\n`);
    await agent("POST", `/api/assets/${slug}/-/versions`, { kind: "text", files: [{ path, role: "text" }] });
  };
  for (const n of [1, 2, 3]) await publishText("char-06", n);
  await publishText("char-06/head", 1);
  const thread = await owner("POST", "/api/assets/char-06/-/threads", { body: "The opening is too long." });
  await owner("POST", "/api/assets/char-06/-/versions/2/verdict", { value: "approved" });
  // the project's addresses: /p/<handle>/…
  const at = `/p/${await server.handle()}`;
  const P = `${BASE}${at}`;

  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  // the Allow step 5 expects to be refused answers 409, which the browser logs
  let refusing = false;
  page.on("console", (m) => m.type() === "error" && !(refusing && m.text().includes("status of 409")) && problems.push(m.text()));

  // 1. the agent asks to rename char-06; the owner allows it in Requests
  const asked = await agent("POST", "/api/requests", { kind: "rename", asset: "char-06", to: "char-07" });
  if (asked.what !== "rename char-06 to char-07") throw new Error(`the request: ${JSON.stringify(asked)}`);
  await page.goto(`${P}/requests`);
  const title = "Rename char-06 to char-07";
  await row(page, title).waitFor();
  await shot(page, "rename-request");
  await row(page, title).getByRole("button", { name: `Allow ${title}`, exact: true }).click();
  await page.getByRole("heading", { name: "No requests" }).waitFor({ timeout: 3000 });
  ok(`/requests shows "${title}"; Allow leaves No requests`);

  // 2. the list shows char-07, its part right under it
  await page.goto(`${P}/`);
  const hrefs = () => page.locator(`tbody tr a[href^='${at}/a/']`).evaluateAll((as) => as.map((a) => a.getAttribute("href")));
  await page.locator(`tbody tr a[href='${at}/a/char-07/head']`).waitFor();
  const list = await hrefs();
  if (list.includes(`${at}/a/char-06`) || list.indexOf(`${at}/a/char-07/head`) !== list.indexOf(`${at}/a/char-07`) + 1) throw new Error(`the list links ${list}`);
  await shot(page, "rename-list");
  ok("the list shows char-07 with char-07/head right under it, and no char-06");

  // 3. an old address with its version, comparison and thread leads to the new one, all kept
  const hash = `#t-${thread.id.slice(0, 8)}`;
  await page.goto(`${BASE}/a/char-06/v/3?vs=2${hash}`);
  await page.waitForURL(`${P}/a/char-07/v/3?vs=2${hash}`);
  await page.locator("article[data-thread]", { hasText: "The opening is too long." }).waitFor();
  if ((await page.getByRole("tab", { name: /^Conversation/ }).getAttribute("aria-selected")) !== "true") throw new Error("the thread's address did not open Conversation");
  await page.getByRole("tab", { name: /^Review/ }).click();
  await page.getByText("Comparing with v2").waitFor();
  await shot(page, "rename-old-address");
  ok(`/a/char-06/v/3?vs=2${hash} becomes ${at}/a/char-07/v/3?vs=2${hash}: the thread in Conversation, the comparison with v2 open`);

  // 4. a part's old address leads to its new one
  await page.goto(`${BASE}/a/char-06/head`);
  await page.waitForURL(`${P}/a/char-07/head`);
  await page.getByRole("heading", { level: 1 }).waitFor();
  ok(`/a/char-06/head becomes ${at}/a/char-07/head`);

  // 5. a pending rename to a slug published meanwhile: Allow fails with the taken words, and the request stays
  await agent("POST", "/api/requests", { kind: "rename", asset: "char-07", to: "lamp" });
  await publishText("lamp", 1);
  await page.goto(`${P}/requests`);
  const taken = "Rename char-07 to lamp";
  refusing = true;
  await row(page, taken).getByRole("button", { name: `Allow ${taken}`, exact: true }).click();
  await page.getByText(`Couldn't allow ${taken}`, { exact: true }).waitFor({ timeout: 3000 });
  // the server's words as the page shows a failure: a sentence
  await page.getByText("Lamp is taken by an asset.", { exact: true }).waitFor();
  refusing = false;
  await shot(page, "rename-taken");
  await row(page, taken).waitFor();
  ok(`Allow of "${taken}" after lamp was published toasts "Couldn't allow ${taken}" with "Lamp is taken by an asset.", and it stays pending`);

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors or console errors");
} catch (e) {
  failed = true;
  notOk(e.stack || String(e));
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(failed);
  rmSync(cache, { recursive: true, force: true });
}
