// The drafts' memory and their saves to the server (ui-spec.md section 12), with fetch and the clock faked:
//   node --test page/tests/drafts.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// what the page sent, and what the server answers next: a status and a body, an Error for no answer, or a
// promise of either, which holds the request on its way until it settles
const sent = [];
let reply = () => ({ status: 200, body: { ok: true } });
globalThis.fetch = async (url, init) => {
  sent.push({ url, method: init.method, body: init.body && JSON.parse(init.body), keepalive: init.keepalive === true });
  const a = await reply(url, init);
  if (a instanceof Error) throw a;
  return new Response(JSON.stringify(a.body), { status: a.status, headers: { "Content-Type": "application/json" } });
};
// the page's window and document, for their pagehide and visibilitychange handlers
const handlers = { pagehide: [], visibilitychange: [] };
globalThis.addEventListener = (type, handler) => handlers[type]?.push(handler);
globalThis.document = { visibilityState: "visible", addEventListener: globalThis.addEventListener };
const fire = (type) => {
  for (const handler of handlers[type]) handler();
};
const { api } = await import("../src/api.js");

// lets the requests the clock started reach the fake server and come back
const settle = async () => {
  for (let i = 0; i < 10; i++) await new Promise((resolve) => setImmediate(resolve));
};
const ok = () => ({ status: 200, body: { ok: true } });
const noAnswer = () => new TypeError("fetch failed");

function begin(t) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  sent.length = 0;
  reply = ok;
}

test("a draft is saved 500 ms after the last change, as one request", async (t) => {
  begin(t);
  const where = { asset: "char-06", version: 2, anchor: { kind: "image", x: 0.5, y: 0.25 } };
  api.drafts.put("new:char-06/2:a", { ...where, body: "the c" });
  t.mock.timers.tick(300);
  api.drafts.put("new:char-06/2:a", { ...where, body: "the cap" });
  t.mock.timers.tick(499);
  await settle();
  assert.deepEqual(sent, []);
  t.mock.timers.tick(1);
  await settle();
  assert.deepEqual(sent, [{ url: "/api/drafts/new%3A-%3Achar-06/2%3Aa", method: "PUT", body: { ...where, body: "the cap" }, keepalive: false }]);
  assert.equal(api.drafts.saved("new:char-06/2:a"), true);
});

test("a failed save keeps the text and is tried again every 4 seconds until it gets through", async (t) => {
  begin(t);
  reply = noAnswer;
  api.drafts.put("general:plan/1", { asset: "plan", version: 1, body: "keep me" });
  // what the listeners hear from now on: the saved state's changes
  let changes = 0;
  const unsubscribe = api.drafts.subscribe(() => changes++);
  t.after(unsubscribe);
  t.mock.timers.tick(500);
  await settle();
  assert.equal(api.drafts.saved("general:plan/1"), false);
  assert.equal(api.drafts.peek("general:plan/1").body, "keep me");
  assert.equal(changes, 1);

  t.mock.timers.tick(4000);
  await settle();
  assert.equal(sent.length, 2, "a second try after 4 s");
  reply = ok;
  t.mock.timers.tick(3999);
  await settle();
  assert.equal(sent.length, 2);
  t.mock.timers.tick(1);
  await settle();
  assert.equal(sent.length, 3);
  assert.deepEqual(sent[2].body, { asset: "plan", version: 1, anchor: null, body: "keep me" });
  assert.equal(api.drafts.saved("general:plan/1"), true);
  assert.equal(changes, 2);
});

test("a save the server refuses for good shows its message and is not tried again until the text changes", async (t) => {
  begin(t);
  reply = () => ({ status: 400, body: { error: "anchor: unknown kind" } });
  api.drafts.put("new:char-06/2:z", { asset: "char-06", version: 2, body: "refused" });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(api.drafts.saved("new:char-06/2:z"), false);
  assert.equal(api.drafts.problem("new:char-06/2:z"), "Anchor: unknown kind.");
  t.mock.timers.tick(60000);
  await settle();
  assert.equal(sent.length, 1, "the same text is not sent again");

  // a new text is tried again; a 429 or a 408 is a moment's trouble, retried as a failed save is
  reply = () => ({ status: 429, body: { error: "slow down" } });
  api.drafts.put("new:char-06/2:z", { asset: "char-06", version: 2, body: "refused, then changed" });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.length, 2);
  assert.equal(api.drafts.problem("new:char-06/2:z"), null);
  assert.equal(api.drafts.saved("new:char-06/2:z"), false);
  reply = ok;
  t.mock.timers.tick(4000);
  await settle();
  assert.equal(sent.length, 3);
  assert.equal(api.drafts.saved("new:char-06/2:z"), true);
});

test("a key has one request on its way at a time: a change made meanwhile is sent after it", async (t) => {
  begin(t);
  let answer;
  reply = () => new Promise((resolve) => (answer = resolve));
  api.drafts.put("reply:1a2b3c4d", { asset: "char-06", body: "a" });
  t.mock.timers.tick(500);
  await settle();
  api.drafts.put("reply:1a2b3c4d", { asset: "char-06", body: "ab" });
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(
    sent.map((r) => r.body.body),
    ["a"],
  );
  reply = ok;
  answer(ok());
  await settle();
  assert.deepEqual(
    sent.map((r) => r.body.body),
    ["a", "ab"],
  );
});

test("the asset's drafts come from the server, where the page's own changes and removals win", async (t) => {
  begin(t);
  api.drafts.put("edit:mine", { asset: "story", version: 3, body: "newer here" });
  api.drafts.put("edit:gone", { asset: "story", version: 3, body: "x" });
  t.mock.timers.tick(500);
  await settle();
  let deleted;
  reply = (url, init) => {
    if (init.method === "DELETE") return new Promise((resolve) => (deleted = resolve));
    if (init.method === "GET")
      return {
        status: 200,
        body: [
          { key: "edit:gone", asset: "story", handle: "", version: 3, anchor: null, body: "x", updated: "" },
          { key: "edit:mine", asset: "story", handle: "", version: 3, anchor: null, body: "older there", updated: "" },
          { key: "general:-:story/2", asset: "story", handle: "", version: 2, anchor: null, body: "from the paired device", updated: "" },
        ],
      };
    return ok();
  };
  api.drafts.remove("edit:gone");
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.at(-1).method, "DELETE");

  const drafts = await api.drafts.get("story");
  assert.deepEqual(drafts.map((d) => [d.key, d.body]).sort(), [
    ["edit:mine", "newer here"],
    ["general:story/2", "from the paired device"],
  ]);
  assert.equal(api.drafts.peek("edit:gone"), undefined);
  deleted(ok());
  await settle();
  assert.equal(api.drafts.peek("edit:gone"), undefined);
});

test("a cancelled draft is removed from the server at once, once, after a save of it still on its way", async (t) => {
  begin(t);
  let answer;
  reply = () => new Promise((resolve) => (answer = resolve));
  api.drafts.put("reply:c0c0c0c0", { asset: "char-06", body: "never mind" });
  t.mock.timers.tick(500);
  api.drafts.remove("reply:c0c0c0c0");
  api.drafts.remove("reply:c0c0c0c0");
  await settle();
  assert.deepEqual(sent.map((r) => r.method), ["PUT"]);
  reply = ok;
  answer(ok());
  await settle();
  assert.deepEqual(sent.map((r) => r.method), ["PUT", "DELETE"]);
  // typed, and cancelled before its first save
  api.drafts.put("reply:c0c0c0c0", { asset: "char-06", body: "nor this" });
  api.drafts.remove("reply:c0c0c0c0");
  await settle();
  t.mock.timers.tick(5000);
  await settle();
  assert.deepEqual(sent.map((r) => r.method), ["PUT", "DELETE", "DELETE"]);
});

test("leaving the page sends the saves still waiting at once, to outlive it", async (t) => {
  begin(t);
  api.drafts.put("new:char-06/2:b", { asset: "char-06", version: 2, body: "last words" });
  fire("pagehide");
  await settle();
  assert.deepEqual(
    sent.map((r) => [r.method, r.body.body, r.keepalive]),
    [["PUT", "last words", true]],
  );
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.length, 1, "sent once");
});

// holds every request on its way until answerAll answers them, and those they lead to, in order
function holding() {
  const answers = [];
  reply = () => new Promise((resolve) => answers.push(resolve));
  return async () => {
    while (answers.length) {
      answers.shift()(ok());
      await settle();
    }
  };
}

test("leaving the page while saves are on their way sends them again with keepalive, the newest text in them", async (t) => {
  begin(t);
  const answerAll = holding();
  api.drafts.put("new:char-06/2:c", { asset: "char-06", version: 2, body: "first" });
  api.drafts.put("reply:5e6f7a8b", { asset: "char-06", body: "as it was" });
  t.mock.timers.tick(500);
  await settle();
  // more typed while the first save is on its way, then the page left before its 500 ms
  api.drafts.put("new:char-06/2:c", { asset: "char-06", version: 2, body: "first and the rest" });
  fire("pagehide");
  await settle();
  assert.deepEqual(
    sent.map((r) => [r.body.body, r.keepalive]),
    [
      ["first", false],
      ["as it was", false],
      ["first and the rest", true],
      ["as it was", true],
    ],
  );
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.length, 4, "the change is on its way already");

  // a page that stayed: once the requests are back, the newest text goes once more, so it lands last
  await answerAll();
  assert.deepEqual(
    sent.slice(4).map((r) => [r.body.body, r.keepalive]),
    [
      ["first and the rest", false],
      ["as it was", false],
    ],
  );
  assert.equal(api.drafts.saved("new:char-06/2:c"), true);
});

test("hiding the page, as a phone's app switch, sends them too, and leaving after it sends each newest text once", async (t) => {
  begin(t);
  const answerAll = holding();
  t.after(() => (document.visibilityState = "visible"));
  api.drafts.put("general:story/3", { asset: "story", version: 3, body: "switching apps" });
  fire("visibilitychange");
  await settle();
  assert.deepEqual(sent, [], "a page shown again sends nothing early");

  document.visibilityState = "hidden";
  fire("visibilitychange");
  await settle();
  assert.deepEqual(
    sent.map((r) => [r.body.body, r.keepalive]),
    [["switching apps", true]],
  );
  fire("pagehide");
  await settle();
  assert.equal(sent.length, 1, "its newest text went with keepalive already");

  // back on the page, more typed, then left: the newer text goes
  document.visibilityState = "visible";
  api.drafts.put("general:story/3", { asset: "story", version: 3, body: "switching apps twice" });
  fire("pagehide");
  await settle();
  assert.deepEqual(
    sent.map((r) => [r.body.body, r.keepalive]),
    [
      ["switching apps", true],
      ["switching apps twice", true],
    ],
  );
  await answerAll();
  assert.deepEqual(
    sent.slice(2).map((r) => [r.body.body, r.keepalive]),
    [["switching apps twice", false]],
  );
});

test("a read that brings drafts tells the listeners, so a composer that opened before it takes its draft", async (t) => {
  begin(t);
  let heard = 0;
  t.after(api.drafts.subscribe(() => heard++));
  const stored = [{ key: "general:-:late/1", asset: "late", handle: "", version: 1, anchor: null, body: "MY OLD DRAFT", updated: "" }];
  reply = () => ({ status: 200, body: stored });
  assert.equal(api.drafts.peek("general:late/1"), undefined, "the composer opened before the read answered");
  await api.drafts.get("late");
  assert.equal(heard, 1);
  assert.equal(api.drafts.peek("general:late/1").body, "MY OLD DRAFT");
  // a read that brings nothing new is not heard
  await api.drafts.get("late");
  assert.equal(heard, 1);
  // and a put or a removal is, as the version picker's marks follow them
  api.drafts.put("general:late/1", { asset: "late", version: 1, body: "MY OLD DRAFT, and more" });
  api.drafts.remove("general:late/1");
  assert.equal(heard, 3);
});

test("the versions that hold a general or line comment's draft with text or files, which the version picker marks", (t) => {
  begin(t);
  api.drafts.put("general:char-08/1", { asset: "char-08", version: 1, body: "begun on the paired device" });
  api.drafts.put("new:char-08/3:0:new:4:hat.txt", { asset: "char-08", version: 3, anchor: { kind: "code" }, body: "a line" });
  api.drafts.put("general:char-08/2", { asset: "char-08", version: 2, body: "  " });
  api.drafts.put("reply:9f8e7d6c", { asset: "char-08", version: 2, body: "a reply shows on every version" });
  api.drafts.put("general:char-08/head/4", { asset: "char-08/head", version: 4, body: "another asset's" });
  assert.equal(api.drafts.versions("char-08"), "1 3");
  assert.equal(api.drafts.versions("char-08/head"), "4");
  api.drafts.remove("general:char-08/1");
  assert.equal(api.drafts.versions("char-08"), "3");
  // a photo attached before any text is a draft too
  const photo = { hash: "cd".repeat(32), role: "attachment", meta: { name: "photo.jpg" }, mime: "image/jpeg", size: 2048 };
  api.drafts.put("general:char-08/5", { asset: "char-08", version: 5, body: "", attachments: [photo] });
  assert.equal(api.drafts.versions("char-08"), "3 5");
});

// a draft's attached file as memory keeps it (the server's answer: with its address, type and size), and as a save
// sends it (by its hash, with its role and meta)
const NOTES = { hash: "ab".repeat(32), role: "attachment", url: `/api/blobs/${"ab".repeat(32)}`, mime: "text/plain; charset=utf-8", size: 1024, meta: { name: "notes.txt" } };
const NOTES_SENT = { hash: NOTES.hash, role: "attachment", meta: { name: "notes.txt" } };

test("a draft's attachments and data survive a failed save, and the retry sends them by hash", async (t) => {
  begin(t);
  reply = noAnswer;
  const data = { shapes: [{ kind: "arrow", from: [1, 2], to: [3, 4] }] };
  api.drafts.put("reply:0a1b2c3d", { asset: "char-06", version: 2, anchor: null, data, body: "see the file", attachments: [NOTES] });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(api.drafts.saved("reply:0a1b2c3d"), false);
  assert.deepEqual(api.drafts.peek("reply:0a1b2c3d").attachments, [NOTES]);
  assert.deepEqual(api.drafts.peek("reply:0a1b2c3d").data, data);

  reply = ok;
  t.mock.timers.tick(4000);
  await settle();
  assert.deepEqual(sent.at(-1).body, { asset: "char-06", version: 2, anchor: null, data, body: "see the file", attachments: [NOTES_SENT] });
  assert.equal(api.drafts.saved("reply:0a1b2c3d"), true);

  // removing the last file sends an empty list, which drops the server's
  api.drafts.put("reply:0a1b2c3d", { ...api.drafts.peek("reply:0a1b2c3d"), attachments: [] });
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.at(-1).body.attachments, []);
});

test("a reload's read brings a draft's attachments and data, and the next save keeps them", async (t) => {
  begin(t);
  const data = { pins: [{ n: 1 }] };
  reply = () => ({
    status: 200,
    body: [{ key: "general:-:story/4", asset: "story", handle: "", version: 4, anchor: null, data, body: "with a file", attachments: [NOTES], updated: "" }],
  });
  await api.drafts.get("story");
  assert.deepEqual(api.drafts.peek("general:story/4"), { asset: "story", version: 4, anchor: null, data, body: "with a file", attachments: [NOTES] });

  reply = ok;
  api.drafts.put("general:story/4", { ...api.drafts.peek("general:story/4"), body: "with a file, and more" });
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.at(-1).body, { asset: "story", version: 4, anchor: null, data, body: "with a file, and more", attachments: [NOTES_SENT] });
});

test("keys lists every draft in memory, the same list until memory changes", async (t) => {
  begin(t);
  const pin = "new:box/1:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10";
  api.drafts.put(pin, { asset: "box", version: 1, anchor: { kind: "model" }, body: "" });
  const first = api.drafts.keys();
  assert.ok(first.includes(pin));
  // a save's state changing is no change of memory
  t.mock.timers.tick(500);
  await settle();
  assert.equal(api.drafts.keys(), first);
  api.drafts.remove(pin);
  const after = api.drafts.keys();
  assert.notEqual(after, first);
  assert.ok(!after.includes(pin));
});

// the page's address while `run` runs, as a project's page has it (location.pathname), then none again
async function at(pathname, run) {
  globalThis.location = { pathname };
  try {
    return await run();
  } finally {
    delete globalThis.location;
  }
}

test("a save goes to the project the draft was typed in, whatever project the address is in when it is sent", async (t) => {
  begin(t);
  globalThis.location = { pathname: "/p/garden/a/lamp/v/1" };
  t.after(() => delete globalThis.location);
  api.drafts.put("general:lamp/1", { asset: "lamp", version: 1, body: "garden words" });
  // the owner picks another project in the header before the save goes
  globalThis.location.pathname = "/projects";
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.at(-1).url, "/api/drafts/general%3Agarden%3Alamp/1?project=garden");
  // and a retry, after a failed save, goes there too
  globalThis.location.pathname = "/p/garden/a/lamp/v/1";
  reply = noAnswer;
  api.drafts.put("general:lamp/1", { asset: "lamp", version: 1, body: "garden words, more" });
  t.mock.timers.tick(500);
  await settle();
  reply = ok;
  globalThis.location.pathname = "/p/harbor/a/lamp/v/1";
  t.mock.timers.tick(4000);
  await settle();
  assert.equal(sent.at(-1).url, "/api/drafts/general%3Agarden%3Alamp/1?project=garden");
  assert.equal(sent.at(-1).body.body, "garden words, more");
});

test("a renamed asset's drafts move to the keys of its new slug, so its composers find them", async (t) => {
  begin(t);
  globalThis.location = { pathname: "/p/garden/a/lantern-new/v/1" };
  t.after(() => delete globalThis.location);
  reply = (url) =>
    url.startsWith("/api/drafts?")
      ? {
          status: 200,
          body: [
            { key: "general:garden:lantern/1", asset: "lantern-new", handle: "garden", version: 1, anchor: null, body: "unsent general words", attachments: [], updated: "" },
            { key: "new:garden:lantern/1:0:new:4:src/a.js", asset: "lantern-new", handle: "garden", version: 1, anchor: { kind: "code" }, body: "a line", attachments: [], updated: "" },
            { key: "reply:0a1b", asset: "lantern-new", handle: "garden", version: 1, anchor: null, body: "a reply", attachments: [], updated: "" },
          ],
        }
      : ok();
  const drafts = await api.drafts.get("lantern-new");
  assert.deepEqual(drafts.map((d) => d.key).toSorted(), ["general:lantern-new/1", "new:lantern-new/1:0:new:4:src/a.js", "reply:0a1b"]);
  assert.equal(api.drafts.peek("general:lantern-new/1").body, "unsent general words");
  assert.equal(api.drafts.peek("general:lantern/1"), undefined);
  assert.equal(api.drafts.versions("lantern-new"), "1");
  sent.length = 0;
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.map((s) => `${s.method} ${s.url}`).toSorted(), [
    "DELETE /api/drafts/general%3Agarden%3Alantern/1?project=garden",
    "DELETE /api/drafts/new%3Agarden%3Alantern/1%3A0%3Anew%3A4%3Asrc/a.js?project=garden",
    "PUT /api/drafts/general%3Agarden%3Alantern-new/1?project=garden",
    "PUT /api/drafts/new%3Agarden%3Alantern-new/1%3A0%3Anew%3A4%3Asrc/a.js?project=garden",
  ]);
});

test("a draft an older page saved under a key with the slug alone moves to the key that names its project", async (t) => {
  begin(t);
  globalThis.location = { pathname: "/p/harbor/a/buoy/v/2" };
  t.after(() => delete globalThis.location);
  reply = (url) =>
    url.startsWith("/api/drafts?")
      ? { status: 200, body: [{ key: "general:buoy/2", asset: "buoy", handle: "harbor", version: 2, anchor: null, body: "typed on an old page", attachments: [], updated: "" }] }
      : ok();
  assert.deepEqual((await api.drafts.get("buoy")).map((d) => [d.key, d.body]), [["general:buoy/2", "typed on an old page"]]);
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.filter((s) => s.method !== "GET").map((s) => `${s.method} ${s.url}`).toSorted(), [
    "DELETE /api/drafts/general%3Abuoy/2?project=harbor",
    "PUT /api/drafts/general%3Aharbor%3Abuoy/2?project=harbor",
  ]);
});

test("a draft typed before the rename moves with the text memory holds, not the server's older one", async (t) => {
  begin(t);
  api.drafts.put("general:shade/2", { asset: "shade", version: 2, body: "newest words" });
  reply = (url) =>
    url.startsWith("/api/drafts?")
      ? { status: 200, body: [{ key: "general:-:shade/2", asset: "shade-2", handle: "", version: 2, anchor: null, body: "older words", attachments: [], updated: "" }] }
      : ok();
  await api.drafts.get("shade-2");
  assert.equal(api.drafts.peek("general:shade-2/2").body, "newest words");
  assert.equal(api.drafts.peek("general:shade/2"), undefined);
  // a slug named with its project, as a compare panel's, is the name the key was made with: nothing moves
  reply = () => ({ status: 200, body: [{ key: "new:harbor:boat/1:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10", asset: "boat", handle: "harbor", version: 1, body: "", attachments: [], updated: "" }] });
  await api.drafts.get("harbor:boat");
  assert.ok(api.drafts.peek("new:harbor:boat/1:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"));
  assert.equal(api.drafts.peek("new:boat/1:pin:0b7d2c1e-8f43-4a7e-9a55-2f4f0c3c1a10"), undefined, "no project's boat has it");
});

test("a renamed asset opened by its old slug keeps its drafts under the slug it has now", async (t) => {
  begin(t);
  // the server answers the old slug too, with the drafts an earlier read moved to the new slug's keys
  reply = (url) =>
    url.startsWith("/api/drafts?")
      ? { status: 200, body: [{ key: "general:garden:fanal-new/1", asset: "fanal-new", handle: "garden", version: 1, anchor: null, body: "moved words", attachments: [], updated: "" }] }
      : ok();
  // the asset page reads by the address's old slug, then again by the new one once it moved there
  await at("/p/garden/a/fanal/v/1", () => api.drafts.get("fanal"));
  const drafts = await at("/p/garden/a/fanal-new/v/1", () => api.drafts.get("fanal-new"));
  assert.deepEqual(drafts.map((d) => d.key), ["general:fanal-new/1"]);
  await at("/p/garden/a/fanal-new/v/1", () => {
    assert.equal(api.drafts.peek("general:fanal-new/1").body, "moved words");
    assert.equal(api.drafts.peek("general:fanal/1"), undefined);
  });
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.filter((s) => s.method !== "GET").map((s) => `${s.method} ${s.url}`), []);
});

test("an old slug's draft never writes over a draft the server holds under the new slug's key", async (t) => {
  begin(t);
  // the old key sorts first, as ORDER BY key lists it for lamp -> lamp2
  reply = (url) =>
    url.startsWith("/api/drafts?")
      ? {
          status: 200,
          body: [
            { key: "general:garden:lamp/1", asset: "lamp2", handle: "garden", version: 1, anchor: null, body: "first words", attachments: [], updated: "" },
            { key: "general:garden:lamp2/1", asset: "lamp2", handle: "garden", version: 1, anchor: null, body: "second, newer words", attachments: [], updated: "" },
          ],
        }
      : ok();
  await at("/p/garden/a/lamp2/v/1", () => api.drafts.get("lamp2"));
  assert.equal(api.drafts.peek("general:garden:lamp2/1").body, "second, newer words");
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.filter((s) => s.method !== "GET").map((s) => `${s.method} ${s.url}`), []);
});

test("a renamed asset's drafts move in the project the read was sent in, whatever project the address is in when it answers", async (t) => {
  begin(t);
  globalThis.location = { pathname: "/p/garden/a/lute-new/v/1" };
  t.after(() => delete globalThis.location);
  let answer;
  const held = new Promise((resolve) => (answer = resolve));
  reply = (url) => (url.startsWith("/api/drafts?") ? held : ok());
  const read = api.drafts.get("lute-new");
  await settle();
  assert.equal(sent.at(-1).url, "/api/drafts?asset=lute-new&project=garden");
  // the owner picks another project in the header before the read answers
  globalThis.location.pathname = "/p/harbor/a/boat/v/1";
  answer({ status: 200, body: [{ key: "general:garden:lute/1", asset: "lute-new", handle: "garden", version: 1, anchor: null, body: "unsent garden words", attachments: [], updated: "" }] });
  await read;
  // on harbor's page, garden's draft is named with its project
  assert.equal(api.drafts.peek("general:garden:lute-new/1").body, "unsent garden words");
  assert.equal(api.drafts.peek("general:lute-new/1"), undefined);
  sent.length = 0;
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.map((s) => `${s.method} ${s.url}`).toSorted(), [
    "DELETE /api/drafts/general%3Agarden%3Alute/1?project=garden",
    "PUT /api/drafts/general%3Agarden%3Alute-new/1?project=garden",
  ]);
});

test("two projects' assets of the same slug keep their own drafts: typing on one leaves the other's as it was, after a reload too", async (t) => {
  begin(t);
  globalThis.location = { pathname: "/p/garden/a/lamp/v/1" };
  t.after(() => delete globalThis.location);
  // the server as it keeps drafts, by key, which names the asset by its project
  const server = new Map();
  reply = (url, init) => {
    const [path, query] = url.split("?");
    if (init.method === "GET") {
      const project = new URLSearchParams(query).get("project");
      return { status: 200, body: [...server.values()].filter((d) => d.handle === project) };
    }
    const key = path.slice("/api/drafts/".length).split("/").map(decodeURIComponent).join("/");
    if (init.method === "DELETE") server.delete(key);
    else {
      const { body, version } = JSON.parse(init.body);
      server.set(key, { key, asset: "lamp", handle: new URLSearchParams(query).get("project"), version, anchor: null, body, attachments: [], updated: "" });
    }
    return ok();
  };
  api.drafts.put("general:lamp/1", { asset: "lamp", version: 1, body: "garden words" });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.at(-1).url, "/api/drafts/general%3Agarden%3Alamp/1?project=garden");

  // the same slug in another project: its composer starts empty, and its words are its own
  globalThis.location.pathname = "/p/harbor/a/lamp/v/1";
  assert.equal(api.drafts.peek("general:lamp/1"), undefined);
  assert.equal(api.drafts.versions("lamp"), "");
  api.drafts.put("general:lamp/1", { asset: "lamp", version: 1, body: "harbor words" });
  t.mock.timers.tick(500);
  await settle();
  assert.equal(sent.at(-1).url, "/api/drafts/general%3Aharbor%3Alamp/1?project=harbor");
  assert.deepEqual((await api.drafts.get("lamp")).map((d) => [d.key, d.body]), [["general:lamp/1", "harbor words"]]);

  globalThis.location.pathname = "/p/garden/a/lamp/v/1";
  assert.equal(api.drafts.peek("general:lamp/1").body, "garden words");
  assert.equal(api.drafts.versions("lamp"), "1");
  assert.deepEqual((await api.drafts.get("lamp")).map((d) => [d.key, d.body]), [["general:lamp/1", "garden words"]]);
  assert.deepEqual(
    [...server.values()].map((d) => [d.key, d.body]).toSorted(),
    [
      ["general:garden:lamp/1", "garden words"],
      ["general:harbor:lamp/1", "harbor words"],
    ],
  );

  // a reload: a page with nothing in memory reads each project's draft from the server
  const reloaded = (await import("../src/api.js?reload")).api;
  for (const [handle, words] of [
    ["harbor", "harbor words"],
    ["garden", "garden words"],
  ]) {
    globalThis.location.pathname = `/p/${handle}/a/lamp/v/1`;
    assert.deepEqual((await reloaded.drafts.get("lamp")).map((d) => [d.key, d.body]), [["general:lamp/1", words]]);
    assert.equal(reloaded.drafts.peek("general:lamp/1").body, words);
  }
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.filter((s) => s.method !== "GET").length, 2, "a read moves nothing");
});

test("a sent comment's draft goes at once; text typed or a file taken off meanwhile stays", async (t) => {
  begin(t);
  const where = { asset: "char-06", version: 2, anchor: null };
  const file = { hash: "aa11", role: "attachment", meta: {} };
  // sent before its first save: no save goes, and the removal waits for nothing
  api.drafts.put("general:char-06/2", { ...where, body: "sent" });
  t.mock.timers.tick(100);
  assert.equal(await api.drafts.onServer("general:char-06/2"), undefined);
  assert.equal(api.drafts.sent("general:char-06/2", "sent", undefined), true);
  assert.equal(api.drafts.peek("general:char-06/2"), undefined);
  // its composer closes: no second removal
  api.drafts.remove("general:char-06/2");
  await settle();
  t.mock.timers.tick(5000);
  await settle();
  assert.deepEqual(sent.map((r) => `${r.method} ${r.url}`), ["DELETE /api/drafts/general%3A-%3Achar-06/2"]);

  // changed while it was on its way
  for (const now of [{ body: "sent, and more", attachments: [file] }, { body: "sent", attachments: [] }]) {
    api.drafts.put("general:char-06/2", { ...where, ...now });
    assert.equal(api.drafts.sent("general:char-06/2", "sent", [file]), false);
    assert.equal(api.drafts.peek("general:char-06/2").body, now.body);
  }
  sent.length = 0;
  t.mock.timers.tick(500);
  await settle();
  assert.deepEqual(sent.map((r) => [r.method, r.body.body]), [["PUT", "sent"]]);
});

// the server: it keeps one draft for each key, {body, updated}, and answers as the real one does
function server(t, asset) {
  const kept = new Map();
  let clock = 0;
  begin(t);
  reply = (url, init) => {
    const { pathname, searchParams } = new URL(url, "http://x");
    const key = decodeURIComponent(pathname.slice("/api/drafts/".length));
    if (init.method === "GET") {
      return { status: 200, body: [...kept].map(([key, d]) => ({ key, asset, handle: "", version: 1, anchor: null, data: null, attachments: [], ...d })) };
    }
    if (init.method === "PUT") {
      kept.set(key, { body: JSON.parse(init.body).body, updated: `t${++clock}` });
      return { status: 200, body: { ok: true, updated: `t${clock}` } };
    }
    if (!searchParams.has("updated") || kept.get(key)?.updated === searchParams.get("updated")) kept.delete(key);
    return ok();
  };
  return kept;
}

test("a draft sent or cancelled on another device goes from memory, unless it was changed here since", async (t) => {
  const kept = server(t, "shared");
  const typed = async (key, body) => {
    api.drafts.put(key, { asset: "shared", version: 1, body });
    t.mock.timers.tick(500);
    await settle();
  };
  await typed("general:shared/1", "typed here");
  kept.set("reply:aaaa1111", { body: "begun", updated: "t90" });
  await api.drafts.get("shared");
  assert.deepEqual(await api.drafts.onServer("reply:aaaa1111"), { key: "reply:aaaa1111", updated: "t90" });
  await typed("reply:bbbb2222", "still mine");
  await typed("new:shared/1:pin:0a1b", "a pin's note");

  // the other device finishes the reply and sends it, sends the general comment as it is, and the pin
  kept.delete("reply:aaaa1111");
  kept.delete("general:-:shared/1");
  kept.delete("new:-:shared/1:pin:0a1b");
  assert.deepEqual((await api.drafts.follow("shared")).sort(), ["general:shared/1", "reply:aaaa1111"]);
  assert.equal(api.drafts.peek("general:shared/1"), undefined);
  assert.equal(api.drafts.peek("reply:aaaa1111"), undefined);
  assert.equal(api.drafts.peek("reply:bbbb2222").body, "still mine");
  // a note stays until its own Send is answered: wherever it is sent from, it makes one thread
  assert.equal(api.drafts.peek("new:shared/1:pin:0a1b").body, "a pin's note");

  // typed on, not saved yet
  kept.delete("reply:bbbb2222");
  api.drafts.put("reply:bbbb2222", { asset: "shared", body: "still mine, and more" });
  assert.deepEqual(await api.drafts.follow("shared"), []);
  t.mock.timers.tick(500);
  await settle();
  assert.equal(kept.get("reply:bbbb2222").body, "still mine, and more");

  // typed on and saved while the read was on its way, whose answer is from before
  const before = reply;
  let answer;
  kept.delete("reply:bbbb2222");
  reply = (url, init) => (init.method === "GET" ? new Promise((resolve) => (answer = resolve)) : before(url, init));
  const following = api.drafts.follow("shared");
  await settle();
  await typed("reply:bbbb2222", "still mine, and more, saved");
  answer({ status: 200, body: [] });
  assert.deepEqual(await following, []);
  assert.equal(api.drafts.peek("reply:bbbb2222").body, "still mine, and more, saved");

  // opening the asset again lets go of them as well
  reply = before;
  kept.delete("reply:bbbb2222");
  assert.equal((await api.drafts.get("shared")).some((d) => d.key === "reply:bbbb2222"), false);

  // nothing that could have gone: nothing is asked
  sent.length = 0;
  assert.deepEqual(await api.drafts.follow("shared"), []);
  assert.deepEqual(sent, []);
});

test("a removal names the draft this page knew, so one another device saved since stays", async (t) => {
  const kept = server(t, "shared");
  const key = "reply:cccc3333";
  kept.set(key, { body: "read here", updated: "t50" });
  await api.drafts.get("shared");
  kept.set(key, { body: "read here, longer there", updated: "t60" });
  assert.equal(api.drafts.sent(key, "read here", []), true);
  await settle();
  assert.equal(sent.at(-1).url, `/api/drafts/${encodeURIComponent(key)}?updated=t50`);
  assert.equal(kept.get(key).body, "read here, longer there");

  // its own newest save goes, also when the save's answer was lost and nothing says when it was
  const before = reply;
  for (const lost of [false, true]) {
    api.drafts.put(key, { asset: "shared", body: "typed here" });
    reply = (url, init) => {
      const a = before(url, init);
      return lost && init.method === "PUT" ? noAnswer() : a;
    };
    t.mock.timers.tick(500);
    await settle();
    assert.equal(Boolean(await api.drafts.onServer(key)), !lost);
    api.drafts.remove(key);
    await settle();
    assert.equal(kept.has(key), false);
  }
});

test("a comment waits for its draft's save on its way, and takes along that one", async (t) => {
  server(t, "slow");
  const key = "general:slow/1";
  const put = (body) => api.drafts.put(key, { asset: "slow", version: 1, body });
  put("the fir");
  t.mock.timers.tick(500);
  await settle();
  const { updated: first } = await api.drafts.onServer(key);

  // the next save is held on its way, on a slow line, as Send is pressed
  const before = reply;
  let arrive;
  reply = (url, init) => (init.method === "PUT" ? new Promise((resolve) => (arrive = () => resolve(before(url, init)))) : before(url, init));
  put("the first, finished");
  t.mock.timers.tick(500);
  await settle();
  let taken;
  api.drafts.onServer(key).then((draft) => (taken = draft));
  await settle();
  assert.equal(taken, undefined, "the comment went before its draft's save was answered");
  arrive();
  await settle();
  assert.ok(taken.updated > first, `the comment took ${taken.updated} along, not the newest save`);

  // a line that gives no answer holds the comment back for 3 seconds at most
  put("the first, finished again");
  t.mock.timers.tick(500);
  await settle();
  taken = undefined;
  api.drafts.onServer(key).then((draft) => (taken = draft));
  t.mock.timers.tick(2999);
  await settle();
  assert.equal(taken, undefined);
  t.mock.timers.tick(1);
  await settle();
  assert.ok(taken);
  arrive();
  await settle();
});

test("a read that answers after the draft was sent does not bring it back", async (t) => {
  begin(t);
  const draft = (key, body) => ({ key, asset: "late", handle: "", body, version: 1, anchor: null, data: null, attachments: [] });
  let answer;
  reply = (url, init) => (init.method === "GET" ? new Promise((resolve) => (answer = resolve)) : ok());
  const read = api.drafts.get("late");
  await settle();
  api.drafts.put("general:late/1", { asset: "late", version: 1, body: "typed" });
  api.drafts.sent("general:late/1", "typed", []);
  await settle();
  assert.deepEqual(sent.map((r) => r.method), ["GET", "DELETE"]);
  answer({ status: 200, body: [draft("general:-:late/1", "older"), draft("reply:1e1e1e1e", "waiting")] });
  assert.deepEqual((await read).map((d) => [d.key, d.body]), [["reply:1e1e1e1e", "waiting"]]);
  assert.equal(api.drafts.peek("general:late/1"), undefined);
});
