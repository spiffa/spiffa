# Where data lives

What Spiffa stores and where: `SPIFFA_HOME` and the `SPIFFA_` variables, a project's `assets.json` in its checkouts
(with categories, renames and the changes Spiffa holds for it), the thumbnails and previews and their tools, and garbage
collection. It is for agents, scripts and people running or integrating Spiffa; the overview is in the
[README](../README.md).

## SPIFFA_HOME and the machine settings

`SPIFFA_HOME`, by default `~/.spiffa`: the database `spiffa.db` (SQLite), the files of versions, of thumbnails and
previews and of profile builds in `blobs/sha256/ab/cd/<hash>`, unfinished uploads (`ingest-*`) and the scratch folders
of the thumbnail tools (`derive-*`) in `tmp/`, which a server clears as it starts, the folders of profile builds
(`build-*`) there, which the build lane removes as it starts unless their build is queued ([*Render
profiles*](profiles.md)), `lock`, which the server holds while it runs (a server that takes over waits for the one
before it to let go before it clears `tmp/` and opens the database), database snapshots taken before migrations in
`snapshots/`, agents' tokens in `agents/<agent>.token`, the agents' skill in `skills/spiffa/`, the thumbnail tools in
`tools/derive/` (unless the binary runs in a checkout), `install.json` with what `spiffa install` wrote, `install.lock`,
which has two installs take turns, `server.log` with the output of a server a command started, `stopped`, which is
there from `spiffa stop` until a server starts ([*The app's start*](commands.md#the-apps-start)), and `tunnel.log`, the
quick tunnel's output where no service runs it, `cloudflared.yml`, the empty settings it runs with, `remote-turning`
while remote access is turned on or off, and `server.json` while the server runs (`starting.json` while it starts), with
its process and its port: by it `spiffa stop` and `spiffa remote off` find the server also when `SPIFFA_PORT` says
another by then, and a server that does not end is killed only when it is the one noted there. `SPIFFA_PORT` changes the
port (default 7531).

Remote access, off by default, has a listener of its own, on another port than `SPIFFA_PORT`. Its settings are
`SPIFFA_REMOTE` (the mode), `SPIFFA_REMOTE_LISTEN`, `SPIFFA_REMOTE_URL`, `SPIFFA_REMOTE_CERT`, `SPIFFA_REMOTE_KEY`,
`SPIFFA_TUNNEL_METRICS` and `SPIFFA_CLOUDFLARED`: what each is, is in [*Remote access*](remote-access.md#settings). Devices
turns the quick tunnel on and off ([*Turning remote access on and
off*](operations.md#turning-remote-access-on-and-off)), and `spiffa install --remote` sets up every mode
([*Remote access*](install.md#remote-access)). Spiffa's own certificate for `direct` is in `remote/`, as `self-signed.crt`
and `self-signed.key`, a folder only the user reads; its own copy of `cloudflared`, which it downloads as the quick tunnel
is turned on and finds none on the `PATH` or in `~/.local/bin`, is `bin/cloudflared`.

How other devices reach Spiffa is the owner's to say, and so is which folders every agent may publish from (`SPIFFA_ROOTS`).
Both belong in `spiffa.env` (below). In the environment they count for the owner's own commands alone: a server that an
agent's command starts leaves them out, whatever the agent's environment says, and its log names what it left out; `spiffa
install` refuses an agent that has one in its environment.

`SPIFFA_ROOTS`, absolute folders separated as a `PATH`'s are (by `:`, on Windows by `;`), are folders every project's agents may publish files from, besides
each project's own ([*Publishing folders*](projects.md#publishing-folders); default none). Every `SPIFFA_` variable of
this page but `SPIFFA_HOME` can also be set in `SPIFFA_HOME/spiffa.env`, the machine's settings:
lines of `NAME=VALUE`, with blank lines and `#` comments; the environment wins over the file, and a line of another
shape stops Spiffa, naming it. The installed server's unit sets some of them itself
([*Machine settings*](operations.md#machine-settings)). The owner's resumable uploads (`/api/uploads`) wait in
`tmp/uploads/` as `<id>` (the bytes so far), `<id>.info` (tus's record of the upload) and, while a request writes it,
`<id>.lock`; the server makes the folder, keeps it as it starts, so an upload resumes after a restart, and moves a
finished upload's file into `blobs/` by a rename on the same disk. Garbage collection removes an upload unchanged for 24
hours whose lock no request holds ([*Garbage collection*](#garbage-collection)). `SPIFFA_UPLOAD_MAX` is the most bytes
one such upload may have (a positive whole number; default 4000000000, 4 GB).

## A project's `assets.json`

A project's `assets.json` lives in its checkouts, never in `SPIFFA_HOME`: Spiffa reads it from every checkout of every
project it knows ([*Projects*](http-api.md#projects)) and keeps what it read in memory only. The server reads each
checkout's file every 2 seconds and lists the checkouts again (`git worktree list`, with their HEADs) every 30 seconds;
a project with no git is its one folder. Each change of a checkout's entries, of its file's error or of which entries
are not committed yet is an `assets.changed` event, with no actor and no asset, payload `{project, folder}`. The main
folder's entries are bound to Spiffa assets by id (`entry_id`, in the database): an entry whose id no asset of the
project carries binds the unbound asset of the project whose slug is its name, of its kind, else a new asset made from
it with no versions and made by no one; a name that is another asset's slug is a problem of the file. Parts (a name with
`/`) and code reviews are never bound. A rename in the file keeps the binding, and so does a rename in Spiffa
([below](#renames)). An entry is *not committed yet* when it differs from the same id's entry in the file at its
checkout's `HEAD`, or is not there (`git cat-file`, read only).

## Categories

An asset's category (`assets.category`, `''` for none) groups it in the asset list, such as `environment/trees`: lowercase
segments of `[a-z0-9]` words joined by `-`, the segments joined by `/`, at most 4 segments and 80 characters. A part
never has its own: it shows its asset's, the one its slug's first segment names. Any agent or the owner sets it (publish
`--category`, `spiffa category`, `publish_version`'s `category`; an `asset.category` event `{before, after}`), and the set
writes the `category` member of the asset's entry in the caller's checkout's `assets.json` when that file has the entry
(none takes the member away; an `assets.written` event, `why` `category`). When the main folder's file is read for
binding, each bound asset whose main entry names another category takes it (an `asset.category` event with no actor),
and while that entry names one a set keeps the asset in it: a set from a branch shows once the branch merges. An approval
that adds or writes an entry writes the asset's category into it, and the first fill writes each asset's. Code reviews
and texts in git may have one; they have no entry.

## Renames

A rename, the owner's or an agent's request the owner allows, gives an asset a flat slug and moves its parts with it
(`char-06/head` to `char-07/head`), in one write and one `asset.slug` event `{from, to, parts: [{from, to}]}`; a part is
never renamed alone, and a code review, named by its branches, never. Each old slug becomes an alias
(`asset_aliases`, slug to asset id) that keeps leading to the asset: the API answers the asset in place, the page's
`/a/<old>[/v/<n>]` is a 308 to the new address with the query kept. An alias is never a new asset's slug, and a rename
back onto one of the same asset's aliases drops that alias. A rename keeps the binding (`entry_id`) and never writes
`assets.json`; `entryOf` moves the binding of another asset of the same project, such as an older duplicate, to the
renamed one, which must carry none. When the main folder's entry then names the asset otherwise, the answer says so:
"assets.json still names its entry \<name>: rename it there in your branch if it should match".

## Writes of `assets.json`

Spiffa writes a checkout's `assets.json` only on the owner's acts: an approval, a change of an entry's use, and marking
or unmarking a reference picture. It writes the checkout the asset's version was published from while that folder is
there and on the version's branch, else the first checkout on that branch, else the main folder (with no version or no
branch, the main folder). **It never writes the main folder of a project with git**
([*Pending changes*](#pending-changes), below): a write that would go there is held as a pending change for an agent to
pick into its own worktree. It changes only the entries concerned, in the file as it is on disk then, and keeps the rest
byte for byte; it never stages, commits or switches a branch. An approval of a whole asset of a project (not a part, not
a code review) sets its entry `accepted` at its version plus one, or adds an entry accepted at 1 (a new UUID v7, its use
from the project's use rules, else `game`; named by its slug, or, for an asset that carries an id the main folder's file
has, by that entry's name), and maps the Spiffa version to that number; approving a version already mapped to its
accepted entry writes nothing. When the checkout an approval writes has no file but another checkout of the project has
one (a branch cut before the file came, or the first fill not merged yet), it writes the main folder's file, else the
first checkout's that has one, and says so: its `target` is the checkout it was for, and its message "assets.json
updated in \<folder>, since \<target> has none: commit it with your work". An approval in a project none of whose
checkouts has the file writes nothing, its message "no checkout of the project has assets.json: nothing written". A
write that fails keeps the verdict and says why. Each write is told as `{folder, path, files, message, error, target}`,
the message "assets.json updated in \<folder>: commit it with your work": an approval's `verdict.added` event carries it
(`{"assetsFile"}`), and the other writes are an `assets.written` event `{assetsFile, why}` (`why` `use`, `reference`,
`unreference` or `decision`) on the asset, or `init` on no asset, which is feedback when the owner made it; an agent's
decision is not. Marking a picture of a thread (an attachment of one of its comments, or its preview) as a reference
publishes it as the image asset `<asset>-ref-<n>`, version 1 by the owner, linked from the thread's asset (`reference`),
saves it as `<referencePath>/<slug>.png|jpg|webp` in the checkout the asset's latest version writes to (making the
folder when it is missing) and adds its entry, accepted at 1 for use `reference`; the mark (`reference_marks`) keeps the
SHA-256 written. A mark that fails once the asset is published (its picture or the file's write) archives that asset and
removes its picture. Unmarking removes the entry, and its id from the `refs` of that file's decisions, and the picture
unless that checkout's `HEAD` has it or its bytes changed; the Spiffa asset stays.

## Pending changes

A write of `assets.json` into the main folder of a project with git (an approval, a category, a use,
a decision, a reference mark or unmark, the first fill) changes nothing on disk: Spiffa computes it as before, on main's
file *as Spiffa sees it*, and holds each entry it changes as a pending change (`pending_entries`, one per project and entry
id: `op` `set` or `remove`, the entry as the write made it, the `fields` it sets of `name`, `kind`, `use`, `status`,
`version`, `category`, `files` and `decisions`, `base`, main's own entry when it was first held, a reference picture's
`{path, hash}`, `why` (`approval`, `category`, `use`, `decision`, `reference`, `unreference`, `init` or `adopt`), when and
by whom). Its write is told with `held: true`, its `folder` the main folder, no `files`, and the message "assets.json
change held for a branch, since Spiffa never writes the main checkout \<main>: pick it into your worktree with spiffa assets
pick \<names>, and commit it with your work" (a first fill's "assets.json first fill held for a branch, …"). A newer
change of the same entry merges into its row: the fields join, the newest values win, `base` stays, and a picked row is
pending again; a removal of an entry whose held add was never picked cancels both; fields equal to main's own are
dropped. Each hold is an `assets.held` event `{project, entry, name, why, op, fields}` on the entry's asset. *Main's file
as Spiffa sees it* is the file on disk with every held and picked change laid on it, in the order they were first held
(a set sets its fields on the entry, or adds the whole entry where the file lacks it; a held first fill makes a file
there): the sync, binding, categories, the asset page's `entry`, `entryName` and `notInFile`, decisions and the next
approval's version all read it, so two approvals before a merge give two versions. A reference picture held with its
entry is never saved into the main folder. Each sync of the main folder's file drops from each change the fields the file
on disk has already, and the change when none is left (a remove when the file lacks the entry): its commit reached main,
or someone made the same edit by hand (an `assets.done` event, with no actor). A picked change whose checkout is no
longer one of the project's is pending again (`assets.unpicked`). A project with no git is its one folder, with no
branch to pick into: it is written as before.

`spiffa assets pending` (`GET /api/projects/pending`) lists them; `spiffa assets pick ASSET... | --all` (`POST
/api/projects/pending/pick`), from an agent's own worktree of the project, writes them into that checkout's file, byte for
byte as every write (a worktree without the file gets a new one), with a held reference picture beside its entry, and
answers "assets.json updated in \<folder>: commit it with your work" with a line per change; a field the worktree's entry
had changed itself (neither `base`'s value nor the change's) is overwritten, newest wins, and named "overwrote \<field>
\<branch value> → \<value> (the branch's own change)". A pick in the main folder is refused, "\<main> is the project's main
checkout, which Spiffa never writes: pick from your own worktree of the project, where you commit your work". A pick
records who, where and when (`assets.picked`); the change is no longer listed as pending, but stays laid on main's file
until main has it. `spiffa assets adopt` (`POST /api/projects/assets-adopt`) turns the main folder's uncommitted
`assets.json` differences against `HEAD` into pending changes (`why` `adopt`, `base` `HEAD`'s entry) and restores the file
to `HEAD`'s (removes it when `HEAD` has none), so main's file as Spiffa sees it stays as it was; an agent's is a request of
kind `adopt` the owner allows, the owner's runs at once. A file git lists unmerged is refused, "assets.json in \<main> has a
merge conflict: resolve it first", and one that is not valid JSON, "… is not valid JSON: fix it first"; a file with no
difference from `HEAD` is a 400.

## The first fill

The first fill writes a checkout's `assets.json` where the project has none (`spiffa assets init FOLDER`, `POST
/api/projects/assets-init`): an entry, with a new UUID v7, for each whole asset of the project that is not a code review,
archived, or a test asset (only drafts, or no version), named by its slug without the first prefix of `--strip
PREFIX,...` (`strip`) it starts with, such as the old review prefixes a team named its assets by (none unless given;
the plan carries them, so an agent's request is allowed with the prefixes it asked for). Assets of one name and kind
become one entry (its merges); a stripped name that an asset of another kind has keeps the full slug. An entry with an approved version is `accepted` at
1, and that version maps to it; any other is `wip` at 0; its use is the project's rules'. An agent's fill is a request of
kind `assets` that the owner allows in the Requests view; the owner's own is written at once. The file is new
(`referencePath` `assets/reference`, no folder made), every asset of an entry carries its id, and the write is an
`assets.written` (`why` `init`), "assets.json written in \<folder>: commit it with your work".

## Thumbnails and previews

Thumbnails, previews, light copies and the like are made by a queue in the database that survives a restart: one job at a time per lane, each tool at
`nice 10` in its own scratch folder, which is its `TMPDIR`. A version's are queued when it is published, a draft's
thumbnail when it is promoted: stats of every `.glb` in a role `model`, `lod:*` or `variant:*` (lane `gltf`, `stats.mjs`:
counts, textures, clips, bounds and each mesh's node path and content hash); a light copy of each over `SPIFFA_VIEWCOPY_MIN`
(`gltf`, `viewcopy.mjs`: every triangle, positions byte for byte, textures at most 2048 px, the meshopt settings game
runtimes commonly use),
asked for again when a version is read after the copy was dropped; a gzip twin of each `.json`, `.js`, `.mjs` and `.css`
file (`gzip`, in Spiffa), never of a GLB, which emits no events; and, unless the version is a draft or withdrawn, a 256 px
WebP thumbnail of its first `render:*` or `image` picture in PNG, JPEG or WebP (`image`, `thumb.mjs`), else a 256 × 256
PNG of its `model` drawn by Spiffa's viewer in plain Three.js, never in a render profile's look (`browser`, `shot.mjs`:
the version's address on the local listener in capture mode with `profile=three`, opened as the owner in `SPIFFA_CHROMIUM`
on SwiftShader, keyed by the version alone); a model with a light copy is drawn from the copy, once it is made, so the
browser never loads the original, and gets none when the copy fails. A picture of the role `image`, `reference`,
`variant:*`, `texture:*` or `render:*` over 2048 px on its long side, over 4 MiB, or turned by its EXIF orientation gets zoom tiles (lane `vips`,
`tiles.mjs`, sharp's bundled libvips: one Deep Zoom pyramid in a zip, `image.dzi` and 510 px WebP tiles with 1 px overlap,
alpha kept) and a thumbnail. Everything made of a picture is of it upright, turned as its EXIF orientation says. A missing file gets none of these. A note on a
model with a camera and no picture gets an 800 × 600 shot from its camera the same way, asked for when its preview is
(`GET /api/threads/{id}/preview`). A video in the role `video`, `variant:*` or `reference` gets its `media-stats`,
`video-proxy` (the H.264 copy every listener plays, at its review rate), `video-framehash` (each frame's MD5, which
places notes) and `audio-peaks`, then its `video-filmstrip` from the proxy, and the version's first `video` file its
`video-thumb`; a sound in the role `audio`, `mix:*`, `situation:*`, `variant:*` or `reference` its `media-stats` and
`audio-peaks`, and an `audio-proxy` over `SPIFFA_AUDIOCOPY_MIN` or of a type other than WAV, FLAC, MP3 and AAC. On demand:
`audio-spectrogram` tiles, a note's `video-frame` (1280 px wide, from the proxy) or `audio-shot` (800 × 400), and
`audio-compare` of a note's range against another version's sound. Short jobs run in the lane `ffmpeg`, proxies and
frame hashes in `transcode` ([`docs/operations.md`](operations.md), [*Media*](operations.md#media)). At start the queue
asks, at backfill priority, which emits no events, for what the latest version of each listed asset lacks: its thumbnail
and its models' stats. A version's are queued in one write, all or none; gzip twins and thumbnails that a failed write
left out are not asked for again. When a recipe's rev goes up in a new release, a version read asks for its stats and
light copy at the new rev and shows the newest made of any rev meanwhile; rows of an old rev, or of a recipe or lane
Spiffa no longer has, still queued at start fail there, without events, and a retry is of the current rev only. The node
tools are the pinned ones of `SPIFFA_DERIVE` ([*The thumbnail tools*](#the-thumbnail-tools)); while their
npm packages are missing, or older than their lock file, a job fails at once with "run spiffa setup (in a checkout: make
derive), then retry". A Draco-compressed GLB fails for good. A tool that runs over
its time is killed with all it started, and so is one running when the server stops, whose job goes back to the queue; a
tool that ends has what it left running killed too. When the server dies, the tool it ran is killed with it (the
kernel's parent-death signal), but what that tool started in turn ends only if it ends with its parent; the next server
clears the scratch and runs the job again, unless it was on its last attempt: then it fails, "stopped mid-job on its
last attempt", so a job that takes the server down does so at most twice. A recipe that runs in Spiffa and panics fails
its job; the server goes on. A timeout or a tool killed by a signal is tried once more a minute later; any other failure
stays failed until the owner retries it or a server starts with other tools. A tool that could not start is no failure
of the file: what failed for it is made by the next server that starts with the tool working, also when it is the very
same tool. That is told by no tool's words: the system says it of a
program it does not start; the node scripts say it, by exit status 69, of a package or one of its libraries that does
not load (`derive/start.mjs`) and of a browser that does not launch; and after any other failure node, or ffmpeg and
ffprobe, must tell their version, else it was theirs. A job that finds no room on the disk (out
of space or over a quota) goes back to the queue, its attempt not counted, and its lane claims nothing for 5 minutes.
The queue's own writes that fail, as a full or busy disk refuses them, are tried again: the start's until it is written,
a job's result for up to a minute, also while the server stops, and a row a lane left running is queued again at its
next claim.

### The thumbnail tools

`spiffa setup` installs what they need ([*Setup and doctor*](commands.md#setup-and-doctor)).

The tools: `SPIFFA_NODE` (default the Node.js `spiffa setup` found to work, which it notes in
`SPIFFA_HOME/tools/programs.json`, while it is there, else the `node` on the `PATH`; 20.9 or later), `SPIFFA_CHROMIUM` (default the headless
Chromium that `spiffa setup` found to work, which it records beside the thumbnail tools' packages, else the one their
playwright-core installed for its own version, in Playwright's cache folder:
`~/.cache/ms-playwright` on Linux, `~/Library/Caches/ms-playwright` on macOS, `%LOCALAPPDATA%\ms-playwright` on Windows),
`SPIFFA_DERIVE`, the folder of the pinned thumbnail tools (default the checkout's `derive/` for a binary in a checkout's
`dist/`, also through a link to it; for any other binary `SPIFFA_HOME/tools/derive`, where `spiffa serve` unpacks the
tools the binary holds as it starts, writing only those that changed, all of them or none, and leaving `node_modules`
alone; when it cannot, its log says why, and thumbnails wait until a start that can), `SPIFFA_BUILD_PATH`,
the `PATH` tools run with (default `SPIFFA_NODE`'s folder, then `~/.local/bin`, `/usr/local/bin`, `/usr/bin` and `/bin`
on Linux, with `/opt/homebrew/bin` before `/usr/local/bin` on macOS, and on Windows `SPIFFA_NODE`'s folder, then the
server's own `PATH`; the rest of the environment is the server's), and `SPIFFA_CACHE`, their caches (default `SPIFFA_HOME/cache`).
`SPIFFA_VIEWCOPY_MIN` is the size in bytes over which a model gets a copy for remote access (default 20971520, 20 MiB).
`SPIFFA_FFMPEG` and `SPIFFA_FFPROBE` (default the ones `spiffa setup` noted the same way, else the `ffmpeg` on the `PATH`
and the `ffprobe` beside it, else the one on the `PATH`) read videos and sounds; Spiffa installs neither, and without them every ffmpeg job fails at once, "ffmpeg
is not installed: put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup". These four settings are absolute paths. The
server's `PATH` is its service's ([*Install, uninstall and the desktop app*](install.md)), which has the folders where
`spiffa install` found the programs. `SPIFFA_AUDIOCOPY_MIN` is the size in bytes over which a sound gets an `audio-proxy` for remote access
(default 16777216, 16 MiB). `SPIFFA_DERIVE_LANES`, lanes separated by commas (`gltf`, `image`, `vips`, `browser`,
`gzip`, `build`, `ffmpeg`, `transcode`), runs only those lanes (default every lane).

## Garbage collection

`spiffa serve` collects garbage 10 minutes after it starts, then every 6 hours, and after each
collection a scrub hashes up to 2 GiB of the stored files again; `spiffa gc` collects now (`--dry-run` only counts).
Every file a reference holds is kept: the files of every version (drafts and withdrawn ones too), the attachments of
comments and drafts, the manifest and log of each build kept and every file and gzip twin its manifest lists, the
manifest of each pending look request and every file it lists, and the source and file of each thumbnail or preview kept.
In one write a collection drops the profile builds it no longer keeps (a
build that is not recorded, that no version names, that is not among the newest 3 done builds of its profile and
arguments and that finished over 14 days ago; a build the same as another once it is not among those newest 3; a build
that failed over 7 days ago), then the thumbnails and previews (of a source nothing else references; of a rev below the recipe's
current one when it is not done, and when it is done once the current rev of the same file and params is done too, as
Spiffa shows it while the current one is made; failed over 7 days ago; thumbnails, shots, light copies and gzip twins
unused for 30 days, their last use or else their end; a model's stats stay while their source does), the pairing codes
used or expired over 7 days ago, and the feedback held for agent sessions whose cursor has not moved for 30 days (the
feedback still awaits an agent); it revokes the paired devices unseen for 60 days, counted from their last sight, or from
their pairing while they were never seen, which were refused from then on already, and deletes none of them; then it drops the rows of the blobs nothing references that were last stored over a day ago;
once that write commits, it removes their files. A disk walk then removes the files under `blobs/` that have no row, as
a publish refused at a later file leaves them, and the scratch in `tmp/` (`ingest-*`, `derive-*`, `build-*`, but the
folder of a build still queued or running), last changed over a day ago. Last it removes the partial uploads in
`tmp/uploads/` none of whose files has changed for 24 hours, and a lone record, lock or stop file as old, unless a
request holds the upload's lock: it takes the lock without waiting and never asks a request to stop. A collection holds the file store alone, and
every write that stores files and records them (a publish, an upload, a comment's or a draft's files, a thumbnail or preview, a
build, a recorded build) holds it from its first file stored until its write commits, so no file is removed between its
store and its record; a collection waits for a moment when nothing is being stored, without holding up the writes that
start meanwhile. A build's manifest that cannot be read stops the collection, as the files it lists would go. The scrub
hashes the files never checked first, then the one checked longest ago; a file whose bytes no longer have its hash, or
that is gone, is marked corrupt, logged and announced (a `blob.corrupt` event, `{hash, why}`), and never deleted.
`spiffa purge ASSET N` (the owner's) purges a version's files: they lose their blobs and are marked `purged` (a
`version.purged` event); the next collection a day on removes their blobs and what was derived from them, and the
version, its threads and its verdicts stay.
