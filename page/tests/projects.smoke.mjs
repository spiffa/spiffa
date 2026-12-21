// Projects on the page (ui-spec.md sections 23, 39, 40 and 41) in headless Chromium against a seeded server of its own
// with two projects: garden, whose lamp has a thread awaiting the owner, and harbor, whose spiffa.json was approved and
// whose changed one waits as a settings request beside a local import request. / opens the project list, then
// the project chosen last; the switcher goes from one project to the other, each listing its own assets; harbor's
// Requests show the settings request with its widening and an open diff, and the machine's under Local machine;
// allowed, the settings page shows the new guide; on a phone the switcher opens its menu. Assets in no project show
// as the project list's No project row, whose /assets lists them alone. An old link /a/boat, which harbor's boat and an
// asset in no project have, leads to the list of the slug, whose No project row opens that asset at /p/-/a/boat, where a
// dropped file publishes its v2 and Compare's address survives a reload; that boat and harbor's each keep their own
// unsent comment, after a reload too; the sketch, in no project, links to and compares with garden's lamp in garden.
//   node page/tests/projects.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/projects.smoke.lock node page/tests/projects.smoke.mjs
// Screenshots go to page/tests/out/.
import { mkdirSync, mkdtempSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { CHROMIUM, HANG, notOk, ok, playwright, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532
const PORT = 7960;
const TUNNEL_PORT = 7961;
const METRICS = 7962;
const BASE = `http://127.0.0.1:${PORT}`;
const OLD_GUIDE = "Publish renders of the boats.\n";
const NEW_GUIDE = "Publish renders of the boats from art/, one per hull.\n";
const BEFORE = JSON.stringify({ name: "harbor", guide: "GUIDE.md" }, null, 2) + "\n";
const AFTER = JSON.stringify({ name: "harbor", guide: "GUIDE.md", roots: ["art"] }, null, 2) + "\n";

// A repository with `files` committed, in `dir`; answers its folder
function repo(dir, name, files) {
  const folder = join(dir, name);
  mkdirSync(folder);
  const who = { GIT_AUTHOR_NAME: "Smoke", GIT_AUTHOR_EMAIL: "smoke@example.invalid", GIT_COMMITTER_NAME: "Smoke", GIT_COMMITTER_EMAIL: "smoke@example.invalid" };
  const git = (...args) => run("git", args, { cwd: folder, env: { ...process.env, ...who } });
  git("init", "-q", "-b", "main");
  for (const [path, text] of Object.entries(files)) writeFileSync(join(folder, path), text);
  git("add", ...Object.keys(files));
  git("commit", "-q", "-m", "start");
  return folder;
}

// The seeder's spec, in a folder of its own removed when the run ends, beside the two repositories: garden with no
// spiffa.json, and harbor whose HEAD has the spiffa.json and guide its pending settings request asks for, its approved
// ones the older; a text asset in each, approved (so that only the lamp's thread waits for the owner), and an import
// request of the local machine. In no project, the sketch, and an old boat whose slug harbor's boat has too.
function writeSpec() {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), "spiffa-projects-spec-")));
  process.on("exit", () => rmSync(dir, { recursive: true, force: true }));
  const garden = repo(dir, "garden", { "README.md": "# Garden\n" });
  const harbor = repo(dir, "harbor", { "spiffa.json": AFTER, "GUIDE.md": NEW_GUIDE });
  writeFileSync(join(dir, "lamp.md"), "# The lamp\n");
  writeFileSync(join(dir, "boat.md"), "# The boat\n");
  writeFileSync(join(dir, "sketch.md"), "# The sketch\n");
  const projects = [
    { id: join(garden, ".git"), main: garden },
    { id: join(harbor, ".git"), main: harbor, settings: { file: BEFORE, files: { "GUIDE.md": OLD_GUIDE } } },
  ];
  const assets = [
    {
      slug: "lamp",
      kind: "text",
      name: "Lamp",
      project: join(garden, ".git"),
      versions: [{ files: [{ role: "text", path: "lamp.md" }], verdicts: ["approved"], threads: [{ body: "the shade is too dark" }] }],
    },
    { slug: "boat", kind: "text", name: "Boat", project: join(harbor, ".git"), versions: [{ files: [{ role: "text", path: "boat.md" }], verdicts: ["approved"] }] },
    { slug: "sketch", kind: "text", name: "Sketch", versions: [{ files: [{ role: "text", path: "sketch.md" }] }] },
    { slug: "boat", kind: "text", name: "Old boat", versions: [{ files: [{ role: "text", path: "boat.md" }] }] },
  ];
  const requests = [
    { kind: "settings", project: join(harbor, ".git"), after: { file: AFTER, files: { "GUIDE.md": NEW_GUIDE } } },
    {
      kind: "import",
      target: "import",
      agent: "claude-code",
      reason: "The history is ready.",
      input: { dryRunJob: "01a260d5-1111-7000-8000-000000000000", counts: [], problems: [] },
    },
  ];
  const spec = join(dir, "spec.json");
  writeFileSync(spec, JSON.stringify({ projects, assets, requests }));
  return { spec, harbor };
}

// the asset names a list page shows, sorted
const listed = (p) => p.locator("tbody tr a").evaluateAll((links) => links.map((a) => a.textContent.trim()).sort());

let server;
let browser;
const problems = [];
try {
  const { spec, harbor } = writeSpec();
  server = await startServer("projects-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: METRICS, seed: spec });
  // the owner's thread on the lamp, answered by an agent, awaits the owner
  const [thread] = await server.owner("GET", "/api/assets/lamp/-/threads?project=garden");
  run(server.bin, ["reply", thread.id.slice(0, 8), "lighter in the next one", "--as", "claude-code"], { cwd: server.home, env: server.env });

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const watch = (p) => {
    p.on("pageerror", (e) => problems.push(e.message));
    p.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  };
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  watch(page);
  const switcher = (p, name) => p.getByRole("button", { name: `Project ${name}`, exact: true });

  // 1. / with no project used yet opens the project list, each project with what waits in it
  await page.goto(`${BASE}/`);
  await page.waitForURL(`${BASE}/projects`);
  await page.getByRole("heading", { name: "Projects", level: 1 }).waitFor();
  await page.locator("li", { hasText: "garden" }).getByText("1 waiting for you", { exact: true }).waitFor();
  await page.locator("li", { hasText: "harbor" }).getByText("1 request", { exact: true }).waitFor();
  await shot(page, "projects-list");
  ok("/ opens /projects: garden with 1 waiting for you, harbor with 1 request");

  // 1b. the sketch and the old boat, in no project, are the No project row's, whose /assets lists them alone
  const noProject = page.locator("li", { has: page.getByRole("link", { name: "No project", exact: true }) });
  await noProject.getByText("2 assets", { exact: true }).waitFor();
  await noProject.getByText("2 waiting for you", { exact: true }).waitFor();
  await noProject.getByRole("link", { name: "No project", exact: true }).click();
  await page.waitForURL(`${BASE}/assets`);
  await page.getByRole("heading", { name: "No project", level: 1 }).waitFor();
  await page.getByRole("link", { name: "Sketch", exact: true }).waitFor();
  await page.getByRole("link", { name: "Old boat", exact: true }).waitFor();
  if ((await listed(page)).join() !== "Old boat,Sketch") throw new Error(`/assets lists ${await listed(page)}`);
  if (await page.getByRole("link", { name: "Settings", exact: true }).count()) throw new Error("/assets has a Settings link");
  await shot(page, "projects-no-project");
  ok("No project: 2 assets, 2 waiting for you; /assets lists the old boat and the sketch alone, with no Settings");
  // 1c. an old link to boat, which harbor and an asset in no project have, lists both; No project opens the latter
  // (in a context of its own whose service worker, which answers addresses with the page, never runs: the server leads)
  const old = await (await browser.newContext({ viewport: { width: 1440, height: 900 }, serviceWorkers: "block" })).newPage();
  watch(old);
  await old.goto(`${BASE}/a/boat`);
  await old.waitForURL(`${BASE}/projects?slug=boat`);
  await old.getByRole("heading", { name: "boat is in several projects", level: 1 }).waitFor();
  await old.getByRole("link", { name: "harbor", exact: true }).waitFor();
  const loose = old.locator("li", { hasText: "Old boat" });
  await loose.getByRole("link", { name: "No project", exact: true }).click();
  await old.waitForURL(`${BASE}/p/-/a/boat`);
  await old.getByRole("heading", { name: "Old boat" }).first().waitFor();
  await old.getByText("The boat", { exact: true }).waitFor();
  await shot(old, "projects-slug-no-project");
  ok("/a/boat of harbor and no project lists harbor and No project, which opens /p/-/a/boat with its text");

  // 1d. a file dropped on the old boat's page publishes its v2 there, not on harbor's boat
  const dropped = await old.evaluateHandle(() => {
    const dt = new DataTransfer();
    dt.items.add(new File(["# The boat, repainted\n"], "boat.md", { type: "text/markdown" }));
    return dt;
  });
  for (const type of ["dragenter", "dragover", "drop"]) await old.dispatchEvent("body", type, { dataTransfer: dropped });
  const next = old.getByRole("dialog", { name: "New version of Old boat" });
  const publish = next.getByRole("button", { name: "Publish v2" });
  await publish.waitFor();
  for (let i = 0; (await publish.isDisabled()) && i < 100; i++) await sleep(100);
  await publish.click();
  await old.waitForURL(`${BASE}/p/-/a/boat/v/2`);
  const loneBoat = await server.owner("GET", "/api/assets/boat?project=-");
  const harborBoat = await server.owner("GET", "/api/assets/boat?project=harbor");
  if (loneBoat.versions.length !== 2 || harborBoat.versions.length !== 1) {
    throw new Error(`the old boat has ${loneBoat.versions.length} versions, harbor's ${harborBoat.versions.length}`);
  }
  ok("a file dropped on /p/-/a/boat publishes its v2 there, harbor's boat untouched");

  // 1e. comparing v2 with v1 keeps the address among the assets in no project, and a reload stays on the comparison
  await old.getByRole("button", { name: "Compare", exact: true }).click();
  await old.getByRole("option", { name: /^v1/ }).click();
  await old.waitForURL((url) => url.pathname === "/p/-/a/boat/v/2" && url.search === "?vs=1");
  await old.getByText("Comparing with v1").waitFor();
  await old.reload();
  await old.getByText("Comparing with v1").waitFor();
  if (new URL(old.url()).pathname !== "/p/-/a/boat/v/2") throw new Error(`the reload is at ${old.url()}`);
  await shot(old, "projects-no-project-compare");
  ok("Compare with v1 is /p/-/a/boat/v/2?vs=1, and a reload stays on the old boat's comparison");

  {
    // 1f. harbor's boat and the old boat share a slug, never an unsent comment (ui-spec.md section 12): words typed on one
    // leave the other's composer empty, each keeps its own after a reload, and the server keeps each under its project
    // the general composer of the boat at `url`, loaded anew, once its drafts read answered
    const general = async (url) => {
      const read = old.waitForResponse((r) => r.url().startsWith(`${BASE}/api/drafts?asset=boat`));
      await old.goto(`${BASE}${url}`);
      await read;
      const tab = old.getByRole("tab", { name: /^Conversation/ });
      if (await tab.count()) await tab.click();
      const box = old.locator('section[aria-labelledby="add-title"]').getByRole("textbox", { name: "Add a comment" });
      await box.waitFor();
      await sleep(300);
      return box;
    };
    const storedDrafts = async (project) =>
      (await server.owner("GET", `/api/drafts?asset=boat&project=${project}`)).map((d) => `${d.key}=${d.body}`).join(" | ");
    const until = async (check, what) => {
      for (const end = Date.now() + HANG; ; ) {
        const got = await check();
        if (got === true) return;
        if (Date.now() > end) throw new Error(`${what}: ${got}`);
        await sleep(100);
      }
    };
    const HARBOR_WORDS = "the hull needs a darker red";
    const LONE_WORDS = "the old boat's sail is torn";
    let box = await general("/p/harbor/a/boat/v/1");
    await box.fill(HARBOR_WORDS);
    await until(async () => (await storedDrafts("harbor")) === `general:harbor:boat/1=${HARBOR_WORDS}` || storedDrafts("harbor"), "harbor's boat's draft");
    box = await general("/p/-/a/boat/v/1");
    if ((await box.inputValue()) !== "") throw new Error(`the old boat's composer reads "${await box.inputValue()}"`);
    await box.fill(LONE_WORDS);
    await until(async () => (await storedDrafts("-")) === `general:-:boat/1=${LONE_WORDS}` || storedDrafts("-"), "the old boat's draft");
    if ((await storedDrafts("harbor")) !== `general:harbor:boat/1=${HARBOR_WORDS}`) throw new Error(`harbor's boat's drafts: ${await storedDrafts("harbor")}`);
    // a reload of each: a new document, whose memory holds no draft
    box = await general("/p/-/a/boat/v/1");
    await until(async () => (await box.inputValue()) === LONE_WORDS || box.inputValue(), "the old boat's composer after a reload");
    box = await general("/p/harbor/a/boat/v/1");
    await until(async () => (await box.inputValue()) === HARBOR_WORDS || box.inputValue(), "harbor's boat's composer after a reload");
    await shot(old, "projects-same-slug-drafts");
    ok("harbor's boat and the old boat each keep their own unsent comment, after a reload too, as general:harbor:boat/1 and general:-:boat/1");
  }

  // 1f. the sketch, in no project, references garden's lamp: its Linked row opens the lamp in garden, and Compare
  // reads the lamp there, a reload too
  // (garden's lookup finds its lamp and the sketch, in no project)
  await server.owner("POST", "/api/links?project=garden", { from: "sketch", to: "lamp", type: "reference" });
  await old.goto(`${BASE}/a/sketch`);
  await old.waitForURL(`${BASE}/p/-/a/sketch`);
  const lampLink = old.getByRole("link", { name: "lamp", exact: true });
  if ((await lampLink.getAttribute("href")) !== "/p/garden/a/lamp") throw new Error(`the lamp's link is ${await lampLink.getAttribute("href")}`);
  await old.locator("li", { has: lampLink }).getByText("garden", { exact: true }).waitFor();
  await old.getByRole("button", { name: "Compare with lamp (garden)", exact: true }).click();
  await old.waitForURL((url) => url.pathname === "/p/-/a/sketch" && url.searchParams.get("vs") === "garden:lamp@1");
  await old.getByText("Comparing with lamp (garden) v1").waitFor();
  await old.reload();
  await old.getByText("Comparing with lamp (garden) v1").waitFor();
  await old.getByRole("link", { name: "lamp", exact: true }).click();
  await old.waitForURL(`${BASE}/p/garden/a/lamp`);
  await old.getByRole("heading", { name: "Lamp" }).first().waitFor();
  await old.close();
  ok("/a/sketch leads to /p/-/a/sketch; its link to garden's lamp names garden and opens /p/garden/a/lamp; Compare is ?vs=garden:lamp@1, also on a reload");
  await page.goto(`${BASE}/projects`);

  // 2. choosing garden opens its assets alone
  await page.getByRole("link", { name: "garden", exact: true }).click();
  await page.waitForURL(`${BASE}/p/garden/`);
  await page.getByRole("link", { name: "Lamp", exact: true }).waitFor();
  if ((await listed(page)).join() !== "Lamp") throw new Error(`garden lists ${await listed(page)}`);
  ok("garden opens /p/garden/, which lists the lamp alone");

  // 3. / opens the project used last
  await page.goto(`${BASE}/`);
  await page.waitForURL(`${BASE}/p/garden/`);
  ok("a reload of / opens garden, the project used last");

  // 4. the switcher names garden, and its menu harbor with its count and All projects
  await switcher(page, "garden").click();
  const harborItem = page.getByRole("menuitem", { name: /harbor/ });
  await harborItem.waitFor();
  if ((await harborItem.innerText()).replace(/\s+/g, " ").trim() !== "harbor 0") throw new Error(`the switcher's harbor reads ${await harborItem.innerText()}`);
  await page.getByRole("menuitem", { name: "All projects" }).waitFor();
  await shot(page, "projects-switcher");
  ok("the switcher shows garden, and its menu harbor with its count 0 and All projects");

  // 5. choosing harbor shows its assets alone, and its switcher garden with its 1
  await harborItem.click();
  await page.waitForURL(`${BASE}/p/harbor/`);
  await page.getByRole("link", { name: "Boat", exact: true }).waitFor();
  if ((await listed(page)).join() !== "Boat") throw new Error(`harbor lists ${await listed(page)}`);
  await switcher(page, "harbor").click();
  const gardenItem = page.getByRole("menuitem", { name: /garden/ });
  if ((await gardenItem.innerText()).replace(/\s+/g, " ").trim() !== "garden 1") throw new Error(`the switcher's garden reads ${await gardenItem.innerText()}`);
  await page.keyboard.press("Escape");
  ok("choosing harbor opens /p/harbor/, which lists the boat alone; its switcher shows garden 1");

  // 6. harbor's Requests: its settings request with the widening and the first changed file open, then the machine's
  await page.getByRole("link", { name: /^Requests/ }).click();
  await page.waitForURL(`${BASE}/p/harbor/requests`);
  const mine = page.getByRole("region", { name: "harbor" });
  const settingsRow = mine.locator("li", { hasText: "Change the settings of harbor" });
  await settingsRow.getByText(`New folder agents may publish from: ${join(harbor, "art")}`, { exact: true }).waitFor();
  await settingsRow.getByRole("table", { name: "Changes to spiffa.json" }).getByText('"art"').waitFor();
  if (await settingsRow.getByRole("table", { name: "Changes to GUIDE.md" }).count()) throw new Error("the guide's diff is open too");
  await settingsRow.getByRole("button", { name: /GUIDE\.md/ }).click();
  await settingsRow.getByRole("table", { name: "Changes to GUIDE.md" }).getByText(NEW_GUIDE.trim()).waitFor();
  await page.getByRole("region", { name: "Local machine" }).getByText("Import the review history", { exact: true }).waitFor();
  await shot(page, "projects-requests");
  ok("harbor's Requests: the settings request with its new folder and spiffa.json's diff open, the guide's on a press; Local machine: the import request");

  // 7. allowed, harbor's settings show the new guide
  await settingsRow.getByRole("button", { name: "Allow Change the settings of harbor", exact: true }).click();
  await page.getByText("Change the settings of harbor").first().waitFor({ state: "detached" });
  await page.goto(`${BASE}/p/harbor/settings`);
  await page.getByRole("region", { name: "Guide" }).getByText(NEW_GUIDE.trim()).waitFor();
  await page.getByRole("region", { name: "Folders agents may publish from" }).getByText(join(harbor, "art"), { exact: true }).waitFor();
  await shot(page, "projects-settings");
  ok("Allow, then /p/harbor/settings shows the new guide and the art folder");

  // 8. on a phone the switcher shows and opens its menu
  const phone = await (await browser.newContext({ viewport: { width: 390, height: 844 } })).newPage();
  watch(phone);
  await phone.goto(`${BASE}/p/harbor/`);
  const phoneSwitcher = switcher(phone, "harbor");
  await phoneSwitcher.waitFor();
  const box = await phoneSwitcher.boundingBox();
  if (!box || box.x + box.width > 390) throw new Error(`the switcher at 390 px is at ${JSON.stringify(box)}`);
  await phoneSwitcher.click();
  await phone.getByRole("menuitem", { name: "All projects" }).waitFor();
  if (await phone.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw new Error("the page scrolls sideways at 390 px");
  await shot(phone, "projects-switcher-phone");
  ok("at 390×844 the switcher shows and opens its menu");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors, and the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
