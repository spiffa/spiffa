# Measurements

The runs behind Spiffa's defaults and thresholds: what was measured, on what, what it showed and what it decided. The
reference pages ([*Running Spiffa on the local machine*](../operations.md) and
[*Bring your own renderer*](../../page/docs/render-profiles.md)) give each default with its reason and link the run
here. Hardware is named by its class (a desktop GPU, a phone); tool and browser versions and core counts are given as
they were. What is not measured yet says so, with the default that holds until it is.

## Placement grids

The thresholds that tell whether a note on a picture is still current on another version (`imageDiffMean` 2.0 and
`imageDiffCell` 24 in `internal/service/image_place.go`; [*Thumbnails and previews*](../operations.md#thumbnails-and-previews)) were tuned
on 2026-12-12 on 400 pin boxes (a 20 × 20 lattice) a pair:
- a concept painting against itself saved as JPEG quality 90 stays current everywhere (box means at most 1.21, any cell
  at most 10; the whole picture 0.36);
- two concept paintings (one against two others of the same series) are outdated everywhere (box means from 11.0);
- repainted props (five props, each between two of its versions) are outdated on the repainted object (pins there: box
  means 4.2–69, cells 36–167; a window's flat glass pane redrawn in the same grey, 0.99 and 8, stays current) and
  current on a plain backdrop that kept its tone (means from 0.02, cells at most 5);
- a regenerated backdrop whose tone drifted 2–4 levels (means 2.0–3.95, cells at most 9) reads outdated.

Under both thresholds only five boxes of the 2000 had a cell above 12 (13–16, at the edge of a frame or bush that moved
a little).

## Video proxies, HDR and frame hashes

Measured locally on 2026-12-12 with ffmpeg 8.0.1 on 12 threads ([*Media*](../operations.md#media)):
- **Proxy settings** on a 30 s 60 fps 1080 × 1920 H.264 export (201 MB) at four keyframe intervals: GOP 1 152.8 MB in
  6.8 s, GOP 6 122.6 MB in 7.3 s, GOP 30 (half a second) 87.7 MB in 7.1 s, GOP 60 85.4 MB in 7.2 s. The encode runs at
  about 4× real time whatever the interval, and GOP 30 is within 3 % of GOP 60's size. The interval itself was chosen
  by the frame reader ([*Exact frames and scrubbing*](#exact-frames-and-scrubbing)).
- **HDR:** no HLG file was at hand, so a 5 s 1920 × 1080 30 fps SDR clip was rendered to an HLG twin (HEVC
  yuv420p10le, BT.2020, `arib-std-b67`; ffprobe reads it so). The proxy's tone map read it without error. Against the
  clip its SSIM is 0.905 (Y 0.863) and its mean luma 76 against the clip's 107: hable maps darker. Read unmapped as
  BT.709 the twin scores the same (0.906, luma 77). The tone map stays; a real HLG source tunes it.
- **Frame hashes of renders:** three renders of one 30 s export (1800 frames each) share no hash between the newest two,
  and 3 of 1800 between two others, so a re-render outdates every note on it, which errs on the safe side. One clip
  encoded twice with the same settings gives the same 150 hashes, byte for byte.

## Sound: loudness and comparisons

Measured locally on 2026-12-13 with ffmpeg 8.0.1 ([*Media*](../operations.md#media)):
- **Loudness of short sounds:** three 2.5 s sounds read integrated −14.1, −14.7 and −15.0 LUFS (true peak −7.5, −9.7,
  −11.4 dBFS; LRA 0.0), and a 0.4 s tone −21.8 LUFS: ffmpeg's ebur128 gives an integrated loudness even under its 3 s
  window. Where a file's integrated loudness is null all the same, the listening room matches its level by its true
  peak − 10 dB.
- **The tolerance of a comparison:** a 4 s 1 kHz tone at −20 dB, against its Opus encode (the default bitrate) and
  against a second one at 64 kbit/s, differs by −85.4 and −82.4 dBFS over 0.5–3.5 s, and against itself with half a
  second silenced by −43.5 dBFS over the note's 1.8–2.7 s (−48.7 over 0.5–3.5 s). Two encodes land well under −60 and
  the edit well above it, so the tolerance stays −60 dBFS. White noise with half a second silenced reads −46.7 dBFS in
  the band 2–4 kHz; a 200 Hz hum added under that band reads −117.1 in it and −20.0 without it.

## Exact frames and scrubbing

Measured locally on 2026-12-13 in the tests' headless Chrome ([*Media*](../operations.md#media)):
- **Exact frames.** The four encodes of [*Video proxies, HDR and frame hashes*](#video-proxies-hdr-and-frame-hashes),
  100 random frames each (the same frames for every GOP), shown by the page's frame reader (`video/frames.js`: Range
  fetches, VideoDecoder from the GOP's keyframe, an ImageBitmap), two runs: the median frame took 13–14 ms at GOP 1,
  42–43 ms at GOP 6, 110–118 ms at GOP 30 and 179–201 ms at GOP 60 (90th percentile 18, 69–73, 183–192 and 329–362 ms).
  GOP 6 is the largest whose median stays under 50 ms, so a proxy has a keyframe every 6 frames at every rate (a
  frame's cost is the frames decoded before it), for about 40 % more bytes than at GOP 30.
- **Scrubbing.** A 2.03 s mouse drag across the filmstrip of a 30 s 1280 × 720 30 fps clip (900 frames; its GOP 6
  proxy), in `video.smoke.mjs`, button held, 76 pointer moves: 49 distinct exact frames painted on the canvas before
  release, about 24 a second, and the time read 75 frames. Each panel decodes one frame at a time, only the newest frame
  under the pointer waiting for it (`video/scrub.js`), so the drag never falls behind; at a slower drag every move is
  painted (60 of 60 moves over 2.8 s). The page's Range fetches stay at most 4 in flight (`video/frames.js`) on both
  listeners; there is no lower limit remotely.

## Media on a running server

Measured locally on 2026-12-13 on a release build, on the installed service. Drafts published by an agent, timed from
the publish to each proxy and preview read done (one `transcode` job at a time, so later proxies wait for earlier ones):
- a 4 s 24 fps self-test clip: its `video-proxy` (115 KB) under 8 s;
- a 30 s 60 fps 1080 × 1920 H.264 export (201.0 MB) with UI zones in its file meta: `video-proxy` 122.6 MB in 8.2 s,
  filmstrip (304 KB) at 12.3 s, frame hashes at about 20 s, peaks at 7.1 s;
- a 5 s 1920 × 1080 30 fps clip (12.7 MB): proxy 16.1 MB at 9.8 s; its HLG twin (7.6 MB) proxy 7.4 MB at 12.9 s,
  marked "HDR shown as SDR";
- a listening room of 6 WAVs (6 s, 576–583 KB each) and a stems version of 6 WAVs (3.6–8 s, 646 KB–1.4 MB): stats and
  peaks of all 12 within 7 s; none gets an `audio-proxy` (all under `SPIFFA_AUDIOCOPY_MIN`, all WAV). All 21 derived
  files done, none failed.

In a desktop Chrome on a GPU at 1440 px (both themes) and 390 px: the video viewer with Title, Action, 9:16 crop and a
UI-zone guide; Wipe and Side by side against the version before; the listening room playing level-matched; notes on a
frame and on a range and band with their pictures in Conversation; Screenshot of a frame and of a sound; a clip and a
WAV attached to a reply; a WAV dropped on the Assets list. No console error.

Not yet measured on phones: frame steps at 24 and 60 fps, decode time and memory of 3-minute WAV, FLAC and Opus, room
switching under the 200 MB budget, and a 2-minute scrub remotely. No phone fallback is applied: frame
fetches stay as they are, and the budget stays 200 MB on a phone and 1 GB elsewhere until it is.

## The waveform

Measured locally on 2026-12-13 in the tests' headless Chrome ([*Media*](../operations.md#media)): wavesurfer.js 8.1.1
given a sound's peaks and duration, its media a stand-in player with the members its own Web Audio player has, timed
by an `AudioContext` clock, for 180 s of play (10,801 frames). Its cursor, read in its own frame tick, stayed within
11.7 ms of the clock (under one frame at 60 Hz); its mean offset was −0.04 ms over the first 600 frames and −0.005 ms
over the last 600 (no drift); clicks at 25, 50 and 90 % of its width put the player at exactly 50, 100 and 180 s of
200; and `decodeAudioData` was never called. So the audio viewer draws its waveform with wavesurfer
(`page/src/media/Waveform.jsx`), and the Web Audio player of the listening room can take the plain player's place under
it; the fallback, a canvas of the peaks' min and max per pixel with regions of Spiffa's own, was not needed.

## Looks on a GPU

Measured locally on 2026-12-12 ([*Captures*](../operations.md#captures)): Windows Chrome on a desktop GPU through
`--cdp`, WebGPU, a project's own WebGPU look, a tree prop's stand over 120 frames: 3.6–7.1 ms a frame across four runs,
every tree drawn. The same stand on the local headless shell draws on WebGL2, which hides WebGPU-only failures: judge
such a look through the GPU browser.

## Pictures on a running server

Measured locally on 2026-12-12 on the installed service, pictures published as drafts through MCP and the CLI, the
derive processes sampled every 0.1 s ([*Thumbnails and previews*](../operations.md#thumbnails-and-previews)):
- zoom tiles of a 6060 × 7640 RGB sheet (19 MB) took about 4.1 s at a peak of 124 MB, of a 4096² RGB texture (19 MB)
  about 2.5 s at 111 MB; its thumbnail 0.1–0.3 s at about 100 MB; each placement grid under 0.3 s and at most 106 MB;
- a sheet published behind another picture in the one `vips` lane showed "Making zoom tiles" over its stand-in and drew
  its tiles by itself about 9 s later, with no reload;
- six JPEGs named `.png` were stored as `image/jpeg` with their right pixel sizes;
- Read colour on the texture answered within the 2.5 s the check waited after a click.

In a desktop Chrome every compare mode drew two versions and two pictures of different shapes (848 × 1264 against
683 × 1024: B at A's width with its muted line, Difference disabled); a passage note moved two lines down with a commit
above it on a branch registered from a throwaway clone. An agent run headless (`claude -p`) stopped at the permission
prompts for Spiffa's tools; allowed only `list_threads`, `get_thread`, `get_asset`, `reply` and `spiffa` in Bash, it
read the crops and the quote and answered each note by its words.

## Uploads

Measured on 2026-12-13 ([*Uploads*](../operations.md#uploads)):
- **Storing a finished upload** (`BenchmarkIngestOwnedLarge` in `internal/service`, `SPIFFA_BENCH_BIG=1`, on the local
  machine's WSL ext4 disk): storing a 2 GiB upload that was just written takes 2.5 s (about 860 MB/s: hash, `fsync`,
  rename), so a 4 GB file takes about 5 s, well inside the request's 2 minutes; the finishing request answers after the
  store, with no polling.
- **Local pieces**, with a release build: a desktop Chrome at `http://localhost:7531` attached a 298 MB video to a reply
  as one upload: the `POST` and five `PATCH`es of 50 MiB each (130 ms each, the last 0.45 s with the store), 2.6 s in
  all. The stored blob's hash was the file's `sha256sum`. The server logged no error.
- **Remote pieces:** not yet measured on a phone's uplink: over Wi-Fi (10, 25 and 50 MB files, each `PATCH`'s time,
  `Location` on the remote address, a 300 MB upload with Wi-Fi off and on and a 30 s lock) or a mobile network. The
  remote piece stays 16 MiB; if a 16 MiB `PATCH` takes over 60 s on a mobile network, the piece becomes
  8 MiB.

## The desktop app

Checked on 2026-12-13 on Windows with WSL, against a running Spiffa ([*Building the desktop app*](../desktop-app-build.md)):
- **Times and sizes:** the first `build` took about 3.6 min (the workspace's tests 80 s, then clippy, the release build
  and the bundle 135 s); a repeat `build` with nothing changed 43 s. `spiffa-app.exe` is 2.1 MiB (2,238,464 bytes), the
  installer (`Spiffa_<version>_x64-setup.exe`) 913 KiB (934,955 bytes).
- **WebGPU in the window** (WebView2 158.0.4370.61, a desktop GPU): WebView2 gives the page WebGPU with no flag. With
  only `--remote-debugging-port` (run A) and with `--enable-unsafe-webgpu` added (run B) alike, `isSecureContext` and
  `!!navigator.gpu` are `true`, `requestAdapter()` answers with a desktop GPU's hardware adapter, and a model page's
  `spiffaViewer.info()` says `backend: "webgpu"`, the panel `ready`. So the app's `WEBGPU` is `false` and the window
  keeps wry's own WebView2 arguments.
- **Install, update and uninstall** worked as [*Install*](../desktop-app.md#install) gives them.
- **End to end:** the window opened on `http://127.0.0.1:7531/`; the log's badge count equalled
  `curl -s 127.0.0.1:7531/api/assets?waiting=1 | jq 'map(.awaitingOwner)|add // 0'`; `explorer.exe
  "spiffa://a/<slug>/v/<n>#t-<id8>"` showed that thread in the window; `spiffa open --base main <branch>` in WSL showed
  the code review in the window, not in a browser.
- **Not yet checked:** pairing a device from the tray (its **Pair a device**), the tray's Quit, and a log-on after a
  Windows restart with WSL stopped, so `BOOT_WAIT` stays 90 s until that log-on is timed.

## The panel pool

Run on 2026-12-09, before the panel pool was written ([*Panels and
devices*](../../page/docs/render-profiles.md#panels-and-devices)): three r187 `WebGPURenderer`, its **WebGPU** backend
in Windows Chrome 158 (a desktop GPU, D3D11, over CDP) and its **WebGL2** backend there and in the headless shell
(SwiftShader). The script and its results were kept outside the repository.

1. **Spiffa's own renderer through `CanvasTarget`:** one renderer drew two canvases of different sizes (320 × 240 and
   200 × 150), each read back in the drawing task after both were drawn, three frames running: each showed its own
   picture at its own size, on WebGPU with one renderer, on WebGL2 with one each.
2. **A borrowed renderer drawing 2, 3 and 4 scissored panels on one 640 × 480 canvas** (side by side, three across,
   2 × 2), each panel its own scene and camera, all drawn in one task: each panel's box was byte-identical to that panel
   drawn alone, with `factory-min` (ACES, sRGB output; also with a colour background in every panel's scene, which
   makes three clear on each pass) on WebGPU and WebGL2, and with a project's own look (`createRenderer` and
   `setupScene`, `renderFrame` and `capture` mapped away by a test export map) on WebGPU and WebGL2. One panel drawn
   alone in the next frame left the other boxes empty, on both backends.
3. **A look with no output transform** (`factory-min` with `NoToneMapping` and linear output): on WebGL2 the scissored
   panels drew as above; on WebGPU each pass cleared the whole canvas, so only the last panel drawn showed (the others'
   boxes 28 to 61 % different from their pictures alone).

## Two copies of three, and rehoming

Run on 2026-12-09, before the profile code was written ([*Your models in your three:
rehoming*](../../page/docs/render-profiles.md#your-models-in-your-three-rehoming)), on three r187 `WebGPURenderer` with
its **WebGPU** backend in Windows Chrome 158 (a desktop GPU, D3D11, over CDP) and its **WebGL2** backend in the
headless shell 153 (SwiftShader). Each draw: a fresh renderer from the profile at 1920 × 1080, the model framed the same
way, its first clip at 0.4 s and every morph weight at 0.5, three frames, the fourth read from the canvas in the task
that drew it, compared byte for byte. Profiles: `factory-min` (Spiffa's neutral light) and **a game look** (a project's
own build of its game's renderer at `createRenderer`, `setupScene`, `renderFrame`, midday). Models: a rigged character
(skinned, morphs, clips, KTX2, meshopt), a character LOD (one mesh, one morph, a PNG texture, no skin), a prop (KTX2,
meshopt) and a GLB with a point, a spot and a directional glTF light. The script and its results were kept outside
the repository.

1. **A rehomed graph draws exactly as the profile's own three loading the same GLB:** byte-identical, every pixel, on
   both backends, for both profiles and all four models (8 of 8 comparisons on each backend). The reference was the
   profile's own `GLTFLoader` of its revision, bound to its namespace.
2. **Without rehoming, Spiffa's r187 objects in another r187 copy's renderer** drew byte-identically on both backends:
   meshes (`box.glb`), skinned meshes and morphs (`skinned.glb`, the rigged character), meshopt geometry, KTX2 textures
   (the prop, the rigged character), plain PNG textures (`textured.glb`), a `DataTexture`, the classic materials
   (`MeshBasicMaterial`, `MeshLambertMaterial`, `MeshPhongMaterial`, `MeshStandardMaterial`, `MeshPhysicalMaterial`,
   `MeshToonMaterial`, `MeshNormalMaterial`) and render targets (Spiffa's `RenderTarget` drawn into by the profile's
   renderer and read back). **Lights did not:** with `factory-min` the GLB's glTF lights from Spiffa's copy drew 28,803
   pixels (WebGL2) and 28,793 pixels (WebGPU) differently, up to 36/255, and in a WebGL2 run with the cases in another
   order Spiffa's lights broke the profile's shaders (a GLSL type mismatch in the light's node) and drew 108,667 pixels
   differently. (With the game look's stage the two drew the same.) Lights are never handed over as they are.
3. **Rehoming into another revision** (the `other-revision` fixture, three 0.186.1, against its own 0.186.1
   `GLTFLoader` and basis transcoder): byte-identical on both backends for all four models.
4. **Rehoming eight characters and a tree stand** (eight rigged characters and a kit of nature props: 9 models, 209
   nodes): 3.3 ms in all on WebGL2 (0.2 to 0.7 ms a model) and 2.2 ms on WebGPU, at the browser's 0.1 ms timer
   resolution; the JavaScript heap grew by 388 KB and 377 KB, and the array buffers' backing store by 11 KB (the
   rehomed skeletons' bone matrices): the vertex and texture data are shared.

**Decided:** rehoming is how a profile with a `THREE` export draws, at any revision whose classes it needs (3); the
fallback `loadModel` hook is not needed (1). Tier 0 without a `THREE` export is offered for r187, with the model's glTF
lights left out and its words (2).

## The clipping probe

Run on 2026-12-09 ([*The clipping probe*](../../page/docs/render-profiles.md#the-clipping-probe)): a check that the
clipping probe and the frame-into-target probe answer right, on three r187 `WebGPURenderer`'s **WebGL2** backend in
the headless shell (SwiftShader) and its **WebGPU** backend in Windows Chrome 158 (a desktop GPU, D3D11, over CDP).
Each case is a fresh panel on `parts-v1.glb` (for the game look, a rigged character) in its first view; "cleared" and
"kept" are the clipping probe's shares, "frame Δ" the frame probe's largest channel difference between its canvas and
target readings. The script, kept outside the repository with its results, noted the readings through a copy of
`runProbes` that wraps the real one.

| Look | WebGL2: clipping (cleared, kept) | WebGL2: frame (frame Δ) | WebGPU: clipping (cleared, kept) | WebGPU: frame (frame Δ) |
|---|---|---|---|---|
| Spiffa's defaults (Spiffa's own three and renderer settings through the profile path, its neutral light) | passes (1, 1) | does not apply | passes (1, 1) | does not apply |
| the fake profile | passes (1, 1) | passes (0) | passes (1, 1) | passes (0) |
| the fake with `ignoreClipping` | fails (0, 1): "This look ignores clipping: the section shows clay" | passes (0) | fails (0, 1) | passes (0) |
| `factory-classic` (a classic `WebGLRenderer`, material planes) | passes (1, 1) | does not apply | passes (1, 1), on Chrome's WebGL2 (D3D11) | does not apply |
| the fake, its `renderFrame` leaving linear, un-tone-mapped colours in the target | passes (1, 1) | fails (128): "Captures from this look are not graded: Spiffa uses the plain render" | passes (1, 1) | fails (191) |
| three's `film()` grain over `pass()` | passes (1, 1) | passes (0) | passes (1, 1) | passes (0) |
| A game look (a project's own build: `createRenderer`, `setupScene`, `renderFrame`; the glTF's own materials, midday) on a rigged character | passes (1, 1) | passes (0) | passes (1, 1) | passes (0) |

The model covered 528 to 662 of the probe's 4,096 pixels. The draw probe's largest difference was 243 to 255 for the
fixtures and 198 for the game look. A section with caps on `box.glb`, cut at `x = 0` and seen from its right, showed
the cap colour at the cut on both backends: `216,52,63` on Spiffa's own renderer (WebGPU: through its shared renderer's
`CanvasTarget`) and `226,47,61` (WebGPU `226,47,60`) graded by the fake's look (the cap colour was then `#d8343f`; it
is now `#e0389f`).

**Decided:** the probe's thresholds stand (8, 90 %, 1.5 pixels).
