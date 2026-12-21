// node shot.mjs <url> <out.png> <timeoutMs>
//
// A server picture (model-thumb, model-shot, scene-map, scene-shot): the page at url, a version's address on Spiffa's
// local listener in capture mode (`?capture=1&size=WxH`, a model's with `profile=three`), opened without a token, as the
// owner, in the headless shell SPIFFA_CHROMIUM names, else playwright's own, drawing WebGL2 on SwiftShader
// (browser.mjs); once spiffaViewer.ready() resolves, the PNG spiffaViewer.capture() answers at the address's size,
// written to out.png. A page that does not load, a viewer that cannot draw the version, and one not ready within
// timeoutMs fail with the page's words.

import { writeFile } from 'node:fs/promises';
import { NotReady, openViewer, viewerCall } from './browser.mjs';
import { run } from './tool.mjs';

await run('node shot.mjs <url> <out.png> <timeoutMs>', 3, async ([url, output, timeoutArg]) => {
  const timeout = Number(timeoutArg);
  if (!Number.isInteger(timeout) || timeout < 1) throw new Error(`timeout ${timeoutArg}: give a whole number of milliseconds`);
  const [width, height] = (new URL(url).searchParams.get('size')?.match(/^(\d+)x(\d+)$/) ?? []).slice(1).map(Number);
  if (!(width > 0 && height > 0)) throw new Error(`${url}: give the picture's size=WxH`);

  const until = Date.now() + timeout;
  const late = (err) => {
    if (err instanceof NotReady && err.late && !err.cannotStart) throw new Error(`the viewer drew no picture of ${url} within ${timeout} ms`);
    throw err;
  };
  const viewer = await openViewer({ url, viewport: { width, height }, timeoutMs: timeout, chromium: process.env.SPIFFA_CHROMIUM }).catch(late);
  try {
    const picture = await viewerCall(viewer.page, 'capture', { width, height }, Math.max(until - Date.now(), 1)).catch(late);
    const [type, data] = picture.split(',');
    if (type !== 'data:image/png;base64') throw new Error(`the viewer answered ${type}, not a PNG`);
    await writeFile(output, Buffer.from(data, 'base64'));
  } finally {
    await viewer.close();
  }
  return ['playwright-core'];
});
