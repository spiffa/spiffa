// The smoke harness keeps off the live install: its home folder and ports are refused.
import assert from "node:assert/strict";
import { test } from "node:test";
import { tmpdir, userInfo } from "node:os";
import { join } from "node:path";
import { refuseLive } from "./harness.mjs";

test("the real user's home folder, a folder right in it and the live ports are refused", () => {
  const real = userInfo().homedir;
  for (const [home, ports] of [[join(real, ".spiffa"), []], [join(real, ".app") + "/", []], [real, []], [join(tmpdir(), "h"), [7531]], [join(tmpdir(), "h"), [8170, 7532]]]) {
    assert.throws(() => refuseLive(home, ...ports), /refusing to test on/, `${home} ${ports}`);
  }
  refuseLive(join(tmpdir(), "spiffa-x", "home"), 8170, 8171);
});
