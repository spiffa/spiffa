# Bring your own renderer

A render profile is **your own renderer**: a copy of the one your game draws with, kept on the tools side, outside the
game. Spiffa looks at the module you hand it, finds out what it offers, and fills in the rest itself. You never reshape
your renderer for Spiffa, and nothing Spiffa-specific goes into your game. There is no interface version and no list of
capabilities to declare.

Without a profile, Spiffa draws with its own Three.js (the last section).

This file is the contract between Spiffa and a profile; how a project registers one, how Spiffa builds it and how a
version records its build are in [docs/profiles.md](../../docs/profiles.md).

## The least you hand over

A prebuilt ES module, `mine.js`:

```js
import * as THREE from 'three/webgpu';
export { THREE };
export async function createRenderer(canvas) {
  const r = new THREE.WebGPURenderer({ canvas, antialias: true });
  r.toneMapping = THREE.ACESFilmicToneMapping;
  await r.init();
  return r;
}
```

That is already your game's renderer: its tone mapping, colour space, shadows, pixel ratio and any patches you made
to it. Spiffa loads your model, puts it into your three (rehoming, below), lights it with its neutral light and draws it
through your renderer. Everything else is optional.

A project gives its profiles in its `spiffa.json`, committed at its main checkout's HEAD (Spiffa's
[docs/projects.md](../../docs/projects.md)):

```json
{
  "profiles": {
    "mine": { "title": "As in the game", "form": "folder", "path": "~/mygame/look", "entry": "look-render.js",
              "out": "dist", "build": ["npm", "run", "build", "--", "--copy", "{copy}"], "args": { "copy": "main" },
              "names": { "setupScene": "buildStage" }, "ui": "spiffa-ui.json", "defaultFor": ["char-*"] }
  }
}
```

A changed `spiffa.json` is a request the owner allows in Spiffa's Requests view, locally or on a paired device, as the
module runs in the owner's page and the build command on the local machine; the request names each profile that is new,
whose command changed or whose folder moved. Allowing it makes the profiles the project's, and queues a first build of
each folder Spiffa builds that has none; a prebuilt module (`form` `file`, or a folder with no `build`) that has none
gets its files as they are then (a folder's `out`, else the folder) as its build, in the same write. Later the owner
records a new build of it with `spiffa profile record mine --dir DIR --entry look-render.js`, run in the project's
checkout. A profile the file no longer gives is retired: it is no longer offered, and the versions pinned to its builds
keep them. A folder Spiffa builds that the owner allowed is trusted: later builds of this folder are used without
asking, whatever it holds by then, and agents may ask for them (`spiffa profile build`).

## What Spiffa looks for

Spiffa finds everything **by export name**, and calls nothing to find out: a factory makes a GPU device when it is
called, and a frame function called with the wrong thing does the wrong thing. One table in `src/render/detect.js`
holds every name. A missing hook means Spiffa's own default, or a control greyed with a sentence saying why; it is never
an error.

| Key | Export | Found when it is | Missing → |
|---|---|---|---|
| factory | `createRenderer` | a function | the next drawing export |
| instance | `renderer` | a renderer: `isWebGPURenderer` or `isWebGLRenderer`, or failing those `render`, `setSize` and `domElement` | the next drawing export |
| pixels | `render` | a function | unusable: "No createRenderer, renderer or render export in this module" |
| three | `THREE`, else `three` | a namespace with `REVISION` and `Scene` | your renderer gets Spiffa's r187 objects as they are (r187 only) |
| stage | `setupScene` | a function | Spiffa's neutral light |
| frame | `renderFrame` | a function | `renderer.render(scene, camera)` |
| materials | `prepareModel` | a function | the glTF's own materials |
| settings | `settings` | an object | no Settings popover |
| schema | `settingsSchema` | an object (plain JSON Schema) | the popover is drawn from the defaults' types |
| pose | `poseModel` | a function | clips play as authored; there are only manual shapes |
| ruled | `ruledMorphs` | a list of morph names, or a function `(root) → names` | every shape is listed under "Other shapes", with its note |
| stand | `createStand` | a function | Stand is greyed: "This build of `<title>` draws no stand: build a newer one" |
| lod | `pickLod` | a function | "As in the game" is greyed: "This profile does not choose LODs" |
| capture | `capture` | a function | Spiffa's own readback |
| meta | `meta` | an object `{title?, source?}` | the registration's title |

The drawing export is the first of `createRenderer`, `renderer` and `render` that is there. A `default` export is used
only when the owner's export map names it (below). Spiffa learns your three's revision from your `THREE.REVISION`, else
from a `REVISION` export of your module.

Renderers are recognised by three's own `isX` flags, never by `instanceof`: two copies of three on one page, yours and
Spiffa's, are the normal case. three warns "Multiple instances of Three.js being imported"; that is expected.

## Each hook: its signature and when Spiffa calls it

A hook may be sync or async. Where Spiffa reads what `renderFrame` drew on the canvas (the frame probe, the draw probe
once the frame probe failed, and captures through a classic `WebGLRenderer`), it reads it as soon as the hook returns,
or as soon as its promise settles, in the task Spiffa called it in (`drawImage` into an `OffscreenCanvas`): the browser
may show and clear a canvas once that task ends. An async `renderFrame` may await promises that are already settled;
one that waits for a later task (a timer, the GPU, an event) before it settles is not graded, and Spiffa reads it with
the plain render (its captures, and the draw probe in its place).

That read in the drawing task gives the real picture in every real browser checked (2026-12-09, three r187's
`WebGPURenderer`): on WebGPU in Safari 27.2 and the other WebKit browsers on iPhone and Mac (Chrome for iOS 158,
Brave), in Chrome 158 on macOS, Windows and Android, and in Firefox 162 on macOS and 161 on Windows; and on WebGL2 in
all of them. A read in a later task is not reliable (Chrome's WebGPU canvas and every browser's WebGL2 canvas read
blank there), so Spiffa never reads later. The one place a WebGPU canvas reads blank, even in its own task, is the
headless shell's SwiftShader WebGPU, which Spiffa's own tests run in: there Spiffa cannot see your frame on the canvas, the
frame probe fails (captures use the plain render, with its words; the profile popover says why in a muted line, "This
browser does not let Spiffa read the look's canvas: captures use the plain render"), and the draw probe reads the plain
render in place of the frame: a `renderFrame` that throws still fails it, but one that draws nothing on the canvas is
not caught. A
browser not on this list is checked the same way: a box drawn by three r187's `WebGPURenderer` on both backends, on a
transparent and an opaque background, read in the drawing task, after an await, in a later task, on the next animation
frame, through `createImageBitmap`, through `toBlob` and from a render target.

On a `WebGPURenderer` Spiffa draws each panel's look (`renderFrame`, the plain render, or `capture`) at most once per
frame of the renderer's own animation loop, which three numbers in `renderer.info.frame`. A panel frame, a probe or a
capture that would draw that panel's look a second time in one frame (two camera moves, the draw probe's readings, a
capture right after a frame) waits for the next animation frame first, so a node that draws once per frame, such as
three's `pass()` as it comes, draws its scene anew each time: you need not change its update type. Each panel counts
its own draws: the panels one renderer draws scissored all draw in the same frame. The frame probe is the one
exception: it draws its frame into two output targets in the same animation frame as its frame on the canvas, so a look
that changes with three's `time` (such as three's `film()` grain) shows one moment in all three, and a pass drawn once
per frame shows the same scene in all. While the page is hidden the browser runs no animation frames, and such a draw
waits until it shows again.

- **`createRenderer(canvas, {backend, quality, purpose})`** → a renderer, or an object with a `renderer` property
  holding one (such as `{renderer, loss}`). Spiffa calls it once for each renderer it needs (Panels and devices,
  below), with the canvas it should draw on. `backend` is `'auto'` or `'webgl2'`; `quality` is a tier name you may
  ignore; `purpose` is `'view'`, or `'capture'` on capture pages (`spiffa capture`, `spiffa profile check`). You may honour
  the options only once per module load: panels of one build then share them.
- **`renderer`**: one renderer, already made, on a canvas of its own. Spiffa puts its `domElement` where the first panel
  is. Further panels draw on Spiffa's own renderer: "This profile hands over one renderer: one panel".
- **`render(scene, camera, size)`** → a canvas, an `OffscreenCanvas` or an `ImageBitmap` (the pixels-only form). Spiffa
  calls it for each frame, each capture and each probe; `size` is `{width, height, pixelRatio}`, the panel's drawing
  size, the capture's or the probes' 64 × 64, and Spiffa sets the camera's aspect for it first. Spiffa draws the picture
  into the panel scaled to fit; a capture whose picture has another size is scaled, and records the size it really
  got. A function that ignores `size` still works. Spiffa closes an `ImageBitmap` once it has drawn it, so hand over a
  new one each time. The picture is your look, post pass and all: it is the form's frame and its captures (a `capture`
  export is never called), and they never say "post pass not in captures". What `render` must do:
  - draw `scene` as Spiffa hands it over, with the models where Spiffa's scene places them (position, yaw, scale): pins,
    labels and hits are drawn from Spiffa's camera, so a model drawn elsewhere does not line up with them;
  - draw through `camera`, the panel's own: an `OrthographicCamera` in orthographic views (check
    `camera.isOrthographicCamera`), which this form gets as it is, with no words;
  - honour the `visible` of the Group `spiffa-models` that holds the models, and any size: the draw probe draws 64 × 64
    pictures with that Group hidden (two, for your look's noise floor) and one with it shown, and fails when they are
    the same beyond that noise;
  - draw anew on each call: a pass in your own renderer that updates once per frame of its loop shows the scene of its
    last draw to a second call in that frame, and Spiffa cannot see your renderer's frame number;
  - come with a `THREE` or a `REVISION` export, like every form, because Spiffa hands it Spiffa's scene: without either it
    draws in Three.js (below). Spiffa reads the revision from the module alone, never from your folder's lockfile.
- **`setupScene(scene, ctx)`** → `{update?(settings), tick?(dt), dispose?()}`. Called once per panel scene, for every
  form, after the renderer is made. Add your lights, sky, fog, environment and shadows to the scene Spiffa owns. `ctx` is
  `{THREE, renderer, camera, settings, bounds}`; `renderer` is null for the pixels-only form, whose renderer Spiffa
  never sees. `bounds` is `{min, max, center, radius}` in plain numbers and world metres over everything placed,
  updated in place, and Spiffa calls `update(settings)` whenever the placement or a setting changes, so you can fit a
  shadow frustum and a ground to it. `tick(dt)` runs once per frame with the seconds since the last one (0 while Spiffa
  holds the clock); `dispose()` when the panel closes, where you free what you made for that panel (the pixels-only
  form has no other hook that hears of it).
- **`renderFrame(ctx, target?)`**: draws the look (a post pass, several passes). `ctx` is
  `{THREE, renderer, scene, camera, settings, bounds, lod}`. `target` is null for the canvas, or an **output target**: an
  RGBA8 target that must receive the display-ready picture, tone-mapped and in the output colour space, as the canvas
  would show it (three's own way is `renderer.setOutputRenderTarget(target)`). Spiffa calls it with perspective cameras
  only. A `renderFrame` that ignores the target still draws your look in the panel; only its captures are not graded
  (the frame probe). One that throws fails the draw probe, and so does one that leaves the canvas as it was where
  Spiffa can read the canvas: Spiffa draws in Three.js. `ctx.lod` is `{mode: 'level'|'auto'|'game', shown: {[modelId]: key}}`.
  Spiffa sets the `visible` of every level node before each frame and capture, after `poseModel`; a look that switches
  its own nodes by its game's rule does so only while `mode` is `game`.
- **`prepareModel(root, ctx)`**: after Spiffa has loaded a model and rehomed it, before its first frame, and again after
  each settings change. `ctx` adds `files` to the stage's: every file of the version on screen by role, as URLs
  (`model`, `lod:*`, `flow`, `flow:<mesh>`, `parts`, `texture:*` and the rest), whatever "As in the game" says, which
  only chooses the LOD drawn (remotely, a file whose copy is not made yet is left out). Of several files of one
  role, such as a flow map per game size, the one whose `meta.models` names the role of the panel's model is given
  (`spiffa publish --file-meta`), else the role's last. Replace
  materials, change them in place, add a flow map, hide nodes. Each panel has its own instance of each model.
  `ctx.levels` is `[{key, label, file, paths}]` of the model: its levels, nearest first, each with the node paths its
  patterns matched (empty for a level that is a whole file).
- **`settings`** (defaults) and **`settingsSchema`** (plain JSON Schema): Spiffa draws the Settings popover from them. A
  change goes to the stage's `update(settings)`, then to `prepareModel` again for each model.
- **`poseModel(root, {clip, time, dt, jump})`**: the rules your game adds on top of its clips (such as hand shapes).
  Spiffa poses the model itself first, under every look: its own `AnimationMixer` sets `clip` at `time` from the rest
  pose, then the morph weights the owner chose. Spiffa calls `poseModel` after that, and only under the look's rules
  (the owner's Shapes choice: with manual shapes it is never called). It may overwrite the shapes it rules. `dt` is the
  seconds of animation since the previous pose while Spiffa's clock plays, with `jump: false`. After a scrub, a seek, a
  `setView({t})`, a step while paused, a clip change or a first pose, `dt` is 0 and `jump` is true: settle every state
  your rules blend over time to its target, so the same `{clip, time}` gives the same picture whatever path reached it
  (`spiffa profile check --same` with two lists of poses checks it). The rest pose is Spiffa's (each bone and each morph weight
  as the file loaded them), and `poseModel` is never called for it.
- **`ruledMorphs`**: the morph names your `poseModel` drives, as a list (`['Grip.L', 'Grip.R']`) or a function
  `(root) → names` for a model. Spiffa lists the model's other shapes under "Other shapes" for the owner to set; without
  it every shape is listed, with a note that the look's rules may set it.
- **`createStand(spec, ctx)`** → `{root, info, tick?(dt), dispose?()}`: a stand of trees drawn your way (instanced,
  with your wind), from levels Spiffa hands you. `spec` is `{levels, from, count, seed, height, shadowReach, sway}`:
  `levels` are `[{role, root}]`, nearest first (the version's levels, `role` each level's key), each loaded, rehomed and
  passed through your `prepareModel` by Spiffa, so your own settings decide their materials; `from` holds the distance in
  metres where each level after the first starts; `count` the trees, `seed` your placement's seed, `height` `[min, max]`
  in metres, `shadowReach` in metres, and `sway` whether the wind moves them. `ctx` is `setupScene`'s. Spiffa adds `root`
  to the panel's scene beside the models and outside their `ClippingGroup` (a section never cuts the stand), calls
  `tick(dt)` on its clock, and on a settings change runs `prepareModel` on the levels again and makes a new stand after
  your `dispose()`. `info` is the readout under the canvas: `{trees, levels: [{role, triangles, view, shadow}],
  viewTriangles, shadowTriangles, wind, windNote?}`, where `view` and `shadow` count the trees drawn at each level in
  view and in the shadow pass, and `wind: false` greys Spiffa's Wind switch with your `windNote`. A level may be nodes of
  one file: its `root` holds that file without the other levels' nodes.
- **The sun** is nothing to export: after `setupScene`, and after each `update(settings)`, Spiffa looks in your stage for
  the strongest `DirectionalLight` (by `isDirectionalLight` and `intensity`, apart from the models' own lights), and
  takes the way from its target to it as the sun's direction (`diagnostics().sun`), for the "Sun left" view. A stage
  without one has no sun, and "Sun left" is greyed.
- **`pickLod({roles, distance, fov, viewportHeight, pixelHeight})`** → a role. While a model is placed with "As in the
  game" on. `roles` are the version's level keys (its files' roles when it has no other levels). Every question
  measures one thing, the version's `model` file, whichever level is drawn: its bounding sphere as three's
  `computeBoundingSphere` makes one (the centre of the box round its vertices, the radius out to the farthest vertex),
  in world space, over the model as placed.
  `distance` is from the camera to that sphere's centre, and `pixelHeight` is its diameter's projected height in device
  pixels for every camera; `fov` is null in orthographic views. For the LOD readout Spiffa finds where the choice first
  changes along the view ray: from 1 m it doubles the distance until the choice changes, then halves the last step; it
  looks no further than 1000 m.
- **`capture(ctx, {width, height})`** → `ImageData`, a `Blob`, or RGBA bytes (top row first, sRGB, straight alpha).
  For Screenshots, pin previews, turntables and `spiffa capture`, with perspective cameras only, on a renderer Spiffa
  borrowed (the pixels-only form's captures are its pictures). `ctx` is `renderFrame`'s, with `ctx.lod`.
- **`meta`**: `{title?, source?}`, shown in the profile popover and on the build row.

**Kept out on purpose:** models and loading (Spiffa loads every file itself, its default scene only, and stamps node
paths, so the node-path rule never reaches you), the camera (always Spiffa's; you may read it, and a follow camera may move it in `tick`), hits,
clipping and override views (Spiffa's kit), interface versions, capability lists, build files and environment
variables.

## What Spiffa checks when it draws: the behaviour probes

Where a name could lie, a cheap probe confirms it, once a model with something to draw is placed in a panel (a model
with nothing to bound waits for the next) and the panel's canvas has a size (one placed in a hidden container is probed
once it shows). Each answers `{ok, words, error?}`: a probe that does not apply answers `ok: null`, and one that threw
(yours or Spiffa's own code) fails with its words and keeps the message in `error`, which Spiffa also warns of in the
console (`diagnostics().probes`). Every probe draws through the panel's perspective camera, even while the panel shows
an orthographic view, and goes through `withState`.

The frame probe runs before the draw probe, and its answer chooses the draw probe's path: a look whose `renderFrame`
cannot fill an output target but draws on its canvas is still drawn, and loses only graded captures; one that throws, or
draws nothing on a canvas Spiffa can read, fails the draw probe. The clipping probe and the capture probe run after the
draw probe, for a renderer the panel borrowed (the clipping probe on the draw probe's readings). The probes run once per
panel: a setting changed later (one that makes the look ignore clipping, say) does not run them again. The one exception
is a clipping probe that cannot tell after a draw probe that passed (the table), which runs again on the panel's next
model placed and on its first section. The frame probe also checks that Spiffa can read your canvas at all, in the task
that drew it, by the plain render of the models (see "Each hook" above: the headless shell reads a WebGPU canvas as
transparent black, and there the draw probe reads the plain render in place of a frame it cannot see). The frame probe
reads at 64 × 64, as the draw and clipping probes do: Spiffa sets your canvas to that size for the probe, inside
`withState`, which sets it back after, and its two output targets are that size.

**The noise floor.** A look whose picture changes on every draw (film grain seeded from a count of its pictures, as
a film-look post pass seeds it, or anything driven by time) differs from itself between two readings. So the draw,
clipping and frame probes each read one state twice before they judge: the draw and clipping probes the frame without
the models, the frame probe its frame into two output targets. The noise floor is the largest difference between the
two in any channel, anywhere in the picture. A look that draws the same picture twice has a floor of 0 and is judged as
before the floor came, but for one rule that holds at every floor: in the clipping probe a pixel that the cut leaves
exactly as near to both frames counts for neither side. Each probe then counts a channel only by what it differs beyond
one and a half times the floor (a fresh pair of readings may vary a little more than the pair that measured it). That
holds grain back only as well as one pair of readings measures it: grain that lands differently in a fresh pair (rare
loud specks, grain with long tails) can still count, and a look that draws no models passes the draw probe on such
grain at the rates measured under "What the draw probe sees under a floor", below. Before it measures a floor, the frame
probe fails a frame that Spiffa cannot read from your canvas in the task that drew it, a canvas that reads blank, and an
output target left blank (either of its two): a blank reading would raise the floor past its limit and hide the fault.
Above a floor of 64 levels (a quarter of a channel's range) a difference would have to exceed 96 levels to count, so
the probe cannot tell: `ok: null` with "This look changes too much from picture to picture for Spiffa to check it: Spiffa
keeps the look", never a fail and never a pass. The panel keeps your look, and a section draws in it. A game look measured with its film-look
post pass on has a floor of 33 at 64 × 64 in the draw and clipping probes and passes both above it, and passes the
frame probe; without the floor the clipping probe took 2,733 of its 4,096 pixels for the model, against about 420 for
its character model, and drew its sections on clay.

**A change of the whole picture: the draw probe takes it out.** A look may also change all of its picture from one
picture to the next, as well as its grain: a film look's exposure flicker makes every pixel a little brighter or darker,
by the same amount, in proportion to its brightness, or along its tone curve. That moves every pixel at once, and would
pass the draw probe whenever the frame with the models flickers further from the frame without them than the two
frames without them flicker from each other. Under a floor, the draw probe therefore first fits the change between two
readings, in each channel, as a gentle curve in brightness (a bend, a gain and an offset) through the means of the
8 × 8 blocks (below) of the two frames without the models. The bend is the median second divided difference of three
blocks, each brighter than the one before by more than four times what grain leaves in a block's mean; the gain is the
median slope between two blocks that far apart, once the bend is taken out; the offset is the median of what is left.
On a backdrop of one colour no blocks lie that far apart, and the offset alone takes the change. Medians, so a model
over a small part of the picture moves them little. A model over about half the blocks or more moves them, as does one
over a band of brightness (a band across a picture from dark to bright), and what is left of it is then shared between
its blocks and the backdrop's: the blocks' spread (below) still shows it. What the probe then expects of each pixel is
clipped at black and white, as the picture is (a highlight at 250 that a flicker brightens stays at 255), and each
pixel and each block is judged by what is left. A model changes a part of the picture, not a curve through all of it,
so what it draws is left. Two kinds cannot be told from such a change: a model that fills the whole picture in one flat
colour, and one that covers exactly the blocks of one of two brightnesses (a curve through two brightnesses fits any
change of them). A look that draws the same picture twice has a floor of 0, nothing to take out, and is judged as
before. The clipping and frame probes do not take such a change out.

**Faint models under a floor: the draw probe's block means.** Above a floor of F, one pixel of the model counts only
where it differs from the frame without the models by more than 1.5 × F in some channel, so a model only a little
brighter or darker than what lies behind it (a dark model in a night mood under grain) would show at no pixel. The draw
probe therefore also averages blocks of 8 × 8 pixels, where independent grain mostly cancels and the model does not. It
passes when, once the change of the whole picture is taken out (above), some block's mean differs in some channel from
that block's mean in the two frames without the models by more than one and a half times a block floor. That floor
comes from the same two frames: it is the larger of their largest difference in any block's mean (what the change of
the whole picture leaves of it), and three times what independent grain leaves in a block's mean (the noisiest block's
spread of the difference between them about its own mean, over 8, the square root of its 64 pixels). The second holds
the floor up where a pair of frames happens to agree in its block means.

**Large faint models: the blocks' spread.** A faint model over a large part of the picture moves the medians the change
of the whole picture is fitted with (above), so what is left of it is shared between its blocks and the backdrop's, each
under the block floor: a model 12 levels bright over half the blocks leaves about 6 either way. Grain spreads what is
left of the blocks' means only by the grain, but the model splits them into two groups about its difference apart. So
the draw probe also passes when the spread of what is left of the blocks' means (their standard deviation, in some
channel) is more than one and a half times a spread floor: the larger of that spread between the two frames without the
models, and a third of the block floor (at least what grain leaves in the noisiest block's mean, so grain in one corner
or a strip, which spreads only a few blocks, cannot reach it).

**What the draw probe sees under a floor**, measured with seeded grain and flicker (500 to 2,000 looks a row without
models, 200 with a model) and on a game look's own two frames without the models (a third made from them with their noise
moved to other pixels):

- Under grain of ±16 levels on every pixel (a floor of about 32): a model of 24 × 32 pixels, 12 levels from its
  backdrop in R, G and B, passes on every seed, also under exposure flicker of ±8 levels, and from 10 levels it passed
  every seed tried on a backdrop of one colour, the sky over dark ground or a picture from dark to bright. One of
  16 × 16 pixels passes from about 12 levels. Pixels alone needed about 20 levels.
- Large models under the same grain, 12 levels bright (or lit from above, 12 levels at the top to 6 at the bottom):
  a square over 25 to 56 % of the picture (32 × 32 to 48 × 48) passed every seed at night, and on a picture from dark
  to bright failed at most 4 of 200. Over 77 % (56 × 56) a flat one failed at most 3 of 200 at night, on the sky or
  the sky over dark ground, and a band across the bottom quarter of the sky over dark ground passed every seed. Before
  the blocks' spread was judged, the square over 47 % lit from above failed 135 of 200 at night.
- That game look with its post pass on: block floor 5.1, so a block's mean counts beyond 7.7. A model of 24 × 32 pixels passes
  from 8 levels, with its frames as they are or under an exposure flicker of ±3 % or ±5 %; one over 47 % of the
  picture (44 × 44) from 6 levels (at most 9 of 200 fail there), and one over 77 % (56 × 56) from 10 levels (1 of 200
  failed under the flicker). Without a model none of them passes. Pixels alone needed about 28.
- A fainter model, or one smaller than about 16 × 16 pixels at 64 × 64, can still fail the draw probe under grain:
  there the probe cannot tell it from a look that draws nothing. On a backdrop that runs from dark to bright the bend
  can take up some of a faint model: the 24 × 32 model of 8 levels under ±16 grain failed on about a third of the seeds
  there, against about one in 18 on a backdrop of one colour.
- A large model fails where it covers nearly every block of the brightnesses it lies on, as a change of the whole
  picture would move them. Measured under ±16 grain, 12 levels: on a picture from dark to bright, a band across its
  full width (the bottom quarter) failed 175 of 200 seeds, and a square over 77 % failed 56 of 200 (lit from above,
  197; at 16 levels lit from above, 24). Lit from above over 77 % at night it failed 17 of 200. On the sky over dark
  ground with the horizon on a row of blocks, a model over exactly the ground's blocks fails every seed, however bright
  (12 or 30 levels, a flat 150, or the ground darkened to 0.7): a curve through two brightnesses fits any change of
  them. A model that fills the whole picture in one flat colour fails too.
- A look that draws no models fails the draw probe under grain on every pixel, in one corner or a strip, growing down
  the picture, or with dust. It also fails under exposure flicker on top of its grain: an offset of up to ±8 levels or
  a gain of up to ±5 % (on a sky of one colour, the sky over dark ground, a picture from dark to bright, the game look's own
  frames, or, over grain of ±4 or more, a sun that clips at white), and up to ±10 % through a filmic tone curve (on the
  sky over dark ground or a picture from dark to bright). Before the change was taken out, between one in 3 and one in
  22 of these looks passed. The exceptions measured:
  - grain in clumps of 2 × 2 or 4 × 4 pixels: up to about one such look in 100 passes, on its blocks' means;
  - rare loud specks (1 % of pixels at up to ±40) and grain with long tails (Laplace): about one in 35 and one in 150
    pass, on their pixels;
  - flicker over highlights brighter than nearly all of the picture, under faint grain, where no other block shows
    how the flicker bends there: with a sun at 250 over sky and ground under ±4 grain, ±5 % through a tone curve passed
    one look in 16, ±10 % one in 5 and ±20 % one in 3 (under ±16 grain none up to ±10 %, and one in 50 at ±20 %); a
    gain of ±5 % under ±2 grain passed one in 80;
  - strong flicker through a tone curve on a picture that runs from nearly black to nearly white (20 to 230), under
    faint grain, where the bend does not quite follow the tone curve and the blocks' spread takes what it leaves for
    a large model: ±10 % passed at most one look in 60 under ±2 grain, ±20 % one in 40 under ±4 grain (one in 8 under
    ±2), and ±30 % about one in 11 under ±4 grain and one in 60 under ±8. Judging the blocks' spread added up to 19
    looks in 500 to each of these. Elsewhere (the sky over dark ground, a soft gradient, a vignette) ±20 % through a
    tone curve passed at most one in 500 under ±4 grain, as before;
  - a look whose only change from picture to picture is a small flicker with no grain, when it happens to draw its two
    frames without the models alike: with a floor of 0 it is judged as a look that draws the same picture twice (an
    offset of ±2 levels passed 173 looks in 1,000, a gain of ±3 % 67).

The clipping probe still judges pixels: where it sees no pixel of the model above the floor, it has nothing to measure
and cannot tell (`ok: null`, below), and sections draw in your look.

| Probe | Passes when | If it fails |
|---|---|---|
| renderer | the factory's result (unwrapped) has `render`, `setSize` and `domElement` | Spiffa draws in Three.js: "This profile's createRenderer gave no renderer: Spiffa draws in Three.js" |
| draw | the first prepared model, drawn through your renderer into a 64 × 64 readback (through `renderFrame` into an output target; when the frame probe failed, through `renderFrame` on the canvas, read in the task it was called in, and the plain render when that frame waits for a later task or Spiffa cannot read your canvas; for the pixels-only form, `render`), changes the picture against the same frame with the Group `spiffa-models` hidden, in some channel beyond the noise floor's margin, in the mean of some block of 8 × 8 pixels beyond the margin of a block floor, or in the spread of the blocks' means beyond the margin of a spread floor, each once a change of the whole picture between the frames is taken out (above; a second frame with the Group hidden measures the floors and the change). Under a floor, a model too faint for all three, or one that covers nearly every block of the brightnesses it lies on, can fail ("What the draw probe sees under a floor", above). It cannot tell (`ok: null`, with its words) above a floor of 64, and the panel keeps your look | Spiffa draws in Three.js: "This look could not draw Spiffa's model" |
| clipping | the prepared model, cut by a plane through the camera and the model's middle, upright on the picture (the clipping probe, below), shows on the side cut away what the frame without the model shows, and on the other side what the whole model shows, each for at least 90 % of the model's pixels there (64 × 64, through the same frame path as the draw probe and on its readings, each channel counted beyond the noise floor's margin; a pixel the cut leaves as near to both counts for neither; a side kept with none of them counts as kept); it fails where Spiffa has no way to clip your renderer (a `WebGPURenderer` whose `THREE` has no `ClippingGroup`, or a renderer that is neither kind). It cannot tell (`ok: null`) when no pixel of the model lies more than 1.5 pixels from the cut line (a thin model seen edge-on, or one your look draws within 8 of the frame without it): sections then draw in your look, and the probe runs again on the next model placed and on the first section. Above a noise floor of 64 it cannot tell either (`ok: null`, with its words), and sections draw in your look | sections draw on clay in Spiffa's override view: "This look ignores clipping: the section shows clay" |
| capture | your `capture` comes back at the size asked for (64 × 64) | Spiffa reads the picture back itself: "This profile's captures come back at another size: Spiffa reads the picture back itself" |
| frame | at 64 × 64, after `renderFrame(ctx, target)` the target is not blank, and matches the same frame read from the canvas, in the task `renderFrame` was called in (three tries), within 3/255 beyond the noise floor's margin, both with their colours multiplied by alpha (a target holds an antialiased edge on a transparent background so; a canvas reads back unmultiplied); a second `renderFrame` into another target, not blank either, measures the floor, and all three frames come in one frame of the renderer's own loop. A frame Spiffa cannot read from the canvas in that task, or a canvas that reads blank, fails it before the floor is measured. It cannot tell (`ok: null`, with its words) above a floor of 64: captures then come through `renderFrame` | captures use the plain render: "Captures from this look are not graded: Spiffa uses the plain render" |

## Your models in your three: rehoming

Spiffa loads every file with its own three (r187). When your module exports a namespace `THREE` or `three` with
`REVISION` and `Scene`, Spiffa **rehomes** each panel's instance into it, so your renderer meets only objects of its own
copy:

- nodes, meshes, skinned meshes and bones with the same names, uuids, transforms and node paths;
- geometry as new attributes over the same typed arrays (nothing is copied), with morph attributes, groups and draw
  ranges;
- materials of the same class from your `THREE`, with their parameters copied;
- textures over the same image or mip data, with the same sampler settings and colour space;
- skeletons over the rehomed bones, with the same inverse bind matrices;
- glTF punctual lights as your own lights.

Classes are found by name in your namespace (`object.type`, `material.type`, a texture's `isX` flags), so any revision
that has them will do. A class your three lacks leaves that node out (its children stay) with a line in the panel's
info: "`<node path>`: three r`<y>` has no `<class>`; left out". What Spiffa makes for your scene (the panel's scene, its
cameras, the neutral light, capture targets) is made with your `THREE` too.

Spiffa keeps its own loaded graph for hits and override views, and only while one of those needs it (an override view's
frame, a hit, `locate`), copies your instance's pose back onto it by node path: each node's local transform and
visibility, each mesh's morph weights.

A rehomed model draws byte for byte as your own three loading the same file, at r187 and at another revision, so
there is no `loadModel` hook to write; Spiffa's glTF lights in another copy of three draw differently, so without a
`THREE` export they are left out ([measurements](../../docs/notes/measurements.md#two-copies-of-three-and-rehoming)).

**Without a `THREE` export**, Spiffa's r187 objects go into your renderer as they are. That is offered only when your
module is on r187 (its `REVISION`), and the model's glTF lights are left out: "The model's glTF lights are left out:
export the profile's THREE to use them". Otherwise the panel draws in Three.js with:

- "Spiffa has three r187; this profile uses r`<y>`: export its THREE to use it", for another revision;
- "Spiffa has three r187 and cannot tell which three this profile uses: export its THREE to use it", when there is no
  `REVISION` to read.

A lit scene needs one line in your module: `export * as THREE from 'three/webgpu'`. Devtools and test scripts want the
same line.

## Panels and devices

The viewer shows 1 to 4 panels on one camera (at most 2 on the phone). Which renderer each panel draws with is Spiffa's
panel pool's choice (`src/viewer/renderers.js`), from your module's hooks alone: there is nothing to declare.

- **Spiffa's own renderer** is one `WebGPURenderer` per page, shared across Spiffa's own canvases through a
  `CanvasTarget` each on WebGPU; on WebGL2 each canvas has its own. It is never shared with your renderer.
- **A profile without `renderFrame`** gets one renderer from your factory, made once, on one canvas behind all its
  panels, drawing each panel scissored: the viewport and scissor of the panel's box, with the scissor test on, set
  inside `withState`. Your textures upload once. Spiffa draws every panel of that canvas in one task each frame, since
  the browser clears a canvas once it has shown it: one panel drawn alone in a later frame leaves the other boxes
  empty. While your stage ticks, the canvas has one animation loop, which draws each of its panels once a display
  frame. Your own `autoClear` stays as you set it. This works wherever three r187 draws through its frame-buffer
  target, which it does whenever there is an output transform (tone mapping, or an output colour space other than
  linear, three's default being sRGB): each pass clears that target, and the output pass loads the canvas and writes
  only the scissor box. A look that leaves no output transform after its factory (no tone mapping and linear output)
  draws straight onto the canvas, and on WebGPU each of its passes clears the whole canvas, not the scissor box: such a
  module gets one renderer per panel, as with `renderFrame`
  ([measurements](../../docs/notes/measurements.md#the-panel-pool)).
- **A profile with `renderFrame`** gets one renderer per panel: a post pass usually draws whole-canvas targets.
- **Two profiles, or two builds of one,** are two modules: two renderers.
- **Spiffa's loader** is `createModelLoader(renderer)` (`src/render/loader.js`): `GLTFLoader` with meshopt and KTX2, in
  Spiffa's own three, the default scene only (a file with no scene is an empty model), node paths stamped. `renderer` is
  the one that draws the textures, because KTX2 files are transcoded to its compressed formats; the pixels-only form
  draws with a renderer Spiffa cannot see, so Spiffa's own answers for it. Renderers that take the same compressed formats
  share one loader and one KTX2 worker pool, and each file is fetched and parsed once while a panel holds it: the first
  panel gets the graph as loaded, each later one a copy that shares its geometry, materials and textures, and the last
  panel to let it go frees it.
- **On the phone** (`max-width: 767px`) there are at most 2 panels, and 2 panels of one game-look build share one
  canvas with the post pass off, so a phone holds the look's paint once; one panel alone, or a panel beside another
  look, draws the whole look. The post pass is off by Spiffa's own switch, not through your module: for those panels
  Spiffa calls neither `renderFrame` nor `capture`, and they say "On the phone the panels share one canvas: the look's
  post pass is off". A renderer export, or a look that cannot share a canvas (above), keeps one renderer per panel and
  its post pass.
- **The compare modes** (2 panels: Wipe, A/B flip, Ghost) touch no renderer's state. Wipe clips B's canvas over A's
  (`clip-path: inset(0 0 0 <x>%)` from the divider, A's clipped to the other side), and two panels on one scissored
  canvas take those clips as their scissor rectangles; A/B flip leaves the hidden panel's clip empty, so it draws
  nothing there; Ghost is B's model as a layer in A's look (Spiffa's kit on your renderer, below).

- **A lost device:** Spiffa keeps the `onDeviceLost` handler your renderer has (three's own, or yours) and calls it
  first, then its own.
- **A GPU error** is a frame that failed. On a renderer that draws through a WebGPU device (`renderer.backend.device`,
  as three's `WebGPURenderer` has it), Spiffa hears every error the device raises while the panel is open: those no one
  caught (the device's `uncapturederror` event, heard beside your renderer's own handler, which Spiffa leaves as it is)
  and those your look's own error scopes caught, as each `popErrorScope()` settles (three makes each pipeline in a
  scope of its own, logs a pipeline it cannot make and skips that mesh: "Vertex buffer count (9) exceeds the maximum
  number of vertex buffers (8)"). Nothing to export: the panel stops with section 18's "Couldn't draw this view"
  Alert, its words "The GPU refused a draw (validation error): …", `spiffaViewer.ready()`, `measure()` and `capture()`
  fail with them, and `spiffa capture` exits 1 naming them, after waiting for the device to finish the work of the frame
  it judges. Every panel drawing on that device hears it (a scissored group's, or Spiffa's own shared renderer's). A
  look that probes the GPU on purpose with an error scope of its own is told as failing: probe on a device of its own.
  WebGL2 raises no such errors, so a look that draws there is judged by its picture alone (the draw probe).
- **When your profile cannot draw** (the factory throws or gives no renderer, `init()` fails, or the draw probe fails),
  Spiffa disposes what your factory made and draws in Three.js on a fresh canvas of its own, placed after the panel's,
  which hides until the panel closes: a canvas gives only the kind of context it gave first (`webgl2`, `webgpu` or
  `2d`), and yours may hold one.
- **Orthographic views** draw the plain render: Spiffa never calls `renderFrame` or `capture` with an orthographic
  camera (not in its probes either), because a post pass may assume perspective. The panel says "Orthographic: the
  look's post pass is off". The pixels-only form is the exception: its `render` gets the orthographic camera itself,
  and nothing is said.
- **Captures** go through your `capture`, else through `renderFrame` into an output target, else through the plain
  render into one; a classic `WebGLRenderer` draws the capture on its canvas at the capture size, read in the task
  `renderFrame` was called in (else the plain render), and the canvas size is put back. On the phone Spiffa frees the
  target after each capture; elsewhere it keeps one per size until the panel closes. A capture that did not go through
  `renderFrame` or `capture` says "post pass not in captures" (in an orthographic view "Orthographic: the look's post
  pass is off"), except the pixels-only form's, whose picture is the look; a capture through the plain render of a look
  whose frame probe failed also says "Captures from this look are not graded: Spiffa uses the plain render". Spiffa's own
  captures hold straight alpha, as yours must: a target holds its colours multiplied by alpha, and Spiffa divides them
  out when it reads one back, so an antialiased edge on a transparent background keeps its colour.
- Everything Spiffa touches on your renderer and its scene for a capture, a probe or a frame with kit layers goes through
  `withState` (`src/render/with-state.js`), which puts the renderer's and the scene's state back as it was. Such a
  section, and each frame, runs alone on its renderer, so a section that waits (for its pixels) never meets another
  panel's frame on a renderer they share.

## Spiffa's kit on your renderer

Spiffa's kit (`src/render/kit.js`) works on every profile without its help. It never draws a second pass onto your canvas
and never calls `clear()` on it: your renderer draws your canvas once a frame, in your own render call. Each part of the
kit goes into one of four places:

- **The overlay** over the canvas: pins, labels, measure lines and the Adjust gizmo, drawn from the camera (the
  viewer's).
- **Override views** on Spiffa's own renderer: clay, wireframe, normals, matcap, UV checker, vertex colours and unlit
  (`setOverride(kind)`, `'none'` for your look). Spiffa draws its own loaded graph, posed as your instance, in a scene of
  its own with its neutral light, on a canvas of its own in the panel's place. While an override view fills the panel,
  Spiffa draws nothing with your renderer for that panel (and runs no probe). Each mesh wears the view's material for the
  frame and gets its own back exactly; skinning and morphs show as posed. A mesh without UVs shows clay in the UV
  checker, and one without `COLOR_0` shows clay in vertex colours and is listed in the panel's notices
  (`no-vertex-colors`). Unlit shows the model's own colours with no light: each of its materials becomes a
  `MeshBasicMaterial` with its colour map, colour and vertex colours, so while it is on the model's textures upload to
  Spiffa's device too. Override views are never graded: their captures carry no words about your look.
- **Layers in your look's own render call:** the ghost (another version's model in a transparent wire, `setGhost`), a
  wireframe over the look (`setWireOver`), a section's caps (below), the 1.8 m figure (`setFigure({at})`: a clay
  capsule 1.8 m tall, of radius 0.18 m, standing at `at`) and the concept picture (`setConcept({image, box, side,
  bounds, opacity})`: an unlit plane drawn over everything after the model, never tone-mapped by its material, scaled so
  the picture's figure box `box` is as high as the model's `bounds`, its bottom on theirs, facing the front or the
  back). They are extra meshes in a Group named
  `spiffa-kit` beside the model roots, never inside them, so `prepareModel` never sees them; they are made with your
  `THREE`, added just before your frame and taken out just after it, and drawn by your one `render` or `renderFrame`
  call, so your post pass grades them too. A layer for a skinned mesh is a `SkinnedMesh` on the same geometry, bound to
  the same skeleton. Captures show them as the panel does. The pixels-only form keeps its render call to itself, so
  there they are off, and the figure and the concept picture are refused: "This look hands back finished pictures:
  switch to Three.js".
- **Readback** into a target of Spiffa's own (Captures, above).

**Frame cost:** `measure({frames = 120, pixelRatio = 1})` draws your look `frames` times through your renderer, as a
panel frame draws it (with the kit's layers and a section), at the panel's size, and answers `{msPerFrame, frames,
backend, gpuWait}`. Each frame is timed from its draw until the GPU has done it: on WebGPU until
`device.queue.onSubmittedWorkDone()` (`gpuWait: 'queue'`), on WebGL2 until a read of one pixel of a target of Spiffa's
own (`'read'`). The wait for your renderer's next animation frame between two draws of a node renderer's look is not
counted. The pixels-only form's cost is its own: there `measure` is refused with its words.

A setting can change while kit state is on (layers, a section): Spiffa puts kit state on your graphs only inside one frame
or one capture, and a settings change runs between them, so `prepareModel` always meets the materials it left, and the
next frame takes the ones it leaves now.

`withState` (`src/render/with-state.js`) keeps, around each frame with layers or a section, each capture and each
probe: the renderer's `autoClear`, render target, output render target, viewport, scissor and scissor test, clear
colour and alpha, `toneMapping`, `toneMappingExposure`, `outputColorSpace`, `shadowMap.enabled`, size and pixel ratio;
the scene's `background`, `backgroundIntensity`, `environment`, `environmentIntensity`, `fog` and the kit Group's
children; the camera's layers; the `ClippingGroup`s' (`spiffa-models`, `spiffa-kit`) `enabled`, `clippingPlanes` and
`clipIntersection` (on a classic `WebGLRenderer` the materials' `clippingPlanes` and `localClippingEnabled`).
`diagnostics().state` lists them, so a test can read them before and after.

### Sections

`setClipping(planes, {caps})` cuts the models: `planes` are `[nx, ny, nz, constant]` in world space (glTF axes, metres),
and a point `p` is cut away where `n · p + constant < 0`; `[]` is no section. `caps` is on unless set off.

- **With a `WebGPURenderer`**, which clips only through a `ClippingGroup` and ignores material planes, the Group
  `spiffa-models` that holds the loaded models, and nothing else of the scene, is a `ClippingGroup` made with your
  `THREE`, and so is `spiffa-kit`. A frame with a section sets their `clippingPlanes` and turns them on; your stage's sky,
  ground and lights stay outside them: the stage is never cut. The groups are off between frames.
- **With a classic `WebGLRenderer`**, Spiffa sets the planes on the materials of the models and of the kit's layers, and
  `localClippingEnabled`, for the frame.
- **Caps** use the back-face method, which needs no stencil buffer (r187's `Renderer` has none, and neither does
  a game look's): each mesh that shows gets a twin in `spiffa-kit` that draws its back faces only, in one flat colour
  (`#e0389f`, a pink-magenta that art rarely uses: walls and clothing are often red), cut by the
  same planes, and pushed back a little (`polygonOffset`) so that a front face wins where they meet. Where
  the cut opens a closed mesh, its inside's back faces show as the cap. **The panel's words while caps are on:** "Caps
  close the cut of a closed mesh: an open mesh shows its inside in the cap colour". An antialiased edge pixel near the
  cut may lose its coverage (the cut drops a fragment whose pixel centre lies past it), and one on a silhouette may take
  a sample of cap colour.
- The kit's other layers (the ghost, the wireframe over the look) are in `spiffa-kit`, so they are cut with the models:
  the other version's cross-section lines up with this one's. Shadows are not cut: the part cut away still casts its
  shadow (three's `clipShadows` stays off).
- **Where your look cannot clip,** the section draws on clay, in Spiffa's override view in the panel's place, with Spiffa's
  neutral light: when the clipping probe failed ("This look ignores clipping: the section shows clay"), and always for
  the pixels-only form ("This look hands back finished pictures: switch to Three.js"). Its captures carry those words.
  The profile popover's section row says where sections draw, and `diagnostics().section` is `{planes, caps, shows:
  'look' | 'clay'}`.
- Override views (`setOverride`) are cut by the section too, with their caps, on Spiffa's own renderer.

### Hits

`hit(x, y)`, in CSS pixels from the panel's top left, answers the surface under that point, or `null`:
`{model, node, mesh, triangle, barycentric, point, normal}`. `model` is the placed model's id; `node` its node path (the
nearest node's); `mesh` the glTF mesh's name (`ModelInfo.meshes[].name`); `triangle` is counted on across the node's
primitives in their order (a second primitive's first triangle follows the first primitive's last); `barycentric` the
weights of the triangle's corners in their index order; `point` and `normal` (the triangle's front normal) are in the
model's own GLB scene space, glTF axes, with Spiffa's placement undone. `locate({model?, node, triangle, barycentric})`
answers `{point, normal}` where that spot of the surface is now, on its posed surface, or `null` when the model has no
such node or triangle (`model` left out: the first model placed).

Hits need no help from your profile and work on every tier, the pixels-only form included: Spiffa raycasts its own
loaded graph on the CPU, posed as your instance (the copy-back above), with three-mesh-bvh for a mesh at rest and three's
own `Mesh.raycast` for a skinned mesh or one with a morph weight that is not 0 (the meshes' index is built by the first
hit, or in idle time once the viewer's notes need hits on the panel, `indexHits()`). They honour what is drawn: a hidden
node is not hit, nor what a section cuts away, nor anything nearer than the camera's near plane. **Known gaps:** hits use
the surface before any shader displacement (a game's tree sway, its cast-shadow widening), so a pin on a swaying tree
drifts from the drawn branch; a click on a cap meets the next surface behind the cut that faces the camera, which for a
closed mesh is usually none, so the hit is `null`; instanced meshes are not hit (no runtime asset has one).

## The export map and the presentation config

Both live in Spiffa, with the profile, and never in your files.

- **The export map** (`names` in `spiffa.json`) renames only: `"setupScene": "buildStage"` makes Spiffa call your
  `buildStage` as its `setupScene`; `"createRenderer": "default"` is the only way a `default` export is used. A hook whose arguments
  differ from Spiffa's needs an adapter in your glue.
- **The presentation config** (`ui` in `spiffa.json`: an object, or a JSON file inside the profile's folder) holds what plain JSON Schema cannot say, such as "show
  carDistance only while headlights is on". Plain JSON Schema covers types, ranges (`minimum`, `maximum`, `multipleOf`
  for the step), choices (`enum`, or `oneOf` with `const` and `title` for labels) and groups (nested objects). Without
  `settingsSchema`, the types of your `settings`' defaults give the controls (a number then has a number field, a
  string a text field). The config is one JSON object; a field is named by its key, a nested object's field by
  `<key>.<field>`:

  ```json
  {
    "groups": [{ "title": "Light", "fields": ["moment", "slot", "headlights", "carDistance"] }],
    "labels": { "carDistance": "Car distance" },
    "visibleWhen": { "carDistance": { "headlights": [true] } },
    "backends": { "WebGL2": "the PC look differs in shadow softness" }
  }
  ```

  `groups` are `Disclosure` groups of those fields in that order, after the fields in none; `labels` take a field's
  label in place of its schema `title`; `visibleWhen` shows a field only while each field it names has one of the
  values listed; `backends` adds words to the profile popover's backend row ("Backend: WebGL2 (the PC look differs in
  shadow softness)").

## The words of every fallback and greyed control

| Where | Words |
|---|---|
| a module with no drawing export | No createRenderer, renderer or render export in this module |
| a second panel of a `renderer` export | This profile hands over one renderer: one panel |
| another revision without `THREE` | Spiffa has three r187; this profile uses r`<y>`: export its THREE to use it |
| no revision to read, no `THREE` | Spiffa has three r187 and cannot tell which three this profile uses: export its THREE to use it |
| the factory gave no renderer | This profile's createRenderer gave no renderer: Spiffa draws in Three.js |
| the factory threw | This profile failed to start: Spiffa draws in Three.js: `<its message>` |
| the module failed to import | This profile could not be loaded: `<the message>` |
| the draw probe failed | This look could not draw Spiffa's model |
| the clipping probe failed: a section's captures, and the line under the canvas | This look ignores clipping: the section shows clay |
| a section with caps | Caps close the cut of a closed mesh: an open mesh shows its inside in the cap colour |
| the frame probe failed: a capture through the plain render | Captures from this look are not graded: Spiffa uses the plain render |
| the draw, clipping or frame probe cannot tell for the look's noise (`diagnostics().probes`) | This look changes too much from picture to picture for Spiffa to check it: Spiffa keeps the look |
| the capture probe failed | This profile's captures come back at another size: Spiffa reads the picture back itself |
| an orthographic view, but for the pixels-only form | Orthographic: the look's post pass is off |
| "As in the game" without `pickLod` | This profile does not choose LODs |
| glTF lights without `THREE` | The model's glTF lights are left out: export the profile's THREE to use them |
| a capture without the look's frame | post pass not in captures |
| the stage row without `setupScene` | Stage: Spiffa's neutral light |
| the kit's layers (the figure and the concept picture refused), and a section's captures and the line under the canvas, with the pixels-only form | This look hands back finished pictures: switch to Three.js |
| a stand on Spiffa's own Three.js | Spiffa's Three.js draws no stand: choose a look that draws one |
| a stand on a look without `createStand` | This build of `<the look's title>` draws no stand: build a newer one |
| the frame probe found a browser that lets Spiffa read no canvas of the look (the profile popover's last row, muted) | This browser does not let Spiffa read the look's canvas: captures use the plain render |

The profile popover lists the detected table in words, one row per hook ("Stage: from the profile", "Materials: the
glTF's own", "Sections: in the look", "Capture: Spiffa's readback, post pass not in captures", …), then the panel's own
words. The section row agrees with where a section draws: "Sections: drawn on clay" where Spiffa has no way to cut the
look (the pixels-only form included) or the clipping probe failed, "Sections: in the look (not checked: the look's
picture changes on its own)" where the look's noise left the probe unable to tell, else "Sections: in the look". For
the pixels-only form the frame and capture rows are "Frame: the profile's pictures (render)" and "Capture: the
profile's pictures (render)", a `capture` export or not.

## Spiffa's own Three.js

With no profile, or when a profile cannot draw, Spiffa draws with its own renderer and its neutral light. The neutral
light is `src/render/neutral-env.js`: three's `RoomEnvironment` baked once into a 256 × 128 RGBA half-float equirect
(`node page/tools/bake-neutral-env.mjs`, run in the smoke tests' Chromium), read into a `DataTexture` and set as
`scene.environment`, at `scene.environmentIntensity` 0.6 (`NEUTRAL_INTENSITY` in `src/render/defaults.js`): at 1 a
light material clips under the linear mapping (`box.glb`, base colour 0.8, had 60 % of its opaque pixels at 255),
while at 0.6 none does, its brightest pixel is 220 and clay's lit face 188. It holds no light objects, so it works with
any copy of three; the renderer turns it into PMREM itself. `RoomEnvironment` never loads at run time. The same light,
at the same intensity, is the stage for a profile without `setupScene` and the light of the override views.

Its settings: `environment` (the neutral light, on), `exposure` (0.25 to 2, step 0.05, default 1), `toneMapping`
(`none` or `aces`, default `none`; "none" is three's linear mapping, which only scales by the exposure) and `grid` (a
grid under the model, off).

## Checking a profile: `spiffa profile check`

```
spiffa profile check <id> [--build B | --copy NAME] [--model PATH [--file ROLE=PATH]...] [--same JSON]...
     [--differ JSON]... [--camera-differs JSON] [--lod-at D=ROLE,...] [--timeout SEC] [--json]
```

It runs the conformance checks on a build of your registered profile, on the Spiffa the `spiffa` command reaches: the
profile's current build, build `B` (its output hash or Spiffa's id of it, or the start of either), or the newest done
build of copy `NAME`. `spiffa profile check three` checks Spiffa's own Three.js. You need the `spiffa` command and
nothing else of Spiffa's: no source checkout. It reads the profile, its export map, its presentation config and the
build, and changes nothing on the Spiffa: it never asks for a build (`spiffa profile build <id>` does), and the model is
served to its page from the local machine, never uploaded. The page is Spiffa's own check page, served on the Spiffa's
origin, with Spiffa's renderer and its three as the viewer has them, in the headless shell `spiffa capture` uses
(`SPIFFA_CHROMIUM`, else the one playwright-core installed), drawing WebGL2 on SwiftShader, at 1280 × 720.

It prints a line a check, `pass`, `fail` or `skip` with its words, then the profile popover's rows for your look, and
ends with status 0 only when no check failed; `--json` prints it all as one object (`ok`, the build, `checks` of
`{name, status, words}`, `features`). The model is Spiffa's test figure (`parts-v1.glb`: six named boxes), or `--model`
with the files of its version as `--file ROLE=PATH` (a flow map, a `lod:far` file). The checks, in order:

| Check | Passes when |
|---|---|
| hooks | the module loads and has a drawing export; its words list the hooks found, by their export names |
| draws | the panel draws through your renderer, not Spiffa's Three.js in its place (a failure here ends the run) |
| `<name>` probe | each behaviour probe your look ran (renderer, draw, clipping, capture, frame) passed; `skip` when it could not tell for the look's noise |
| capture | `settle()` then a capture is a PNG of 1280 × 720 that is not blank, with the capture's words |
| model nodes | `ModelInfo.meshes[].node` is the stats tool's node paths of the model |
| settings | each default of your `settings` fits your `settingsSchema` |
| presentation config | the owner's config names only your look's fields, a group only top-level ones and each in one group, and a `visibleWhen` only values its field can take; it notes the fields in no group |
| lod at `D` m | (`--lod-at 3=model,200=lod:far`) your `pickLod` chose that role at that distance |
| device loss | every WebGL context and WebGPU device of the page lost: Spiffa hears it through your renderer (your own `onDeviceLost` first), and no uncaught error follows; `skip` when the page made none |
| same | two captures from fresh pages, the clock held, are byte-identical: under your defaults, and under each `--same` (settings, or a list of two lists of poses `{clip, time, shapes, dt?}`, each set in order on a fresh page: a pose without `dt` is a jump, so your `poseModel` must reach the same picture whatever path led there) |
| differ | (`--differ '[A,B]'`) captures under the settings A and B differ |
| camera differs | (`--camera-differs S`) your stage moves the camera under the settings S |
| pixel ratio | at a device pixel ratio of 2 a capture is still 1280 × 720 and not blank, and your renderer (its size, pixel ratio, targets, tone mapping …) is as it was before the capture |
| console | no console error but three's "Multiple instances of Three.js", and no uncaught error, on any page |
| requests | no request left the Spiffa origin |

```
spiffa profile check mygame
spiffa profile check mygame --copy try-fog --model fan.glb --file flow=fan_flow.png \
     --same '{"post":true}' --differ '[{"moment":"midday"},{"moment":"dusk"}]' --camera-differs '{"camera":"follow"}'
spiffa profile check mygame --model birch-near.glb --file lod:far=birch-far.glb --lod-at 3=model,200=lod:far
```

The checks are `derive/profile-check.mjs` (`checkProfile`) and the check page `derive/profile-check.html` with
`page/src/check/profile-check.js`, which the page build writes as `/dist/profile-check.js`. Spiffa's own profile smoke,
`page/tests/profile.smoke.mjs`, runs the same checks on its fixtures (with the cases only it uses: a stand, models side
by side, the rest pose, the sun, hits under two settings) and runs the command on its test Spiffa. With no options it
runs Spiffa's own checks: its defaults, each fixture in `page/tests/profiles/`, looks and profiles that cannot draw
everything, the kit (override views, unlit, layers, the figure and the concept picture, frame cost, hits, poses,
stands, sections and caps), Spiffa's shared renderer on WebGPU (SwiftShader's), the viewer page giving a look's
`prepareModel` every file of the version by role, the conformance checks of the fake profile and of Spiffa's defaults,
and `spiffa profile check` on the fake look, on Spiffa's defaults and on a look that draws nothing. Hold its lock: `flock
~/.cache/spiffa-test/locks/profile.smoke.lock node page/tests/profile.smoke.mjs` (in the checkout; ports 7763 to 7765).

The fixture `page/tests/profiles/fake/` is a look with every hook but `capture`, on its own three: a stage of a
coloured directional light, a stronger white sun from `[-1, 1, 0]` and a grey ground disc (the `ground` setting, on), a
frame that draws the scene through three's `pass()` as it comes (once per frame) and then a vignette, a `tint` setting
that `prepareModel` applies, an `ignoreClipping` setting that turns every `ClippingGroup` off for its frame, a `stall`
setting under which `prepareModel` never resolves (a panel that stays loading), a `poseModel` that drives `Grip.L` and
`Grip.R` (its `ruledMorphs`) towards 1, blending over `dt` and settling on a jump, a `createStand` that places a box per
tree, and `pickLod` taking `lod:far` from 10 m. `page/tests/fixtures/fake-profile-older/` imports it and passes on every
hook but `createStand` and `ruledMorphs`: a look built before them. The tests build it into `page/tests/out/profiles/fake/`
(`harness.mjs` `buildProfile`), as a build leaves it; `window.__fakeLoseDevice()` tells its renderers their device was
lost, `window.__fakeFiles` is the `ctx.files` its `prepareModel` was given last, and `window.__fakeStands` lists the
stands its `createStand` made.

Every recorded build has a fixture in `page/tests/profiles/`, and `page/tests/detect.test.mjs` loads each one: a change
that stops detecting a recorded build fails that test.

## The clipping probe

Spiffa draws the actual prepared model, after `prepareModel`, through your look as the draw probe does, four times at
64 × 64: with the models (the draw probe's first reading), without them (its second, and its third for the noise floor),
and with them cut. The cut is a plane that holds the line from the camera to the middle of what is placed (in an
orthographic view, the line through that middle along which the camera looks) and the camera's up: it meets the picture
in the upright line through the middle's pixel, and every point on the ray of a pixel on one side of that line lies on
one side of the plane, whatever the model's shape. Spiffa cuts away the side with more of the model. A pixel shows the
model where the whole frame is more than 8 (summed over RGBA, each channel beyond the noise floor's margin) from the
frame without it; on the side cut away it must be nearer to the frame without the model, on the other side nearer to the
whole frame (by the same measure), so grain that changes from frame to frame leaves a pixel where it was, and a pixel
the cut leaves as near to both counts for neither; pixels within 1.5 pixels of the line are left out (antialiasing
blends both sides there). The probe passes when 90 % of the model's pixels on each side do as they must; with none of
the model's pixels outside that band it cannot tell (`ok: null`), and runs again on the next model placed and on the
first section. The part cut away still casts its shadow, and where that shadow falls on your ground it counts against
the share, which is why it is not 100 %.

The thresholds (8, 90 %, 1.5 pixels) were checked on both backends against looks that pass and fail it
([measurements](../../docs/notes/measurements.md#the-clipping-probe)).
