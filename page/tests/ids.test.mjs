// The ids the page makes itself (src/ids.js), on a page that is no secure context too, where crypto.randomUUID is not
// there:
//   node --test page/tests/ids.test.mjs
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { test } from "node:test";
import { newId } from "../src/ids.js";

const SRC = new URL("../src/", import.meta.url).pathname;

test("newId is a version-4 UUID without crypto.randomUUID, another each time", (t) => {
  // as a page that is no secure context has it
  Object.defineProperty(crypto, "randomUUID", { value: undefined, configurable: true });
  t.after(() => delete crypto.randomUUID);
  const ids = Array.from({ length: 1000 }, newId);
  for (const id of ids) assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  assert.equal(new Set(ids).size, 1000);
});

test("no source of the page calls crypto.randomUUID", () => {
  const calls = readdirSync(SRC, { recursive: true })
    .filter((f) => /\.jsx?$/.test(f) && readFileSync(join(SRC, f), "utf8").includes("randomUUID("));
  assert.deepEqual(calls, []);
});
