// Verdicts and picks sent once only (ui-spec.md section 13), with fetch faked:
//   node --test page/tests/once.test.mjs
import assert from "node:assert/strict";
import { test } from "node:test";

// what the page sent, and what the server answers next: a status, or an Error for no answer
const sent = [];
let reply = () => 201;
globalThis.fetch = async (url, init) => {
  sent.push({ url, body: JSON.parse(init.body) });
  const a = reply();
  if (a instanceof Error) throw a;
  return new Response(JSON.stringify({ ok: true }), { status: a, headers: { "Content-Type": "application/json" } });
};
globalThis.addEventListener = () => {};
globalThis.document = { visibilityState: "visible", addEventListener() {} };
const { postOnce } = await import("../src/api.js");

const verdict = "/api/assets/char-06/-/versions/3/verdict";
const changes = { value: "changes_requested", body: "ochre hat" };

test("a send whose answer was lost goes again with its clientId; the next is a new one", async () => {
  sent.length = 0;
  reply = () => new TypeError("fetch failed");
  await assert.rejects(postOnce(verdict, changes));
  reply = () => 201;
  await postOnce(verdict, changes);
  assert.equal(sent.length, 2);
  assert.ok(sent[0].body.clientId);
  assert.equal(sent[1].body.clientId, sent[0].body.clientId);
  assert.deepEqual({ ...sent[1].body, clientId: undefined }, { ...changes, clientId: undefined });
  // answered: the same verdict once more is another verdict
  await postOnce(verdict, changes);
  assert.notEqual(sent[2].body.clientId, sent[0].body.clientId);
});

test("a changed send after one with no answer gets a new clientId, and other addresses keep their own", async () => {
  sent.length = 0;
  reply = () => new TypeError("fetch failed");
  await assert.rejects(postOnce(verdict, changes));
  await assert.rejects(postOnce(verdict.replace("verdict", "pick"), { file: 7, body: "" }));
  await assert.rejects(postOnce(verdict, { ...changes, body: "ochre hat, and the brim" }));
  assert.notEqual(sent[2].body.clientId, sent[0].body.clientId);
  reply = () => 201;
  await postOnce(verdict.replace("verdict", "pick"), { file: 7, body: "" });
  assert.equal(sent[3].body.clientId, sent[1].body.clientId);
});
