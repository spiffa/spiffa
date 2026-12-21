// node profile-check.mjs < plan.json
//
// The render-profile conformance check (render-profiles.md, "Checking a profile"), for `spiffa profile check` and for
// Spiffa's own profile smoke, which share checkProfile. The plan on stdin is
//   {base, look: {entryUrl, names?, ui?}, run?: {model?, files?, same?, differ?, cameraDiffers?, lodAt?}, chromium?,
//    timeoutMs}
// base the Spiffa's origin; look the build's entry module on it (null: Spiffa's own Three.js), the owner's export map and
// the presentation config (none: not checked); run the model and the cases to check besides the standard ones (below).
// It opens the check page (profile-check.html, served under /__check/ on the Spiffa origin through the browser's routes,
// with the page build's /dist/profile-check.js) in the headless shell at chromium (else SPIFFA_CHROMIUM, else
// playwright's own), drawing WebGL2 on SwiftShader, as Spiffa's own pictures are drawn (browser.mjs), and prints
// {checks: [{name, status, words}], features, model, size}: status pass, fail or skip. It changes nothing on the
// Spiffa: the model and its files are served locally through the same routes. A plan it cannot read, a browser that
// does not start, or a run past timeoutMs, fails with one line on stderr and exit 1.
//
// The checks, in order (a run stops after a failed hooks or draws: the rest would check Spiffa's Three.js):
//   hooks          the module loads and has a drawing export: the hooks Spiffa found
//   draws          the panel draws through the look's own renderer, not Spiffa's Three.js in its place
//   <name> probe   each behaviour probe the look ran (draw, frame, capture, clipping): passed, failed, or could not tell
//   capture        settle() then capture() at the size: a PNG of that size, not blank, and the capture's words
//   model nodes    ModelInfo.meshes[].node equals stats.mjs's node paths
//   settings       each default of the look's settings fits its settingsSchema
//   presentation config  the owner's config names only the look's fields, as presentation.js checks it
//   lod at …       (lodAt) pickLod chooses the role given at each distance
//   device loss    every WebGL context and WebGPU device the page made is lost: Spiffa hears it through the look's
//                  renderer (the look's own handler first), and no uncaught error follows
//   same …         two captures from fresh pages, the clock held, are byte-identical: under the look's defaults, and
//                  under each `same` (settings, or two lists of poses each set in order)
//   differ …       (differ) captures under two settings differ
//   camera differs (cameraDiffers) the look's stage moves the camera under those settings
//   stand, models, rest pose, sun, hit same   (stand, models, restPose, sun, hitSame) the smoke's cases
//   pixel ratio    at a device pixel ratio of 2 the capture is still the size asked, not blank, and the look's renderer
//                  (its size, pixel ratio, targets, tone mapping …) is as it was before the capture
//   console        no console error (but three's "Multiple instances of Three.js") nor uncaught error on any page
//   requests       no request left the Spiffa origin

import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, dirname, extname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import sharp from 'sharp';
import { launchShell } from './browser.mjs';
import { figureGLB } from './figure.mjs';

const HERE = dirname(fileURLToPath(import.meta.url));
// the check page, on the Spiffa origin
export const CHECK_PAGE = '/__check/profile.html';
const MULTIPLE_THREES = 'Multiple instances of Three.js';
// a picture whose grey levels spread less than this is blank
const BLANK = 4;
const SIZE = { width: 1280, height: 720 };
const MIME = { '.glb': 'model/gltf-binary', '.gltf': 'model/gltf+json', '.png': 'image/png', '.jpg': 'image/jpeg', '.ktx2': 'image/ktx2', '.bin': 'application/octet-stream', '.json': 'application/json' };
const LOST_WAIT_MS = 5000;
// the words of a request that left the Spiffa origin, before its address
export const LEFT = 'a request left the Spiffa origin: ';

// ---- Pictures

async function pngInfo(png) {
  const { data, info } = await sharp(png).greyscale().raw().toBuffer({ resolveWithObject: true });
  let sum = 0;
  let squares = 0;
  for (const v of data) {
    sum += v;
    squares += v * v;
  }
  const mean = sum / data.length;
  return { width: info.width, height: info.height, spread: Math.sqrt(squares / data.length - mean * mean) };
}

// ---- The check page

// openCheckPage(on, base, {route, deviceScaleFactor, files}) opens the check page in a new page of `on` (a browser or
// a context) on the Spiffa at base, and answers it once window.harness is there, with page.problems: its console errors
// (but three's "Multiple instances of Three.js"), its uncaught errors and its requests that left the Spiffa origin
// (LEFT and the address), in words, and page.thrown: its uncaught errors alone. files maps paths under /__check/files/
// to local files; route(page), when given, adds routes of the caller's before the page loads.
export async function openCheckPage(on, base, { route, deviceScaleFactor, files = new Map() } = {}) {
  const page = await on.newPage({ viewport: { width: 1300, height: 1000 }, ...(deviceScaleFactor && { deviceScaleFactor }) });
  const problems = [];
  const thrown = [];
  Object.assign(page, { problems, thrown });
  page.on('pageerror', (e) => {
    problems.push(e.message);
    thrown.push(e.message);
  });
  page.on('console', (m) => m.type() === 'error' && !m.text().includes(MULTIPLE_THREES) && problems.push(m.text()));
  page.on('request', (r) => {
    const url = new URL(r.url());
    if (!['data:', 'blob:'].includes(url.protocol) && url.origin !== base) problems.push(LEFT + r.url());
  });
  await page.route(`${base}/__check/**`, async (r) => {
    const path = decodeURIComponent(new URL(r.request().url()).pathname);
    if (path === CHECK_PAGE) return r.fulfill({ status: 200, contentType: 'text/html', body: readFileSync(join(HERE, 'profile-check.html')) });
    const file = files.get(path);
    if (!file) return r.fulfill({ status: 404, body: '' });
    await r.fulfill({ status: 200, contentType: MIME[extname(file).toLowerCase()] ?? 'application/octet-stream', body: readFileSync(file) });
  });
  await route?.(page);
  await page.goto(base + CHECK_PAGE);
  const loaded = await page.waitForFunction(() => window.harness, null, { timeout: 30_000 }).then(
    () => true,
    () => false,
  );
  if (!loaded) {
    const said = problems.join(' | ');
    await page.close();
    throw new Error(`the check page did not start on ${base}${said ? `: ${said}` : ': is it a Spiffa, whose page has /dist/profile-check.js?'}`);
  }
  return page;
}

const open = (page, options) => page.evaluate((o) => window.harness.open(o), options);
const setModels = (page, on, items) => page.evaluate(([o, i]) => window.harness.panels[o].setModels(i), [on, items]);
const capture = async (page, on, size) => {
  const shot = await page.evaluate(([o, s]) => window.harness.capture(o, s), [on, size]);
  return { ...shot, png: Buffer.from(shot.png, 'base64') };
};
const panelCall = (page, on, method, ...params) => page.evaluate(([o, m, p]) => window.harness.panels[o][m](...p), [on, method, params]);
const near = (a, b, tolerance = 1e-6) => Array.isArray(a) && Array.isArray(b) && a.length === b.length && a.every((v, i) => Math.abs(v - b[i]) <= tolerance);

// the stats tool's node paths of a GLB, which ModelInfo must repeat
function statsNodes(path) {
  const dir = mkdtempSync(join(tmpdir(), 'spiffa-stats-'));
  try {
    execFileSync(process.execPath, [join(HERE, 'stats.mjs'), path, join(dir, 'stats.json')], { stdio: 'pipe' });
    return JSON.parse(readFileSync(join(dir, 'stats.json'), 'utf8')).meshes.map((m) => m.node);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// the figure checked when the plan names no model (figure.mjs), written into a temp folder removed when the run ends
let figurePath;
async function figure() {
  if (!figurePath) {
    const dir = mkdtempSync(join(tmpdir(), 'spiffa-check-'));
    process.on('exit', () => rmSync(dir, { recursive: true, force: true }));
    const path = join(dir, 'figure.glb');
    writeFileSync(path, await figureGLB());
    figurePath = path;
  }
  return figurePath;
}

// ---- The checks

// checkProfile({browser, base, look, run, route, onCheck}) runs the checks of the look ({entryUrl (null: Spiffa's own
// Three.js), names?, ui?}) on the Spiffa at base in browser, with run's model and cases (the plan's run, and for the
// smoke stand, models, restPose, sun, hitSame, settings, size and backend), and answers {checks, features, model,
// size}; onCheck(check) hears each check as it ends. route(page) adds the caller's routes to each page.
export async function checkProfile({ browser, base, look, run = {}, route, onCheck = () => {} }) {
  const checks = [];
  const say = (name, status, words) => {
    const check = { name, status, words };
    checks.push(check);
    onCheck(check);
    return status !== 'fail';
  };
  // a check run as a function answering its words; a throw fails it with the error's words
  const check = async (name, fn) => {
    try {
      const said = await fn();
      return say(name, said?.status ?? 'pass', said?.words ?? said ?? '');
    } catch (e) {
      return say(name, 'fail', e.message.replace(/^page\.evaluate: (Error: )?/, '').split('\n')[0]);
    }
  };

  const size = run.size ?? SIZE;
  const { width, height } = size;
  const entryUrl = look.entryUrl ?? null;
  const modelPath = run.model ?? (await figure());
  // the model and its files, served locally under /__check/files/<n>/<name>
  const files = new Map();
  const serve = (path) => {
    statSync(path);
    const at = `/__check/files/${files.size}/${basename(path)}`;
    files.set(at, path);
    return at;
  };
  const url = serve(modelPath);
  const extra = Object.fromEntries(Object.entries(run.files ?? {}).map(([role, path]) => [role, serve(path)]));
  const fileUrls = Object.keys(extra).length ? { model: url, ...extra } : undefined;
  const lod = !!run.lodAt;
  const pages = [];
  const freshPage = async (options = {}) => {
    const page = await openCheckPage(browser, base, { route, files, ...options });
    pages.push(page);
    return page;
  };
  // one panel on a fresh page, its models placed and settled, with the clock held
  const panelOn = async (settings = {}, options) => {
    const page = await freshPage(options);
    const opened = await open(page, { entryUrl, names: look.names ?? {}, settings: { ...run.settings, ...settings }, backend: run.backend ?? 'auto', clock: 0 });
    const infos = await setModels(page, 'a', [{ id: 'model', url, files: fileUrls, lod: lod ? 'game' : undefined }]);
    await panelCall(page, 'a', 'settle');
    return { page, opened, infos, diagnostics: await panelCall(page, 'a', 'diagnostics') };
  };
  const closeAll = () => Promise.all(pages.splice(0).map((p) => p.close().catch(() => {})));
  const problems = [];
  const gather = (page, what) => {
    problems.push(...page.problems.splice(0).map((text) => ({ text, what })));
    page.thrown.splice(0);
  };

  let first;
  let features = [];
  try {
    first = await panelOn();
    const { opened } = first;
    features = await panelCall(first.page, 'a', 'features');
    const found = opened.hooks.join(', ');
    if (entryUrl) {
      if (!(await check('hooks', () => (opened.why ? { status: 'fail', words: opened.why } : `found ${found}`)))) return { checks, features, model: modelPath, size };
    } else {
      say('hooks', 'pass', "Spiffa's own Three.js: no module");
    }
    const d = first.diagnostics;
    const draws = `${d.renderer.kind} renderer on ${d.renderer.backend}${d.rehomed ? `, rehomed into its three r${d.revision}` : ''}`;
    const drew = await check('draws', () => {
      if (entryUrl && d.drawsIn !== 'profile') throw new Error(`Spiffa draws in its own Three.js in the look's place: ${d.words.join('; ') || 'no words'}`);
      return entryUrl ? `through the look's own renderer: ${draws}` : `Spiffa's own renderer: ${draws}`;
    });
    if (!drew) return { checks, features, model: modelPath, size };

    for (const [name, result] of Object.entries(d.probes ?? {})) {
      if (result.ok === false) say(`${name} probe`, 'fail', result.words);
      else if (result.ok) say(`${name} probe`, 'pass', result.words ?? 'passes');
      else say(`${name} probe`, 'skip', `could not tell: ${result.words ?? 'no words'}`);
    }

    await check('capture', async () => {
      const shot = await capture(first.page, 'a', { width, height });
      const info = await pngInfo(shot.png);
      if (info.width !== width || info.height !== height) throw new Error(`the capture is ${info.width}x${info.height}, not ${width}x${height}`);
      if (!(info.spread > BLANK)) throw new Error(`the capture is blank (grey levels spread ${info.spread.toFixed(2)})`);
      return `settle() then capture(): a ${width}x${height} PNG, not blank (grey levels spread ${info.spread.toFixed(1)})${shot.words.length ? `; ${shot.words.join('; ')}` : ''}`;
    });

    await check('model nodes', () => {
      const nodes = first.infos[0].meshes.map((m) => m.node);
      const want = statsNodes(modelPath);
      if (JSON.stringify(nodes) !== JSON.stringify(want)) throw new Error(`ModelInfo's nodes ${JSON.stringify(nodes)} are not the stats' ${JSON.stringify(want)}`);
      return `ModelInfo.meshes[].node equals stats.mjs's (${want.length} mesh${want.length === 1 ? '' : 'es'})`;
    });

    if (entryUrl) {
      const { defaults, presentation } = await first.page.evaluate((ui) => window.harness.settingsChecks('a', ui), look.ui ?? null);
      const words = (r, good) => [...r.problems, ...(r.problems.length ? [] : [good]), ...r.notes].join('; ');
      say('settings', defaults.problems.length ? 'fail' : 'pass', words(defaults, 'every default fits the settingsSchema'));
      if ('ui' in look) say('presentation config', presentation.problems.length ? 'fail' : 'pass', words(presentation, 'it names only the look\'s fields, each value one its field can take'));
    }

    const camera = await panelCall(first.page, 'a', 'getCamera');
    if (run.lodAt) {
      for (const pair of run.lodAt.split(',')) {
        const [distance, role] = pair.split('=');
        await check(`lod at ${distance} m`, async () => {
          if (!first.opened.found.includes('lod')) throw new Error('the look has no pickLod');
          const dir = camera.position.map((p, i) => p - camera.target[i]);
          const length = Math.hypot(...dir);
          await panelCall(first.page, 'a', 'setCamera', { position: camera.target.map((t, i) => t + (dir[i] / length) * Number(distance)), target: camera.target });
          await panelCall(first.page, 'a', 'settle');
          const got = (await panelCall(first.page, 'a', 'diagnostics')).lod;
          if (got?.role !== role) throw new Error(`at ${distance} m pickLod chose ${got?.role}, not ${role}`);
          return `the panel draws ${role} (pickLod leaves the near file at ${got.farAt?.toFixed(2)} m)`;
        });
      }
    }

    // the device lost last on the first page: what the loss itself logs is no problem of the console's
    gather(first.page, 'the first page');
    if (run.deviceLoss !== false) {
      await check('device loss', async () => {
        const kinds = await first.page.evaluate(() => window.harness.loseDevices());
        if (!kinds.length) return { status: 'skip', words: 'the page made no WebGL context or WebGPU device that Spiffa could lose' };
        // in words: "a WebGL2 context", "2 WebGL2 contexts and a WebGPU device"
        const counted = [...new Set(kinds)].map((kind) => {
          const n = kinds.filter((k) => k === kind).length;
          return n === 1 ? kind : `${n} ${kind.replace(/^an? /, '')}s`;
        });
        const lost = [counted.slice(0, -1).join(', '), counted.at(-1)].filter(Boolean);
        const heard = await first.page
          .waitForFunction(() => window.harness.lost.find((l) => l.on === 'a'), null, { timeout: LOST_WAIT_MS })
          .then((h) => h.jsonValue(), () => null);
        const thrown = first.page.thrown.splice(0);
        first.page.problems.splice(0);
        if (!heard) throw new Error(`lost ${lost.join(' and ')}: Spiffa heard nothing within ${LOST_WAIT_MS / 1000} s (does the look's renderer pass a lost device on?)${thrown.length ? `; uncaught: ${thrown.join(' | ')}` : ''}`);
        if (thrown.length) throw new Error(`lost ${lost.join(' and ')}: Spiffa heard it, then uncaught: ${thrown.join(' | ')}`);
        return `lost ${lost.join(' and ')}: Spiffa heard it (${heard.info?.api ?? 'the device'}: ${String(heard.info?.message ?? 'lost').split('\n')[0]})`;
      });
    }
    await first.page.close();

    for (const given of [...(run.sameDefaults === false ? [] : [{}]), ...(run.same ?? [])]) {
      // two lists of poses, each set in order on a fresh page, or the settings of both captures
      const [poses, settings] = Array.isArray(given) ? [given, {}] : [[[], []], given];
      const name = `same ${JSON.stringify(given)}`;
      await check(name, async () => {
        const shots = [];
        for (const list of poses) {
          const p = await panelOn(settings);
          for (const pose of list) await panelCall(p.page, 'a', 'setPose', pose);
          shots.push((await capture(p.page, 'a', { width, height })).png);
          gather(p.page, name);
          await p.page.close();
        }
        if (!shots[0].equals(shots[1])) throw new Error('two captures from fresh pages differ');
        return 'two captures from fresh pages, the clock held, are byte-identical';
      });
    }

    for (const [a, b] of run.differ ?? []) {
      const name = `differ ${JSON.stringify(a)} ${JSON.stringify(b)}`;
      await check(name, async () => {
        const shots = [];
        for (const s of [a, b]) {
          const p = await panelOn(s);
          shots.push((await capture(p.page, 'a', { width, height })).png);
          gather(p.page, name);
          await p.page.close();
        }
        if (shots[0].equals(shots[1])) throw new Error('the captures are the same');
        return 'the captures differ';
      });
    }

    if (run.cameraDiffers) {
      const name = `camera differs ${JSON.stringify(run.cameraDiffers)}`;
      await check(name, async () => {
        const p = await panelOn(run.cameraDiffers);
        await panelCall(p.page, 'a', 'setClock', null);
        for (let i = 0; i < 10; i++) await panelCall(p.page, 'a', 'render');
        const moved = await panelCall(p.page, 'a', 'getCamera');
        gather(p.page, name);
        await p.page.close();
        if (Math.hypot(...moved.position.map((v, i) => v - camera.position[i])) < 1e-3) throw new Error("the camera is Spiffa's");
        return "the look's stage moves the camera";
      });
    }

    if (run.stand) {
      await check(`stand ${JSON.stringify(run.stand)}`, async () => {
        const levels = [{ role: 'model', url }, ...Object.entries(extra).flatMap(([role, at]) => (role.startsWith('lod:') ? [{ role, url: at }] : []))];
        const spec = { levels, from: [36, 70].slice(0, levels.length - 1), seed: 7, sway: true, height: [6.2, 9.2], shadowReach: 50, ...run.stand };
        const p = await panelOn();
        const bare = await capture(p.page, 'a', { width, height });
        const info = await panelCall(p.page, 'a', 'setStand', spec);
        const stood = await capture(p.page, 'a', { width, height });
        gather(p.page, 'stand');
        await p.page.close();
        if (info?.trees !== spec.count) throw new Error(`createStand answered ${JSON.stringify(info)}`);
        if (stood.png.equals(bare.png)) throw new Error('the capture with the stand is the one without');
        return `createStand answers ${info.trees} trees (${info.viewTriangles} triangles in view, wind ${info.wind ? 'on' : `off: ${info.windNote}`}), and the capture shows the stand`;
      });
    }

    if (run.models) {
      const count = run.models;
      await check(`models ${count}`, async () => {
        const [{ bounds }] = first.infos;
        const step = bounds ? (bounds.max[0] - bounds.min[0]) * 1.2 : 1;
        const items = Array.from({ length: count }, (_, i) => ({ id: `model-${i}`, url, files: fileUrls, position: [(i - (count - 1) / 2) * step, 0, 0] }));
        const p = await panelOn();
        const infos = await setModels(p.page, 'a', items);
        const info = await pngInfo((await capture(p.page, 'a', { width, height })).png);
        gather(p.page, `models ${count}`);
        await p.page.close();
        if (JSON.stringify(infos.map((m) => m.id)) !== JSON.stringify(items.map((m) => m.id))) throw new Error(`the panel lists ${JSON.stringify(infos.map((m) => m.id))}`);
        if (!(info.spread > BLANK)) throw new Error(`the capture of ${count} models is blank`);
        return `a panel with ${count} copies of the model lists the ${count} models, and its capture is not blank`;
      });
    }

    if (run.restPose) {
      await check('rest pose', async () => {
        const [{ clips, morphs }] = first.infos;
        if (!clips.length) throw new Error('the model has no clip');
        const p = await panelOn();
        const fresh = await capture(p.page, 'a', { width, height });
        const [clip] = clips;
        await panelCall(p.page, 'a', 'setPose', { clip: clip.name, time: clip.duration / 2, morphs: Object.fromEntries(morphs.map((name) => [name, 1])) });
        await panelCall(p.page, 'a', 'setPose', { clip: null });
        const rest = await capture(p.page, 'a', { width, height });
        gather(p.page, 'rest pose');
        await p.page.close();
        if (!rest.png.equals(fresh.png)) throw new Error(`the rest pose after ${clip.name} at ${clip.duration / 2} s is not the fresh load's capture`);
        return `the rest pose after ${clip.name} at ${clip.duration / 2} s with every morph at 1 gives the fresh load's capture byte for byte`;
      });
    }

    if (run.sun) {
      await check('sun', () => {
        const { sun } = first.diagnostics;
        if (!near([Math.hypot(...(sun?.direction ?? []))], [1], 1e-6)) throw new Error(`Spiffa found no sun in the stage (${JSON.stringify(sun)})`);
        return `Spiffa finds the sun in the stage, from [${sun.direction.map((v) => v.toFixed(3)).join(', ')}]`;
      });
    }

    for (const [a, b] of run.hitSame ?? []) {
      const name = `hit same ${JSON.stringify(a)} ${JSON.stringify(b)}`;
      await check(name, async () => {
        for (const view of [a, b]) {
          const unknown = Object.keys(view).filter((key) => key !== 'ps');
          if (unknown.length) throw new Error(`the check takes only ps, not ${unknown.join(', ')}`);
        }
        const under = await panelOn(a.ps ?? {});
        const { min, max } = under.infos[0].bounds;
        const [middle] = await panelCall(under.page, 'a', 'project', [min.map((v, i) => (v + max[i]) / 2)]);
        const hit = await panelCall(under.page, 'a', 'hit', middle.x, middle.y);
        gather(under.page, name);
        await under.page.close();
        if (!hit) throw new Error(`no hit at the model's centre pixel under ${JSON.stringify(a)}`);
        const other = await panelOn(b.ps ?? {});
        const spot = await panelCall(other.page, 'a', 'locate', hit);
        const [there] = spot ? await panelCall(other.page, 'a', 'project', [spot.point]) : [null];
        const again = there && (await panelCall(other.page, 'a', 'hit', there.x, there.y));
        gather(other.page, name);
        await other.page.close();
        if (again?.node !== hit.node || again.triangle !== hit.triangle || !near(again.point, hit.point, 1e-3)) throw new Error(`${JSON.stringify(hit)} under A, ${JSON.stringify(again)} under B`);
        return `both hits meet ${hit.node} triangle ${hit.triangle}, within 1 mm`;
      });
    }

    if (run.pixelRatio !== false) {
      await check('pixel ratio', async () => {
        const p = await panelOn({}, { deviceScaleFactor: 2 });
        const before = await panelCall(p.page, 'a', 'diagnostics');
        const shot = await capture(p.page, 'a', { width, height });
        const after = await panelCall(p.page, 'a', 'diagnostics');
        gather(p.page, 'pixel ratio');
        await p.page.close();
        const info = await pngInfo(shot.png);
        if (info.width !== width || info.height !== height) throw new Error(`at a device pixel ratio of 2 the capture is ${info.width}x${info.height}, not ${width}x${height}`);
        if (!(info.spread > BLANK)) throw new Error(`at a device pixel ratio of 2 the capture is blank (grey levels spread ${info.spread.toFixed(2)})`);
        if (before.state && JSON.stringify(after.state) !== JSON.stringify(before.state)) {
          const changed = Object.keys({ ...before.state, ...after.state }).filter((key) => JSON.stringify(before.state[key]) !== JSON.stringify(after.state[key]));
          throw new Error(`the capture left the look's renderer changed: ${changed.map((key) => `${key} ${JSON.stringify(before.state[key])} → ${JSON.stringify(after.state[key])}`).join(', ')}`);
        }
        const ratio = before.state?.pixelRatio;
        return `at a device pixel ratio of 2 the capture is ${width}x${height}, not blank${before.state ? `, and the look's renderer (pixel ratio ${ratio}) is as it was before it` : ''}`;
      });
    }
  } catch (e) {
    // a step outside any check (a page that did not open, a panel that did not settle) ends the run as a failure
    say('run', 'fail', e.message.replace(/^page\.evaluate: (Error: )?/, '').split('\n')[0]);
  } finally {
    for (const p of pages) gather(p, 'a page');
    await closeAll();
  }

  const said = problems.filter((p) => !p.text.startsWith(LEFT));
  const left = problems.filter((p) => p.text.startsWith(LEFT));
  say('console', said.length ? 'fail' : 'pass', said.length ? [...new Set(said.map((p) => `${p.what}: ${p.text.split('\n')[0]}`))].join(' | ') : 'no error on any page');
  say('requests', left.length ? 'fail' : 'pass', left.length ? `requests left the Spiffa origin: ${[...new Set(left.map((p) => p.text.slice(LEFT.length)))].join(', ')}` : `none left the Spiffa origin (${base})`);
  return { checks, features, model: modelPath, size };
}

// ---- Run as `spiffa profile check` runs it

async function main() {
  const plan = JSON.parse(readFileSync(0, 'utf8'));
  const { base, look, run = {}, timeoutMs } = plan;
  if (!base || !look || !(timeoutMs > 0)) throw new Error('the plan needs base, look and timeoutMs');
  const browser = await launchShell(plan.chromium || process.env.SPIFFA_CHROMIUM, { timeout: timeoutMs });
  let timer;
  try {
    const late = new Promise((_, reject) => (timer = setTimeout(() => reject(new Error(`the checks ran out of time after ${timeoutMs / 1000} s`)), timeoutMs)));
    const result = await Promise.race([checkProfile({ browser, base, look, run }), late]);
    console.log(JSON.stringify(result));
  } finally {
    clearTimeout(timer);
    await browser.close().catch(() => {});
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main().catch((err) => {
    console.error(`profile check: ${err.message.split('\n')[0]}`);
    process.exitCode = 1;
  });
}
