// A change of assets.json held for a branch (ui-spec.md section 24) in headless Chromium against a seeded server of its
// own: an approval whose branch is gone never writes the main checkout, the asset page's muted note "assets.json: 1
// change waiting for a branch" and its tooltip, no toast; spiffa assets pending lists it, spiffa assets pick writes it into
// an agent's worktree and the note says it was picked; the merge into main makes it done and the note goes.
//   node page/tests/pending.smoke.mjs        (in the checkout; it runs make page and builds spiffa first)
// Hold its lock: flock ~/.cache/spiffa-test/locks/pending.smoke.lock node page/tests/pending.smoke.mjs
// Screenshots go to page/tests/out/.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { CHROMIUM, notOk, ok, playwright, run, shot, sleep, startServer } from "./harness.mjs";

// this test's ports, never the real 7531 and 7532
const PORT = 8158;
const TUNNEL_PORT = 8159;
const BASE = `http://127.0.0.1:${PORT}`;
// a 1×1 PNG
const PNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==";
// the main checkout's assets.json: char-06, wip
const SEED = `{
  "schema": 1,
  "referencePath": "assets/reference",
  "assets": [
    {
      "id": "01936b2e-4c1a-7d3e-8f00-000000000006",
      "name": "char-06",
      "kind": "image",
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
  server = await startServer("pending-smoke", { port: PORT, tunnelPort: TUNNEL_PORT, metrics: 1 });
  const { bin, files, env } = server;
  const main = join(files, "game");
  const gone = join(files, "game-hero");
  const pick = join(files, "game-pick");
  const git = (cwd, ...args) => run("git", args, { cwd, env }).trimEnd();
  const agent = (cwd, ...args) => run(bin, [...args, "--as", "claude-code"], { cwd, env }).trim();
  const mainFile = () => readFileSync(join(main, "assets.json"), "utf8");

  // 1. the repository, char-06 published from a branch's worktree that is removed since, as after a merge
  mkdirSync(main, { recursive: true });
  git(main, "init", "-q", "-b", "main");
  writeFileSync(join(main, "assets.json"), SEED);
  git(main, "add", "assets.json");
  git(main, "commit", "-q", "-m", "assets");
  git(main, "worktree", "add", "-q", "-b", "feat/hero", gone);
  writeFileSync(join(files, "hero.png"), Buffer.from(PNG, "base64"));
  agent(gone, "publish", "char-06", "--kind", "image", "--name", "char-06", "--file", `image=${join(files, "hero.png")}`);
  run(bin, ["project", "add", main], { cwd: main, env });
  git(main, "worktree", "remove", "--force", gone);
  // the server's next read of main's file binds char-06 to its entry
  for (let i = 0; !(await server.owner("GET", "/api/assets/char-06")).entry; i++) {
    if (i > 50) throw new Error("char-06 was never bound to its entry");
    await sleep(200);
  }
  ok("seeded: assets.json with char-06 committed, char-06 published from feat/hero's worktree, which is gone");

  browser = await playwright().chromium.launch({ executablePath: CHROMIUM, headless: true });
  const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await context.newPage();
  page.on("pageerror", (e) => problems.push(e.message));
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));

  // 2. Approve: main's file byte-identical and clean in git; the note, muted, with its tooltip; no toast
  await page.goto(`${BASE}/a/char-06/v/1`);
  await page.getByRole("button", { name: "Approve" }).click();
  const entry = page.locator("aside section[aria-labelledby='entry-title']");
  const note = entry.locator("[data-pending-note]");
  await note.getByText("assets.json: 1 change waiting for a branch", { exact: true }).waitFor({ timeout: 5000 });
  if (!(await note.getAttribute("class")).includes("text-muted")) throw new Error("the note is not muted");
  if (mainFile() !== SEED) throw new Error(`the main checkout's assets.json changed:\n${mainFile()}`);
  if (git(main, "status", "--porcelain") !== "") throw new Error(`git status in main: ${git(main, "status", "--porcelain")}`);
  if (await page.getByText(/^Approved; assets\.json/).count()) throw new Error("an approve toast names assets.json");
  await entry.getByText("accepted", { exact: true }).waitFor({ timeout: 5000 });
  await note.hover();
  const tip = page.getByRole("tooltip");
  await tip.getByText("status accepted, version 1", { exact: true }).waitFor({ timeout: 5000 });
  await tip.getByText(/^approval · /).waitFor();
  await shot(page, "pending-held");
  ok("Approve with the branch gone: main's assets.json byte-identical and clean; the panel shows accepted and the muted note, its tooltip what changed, why and when");

  // 3. spiffa assets pending lists it; a pick from main is refused; a pick from a worktree writes it there
  const listed = agent(main, "assets", "pending");
  if (!listed.startsWith("char-06: status accepted, version 1 · approval · ")) throw new Error(`spiffa assets pending said: ${listed}`);
  let refused = "";
  try {
    agent(main, "assets", "pick", "char-06");
  } catch (e) {
    refused = e.message;
  }
  if (!refused.includes(`${main} is the project's main checkout`)) throw new Error(`a pick in main was not refused: ${refused}`);
  if (mainFile() !== SEED) throw new Error("a pick in main wrote its assets.json");
  git(main, "worktree", "add", "-q", "-b", "feat/pick", pick);
  const picked = agent(pick, "assets", "pick", "char-06");
  if (!picked.startsWith(`assets.json updated in ${pick}: commit it with your work`)) throw new Error(`spiffa assets pick said: ${picked}`);
  const inPick = JSON.parse(readFileSync(join(pick, "assets.json"), "utf8")).assets.find((e) => e.name === "char-06");
  if (inPick?.status !== "accepted" || inPick.version !== 1) throw new Error(`the worktree's char-06: ${JSON.stringify(inPick)}`);
  await page.reload();
  await note.getByText("assets.json: 1 change picked into feat/pick, waiting for its merge", { exact: true }).waitFor({ timeout: 10000 });
  await shot(page, "pending-picked");
  ok("spiffa assets pending lists char-06; the pick in a worktree writes its entry there, and the note says it waits for feat/pick's merge");

  // 4. the merge into main: the change is done, and the note goes
  git(pick, "commit", "-q", "-am", "char-06 accepted");
  git(main, "merge", "-q", "--ff-only", "feat/pick");
  await note.waitFor({ state: "detached", timeout: 15000 });
  if (agent(main, "assets", "pending") !== "No assets.json changes are waiting for a branch.") throw new Error("the change still waits after the merge");
  await sleep(300);
  await shot(page, "pending-done");
  ok("the merge into main makes the change done: the note goes, and spiffa assets pending lists nothing");

  if (problems.length) throw new Error(`the console: ${problems.join(" | ")}`);
  ok("no page errors, and the console stayed clean");
} catch (e) {
  notOk(e.message);
  process.exitCode = 1;
} finally {
  await browser?.close();
  await server?.stop(process.exitCode);
}
