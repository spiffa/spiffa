# HTTP API

The routes the Spiffa server answers, locally and remotely: who may call each, what it takes
and what it answers, and the shapes of anchors, placement, texts in git and projects. It is for agents, scripts and
people integrating Spiffa; the overview is in the [README](../README.md).

## The server's listeners

The local listener is on `127.0.0.1` (port 7531), and answers only requests whose Host header names it. With remote access on
there is a second one, [the remote listener](#the-remote-listener), for the owner's paired devices alone.
No request of another site's page is answered under `/api/`, a read neither: one whose `Sec-Fetch-Site`, which browsers
send, says `cross-site` or `same-site` (another port of this machine, where any program may serve a page), or whose
`Origin` is not Spiffa's own, is a 403 on both listeners. A client that is no browser sends neither. A link to a page of
Spiffa's works from anywhere; one to a file under `/api/` only from Spiffa itself or the address bar. Writes must also
carry an `X-Spiffa: 1` header, which a page on another site cannot send; no other page may frame Spiffa's. Writes run
one at a time in the database, so parallel agent replies are all kept. The page is an installable web app (PWA).

The local listener (`127.0.0.1:7531`) serves the API below to the page, the CLI and agents, and MCP to agents
([*MCP tools*](mcp.md)); the remote listener serves the API to paired devices, without the routes marked *local only*
(below). Bodies and answers are JSON (the types in `internal/api`, and the service's inputs in `internal/service`); a
body is at most 2 MB and may not have fields the route does not take. A JSON answer is gzip-compressed for a client that
accepts it (`Accept-Encoding: gzip`); a blob goes as it is stored, but a JSON, JS or CSS file whose gzip twin is made
([*Thumbnails and previews*](data.md#thumbnails-and-previews)).

## Who calls

Whoever asks on the local listener without a token is the owner, every program of this machine's among them, so it is for
this machine alone. A front door must never lead there. A request that a front door forwarded to it, which the header
`Forwarded`, `X-Forwarded-For`, `X-Forwarded-Host`, `X-Real-Ip` or `Cf-Connecting-Ip` tells, is a 403 that names the remote
listener's address, the one to point a front door to. One that sends no such header, as nginx without further settings,
cannot be told from a program of this machine, and gets in as the owner.

A request with `Authorization: Bearer <token>` is the agent the token was made for; an unknown or revoked token is a
401. A request without one is the owner. Routes marked *owner* refuse agents with a 403 "only the owner can …". An agent
may change or delete only its own comments, and delete only threads it started. `GET /api/health` and `POST
/api/shutdown` do not ask who calls and need no database, so a server whose database fails can still be found and
stopped. While a server starts, the local listener answers every request with a 503 and `{"error": "Spiffa is
starting"}`, and health with a 503 and `{starting: true, version, pid, home, log, local}`, with `migrating: true` while
it migrates its database; `POST /api/shutdown` ends the start; the remote listener answers nothing yet. On
the remote listener every caller is the owner on a paired device (below).

## Errors

Errors are `{"error": "…"}`: 400 for a request that is wrong as given (an empty text, an unknown role, an id prefix
that is too short or ambiguous, a code anchor on an item the review does not have), 401 for an unknown token or,
remotely, a device that is not paired, 403 for an action the caller may not do (or a write without `X-Spiffa: 1`, or
a request from another site), 404 for an asset, version, thread, comment, link, blob, device, token, profile, build, request or
route that is not there, 409 for a slug taken by an asset of another kind or, as a new asset's or a rename's, an old slug
of a renamed asset (an alias: "\<new> was the slug of \<current> before a rename, and still leads there"), a pairing link while remote access is off or down, a publish in
a profile with no done build of the arguments asked for, a request decided already or an allowed request Spiffa cannot
carry out (never a 403), 413 for a body or file that is too large, 429 for too many pairing
attempts, 503 "the Spiffa server is stopping: try again in a moment" for what the server cuts short as it stops, 504 for a
publish whose files took over 30 minutes to read, and 500 for a failure of the server itself, with a message that names
no file: "the Spiffa server failed; its log says why (spiffa status shows where)". `spiffa status` names the log (`journalctl
--user -u spiffa` when `spiffa install`'s unit runs the server, else `SPIFFA_HOME/server.log`). One rule in the service
(`service.Failure`) gives each error its kind and message, which MCP answers with too. `/api/health` and `/api/shutdown`
with another method are a 405.

## Names

`{slug}` keeps its slashes (`char-06/head`); the routes of an asset follow `/-/`, which no slug has. A slug is at
most 120 lowercase letters, digits, `.`, `_`, `-` and `/`, each part between slashes starting with a letter or digit, and
no part `v` is followed by a part that is a number (`char/v/2` is a 400), so that the page's address of a version,
`/p/<handle>/a/<slug>/v/<n>`, always reads from its end. Slugs are flat: a `/` names a part of the asset before it, so a new slug
with a `/` (a publish, `POST /api/assets`, a text in git) whose asset before its last `/` does not exist is a 400,
`slug <slug>: "/" makes it a part of <parent>, which is no asset. Give a flat slug, such as <flat>, and group it with a
category: spiffa publish --category <parent>, or category in publish_version`. `{slug}` may be an old slug of a renamed
asset, which answers as the asset. `{n}` is a version number, `{id}` a thread or comment id or its first 4 or
more characters, which must match only one.

## Slugs of projects

A slug, an old slug and a profile id are a project's: two projects may each have `char-06`. The routes
that name an asset by its slug (`/api/assets/{slug}` and every route after its `/-/`, `POST /api/links`, the drafts,
`GET /api/events`, `GET /api/ws`, `GET /api/link` and `POST /api/requests`) and `/api/profiles` with the routes under
`/api/profiles/{id}/` take the query `project`: a project's handle, or an absolute folder of a checkout of it, as an
agent's working directory is. A folder that is not there, or one in a repository but in none of its checkouts (inside
`.git`), is a 400 "\<folder> is no checkout of a project: give your working directory", and an unknown handle a 404.
Without `project` a slug is looked up in every project, and one that more than one project has is a 409 "\<slug> is in
more than one project: \<handles>; give the project"; `project=-` finds the asset in no project of the slug alone, for reads
and writes (a 404 when only a project has the slug), as the page at `/p/-/a/<slug>` asks; a publish with it adds to that
asset or makes a new one in no project, and `GET /api/assets` with it lists the assets in no project. A slug written
`<handle>:<slug>` (`-:<slug>` for no project; a slug never has `:`) names that project's asset whatever `project` the call
gives: the page names another project's asset so (a link's other end, a compared version `?vs=<handle>:<slug>@<n>`, a
panel's source, a lineup's members of such a lineup), so two projects' `char-06` stay two; an old `?vs=<slug>@<n>` is the
linked asset of that slug when exactly one link has it, else the page's project's. A profile id is the project's profile, else the one no project
has claimed. The CLI sends the checkout it runs in (`--repo`'s when given) as `project` with every request.

## Roles

A file's `role` is what it is to the asset: `model`, `image`, `video`, `audio`, `text`, `scene`, `data`,
`kit`, `reference`, `attachment`, `flow`, `source` (what the version was made from), `parts` (a model's parts file) or
`lineup` (a lineup's members, the models it shows together), or `lod:<name>`, `variant:<name>`, `texture:<name>`,
`render:<view>`, `mix:<name>`, `situation:<name>`, `flow:<mesh>` (one mesh's flow map), `scene:<key>` (a scene's draw
list) or `data:<key>` (the project's own data the draw list was made from), each name in lowercase letters, digits, `_`
and `-`; a generated scene's key is its seed, with `-rev` for a reversed one (`scene:7-rev`). Any other role is a 400.

## A model's LOD levels

A model version shows one LOD level at a time: a whole `.glb` of it, or a set of nodes inside
one, `{key, label, file, nodes, from, size}`, nearest first (`internal/lod`). `key` is `model` for the first, `lod:<name>`
for the others (a file level's key is its file's role); `label` its name when not Model, Mid, Far or the name after
`lod:`; `file` the role of a `.glb` of the version (`model` or `lod:<name>`); `nodes` patterns on the file's node paths,
each matching a whole path or its last segment, `*` a wildcard within a segment, a match taking the node's subtree (none:
the whole file); and where it starts, `from` metres or `size`, the share of the view's height below which it is drawn,
rising and falling level by level. A level hides the nodes the other levels of its file name that it does not, so a node
two levels name shows at both, and one no level names always shows. Levels are registered at a publish (`lod`) or later
(`PUT …/versions/{n}/lod`), and checked against the files' JSON chunks: at most 8, the first `model`, keys unique, each
pattern matching a node, each level showing a mesh; a refusal names the first fault, such as "level lod:far: pattern
roof matches no node of model", and a refused publish makes no version. With none registered, Spiffa detects them: `MSFT_lod`
on the scene's nodes, else names `X_LOD0`, `X_LOD1` …, else `X`, `X_mid`, `X_far`, in the first file that splits, a split
whose key is another file's role skipped with a warning; else each file is a level. A model version's `lod` is
`{levels: [{key, label, file, nodes, from, size, paths}], source, warnings}`, `paths` the node paths a level shows and
`source` `registered`, `detected` or `files`. Each change is a `version.lod` event `{before, after}`.

## Withdrawn versions and missing files

A withdrawn version, which only an import writes, is kept as the evidence of
its verdicts and picks: it is never an asset's latest version or its approved one, it supersedes nothing and answers no
request for changes, and a request for changes on it awaits no agent; a version is superseded only by a newer one that
is neither a draft nor withdrawn. A missing file is a file of a version that Spiffa has no bytes of, such as one an import
found no exact copy of: its role, name and meta, with `missing` saying why, and no hash; nothing is derived from it.

## Routes

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/health` | | `Health`: `ok`, `version`, `pid`, `home`, `remote` (how remote access is, `RemoteStatus`: its `mode`, whether its address is `stable`, the `host` devices open, a quick tunnel's as the last read found it, as health reads none itself and so never waits on cloudflared, the remote listener's address `listen` and whether it is `listening`, `why` while it is off or down, `public` when other networks may reach the listener, and direct mode's `certificate` `{selfSigned, fingerprint, notAfter, expired}`), `log` (where the server's log is: `journalctl --user -u spiffa` under `spiffa install`'s unit, else its `server.log`), `local` (true: the page reads it to tell local access from remote), `uploadMax` (the most bytes a file uploaded at `/api/uploads` may have, `SPIFFA_UPLOAD_MAX`), `programs` (the programs the server runs, `ServerPrograms` `{git, node, ffmpeg, ffprobe, chromium, deriveDir, buildPath}`, which `spiffa doctor` judges) |
| GET | `/api/assets?kind=&q=&project=&noProject=1&repo=&category=&waiting=1&sort=active&archived=1` | | `[AssetSummary]` (a code review's with `repo`, the checkout it was opened in), not archived, the newest version first; with `sort=active`, the one someone last made, opened (`POST /api/code`) or acted on first (a code version recorded on a read does not count). `q` finds any part of a slug or name, or words of a description, a version note or a comment, in any case; under 3 characters it finds the text in the slug, name or description. `repo` keeps the code reviews opened in that checkout: its absolute root folder in any form, cleaned and with symlinks resolved (a relative one is a 400). `project` keeps a project's assets ([*Projects*](#projects), below); `noProject=1` keeps those in no project, such as the page's uploads (the page's `/assets`), with no `project` (both are a 400). `category` keeps the assets in that category and those under it (`environment` keeps `environment/trees`), a part by its asset's. Each summary counts its `open` threads, what `awaiting` an agent's answer (threads and verdicts) and what is `awaitingOwner`: the latest version while it has no verdict, and each open thread an agent wrote on last; an imported latest version (`source.tool` `viewer-import`) awaits no verdict until something new happens on the asset after the import: an agent's reply, a new thread or a new version. `waiting=1` keeps the assets whose `awaitingOwner` is above 0, the server's one rule for the page's *Waiting for you* tab. `archived=1` lists the archived assets in place of the others, the one archived last first. `thumb` is the hash of the latest version's thumbnail (`/api/blobs/<thumb>`), the newest made of its picture or model while the latest's is made (a scene's map is the one that names the latest version, and another version's or asset's map of the same draw list shows only while that one is being made), `""` for none; `archived` is when the asset was archived, `""` when it is not. `entryName` is the name the main folder's `assets.json` entry gives the asset ([*Where data lives*](data.md)), `entryId` the id of the entry the asset is bound to in any checkout, and `notInFile: true` marks a whole asset, not a code review, neither archived nor with only drafts, that the main folder's `assets.json` lacks; never while the main folder has no such file. `category` is the asset's category, a part's its asset's, left out for none |
| POST | `/api/assets` | `{slug, kind, name, description, project, meta}` | `AssetSummary` of the asset made, or of the one there is; another kind is a 409 |
| GET | `/api/assets/{slug}` | | `AssetDetail`: read by an old slug of a renamed asset, the asset, with that slug in `renamedFrom`; versions newest first (drafts and withdrawn ones included, each with its `source`, and `withdrawn: true` when it is), links, `approved` (the newest approved version that is not withdrawn), `meta`; `latest` is the newest version that is neither a draft nor withdrawn. A code review records the heads its branches moved to as new versions first. A version's `entryVersion` is the number its asset's `assets.json` entry gave it on its accept. `entry` `{id, name, kind, use, status, version, files, decisions, folder, branch, uncommitted}` is the main folder's entry of the asset, as Spiffa sees it with the held changes laid on it, `pending` its `PendingChange` waiting for a branch (`GET /api/projects/pending`), left out for none, `elsewhere` `[{folder, branch, status, version, uncommitted, error}]` what the other checkouts hold of it when it differs from the main folder's, or, with `error` (`assets.json cannot be read: line N: …`), that a checkout's file cannot be read, `fileProblem` what is wrong with the main folder's file (`assets.json in <folder> cannot be read: line N: …`, or its problems, such as `duplicate name char-06`, joined with `; `), and `fileWarnings` each path of an `accepted` entry's `files`, in any checkout, whose bytes at that checkout's `HEAD` are not the file of the version its `version` maps to (the file of the same base name, else the only one of the same extension) or are not there: `<path> is not v<N>'s <role>` |
| GET | `/api/assets/{slug}/-/versions/{n}/text?role=&name=` | | The source of a text file of version `n`, by its `name` and its `role` (any for none): `text/markdown; charset=utf-8` for markdown, else `text/plain; charset=utf-8`, read from its blob, or from git for a text in git ([*Texts in git*](#texts-in-git)), with `ETag` `"<key>"`, the blob's hash or `<commit>:<path>`, and `Cache-Control: private, max-age=31536000, immutable`. A file that is not a text is a 400, a text over 2 MB a 413 "over 2 MB: download it". The last 32 read are kept |
| GET | `/api/assets/{slug}/-/versions/{n}/media-stats?role=&name=` | | `MediaStats` `{state, stats, previous, changes, error}` of version n's video or sound file of `role` (the asset's kind when left out) named `name` (the role's first when left out): `pending` while its `media-stats` are made (asked for now when they never were), `done` with `stats` (duration; the video's codec, size, turn, review rate, VFR and HDR; the sound's codec, rate, channels and loudness: `integrated` LUFS, `lra` LU and `truePeak`, each `null` when there is nothing to measure), or `failed` with `error`; `previous` the newest earlier version that counts with a file of the role (0 for none), and `changes` how `duration`, `integrated`, `lra` and `truePeak` changed since its file's, once both are made. A version without such a file is a 404 |
| GET | `/api/assets/{slug}/-/versions/{n}/items/{item}/file?path=&side=` | | Code: the source of the file `path` of item `item` (from 0) of version `n`, as the text route answers a text: `side` `new` at the item's head, `old` where it left its base. The page's View rendered of a markdown file reads it. A file that is not a text is a 400 |
| GET | `/api/assets/{slug}/-/versions/{n}` | | `VersionDetail`: files (each with the MIME type of its name; a missing file with `missing`, the reason, hash `""` and size 0), a code version's `commits`, verdicts, picks, `profile`, `source`, and `build`, the `ProfileBuild` `profile` names (`null` for none), and a model's `lod`, its levels ([*A model's LOD levels*](#a-models-lod-levels)). A model over `SPIFFA_VIEWCOPY_MIN` has `view` `{state, hash, size, error}`, its light copy: `queued`, `running`, `done` (the copy at `/api/blobs/<hash>`) or `failed`; a copy never asked for, or dropped, is asked for now and `queued`. It records no moved heads |
| GET | `/api/assets/{slug}/-/commits` | | Code: `[CodeVersion]` `{version, commits}`, every version newest first with what it saw of each item, in one answer. It records no moved heads |
| POST | `/api/assets/{slug}/-/versions` | `{kind, name, description, project, folder, files: [{path, role, name, meta}] or [{hash, role, name, meta}], note, label, draft, answers: [thread id], links: [{to, toVersion, type, note}], profile, source, session, lod, category, sceneStyle}`, or `{git: {path, branch}, kind, name, description}` | 201 `VersionDetail`. `sceneStyle` names the scene style the asset is drawn with, one its project allows ([*Scene styles*](scene-styles.md)), else a 400 that names those it allows. `lod`, a model's levels, is registered with it ([*A model's LOD levels*](#a-models-lod-levels)); levels refused make no version. With `git` it registers a text in git, locally only, from a file in the project's allowed folders ([*Publishing folders*](projects.md#publishing-folders)) (403 otherwise), and answers its newest version, with `notice` when the file has changes not committed ([*Texts in git*](#texts-in-git)). The version records the checkout it came from, `folder` (else `project`): its root, and the branch it is on then (none when detached); a folder in no repository as it is given, and the project's git directory as no folder. Spiffa learns that checkout's project ([*Projects*](#projects), below). A new asset needs `kind`; an archived one comes back to the list (an `asset.unarchived` event by the caller). A code review, or `kind` `code`, is a 400 "a code review gets its versions from open_code_review (spiffa open)". A `path` is read locally only, and only from the project's allowed folders ([*Publishing folders*](projects.md#publishing-folders)) (403 otherwise); a `hash` is a file uploaded with `POST /api/blobs`. The asset (its slug, kind, and the kind of the one there is), the links, the answered threads and every file (a path or a hash, a known role, a name, no two of one role and name, and its `meta`, when given, a JSON object, which the file's row keeps, such as `{"models": ["model"]}`: the model roles a flow map paints; `null` is none) are checked before any file is stored, and so is a `parts` file: `{spiffaParts: 1, mirrorX, parts: [{name, nodes, pivot: [x, y, z] (glTF), axes: "pca" or "body", mirror}]}`, whose mirrors pair parts that name each other, and whose every node must be a node path of the version's model (its first `.glb` of role `model`), or a name that is the last segment of exactly one, in one part only and listed once; a 400 names the part and the node, and a model that is no GLB Spiffa reads (its JSON chunk up to 64 MB) is a 400 too. What is stored is what was checked: a parts file's bytes as they were read, and a model whose node paths changed between the check and its store is a 400 "file N changed after its parts file was checked against it: publish again". A `lineup` file is checked too: `{spiffaLineup: 1, layout: "row" or "given", members: [{asset, version, role, label, position: [x, y, z] (glTF metres), yaw, scale}]}`, 1 to 16 members, each a model asset's version that is neither withdrawn nor a draft (never a draft: promoting one renumbers it) and holds no `lineup` file itself, with a `.glb` file of its `role` (`model` when left out: `model`, `lod:<name>` or `variant:<name>`), and with its `position` in a `given` layout; a 400 names the member by its place from 1, its asset and version, as "file 2: member 3 (chair-03 v2): the version is withdrawn" or "…: the version is a draft: a lineup never lists a draft, promote it first", and a lineup file holds at most 64 KB. What is stored is the lineup file's bytes as they were checked. A file whose bytes are a PNG, JPEG, GIF, WebP or TIFF picture, whatever its name, gets that type as its `mime`, its size in pixels upright as `meta.pixels` `[w, h]` and its EXIF orientation as `meta.orientation` (1 to 8, 1 for none; from 5 to 8 the stored width is the upright height), merged into its meta; its blob keeps the type of its name, which `GET /api/blobs/{hash}` serves. A picture stored before Spiffa recorded sizes gets them on its first read (`GET …/versions/{n}`, a note on it), written to its row; one Spiffa cannot decode keeps its row as it is. A publish is not held to the request's 2-minute bound: it reads its files for up to 30 minutes (a big file from `/mnt/c` takes minutes), and a read over that is a 504 that names the file. Each thread in `answers` gets "Answered in v\<n>" from the caller, unless it is resolved or the caller wrote on it after the owner last did; a draft answers none. A caller's `session` (default `default`) that never looked starts its cursor at the new version, so its first wait for feedback (MCP, `GET /api/wait`) waits for what comes after it; a cursor that has started does not move, as the session has not seen what came since. `profile` is `{id}`, `{id, args}` or `{id, build}`, stored as `{id, build}` ([*Render profiles*](profiles.md)): another shape, a profile that is not registered or a build it does not have is a 400, and no done build of the arguments asked for a 409 that names the newest build's state (running, failed with the end of its log, none, or the build lane off) |
| POST | `/api/assets/{slug}/-/versions/{n}/promote` | | `VersionBrief`: the draft as the newest version; a version that is no draft is answered as it is when it is the newest, else a 409 "v1 is not a draft: promote leaves it as it is, and the newest version is v2" |
| PUT | `/api/assets/{slug}/-/versions/{n}/lod` | exactly one of `{levels}`, `{keep: "detected"}`, `{clear: true}` and `{from: {"lod:far": 14}}` | `{levels, source, warnings}`: version n's levels ([*A model's LOD levels*](#a-models-lod-levels)), after `levels` registers those in their place, `keep` the detected ones, `clear` none (so they are detected again), or `from` the levels as they are with those starts (each level's `size` dropped). Checked as at a publish (400). Only the owner, locally or on a paired device, and the version's author: anyone else is a 403 "only the owner or the version's author can change its levels". A `version.lod` event |
| POST | `/api/assets/{slug}/-/versions/{n}/purge` | | `{ok}`: version n's files lose their blobs and are marked purged (a `version.purged` event); `VersionDetail` then gives each file `purged`, when, and no `hash`, and a missing file keeps its `missing`. The next garbage collection a day on removes their blobs ([*Where data lives*](data.md)); the version, its threads and its verdicts stay. Purging again changes nothing. *Owner* |
| POST | `/api/assets/{slug}/-/archive` | `{reason, session}`, or none | `Archived` `{archived, request}`. The owner archives at once, and so does an agent an asset it made while nothing of the owner's is on it: nothing the owner did on it (any event of the owner's on it: a thread or comment, a verdict, a pick, a version, a resolve or reopen, an edit, a purge, an archive or Bring back), no version the owner made, no thread, verdict or pick of the owner's that the import wrote (without an event; whether a version is withdrawn or a file missing changes nothing), no draft the owner keeps on it, and no look the owner chose for it. An asset the import made is the owner's, who runs it; one it adopted keeps who made it. Then `archived` is true: the asset leaves the asset list and nothing on it awaits an agent (an `asset.archived` event); its versions and threads stay, and its slug stays taken. A code review's or a text in git's refs under `refs/spiffa` go. Anyone else's archive files an archive request (`POST /api/requests`, with `reason` and `session`): `archived` is false, `request` is the `Request`, and the asset stays until the owner allows it. A new version (`POST …/versions`, a draft too), opening a code review or registering a text in git again (`POST /api/code`, `POST …/versions` with `git`) or `POST …/-/unarchive` brings it back, with an `asset.unarchived` event by the caller. Archiving it again changes nothing |
| POST | `/api/assets/{slug}/-/unarchive` | | `{ok}`: the archived asset is back in the asset list as it was (an `asset.unarchived` event), and a code review's or a text in git's refs under `refs/spiffa` are written again. An asset that is not archived is left as it is. *Owner*, locally or on a paired device |
| PUT | `/api/assets/{slug}/-/profile` | `{profile}` | `{ok}`: the asset's own look, which the page draws it in when its address names none ([*Render profiles*](profiles.md)): a registered profile's id or `three`, kept in the asset's `meta` as `profile`; `null` takes it away. A profile that is not registered is a 400. *Owner* |
| PUT | `/api/assets/{slug}/-/views/{key}` | `{camera, view}` | `{ok}`: the owner's saved view `key`, `1` to `9`, kept in the asset's `meta` as `views.<key>`, `{camera, view, updated}`, beside its other keys, and returned there in the asset answer (no other field carries it). `camera` is a model anchor's camera (an object, required); `view` its view keys (an object or none): the named view, X-ray, concept picture, fit, figure, line and stand, plus `role`, `override` and `pose`. Spiffa sets `updated`, the time it is saved, and replaces the view saved there before. Another key is a 400 "views are numbered 1 to 9". *Owner*, locally or on a paired device: an agent's is a 403 "only the owner can save views" |
| DELETE | `/api/assets/{slug}/-/views/{key}` | | `{ok}`: the saved view `key` (`1` to `9`) is taken out of the asset's `meta.views`; a key with none saved is left as it is. *Owner* |
| GET | `/api/assets/{slug}/-/versions/{n}/diff?item=&from=&to=` | | Code: `Diff` `{sha, diff, commits, tooBig}` of item `item` (a whole number, default 0) at version n's head, with the commits the head has that the base lacks, oldest first; with `from`, `Comparison` `{sha, from, diff, commits, ancestor, tooBig}` from `from` to version n's head, or to `to`. A file whose patch is over 1 MiB, and every file past 16 MiB of diff in all, keeps only its header in `diff`, and `tooBig` names it `{index, added, deleted}` (its place among the diff's files and its line counts). A base and head that share no history are a 409. `from` and `to` are commit ids, refs or `v<k>`; revision syntax such as `main~2` is a 400. A version whose commits git collected is a 404 |
| POST | `/api/code` | `{repo, items: [{name, base, head}], title, note}` | `AssetSummary` of the code review of those branches, made when new (its slug `<repository>/<first item's name>`, such as `tools/feat-spiffa`, with `-2`, `-3`… when taken; `v-2` for branch 2 of a repository `v`), back from the archive when archived. A `title` renames a review opened again (an `asset.renamed` event by the caller); without one its name stays. `HEAD` or `@` as a base or head is kept as the branch checked out now, or a detached HEAD's commit. Branches that share no history are a 400. `note` is the note of the version the heads moved to, in place of its commits' subjects; when no head moved, the newest version gets it unless it has a note. Local only |
| GET | `/api/assets/{slug}/-/threads?version=&status=&since=&awaiting=1&on=` | | `[Thread]` (with the asset's slug, `asset`, and its spot in `words`, [*Threads in words*](commands.md#threads-in-words)), oldest first, each with its comments (each with its `data` and its `attachments`, `{hash, role, url, mime, size, meta}`): written on version `version`, `open` or `resolved`, with an event after event id `since`, awaiting an agent (`awaiting=1`). With `on`, the version on screen, each thread has its `placement` there ([*Placement*](#placement), below), `placedOn` its number, and when it is `moved` its `placedAnchor` |
| POST | `/api/assets/{slug}/-/threads` | `{version, fileRole, anchor, body, clientId, data, attachments: [{hash or path, role, meta}], draft: {key, updated}}` | 201 `Thread`, on version `version` or the latest. A code review records moved heads first, and its `anchor` must be one of the anchors below; a code anchor must be on an item of that version: another item is a 400 "unknown item". A scene's `anchor` must be none or a scene anchor ([*Anchors*](#anchors), below; a 400 with the reason otherwise). An image's `anchor`, and one of `kind` `image` on any asset, must be a picture's anchor on a picture of that version, and a text's, and one of `kind` `text`, a passage's on a text file of it ([*Anchors*](#anchors); a 400 that names the field otherwise); Spiffa gives a picture's anchor its `size`. A model's model anchor must have the shape below (a 400 otherwise), an Adjust only of parts the version's `parts` file lists when it has one, and Spiffa alone gives its pin, and each pin of a Screenshot's `data` on this asset, the `meshHash` of its node's mesh once the stats of the version it was made on are made: a `meshHash` sent is dropped. `data` is the first comment's, such as a Screenshot's pins and marks. `attachments` are files attached to the first comment, kept in their order: one uploaded before (`POST /api/blobs`) by its `hash`, which must be stored, or locally one by its `path`, read from the allowed folders of the asset's project as a publish reads its files ([*Publishing folders*](projects.md#publishing-folders); 403 elsewhere), for up to 30 minutes past the request's bound, and only once the text, the file role and every other attachment are taken; `role` is `screenshot` (a picture with marks burned in; the default), `preview` (the picture taken when a pin is placed) or `attachment` (a file the owner attached), and `meta` an object such as `{name}`. `draft` names the draft the comment was written in, by its key and the `updated` it was last known with: it is removed in the same write, unless it was saved since. The same `clientId` again answers the thread made the first time, with nothing attached again |
| POST | `/api/threads/{id}/comments` | `{body, clientId, resolve, fixedIn, data, attachments, draft}` | 201 `Comment`. A reply reopens a resolved thread, unless it resolves it (fixed in version `fixedIn`). `data`, `attachments` and `draft` as for a thread. The same `clientId` again answers the comment made the first time |
| PATCH | `/api/threads/{id}` | `{resolved, fixedIn}` | `Thread` resolved (fixed in `fixedIn`) or reopened; `resolved` is required |
| POST | `/api/threads/{id}/references` | `{hash}` | 201 `ReferenceMark` `{id, thread, hash, asset, folder, path, write}`: the picture `hash` of the thread (an attachment of one of its comments, or its preview; PNG, JPEG or WebP) saved as a reference asset ([*Where data lives*](data.md)), `write` its `AssetsWrite`; the thread lists its marks in `references` from then on. A picture marked already answers its mark. A file where the reference folder goes is a 409 "\<referencePath> is not a folder in \<folder>". *Owner* |
| DELETE | `/api/threads/{id}/references/{hash}` | | `AssetsWrite`: the mark undone, its entry removed, and its picture unless committed or edited since, the message then ending "; kept \<path>: committed or edited since". *Owner* |
| POST | `/api/threads/{id}/decide` | `{body, clientId, draft}` | 201 `Comment`: the owner's Make a decision, a comment of `body` ("Make a decision." when blank) with `data` `{"decide": true}`, so the thread awaits an agent to write the decision (`POST …/-/decisions`). The same `clientId` again answers the comment made the first time. *Owner* |
| GET | `/api/threads/{id}/preview` | | `Preview` `{state, hash, look}`, the picture of the thread's note: its first comment's `screenshot`, else its `preview` (for a note on a video or a sound only its `screenshot`), `done`, with `look` the anchor's `view.profile` `{id, build}` it was taken in, or `"three"` for Spiffa's Three.js; else, for a note on a video, the first frame of its range from the playable copy, 1280 px wide (`video-frame`; while the copy is made, the copy's state), and for a note on a sound, `audio-shot` of its range and band, each asked for on the first look; else, for a note on a model with a camera, on a file of its version (the anchor's `view.role`) that is neither missing nor purged, Spiffa's 800 × 600 shot from that camera in plain Three.js, `look` `"three"`, asked for on the first look: `queued`, `running`, `done` with its `hash`, or `failed`; else `{state: "none"}` |
| GET | `/api/media/{hash}/spectrogram?tile=&s=` | | A 512 × 256 grey PNG, tile `tile` (from 0) of `s` seconds (a power of two from 0.5 to 64) of the spectrogram of the version file `hash`, a video or a sound, on a log axis from 20 Hz to 20 kHz (or half the sample rate): waited for up to 15 s, then served with its hash as `ETag`, kept for good (`immutable`); 202 `{state, error}` while it is made or once it failed. Another hash is a 404, another `s` a 400. Both listeners |
| DELETE | `/api/threads/{id}` | | `{ok}`; the owner any; the agent that started it while every comment in it is its own, else a 403 "only the owner can delete a thread with the owner's comments" |
| PATCH | `/api/comments/{id}` | `{body}` | `Comment` with the new body; the old one is kept. Own comments only; the owner any |
| DELETE | `/api/comments/{id}` | | `{ok}`; a thread's first comment deletes the thread. The owner any; an agent its own while nobody else has commented after it (a 403 otherwise) |
| POST | `/api/assets/{slug}/-/versions/{n}/verdict` | `{value: approved, changes_requested or declined, body, clientId}` | 201 `Verdict`. *Owner*. Changes requested awaits an agent's answer. Declined is "no, don't use this, and don't iterate on it", `body` its optional reason: it awaits no answer and writes nothing to `assets.json`. A later verdict replaces any earlier one as the version's status. The same `clientId` again answers the verdict given the first time. An approval writes the asset's entry in `assets.json` ([*Where data lives*](data.md)), and `assetsFile` is that write, `{folder, path, files, message, error, target}`, left out when there was nothing to write (a part, a code review, an asset of no project, a version accepted already) |
| PUT | `/api/assets/{slug}/-/category` | `{category, folder}` | `CategorySet` `{slug, category, assetsFile}`: the asset's category set (`""` for none; a part's refused, "\<slug> is a part: it shows \<root>'s category; set it on \<root>"), and written into its entry in the `assets.json` of the checkout of `folder` (any folder of it), `assetsFile` the write, left out when nothing was written ([*Where data lives*](data.md)). `category` is the asset's category after it, read back: the main folder's entry's while that names another. Agents and the owner |
| POST | `/api/assets/{slug}/-/rename` | `{to, entryOf}` | `Renamed` `{slug, from, parts: [{from, to}], message}`: the asset renamed to the flat slug `to`, its parts with it, and with `entryOf` given that asset's `assets.json` binding ([*Where data lives*](data.md)); `message` what is left to do in `assets.json`, `""` for nothing. A taken slug is a 409 "\<new> is taken by an asset", an alias of another asset a 409 too. *Owner*: an agent gets a 403 "agents ask: spiffa rename files a request for the owner" |
| PUT | `/api/assets/{slug}/-/entry` | `{use}` | `AssetsWrite`: the use (`game`, `marketing`, `store` or `reference`) of the asset's entry, written to `assets.json` ([*Where data lives*](data.md)). *Owner* |
| GET | `/api/assets/{slug}/-/decisions` | | `DecisionLog` `{folder, decisions}`: the decisions `{id, text, from, refs, by: {asked, agent}, at, updated}` of the asset's entry in the `assets.json` of the checkout its latest version writes to, `[]` when the file or the entry is not there; a file that cannot be read is a 409 |
| POST | `/api/assets/{slug}/-/decisions` | `{id, text, from, refs, retire, session}` | 201 `DecisionWrite` `{decision, retired, write}`: an agent's decision written into the asset's entry, in answer to the owner's Make a decision: one of the `from` threads (ids or prefixes, all on the asset) must await an agent with that ask as its newest comment, else a 409 "a decision answers the owner's Make a decision: name its thread in from". `text` is trimmed, 1 to 280 characters, one paragraph; `refs` ids of `reference` entries of the same file; `id` (or a unique prefix of 4 or more characters) updates that decision, keeping its `at`, setting `updated`, adding the new threads and refs to its own; `retire` removes those decisions in the same write, which replaces the entry's `decisions` alone (an asset with no entry gets one first, `wip` at version 0). Each `from` thread then gets the agent's "Decision written: \<text>" (or "Decision updated: \<text>") with `data` `{"decision": <id>}`, and the write is an `assets.written` by the agent, which is not feedback; `session` as a publish's. Only the conversation's thread ids reach the file, never its words. *Agents* |
| DELETE | `/api/assets/{slug}/-/decisions/{id}?for=` | | `AssetsWrite`: the decision removed from the asset's entry. The owner any, at any time, which is feedback; an agent only in answer to the owner's Make a decision on the thread `for` (as above), which then gets "Decision deleted: \<text>" |
| POST | `/api/assets/{slug}/-/versions/{n}/pick` | `{file, body, clientId}` (a file id of the version) | 201 `Pick`. *Owner*. The same `clientId` again answers the pick made the first time |
| POST | `/api/links` | `{from, fromVersion, to, toVersion, type, note}` (slugs; version 0 is the whole asset) | 201 `Link`; the same link again is the one there is |
| DELETE | `/api/links/{id}` | | `{ok}` |
| GET | `/api/drafts?asset=` | | `[Draft]` on the asset, or all, each with its `data` and `attachments` (as a comment's), its asset's slug (`asset`) and its project's `handle` (`""` for none) as they are now. A key on an asset's version names the asset by its project: `general:<handle>:<slug>/<n>`, `new:<handle>:<slug>/<n>…` (`-` for no project). *Owner* |
| PUT | `/api/drafts/{key}` | `{asset, version, anchor, body, data, attachments}` | `{ok, updated}`, in place of the draft saved under the key; `updated` is when it was saved, as `Draft` has it, and `""` for a note's draft whose thread is made already, which is not kept. `data` and `attachments` as for a thread: given, the attachments become the draft's (`[]` drops them); left out, the draft keeps those it has, so saving its text keeps a pin's preview. Deleting the draft drops them. *Owner* |
| DELETE | `/api/drafts/{key}?updated=` | | `{ok}`, also for a draft that is not there. With `updated` only the draft saved then: one saved since, on another device, stays. *Owner* |
| GET | `/api/blobs/{hash}?name=` | | The file, with Range and conditional requests, cached for a year, sandboxed; `name` gives its type and download name. A JSON, JS or CSS file with a gzip twin goes as the twin to a request with `Accept-Encoding: gzip` and no `Range`: `Content-Encoding: gzip`, `ETag "<hash>.gz"`; every answer of a JSON, JS or CSS file has `Vary: Accept-Encoding`, before its twin is made too |
| GET | `/api/tiles/{hash}/{entry}` | | An entry of a picture's zoom tiles, the zip `hash` of a done `image-tiles` (a file's `tiles.hash`): `image.dzi` or a tile `image_files/<level>/<col>_<row>.webp`, with Range and conditional requests, cached for a year, sandboxed. Any other blob, or an entry the zip lacks, is a 404 |
| POST | `/api/assets/{slug}/-/versions/{n}/regions` | `{role, name, px: [x, y, w, h], long, format}` | `Region` `{state, hash, px, size}`: the part `px` of the picture file `name` (of `role`, any for none) of version `n`, in its pixels from its top left, upright, cut from the file itself turned as its EXIF orientation says (`image-region`, `derive/region.mjs`, the `image` lane) and resized to `long` px on its long side (0: native size), as `png` or `raw` (a 16-byte header, `SPIFPX1\0`, then little-endian uint16 width and height, uint8 channels and bytes a sample, two zero bytes; then the samples row by row as stored: 1 or 2 bytes, a grey picture 1 channel, no colour management). `px` is moved inside the picture (`size`, its pixels); the cut is asked for ahead of thumbnails and notes' crops and waited for up to 20 s, then answered as it stands (`queued`, `running`, `done` with `hash`, the blob, or `failed`). A side under 1 px or over 4096 px at native size, `long` over 4096, another format, or a file that is no picture Spiffa reads is a 400. Regions unused for 30 days are collected |
| POST | `/api/blobs?name=` | the file's bytes, at most 50 MB | 201 `Blob` `{hash, size, mime}`, the type from `name`. *Owner* |
| POST, HEAD, PATCH, DELETE | `/api/uploads`, `/api/uploads/{id}` | tus 1.0.0 (creation, creation-with-upload, termination) | A resumable upload of a file the owner picks ([tus](https://tus.io), tusd v2): `POST /api/uploads` (or `/api/uploads/`) with `Upload-Length` and `Upload-Metadata: name <base64>` is 201 with `Location` `http://<Host>/api/uploads/<id>` locally and `https://<remote address>/api/uploads/<id>` remotely, whatever `X-Forwarded-*` or `Forwarded` header the request carries; `HEAD` tells `Upload-Offset`, `PATCH` (`application/offset+octet-stream`) adds bytes at it, `DELETE` removes the upload. The answer to the request that completes it (the `POST` of an empty or one-request upload, else the last `PATCH`) carries the file stored, as `Upload` stores one, in header `Spiffa-Blob` `{"hash","size","mime"}` (compact JSON, the type from `name`); a file the store cannot take is a 500 that leaves the upload, which is never stored after that (a `PATCH` of a complete upload is a 204 without `Spiffa-Blob`, a `HEAD` stores nothing): delete it and upload the file afresh. A `name` missing, over 255 bytes or with `/` is a 400, and so is `Upload-Defer-Length`; an upload over `SPIFFA_UPLOAD_MAX` is a 413, and so is a request body over 64 MiB (the bytes that arrived are kept). No download (`GET`) and no concatenation. tus's own refusals are `text/plain`, `ERR_…: <message>`. *Owner*, a write needs `X-Spiffa: 1` |
| GET | `/api/events?after=&asset=&newest=1` | | `[Event]` `{id, at, actor, type, asset, version, thread, comment}` after event id `after`, on the asset or any, oldest first, at most 500. `actor` is the id of who did it (`owner`, `claude-code`…), `""` for Spiffa itself. `newest=1`, without `after`, answers only the newest event (none on an empty log): where a reader that has seen none starts |
| GET | `/api/ws?after=&asset=&project=` | | A WebSocket of `Event` frames (below) |
| GET | `/api/inbox?project=&session=&brief=1` | | `Inbox` `{awaiting: [{asset, threads, verdicts, new}], newSince}`: what awaits an agent's answer in the project ([*Projects*](#projects), below; in every project when none is named, where an asset whose slug another listed asset has too is named `<handle>:<slug>`, `-:<slug>` in no project), and what is new to the caller's session (default `default`): with an event since it last looked, or feedback it holds ([*Sessions*](mcp.md#sessions)). This moves the session's cursor on, so it needs `X-Spiffa: 1` as a write does. `brief=1` answers `{brief, handle, guide}`: `brief` at most 10 lines, `""` when nothing awaits, with the project's `handle` and its approved `guide`, each left out for none, so that the SessionStart hook makes one request |
| GET | `/api/link?asset=&version=&thread=` | | `LinkAnswer` `{local, remote, state, why}`: the page's local link and its remote link ([*Local and remote links*](mcp.md#local-and-remote-links)), with `state` `"up"`, or `"off"` or `"down"` with `remote` `""` and `why`. Without `asset` the Assets page, or with `thread` the thread's asset; without `version` the thread's version, else the asset at its newest; `thread` is an id or a prefix of 4 or more characters, of a thread on the asset. An unknown asset, version or thread is a 404, a thread on another asset a 400. Remotely a paired device gets the same answer |
| GET | `/api/wait?asset=&project=&session=&timeout=` | | `Wait` `{feedback}`: the owner's feedback new to the caller's session, as MCP's `wait_for_feedback` gives it (`Feedback` `{event, thread, verdict, pick, file, request, assetsFile}`, `assetsFile` the write of `assets.json` an approval or an `assets.written` carries, the `thread` placed on its asset's latest version, with `placement` and `placedOn`; `request` the `Request` of a decision on one of the session's requests), or `null` when none comes within `timeout` seconds (55 when left out or 0; more than 3600 is cut to 3600). It moves the session's cursor, so it needs `X-Spiffa: 1` as a write does. Unlike other requests it may last an hour; while the server stops it is a 503. Local only |
| GET | `/api/remote` | | `RemoteAccess` `{mode, step, done, total, unfinished, why, detail, help, download, fixed, canTurnOff, settings}`: remote access as Devices turns it on and off. `step` is what a turn is at: `download` of cloudflared, `done` of `total` bytes of it, `start` of the tunnel, `address`, the wait for it, `answer`, the wait until that answers from the internet, or `off`; `""` when nothing turns. `unfinished` is true where it is off but something of it is left, such as a tunnel that did not end. `why` is why the last turn did not work, on or off, and what to do, in plain sentences, with the technical line in `detail` and in `help` the section of the page's `/docs/remote-access` that has a way round, each `""` for none; `download` how many bytes turning it on downloads, `fixed` why it is not turned here (a mode of the owner's own, or `SPIFFA_REMOTE` in the server's environment), `canTurnOff` whether it can be turned off all the same, as a quick tunnel of this home's is there whatever the settings say by then, and `settings` which line of `spiffa.env` does not read, with which it is turned off all the same, but not on. *Owner*, local only: a paired device is a 403 |
| POST | `/api/remote` | `{mode}` | `RemoteAccess`: remote access turned on by quick tunnel (`quick-tunnel`), 202 at once, for `GET /api/remote` to follow until `step` is `""`; two at once are one; or `off`, 200 once it is, also for a turn on under way, with every open pairing code ended; what it could not end is in the answer (`unfinished`), and `off` again tries again. Another mode is a 400, and a 409 says why it is not turned here (`fixed`, and for `off` no `canTurnOff`). *Owner*, local only, as above |
| POST | `/api/pairing` | | 201 `Pairing` `{url, expires}`: a one-time link `https://<remote address>/pair#<code>` that pairs a device within 10 minutes. Once the caller is known to be the owner, a quick tunnel's address is read again for it, and a new one is waited for, up to 20 seconds, until it answers; while remote access is off or down, a 409 that says why, and no code is made. *Owner*, local only |
| GET | `/api/devices` | | `[Device]` `{id, label, userAgent, created, lastSeen, lastIp, revoked}`, revoked ones too, the newest first. *Owner*, local only |
| DELETE | `/api/devices/{id}` | | `{ok}`: the device's open sockets close with 1008 and its next request is a 401; revoking it again changes nothing. *Owner*, local only |
| GET | `/api/tokens` | | `[Token]` `{id, agent, created, lastUsed, revoked}`, revoked ones too, the newest first; never a token. `lastUsed` is written at most once a minute; a failed write is logged, and the request goes on. *Owner*, local only |
| POST | `/api/tokens` | `{agent}` | 201 `NewToken` `{agent, token}`: the one time the token is shown. An agent's id is at most 40 lowercase letters, digits and `-`, starting with a letter; a new one is added with its first token. *Owner*, local only |
| DELETE | `/api/tokens/{id}` | | `{ok}`: the token stops working at once. *Owner*, local only |
| POST | `/api/shutdown` | | `{ok}` once the ports are free. Local only |
| GET | `/`, `/projects`, `/p/{handle}/…`, `/pair`, `/requests` | | The page: the project list at `/projects`, a project's Assets page at `/p/<handle>/`, its asset at `/p/<handle>/a/<slug>`, a version at `/p/<handle>/a/<slug>/v/<n>`, a thread at `…/v/<n>#t-<the id's first 8 characters>`, its requests at `/p/<handle>/requests` and a request at `/p/<handle>/requests#r-<the id's first 8 characters>` (a machine request's at `/requests#r-…`); the answers' URLs (`api.AssetURL`, `api.ThreadURL`, `api.RequestURL`, `api.ProjectURL`). A path after `a/` that ends in `/v/<n>` is version n of the slug before it, any other is a slug ([*Names*](#names)). A handle the project had before is a 302 to its handle now, the rest of the path and the query kept; an unknown handle is the page with a 404. An asset's slug from before a rename is a 308 to its slug now |
| GET | `/a/{slug}…` | | An old address of an asset: a 302 to `/p/<handle>/a/<slug>[/v/<n>]` of the one project that has the slug or an alias of it, its version and query kept. When several have it (an asset in no project counts), a 302 to the one asset of it created before the projects migration (0.2.0), which the old address named (`/p/-/a/<slug>` for one in no project), else to `/projects?slug=<slug>`; the page with a 404 when none has. An asset in no project that alone has the slug: a 302 to `/p/-/a/<slug>[/v/<n>]` (a 308 for a slug it had before a rename) |
| GET | `/p/-/…` | | The addresses of the assets in no project (`-`, a handle no project takes): `/p/-/a/<slug>[/v/<n>]` and the asset's other pages are the page of the asset in no project, even when a project's asset has the slug too, and a slug it had before a rename is a 308 to its slug now; a slug no asset in no project has is a 302 to the address of the one project's asset that has it, or to `/projects?slug=<slug>` when several do; `/p/-/` is a 302 to `/assets`, `/p/-/requests` to `/requests`, anything else the 404 page |
| GET | `/devices` | | The page. Local only |
| GET | `/api/derivatives` | | `Making` `{begun, again, queued, wanting}`: what there is to make: whether the queue has begun, how many it queued again as the server started, how many are queued or run now, and how many failed for want of a tool that the server had found, which a restart makes. Local only |
| GET | `/api/derivatives/{recipe}/{hash}` | | `[Derivative]` `{recipe, rev, params, state, output, error, created, finished}`: the files recipe `recipe` derived from blob `hash`, every rev and params, the newest rev first (`[]` for none). `state` is `queued`, `running`, `done`, with `output` the file's hash (`/api/blobs/<output>`), or `failed`, with `error` saying why. A file done or failed for good emits a `derivative.done` or `derivative.failed` event on the asset and version that first asked for it, unless a backfill asked or it is a gzip twin; an asset that asks for a file a backfill queued, while it is queued or running, hears of it too |
| POST | `/api/derivatives/{recipe}/{hash}/retry` | | `{ok}`: the failed files of the recipe's current rev are queued again; a blob without any is a 404. *Owner* |
| POST | `/api/gc` | `{dryRun}` | `GCReport` `{derivatives, builds, blobs, files, uploads, pairingCodes, devices, held, bytes}`: a garbage collection now ([*Where data lives*](data.md)), what it removed, or with `dryRun` what it would remove, removing nothing: thumbnails, previews and profile builds dropped, blobs swept with their rows, files the disk walk removed (blob files with no row, and scratch in `tmp/`), partial uploads removed, pairing codes deleted, devices unseen for 60 days revoked, held feedback let go of, and the bytes of the blobs and blob files. *Owner*, a `dryRun` anyone's, local only |
| POST | `/api/requests` | `{kind, asset, version, folder, strip, to, entryOf, reason, session}` | 201 `Request` `{id, kind, status, what, agent, agentName, session, reason, created, decidedBy, decided, asset, version, look, import, assets, project, settings, url, replaced, changed}`: a request for the owner to allow, of `kind` `archive` (the `asset`), `purge` (the files of version `version` of the `asset`, as `POST …/versions/{n}/purge` removes them), `assets` (the first fill of the `assets.json` of the project in `folder`, stripping `strip`, its target the project, its `assets` the plan `POST /api/projects/assets-init` gives with `dryRun`), `rename` (the `asset` to the slug `to`, taking `entryOf`'s entry when given, checked as `POST …/-/rename` checks it, its `rename` `{from, to, entryOf}`; allowing it checks again, and a slug taken meanwhile is a 409 and it stays pending), `adopt` (the main folder's uncommitted `assets.json` differences of the project of `folder` held for a branch, as `POST /api/projects/assets-adopt` holds them, its target the project, its `adopt` `{folder, project, entries}`, what "hold the uncommitted assets.json changes of \<main> for a branch, and restore its file"). Requests of kind `look`, from when agents asked the owner for render profiles, are kept as history and listed with the others; none is filed now (a 400 for the kind), as a project's `spiffa.json` gives its profiles. A look's `look` is `{profile, add, set, files: [{path, hash, size}], module, registered, after}`: the profile to register (`add`) or the settings to change (`set`) as asked, the stored module's files and `module`, its output hash, and for an `add` of a profile registered then, `registered` and `after`; allowing a pending one is a 409 "profiles come from the project's spiffa.json now: deny this request", and it stays pending. Requests of kind `import`, from when Spiffa imported earlier review tools' data, are kept as history and listed with the others; none is filed now (a 400 for the kind). Their `import` is `ImportAsk` `{dryRunJob, counts: [{key, found, new}], problems: [{kind, count}], snapshot, job}`: what the dry run found, the counts by key and the problems counted by kind, the snapshot the run took first, and, allowed, `job`, the import job it started. `what` says what allowing it does ("archive char-06", "remove the files of char-06 v1", "rename char-06 to char-07", "rename props/lamp to lamp, taking old-lamp's assets.json entry", "write assets.json in /w/game", for a kept look request "register the look mine", "replace the look mine" or "change the look mine", and for a kept import request "import the review history"), `agent` and `agentName` who asked, `url` its row in its project's Requests view (`/p/<handle>/requests#r-<the id's first 8 characters>`, a machine request's `/requests#r-…`, `api.RequestURL`). A request replaces the pending one of the same asset (archive), version (purge) or project (assets), which `replaced` names, with `changed`, the names of what differs from it: none for an archive, a purge or an assets request. Both stay on the request, and are left out when it replaced none. `reason` is at most 1000 characters; `session` (default `default`) is the session whose wait for feedback hears of the decision, and like a publish it starts its cursor (a `request.filed` event, on no asset). Only agents ask: the owner's ask is a 400 "requests are for agents: the owner does it at once". Local only |
| GET | `/api/requests?status=` | | `[Request]`: `pending` (when left out) the newest first, `decided` the one decided last first, or `all`, the pending first. Another status is a 400. A request's `project` is the handle of the project it is about (`""` for a machine request). Spiffa files requests of its own, kind `settings`, agent `spiffa` ([*Projects and spiffa.json*](projects.md)): `settings` is `SettingsAsk` `{handle, fingerprint, before, after, widens: [{kind, root, profile, change}], heads}`, `before` and `after` the approved and the new snapshot `{file, files}`, `widens` what the new one widens (`root` new; `profile` new, `command` or `folder`), and `what` "change the settings of \<handle>" |
| POST | `/api/requests/{id}/allow` | | `Request`, allowed, by the owner (`decidedBy`, `decided`) in the write that carries it out: an archive archives the asset, as the owner's archive does; a purge removes the version's files; a settings request makes its snapshot the project's settings, with its profiles ([*Render profiles*](profiles.md)), a 409 when the approved settings changed since it was filed ([*Projects and spiffa.json*](projects.md)), and once written queues a first build of each profile Spiffa builds that has none; a pending import request, kept from when Spiffa imported, is a 409 "Spiffa no longer imports: deny this request" and stays pending; an assets request plans the fill again and writes it as the owner's own does, binding the assets in the write that decides it, unless its entries or merges changed since it was filed: a 409 "the project's assets changed since this request was filed: deny it, and the agent can ask again", and it stays pending. A `request.decided` event names the request, its kind, the decision and the requester's principal and session. A request decided already is a 409 "request \<id8> is allowed already"; one that cannot be carried out stays pending, a 409 with why, such as a settings request whose prebuilt module Spiffa could not store. *Owner*, locally or on a paired device |
| POST | `/api/requests/{id}/deny` | | `Request`, denied, which changes nothing else (a `request.decided` event). *Owner*, locally or on a paired device |
| POST | `/api/requests/allow` | `{ids}` | `Decisions` `{allowed, denied, failed: [{id, error}]}`: each of the requests `ids` (the ones the page shows; one filed since is never decided unseen) allowed in turn, each in its own write, and counted in `allowed`, or in `failed` with why: still pending, or gone. No ids is a 400. *Owner*, locally or on a paired device |
| POST | `/api/requests/deny` | `{ids}` | `Decisions`, each of the requests `ids` denied as `POST /api/requests/allow` allows them, counted in `denied`. *Owner*, locally or on a paired device |
| GET | `/api/profiles?kind=` | | `[Profile]` `{id, title, form, kinds, defaultFor, names, ui, argDefaults, buildable, current}`, in the order they were first registered: those that draw `kind`, or all. `current` is the newest done build with the default arguments, `null` while there is none |
| GET | `/api/scene-style?project=&name=` | | The scene style `name` of the project ([*Scene styles*](scene-styles.md)), as its allowed settings hold it; with no `name`, the project's one style when it allows exactly one, else `{}`; `{}` for no project or one with no allowed settings. A name the project does not allow is a 404 "no scene style \<name> in \<handle>: its scene styles are …" |
| GET | `/api/profiles/{id}/builds?limit=` | | `[ProfileBuild]` `{id, profile, build, state, args, recorded, entry, entryUrl, logUrl, error, ahead, started, finished, source, meta}`, the newest first, each as it is, with `build` the output hash it made (of the build it is the same as). `state` is `queued`, `running`, `done` or `failed`, with `error` saying why it failed, or, while it is `queued`, why it waits (no room on the disk); a `queued` build's `ahead` is how many builds the lane runs before it (the one running and those queued before it), and `started` is when its run started; `logUrl` is `/api/blobs/<log>?name=build.log` |
| POST | `/api/profiles/{id}/builds` | `{args}` | 202 `ProfileBuild`: a build of the profile with `args`, its command's `{NAME}` arguments over their defaults, queued on a snapshot of its folder taken now, or the one of the same arguments still queued, which it joined and which runs on that snapshot, or on a later request's (a running one is not joined: a new build queues behind it; [*Render profiles*](profiles.md)). An argument the command does not have, a value outside the pattern, or a prebuilt module ("mine is a prebuilt module: it has nothing to build") is a 400; a profile that is not registered a 404; a profile whose folder is gone, or a disk with no room for the snapshot, a 409 that says so, and so is a server whose build lane is off ("the build lane is off on this server"), which takes no snapshot. Agents and paired devices too |
| GET | `/api/profiles/{id}/builds/{build}` | | `ProfileBuild`, by its `id` or its output hash, or the build it is the same as |
| GET | `/api/profiles/{id}/builds/{build}/files/{path}` | | A file of a done build, under its output hash, served as a blob is (Range, ETag its hash, cached for a year), a JS, CSS or JSON file as its gzip twin to a request that takes gzip and asks for no range. A `.js`, `.mjs`, `.wasm`, `.json` or `.css` file goes without the `sandbox`, so that a Worker the build starts from its own files runs with Spiffa's origin and fetches the files beside it; any other file is sandboxed. `entryUrl` is the entry module's, so its relative imports load the files beside it. A path the build's manifest does not have is a 404 |
| POST | `/api/profiles/{id}/builds/{build}/source` | `{metaSource}` | `{ok}`: the module's `meta.source`, as the owner's page that loaded the build reports it, joins the build's source note as `metaSource`; the first report stays. *Owner*, locally or on a paired device |
| POST | `/api/profiles/{id}/builds/record` | `{dir, entry, source}` | 201 `ProfileBuild`: every file in the folder `dir` (in the allowed folders of the profile's project, or the profile's own folder) stored as it is, a done and recorded build whose module is `entry`, with `source`, a JSON object, its note; the same files recorded again, while they are the profile's newest done build, are that build, with nothing written. *Owner*, local only |
| POST | `/api/profiles/{id}/retire` | | 204: the profile `id` of no project retired, no longer listed (`GET /api/profiles`), while its builds and the versions pinned to them stay; one retired already stays as it was. A profile only projects have is a 409 "profile \<id> is a profile of \<handles>, not of no project: retire it by removing it from the project's spiffa.json", an unknown one a 404. *Owner* or an agent, local only |
| GET | `/three/examples/jsm/libs/basis/{file}` | | The page's KTX2 transcoder of three r187 (`/dist/basis-r187/`), where recorded legacy builds' bundles load it from |
| GET | `/api/assets/{slug}/-/versions/{n}/stats?role=&level=` | | `VersionStats` `{state, stats, previous, delta, error}` of version n's first `.glb` in role `role` that is not missing (default `model`; a version without one is a 404): `state` `pending` while they are made, `done` with `stats` the stats JSON, or `failed` with `error`. `previous` is the newest earlier version that is neither a draft nor withdrawn and has a model in that role that is not missing (0 for none), and `delta` `{totals, changed, added, removed, texturesChanged}` the change since its stats once both are made: each total's change, the meshes by node path, the textures by name. With `level` (a level's key, which wins over `role`) the stats of the meshes the level shows, with its `materials`, and `level`; the version before is the newest that has that level, `previousMissing` true and no `delta` when it lacks it; a level the version lacks is a 404 |
| GET | `/api/projects?listed=1&slug=` | | `[Project]` `{id, handle, name, main, assetsPath, use: [{match, use}], checkouts: [{folder, branch}], settings, settingsRequest, settingsError, awaitingOwner, pendingRequests, changed}`: the projects Spiffa knows, the one changed last first (`changed`, its assets' newest activity), each with its checkouts as `git worktree list` gives them now, the main folder first (a project in no repository: its one folder, with no branch), the threads awaiting the owner on its assets that are not archived, and its pending requests. `name` is the name its allowed `spiffa.json` gives (`""` for none); `settings` its allowed settings ([*Projects and spiffa.json*](projects.md)), left out while no file is allowed: `{fingerprint, approved, approvedBy, file, files, roots, sceneStyles, profiles, guide}`, `file` the text of `spiffa.json`, `files` the text of each file it names by its path as written, `roots` resolved, `sceneStyles` and `profiles` the names, and `guide` the guide's text; `settingsRequest` the id of its pending settings request and `settingsError` why its `spiffa.json` at HEAD cannot be read, each left out for none. `listed=1` keeps those the project list shows: with an asset that is not archived, a pending request, or approved settings; `slug` keeps those with an asset of that slug or an alias of it, archived or not, listed or not. Locally and on a paired device
| GET | `/api/projects/view?project=` | | `ProjectView` `{handle, name, guide, decisions: [{asset, id, text}], profiles: [Profile], sceneStyles, folders, settingsRequest, settingsError}`: the project `project` names (a handle, or an absolute folder of its checkout), as MCP's `get_project` gives it: its approved guide (`""` for none), the decisions in its `assets.json` as Spiffa sees the main checkout's, each on the asset bound to its entry (else the entry's name), the profiles it sees, its approved scene styles, the folders it publishes from ([*Publishing folders*](projects.md#publishing-folders)), and its pending settings request and settings error, left out for none. No `project` is a 400 |
| POST | `/api/projects` | `{folder}` | `Project`: the project of `folder`, an existing absolute folder of its checkout, made known as a publish from it makes it, its settings kept. Local only, agents and the owner |
| GET | `/api/projects/pending?folder=` | | `PendingList` `{project, main, changes: [PendingChange]}`: the pending `assets.json` changes of the project of `folder`, any folder of one of its checkouts ([*Pending changes*](data.md#pending-changes)), held ones first, then picked ones waiting for their merge, each the first held first. `PendingChange` `{project, entryId, name, assets, op, fields, changes, why, held, updated, by, picture, picked, pickedBy, pickedFolder, pickedBranch}`: `assets` the slugs bound to the entry, `changes` what it changes in words ("status accepted, version 5", "new entry: model, use game, accepted v1", "removed"). Local only, agents and the owner |
| POST | `/api/projects/pending/pick` | `{folder, assets, all}` | `PendingPick` `{folder, path, files, picked: [PendingChange and overwritten], message}`: the pending changes of `assets` (slugs or entry names), or with `all` every one, written into the `assets.json` of the checkout of `folder`, never the main folder (a 400), and no longer pending ([*Pending changes*](data.md#pending-changes)). Nothing pending of a name is a 404. Local only, agents and the owner |
| POST | `/api/projects/assets-adopt` | `{folder, reason, session}` | The main folder's uncommitted `assets.json` differences of the project of `folder` held as pending changes, and its file restored ([*Pending changes*](data.md#pending-changes)): an agent's is 201 `Request` of kind `adopt`, its `adopt` `{folder, project, entries}`; the owner's adopts at once and answers `AdoptResult` `{folder, path, held, message}`. A merge conflict or a file that is not JSON is a 409. Local only |
| POST | `/api/projects/assets-init` | `{folder, strip, dryRun, reason, session}` | The first fill of the `assets.json` of the project in `folder`, a checkout of a project Spiffa knows ([*Where data lives*](data.md)). `strip` are the prefixes it strips from slugs (each the start of a slug, else a 400; blank ones dropped). `dryRun` answers its plan, `AssetsInitPlan` `{folder, project, path, strip, entries: [{name, kind, use, status, version, from}], merges: [{name, slugs}], kept: [{slug, why}], left: [{slug, why}]}`, `from` the slugs of each entry's assets; otherwise an agent's is 201 `Request`, the `assets` request it filed as `POST /api/requests` does, and the owner's writes the file at once and answers its `AssetsWrite`; a fill of the main folder of a project with git is held as pending changes ([*Pending changes*](data.md#pending-changes)). A project with the file in any of its checkouts, even uncommitted, or with changes held, is a 409 "assets.json is in \<folder> already: the first fill is only for a project without one"; with the file in none, the fill clears the entry ids an earlier fill whose file is gone left on the project's assets, and their versions' entry versions, in the store write that binds the new ones; a folder of no known project is a 400. Local only, agents and the owner |
| POST | `/api/projects/check` | `{folder}` | `Project`: the project of `folder`, an existing absolute folder of its checkout, its `spiffa.json` read again at once ([*Projects and spiffa.json*](projects.md)): a change files its settings request, and a file that cannot be read its `settingsError`. Local only, agents and the owner |

## Live events

`GET /api/ws` is a WebSocket on which the server sends each event as one JSON text frame, an `Event` as `/api/events`
lists it. It sends every event after event id `after` first, oldest first, then each new one as it happens, each once
and in order; without `after` it sends only new ones, and `after=0` sends the whole log first. `asset` (a slug) keeps
the events on that asset, `project` those on that project's assets ([*Projects*](#projects), below). Before the upgrade,
an `after` that is not a whole number or a relative `project` is a 400, an unknown asset a 404, and a page on another
site a 403: an `Origin`, when sent, must name the host the socket is opened on. The server pings every 25 seconds and
closes a socket that misses two pongs in a row. A client may not send messages (one closes the socket with 1008). While
the server stops, a new socket is a 503 that says so. Close codes: 1013 (try again later) for a client 256 events
behind, which catches up by connecting again with `after` = the last id it got; 1001 (going away) when the server stops;
1008 (policy violation) for a paired device that is revoked; 1011 (internal error) when the server fails to read the
event log.

## The remote listener

With remote access on, the server has a second listener, for the owner's paired devices alone. How to set it up, and what
each way costs, is in [*Remote access*](remote-access.md); these are its rules. It answers on `SPIFFA_REMOTE_LISTEN`, and at
one address, the remote address, which the mode gives:

| Mode | Who connects | The remote address | Speaks |
|---|---|---|---|
| `quick-tunnel` | cloudflared, from this machine | `https://<random>.trycloudflare.com`, which cloudflared tells (below) | HTTP, on a loopback address |
| `url` | the owner's front door, from this machine | `SPIFFA_REMOTE_URL` | HTTP, on a loopback address |
| `direct` | the devices themselves | `SPIFFA_REMOTE_URL`, else `https://` and the listener's address | HTTPS alone (TLS 1.2 or later, HTTP/1.1); plain HTTP gets a 400 |

A request there:
1. must name the remote address in its Host, in capitals or with `:443` too. Another is a 403 "bad host"; the log names both,
   at most once a minute. In quick-tunnel mode it is the address the last read learnt, and a request for another has the
   server read it again first, at most once in 5 seconds (a read cut short because its request went away does not count);
   before any read has found it, every request is refused.
2. must not carry `Authorization`: agents use the local address (403).
3. never reaches MCP (`/mcp`, 404), `POST /api/shutdown` or the routes marked *local only* (404).
4. may load `GET /pair` (the pairing screen), the page's own files (`/dist/…`, the app manifest, icons, service worker) and
   `POST /api/pair` `{code, label}` without pairing. The pairing screen reads the code from the link's fragment, so it is
   never in a log. A code is 128 random bits, works once and for 10 minutes, and is stored as its SHA-256; a used,
   expired or wrong one is a 403. The right code always works. Of wrong ones a visitor has 10 attempts, which may come at
   once, and gets one back each minute; all visitors together have 60, and get one back each second; past either, a wrong
   code is a 429 "too many pairing attempts: wait a minute", which the log tells at most once a minute. The body is at most
   4 KiB. A claimed code answers `{ok}` and sets the cookie `__Host-spiffa=<256 random bits>; Path=/; Max-Age=34560000;
   HttpOnly; Secure; SameSite=Lax`, stored as its SHA-256, with the remote address the device paired on.
5. needs, for anything else, the cookie of a paired device that is not revoked, at the remote address it paired on: without
   one, a page is a 303 to `/pair` and an API request a 401 "this device is not paired: open a pairing link made on the local
   machine". A device that was not seen for 60 days is refused the same way, and the next garbage collection revokes it. A
   paired device is the owner, as with local access, except that a version's files are uploaded (`POST /api/blobs`), never
   named by `path` (403). Threads and comments it writes record the device. Its last sight and address are written at most
   once a minute; a failed write is logged, and the request goes on.
6. needs, as with local access, `X-Spiffa: 1` on writes, which must come from Spiffa's own page at the remote address (its
   `Origin`); a socket needs that `Origin` too. In `url` mode the listener cannot tell whether the visitor came to the
   front door by `https://` or `http://`, so a page at `http://` and the same name counts as Spiffa's own for reads and
   sockets: the front door redirects `http://` to `https://`. `GET /api/health` answers only
   `{ok, version, uploadMax, remote: {mode, stable}}`.

**Visitors' addresses.** Attempts are counted, and devices listed, by the visitor's address, an IPv6 one's attempts by its
/64. It is the connection's, or, behind a front door, which connects from loopback, the one the front door names:
`Cf-Connecting-Ip` in quick-tunnel mode, and the last of `X-Forwarded-For` in url mode. Where it names none, all visitors
are one. Direct mode believes no header.

**Limits.** A request without a paired device's cookie has 10 seconds to send its body and a minute to take its answer, then
its connection is closed; a paired device's uploads, downloads and sockets take as long as they take. Headers are at most
64 KiB. The listener takes at most half as many connections at once as the process may open files, and the next ones wait,
so strangers never hold up local access.

**When it is down.** A listener that cannot take its address, or has no certificate to serve, is tried again every 30
seconds. Meanwhile there are no remote links and no pairing links: `GET /api/link` and `GET /api/health` say why, and `POST
/api/pairing` is a 409 with the reason. Local access goes on.

**Addresses that move.** In quick-tunnel mode the server reads the address from cloudflared's metrics server
(`SPIFFA_TUNNEL_METRICS`, `GET /quicktunnel`) every 30 seconds, and after a failed read (cloudflared starting, stopped or
without a tunnel) again after 1 second, then 2, 4… up to 30: a tunnel that comes up after a failed read is known within
seconds, and one that restarts between two reads at the next read, or at the first link more than 5 seconds after the last
([*Local and remote links*](mcp.md#local-and-remote-links)). A failed read keeps the address, since a request that arrives
came through cloudflared; health then reports the tunnel as not running. The log says when the server first finds the
address, when it changes, and when, and why, it cannot read it: once a change, never once a read. A quick tunnel that
restarts has a new random address, which no cookie crosses (`trycloudflare.com` is a public suffix), and the server holds to
that too: when a read finds a new address, it revokes every device paired at another and closes its sockets. In `url` and
`direct` mode the settings give the address, and the server does the same once, as it starts. The log says how many, and
Devices lists them as revoked. Turning remote access off revokes none: it closes the listener, every device's sockets and
the open pairing codes.

## Anchors

### A code review's anchors

A code review's thread anchors are `{kind: "code", item, file, side, line, code, sha}`: the file is named by
`file` (the page's name) or `path`, not both; `side` is `old` or `new`, `line` counts from 1, and `code` (the line as written
then) and `sha` (the commit it was on) are optional. A general comment on a stack item has only `kind` and `item` (and
optionally `sha`), and one with no anchor is on the first item. A code review also takes the anchor of another medium, such
as `{kind: "text", item, path, side, quote, start, end}` on a markdown file it shows rendered, checked as a passage
(below), or another medium's, whose shape that medium's viewer keeps. A code anchor with a field it does not have, an
anchor of a kind Spiffa does not know, or any other shape is a 400.

### A picture's anchors

A picture's anchors are `{kind: "image", name, size, point | rect | screenshot, view, page}`, on the picture file of the
version named `name` (of the thread's `fileRole` when it has one), on an image asset or a picture of any other asset;
every anchor on an image is one. `point` is `[x, y]` and `rect` `[x, y, w, h]` (`w` and `h` above 0, inside the
picture), from 0 to 1 across and down from its top left, of the picture upright (turned as its EXIF orientation says,
as every size, tile, crop and region of Spiffa's is); `screenshot` is `{image: [w, h], panels: [{label, asset,
version, role, name, rect}]}`, its pins and drawn shapes in its first comment's `data` (`{pins: [{n, screen, text, panel,
pin: {point: [x, y]} or null}], shapes: [{type, points, text, space: "image"}]}`, the shapes' points from 0 to 1 on the
picture); exactly one of the three. `view` is the 2D view it was written in, `{rect, channel: "rgb", "r", "g", "b" or
"a", tile, cmp: "off", "wipe", "flip", "onion" or "diff", wipe, onion}` (`cmp`, `wipe` and `onion` optional, from 0 to
1), and `page` `{asset, version}` the version of compare panel B a pin was made on. Spiffa fills `size`, the picture's
`[w, h]` in pixels from its file's `meta.pixels`; one sent is dropped, and a picture it cannot decode has none. An
unknown field at any level, a number out of its range, a name the version has no picture of, or two spots, is a 400
that names the field.

### A video's and a sound's anchors

A video's anchors are `{kind: "video", name, frames: [first, last], rate: [num, den], point | rect | screenshot, page}`,
on the video file of the version of the thread's `fileRole` named `name`, which a role of more than one file needs (with
no role, the version's one video file), on a video asset or a video of any other asset: an anchor of `kind` `video` is
checked as a video's whatever the asset. `frames` count from 0 on the review timeline, the proxy's constant `rate` (a
variable-rate source is renumbered at its review rate), `last` not before `first`; once the file's media stats are
made, `rate` must be the file's review rate (a 400 "this video counts frames at 24 fps" otherwise). At most one of
`point` `[x, y]`, `rect` `[x, y, w, h]` (from 0 to 1 of the displayed frame, as a picture's) and `screenshot` `{image:
[w, h], panels: [{label, asset, version, role, name, rect}]}`, whose pins are its first comment's `data.pins[].pin`,
`{frame, point}` or `null`; `page` `{asset, version}` is the compare panel's version a pin was made on. A sound's
anchors are `{kind: "audio", name, start, end, low, high, screenshot, page}` on a sound file, found the same way: `start`
in seconds from 0, `end` after it or none for a moment, and a band from `low` to `high` in Hz, both or neither, `low`
under `high` and, once the file's media stats are made, `high` at most half its sample rate; a Screenshot's pins are
`{time, hz}` (`hz` optional) or `null`. Drawn shapes in the first comment's `data.shapes` have `space` `frame` (points
from 0 to 1 of the frame) or `time-hz` (points `[seconds, Hz]`). A field it does not have, at any level, the older
`{kind: "video", start, end}` in seconds, a name the role lacks, or a file of the other medium is a 400 that names the
field or the file. A video file's `meta.uiZones`, `[{name, top, bottom, left, right}]` with each edge from 0 to 1 of
the frame, top above bottom and left of right, are the parts of the frame the project's UI covers, which its publisher
reads from the project's own source, and which agents read in words (get_thread, list_threads, get_asset, spiffa
threads); a file's `meta` is at most 4096 bytes.

### A passage's anchors

A passage's anchors, as a caller sends them, are `{kind: "text", name, quote, start, end}` on the text file of the version
named `name` (of the thread's `fileRole` when it has one), on a text asset or a text file of any other asset, and every
anchor on a text is one; a code review's names its file by `item`, `path` and `side` (`new` or `old`) instead. `quote` is
the passage as it is in the source, 1 to 2000 characters; `start` and `end` are its place in the source in code points,
both or neither, `end − start` the quote's length. Spiffa fills `prefix`, `suffix`, `lines`, `section` and `sha` (a caller
that sends one gets a 400 "filled by Spiffa"); a field it does not know, `name` with `item`, or a name the version has no
text file of is a 400 that names the field.

### A model's anchors

A model's model anchors are `{kind: "model", pin, camera, view, pose, page, screenshot, adjust}`, each part there only when
the note has it, in glTF axes: `pin` `{point: [x, y, z], normal: [3], node, mesh, meshHash, triangle, barycentric: [3],
file: "original" or "view"}` (the point in the GLB's scene space, the node by its path, the mesh's name, `""` for a mesh
without one, the triangle's index from 0, the file hit the original or its light copy, whose barycentric corners may
differ: use `point`), with every field but `meshHash` (which Spiffa fills) and a `camera`; an imported note's pin has its
`point` and `node`, which its source recorded, and its other fields only where it has them; `camera` `{position: [3], target: [3], fov, projection: "perspective" or "orthographic", height}`
(`height` required for an orthographic one);
`view` `{role, lod, override, cut, profile: {id, build, settings}, backend, size: [w, h], preset, xray, concept, fit,
figure, line, member, stand}` (`size` the canvas, which marks are drawn at; the rest each only when chosen: `preset` the named
view, 1 to 64 letters; `xray` and `figure` true or false; `concept` the concept picture's opacity, 0 to 1; `fit`
`figure` or `unit`; `line` the models lined up, 1 to 16 members `{asset, version, role, label, position: [3], yaw,
scale}`, each an asset's slug and a version from 1, `role` `model` (the default), `lod:<name>` or `variant:<name>`, a
`label` of at most 60 letters, `position` in glTF metres, `yaw` in degrees and `scale` above 0; `member` a pin's
lineup member, its index in the lineup from 0 (within `line` when the view has one), so equal members stay apart; `stand` `{count, from,
seed, sway}`, 10 to 400 trees, where each level after the first starts in metres from 0, a whole-number seed and the
wind on or off); `pose` `{clip, time, shapes, morphs}`, the pose the note was written at: a clip of 1 to 128 letters,
the time in it from 0 s, `shapes` `rules` (the look's rules drive them) or `manual`, and `morphs`, optional, at most 32
shapes set by hand by name, each 0 to 1 (under `rules`, shapes the rules leave alone); `page` `{asset, version}`,
the page a pin made in a compare panel was made on, when the thread is on the panel's asset and version; `screenshot` `{image: [w, h], panels: [{label, asset, version, role, profile, line}]}` (`line`, a lineup panel's members
in order as `view.line` keeps them, each with the role it drew); `adjust`
`{mirror, parts: {<name>: {pivot_gltf: [3], pivot_blender: [3], t_gltf: [3], t_blender: [3], q_gltf: [4], q_blender:
[4], euler_blender_deg: [3], scale}}}` (Adjust: each part it changes, its pivot and move in glTF's and Blender's axes,
its turn as quaternions `[x, y, z, w]` and as Blender's own XYZ Euler angles, `to_euler('XYZ')`, in degrees, and its
size from 0.5 to 2; to apply one, use `t_blender`, `q_blender` and `scale` about `pivot_blender`; its fields agree:
quaternions of length 1, the Blender fields the glTF ones in Blender's axes `(x, -z, y)`, and the Euler angles
`q_blender`'s turn, to the page's rounding). An unknown field, a list of the wrong length, a pin without one of its
fields or a camera, an Adjust part without one of its fields or whose fields disagree, a value Spiffa does not know, a field
named in other letters than these (`MESHHASH`) or a name given twice in one object is a 400; a part given as `null` is
left out; `import` and `view.legacy` are imported notes' own records, taken only on imported threads.
A Screenshot's first comment's `data` is `{pins: [{n, screen: [x, y], text, panel, member, pin}], shapes: [{type, points,
text}]}`, in the pixels of its picture (`screenshot.image`): each pin numbered from 1, at a point of the picture, on the
panel of that index in `screenshot.panels` (from 0), on a lineup on the `member` of that index in the panel's `line` (its
asset, version and role; its `pin` in that member's own model), its `pin` as above (with every field but `meshHash`) or `null` off
the model; each shape an `arrow` (tail, tip), `rect` or `ellipse` (two corners of its box), `text` (its place, and its
`text`) or `freehand` (2 points or more), its `points` `[x, y]`. Another shape, a field named in other letters or a name
given twice in one object is a 400. As an imported note's anchor pin, an imported note's data pin has its `point` and
`node` alone, and its data may also hold `legacy` (what its source recorded beyond the thread, an object), `at` (when
the page wrote the note, by its clock) and `writtenOn` (`{version, build}`, the version an unread note was written on,
when the import put it on the newest); a new note's data never does (Spiffa checks it with
`modelanchor.CheckScreenshotData`, imported). A pin note's marks are its first
comment's `{shapes}`, from 0 to 1 across and down the canvas at its camera.

### A scene's anchors

A scene's anchors are `{kind: "scene", shape, point: [x, y, z], normal, target: {kind, id}, near: {id, kind, distance},
path: {along, side, fromEdge, above}, span: {from, to, side}, area: [[x, z], …], adjust: {id, move: [dx, dy, dz], yaw},
camera: {name, projection, position, target, fov, height}, view: {role, mode: "map" or "3d"}, page: {asset, version},
screenshot: {image: [w, h], panels: [{label, asset, version, role}]}}`, in world metres, each part there only when the
note has it (`scene.ParseAnchor`): `shape` is `point` or `adjust` (both need `point`), `span` (`from` below `to` in
metres along the path, `side` `left`, `right` or `both`), `area` (at least 3 corners) or `screenshot` (a `camera` and
`screenshot`, no `point`). `target` is what a point is on (`ground`, `path`, `water`, or a prop's kind and id); `near`
the prop nearest it on the ground, within 50 m; `path`, on a scene with a path ([*Scenes*](scene-styles.md)), the
point's place relative to it: `along` metres along it, `side` `left` or `right` of its direction, `fromEdge` metres off
its edge (below 0 inside it) and `above` metres above its centre line. An `adjust` names its prop's `id` and a `move`
(in the path's frame at the prop, x toward its left, y up, z along it, when the anchor has a `path`; else in the
scene's axes) or a `yaw`, and an orthographic camera its `height`. A thread on a scene takes no anchor or a
scene anchor: an unknown field at any level, a number JSON cannot hold or a shape without what it needs is a 400 that
says why.

## Placement

On the version on screen (`…/threads?on=<n>`), a model thread is placed by its spots on the model's surface:
its pin, each pin of its Screenshot on the model (on the version of its panel), each part its Adjust moves. A spot is
current while its mesh's content hash (the pin's `meshHash`, else the stats of the version it was written on) is that of
the shown version's mesh of the node, then of the mesh's name, in its file of `view.role`; outdated once the hash changed
or the mesh is gone; unknown while stats are made (they are asked for), when made stats cannot be read (which is
logged), or when it names no node. An Adjust's part is
every mesh at or under its `nodes` in the `parts` file of the version it was written on, each against the shown
version's mesh of the same node path (by the part's name as a node when that version has no `parts` file). A spot is
`current` on the version it was written on (a Screenshot's pin on the version of its panel). A thread is `outdated`
when any spot is, else `unknown` when any is, else `current`; one with no
spot on the surface (a general comment, a camera alone, a Screenshot without pins on the model, another medium) is
`none`. A note on a picture or a passage is `unknown` until Spiffa compares pictures and finds passages: "Unknown on
v14: the pictures are not compared yet", "Unknown on v14: the passage is not looked for yet".

A scene thread is placed by the draw list of its file role (else of its `view.role`) on the version it was written on
and on the shown one (`scene.Reanchor`): a spot on a prop follows the prop; where both draw lists have a path, a spot
within 15 m of its edge is carried by its distance along it, side and distance from the edge onto the new path; any
other spot stays at its world point; it is `current` where it did not move and no height within 3 m changed by 0.15 m or
more and no prop came or went there, `moved` when only the path moved it, else `outdated`. Written on a version whose
draw list is missing, a spot is carried by its stored path place and compared with its stored height. A span is
`current` while the path over it is the same, `moved` while the new path still reaches it, `outdated` on a draw list
without a path; an area is
`current` or `outdated` by the ground and props inside it. A Screenshot is `current` only on the very draw list it was
made on. A thread is `current` on the version it was written on, `outdated` where the shown draw list is missing, and
`unknown` where one cannot be read (which is logged). A `moved` thread has its anchor at the new place as
`placedAnchor`, with its path place and nearest prop there.

## Texts in git

A text file of a checkout, such as a plan or a spec, is registered as a text in git with `spiffa publish
ASSET --git FILE [--branch B]` (MCP `publish_version` with `git: {path, branch}`): an asset of kind `text` whose meta
`git` is `{repo, branch, path}` (the checkout's git common dir, the branch, the checkout's own by default, and the path
from the repository's root), whose project is that common dir, and whose `code_key` is `text:<common dir>:<branch>:<path>`,
so registering it again answers the same asset, and registering it as another slug is a 409 that names it. Its v1 is
the newest commit of the branch that changed the file; registering an archived one brings it back with its refs. Its
versions are made on a read, as a code review's heads are (`GET /api/assets/{slug}`, a new thread): each later commit of
the branch that changes the file is the next version, with the commit's subject as its note, `{branch, commit}` as its
source, no author and the commit's time, and one file, role `text`, read from git at that commit (its row keeps the
commit as `git_ref` and `{path, blob}` as its meta; it has no hash). One read makes at most 20; a read of a branch head
Spiffa saw last costs one git call. `refs/spiffa/<asset id>/v<n>` keeps each version's commit, in the common dir, which
outlives the worktree it was registered from; an archive deletes them. A branch head without the file (deleted, or
renamed with `git mv`) makes no version and sets the asset's `meta.gitGone` to that head until the file is back at its
path; a branch rewritten past the latest version's commit (a rebase, a force-push) makes the next version at its newest
commit that changed the file. Spiffa writes only `refs/spiffa/*`: no branch, index or worktree. The publish's answer has
`notice` "Uncommitted changes are not in Spiffa until committed" when the checkout, on that branch, has the file changed.
Files are not published on a text in git (a 400), and it gets no `assets.json` entry: its record is its history.

## Projects

An asset's `project` is the repository whose agents work on it: the checkout's git common dir, so every worktree of it
counts as the same project. Where a project is given, to make an asset or to keep a project's assets, events or inbox,
it is any absolute folder of the checkout (a worktree, the checkout's root, a subfolder, or a file in it such as a
worktree's `.git`): the server reads the git common dir from it (`git rev-parse --path-format=absolute
--git-common-dir`). A folder in no checkout, or one that is gone, stays as it is given, cleaned and with its symlinks
resolved while it is there; a relative one is a 400. Spiffa knows a project once a version is published from one of its
checkouts, or `spiffa project add FOLDER` adds it (for a project with no publish yet, or with no git): its id, the git
common dir (else its one folder), its main folder, the main worktree's, its handle, and the settings its allowed
`spiffa.json` gives ([*Projects and spiffa.json*](projects.md)): where its `assets.json` is in each checkout, and the
use rules for new entries (with none matching, `game`). `spiffa project` shows the project of the checkout it runs in,
and its checkouts with their branches.
