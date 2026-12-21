// Live updates' socket and polling (ui-spec.md section 11), with the socket, fetch and the clock faked:
//   node --test page/tests/live.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// the page's sockets, each opened or failed by the test
const sockets = [];
globalThis.WebSocket = class {
  constructor(url) {
    this.url = url;
    sockets.push(this);
  }
  close() {}
  open() {
    this.onopen?.();
  }
  fail(code = 1006) {
    this.onclose?.({ code });
  }
};
// the addresses the page went to with location.assign
const assigned = [];
globalThis.location = { protocol: "http:", host: "127.0.0.1:7531", pathname: "/a/char-06", assign: (url) => assigned.push(url) };
// the requests the page sent, each held until the test answers it, fails it with a status and a body, or drops it
const requests = [];
globalThis.fetch = (url) =>
  new Promise((resolve, reject) => {
    requests.push({
      url,
      answer: (body) => resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } })),
      fail: (status, body, type = "application/json") =>
        resolve(new Response(typeof body === "string" ? body : JSON.stringify(body), { status, headers: { "Content-Type": type } })),
      drop: () => reject(new TypeError("Failed to fetch")),
    });
  });
// api.js listens for the page leaving, to send its drafts
globalThis.addEventListener = () => {};
globalThis.document = { visibilityState: "visible", addEventListener() {} };
const { followHandle, forAsset, startLive } = await import("../src/live.js");
const { api } = await import("../src/api.js");

const settle = async () => {
  for (let i = 0; i < 10; i++) await new Promise((resolve) => setImmediate(resolve));
};

test("a poll loop that was stopped never runs on beside the one that started after it", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const states = [];
  const stop = startLive({}, () => {}, (s) => states.push(s));
  t.after(stop);
  // two failed connects: polling starts, and its first request waits for an answer
  sockets.at(-1).fail();
  t.mock.timers.tick(1000);
  sockets.at(-1).fail();
  await settle();
  assert.equal(requests.length, 1);
  const first = requests[0];
  assert.match(first.url, /newest=1/);

  // a socket opens, which stops the polling; it closes, and two failed connects start it again
  t.mock.timers.tick(2000);
  sockets.at(-1).open();
  sockets.at(-1).fail();
  t.mock.timers.tick(1000);
  sockets.at(-1).fail();
  t.mock.timers.tick(2000);
  sockets.at(-1).fail();
  await settle();
  assert.equal(requests.length, 2, "the new loop asks where to start");

  // the stopped loop's answer comes late: it stops there, and only the new loop polls
  first.answer([]);
  requests[1].answer([{ id: 7 }]);
  await settle();
  for (const r of requests.slice(2)) r.answer([]);
  await settle();
  const before = requests.length;
  t.mock.timers.tick(4000);
  await settle();
  assert.deepEqual(
    requests.slice(before).map((r) => r.url),
    ["/api/events?after=7"],
    "one poll every 4 seconds",
  );
  assert.equal(states.at(-1), "polling");
});

// Starts live updates whose socket fails twice, so polling starts, and answers the poll's first request with answer.
async function pollAnswered(t, answer) {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const states = [];
  const stop = startLive({}, () => {}, (s) => states.push(s));
  t.after(stop);
  sockets.at(-1).fail();
  t.mock.timers.tick(1000);
  sockets.at(-1).fail();
  await settle();
  answer(requests.at(-1));
  await settle();
  return states;
}

test("a poll answered 401 or 403, as a device revoked while its socket was closed gets, goes to the pairing screen", async (t) => {
  for (const status of [401, 403]) {
    assigned.length = 0;
    await t.test(`HTTP ${status}`, async (t) => {
      const states = await pollAnswered(t, (r) => r.fail(status, { error: "this device is not paired: open a pairing link made on the local machine" }));
      assert.deepEqual(assigned, ["/pair"]);
      assert.notEqual(states.at(-1), "down", "never Can't reach the server");
    });
  }
});

test("only a poll without an answer, or a gateway's, is down; another error is failing", async (t) => {
  const cases = [
    ["no answer", (r) => r.drop(), "down"],
    ["a gateway's 502 page", (r) => r.fail(502, "<html><body>Bad gateway</body></html>", "text/html"), "down"],
    ["Cloudflare's 530", (r) => r.fail(530, "<html>error 1033</html>", "text/html"), "down"],
    ["the server's 500", (r) => r.fail(500, { error: "reading the event log: disk I/O error" }), "failing"],
  ];
  for (const [name, answer, want] of cases) {
    await t.test(name, async (t) => {
      assigned.length = 0;
      const states = await pollAnswered(t, answer);
      assert.equal(states.at(-1), want);
      assert.deepEqual(assigned, []);
    });
  }
});

test("an error answer that is not JSON shows only a short plain text, else its status", async () => {
  const failed = async (answer) => {
    const sent = api("GET", "/api/assets");
    await settle();
    answer(requests.at(-1));
    return sent.then(
      () => assert.fail("the request did not fail"),
      (e) => e,
    );
  };
  const page = await failed((r) => r.fail(502, "<!DOCTYPE html><html><head><title>Bad gateway</title></head><body>…</body></html>", "text/html"));
  assert.equal(page.message, "HTTP 502.");
  assert.equal(page.status, 502);
  const long = await failed((r) => r.fail(500, "x".repeat(201), "text/plain"));
  assert.equal(long.message, "HTTP 500.");
  const short = await failed((r) => r.fail(413, "request body too large", "text/plain; charset=utf-8"));
  assert.equal(short.message, "Request body too large.");
  const json = await failed((r) => r.fail(404, { error: "no asset char-07" }));
  assert.equal(json.message, "No asset char-07.");
});

test("the pairing screen's own refusals stay on it", async () => {
  assigned.length = 0;
  location.pathname = "/pair";
  try {
    const sent = api("POST", "/api/pair", { code: "x", label: "Phone" });
    await settle();
    requests.at(-1).fail(403, { error: "the pairing link is used, out of date or wrong: make a new one on the local machine" });
    await assert.rejects(sent, { status: 403 });
    assert.deepEqual(assigned, []);
  } finally {
    location.pathname = "/a/char-06";
  }
});

test("an asset's page reads again on its own events and on assets.json's, which may name no asset", () => {
  assert.equal(forAsset("char-06", { type: "comment.created", asset: "char-06" }), true);
  assert.equal(forAsset("char-06", { type: "comment.created", asset: "char-07" }), false);
  assert.equal(forAsset("char-06", { type: "version.lod", asset: "char-06" }), true);
  assert.equal(forAsset("char-06", { type: "resync" }), true);
  assert.equal(forAsset("char-06", { type: "assets.changed", asset: "" }), true);
  assert.equal(forAsset("char-06", { type: "assets.written", asset: "char-06-ref-1" }), true);
  // a rename names the asset by its new slug: the page of the old one reads it again
  assert.equal(forAsset("char-06", { type: "asset.slug", asset: "char-07" }), true);
});

test("a project's page whose handle the owner's allowed settings changed goes to the same address under the new one", async () => {
  const went = [];
  globalThis.history = { replaceState: (_, __, url) => went.push(url) };
  globalThis.dispatchEvent = () => {};
  globalThis.PopStateEvent ??= class extends Event {};
  location.pathname = "/p/harbor/a/boat/v/2";
  location.search = "?file=model";
  location.hash = "";
  try {
    requests.length = 0;
    const followed = followHandle("harbor");
    await settle();
    assert.equal(requests.at(-1).url, "/api/projects/view?project=harbor");
    requests.at(-1).answer({ handle: "port", name: "port" });
    await followed;
    assert.deepEqual(went, ["/p/port/a/boat/v/2?file=model"]);
    // a handle that stayed: the page stays
    const stayed = followHandle("harbor");
    await settle();
    requests.at(-1).answer({ handle: "harbor", name: "harbor" });
    await stayed;
    assert.equal(went.length, 1);
  } finally {
    location.pathname = "/a/char-06";
    delete location.search;
    delete location.hash;
  }
});
