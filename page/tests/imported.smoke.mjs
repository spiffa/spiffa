// Missing files, withdrawn versions and imported notes (ui-spec.md sections 21 and 22) in
// headless Chromium, drawing WebGL2 on SwiftShader, against a server whose home the seeder wrote (harness.mjs
// startServer's seed): an imported model, its v1 without its model, v2, and v3 withdrawn after its approval, with one
// open imported note on v2. Then the import requests Spiffa keeps as history: an allowed one, its row in the Requests
// view with its counts, problems, job and reason, and a pending one, whose Allow Spiffa refuses, as it no longer imports,
// and which the owner denies.
//   node page/tests/imported.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/imported.smoke.lock node page/tests/imported.smoke.mjs
// Screenshots go to page/tests/out/.
import { copyFileSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fixtures, launch, notOk, ok, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532; nothing listens on METRICS, cloudflared's metrics
const PORT = 7800;
const TUNNEL_PORT = 7801;
const METRICS = 7802;
const BASE = `http://127.0.0.1:${PORT}`;
const SLUG = "crate";
const NOT_FOUND = "not found when it was imported";
const NOTE = "The lid reads too dark from the gate.";
// a stale file's reason of 90 characters, longer than the Files panel's line
const LONG = "written after its build was first reviewed, and copied: not proven to be the reviewed file";
// the seeded import requests' job and reasons
const JOB = "01a260d5-5f01-7303-947a-ca206e1f4631";
const HISTORY = "The history is ready to come in.";
const LATE = "One more import, asked after the last.";

// The accessible description Chromium computes for an element, as a screen reader is given it after the name
async function accessibleDescription(page, locator) {
  await locator.evaluate((el) => el.setAttribute("data-ax-probe", ""));
  const cdp = await page.context().newCDPSession(page);
  try {
    const { root } = await cdp.send("DOM.getDocument", { depth: 0 });
    const { nodeId } = await cdp.send("DOM.querySelector", { nodeId: root.nodeId, selector: "[data-ax-probe]" });
    const { nodes } = await cdp.send("Accessibility.getPartialAXTree", { nodeId, fetchRelatives: false });
    return (nodes[0]?.description?.value ?? "").replace(/\s+/g, " ").trim();
  } finally {
    await cdp.detach();
    await locator.evaluate((el) => el.removeAttribute("data-ax-probe"));
  }
}

// The seeder's spec and the model it names, in a folder of their own removed when the run ends: every version was
// imported, as the import wrote them, and two import requests, one allowed with its job and one pending.
function writeSpec() {
  const dir = mkdtempSync(join(tmpdir(), "spiffa-imported-spec-"));
  process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
  copyFileSync(join(fixtures(), "box.glb"), join(dir, "crate.glb"));
  const source = { tool: "viewer-import" };
  const versions = [
    { source, files: [{ role: "model", name: "crate.glb", missing: NOT_FOUND }] },
    { source, files: [{ role: "model", path: "crate.glb" }], threads: [{ body: NOTE, imported: true }] },
    { source, withdrawn: true, verdicts: ["approved"], files: [{ role: "model", path: "crate.glb" }] },
  ];
  // a shed whose v1 holds two LOD files of one name, the second missing for a long reason, from a source with an
  // empty segment; its v2 was imported too, so it waits for nothing
  const shed = [
    {
      source: { repo: "x", branch: "main", commit: "abc", path: "" },
      files: [
        { role: "model", name: "shed.glb", path: "crate.glb" },
        { role: "lod:mid", name: "near.glb", path: "crate.glb" },
        { role: "lod:far", name: "near.glb", missing: LONG },
      ],
    },
    { source, files: [{ role: "model", name: "shed.glb", path: "crate.glb" }] },
  ];
  const spec = join(dir, "spec.json");
  const assets = [
    { slug: SLUG, kind: "model", name: "Crate", project: "/srv/game/.git", versions },
    { slug: "shed", kind: "model", name: "Shed", project: "/srv/game/.git", versions: shed },
  ];
  const count = (key, found, added = 0) => ({ key, found, new: added });
  const requests = [
    {
      kind: "import",
      target: "import",
      agent: "claude-code",
      status: "allowed",
      job: JOB,
      reason: HISTORY,
      input: {
        dryRunJob: "01a260d5-0000-7000-8000-000000000000",
        counts: [count("assets", 1, 1), count("versions", 1, 1), count("files", 1, 1), count("threads", 0)],
        problems: [{ kind: "collision", count: 2 }],
        snapshot: "/h/snapshots/spiffa-<time>-import.db",
      },
    },
    { kind: "import", target: "import", agent: "claude-code", reason: LATE, input: { dryRunJob: "01a260d5-1111-7000-8000-000000000000", counts: [], problems: [] } },
  ];
  writeFileSync(spec, JSON.stringify({ assets, requests }));
  return spec;
}

// Screenshots of the page as it is, at 1440 px in dark and light, then at 390 px in dark: <name>-1440-dark and the rest
async function screenshots(page, name) {
  await page.evaluate(() => scrollTo(0, 0));
  await shot(page, `${name}-1440-dark`);
  await page.getByRole("radio", { name: "Light" }).click();
  await sleep(600);
  await shot(page, `${name}-1440-light`);
  await page.getByRole("radio", { name: "Dark" }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  await sleep(600);
  await shot(page, `${name}-390-dark`);
  const sideways = await page.evaluate(() => document.documentElement.scrollWidth > innerWidth);
  await page.setViewportSize({ width: 1440, height: 900 });
  if (sideways) throw new Error(`${name} scrolls sideways at 390 px`);
}

// the asset page's tab named `name`, chosen
async function openTab(page, name) {
  const tab = page.getByRole("tab", { name: new RegExp(`^${name}`) });
  await tab.waitFor();
  if ((await tab.getAttribute("aria-selected")) !== "true") await tab.click();
}

let server;
let browser;
try {
  server = await startServer("imported-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, seed: writeSpec() });
  browser = await launch();
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  const problems = [];
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  const asked = [];
  page.on("request", (r) => asked.push(r.url()));

  // the version picker of the version on screen, v2, the newest that is not withdrawn; the viewer's View select is
  // after it
  await page.goto(`${BASE}/a/${SLUG}`);
  await page.getByRole("heading", { level: 1, name: "Crate" }).waitFor();
  const picker = page.locator('[data-slot="select-trigger"]').first();
  if ((await picker.innerText()).trim() !== "v2") throw new Error(`the picker shows ${await picker.innerText()}`);
  await picker.click();
  const versions = page.getByRole("listbox", { name: "Versions" }).getByRole("option");
  await versions.first().waitFor();
  const listed = (await versions.allInnerTexts()).map((t) => t.match(/^v\d+/)?.[0]);
  if (listed.join(" ") !== "v2 v1") throw new Error(`the picker lists ${listed.join(" ")}`);
  await page.keyboard.press("Escape");
  ok("the picker lists v2 and v1: the withdrawn v3 is not offered");

  await page.goto(`${BASE}/a/${SLUG}/v/3`);
  await page.getByText("This version was withdrawn.").waitFor();
  await page.getByText("It is kept as the evidence of its verdicts.").waitFor();
  const kicker = page.locator("#asset-title").locator("xpath=preceding-sibling::*[1]");
  if ((await kicker.innerText()).replace(/\s+/g, " ").trim() !== "3D model · game Withdrawn") throw new Error(`the kicker line reads ${await kicker.innerText()}`);
  if ((await picker.innerText()).trim() !== "v3") throw new Error(`the picker shows ${await picker.innerText()}`);
  if (await page.getByRole("button", { name: "Approve" }).count()) throw new Error("the withdrawn v3 offers a verdict");
  // an imported version has no author: the pair is not Spiffa's, which records code versions only
  const author = await page.locator("dl > div", { hasText: "Author" }).locator("dd").innerText();
  if (author.trim() !== "—") throw new Error(`v3's Author reads ${author}`);
  await screenshots(page, "imported-withdrawn");
  ok("/a/crate/v/3, withdrawn, shows the Withdrawn chip on its kicker line and the alert, offers no verdict, and names no author");

  await page.goto(`${BASE}/a/${SLUG}/v/1`);
  const row = page.getByRole("listbox", { name: "Files" }).getByRole("option");
  await row.waitFor();
  const words = (await row.innerText()).replace(/\s+/g, " ").trim();
  if (!words.startsWith("model crate.glb") || !words.endsWith(" Missing") || /\d (B|KB|MB)\b/.test(words)) throw new Error(`v1's Files row reads ${words}`);
  const filesPair = page.locator("dl > div", { hasText: "Files" }).locator("dd");
  if ((await filesPair.innerText()).trim() !== "1 file missing") throw new Error(`v1's Files pair reads ${await filesPair.innerText()}`);
  // a screen reader hears the file's name, then that it is missing and why
  const said = await accessibleDescription(page, row);
  if (said !== "crate.glb Missing: Not found when it was imported") throw new Error(`v1's Files row is described as "${said}"`);
  // a tooltip opens on hover once the page has seen a pointer press, as a reader's first click
  await page.getByRole("heading", { level: 1, name: "Crate" }).click();
  await row.getByText("Not found when it was imported", { exact: true }).hover();
  await page.getByRole("tooltip").getByText("Not found when it was imported").waitFor();
  await page.mouse.move(0, 0);
  await page.getByRole("tooltip").waitFor({ state: "detached" });
  // the viewer's panel shows the state card in the canvas's place, loads nothing, and the missing file has no Stats
  await openTab(page, "Review");
  const panelA = page.getByRole("group", { name: "Panel A" });
  await panelA.getByRole("heading", { name: `This model file was ${NOT_FOUND}` }).waitFor();
  await panelA.getByText("Its notes are kept: see Conversation.").waitFor();
  if (await panelA.getByText("Loading model").count()) throw new Error("the missing file's panel shows a load");
  if (await page.getByRole("button", { name: "Stats" }).count()) throw new Error("the missing file shows Stats");
  await screenshots(page, "imported-missing");
  // v1 compared with v2 is the viewer's panel B, with the same card
  await page.goto(`${BASE}/a/${SLUG}/v/2?vs=1`);
  await openTab(page, "Review");
  await page.getByRole("group", { name: "Panel B" }).getByRole("heading", { name: `This model file was ${NOT_FOUND}` }).waitFor();
  await shot(page, "imported-missing-compare-1440-dark");
  ok('v1\'s Files pair reads "1 file missing", its Files row shows its model Missing with the reason, also in its tooltip and in the row\'s accessible description; its Review tab shows the state card in the panel, and v1 compared with v2 in panel B');

  // the shed's v1: the count with the missing file, the source without its empty segment, the rows led by their
  // roles, and the long reason cut on one line, whole in its tooltip
  await page.goto(`${BASE}/a/shed/v/1`);
  await page.getByRole("heading", { level: 1, name: "Shed" }).waitFor();
  const shedRows = page.getByRole("listbox", { name: "Files" }).getByRole("option");
  await shedRows.nth(2).waitFor();
  const count = (await filesPair.innerText()).trim();
  if (!/^3 files · \d+(\.\d)? (B|KB|MB) · 1 missing$/.test(count)) throw new Error(`the shed's Files pair reads ${count}`);
  const sourcePair = (await page.locator("dl > div", { hasText: "Source" }).locator("dd").innerText()).trim();
  if (sourcePair !== "x · main · abc") throw new Error(`the shed's Source pair reads ${sourcePair}`);
  const firstLines = (await shedRows.allInnerTexts()).map((t) => t.split("\n").map((l) => l.trim()).filter(Boolean));
  const roles = ["model", "lod:mid", "lod:far"];
  firstLines.forEach((lines, i) => {
    if (lines[0] !== roles[i] || !lines[1]?.startsWith(i ? "near.glb" : "shed.glb")) throw new Error(`the shed's Files rows read ${JSON.stringify(firstLines)}`);
  });
  const longWords = LONG[0].toUpperCase() + LONG.slice(1);
  const reason = shedRows.nth(2).getByText(longWords, { exact: true });
  const cut = await reason.evaluate((el) => {
    const style = getComputedStyle(el);
    return { over: el.scrollWidth > el.clientWidth, ellipsis: style.textOverflow === "ellipsis", oneLine: style.whiteSpace === "nowrap" };
  });
  if (!cut.over || !cut.ellipsis || !cut.oneLine) throw new Error(`the long reason is not cut on one line: ${JSON.stringify(cut)}`);
  const shedSaid = await accessibleDescription(page, shedRows.nth(2));
  if (shedSaid !== `near.glb Missing: ${longWords}`) throw new Error(`the shed's lod:far row is described as "${shedSaid}"`);
  const presentSaid = await accessibleDescription(page, shedRows.nth(1));
  if (!/^near\.glb · \d+(\.\d)? (B|KB|MB)$/.test(presentSaid)) throw new Error(`the shed's lod:mid row is described as "${presentSaid}"`);
  await page.getByRole("heading", { level: 1, name: "Shed" }).click();
  await reason.hover();
  const tip = page.getByRole("tooltip");
  await tip.getByText(longWords, { exact: true }).waitFor();
  await page.mouse.move(0, 0);
  await tip.waitFor({ state: "detached" });
  await screenshots(page, "imported-shed");
  ok(`the shed's v1: the Files pair reads "${count}", the Source pair "x · main · abc", its rows lead with model, lod:mid and lod:far, and the 90-character reason is cut on one line, whole in its tooltip and in the row's accessible description`);

  await page.goto(`${BASE}/a/${SLUG}`);
  await openTab(page, "Conversation");
  const thread = page.locator("article", { hasText: NOTE });
  await thread.waitFor();
  await thread.getByText("Imported", { exact: true }).waitFor();
  await screenshots(page, "imported-thread");
  ok("the imported note shows Imported on its first meta line");

  // the crate lists like any other asset, by its own state: its open imported note counts among its open threads,
  // and the list has no section of its own for imported notes
  // the list of the project the crate was imported into
  const LIST = `${BASE}/p/${await server.handle("/srv/game/.git")}/`;
  await page.goto(`${LIST}?tab=all`);
  const crate = page.locator("tbody tr", { hasText: "Crate" });
  await crate.waitFor();
  const open = (await crate.locator("td").nth(3).innerText()).trim();
  if (open !== "1") throw new Error(`the crate's Open threads cell reads ${open}`);
  await page.goto(`${LIST}?tab=waiting`);
  await page.getByRole("tab", { name: /^Waiting for you/, selected: true }).waitFor();
  // the imported v2 awaits no verdict, and the owner's own note no answer of the owner's: nothing waits
  await page.getByRole("heading", { name: "Nothing waiting for you" }).waitFor();
  if (await page.getByText(/imported/i).count()) throw new Error("the asset list shows a section for imported notes");
  const lists = asked.filter((u) => u.includes("/api/assets?"));
  if (!lists.some((u) => /\/api\/assets\?waiting=1(&project=[^&]+)?$/.test(u)) || lists.some((u) => /imported=/.test(u))) {
    throw new Error(`the list asked for ${lists.join(", ")}`);
  }
  await screenshots(page, "imported-waiting");
  ok('the crate lists under All with its open imported note among its open threads; "Waiting for you" asks the server for its rows (waiting=1), has nothing, and no section for imported notes');

  // the allowed import request, kept as history: its counts with what was new, its problems, its job and its reason,
  // and no link to a job, which Spiffa no longer serves
  await page.goto(`${BASE}/requests`);
  await page.getByRole("tab", { name: /^Decided/ }).click();
  const allowedRow = page.locator("li", { hasText: HISTORY });
  await allowedRow.getByText("Import the review history", { exact: true }).waitFor();
  await allowedRow.getByText("assets 1 (1 new) · versions 1 (1 new) · files 1 (1 new)", { exact: true }).waitFor();
  await allowedRow.getByText("collision 2", { exact: true }).waitFor();
  await allowedRow.getByText(JOB, { exact: true }).waitFor();
  await allowedRow.getByText("Allowed", { exact: true }).waitFor();
  if (await allowedRow.getByRole("link").count()) throw new Error("the allowed import's row links something");
  await screenshots(page, "imported-request");
  ok("the allowed import request reads as history: its counts with what was new, its problems, its job and its reason, and no link");

  // the pending one: Allow is refused, as Spiffa no longer imports, and Deny decides it
  await page.goto(`${BASE}/requests`);
  const pendingRow = page.locator("li", { hasText: LATE });
  await pendingRow.getByText("Import the review history", { exact: true }).waitFor();
  const [refusal] = await Promise.all([
    page.waitForResponse((res) => new URL(res.url()).pathname.endsWith("/allow") && res.request().method() === "POST"),
    pendingRow.getByRole("button", { name: "Allow Import the review history", exact: true }).click(),
  ]);
  const refused = await refusal.json();
  if (refusal.status() !== 409 || !/Spiffa no longer imports: deny this request/.test(refused.error ?? "")) {
    throw new Error(`Allow on the pending import answered ${refusal.status()} ${JSON.stringify(refused)}`);
  }
  await page.getByText("Spiffa no longer imports: deny this request").first().waitFor({ timeout: 5000 });
  await pendingRow.getByRole("button", { name: "Deny Import the review history", exact: true }).click();
  await page.getByRole("heading", { name: "No requests" }).waitFor({ timeout: 5000 });
  const decided = await server.owner("GET", "/api/requests?status=decided");
  if (!decided.some((r) => r.kind === "import" && r.reason === LATE && r.status === "denied")) throw new Error(`the denied requests: ${JSON.stringify(decided)}`);
  await shot(page, "imported-request-denied-1440-dark");
  ok("Allow on a pending import request is refused (409: Spiffa no longer imports), its words shown, and Deny decides it");

  // the browser logs the refused Allow's answer, the one 409 expected
  const conflicts = problems.filter((m) => /status of 409 \(Conflict\)/.test(m));
  if (conflicts.length !== 1) throw new Error(`the console logged ${conflicts.length} conflicts, want the refused Allow's one`);
  problems.splice(problems.indexOf(conflicts[0]), 1);
  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode === 1);
}
