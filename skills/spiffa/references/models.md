# 3D models, pictures of a model and lineups

Read this when you publish a model, read the owner's notes on one, take your own pictures of one, or show several together. Publishing, reading and answering in general are in SKILL.md.

## 3D models

Publish every model round the owner should look at as a version: `spiffa publish char-06 --kind model --file model=/absolute/path/to/<your worktree>/<file>.glb --note "what changed"`, or `publish_version`; files by absolute path. A test build is a draft (`--draft`, `draft: true`): `spiffa promote char-06 N` makes it the newest once it is right. Spiffa makes the light copy, the thumbnail and the stats itself.

Roles (`--file ROLE=PATH`):
- `model`: the main GLB; `lod:<name>`: one of its LODs.
- `variant:a` … `variant:d` (lowercase only): a round's candidates, which the owner picks from; another `variant:<name>`, such as `variant:nohat`, is shown, never picked.
- `flow`: the paint flow map, or `flow:<mesh>` one per mesh; `texture:<name>`: a texture; `render:<view>`: your own pictures, such as `render:front`; `reference`: what the model follows.
- Several flow maps in one version, such as one per game size: give each the model roles it paints, `--file-meta flow-far.png='{"models": ["lod:far"]}'` (the file's base name; `meta` on a file of `publish_version`), as the import's `meta.models`. A look is then given the one that paints the model it draws.
- LOD levels, nearest first, one `--lod KEY=FILE[:NODES][@FROM|%SIZE]` each (`lod` on `publish_version`: `[{key, file, nodes, from, size}]`):
  - `--lod 'model=model:body,wheel_*'`: the first level is `model`; nodes are names or paths, `*` a wildcard; nodes no level names always show.
  - `--lod 'lod:far=model:body_far,wheel_*@14'`: Far is nodes of the same file, drawn from 14 m.
  - `--lod 'lod:2=lod:2%4'`: a level that is a whole file of role `lod:2`, drawn below 4 % of the view.
  - None given: Spiffa detects `X`/`X_far`, `X_LOD0`/`X_LOD1` or `MSFT_lod` nodes. `spiffa lod ASSET N` prints them; `--keep-detected`, `--lod …` or `--clear` changes them, as does `publish_version` with `version`, `lod` and no files (your own versions only).
- `parts`: the parts file the owner's Adjust moves parts by, JSON `{"spiffaParts": 1, "mirrorX": true, "parts": [{"name": "shoe_L", "nodes": ["shoe_L"], "pivot": [0.08, 0.05, 0.02], "axes": "pca", "mirror": "shoe_R"}]}` (`pivot` in glTF axes, `axes` `pca` or `body`, `mirror` another listed part). Each node must be a node path of the version's `model`, or a name that ends exactly one, or the publish is refused, naming the part and the node.

A project's own look: a version can be seen in a project's own renderer, a render profile its `spiffa.json` gives (`spiffa profile list` lists them, each with its id; the project's own docs or skill say how its builds are made). A changed `spiffa.json`, committed, is a request the owner allows in Spiffa, as a look's module or build command runs in the owner's page. Nothing of Spiffa's ever goes into the project.
- `--profile <id>`: the newest build of the profile's default arguments.
- `--profile <id> --copy try-<topic>`: a build with the argument `copy` (`--arg NAME=VALUE` for any other), such as your own copy of the project, made the way the project's docs say.
- `--profile <id>:<build>`: an exact build, by its output hash or its first 12 hex digits.
- A profile of no project, registered before projects gave profiles, that no one uses any more: `spiffa profile retire <id>` unlists it, its builds kept. A project's profile is retired by removing it from its `spiffa.json`, which the owner allows.

Without a done build of those arguments, `spiffa publish` waits for the one queued or running, else asks for one and waits, then publishes; a build that fails prints the end of its log and publishes nothing. `publish_version` with `profile: {"id": "<id>", "args": {"copy": "try-<topic>"}}` (or `{"id": "<id>"}`, or `{"id": "<id>", "build": "<hash>"}`) does not wait: its refusal says whether a build is running (publish again when it is done), failed (with the end of its log), or how to ask for one.

Reading notes on a model (`get_thread`, `list_threads`, or `spiffa threads ASSET --images ~/.cache/spiffa-notes/<asset>`, which writes the pictures there):
- A pin: `surface: head_L at (0.020, -0.110, 1.610) Blender, camera front-3/4 left`, the node, the point in Blender's axes and the side the camera looks from.
- A Screenshot: the marked PNG, its numbered pins (`data.pins`, each point in glTF axes; the words give each in Blender's axes, or "off the model") and a crop around each pin.
- An Adjust: under its words, for each part, apply `t_blender`, `q_blender` and `scale` about `pivot_blender` (Blender's axes, metres), and whether it mirrors (each partner is listed with its own change).
- "Outdated on v14: the mesh changed since the note": the note was written on a mesh that has changed since; check whether it still holds. "Current on v14": it is about the mesh as it is.

Answer each thread (`reply`, `spiffa reply`), or name it in the `answers` (`--answers`) of the version that answers it. To show a file with your answer, attach it: `spiffa comment ID "TEXT" --attach /absolute/file [--role screenshot]`, or `attachments: [{"path": "/absolute/file"}]` on `reply` and `new_thread`.

## Pictures of a model

Take your own pictures of a version with `spiffa capture` when you need to see a model: to check a change before you publish it as a draft, to look at the spot a note is about, or to compare views. It draws the version in Spiffa's viewer, exactly as the owner's page does, and writes PNGs; send the owner pictures as files, never as links.
- `spiffa capture char-06 [N] --view front --size 800x600 --out /abs/front.png`: version N (default the newest, a draft too) at a named view or `--view 1`…`9`, the owner's bookmark. The named views: round the model `front`, `three-quarter`, `side`, `back`, `top`, `below` (the ground off), `sun-left` (looks with the look's sun from the left; a look with no sun has none); on a figure `throat`, `armpit-left`, `armpit-right`, `hand-left`, `hand-right`, `feet` (found from its bones, else from its proportions); `--cam px,py,pz,tx,ty,tz,fov` places the camera; any other key of the address goes in `--query 'o=clay&xray=1'`; the keys are in the docs (page/docs/automation.md in Spiffa's repository).
- In a look: `--profile <id>` (its newest build of the default arguments), or `--copy try-<topic>` for a build of your own copy of the project. Without a done build of the copy, capture asks for one and waits within `--timeout` (default 120 s; give 900 for a build), then fails naming `building` or `build-failed`.
- Several views: `--shots shots.json --out /abs/folder` with `[{"name": "front", "view": {"preset": "front"}}, {"name": "clay", "view": {"preset": "front", "o": "clay"}}, {"name": "wave", "view": {"clip": "wave", "t": 1.2}}]`: all in one page load, a `<name>.png` each.
- At a LOD level: `--lod far` (a level's key or name; `near` is `model`), `--lod auto --query d=20` (the level its distance draws) or `--lod game` (the look chooses).
- A note's view: `--thread <id>` looks from the note's camera with its view and pose, on the version it was written on. A posed note (`wave 1.24 s`) is captured in that pose. A note "Outdated on vN" was written on a mesh that changed since: capture it at its own version to see what the owner saw, then with `N` (the newest) to see whether it still holds.
- On the GPU: the local headless shell draws WebGL2 without a GPU. For the real GPU, capture in a Chrome that draws on it, by its DevTools WebSocket: `spiffa capture … --cdp <ws://…>` (add `--measure 120` for the time a frame). How to start one, and any lock it needs, is in your project's or environment's own docs.
- Judge a look that draws on the GPU only through the GPU route. A look that draws with WebGPU (a project's own look, the default look of its models when one is registered) may fail only there: a mesh the GPU refuses is simply missing, and the local WebGL2 picture draws it whole. So for any judgement of how such a look looks, or of its frame time, capture with `--cdp`; the local capture is for framing, poses and quick checks. A draw the GPU refuses fails the capture ("model-failed: Couldn't draw this view (The GPU refused a draw …)") and `--measure` gives no time for it.
- It prints a line a picture: the file, its size, the backend and the GPU. A capture that fails names the page's state ("not ready: model-failed: Couldn't load this model", "asked for mygame but drew three: Building the … look", "was not ready after 120 s: loading") and leaves no picture: it never hands you a Three.js picture in place of the look you asked for.

## Lineups

Publish a lineup when the owner should see several models together: a series of characters in a row, or a prop beside the asset it replaces. A lineup is a model asset whose version holds a `lineup` file: `spiffa publish lineup-<name> --kind model --file lineup=/absolute/<file>.json --note "what to compare"`. The file:

```json
{"spiffaLineup": 1, "layout": "row", "members": [
  {"asset": "char-01", "version": 12, "label": "char-01 · 5k"},
  {"asset": "char-02", "version": 9, "role": "lod:far"},
  {"asset": "char-03", "version": 4, "role": "variant:nohat", "yaw": 90}
]}
```

- At most 16 members, each a model version's `.glb` file: `role` names it (`model` when left out, `lod:<name>` or `variant:<name>`), never another lineup, never a withdrawn version and never a draft (promoting a draft renumbers it, and the lineup would name a version that no longer is): promote a draft member first. The publish is refused otherwise, naming the member by its place from 1, its asset and version, as "member 2 (char-03 v5): the version is a draft: a lineup never lists a draft, promote it first".
- `layout`: `row` puts the members side by side in the listed order, feet on the ground; `given` puts each at its `position` (`[x, y, z]` in glTF metres), which every member then needs. `yaw` (degrees about the up axis) and `scale` turn and size a member.
- `label` is the member's floating name; without one it shows its asset and version.
- A pin on a member is a note on that member's version, with `page` naming the lineup: answer it on the member's asset.
- A one-off row for a picture, without publishing, is the `line` key: `spiffa capture … --query 'line=<base64url of the members>'`, the members as JSON as the docs (page/docs/automation.md in Spiffa's repository) give them.
