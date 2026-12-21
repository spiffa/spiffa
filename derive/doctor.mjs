// node doctor.mjs pictures | node doctor.mjs browser: whether what Spiffa makes derived files with works here, for spiffa
// setup and spiffa doctor. `pictures` has sharp make a picture, as thumbnails are made; `browser` starts the headless
// Chromium that the viewer's pictures are taken in (browser.mjs) and makes a WebGL2 canvas in it, as the viewer does. It
// prints {"version", "path"} of sharp, with no path, or of the browser; or it exits 1 with {"error": "<why>", "fix":
// "<what to do, or nothing>", "missing": <whether it is not installed>}.

const timeout = 45_000;

async function pictures() {
  // loaded here, as it may not load: its program for this system is a package of its own
  const { default: sharp } = await import('sharp');
  const png = await sharp({ create: { width: 2, height: 2, channels: 3, background: '#808080' } }).png().toBuffer();
  if (png.length === 0) throw new Error('sharp made an empty picture');
  return { version: sharp.versions.sharp };
}

async function browser() {
  const { startShell } = await import('./browser.mjs');
  const { browser, path, close } = await startShell(process.env.SPIFFA_CHROMIUM, { timeout });
  try {
    const page = await browser.newPage();
    if (!(await page.evaluate(() => !!document.createElement('canvas').getContext('webgl2')))) {
      throw new Error('the headless Chromium starts, but draws no WebGL2');
    }
    return { version: browser.version(), path };
  } finally {
    await close();
  }
}

// What to say of what failed: why and what to do, where browser.mjs knows; else its words on one line, without the box
// playwright draws around them and without sharp's advice, which is for a project's own packages.
function told(err) {
  if (err.fix) return { error: err.why, fix: err.fix };
  const words = err.message.replace(/\s*Possible solutions:[^]*/, '').replace(/\x1b\[\d+m|[╔═╗║╚╝]/g, ' ').replace(/\s+/g, ' ').trim();
  return { error: words.slice(0, 1000), fix: '' };
}

try {
  console.log(JSON.stringify(await (process.argv[2] === 'pictures' ? pictures() : browser())));
} catch (err) {
  console.log(JSON.stringify({ ...told(err), missing: err.missing === true }));
  process.exitCode = 1;
}
