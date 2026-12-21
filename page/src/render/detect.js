// What Spiffa finds in a profile module: one table of exports found by name, calling nothing, and the
// behaviour probes that confirm a name where it could lie, run once the first panel exists. A missing hook is Spiffa's
// own default or a greyed control with words, never an error. Every recorded build has a fixture in tests/profiles/
// that detect.test.mjs loads; a new hook goes in the same table, with its words.
import { REVISION } from "three/webgpu";

// The words of every fallback and greyed control (render-profiles.md lists them for users).
export const WORDS = {
  notLoaded: (message) => `This profile could not be loaded: ${message}`,
  unusable: "No createRenderer, renderer or render export in this module",
  oneRenderer: "This profile hands over one renderer: one panel",
  revision: (theirs) => `Spiffa has three r${REVISION}; this profile uses r${theirs}: export its THREE to use it`,
  unknownRevision: `Spiffa has three r${REVISION} and cannot tell which three this profile uses: export its THREE to use it`,
  noRenderer: "This profile's createRenderer gave no renderer: Spiffa draws in Three.js",
  failed: "This profile failed to start: Spiffa draws in Three.js",
  draw: "This look could not draw Spiffa's model",
  clipping: "This look ignores clipping: the section shows clay",
  caps: "Caps close the cut of a closed mesh: an open mesh shows its inside in the cap colour",
  frame: "Captures from this look are not graded: Spiffa uses the plain render",
  capture: "This profile's captures come back at another size: Spiffa reads the picture back itself",
  ortho: "Orthographic: the look's post pass is off",
  lod: "This profile does not choose LODs",
  lights: "The model's glTF lights are left out: export the profile's THREE to use them",
  postNotInCaptures: "post pass not in captures",
  pictures: "This look hands back finished pictures: switch to Three.js",
  threeNoStand: "Spiffa's Three.js draws no stand: choose a look that draws one",
  noStand: (title) => `This build of ${title} draws no stand: build a newer one`,
  noisy: "This look changes too much from picture to picture for Spiffa to check it: Spiffa keeps the look",
  canvas: "This browser does not let Spiffa read the look's canvas: captures use the plain render",
};

// A renderer by three's own flags, never instanceof (two copies of three are the normal case), or by its shape.
function isRenderer(r) {
  if (!r || typeof r !== "object") return false;
  return r.isWebGPURenderer === true || r.isWebGLRenderer === true || hasRendererShape(r);
}
export const hasRendererShape = (r) => !!r && typeof r.render === "function" && typeof r.setSize === "function" && !!r.domElement;

const fn = (v) => (typeof v === "function" ? v : null);
const object = (v) => (v && typeof v === "object" ? v : null);
const namespace = (v) => (v?.REVISION && v?.Scene ? v : null);
// a list of names, or a function that answers one
const nameList = (v) => (typeof v === "function" || (Array.isArray(v) && v.every((name) => typeof name === "string")) ? v : null);

// [key, the export names Spiffa looks for, in order (its defaults: the owner's export map renames them), the check]
export const HOOKS = [
  ["factory", ["createRenderer"], fn],
  ["instance", ["renderer"], (v) => (isRenderer(v) ? v : null)],
  ["pixels", ["render"], fn],
  ["three", ["THREE", "three"], namespace],
  ["stage", ["setupScene"], fn],
  ["frame", ["renderFrame"], fn],
  ["materials", ["prepareModel"], fn],
  ["settings", ["settings"], object],
  ["schema", ["settingsSchema"], object],
  ["pose", ["poseModel"], fn],
  ["ruled", ["ruledMorphs"], nameList],
  ["stand", ["createStand"], fn],
  ["lod", ["pickLod"], fn],
  ["capture", ["capture"], fn],
  ["meta", ["meta"], object],
];

// detect(mod, names) answers {usable, why?, found}: found holds each key of HOOKS (null when missing) and `revision`,
// the three the module uses (its THREE's REVISION, else its own REVISION export, else null). names is the owner's
// export map, Spiffa's name → the module's; `default` is reachable only through it.
export function detect(mod, names = {}) {
  const exported = (name) => {
    const theirs = names[name] ?? name;
    return theirs === "default" && names[name] !== "default" ? undefined : mod[theirs];
  };
  const found = {};
  for (const [key, candidates, check] of HOOKS) {
    found[key] = null;
    for (const name of candidates) {
      found[key] = check(exported(name)) ?? null;
      if (found[key]) break;
    }
  }
  found.revision = found.three?.REVISION ?? (typeof mod.REVISION === "string" ? mod.REVISION : null);
  if (!found.factory && !found.instance && !found.pixels) return { usable: false, why: WORDS.unusable, found };
  return { usable: true, found };
}

// planFor(profile) answers how a profile opened by openProfile (panel.js) draws: in its own three (rehomed), with
// Spiffa's r187 objects as they are, or not at all (Three.js, with words): {drawsIn, found?, module?, T?, rehomed?,
// words}. T is the profile's three when rehomed, else Spiffa's. On both backends rehoming draws exactly
// as the profile's own three, across revisions, and Spiffa's r187 objects other than lights draw exactly in another
// r187 copy's renderer (docs/notes/measurements.md, *Two copies of three, and rehoming*).
export function planFor(profile) {
  const found = profile?.found;
  if (!found) return { drawsIn: "three", words: profile?.why ? [profile.why] : [] };
  if (found.three) return { drawsIn: "profile", found, module: profile.module, T: found.three, rehomed: true, words: [] };
  if (found.revision === null) return { drawsIn: "three", words: [WORDS.unknownRevision] };
  if (found.revision !== REVISION) return { drawsIn: "three", words: [WORDS.revision(found.revision)] };
  return { drawsIn: "profile", found, module: profile.module, rehomed: false, words: [] };
}

// ---- The behaviour probes

// the size the draw and capture probes draw at
export const PROBE_SIZE = { width: 64, height: 64 };
const skip = (words) => ({ ok: null, words });

// a probe's answer: {ok, words, error?}. check answers true (passes), false (fails, with words), null (cannot tell) or
// the words of why it cannot tell (WORDS.noisy). A check that throws fails with its words and keeps the error, also
// warned in the console: the probes run Spiffa's own code too (a section, a readback), and a bug there must not pass for
// the profile's failure.
async function probe(name, check, words) {
  try {
    const passed = await check();
    if (passed === null || typeof passed === "string") return skip(passed);
    return passed ? { ok: true, words: null } : { ok: false, words };
  } catch (e) {
    const error = e?.message ?? String(e);
    console.warn(`Spiffa's ${name} probe threw: ${error}`);
    return { ok: false, words, error };
  }
}

// The look's noise floor, one rule for the draw, clipping and frame probes. A look whose picture changes on every draw
// (film grain seeded from a count of its pictures, as a film-look post pass seeds it, or anything driven by time) differs
// from itself between two readings: its grain alone would pass the draw probe, count as the model in the clipping
// probe and fail the frame probe. So each reads one state twice before it judges, and the noise floor is the largest
// difference between the two in any channel, anywhere in the picture (0 for a look that draws the same picture twice,
// which the probes judge as they always have). A channel then counts only by what it differs beyond NOISE_MARGIN times
// the floor (half the floor again: a fresh pair of readings may vary a little more than the pair that measured it).
// Above NOISY (a quarter of a channel's range) a difference would need more than 96 levels to count, too much to see a
// model, a cut or a frame that is not graded, so the probe cannot tell: ok null, with WORDS.noisy, never a fail nor a
// pass, and the panel keeps the look.
const NOISE_MARGIN = 1.5;
const NOISY = 64;

// how far channel k of two RGBA readings differs beyond the noise floor's margin
const beyond = (a, b, k, floor) => Math.max(0, Math.abs(a[k] - b[k]) - NOISE_MARGIN * floor);

// how far two RGBA readings are apart beyond the noise floor's margin: the largest difference in any channel. With a
// floor of 0, the noise floor between two readings of one state.
function maxDifference(a, b, floor = 0) {
  if (!a || !b || a.length !== b.length) return Infinity;
  let max = 0;
  for (let k = 0; k < a.length; k++) max = Math.max(max, beyond(a, b, k, floor));
  return max;
}

// Under a floor the draw probe judges what is left once a change of the whole picture is taken out. A look may change
// all of its picture from one picture to the next as well as its grain: a film look's exposure flicker makes every
// pixel a little brighter or darker, by the same amount, in proportion to its brightness, or along its tone curve. That
// moves every pixel and every block's mean (below) at once, so it would count as the model whenever the frame with the
// models happens to flicker further from the frame without them than the two frames without them flicker from each
// other. So the probe fits the change between two readings, in each channel, as a gentle curve in brightness (a bend, a
// gain and an offset: pictureChange) through the blocks' means in the two frames without the models, from blocks more
// than GATE times what grain leaves in the noisiest block's mean apart in brightness (nearer ones would give the
// grain's slope; on a backdrop of one colour there are none, and the offset alone takes the change). Medians, so a
// model over a small part of the picture moves the curve little; one over about half the blocks or more (a boxy model
// framed to fill the panel), or over a band of brightness, moves them, and what is left of it is shared between its
// blocks and the backdrop's (the blocks' spread, below, still shows it). What the probe then expects of each pixel is
// clipped at black and white, as the picture is. A model changes a part of the picture, not a curve through all of it,
// so what it changes is left; a model that fills the whole picture in one flat colour cannot be told from such a
// change, nor can one that covers exactly the blocks of one of two brightnesses (a curve through two brightnesses fits
// any change of them). Where no block shows how the change bends (highlights brighter than nearly all of the picture)
// some of it is left behind: render-profiles.md says when that can pass. A look that draws the same picture twice (a
// floor of 0) has nothing to take out and is judged as it always was.
//
// It looks at local means too. A model only a little brighter or darker than what lies behind it (a dark model in a
// night mood under grain, say) can differ from the frame without it by less than the floor's margin at every pixel,
// though the look draws it. Over a block of BLOCK × BLOCK pixels grain mostly cancels (independent grain about BLOCK
// times) and the model does not. So each block's mean in the frame with the models is compared, in each channel, with
// its mean in the two frames without them, beyond NOISE_MARGIN times a block floor of its own from those two frames:
// the larger of their largest difference in any block's mean (what the change of the whole picture leaves of it), and
// BLOCK_SPREAD times what independent grain leaves in a block's mean (the noisiest block's spread of the difference
// between the two frames about its own mean, over the square root of its pixels). The largest difference of 64 block
// means alone is a loose measure: two frames of grain agree in their block means by chance often enough that it passed
// about one in 170 grain looks that draw no models, and one in six whose grain lies in one corner. The spread holds it
// up.
//
// And it looks at the blocks' spread. A faint model over a large part of the picture moves the medians the change is
// fitted with, so what is left of it is shared between its blocks and the backdrop's, each under the block floor: a
// model 12 levels bright over half the blocks leaves about 6 either way. But grain spreads what is left of the blocks'
// means only by the grain, while the model splits them into two groups about its difference apart. So the probe also
// passes when the spread of what is left of the blocks' means (their standard deviation, in some channel) is beyond
// NOISE_MARGIN times a spread floor: the larger of that spread between the two frames without the models, in any
// channel, and the block floor over BLOCK_SPREAD (at least what grain leaves in the noisiest block's mean, which grain
// spread over only a few blocks, in one corner, cannot reach). render-profiles.md gives what it sees under a floor.
const BLOCK = 8;
const BLOCK_SPREAD = 3;
const GATE = 4;

// the k-th smallest of some numbers, moved to k with the smaller ones before it (Hoare's selection: a probe takes the
// median of some 40,000 numbers per channel, where a sort would cost several times as long)
function select(values, k) {
  let [low, high] = [0, values.length - 1];
  while (low < high) {
    const pivot = values[(low + high) >> 1];
    let [i, j] = [low, high];
    while (i <= j) {
      while (values[i] < pivot) i++;
      while (values[j] > pivot) j--;
      if (i <= j) {
        const swapped = values[i];
        values[i++] = values[j];
        values[j--] = swapped;
      }
    }
    if (k <= j) high = j;
    else if (k >= i) low = i;
    else break;
  }
  return values[k];
}

// the median of some numbers, reordering them
function median(values) {
  const middle = values.length >> 1;
  const upper = select(values, middle);
  if (values.length % 2) return upper;
  let lower = -Infinity;
  for (let i = 0; i < middle; i++) lower = Math.max(lower, values[i]);
  return (lower + upper) / 2;
}

// the change of the whole picture in one channel, through the blocks' means: y[j] against x[j], each block's mean in
// the two frames without the models, as a bend and a straight line in brightness. Only three blocks each more than gate
// brighter than the one before give the bend (their second divided difference), and only two more than gate apart the
// gain; each is their median. The bend is held level beyond the blocks' brightness, where nothing shows it. It answers
// the change at a brightness.
function pictureChange(x, y, gate) {
  const order = [...x.keys()].sort((i, j) => x[i] - x[j]);
  const bends = [];
  for (let a = 0; a < order.length; a++) {
    for (let b = a + 1; b < order.length; b++) {
      const [i, j] = [order[a], order[b]];
      if (x[j] - x[i] <= gate) continue;
      const left = (y[j] - y[i]) / (x[j] - x[i]);
      for (let c = b + 1; c < order.length; c++) {
        const k = order[c];
        if (x[k] - x[j] > gate) bends.push(((y[k] - y[j]) / (x[k] - x[j]) - left) / (x[k] - x[i]));
      }
    }
  }
  const bend = bends.length ? median(Float64Array.from(bends)) : 0;
  const middle = median(Float64Array.from(x));
  const [low, high] = [x[order[0]], x[order[order.length - 1]]];
  const curve = (brightness) => bend * (Math.min(high, Math.max(low, brightness)) - middle) ** 2;
  const rest = x.map((v, j) => y[j] - curve(v));
  const slopes = [];
  for (let i = 0; i < x.length; i++) {
    for (let j = i + 1; j < x.length; j++) {
      if (Math.abs(x[j] - x[i]) > gate) slopes.push((rest[j] - rest[i]) / (x[j] - x[i]));
    }
  }
  const gain = slopes.length ? median(Float64Array.from(slopes)) : 0;
  const offset = median(Float64Array.from(rest, (v, j) => v - gain * x[j]));
  return (brightness) => curve(brightness) + gain * brightness + offset;
}

// a channel as a reading holds it: the picture clips at black and white, and so does what the probe expects of it (a
// highlight at 250 that a flicker brightens stays at 255)
const clip = (v) => Math.min(255, Math.max(0, v));

// the standard deviation of some numbers
function deviation(values) {
  const mean = values.reduce((sum, v) => sum + v, 0) / values.length;
  return Math.sqrt(values.reduce((sum, v) => sum + (v - mean) ** 2, 0) / values.length);
}

// whether whole shows the models above a floor: with the change of the whole picture against the two readings without
// the models (empty and again) taken out, some pixel differs from empty, in some channel, beyond the noise floor's
// margin of what is left between again and empty, some block's mean differs from that of the two beyond the margin of
// their block floor, or the blocks' means are spread beyond the margin of their spread floor
function drawnAbove(whole, empty, again) {
  const { width } = PROBE_SIZE;
  const columns = Math.ceil(width / BLOCK);
  const blocks = columns * Math.ceil(whole.length / 4 / width / BLOCK);
  const blockOf = (p) => Math.floor(Math.floor(p / width) / BLOCK) * columns + Math.floor((p % width) / BLOCK);
  // per block: its pixels, and per channel the sums of the two empties' mean, of whole against it, of again - empty,
  // and of its squares
  const pixels = new Float64Array(blocks);
  const level = new Float64Array(blocks * 4);
  const shift = new Float64Array(blocks * 4);
  const noise = new Float64Array(blocks * 4);
  const squares = new Float64Array(blocks * 4);
  for (let i = 0; i < whole.length; i += 4) {
    const block = blockOf(i / 4);
    pixels[block]++;
    for (let k = 0; k < 4; k++) {
      const mean = (empty[i + k] + again[i + k]) / 2;
      const d = again[i + k] - empty[i + k];
      level[block * 4 + k] += mean;
      shift[block * 4 + k] += whole[i + k] - mean;
      noise[block * 4 + k] += d;
      squares[block * 4 + k] += d * d;
    }
  }
  const used = [...pixels.keys()].filter((b) => pixels[b]);
  // per channel, the change of the whole picture: of whole against the empties' mean, and of again against empty; and
  // per block and channel, what grain leaves in its mean: its spread of again - empty about its own mean (grain,
  // whatever the change of the whole picture), over the square root of its pixels
  const changes = [];
  const grain = new Float64Array(blocks * 4);
  for (let k = 0; k < 4; k++) {
    const mean = (sums) => used.map((b) => sums[b * 4 + k] / pixels[b]);
    const [x, s, d] = [mean(level), mean(shift), mean(noise)];
    let noisiest = 0;
    used.forEach((b, j) => {
      grain[b * 4 + k] = Math.sqrt(Math.max(0, squares[b * 4 + k] / pixels[b] - d[j] ** 2) / pixels[b]);
      noisiest = Math.max(noisiest, grain[b * 4 + k]);
    });
    changes.push({ shift: pictureChange(x, s, GATE * noisiest), noise: pictureChange(x, d, GATE * noisiest) });
  }
  // what is left of each pixel once the change is taken out: whole against the empties' mean (for its block), whole
  // against empty, and again against empty (whole - empty is its shift against the empties' mean and half of
  // again - empty)
  const leftOfWhole = new Float64Array(blocks * 4);
  const leftOfAgain = new Float64Array(blocks * 4);
  let floor = 0;
  let most = 0;
  for (let i = 0; i < whole.length; i++) {
    const at = blockOf(Math.floor(i / 4)) * 4 + (i % 4);
    const { shift: shifted, noise: noisy } = changes[i % 4];
    const mean = (empty[i] + again[i]) / 2;
    const ofAgain = again[i] - clip(empty[i] + noisy(mean));
    leftOfWhole[at] += whole[i] - clip(mean + shifted(mean));
    leftOfAgain[at] += ofAgain;
    floor = Math.max(floor, Math.abs(ofAgain));
    most = Math.max(most, Math.abs(whole[i] - clip(empty[i] + shifted(mean) + noisy(mean) / 2)));
  }
  // per channel, what is left of each block's mean: of whole, and of again; the largest of each, and their spreads
  let blockFloor = 0;
  let largest = 0;
  let spreadFloor = 0;
  let spread = 0;
  for (let k = 0; k < 4; k++) {
    const ofWhole = used.map((b) => leftOfWhole[b * 4 + k] / pixels[b]);
    const ofAgain = used.map((b) => leftOfAgain[b * 4 + k] / pixels[b]);
    used.forEach((b, j) => {
      blockFloor = Math.max(blockFloor, Math.abs(ofAgain[j]), BLOCK_SPREAD * grain[b * 4 + k]);
      largest = Math.max(largest, Math.abs(ofWhole[j]));
    });
    spreadFloor = Math.max(spreadFloor, deviation(ofAgain));
    spread = Math.max(spread, deviation(ofWhole));
  }
  spreadFloor = Math.max(spreadFloor, blockFloor / BLOCK_SPREAD);
  return most > NOISE_MARGIN * floor || largest > NOISE_MARGIN * blockFloor || spread > NOISE_MARGIN * spreadFloor;
}

// whether RGBA bytes are all one colour
export const blank = (pixels) => pixels.every((v, i) => v === pixels[i % 4]);

// The clipping probe's readings are the look at PROBE_SIZE without the models (empty), with them (whole), and with them
// cut by a plane through the camera and the models' middle, upright on the picture (cut): every point on the ray of a
// pixel on its cut side is cut away, whatever the model's shape, so there the cut must show what empty shows, and on
// the other side what whole shows. A pixel shows the model where whole is more than MODEL_DISTANCE from empty, and the
// cut shows the frame it is nearer to (each summed over RGBA, each channel beyond the noise floor's margin: grain is not
// the model, and leaves a pixel where it was); a pixel the cut leaves as near to both (within the noise of both, say)
// counts for neither. The probe passes when CUT_SHARE of the model's pixels on each side do as they must (a side kept
// with none of them counts as kept). Pixels within CUT_EDGE of the line are left out: antialiasing blends both sides
// there. With no model pixel outside that band (a thin model seen edge-on, a model the look draws within MODEL_DISTANCE
// of its background) the probe cannot tell: ok null, and the panel probes again on its next model or section.
const MODEL_DISTANCE = 8;
const CUT_SHARE = 0.9;
const CUT_EDGE = 1.5;
const distance = (a, b, i, floor = 0) => beyond(a, b, i, floor) + beyond(a, b, i + 1, floor) + beyond(a, b, i + 2, floor) + beyond(a, b, i + 3, floor);

// each pixel of the model, with its signed distance in pixels from the line at x = column (negative: left of it)
function modelPixels(whole, empty, column, floor, each) {
  for (let i = 0; i < whole.length; i += 4) {
    const x = ((i / 4) % PROBE_SIZE.width) + 0.5 - column;
    if (Math.abs(x) >= CUT_EDGE && distance(whole, empty, i, floor) > MODEL_DISTANCE) each(i, x);
  }
}

// cutSide(whole, empty, column, floor): the side the probe cuts away, the one with more of the model: -1 left of the
// column, 1 right of it; floor is the look's noise floor (0: none)
export function cutSide(whole, empty, column, floor = 0) {
  let balance = 0;
  modelPixels(whole, empty, column, floor, (i, x) => (balance += Math.sign(x)));
  return balance > 0 ? 1 : -1;
}

// cutShares({whole, empty, cut}, column, side, floor): of the model's pixels on the side cut away, the share nearer to
// empty (cleared), and on the other side the share nearer to whole (kept); null for a side with none of the model's
// pixels that the cut leaves nearer to one frame. floor is the look's noise floor (0: none).
export function cutShares({ whole, empty, cut }, column, side, floor = 0) {
  const counts = { cut: 0, cleared: 0, other: 0, kept: 0 };
  modelPixels(whole, empty, column, floor, (i, x) => {
    const toEmpty = distance(cut, empty, i, floor);
    const toWhole = distance(cut, whole, i, floor);
    if (toEmpty === toWhole) return;
    if (Math.sign(x) === side) {
      counts.cut++;
      if (toEmpty < toWhole) counts.cleared++;
    } else {
      counts.other++;
      if (toWhole < toEmpty) counts.kept++;
    }
  });
  return { cleared: counts.cut ? counts.cleared / counts.cut : null, kept: counts.other ? counts.kept / counts.other : null };
}

// runProbes(found, ctx) answers {renderer, draw, clipping, capture, frame}, each {ok, words, error?}: ok is null where
// the probe does not apply, or cannot tell (clipping on a model it cannot measure; draw, clipping and frame on a look
// above the noise floor's limit, with WORDS.noisy). ctx is what the panel offers them:
//   renderer                the renderer the panel got from the profile (null for the pixels-only form)
//   look(withModels, frame) one frame of the look at PROBE_SIZE, read back (D), with or without the models; frame is
//                           the frame probe's answer: the look's renderFrame draws into the output target unless that
//                           probe failed, when it draws on the canvas, as the panel shows it, read in the task it was
//                           called in (the plain render when it waits for a later task, or where the browser lets
//                           Spiffa read no canvas): a renderFrame that throws, or leaves a canvas Spiffa can read as it
//                           was, still fails the draw probe
//   capture(size)           the profile's capture at size: answers the size it came back at
//   frameReadings()         one frame to the canvas, read in the task that drew it (null when it could not be), and
//                           the same frame through renderFrame into two output targets, for the noise floor:
//                           {canvas, target, again}, RGBA bytes at PROBE_SIZE, the colours multiplied by alpha in all
//   cut                     null where the panel has no way to cut the look, else {column, read(side, frame)}: read is
//                           the look as `look` draws it, with the models cut by a plane through the camera and their
//                           middle, upright on the picture, which meets the picture at x = column (pixels from the
//                           left); side -1 cuts away what is left of it, 1 what is right of it
// The frame probe runs before the draw probe: a look whose renderFrame cannot fill an output target but draws on its
// canvas still draws, and only its captures are not graded. The clipping probe (on the draw probe's readings) and
// the capture probe run after the draw probe, for a renderer the panel borrowed: the pixels-only form always sections
// on clay, and its captures are its pictures.
export async function runProbes(found, ctx) {
  const borrowed = found.factory || found.instance;
  const frame =
    found.frame && ctx.renderer?.isWebGPURenderer
      ? await probe(
          "frame",
          async () => {
            const { canvas, target, again } = await ctx.frameReadings();
            // a frame Spiffa cannot read on the canvas, a canvas that reads blank (the headless shell's WebGPU) and a blank
            // target fail before the noise floor: a blank reading would raise the floor past its limit and hide them
            if (!canvas || blank(canvas) || blank(target) || blank(again)) return false;
            const floor = maxDifference(target, again);
            if (floor > NOISY) return WORDS.noisy;
            return maxDifference(canvas, target, floor) <= 3;
          },
          WORDS.frame,
        )
      : skip(null);
  let readings;
  const draw = await probe(
    "draw",
    async () => {
      readings = await lookReadings(ctx, frame);
      const { whole, empty, again, floor } = readings;
      if (floor > NOISY) return WORDS.noisy;
      // a look that draws the same picture twice is judged as it always was
      return floor === 0 ? maxDifference(whole, empty) > 0 : drawnAbove(whole, empty, again);
    },
    WORDS.draw,
  );
  return {
    renderer: borrowed ? (hasRendererShape(ctx.renderer) ? { ok: true, words: null } : { ok: false, words: WORDS.noRenderer }) : skip(null),
    draw,
    // a draw probe that cannot tell for the noise leaves the clipping probe nothing to tell either: it says so
    clipping: borrowed && draw.ok !== false ? await clippingProbe(ctx, frame, readings) : skip(null),
    capture:
      borrowed && found.capture
        ? await probe(
            "capture",
            async () => {
              const got = await ctx.capture(PROBE_SIZE);
              return got?.width === PROBE_SIZE.width && got?.height === PROBE_SIZE.height;
            },
            WORDS.capture,
          )
        : skip(null),
    frame,
  };
}

// the draw and clipping probes' readings of the look at PROBE_SIZE: with the models (whole), without them (empty), a
// second reading without them (again), and the noise floor between empty and again
async function lookReadings(ctx, frame) {
  const whole = await ctx.look(true, frame);
  const empty = await ctx.look(false, frame);
  const again = await ctx.look(false, frame);
  return { whole, empty, again, floor: maxDifference(empty, again) };
}

// clippingProbe(ctx, frame, readings?) is the clipping probe alone (ctx and frame as runProbes has them), on the draw
// probe's readings {whole, empty, floor}, or on new ones: a panel whose probe could not tell probes again so.
export async function clippingProbe(ctx, frame, readings) {
  if (!ctx.cut) return { ok: false, words: WORDS.clipping };
  return probe(
    "clipping",
    async () => {
      const { whole, empty, floor } = readings ?? (await lookReadings(ctx, frame));
      if (floor > NOISY) return WORDS.noisy;
      const { column } = ctx.cut;
      const side = cutSide(whole, empty, column, floor);
      const { cleared, kept } = cutShares({ whole, empty, cut: await ctx.cut.read(side, frame) }, column, side, floor);
      if (cleared === null) return null;
      return cleared >= CUT_SHARE && (kept ?? 1) >= CUT_SHARE;
    },
    WORDS.clipping,
  );
}

// the hooks Spiffa has its own in place of, when a module lacks them: its own renderer, three, neutral light, plain render,
// the glTF's materials, clips as authored and readback; any other hook missing turns its feature off
const SPIFFA_HAS = ["factory", "three", "stage", "frame", "materials", "pose", "capture"];

// hookStates(found, {drawsIn, probes}) → {<hook>: 'profile' | 'spiffa' | 'off'} for every row of HOOKS: the module's
// hook, Spiffa's own in its place, or the feature off (spiffaViewer.info(); docs/automation.md). A panel that draws in
// Three.js uses none of the module's; a capture its probe failed is Spiffa's readback.
export function hookStates(found, { drawsIn, probes = {} } = {}) {
  const own = drawsIn === "three" ? {} : (found ?? {});
  const used = (key) => Boolean(own[key]) && !(key === "capture" && probes.capture?.ok === false);
  return Object.fromEntries(HOOKS.map(([key]) => [key, used(key) ? "profile" : SPIFFA_HAS.includes(key) ? "spiffa" : "off"]));
}

// ---- The table in words, for the profile popover: one line per row, from what was found and what the probes said

// describe(found, {probes, drawsIn, rehomed, revision, cuts, canvasShows}) → [{key, words}]. cuts is how the panel cuts
// the look (null: it cannot, and a section draws on clay); canvasShows is false where the frame probe found that this
// browser lets Spiffa read no canvas of the look, which adds a last row, `canvas`, that the popover shows muted.
export function describe(found, { probes = {}, drawsIn, rehomed, revision, cuts, canvasShows } = {}) {
  if (!found || drawsIn === "three") return [{ key: "renderer", words: "Renderer: Spiffa's Three.js" }];
  const from = (hook, yes, no) => (found[hook] ? yes : no);
  // a pixels-only module's picture is its look, post pass and all
  const pictures = !found.factory && !found.instance;
  const graded = found.frame && probes.frame?.ok !== false;
  return [
    {
      key: "renderer",
      words: found.factory ? "Renderer: the profile's (createRenderer)" : found.instance ? "Renderer: the profile's one renderer" : "Renderer: the profile's pictures (render)",
    },
    {
      key: "three",
      words: rehomed ? `Models: rehomed into the profile's three r${revision}` : `Models: Spiffa's three r${REVISION}, as they are`,
    },
    { key: "stage", words: from("stage", "Stage: from the profile", "Stage: Spiffa's neutral light") },
    { key: "frame", words: pictures ? "Frame: the profile's pictures (render)" : from("frame", "Frame: from the profile", "Frame: the plain render") },
    { key: "materials", words: from("materials", "Materials: from the profile", "Materials: the glTF's own") },
    { key: "settings", words: from("settings", "Settings: from the profile", "Settings: none") },
    { key: "pose", words: from("pose", "Pose: the profile's rules on top of clips", "Pose: clips as authored") },
    { key: "lod", words: from("lod", "As in the game: from the profile", `As in the game: not offered (${WORDS.lod})`) },
    // the kit's layers go into the look's own render call, which a pixels-only module keeps to itself
    { key: "layers", words: pictures ? `Ghost and wireframe over the look: off (${WORDS.pictures})` : "Ghost and wireframe over the look: in the look's own frame" },
    // as the panel draws a section (draw.js onClay): on clay, on Spiffa's own renderer, where the panel has no way to cut
    // the look or the clipping probe failed; in the look where it passed, has not run, or could not measure the model;
    // and in the look unchecked where the look's own noise left the probe unable to tell
    {
      key: "section",
      words:
        pictures || !cuts || probes.clipping?.ok === false
          ? "Sections: drawn on clay"
          : probes.clipping?.ok === null && probes.clipping.words === WORDS.noisy
            ? "Sections: in the look (not checked: the look's picture changes on its own)"
            : "Sections: in the look",
    },
    // the pixels-only form's captures are its pictures: readback never calls a capture export of it
    {
      key: "capture",
      words: pictures
        ? "Capture: the profile's pictures (render)"
        : found.capture && probes.capture?.ok !== false
          ? "Capture: from the profile"
          : `Capture: Spiffa's readback${graded ? "" : `, ${WORDS.postNotInCaptures}`}`,
    },
    ...(canvasShows === false ? [{ key: "canvas", words: WORDS.canvas }] : []),
  ];
}
