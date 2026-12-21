# The spiffa command

Every `spiffa` command, what it prints and the rules it follows, for agents, scripts and the people who run Spiffa;
`spiffa install` and `spiffa uninstall` are in [*Install, uninstall and the desktop app*](install.md). The overview of
Spiffa is in the [README](../README.md).

```
spiffa serve                                   # the server, in the foreground, on http://127.0.0.1:7531 and 127.0.0.1:7532
spiffa open                                    # the current branch against the default branch
spiffa open feature-x                          # one branch
spiffa open --base main part-1 part-2 part-3   # a stack: each part against the one before
spiffa open main..feature-x                    # an explicit range
spiffa compare COMMIT [--to COMMIT] [--item N] [--review SLUG] [--no-browser]
spiffa list [--repo DIR]                       # code reviews
spiffa publish char-06 --kind image --file image=front.png --file render:side=side.png --note "the cap" [--draft]
spiffa publish scene-x --kind scene --file scene:7=draw.json --source-json '{"commit": "…"}'   # where it came from
spiffa publish char-06 --file model=char.glb --profile mygame [--copy NAME] [--arg NAME=VALUE]...   # seen in a render profile's build
spiffa publish plan --git docs/plan.md [--branch B] [--name NAME]   # a text in git: the branch's commits that change it are its versions
spiffa publish clip-01 --kind video --file video=cut-a.mp4 --file video=cut-b.mp4 --draft   # two cuts, named by their files
spiffa publish clip-01 --kind video --file video=short.mp4 --file-meta short.mp4='{"uiZones":[{"name":"caption","top":0.8,"bottom":1,"left":0,"right":1}]}'
spiffa publish room-01 --kind audio --file mix:today=today/near.wav --file mix:today=today/far.wav --file mix:a=a/near.wav --file mix:a=a/far.wav --file situation:near=ref-near.wav   # a listening room
spiffa publish car --kind model --file model=car.glb --lod 'model=model:body,wheel_*' --lod 'lod:far=model:body_far,wheel_*@14'   # LOD levels
spiffa lod car 1 [--lod KEY=FILE[:NODES][@FROM|%SIZE]... | --lod-json FILE|- | --keep-detected | --clear]   # a model version's levels, or a change
spiffa promote char-06 3                        # draft v3 becomes the newest version
spiffa purge char-06 2                          # v2's files go at the next garbage collection a day on (the owner only)
spiffa archive char-06 [--reason TEXT] [--session ID]   # an agent's own untouched asset at once, else a request (the owner: at once)
spiffa request purge char-06 2 [--reason TEXT] [--session ID]   # an agent asks the owner to remove v2's files
spiffa requests [--all]                        # the requests waiting for the owner, newest first (--all: every one)
spiffa versions [ASSET] [--json]               # versions, newest first; a code review's heads per item (also: heads)
spiffa version ASSET [N] [--json]              # version N's files; without N the newest that is not withdrawn
spiffa threads [ASSET] [--version N] [--all] [--awaiting] [--json] [--images DIR]   # threads, each spot in words (also: comments)
spiffa reply 1a2b3c4d "done in abc123" --resolve [--fixed-in N]   # N: the version that fixed it
spiffa comment 1a2b3c4d "the log of v3" --attach build.log [--attach PATH]... [--role ROLE]   # a reply with files (TEXT - reads stdin)
spiffa resolve ID [--fixed-in N] | spiffa reopen ID   # a thread id, or its first 4 or more characters
spiffa link char-06/head part_of char-06 [--note TEXT]
spiffa category char-06 [characters/heroes | --clear]   # the asset's category, or a set of it (also: publish --category CATEGORY)
spiffa rename props/lamp lamp [--entry-of old-lamp] [--reason TEXT] [--session ID]   # an agent asks the owner; the owner renames at once
spiffa url [ASSET [N]] [--thread ID] [--json]  # a page's local link and its remote link
spiffa capture char-06 [N] --view front --size 800x600 --out front.png   # a picture of a version in the 3D viewer
spiffa capture char-06 --thread 1a2b3c4d     # from a note's camera, view and pose, on its version
spiffa capture car 1 --lod far | --lod auto --query d=20   # at a LOD level, or the one its distance draws
spiffa capture char-06 --shots shots.json --out pictures/ --cdp "$WS"   # one PNG a shot, one page load, in the browser at WS
spiffa capture char-06 --hold --no-overlays --json   # the clock held from the start, no SVG layers, the answer as JSON
spiffa wait [ASSET] [--timeout S] [--session ID] [--repo DIR]   # the owner's next feedback new to the session
spiffa inbox [--brief] [--session ID] [--hook [--format text|json]]   # what awaits an agent in this checkout's project
spiffa whoami [--as NAME] [--json]             # which agent spiffa runs as here, or the owner, and why
spiffa mcp [--agent NAME]                      # the MCP tools over stdio, for a client that starts a command
spiffa connect [CLIENT...] [--hook | --no-hook] [--no-skill]   # connects the agent clients named, else every one found
spiffa connect CLIENT --print [--windows]      # how to add Spiffa to a client by hand, or to any other under a name of yours
spiffa connect --list | spiffa connect --instructions   # the clients Spiffa knows; what to tell one that reads no skills
spiffa disconnect CLIENT...                    # takes back what connect gave the clients
spiffa pair                                    # a link and a QR code that pair a device for remote access (the owner only)
spiffa remote [quick-tunnel|off]               # how other devices reach Spiffa; on by a quick tunnel, or off (the owner only)
spiffa token --headers-json --agent NAME | spiffa token list | spiffa token revoke ID
spiffa profile list | spiffa profile record ID --dir DIR --entry FILE [--source JSON]   # the render profiles spiffa.json gives; a build stored as it is (the owner only)
spiffa profile build ID [--copy NAME] [--arg NAME=VALUE]...  # a build of a registered profile (agents too)
spiffa profile builds ID                       # a profile's builds, the newest first, each with its state (agents too)
spiffa profile retire ID                       # retires a profile of no project, its builds kept (agents too)
spiffa profile check ID [--build B | --copy NAME] [--model PATH [--file ROLE=PATH]...] [--json]  # the conformance checks of a build (agents too; page/docs/render-profiles.md)
spiffa project                                 # this checkout's project, its settings and its checkouts
spiffa project add FOLDER                      # makes the project of FOLDER known, as a publish from it does
spiffa project check [FOLDER]                  # reads its spiffa.json again: as allowed, waiting for the owner, or why not (Projects and spiffa.json)
spiffa decision list ASSET                     # the asset's decisions in assets.json, one a line with its id
spiffa decision add ASSET --text T --from THREAD[,THREAD] [--ref UUID]... [--retire ID]...   # an agent's, answering Make a decision
spiffa decision update ASSET ID --text T --from THREAD | spiffa decision delete ASSET ID --for THREAD
spiffa assets init FOLDER [--strip PREFIX,...] [--dry-run] [--reason TEXT] [--session ID]   # the first assets.json (an agent's asks the owner)
spiffa assets pending [--project DIR] [--json]  # the project's assets.json changes waiting for a branch (Spiffa never writes main)
spiffa assets pick ASSET... | spiffa assets pick --all   # writes them into this worktree's assets.json; refused in the main checkout
spiffa assets adopt [--project DIR] [--reason TEXT] [--session ID]   # main's uncommitted assets.json changes held, its file restored (an agent's asks)
spiffa gc [--dry-run]                          # garbage collection now (the owner only), or what it would remove (anyone)
spiffa start                                   # the server in the background, as a command that needs it starts it
spiffa status | spiffa stop
spiffa setup                                   # what thumbnails and previews need, and only what is not there yet
spiffa doctor [--json] [--strict]              # what works on this machine, what does not, and what to do
spiffa version | spiffa help
```

## Capture

`capture` takes pictures of version N (else the newest, a draft too) in Spiffa's 3D viewer through the automation
contract ([`page/docs/automation.md`](../page/docs/automation.md)): `node derive/capture.mjs` (`SPIFFA_NODE`,
`SPIFFA_DERIVE`) opens the version's
address in capture mode, in the headless shell `SPIFFA_CHROMIUM` names with a profile of its own that it removes, or with
`--cdp WS` in the browser at that DevTools address, in a context of its own that it closes and nothing else. Its flags
become the address's keys: `--role`, `--lod` (a level of the version by its key or name, `far` or `lod:far`, `near` for
`model`, sets `role`; `auto` or `game` sets `lod`; a level the version lacks is refused, "no level roof in v1: model,
lod:far"; `--role` with it is refused), `--profile P[:BUILD]`, `--view NAME` (`preset`; `1`–`9` the asset's bookmark from
its `meta.views`), `--cam px,py,pz,tx,ty,tz,fov[,height]` and `--query 'k=v&…'` for any other key; `--thread ID` (4
characters or more of the id, among the asset's threads) takes the note's version unless N is given, and its camera,
view (file, or the level a note was made at, override view, look with its settings, Rig X-ray, concept picture, Size, figure, lineup, stand) and pose.
A flag that replaces the note's or bookmark's camera (`--cam`, a named `--view`) drops its orthographic projection
too, and one that names another look (`--profile`, `--copy`) drops that look's settings (another build of the same look
keeps them); `--copy NAME` (a name of 1 to 40 lowercase letters, digits and `-`, refused before anything runs) takes the newest done
build of that copy of the look (`--profile`'s, else the asset's own), and with none asks for one and waits for it
within `--timeout`, then fails naming `building` or `build-failed`. `--shots FILE` (`-`: stdin) is a JSON list
`[{"name", "view"?, "cam"?, "size"?, "step"?}]` (a view patch as `setView` takes it, a camera as `setCamera` does, a
size `WxH`, seconds of `step`), all in one page load, a `<name>.png` each in the `--out` folder. `--hold` sets the
address's `hold=1`: the clock held from the page's start, as after `spiffaViewer.step(0)`, so every panel's stage and
stand start held before their first frame and move only by a shot's `step`, and the same view draws the same picture
each time. `--no-overlays` takes the pictures without the SVG layers that are on (the Rig X-ray, a lineup's names).
Defaults: 1280 × 960,
120 s for the page (and for a build's wait), `./<slug with / as _>-v<n>.png` (with `--shots`, that folder without
`.png`). It prints a line a picture, `<out> <w>×<h> <backend> <adapter description>`, and with `--measure FRAMES`
`<ms> ms a frame over <frames> frames (<gpuWait>)`; `--json` prints capture.mjs's answer, `{loads, backend, adapter,
shots: [{name, out, width, height, panels}], measure?, console, offOrigin}`: each shot's `panels` as `spiffaViewer.info()`
tells of them as it was taken (the look drawing, its state, words and probes), `console` the page's console errors and
warnings and its uncaught errors, `[{type, text}]` with `type` `error`, `warning` or `pageerror`, in the order they came,
and `offOrigin` the address of each request the page made to another origin than Spiffa's (`data:` and `blob:` are none). A panel in a failing state
(a draw the GPU refused among them, named with the GPU's words, and never timed by `--measure`), a page not ready within the timeout, a look drawn in Three.js in place of the one asked for (no build, building, build
failed) or a `--cdp` address that does not answer fails with capture.mjs's line, exit 1 and no picture.

## Code reviews and the server

`--repo DIR` picks another repository, `--title TEXT` names a review (and renames one opened again) and `--no-browser`
only prints the URL. `list` prints each code review's slug, open threads, name and checkout folder. A review is a code
asset, named by its slug, such as `tools/feat-spiffa`. Without an asset or `--review SLUG`, `threads`, `versions` and
`compare` read the code review of this checkout that was opened or written on last; another worktree's reviews are not
this checkout's. What awaits an agent on every asset of the project is `inbox`'s, then `threads ASSET --awaiting`. A command that needs the server starts `spiffa serve` in the background when nothing answers on the port,
and replaces a running server of an older version: `spiffa serve` takes the port, stopping that server, before it opens
the database. Nothing replaces the server of a newer Spiffa (semantic versions: 0.3.0-dev comes before 0.3.0): an older
one's commands, its `spiffa mcp` and its token helper go on with it, and when it refuses what they ask, the error names
the newer version and its program. A server leaves a database that a newer Spiffa has changed as it is, and says which
version that was. Then install that version, or a later one, again: that is all it takes. Only if you must go back to the
older one: Spiffa copies the database before each migration into `SPIFFA_HOME/snapshots/spiffa-<UTC time>.db`; stop
Spiffa and copy the one from before the newer version first ran over `spiffa.db` (with no `-wal` or `-shm` beside it).
What was done since, in reviews and settings that the database holds, is lost. `spiffa start` starts it the same way, with no terminal or window of its own, and prints `running on <URL>
(version <v>)`; a server of its version or a newer that runs already is left as it is. A server that has taken the port answers
there from then on that it is starting, until it is ready, as while it unpacks its tools or migrates its database: a
command waits for it up to 10 minutes, and when that takes more than a second says so, with where its log is and that
`spiffa stop` ends it. Ctrl+C ends the wait, not the server. After the 10 minutes it says since when the server starts, and
leaves it alone. `spiffa stop` returns once the server has finished its requests and its process has ended: on Windows its
program can be replaced only then. `spiffa stop --keep-tunnel`, for an update, leaves a quick tunnel that the server ran up,
says so ("the quick tunnel runs on, at the same address, for the next server"), and the next server goes on with it. It leaves the Spiffa server of other reviews alone, as every command
does: "port \<p> has the Spiffa server of \<home>; set SPIFFA_PORT to use \<own home>". It ends a server that is starting at once; only a migration of its database it waits for, and
says so, and one that does not end within 10 seconds otherwise it kills. A server asked to stop before its migration
begins leaves the database as it is, for the next start. A command or an agent's call that waited for a server which
ends before it is ready, as `spiffa stop` has it do, starts no other: it ends, and says so. A service that fails as it starts is told at once.
An agent's call through `spiffa mcp` waits for the start as long as its client lets a call run, then says to try again. A
program on the port that gives no answer for 10 seconds is another program's. With `spiffa install`'s unit ([*Install*](install.md)), which serves the `SPIFFA_HOME` on the
`SPIFFA_PORT` install ran with,
the server on that port is the unit's: a command of the program the unit runs, with that home and port, has systemd
start `spiffa.service` instead, or restart it when a server of an older version answers; `spiffa stop` stops the unit
(`systemctl --user stop spiffa.service`), until a command needs the server again or the next log in. When that takes
more than a second, `spiffa stop` says that it waits, and for a migration when it is one; Ctrl+C ends the wait, and the
server goes on ending. On macOS
the LaunchAgent takes the unit's place. Where systemd or launchd cannot be reached, as from a shell without the user's
bus or over ssh to a Mac nobody is logged in to, a command starts a server of its own, which `spiffa stop` stops; a
server that systemd runs `spiffa stop` then leaves, and says so. The unit's
`spiffa serve --service systemd` takes the port from any server of its reviews that is not a newer Spiffa's, even one of
its version, which `spiffa serve` without `--service` leaves running. When the port is held by a program that is not a
Spiffa server, by the Spiffa server of other reviews or by a newer Spiffa's, or a newer Spiffa has changed the database,
`spiffa serve` says which and ends with exit status 78 (sysexits' `EX_CONFIG`), on
which the unit is not restarted; with `--service launchd` it ends with 0, as launchd starts an agent again only after an
error. `--service` is for spiffa's own service alone; it also names the log that `status` and the API give. A server that
systemd started without it, from a unit that Spiffa 0.2.4 or earlier wrote, does the same as with `--service systemd`.

## The app's start

`spiffa start --app [--unless-stopped]` is the [desktop app](desktop-app.md)'s. It has the app's Spiffa run and prints one
line of JSON, with exit status 0: `{"state": "…", "url": "http://127.0.0.1:7531/", "home": "…"}`.
- Which Spiffa that is: the one of `SPIFFA_HOME`, when the app's own environment has it; else the one whose server runs as
  the service of this log-in session, `spiffa.service` or the LaunchAgent, with the port it has there; else the one in the
  standard home. `SPIFFA_PORT` and `spiffa.env` then say the port as for every command,
  unless a server of that home runs on another one.
- `state` is `running` or `starting` (it has its port, and takes longer than 2 seconds to be ready), `stopped`,
  `not-set-up` (that home has neither a database nor an `install.json`: none is made) or `failed`, with `why`, a sentence,
  `do`, what to do about it, and `said`, the error as a command gives it. What to enter or open is between backquotes.
- A server that runs is left as it is, of whatever version. Else the service is started, or a server in the background.
- `--unless-stopped` leaves a Spiffa that `spiffa stop` stopped as it is (`stopped`). The app gives it when it starts Spiffa
  by itself, not for the owner. `spiffa stop` and `spiffa uninstall` leave the empty file `stopped` in `SPIFFA_HOME` for it,
  and every server that starts, by a command, the service's manager or the app, takes it away.

`spiffa install --app`, which the app's **Set up Spiffa** runs, and the macOS app at the first start of each of its
versions, installs for that same Spiffa.

## Categories and renames

`category ASSET` prints `<slug>  <category>`, `none` for none, a part's with
`(<asset>'s)` after it. `category ASSET CATEGORY` (or `--clear`, none) sets it, as `PUT /api/assets/{slug}/-/category`
with this checkout's folder, and prints `Category of <slug>: <category>`, the category the asset has now; when the main
folder's `assets.json` entry names another, a line says that it wins until your branch merges; then the message of the
write into this checkout's `assets.json` ([*Where data lives*](data.md)), when there is one.
`publish --category CATEGORY` sets it
with the version, a part's refused. `rename OLD NEW` gives the asset the flat slug NEW, with its parts, and `--entry-of
ASSET` gives it that asset's `assets.json` entry too: an agent's files a request of kind `rename` and prints "Asked the
owner: request \<id8> · \<URL>", as `archive` does; the owner's renames at once (`POST /api/assets/{slug}/-/rename`) and
prints `Renamed OLD to NEW.`, a line for each part, then what is left to do in `assets.json`, when anything is.

## Versions

`versions` prints a line per version, newest first, drafts and withdrawn versions too, each marked:
`v3 in_review (draft) · Claude Code · 2026-12-08 14:02 · B · the note's first line`; an imported version has no author.
MCP's `get_asset` lists them in the same lines, with the time as stored.
`versions --json` prints them as `GET /api/assets/{slug}` lists them, an array of `VersionBrief`, also for a code review:
`[{"number": 3, "label": "", "note": "…", "author": "Claude Code", "authorKind": "agent", "created": "2026-12-08T12:02:00.000Z",
"status": "in_review", "draft": false, "withdrawn": true, "source": {"commit": "…"}}]`, where `status` is `in_review`,
`approved`, `changes_requested`, `declined` or `superseded`, `withdrawn` is there only when true, and `source` is the object the
version was published with (`{}` for none). `version ASSET N` prints version N's files, a line each,
`role · name · hash · size bytes`, `role · name · missing: reason` for a file Spiffa has no bytes of,
`role · name · purged: 2026-12-08 14:02` for a purged one, or `vN has no files`; without N, the newest version that is
not withdrawn, a draft too, else the newest, which is also where a thread on the latest goes when no version counts.
`version ASSET [N] --json` prints the version as
`GET /api/assets/{slug}/-/versions/{n}` answers, a `VersionDetail`: the brief's fields above and
`{"files": [{"id": 7, "role": "model", "name": "char.glb", "hash": "<sha-256>", "size": 123, "mime": "model/gltf-binary",
"meta": {}, "missing": "not found when it was imported", "view": {…}, "tiles": {…}}], "commits": [], "verdicts": [], "picks": [],
"profile": {}, "build": null}`, where a missing file has `hash` `""`, `size` 0 and `missing`, the reason, which a stored
file leaves out, `view` is there for a model with a light copy only, and `tiles` for a picture with zoom tiles only:
`{state, hash, error, thumb}`, `state` `queued`, `running`, `done` (with `hash`, the zip `GET /api/tiles/{hash}/…` serves)
or `failed` (with `error`), and `thumb` the picture's done thumbnail, `""` while it has none. Bare `spiffa version` prints spiffa's own version.
`publish --source-json JSON` gives the version's `source`, which must be a JSON object, such as
`{"repo": "mygame", "branch": "main", "commit": "<40 hex>", "dirty": false}`; anything else is refused before the
server is asked, "give --source-json a JSON object". The server refuses a source whose `tool` is `viewer-import`, even
as one of two `tool` names, which marks the versions the import brought in: only the import writes it.

## LOD levels

`publish --lod KEY=FILE[:NODES][@FROM|%SIZE]` (repeatable, nearest first) registers a model version's LOD levels
([*A model's LOD levels*](http-api.md#a-models-lod-levels)): `KEY` `model` or `lod:<name>`, `FILE` the role of a `.glb`
of the version, `NODES` node names or paths, comma-separated, `*` a wildcard (none: the whole file), and where it
starts, from `FROM` metres or below `SIZE` percent of the view (`%4` is `size` 0.04); anything else, `far=model` among
them, is refused before the server is asked, "--lod wants KEY=FILE[:NODES][@FROM|%SIZE]". `--lod-json FILE` (`-`: stdin)
gives them as a JSON array of `{key, label, file, nodes, from, size}` in place of `--lod`. `spiffa lod ASSET N` prints
version N's levels, a line each, `lod:far  Far  model: body_far, wheel_*  from 14 m  (registered)` (key, name, file and
nodes, where it starts, and `registered`, `detected` or `files`), and detection's warnings on stderr; with `--lod`,
`--lod-json`, `--keep-detected` or `--clear`, one of them, it changes them first (`PUT …/versions/{n}/lod`): only the
owner and the version's author may. `publish --file-meta NAME=JSON` gives the file whose base name is NAME its `meta`, a
JSON object, such as the model roles a flow map paints when a version has several (`{"models": ["lod:far"]}`, as the
import records them), which the page hands a look as its `flow` for that model
([*Bring your own renderer*](../page/docs/render-profiles.md)). A NAME no `--file` gives or two files share, one given
twice, and a value that is no JSON object are refused before the server is asked, naming it.

## Threads in words

`threads` (and `comments`) prints a code review's threads as Spiffa did: by item, each line comment
with its code, saying when it was written on an older head, and one on an item the review does not have last, under a
heading of its own. Any other asset's threads are each spot in words (`service.AnchorWords`, which MCP's answers use
too): `concept_front.png at 1203,880`, `concept_front.png box 1100,800–1300,960 (200×160 px)` or `concept_front.png
screenshot 1400×900 of 1000,700–1600,1086, 2 pins: 1 at 1203,880, 2 off the
picture` for a picture ([*Anchors*](http-api.md#anchors);
in its pixels, `floor(x · w)`, `floor(y · h)`, with ` (<role>)` after the name when the thread's file role is not
`image`; for a picture Spiffa cannot decode, which has no `size`, in percent: `concept_front.png at 37.5%, 42%` and
`concept_front.png from 30%, 40% to 45%, 52%`), `surface: head_L at (0.020, -0.110, 1.610) Blender, camera front-3/4
left` for a pin on a model (`{kind: "model", pin: {point, node, …}, camera: {position, target, projection}}`, glTF axes),
`screenshot 1400×900, 2 pins: 1 head_L (0.020, -0.110, 1.610), 2 off the model; camera front-3/4 left` for a
Screenshot of a model (`{kind: "model", screenshot: {image}, camera}`, its pins from its first comment's `data`),
`adjust: shoe_R move (0.0, 1.0, 0.0) cm, turn (0.0, 12.0, 0.0)° Blender, size 1.00; mirror on` for an Adjust (each
part's `t_blender` in cm, `euler_blender_deg` and `scale`, then the camera's side when it has one); a note written at a
pose (`pose`) says it before the camera, as in `surface: hand_L at (0.020, -0.110, 1.610) Blender, pose wave 1.240 s,
camera front-3/4 left`, with ` (shapes set by hand)` after the time when its `shapes` are `manual` and it sets some, and
` (the look's rules, other shapes set by hand)` when they are `rules` and it sets some;
`02:13.042–02:15.500 (frames 3193–3252 at 24 fps)` for a range of a video and `00:05.000 (frame 120 at 24 fps)` for
one frame (the time each frame starts, `[h:]mm:ss.mmm`, and the frames at their rate), with `, at 25%, 40%` for a point
or `, from 10%, 20% to 40%, 65%` for a rectangle of the frame, and `screenshot 1080×1920 of 00:05.000 (frame 120 at 24
fps), 2 pins: 1 at 25%, 40%, 2 off the frame` for a Screenshot of it; `00:12.000–00:14.500, 200–800 Hz` for a sound,
with `, 1 pin: 1 00:13.250 at 1200 Hz` for a Screenshot's pins ([*Anchors*](http-api.md#anchors)); each on its file's
role when the
thread has one, and its name when the anchor has one, as `on its mix:today file near.wav`; `plan.md lines 120–122, §6.4 "the hat is red"` for
a passage of a text (its file, its lines, its section as `§` and the heading's leading number, else `§"<heading>"` cut
to 40 characters, and the quote cut to 80) and `docs/x.md lines 12–13 (new) at 3f2a9c1, §2 "…"` for one of a code
review's file, leaving out what the anchor does not hold yet; `scene:7 at (12.3, 0.4, -18.0), on ground, near shed-3 (shed) 4.2 m away; camera map` for a point on a scene
(`, 54.2 m along the path, 2.1 m off its left edge` after the point on a scene with a path), `scene:7 along the path
40.0–75.0 m, left side` for a span, `scene:7 area of 5 corners around (12.0, -18.0), 320 m²`, `scene:7 adjust shed-3
(shed) at 54.2 m along the path, left: 2.0 m toward the path, 0.5 m along it, turn -30°` (on a scene without a path
`at (10.0, 0.0, 4.0): 2.0 m toward +x, 0.5 m toward -z`) and `scene:7 screenshot 1400×900, 2 pins: 1 54.2 m along the
path, left, 2 off the scene; camera map` (`scene.Words`, which needs no draw list, so it reads the same when the file is
missing); any other anchor is its JSON, cut to 300 characters. `--json` prints the threads as the API answers them,
an array.

### Where a note stands

Under a note on a model, a scene, a picture, a passage, a video or a sound, a line says where it stands on the asset's
latest version ([*Placement*](http-api.md#placement)): "Current on v14", "Outdated on v14: the mesh changed since the
note" (on a scene, "the note's spot cannot be matched on that version's draw list, or the draw list is missing", which
claims no change, as a missing draw list is outdated too), "Moved on v14: the path moved, and the note's spot with it"
for a scene's ("the prop it is on moved, and the note with it" for a note on a prop: an Adjust, or a point whose target
has a prop's id), or "Unknown on v14: …" while its stats are made (on a scene, when a draw list cannot be read); on a
picture "Outdated on v14: the picture changed there since the note"; on a passage "Moved on v14, now lines 130–132: the
passage moved, and the note with it" (`, now lines …` also after "Current on v14" for a passage found as it was at
another place), "Outdated on v14: the passage is not in that version as it was" or "Unknown on v14: the passage is not
looked for yet"; on a video "Moved on v14 to 00:01.167–00:01.583 (frames 28–38 at 24 fps): the same frames sit there",
"Outdated on v14: the frames changed there since the note" or "Unknown on v14: the frames are not compared yet", and on
a sound "Moved on v14 to 00:03.000–00:04.000: the same sound sits there", "Outdated on v14: the sound changed there
since the note" or "Unknown on v14: the sounds are not compared yet". A passage's quote is given in full above that line
("Quote, as the source has it:", then each line of the source after `> `, `service.QuoteWords`), and a moved one's
source there below it, the same way, when it reads otherwise ("Its source there:", `service.SourceThereWords`); under an
Adjust, what to apply in Blender (`service.AdjustApply`): a line per part, `- shoe_R: t_blender (0.0000, 0.0100,
0.0000), q_blender (0.000000, 0.104528, 0.000000, 0.994522), scale 1.000, pivot_blender (-0.1000, 0.0000,
0.0800)` (`scale 1` for a part without one), or for a part without one of those fields what it misses, `- cap: missing
q_blender: nothing to apply`, after "Apply in Blender's axes, each part about its pivot_blender (metres; q_blender is x,
y, z, w); mirror on:" (each mirrored partner is listed with its own change).

### Attached files and --images

Each attached file is named by its name (`meta.name`) and role, `notes.txt (attachment)`, or its role alone,
`screenshot`, with its type and address. `--images DIR` writes each thread's pictures into DIR (made when missing) and
names each file under the thread: every picture attached, as `<thread>-<role>.png` (`.jpg`, `.webp`, `.gif`; a second of
a role `-2`), Spiffa's crop of a note on a point or a rectangle of a picture, once made (`<thread>-crop.png`, named
"crop of the picture at 744,1744–1256,2256 around the note", the part of the picture it shows in its pixels,
`service.CropWords`; "being made" until then), Spiffa's preview from a note's camera when it has no picture of its own,
once made (`<thread>-shot.png`, drawn in Three.js; "being drawn" until then), Spiffa's picture of a note on a video or a
sound without a Screenshot, by the anchor's kind, once made: the first frame of its range, cut 1280 px wide from the
playable copy (`<thread>-frame.png`, "Frame 120 of the playable copy, 1280 px wide"), or 800 × 400 of the sound around
its range, a waveform over a spectrogram (`<thread>-sound.png`, "Picture of the sound from 00:01.250 to 00:03.250, the
note's range and band outlined", `service.MediaPictureWords`; "being made" until then), and a 512 × 512 crop around each
pin of a Screenshot, at most 4 a thread (`<thread>-pin-<n>.png`, `service.CropPins`); a Screenshot over 50 megapixels is
not decoded, and a line says its pins have no crops. A picture the server does not give leaves no file: its line says
"could not get it" and why, and the next one is written. With `--json` each thread has its files' paths in `images`.

## As an agent

A command runs as the agent `--as AGENT` names, else `SPIFFA_AGENT`, else `AI_AGENT`, else the agent whose variable its
harness sets in the shell, else as the owner: [*Which agent is at work*](agents.md#which-agent-is-at-work), and
`spiffa whoami`. `spiffa connect` and `disconnect` are in [*Connect your agent*](agents.md). The owner's commands that act at
once need an interactive terminal or, in the owner's own script, `--owner`, which is refused where an agent is at work:
`pair`, `token list`, `token revoke`, `purge`, `rename`, `archive`, `gc` and `assets init` without `--dry-run`,
`profile record` and `assets adopt`.

An agent's requests carry its token (`Authorization: Bearer`), so its replies, resolves and versions are the agent's and
answer what awaits it. The token is kept in `SPIFFA_HOME/agents/<agent>.token` (mode 0600, the folder 0700); when there is
none, the command, as the owner, asks the server for one (`POST /api/tokens`) and keeps it. A revoked token is refused:
delete its file, and the next command makes a new one. `token --headers-json --agent NAME` prints
`{"Authorization":"Bearer …"}`, for an MCP client's `headersHelper`; it is the only command that prints a token. `pair`
refuses whenever an agent applies, as an agent never makes a pairing link. `publish` names files by path, which the
server reads from the project's allowed folders ([*Publishing folders*](projects.md#publishing-folders)), and sends the
project of this checkout (its git common dir). `comment ID TEXT --attach PATH…` replies with files from the local disk attached
(`POST /api/threads/{id}/comments`, attachments by path), each in the role `--role` (`attachment` unless given; it goes
with `--attach` only) and named by its base name (`meta.name`); `TEXT` `-` reads the text from stdin. `wait` waits as
MCP's `wait_for_feedback` does (`GET /api/wait`), for feedback on the asset it names, else in the project of this
checkout (or `--repo`'s) as `inbox` counts it, and exits 0 with "no feedback yet" when none comes. `inbox --hook` is
a client's session-start hook, as the agent `--as` names: it reads the hook's JSON (`session_id`, `cwd`) on stdin, and
prints the brief inbox of `cwd`'s project for that session, as text or with `--format json` as Gemini CLI reads it, then,
when the project has an approved guide, "Project \<handle>: its guide (call get_project for its decisions, folders and
looks):" and the guide, both from one request; nothing when nothing awaits and there is no guide, nor as no agent. It
never starts the server, takes at most 2 seconds, and always exits 0 without a word when it cannot tell, as when the
server is down.

## Status and links

`status` says where the server runs, or, until it is ready, that it is starting there. It also names the server's log
(the journal, `journalctl --user -u spiffa`, when `spiffa install`'s unit runs the server, else
`SPIFFA_HOME/server.log`), and how remote access is, its address read again first as `GET /api/link` reads it ([*Local
and remote links*](mcp.md#local-and-remote-links)):
```
remote: off (the owner turns it on in Devices, or with spiffa remote quick-tunnel)
remote: https://<host> (quick tunnel)
remote: https://<host> (url: your front door forwards to <address>)
remote: https://<host> (direct on <address>, self-signed: safe on your own network only)
remote: https://<host> (direct on <address>, your certificate until <date>)
remote: https://<host> (direct on <address>, your certificate expired <date>)
remote: down: <why>; see <log>
```
A self-signed certificate's fingerprint follows as `certificate: SHA-256 <fingerprint>`. While the quick tunnel is down
`<why>` says how to start it. A listener other networks may reach adds a `warning:`, and direct mode in WSL a `note:`
unless WSL mirrors Windows' networking. `spiffa remote` tells the same, and when turning it off left something running, what
and why, with exit status 1. `spiffa remote off` and `spiffa stop` go on where settings do not read, and name them on stderr;
every other command stops there.

`url` prints a page's links as MCP's
`get_link` gives them ([*Local and remote links*](mcp.md#local-and-remote-links)), or with `--json` as `GET /api/link`
answers (`{local, remote, state, why}`): the Assets page, an asset at its newest, version N, or with `--thread` a thread,
on its own asset without ASSET. `publish`, `promote` and `open` print " · remote: \<URL>" after the local link while remote
access is up; when `GET /api/link` fails after the action is done, they print the local link alone and one line on stderr,
"spiffa: remote link unavailable: \<why>".

## Setup and doctor

`setup` installs what the thumbnail tools ([*The thumbnail tools*](data.md#the-thumbnail-tools)) need, and only what does
not work yet: outside a checkout the tools themselves, unpacked into
`SPIFFA_HOME/tools/derive`; their npm packages, with `npm ci`, in the versions and with the checksums of their
`package-lock.json` (about 15 MB to download); and, unless `SPIFFA_CHROMIUM` names a browser, the headless Chromium build
that the pinned playwright-core names (about 120 MB to download, and 400 MB of disk while it is unpacked), with
Playwright's own installer into Playwright's cache, where the browsers of other programs stay. It needs Node.js 20.9 or
later with npm. It tries what is there first, as `doctor` does: packages that make no picture are installed again, the
optional ones too, whatever your `.npmrc` leaves out, and a damaged browser is installed again.

It notes the Node.js, ffmpeg and ffprobe it found to work, your window's first, in `SPIFFA_HOME/tools/programs.json`, and
the server and every command use those, whatever their own `PATH` has; a `SPIFFA_` setting still wins, and for a program
that is gone the `PATH` is asked again. So after you install one of them, or another version, run `setup` again.

It says each download before it starts, and every 5 seconds how far it is. Ctrl+C stops it. A download that failed or was
stopped is removed, and `setup` run again goes on from there. Two at once take turns. It refuses a `node_modules` that is a
link, as `npm ci` would empty the folder it leads to. It records the browser it found to work in
`node_modules/.spiffa-browser`, and the server draws with that one, also when only your window has the variables that led
to it, such as `PLAYWRIGHT_BROWSERS_PATH`. When there is anything new for the server and one runs, it restarts that one, through
its service where one runs it, whichever copy of Spiffa you run `setup` with; the server then makes the missing
thumbnails, which `setup` says when there are any. It does that too when the server could not make something for want of a
tool that works now. When the server does not come back, it says so ("Spiffa is stopped: run spiffa start") and fails. `spiffa
install` runs it last, once Spiffa is installed and runs: a download that
fails there, or that you stop, is a warning. `uninstall` leaves what `setup` installed.

`doctor` checks, and changes nothing: this spiffa (its version and program), Spiffa's home and the database in it, the
server, its service (its file or task, and what its manager says of it), remote access (its mode, and whether what it needs
runs: the quick tunnel, or the server's remote address and its certificate), git, node, the thumbnail tools (which make a
picture), the headless browser that the server draws with (which it starts once), ffmpeg and ffprobe. It judges the
programs the server uses, as the server that runs tells them, or else as its service would find them, and says when your
window finds others. It prints a line each, `ok`, `missing` (not
installed) or `fail` (there, but it does not work), and under one that is not ok what is off without it and what to do:
```
missing  ffmpeg            not installed
                           off: video and sound previews
                           fix: install ffmpeg, put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup
```
A server that does not run, and no service, are ok: a command that needs the server starts it. A service that is stopped,
that fails again and again, or whose file or program is gone is not, nor is a server that runs with another mode of remote
access than `spiffa.env` says, which it read before. `--json` prints the list
instead, `[{name, state, detail, off, fix}]`. It ends with exit status 1 only when Spiffa's home or its database cannot be used, as
nothing works then; with `--strict` when anything is not ok.
