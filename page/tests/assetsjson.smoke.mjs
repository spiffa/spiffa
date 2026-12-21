// A project's assets.json on the page (ui-spec.md section 24) in headless Chromium against a seeded server of its own:
// a repository with a committed assets.json and a worktree an agent publishes char-06 from; the list's entry name, No
// version yet and Not in assets.json; an approval writing the worktree's entry, never the main folder's; Make a
// decision, an agent's decision in the log and on the thread, its Delete; a reply's picture marked as a reference; git
// left as it was but for the two files Spiffa wrote; a use set on the worktree, which a toast names; an approve from a
// checkout with no assets.json, held for a branch since Spiffa never writes the main folder, which the panel's note says;
// and a branch's file that cannot be read, in the side panel.
//   node page/tests/assetsjson.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/assetsjson.smoke.lock node page/tests/assetsjson.smoke.mjs
// Screenshots go to page/tests/out/.
import { copyFileSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { CHROMIUM, fixtures, notOk, ok, playwright, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532
const PORT = 7900;
const TUNNEL_PORT = 7901;
const BASE = `http://127.0.0.1:${PORT}`;
// a 1×1 PNG
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
// the main folder's assets.json: one entry, with no Spiffa asset yet
const SEED = `{
  "schema": 1,
  "referencePath": "assets/reference",
  "assets": [
    {
      "id": "01936b2e-4c1a-7d3e-8f00-000000000001",
      "name": "spruce-mature",
      "kind": "model",
      "use": "game",
      "status": "wip",
      "version": 0,
      "files": [],
      "decisions": []
    }
  ]
}
`;

let server;
let browser;
const problems = [];
try {
  server = await startServer("assetsjson-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const { bin, files, env, owner } = server;
  const main = join(files, "game");
  const worktree = join(files, "game-hero");
  const git = (cwd, ...args) => run("git", args, { cwd, env }).trimEnd();
  const agent = (...args) => run(bin, [...args, "--as", "claude-code"], { cwd: worktree, env }).trim();
  const mainFile = () => readFileSync(join(main, "assets.json"), "utf8");
  const worktreeFile = () => JSON.parse(readFileSync(join(worktree, "assets.json"), "utf8"));

  // 1. the repository, its worktree on feat/hero, char-06 published from it, and the project added
  mkdirSync(join(main, "assets", "reference"), { recursive: true });
  git(main, "init", "-q", "-b", "main");
  writeFileSync(join(main, "assets.json"), SEED);
  writeFileSync(join(main, "assets", "reference", ".gitkeep"), "");
  git(main, "add", "assets.json", "assets/reference/.gitkeep");
  git(main, "commit", "-q", "-m", "assets");
  git(main, "worktree", "add", "-q", "-b", "feat/hero", worktree);
  writeFileSync(join(files, "hero.png"), Buffer.from(PNG, "base64"));
  writeFileSync(join(files, "ref.png"), Buffer.from(PNG, "base64"));
  agent("publish", "char-06", "--kind", "image", "--name", "char-06", "--file", `image=${join(files, "hero.png")}`);
  run(bin, ["project", "add", main], { cwd: main, env });
  ok("seeded: a repository with assets.json (spruce-mature), a worktree on feat/hero, char-06 published from it, the project added");

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  // 2. the list: spruce-mature with no version, char-06 not in assets.json
  await page.goto(`${BASE}/p/${await server.handle(main)}/?tab=all`);
  const listRow = (name) => page.locator("tbody tr", { has: page.getByRole("link", { name, exact: true }) });
  await listRow("spruce-mature").getByText("No version yet").waitFor({ timeout: 5000 });
  await listRow("char-06").getByText("Not in assets.json", { exact: true }).waitFor({ timeout: 5000 });
  if (await listRow("spruce-mature").getByText("Not in assets.json").count()) throw new Error("spruce-mature reads Not in assets.json");
  await shot(page, "assetsjson-list");
  ok("the list shows spruce-mature with No version yet, and char-06 with Not in assets.json");

  // 3. Approve writes the worktree's entry, accepted v1 and not committed yet, and never the main folder's
  await page.goto(`${BASE}/a/char-06/v/1`);
  await page.getByRole("button", { name: "Approve" }).click();
  const panel = page.locator("aside");
  const entry = panel.locator("section[aria-labelledby='entry-title']");
  await entry.getByText("on feat/hero: accepted v1, not merged, not committed yet", { exact: true }).waitFor({ timeout: 5000 });
  const written = worktreeFile().assets.find((e) => e.name === "char-06");
  if (written?.status !== "accepted" || written.version !== 1) throw new Error(`the worktree's char-06 entry: ${JSON.stringify(written)}`);
  if (mainFile() !== SEED) throw new Error(`the main folder's assets.json changed:\n${mainFile()}`);
  await page.getByRole("main").getByText("v1 in assets.json", { exact: true }).waitFor({ timeout: 5000 });
  await page.getByRole("main").locator('[data-slot="select-trigger"]').first().click();
  await page.getByRole("listbox", { name: "Versions" }).getByRole("option", { name: "v1" }).getByText("v1 in assets.json", { exact: true }).waitFor();
  await page.keyboard.press("Escape");
  await shot(page, "assetsjson-approved");
  ok("Approve writes the worktree's entry, accepted v1, which the panel shows not committed yet; the main file is byte-identical; v1 in assets.json");

  // 4. a general comment, Make a decision with a line, then the agent's decision answers it
  const thread = await owner("POST", "/api/assets/char-06/-/threads", { version: 1, body: "the brim looks wide" });
  const article = page.locator(`article[data-thread="${thread.id}"]`);
  await page.getByRole("tab", { name: /^Conversation/ }).click();
  await article.getByRole("button", { name: "Make a decision" }).click();
  await article.getByRole("textbox", { name: "Make a decision" }).fill("short");
  await article.getByRole("button", { name: "Ask" }).click();
  await article.getByText("Decision asked", { exact: true }).waitFor({ timeout: 5000 });
  await article.getByText("Waiting for agent").waitFor({ timeout: 5000 });
  await shot(page, "assetsjson-asked");
  const added = agent("decision", "add", "char-06", "--text", "Brim stays 4 cm", "--from", thread.id);
  if (!/^Decision [0-9a-f]{8} written on char-06\./.test(added)) throw new Error(`spiffa decision add said: ${added}`);
  const log = panel.locator("section[aria-labelledby='decisions-title']");
  await log.getByText("Brim stays 4 cm", { exact: true }).waitFor({ timeout: 5000 });
  await log.getByText(/^by claude-code · /).waitFor();
  const from = log.getByRole("link", { name: `Thread ${thread.id.slice(0, 8)}` });
  if ((await from.getAttribute("href")) !== `#t-${thread.id.slice(0, 8)}`) throw new Error(`the decision's thread links to ${await from.getAttribute("href")}`);
  await article.getByText("Decision", { exact: true }).waitFor({ timeout: 5000 });
  await article.getByText("Waiting for agent").waitFor({ state: "detached", timeout: 5000 });
  await shot(page, "assetsjson-decision");
  ok("Make a decision with the line short: Decision asked and Waiting for agent; the agent's decision is in the log, the thread has Decision and waits no more");

  // 5. Delete, confirmed, removes it from the log and the file
  await log.getByRole("button", { name: "Delete the decision Brim stays 4 cm" }).click();
  const dialog = page.getByRole("alertdialog");
  await dialog.getByText("Delete this decision?").waitFor();
  await dialog.getByText("It is removed from assets.json.").waitFor();
  await shot(page, "assetsjson-delete");
  await dialog.getByRole("button", { name: "Delete decision" }).click();
  await log.waitFor({ state: "detached", timeout: 5000 });
  const decisions = worktreeFile().assets.find((e) => e.name === "char-06")?.decisions;
  if (!Array.isArray(decisions) || decisions.length !== 0) throw new Error(`char-06's decisions: ${JSON.stringify(decisions)}`);
  ok("Delete, confirmed, removes the decision: the log is gone and the file has decisions: []");

  // 6. a reply's picture marked as a reference: its Chip, its file in the worktree, the asset linked under References
  await article.getByRole("button", { name: "Reply" }).click();
  const [chooser] = await Promise.all([page.waitForEvent("filechooser"), article.getByRole("button", { name: "Attach files" }).click()]);
  await chooser.setFiles(join(files, "ref.png"));
  await article.getByRole("button", { name: "Remove ref.png" }).waitFor({ timeout: 5000 });
  await article.getByRole("textbox", { name: "Reply" }).fill("like this");
  await article.getByRole("button", { name: "Reply", exact: true }).last().click();
  await article.getByRole("img", { name: "ref.png" }).waitFor({ timeout: 5000 });
  await article.getByRole("button", { name: "Picture actions" }).click();
  await page.getByRole("menuitem", { name: "Mark as reference" }).click();
  await article.getByText("Reference", { exact: true }).waitFor({ timeout: 5000 });
  const picture = join(worktree, "assets", "reference", "char-06-ref-1.png");
  if (!existsSync(picture)) throw new Error(`no ${picture}`);
  await panel.getByRole("heading", { name: "References" }).waitFor({ timeout: 5000 });
  await panel.getByRole("link", { name: /^char-06-ref-1/ }).waitFor();
  await article.getByRole("button", { name: "Picture actions" }).click();
  await page.getByRole("menuitem", { name: "Unmark reference" }).waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("menu").waitFor({ state: "detached" });
  await shot(page, "assetsjson-reference");
  ok("Mark as reference: the Reference Chip, assets/reference/char-06-ref-1.png in the worktree, char-06-ref-1 linked under References");

  // 7. git untouched: the worktree's changes are the file and the picture, nothing staged; the main folder unchanged
  const status = git(worktree, "status", "--porcelain").split("\n").toSorted();
  const want = [" M assets.json", "?? assets/reference/char-06-ref-1.png"];
  if (status.join("|") !== want.join("|")) throw new Error(`git status in the worktree: ${status.join(" | ")}`);
  if (git(worktree, "diff", "--cached") !== "") throw new Error("the worktree has staged changes");
  if (git(main, "status", "--porcelain") !== "" || mainFile() !== SEED) throw new Error("the main folder changed");
  ok("git untouched: the worktree lists only assets.json and the picture, nothing staged, and the main folder is clean");

  // 8. a use set on an asset whose main-folder entry the panel shows, but whose latest version is the worktree's: the
  // write goes to the worktree, and a toast says so, since the Select still shows the main folder's use
  copyFileSync(join(fixtures(), "box.glb"), join(files, "box.glb"));
  agent("publish", "spruce-mature", "--kind", "model", "--file", `model=${join(files, "box.glb")}`);
  await page.goto(`${BASE}/a/spruce-mature/v/1`);
  await entry.locator('[data-slot="select-trigger"]').click();
  await page.getByRole("listbox", { name: "Uses" }).getByRole("option", { name: "store" }).click();
  const note = page.getByText(/^Use set to store on /);
  await note.waitFor({ timeout: 5000 });
  if (!(await note.textContent()).includes(worktree)) throw new Error(`the toast reads ${await note.textContent()}`);
  await page.getByText(`This panel shows the main folder's assets.json, which keeps game until ${worktree} is merged.`).waitFor();
  const spruce = worktreeFile().assets.find((e) => e.name === "spruce-mature");
  if (spruce?.use !== "store") throw new Error(`the worktree's spruce-mature entry: ${JSON.stringify(spruce)}`);
  if (mainFile() !== SEED) throw new Error(`the main folder's assets.json changed:\n${mainFile()}`);
  await page.getByRole("listbox", { name: "Uses" }).waitFor({ state: "detached" });
  await sleep(500); // the toast's entrance
  await shot(page, "assetsjson-use");
  ok("Use store on an asset whose latest version is the worktree's: the worktree's entry is store, the main file unchanged, and a toast names the worktree");

  // 9. an approve whose version's checkout has no assets.json (a branch cut before the file came) would write the main
  // folder's, which Spiffa never writes: the change is held for a branch, the main file stays, and the panel's muted note
  // says it waits; no toast
  const old = join(files, "game-old");
  git(main, "worktree", "add", "-q", "-b", "feat/old", old);
  rmSync(join(old, "assets.json"));
  run(bin, ["publish", "chair-01", "--kind", "image", "--name", "chair-01", "--file", `image=${join(files, "hero.png")}`, "--as", "claude-code"], { cwd: old, env });
  await page.goto(`${BASE}/a/chair-01/v/1`);
  await page.getByRole("button", { name: "Approve" }).click();
  await entry.locator("[data-pending-note]").getByText("assets.json: 1 change waiting for a branch", { exact: true }).waitFor({ timeout: 5000 });
  if (mainFile() !== SEED) throw new Error(`the main folder's assets.json changed:\n${mainFile()}`);
  if (existsSync(join(old, "assets.json"))) throw new Error("the approve made an assets.json in the old checkout");
  if (await page.getByText("Approved; assets.json updated in another checkout").count()) throw new Error("a toast says assets.json was updated");
  await shot(page, "assetsjson-moved");
  ok("Approve of a version from a checkout without assets.json holds the change for a branch: the main file stays, the panel's note says it waits");

  // 10. a branch's file left with conflict markers shows in the side panel's other-checkout lines, in danger
  // the decision log of char-06 reads that file, and its 409 "cannot be read" is the console's only error meanwhile
  const before = problems.length;
  const conflicts = [];
  const onResponse = (r) => r.status() === 409 && conflicts.push(r.url());
  page.on("response", onResponse);
  writeFileSync(join(worktree, "assets.json"), "<<<<<<< HEAD\n{}\n=======\n{}\n>>>>>>> main\n");
  await page.goto(`${BASE}/a/char-06/v/1`);
  const broken = entry.getByText(/^on feat\/hero: assets\.json cannot be read: line 1/);
  await broken.waitFor({ timeout: 10000 });
  if (!(await broken.getAttribute("class")).includes("text-danger")) throw new Error("the unreadable branch file's line is not in danger");
  await shot(page, "assetsjson-unreadable");
  page.off("response", onResponse);
  if (conflicts.some((u) => new URL(u).pathname !== "/api/assets/char-06/-/decisions")) throw new Error(`409s: ${conflicts.join(" | ")}`);
  const during = problems.splice(before);
  const others = during.filter((m) => !m.includes("status of 409 (Conflict)"));
  if (others.length || during.length !== conflicts.length) throw new Error(`the console while the file was broken: ${during.join(" | ")}`);
  ok("a branch's assets.json with conflict markers shows as on feat/hero: assets.json cannot be read, in danger");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors, and the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
