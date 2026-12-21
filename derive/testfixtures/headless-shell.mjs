// node headless-shell.mjs: the path of the headless Chromium that playwright-core launches for its own version, whether
// it is installed or not, for tests that start one themselves (derivetest.HeadlessShell).
import { chromium } from 'playwright-core';

try {
  const server = await chromium.launchServer({ headless: true });
  console.log(server.process().spawnfile);
  await server.close();
} catch (err) {
  const path = err.message.match(/Executable doesn't exist at (.*)/)?.[1];
  if (!path) throw err;
  console.log(path.trim());
}
