# Render profiles: registering and building

How a project's render profiles are registered, how Spiffa builds them, and how a version records the build it is
drawn with: for agents, scripts and people who bring a renderer to Spiffa. The contract of the profile's module itself
is in [*Bring your own renderer*](../page/docs/render-profiles.md); the overview of Spiffa is in the
[README](../README.md).

## Registering a profile

A render profile is a renderer the owner brings, which the viewer draws models with
([`page/docs/render-profiles.md`](../page/docs/render-profiles.md)). A project's `spiffa.json` gives its profiles
(`profiles`, [*Projects and spiffa.json*](projects.md)): a module and a build command are code that runs, so a profile
is the project's once the owner allows the settings that give it, as a project's settings are allowed. Allowing them
makes each profile the project's (the store's `profiles` row of the project and the id), with the profile's fields as
written; a field left out takes the default: the id as its title, 900 seconds, the kind `model`, no default-for, no
export names (`names`) and no presentation config (`ui`, an object, or the path of a JSON file inside the profile's
folder, read when the settings are allowed). A profile of the id that Spiffa had before projects gave profiles, which
every project saw, is claimed: it becomes the project's, its builds with it, so the versions pinned to them keep them,
and another project no longer sees it. A profile the newly allowed settings no longer give is retired: no longer listed
or offered as a default look, while it and its builds stay, so the versions pinned to them keep them. A folder Spiffa
builds that has no done build gets one build of its default arguments queued once the allow is written; a prebuilt
module that has none gets its files as they are then (a folder's `out`, else the folder; a file's one file), read from
its own folder, as its build in the allow's write. A folder Spiffa builds that the owner allowed is trusted: later
builds of this folder are used without asking, whatever it holds by then, and agents may ask for them (`profile build`).
`profile record` stores every file of a folder as a build of a profile, as they are, the owner's, locally only (the
recorded legacy builds of earlier looks were recorded so, and a prebuilt module's later builds are), of the project of
the checkout it runs in; it refuses an agent before it asks the server.
`profile retire ID` retires a profile of no project, one registered before projects gave profiles, as the owner or an
agent asks: it is no longer listed, while its builds and the versions pinned to them stay. A profile a project has is
refused with "retire it by removing it from the project's spiffa.json", which retires it so.

## A profile's form and fields

A profile is a prebuilt ES module, `form` `file` or a `folder` with no `build`, whose build is its files; or a
folder Spiffa builds with its own command, `build`, an argument list run as it is, never through a shell, so `;` or `&&`
is an argument like any other, writing the module `entry` into `out`. Each `{NAME}` in it needs a default in `args`, and
every value, a default or one a build asks for, is 1 to 40 lowercase letters, digits and `-`, starting with a letter or
digit. A profile's id is a lowercase letter, then lowercase letters, digits and `-` (`three` is Spiffa's own look); its
`path` is resolved as `spiffa.json`'s paths are; the entry ends `.js`; `out` is a folder inside the profile's; both are
written as clean relative paths (`entry.js`, not `./entry.js`; `dist`, not `dist/` or `out/../dist`). A folder Spiffa
builds writes its own `out`, not `.`, not in a `node_modules` (which a build's copy links to the profile's own) and not
through a link in the folder (the output folder itself may be one: the copy leaves it out): Spiffa removes and stores
what is there. `timeoutSec` is 1 to 1800 seconds; `kinds` are asset kinds and `defaultFor` slug globs. What
Spiffa could not use of a profile that the file itself shows (its entry, `out`, `build` and `args`, `defaultFor`,
`names`) is an error of the file: it files no request, and the project's check shows it. What only its files show (an
`out` reached through a link, a `ui` file or a prebuilt module Spiffa cannot read) is refused when the owner allows the
settings, in words that name it, and the request stays pending. A folder
Spiffa cannot read in the folder recorded is a 400 that names it.

## The look the page draws

The look the page draws a model in is the address's `profile` (`three`, `<id>`: its current build, `<id>:<build>`,
`reviewed`: the build the version recorded), else the asset's own (the owner's *Use as this asset's default*, `PUT
/api/assets/{slug}/-/profile`), else the first profile, in the order they were registered, that draws the asset's kind
and whose `--default-for` globs match its slug, else Spiffa's own Three.js. While that look has no build to draw (none
yet, building, failed) the page draws Three.js and says so ([page/docs/ui-spec.md](../page/docs/ui-spec.md) section 18).

## A build is identified by its output

Its manifest, a blob in Spiffa's own format `{"spiffaProfileBuild": 1, "profile", "entry", "files": {"<path>": {"hash",
"size", "gz"}}}` (`gz`, the gzip twin, of each `.js`, `.mjs`, `.css` and `.json` file), lists every file it made. The
build's output hash, which names the build for good, is the SHA-256 of the manifest without its twins and its format, as
canonical JSON (keys sorted, no spaces), `{"entry","files":{"<path>":{"hash", "size"}},"profile"}`. So the same bytes of
the same profile and entry are the same build across Go releases, whose gzip may write other twins, and across Spiffa
releases; two profiles that build the same bytes, or one module registered under two ids, each have a build of their
own. A build that finishes with the output of a done build is the same as that one, and every read answers that one. A
build that finishes or fails changes no version: each asset with a version that names the profile gets one
`profile.built` event, `{profile, id, build}`, or `profile.failed`, `{profile, id, error}`, and one `profile.waiting`
event, `{profile, id, error}`, when a build starts waiting for room on the disk: `id` is the build's row, `build` only
ever its output hash.

## Building a profile

Anyone may ask for a build of a registered profile Spiffa builds, agents too (`spiffa profile build ID [--copy NAME]
[--arg NAME=VALUE]...`, `--copy NAME` being `--arg copy=NAME`; `POST /api/profiles/{id}/builds`): each argument must be
one the command has, and its value match the pattern, or nothing is copied or run. Spiffa snapshots the profile's folder
then, into `SPIFFA_HOME/tmp/build-<id>/src`: every file, gitignored ones too, but the output folder, which the build
writes afresh; each `node_modules`, which is linked to the folder's own rather than copied; and each `.git`, at any
depth, a repository's folder or the file a worktree has in its place, so the build's `git` commands see no repository;
links are copied as links. So Spiffa never writes in the folder, the build is read from its snapshot alone, and an edit
made after the build was asked for never gets into it. A build of the same profile and arguments that is still queued is
joined instead, and runs on this newer snapshot, with this request's source note, unless it has the snapshot of a
request made after this one whose copy was done first: then it keeps that snapshot and note, and this one is dropped.
One that is running is not joined: a new build is queued behind it. So the build answered always has the folder as it
was when it was asked for, or as a later request for it found it. A profile whose folder is gone is a 409, "mygame's
folder is gone: give its folder in the project's spiffa.json", and a disk with no room for the snapshot a 409 that says
so. A server whose `SPIFFA_DERIVE_LANES` leave out `build` refuses every build, taking no snapshot: a 409, "the build
lane is off on this server". The build's source note, for people, is its arguments and, when the folder is in git, its
commit, branch and whether the folder has changes (changes elsewhere in the checkout do not count), which git reads
without a lock.

## The build lane

The build lane (`build` in `SPIFFA_DERIVE_LANES`) runs one build at a time, the oldest first: the command, its
placeholders filled, as an argument list in the snapshot, at `nice 10`, with `SPIFFA_BUILD_PATH` and its own `TMPDIR`
(`build-<id>/tmp`) and no variable of Spiffa's (`SPIFFA_*`); then it stores every file the command wrote in the output
folder, with a gzip twin of each JS, CSS and JSON file, and the manifest; a file the command hard-linked there, maybe
from the user's own files, is copied, never made read-only and moved. An output folder that is a link, or is reached
through one, fails the build before Spiffa removes or stores anything there: a link may lead out of the build's copy. All
of it, the snapshot's line, the command's output and what failed, goes to one log, `build.log`, kept with the build. Of
the command's output it keeps the first MiB and the last MiB, with a line between them, "… N bytes left out …"; it
writes the output as it comes, holding no more than the head and 2 MiB of the rest at any time, so the log of a build
the server went away in the middle of ends with what the command said last. The
profile's timeout bounds the command and the storing together; a build over it is failed, "the build timed out after N
s: see the log", with all it started killed. A command that fails is "the build failed (exit N): see the log"; one that
writes no output folder or no entry module says so. A build the server stops goes back to the queue with its snapshot
(one that finished as it stops is recorded), and so does one that finds no room on the disk, after which the lane waits
5 minutes: such a build is `queued` with `error` saying why, "waiting for room: the disk where Spiffa keeps its files has
under 256 MiB free; Spiffa tries again every 5 minutes", until its next try runs it (a queued build with an `error` is
waiting). A build finds no room when its own write (its log, its scratch, storing its output) the system refuses for
want of space or quota, or when its command says ENOSPC or "no space left on device" while the disk of `SPIFFA_HOME/tmp`
has less than 256 MiB free with the build's output folder and scratch removed. A command that says so with room to spare
(Node's "ENOSPC: System limit for number of file watchers reached") failed on its own, and its build fails as any other.
When a server starts, its lane queues again the build a stopped or killed server left running, keeps the folders of
queued builds and removes the rest. Each such start counts an attempt of the build: one the server went away in the
middle of twice fails, "stopped mid-build twice: the build may take the server down; look at its log, then build
again", with its log, so a build that takes the server down does so at most twice, as a thumbnail does; asked for
again, it is a new build. Before such a build runs again in its folder, the lane stops what its earlier run
left running (a killed server's command dies with it, but not what the command started, such as npm's `sh`, `node` and
`vite`): every process of Spiffa's own user whose environment has exactly that build's `TMPDIR`, with `SIGTERM`, then
`SIGKILL` for one left after 5 seconds, each logged; without `/proc` it logs that it cannot look.

## A version records the exact build

`profile` in a publish is `{"id"}`, the newest done build with the default arguments, `{"id", "args"}`, the newest done
build with those, or `{"id", "build"}`, a build by its output hash or its first 12 hex digits; the version stores
`{"id", "build": "<output hash>"}`, written once and never changed. `{"id": "three"}`, or no profile, is `{}`, Spiffa's
own look. A profile with no done build of the arguments asked for is a 409 that names the state of the newest build of
them: queued or running, "mygame has no done build of copy try-sway; a build of these arguments is running: wait for
it"; failed, "…; the last build of these arguments failed: \<its error>", then "The end of its log:" and its last 20
lines; none, "mygame has no done build of copy try-sway: build it first (spiffa profile build mygame --copy try-sway)";
and on a server whose build lane is off, "…; the build lane is off on this server". `spiffa publish --profile ID[:BUILD]
[--copy NAME] [--arg NAME=VALUE]…` sends `{"id", "build"}` with `:BUILD`, else `{"id", "args"}`; refused for want of a
done build, it waits for the build of those arguments that is queued or running, else asks for one (`POST
/api/profiles/{id}/builds`), never a second behind one running (it reads the builds right before it asks), prints "Build
1a2b3c4d of mygame (copy try-sway) is queued behind 1 build: waiting for it", reads the build's state every half second,
then publishes with that build once it is done; a build that failed is printed as the server's refusal, with the end of
its log, and nothing is published. Every 30 seconds it prints how the build stands: queued (behind the builds the lane
runs before it, `ahead`), waiting for disk room (queued with an `error`), or running for how long (since `started`);
after 45 minutes it stops, with "the build is still running for 2700 s: spiffa publish again once it is done (spiffa
profile builds mygame)". `spiffa profile builds ID` lists a profile's builds, the newest first, each with its state in
those words, done or failed. On a server whose build lane is off it prints the refusal at once, as it prints any other
refusal, such as a slug taken, without asking for a build.

