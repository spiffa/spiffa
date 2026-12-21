// The lantern story as data (story.mjs): its steps, how tell() runs a slice of them through a demo, the story's clock,
// and what a recording names of the repository. A fake demo stands in for Spiffa: it records each call and makes
// nothing, so no server, browser or ffmpeg runs here.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { test } from "node:test";
import { SPIFFA } from "../../page/tests/harness.mjs";
import { DAY, DEMOED, HOUR, MINUTE, recorded, STORY, storyClock, tell } from "./story.mjs";

const ACTS = ["mark", "repo", "publish", "verdict", "pin", "note", "reply", "request", "branch", "open"];

// a demo that records each call in `calls` and answers as Spiffa would: versions counted per asset, threads with ids,
// the code review's asset
function fake() {
  const calls = [];
  const versions = {};
  let threads = 0;
  const thread = (slug, body) => ({ id: `t${++threads}`, slug, comments: [{ body }] });
  const demo = {
    filming: false,
    server: { bin: "spiffa" },
    repo: "/home/alex/lantern",
    write: async (path) => (calls.push({ act: "write", path }), `/home/alex/lantern/${path}`),
    inRepo: (cmd, args, ago) => (calls.push({ act: "repo", cmd, args, ago }), ""),
    spiffa: (args) => (calls.push({ act: "spiffa", args }), ""),
    as: (agent, ...args) => (calls.push({ act: "as", agent, args }), ""),
    publish: async (agent, slug, files, opts) => (calls.push({ act: "publish", agent, slug, files, opts }), (versions[slug] = (versions[slug] ?? 0) + 1)),
    reply: async (agent, t, body, opts) => (calls.push({ act: "reply", agent, thread: t, body, opts }), ""),
    note: async (slug, n, anchor, body) => (calls.push({ act: "note", slug, n, anchor, body }), thread(slug, body)),
    verdict: async (slug, n, value, body) => (calls.push({ act: "verdict", slug, n, value, body }), { value }),
    pin: async (slug, n, point, body) => (calls.push({ act: "pin", slug, n, point, body }), thread(slug, body)),
    owner: async (method, path) => (calls.push({ act: "owner", method, path }), path === "/api/assets?kind=code" ? [{ slug: "beam-timing" }] : {}),
  };
  demo.at = (ago) => calls.push({ act: "mark", ago });
  return { demo, calls };
}

test("step ids are unique and replies name earlier threads", () => {
  const ids = STORY.map((s) => s.id);
  assert.equal(new Set(ids).size, ids.length);
  for (const s of STORY) assert.ok(ACTS.includes(s.act), `${s.id}: ${s.act}`);
  for (const s of STORY.filter((s) => s.act === "reply")) {
    assert.ok(ids.indexOf(s.thread) < ids.indexOf(s.id), s.id);
    assert.ok(["pin", "note"].includes(STORY.find((t) => t.id === s.thread).act), `${s.id} answers a pin or a note`);
  }
});

test("the film's steps are there", () => {
  const ids = STORY.map((s) => s.id);
  for (const id of ["lighthouse-v1", "key-art-v1", "at-4", "roof", "lighthouse-v2", "roof-reply", "key-art-v2", "level-plan-v1", "at-6", "code-open", "at-14", "floor", "floor-reply", "at-18"]) {
    assert.ok(ids.includes(id), id);
  }
});

test("tell stops before `to`", async () => {
  const { demo, calls } = fake();
  const told = await tell(demo, {}, { to: "roof" });
  assert.ok(told["lighthouse-v1"]);
  assert.equal(told.roof, undefined);
  assert.ok(!calls.some((c) => c.act === "pin"));
});

test("onCamera replaces the step and keeps its data", async () => {
  const { demo } = fake();
  let seen;
  await tell(demo, {}, { from: "roof", to: "boat", onCamera: { roof: (d, step) => ((seen = step), { id: "t1" }) } });
  assert.equal(seen.body, "The roof looks squat next to the lamp room. Can it be taller, with a little finial on top?");
  assert.deepEqual(seen.point, [0.12, 6.0, 0.3]);
});

test("onCamera's answer is what later steps get", async () => {
  const { demo, calls } = fake();
  const told = await tell(demo, {}, { from: "roof", to: "key-art-v2", onCamera: { roof: () => ({ id: "filmed" }) } });
  assert.deepEqual(told.roof, { id: "filmed" });
  assert.ok(!calls.some((c) => c.act === "pin"));
  assert.equal(calls.find((c) => c.act === "reply").thread.id, "filmed");
});

test("at() does nothing while filming", () => {
  const clock = storyClock();
  clock.at(DAY);
  clock.filming = true;
  clock.at(HOUR);
  clock.filming = false;
  clock.at(MINUTE);
  assert.deepEqual(
    clock.marks.map(([, ago]) => ago),
    [DAY, MINUTE],
  );
  // each mark a millisecond of its own at least, so no mark is lost to the next
  assert.ok(clock.marks[1][0] > clock.marks[0][0]);
});

test("the whole story runs in its order through the demo", async () => {
  const { demo, calls } = fake();
  const told = await tell(demo);
  for (const s of STORY) assert.notEqual(told[s.id], undefined, s.id);
  assert.equal(calls.filter((c) => c.act === "mark").length, STORY.filter((s) => s.act === "mark").length);
  // versions count up per asset, as the agents publish them
  assert.deepEqual([told["lighthouse-v1"], told["lighthouse-v2"], told["lighthouse-v3"]], [1, 2, 3]);
  // a reply answers its own note's thread
  const roofReply = calls.find((c) => c.act === "reply" && c.body.startsWith("Made the roof 80 %"));
  assert.equal(roofReply.thread, told.roof);
  assert.deepEqual(roofReply.opts, { fixedIn: 2 });
  // the code review's line note is on the asset `spiffa open` made
  assert.equal(told["code-open"].slug, "beam-timing");
  assert.equal(calls.find((c) => c.act === "note" && c.anchor.kind === "code").slug, "beam-timing");
  // the second foghorn is made in the repository before its mark, so the time making it takes moves no publish
  const made = calls.findIndex((c) => c.act === "write" && c.path === "exports/foghorn.wav");
  const mark = calls.findIndex((c) => c.act === "mark" && c.ago === 25 * HOUR);
  const published = calls.findLastIndex((c) => c.act === "publish" && c.slug === "foghorn");
  assert.ok(made >= 0 && made < mark && mark < published, `${made} < ${mark} < ${published}`);
  assert.equal(calls[published].files[0].length, 2, "the publish names the file made before");
});

test("a reply to a thread not told is refused", async () => {
  const { demo } = fake();
  await assert.rejects(tell(demo, {}, { from: "roof-reply", to: "key-art-v2" }), /roof-reply: the thread "roof" was not told/);
});

test("an unknown step is refused", async () => {
  const { demo } = fake();
  await assert.rejects(tell(demo, {}, { to: "nope" }), /no step "nope" in the story/);
});

test("recorded names the demoed paths' objects at HEAD", () => {
  const r = recorded(SPIFFA);
  assert.deepEqual(Object.keys(r), DEMOED);
  for (const path of DEMOED) assert.equal(r[path], execFileSync("git", ["rev-parse", `HEAD:${path}`], { cwd: SPIFFA }).toString().trim(), path);
});
