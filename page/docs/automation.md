# The automation contract

What agents and tools read to drive Spiffa's 3D viewer: the keys of a version's address, `window.spiffaViewer`, and the
states a panel reports. It is the one source for them. `spiffa capture` and the server's own pictures drive the viewer
through it and nothing else.

A version's viewer is at `/a/<slug>/v/<n>`. Every view setting is a key of its address, so a reload, a copied link
and capture mode show the same view. `window.spiffaViewer` is on the page while the viewer is on screen.

## Capture mode

| Key | Values |
|---|---|
| `capture` | `1`: the viewer alone, with no toolbar, headers or words, at `size` |
| `size` | `<width>x<height>` in CSS pixels, each 1 to 99999 (absent, or one the viewer cannot use: the window's size) |
| `hold` | `1`: the clock held from the page's start, as after `step(0)`: every panel's stage and stand start held before their first frame and a playing clip waits, each moving only by `step()`, so a page loaded at the address draws the same picture each time (absent: the clock runs until the first `step()`) |

A capture carries the SVG layers that are on (the Rig X-ray, a lineup's names). Pins and marks are never in it.

`spiffa capture --lod KEY|auto|game` sets these keys: a level key sets `role`, `auto` and `game` set `lod`; `spiffa capture
--hold` sets `hold`, and `--no-overlays` captures with `overlays: false`.

## The address

Each key with the view state's field it fills (`readViewState`'s object, which `getView().state` and `setView` use),
its values, and an example. A key that is absent, or has a value the viewer cannot use, is the default, and the viewer
leaves a default out of the address. Base64url JSON is the JSON's UTF-8 bytes in base64url, unpadded.

| Key | Field | Values | Example |
|---|---|---|---|
| `role` | `role` | the level shown: `model` (default), a level key such as `lod:far`, `variant:<x>`, a candidate's role; a level of nodes draws its file with the other levels' nodes hidden | `role=lod:far` |
| `profile` | `profile` | the look: `three` (Spiffa's own Three.js), `<id>` (that profile's current build), `<id>:<build>`, `reviewed` (the build the version was reviewed in); absent: the asset's own look, else its kind's default, else `three` | `profile=fake:abc123` |
| `ps` | `settings` | the look's settings that differ from its defaults, base64url JSON of an object (`{"ground":false}`) | `ps=eyJncm91bmQiOmZhbHNlfQ` |
| `o` | `override` | the override view: `none` (default), `clay`, `wireframe`, `normals`, `matcap`, `uv-checker`, `vertex-colors`, `unlit` | `o=clay` |
| `ortho` | `ortho` | `1`: an orthographic camera | `ortho=1` |
| `cam` | `camera` | `px,py,pz,tx,ty,tz,fov[,height]`: the camera's place and target in metres (glTF axes), its field of view in degrees (above 0, below 180), and for a map's camera its orthographic height in metres; 3 decimals | `cam=1.500,2.000,-3.000,0.000,0.850,0.000,28.000` |
| `uv` | `uv` | `1`: panel A's UV layout over the canvas | `uv=1` |
| `copy` | `copy` | `1`: a done light copy in place of the original | `copy=1` |
| `lod` | `lod` | `game`: As in the game, the look's `pickLod` chooses among the version's levels; `auto`: the levels' own rules choose (`from`, `size`) | `lod=game` |
| `d` | `distance` | the viewing distance in metres from the model's centre, 1 to 1000 in steps of 0.5 | `d=12.5` |
| `cut` | `cut` | the section: `<axis>:<offset>[:flip][:caps]`, the axis `x`, `y` or `z`, the offset in metres (3 decimals) | `cut=y:-0.120:flip:caps` |
| `turn` | `turn` | `1`: the turntable turns | `turn=1` |
| `panels` | `panels` | `1` (default) to `4` (the phone shows 2) | `panels=2` |
| `cmp` | `cmp` | with 2 panels, the compare mode: `off` (default), `wipe`, `flip`, `ghost` | `cmp=wipe&panels=2` |
| `p1` | `sources[0]` | panel A's source, `<slug>~<n>~<role>~<profile>`; a linked image's picture `<slug>~<n>~<role>~~<name>` (as the 2D viewer's below, which Compare writes; `<slug>~<n>~image~three`, the role's first picture, still reads); absent: the version on screen in the view's `role` and look | `p1=box~1~model~three&panels=2` |
| `p2` | `sources[1]` | panel B's source, as `p1` | `p2=rig~1~lod:far~fake:abc123&panels=2` |
| `p3` | `sources[2]` | panel C's source, as `p1` | `p3=box~2~model~reviewed&panels=3` |
| `p4` | `sources[3]` | panel D's source, as `p1` | `p4=box~1~variant:nohat~three&panels=4` |
| `vs` | `sources[1]` | read only while `p2` is absent: panel B, a version's model in Three.js, `<n>` of this asset or `<slug>@<n>` | `vs=2` |
| `clip` | `clip` | the clip playing or paused (absent: the rest pose) | `clip=wave` |
| `t` | `t` | seconds into the clip, at least 0, 3 decimals | `t=1.240&clip=wave` |
| `play` | `play` | `1`: the clip plays | `play=1&clip=wave` |
| `speed` | `speed` | `0.25` or `0.5` (absent: 1) | `speed=0.5` |
| `loop` | `loop` | `0`: the clip stops at its end (absent: it loops) | `loop=0` |
| `shapes` | `shapes` | `manual`: every shape at its slider's weight (absent: the look's rules drive the shapes they rule) | `shapes=manual` |
| `mo` | `mo` | the shapes' weights by name, base64url JSON of `{name: 0 to 1}` | `mo=eyJTbWlsZSI6MX0` |
| `xray` | `xray` | `1`: the Rig X-ray | `xray=1` |
| `concept` | `concept` | the concept picture's opacity, 0 to 1 in steps of 0.05 (absent: off) | `concept=0.5` |
| `figure` | `figure` | `1`: the 1.8 m figure beside the model | `figure=1` |
| `fit` | `fit` | the model drawn at a figure's height (`figure`) or 1 m (`unit`); absent: as published | `fit=figure` |
| `preset` | `preset` | a named view (`front`, `three-quarter`, `side`, `back`, `top`, `below`, `sun-left`, `throat`, `armpit-left`, `armpit-right`, `hand-left`, `hand-right`, `feet`; a scene's camera ids, which its data defines: [docs/scene-styles.md, *Cameras*](../../docs/scene-styles.md#cameras)) or a bookmark `1` to `9`; dropped once the camera moves off it | `preset=front` |
| `line` | `line` | models lined up in panel A, base64url JSON of `[{asset, version, role?, label?, position?, yaw?, scale?}]` | `line=W3siYXNzZXQiOiJib3giLCJ2ZXJzaW9uIjoxfSx7ImFzc2V0IjoicmlnIiwidmVyc2lvbiI6MSwibGFiZWwiOiJSaWcifV0` |
| `stand` | `stand` | a stand of trees round the model, base64url JSON of `{count (10 to 400), from (metres, one per level after the first), seed, sway}` | `stand=eyJjb3VudCI6MTYwLCJmcm9tIjpbMzYsNzBdLCJzZWVkIjo3LCJzd2F5Ijp0cnVlfQ` |

## A scene's keys

A scene's viewer reads these besides the keys above. Their fields have the key's name.

| Key | Values | Example |
|---|---|---|
| `mode` | `3d`: the 3D view (absent: the map) | `mode=3d` |
| `layers` | the layers shown, the ids its data defines comma-separated; `-` none (absent: the layers the data has on) | `layers=paths,plots` |
| `tool` | the tool in hand: `pin`, `span`, `area`, `adjust` | `tool=span` |

## A picture's keys

The 2D viewer (ui-spec.md section 29: an image's Review, and any asset's picture opened with `file`) reads these
(`viewer/content/image.js` `urlKeys`). It has no `window.spiffaViewer` and no capture mode: a picture is already a file.

| Key | Values | Example |
|---|---|---|
| `file` | the picture shown, `<role>:<name>` of the version's files (absent: an image's first `image`, else its first picture) | `file=texture:base:roof%20tiles.png` |
| `vr` | the view: its left, top and width in picture units (0–1 of the picture's width and height), 4 decimals; its height follows from the canvas's shape (absent: the picture fitted) | `vr=0.3680,0.4141,0.2639` |
| `tool` | the tool in hand: `pin`, or `read` (Read colour: the exact value of the pixel pointed at or tapped) | `tool=read` |
| `ch` | the channel shown: `r`, `g`, `b`, or `a` (alpha as grey) (absent: RGB) | `ch=a` |
| `tile` | `1`: the picture tiled 3 × 3 (absent: once) | `tile=1` |
| `wipe` | with 2 panels in Wipe, the divider's place, a fraction 0–1 of the panels' width, 2 decimals (absent: 0.5) | `wipe=0.25` |
| `onion` | with 2 panels in Onion skin, panel B's opacity, 0–1, 2 decimals (absent: 0.5) | `onion=0.8` |

The panels and their compare mode are the viewer's own keys above, `panels`, `cmp` and `p1`…`p4`, with these
differences: `panels` is 1 or 2, up to 4 for a version's candidates `variant:a`…`variant:d` (which open one panel each);
`cmp` is `off` (Side by side, the default), `wipe`, `flip`, `onion` (Onion skin) or `diff` (Difference); and a
picture's source names its file, `<slug>~<n>~<role>~~<name>`, the profile slot left empty and the file's name in a fifth
field, its `%` and `~` percent-encoded (`p2=concept-char-06~1~reference~~back%20view.png&panels=2`). A `vs` is read
once, as the version's first picture, and written back as `p2`.

## A text's keys

The text viewer (ui-spec.md section 30: a text's Review, and any asset's text file opened with `file`) and a code
review's markdown drawn rendered (section 31) read these. Neither has a `window.spiffaViewer` or a capture mode: a text is
already a file.

| Key | Values | Example |
|---|---|---|
| `file` | the text shown, `<role>:<name>` of the version's files (absent: the version's first text file) | `file=text:plan.md` |
| `rendered` | on a code review's Files changed, the path of the markdown file whose card shows it rendered (absent: every card shows its diff) | `rendered=docs/plan.md` |

A text compares with another version through `vs`, as above: `<n>` of this asset or `<slug>@<n>`.

## A video's keys

It has no `window.spiffaViewer` and no capture mode: a video is already a file. The video viewer (ui-spec.md section 33:
a video's Review, and any asset's video file opened with `file`) reads these (`video/address.js`). Frames count from 0
on the review timeline, the playable copy's constant rate.

| Key | Values | Example |
|---|---|---|
| `file` | the video shown, `<role>:<name>` of the version's files (absent: the version's first video file) | `file=video:portrait.mp4` |
| `f` | the frame shown, 0-based (absent: 0) | `f=120` |
| `in` | the In frame, 0-based (absent: no In) | `in=120` |
| `out` | the Out frame, 0-based, at or after `in` (absent: no Out) | `out=179` |
| `loop` | `1`: playback loops, between In and Out when they are set, else over the whole video | `loop=1` |
| `cmp` | with `vs`, the compare mode: `off` (Side by side, the default), `wipe`, `flip` (A/B flip) or `diff` (Difference) | `cmp=wipe&vs=3` |
| `wipe` | with `vs` in Wipe, the divider's place, a fraction 0–1 of the frame's width, 2 decimals (absent: 0.5) | `wipe=0.25` |
| `g` | the guides shown, a comma list of `title` (Title safe), `action` (Action safe), `crop` (9:16 crop) and `zone:<name>` (a UI zone of the file's `meta.uiZones`, its name percent-encoded) | `g=title,crop,zone:captions` |

A video compares with another version through `vs`, as above: `<n>` of this asset or `<slug>@<n>`.

## A sound's keys

It has no `window.spiffaViewer` and no capture mode: a sound is already a file. The audio viewer (ui-spec.md section 34:
an audio's Review, and any asset's audio file opened with `file`) reads these (`audio/address.js`).

| Key | Values | Example |
|---|---|---|
| `file` | the sound shown, `<role>:<name>` of the version's files (absent: the version's first audio file) | `file=audio:theme.flac` |
| `t` | the playhead in seconds, at least 0, 3 decimals (absent: 0) | `t=12.345` |
| `in` | In in seconds, 3 decimals (absent: no In) | `in=12.000` |
| `out` | Out in seconds, 3 decimals, after `in` (absent: no Out) | `out=14.500` |
| `loop` | `1`: playback loops, between In and Out when they are set, else over the whole sound | `loop=1` |
| `zoom` | the view's scale in pixels per second (absent: the whole sound fitted) | `zoom=200` |
| `spec` | `0`: the spectrogram hidden (absent: shown) | `spec=0` |
| `cell` | the listening room's cell playing: `<mix>~<situation>`, or `vs~<file>` in a comparison (absent: the first cell) | `cell=a~near` |
| `raw` | `1`: Raw levels, every file played as it is (absent: level-matched) | `raw=1` |

A sound compares with another version through `vs`, as above: `<n>` of this asset or `<slug>@<n>`.

## window.spiffaViewer

Every method that answers a promise fails with words when it cannot do what it was asked. A Camera is
`{position, target, fov, projection, height, up}`: positions `[x, y, z]` in metres, `fov` in degrees, `projection`
`'perspective'` or `'orthographic'`, `height` the view's height at the target in metres, `up` the way up the screen.

`ready(): Promise<void>`
: Resolves once every panel on screen has its model in and drawn (and the concept picture, while it is on); fails with
  the panel's words when one cannot be drawn.

`capture({width, height, type = 'image/png', overlays = true}): Promise<string>`
: Panel A's picture at `width` × `height` as a data URL, once `ready()` resolves; with `overlays`, the SVG layers that
  are on are drawn over it. A hidden page draws no frames: the capture fails, saying so.

`setCamera({position, target?, quaternion?, fov, projection?, height?}): Promise<void>`
: The camera there, as a camera moved by hand: `preset` is dropped and the address takes the camera. Without a
  `target`, the camera looks along its `quaternion` (`[x, y, z, w]`, the way three's cameras turn: forward is −z),
  at the target's distance before. `projection` sets `ortho`. Resolves once every panel has drawn it.

`setView(patch): Promise<void>`
: The view with `patch` on it, as the address would give it: each key of `patch` is a key of the tables above or a
  field of the view state. A key's text, or `null`, is read as the address reads it (`null` takes the key out); any
  other value is the field's value as it is (`{t: 0.5}`, `{ps: {ground: false}}`, `{p2: {asset, version, role,
  profile}}`). A key that is neither fails, naming it, and so does a value the address cannot hold (`{t: -1}`,
  `{concept: 3}`, `{override: 'sepia'}`), so a reload of the address shows the view set; a number is kept as the
  address rounds it. The panels are made anew with the new view, so a capture after
  it is the one a page loaded at that address takes; a patch of the clip's keys alone (`clip`, `t`, `play`, `speed`,
  `loop`, `shapes`, `mo`) poses the panels in place. Resolves when `ready()` would.

`getView(): {state, camera}`
: The view state (`readViewState`'s object, every field above, with `t` and `play` as the clock has them now) and the
  rig's Camera.

`info(): {backend, adapter, panels}`
: What draws, read when called. `backend` is panel A's: `webgl2`, `webgpu` or `pictures` (a look that hands back
  finished pictures); `adapter` is the WebGPU adapter's `{vendor, architecture, description}`, null on WebGL2. Each
  panel on screen is:

  | Field | What |
  |---|---|
  | `label` | `A` to `D` |
  | `asset`, `version`, `role` | the file it shows |
  | `level` | the key of the level drawn (`model`, `lod:far`), the one Auto or As in the game chose while either is on |
  | `levels` | the version's levels, `[{key, label, file, source}]`, nearest first: `label` its name, `file` the role of the file it is in, `source` `registered`, `detected` or `files` |
  | `wanted` | the look the address or the asset's default asks for (`three`, or a profile's id) |
  | `profile` | the look drawing, after any fallback: a profile's id, or `three` |
  | `build`, `copy`, `source` | the build drawing (its output hash), the copy it was built from (its `copy` argument), and its module's `meta.source`; null on Three.js |
  | `state`, `alert` | the panel's state and its words (below) |
  | `reason` | why the view stopped drawing on the panel (`model-failed` with "Couldn't draw this view"): the frame's error, such as "The GPU refused a draw (validation error): …"; else null |
  | `hooks` | each hook of the look's module, as the look's popover tells of it: `profile` (the module's), `spiffa` (Spiffa's own in its place) or `off` (the feature is off). The hooks are `factory`, `instance`, `pixels`, `three`, `stage`, `frame`, `materials`, `settings`, `schema`, `pose`, `ruled`, `stand`, `lod`, `capture` and `meta` (createRenderer, renderer, render, THREE, setupScene, renderFrame, prepareModel, settings, settingsSchema, poseModel, ruledMorphs, createStand, pickLod, capture, meta); on Three.js none is the profile's |
  | `notes` | the panel's words under the canvas, such as "Sections: drawn on clay" or "post pass not in captures" |
  | `sun` | the way to the sun Spiffa found in the look's stage, `[x, y, z]` normalised, or null |
  | `probes` | the behaviour probes' answers by probe (`renderer`, `frame`, `draw`, `clipping`, `capture`), each `{ok, words, error?}` (render-profiles.md, "What Spiffa checks when it draws"); null before they ran |
  | `models` | each model placed: `{id, clips: [{name, duration}], morphs, ruledMorphs?, bounds: {min, max}, triangles, position, scale}`, `bounds` as loaded, `ruledMorphs` the shapes the look's rules drive when it names them |

`measure({frames = 120, pixelRatio = 1}): Promise<{msPerFrame, frames, backend, gpuWait}>`
: Panel A's look drawn `frames` times at its size and `pixelRatio`, each frame timed until the GPU has done it;
  `backend` is `webgl2` or `webgpu`, and `gpuWait` is `queue` (WebGPU) or `read` (WebGL2). A look that hands back
  finished pictures cannot be measured, and frames the GPU refused (a GPU error before or during the measure) have no
  time: the measure fails with the GPU's words.

`step(seconds): Promise<void>`
: Spiffa's clock moved on by `seconds` in one step: the animation clock (a playing clip advances with the look's rules
  blending over the step; a paused one is posed where it is), each panel's stage and stand tick by `seconds`, and every
  panel draws one frame. The first step holds the clock: from then on it moves only by steps, also in every panel made
  anew later (by `setView`, Reload view or a panel added), so captures repeat exactly. `step(0)` holds it where it is.

## Panel states

Each panel's element (`[data-panel="A"]`) carries its state as `data-spiffa-state`, in capture mode too, and `info()`
gives it with its words as `alert`: the title of the card or Alert that shows it, or null.

| State | When | `alert` |
|---|---|---|
| `loading` | the panel's model or look is coming in | null, or "The light copy is being made" |
| `ready` | drawn | null; for a look whose probe sent it to Three.js (`profile` ≠ `wanted`), the probe's words |
| `model-failed` | the model could not be loaded, its light copy could not be made, or the view stopped drawing (a frame failed, or the GPU refused a draw: render-profiles.md, "A GPU error") | "Couldn't load this model", "Couldn't make a light copy", "Couldn't draw this view" |
| `purged` | the version's file has no bytes in Spiffa | "This model file was …" |
| `device-lost` | the browser lost the graphics device | "The graphics device was lost" |
| `building` | panel A draws Three.js while its look is being built | "Building the … look" |
| `build-failed` | panel A draws Three.js as its look's build failed | "Couldn't build the … look" |
| `no-build` | panel A draws Three.js as its look has no build yet | "The … look has no build yet" |

`ready()` fails for `model-failed` and `purged`, and resolves for `building`, `build-failed` and `no-build`, which draw
in Three.js.
