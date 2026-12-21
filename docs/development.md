# Development: layout and build

This page is for the people and agents who build, test or change Spiffa: the repository's layout, how to build and
check it, and how dev and test runs keep off the installed server. The overview is in the [README](../README.md); with
the other reference pages, such as [commands](commands.md), [install](install.md), [data](data.md),
[HTTP API](http-api.md) and [MCP tools](mcp.md), it describes Spiffa in full.

Words: as in [What Spiffa is](guide/what-is-spiffa.md#the-words).

## Layout
| Folder | What |
|---|---|
| `main.go`, `internal/` | The `spiffa` binary: `cli` the commands, `install` what `spiffa install` writes and `spiffa uninstall` removes, `client` the calls to the server, `server` the HTTP server and the app files (manifest, service worker, icons), `mcp` the MCP server for agents, `service` every action and its rules, `store` the SQLite database, `cloudflared` the pinned cloudflared and its download, `hub` the events passed on live, `files` the file store, `git` the git commands, `profile` the build commands and outputs of render profiles, `api` the JSON the server answers, `config` home, port and allowed folders, `gittest` the tests' git fixtures, `smoketest` the test of a built binary |
| `page/` | The review page: React on HeroUI v3 and Tailwind CSS v4, bundled by esbuild. [`page/docs/ui-spec.md`](../page/docs/ui-spec.md) is its UI spec |
| `web/` | What the binary embeds: `web/dist/` is the page build `make page` copies in (not in git), `web/placeholder.html` the page served when there is none |
| `skills/` | The agents' skill, [`spiffa/SKILL.md`](../skills/spiffa/SKILL.md) and its `references/`, embedded in the binary (`skills/embed.go`); `spiffa serve` brings its copy in `SPIFFA_HOME/skills/spiffa` up to date |
| `derive/` | The thumbnail tools: Node.js scripts that make thumbnails, previews and the like, embedded in the binary (`derive/tools.go`), which unpacks them where it runs outside a checkout; `derive/testfixtures/` makes the tests' files and is not embedded |
| `docs/` | The reference pages: [`install.md`](install.md) (what install writes, uninstall), [`desktop-app.md`](desktop-app.md) (using the desktop app), [`desktop-app-build.md`](desktop-app-build.md) (how it works inside, building and trying it), [`operations.md`](operations.md) (running the installed Spiffa on the local machine: start, stop, logs, pairing a device for remote access, updating, checks), [`projects.md`](projects.md) (projects and `spiffa.json`), [`data.md`](data.md) (where data lives, the machine settings, thumbnails and previews, garbage collection), [`commands.md`](commands.md) (the `spiffa` command), [`mcp.md`](mcp.md) (the MCP tools), [`http-api.md`](http-api.md) (the HTTP API), [`profiles.md`](profiles.md) (registering and building render profiles), [`scene-styles.md`](scene-styles.md) (scenes: the draw list and scene styles) and this page; `guide/` the pages to start with, [`what-is-spiffa.md`](guide/what-is-spiffa.md) (the words) and [`first-steps.md`](guide/first-steps.md); `img/` the [README](../README.md)'s screenshots and logos |
| `tools/` | `third-party.mjs`, which writes `THIRD_PARTY.md`, the dependencies' licences; `release/`, the steps of a release ([Releases](#releases)); `cloudflared/`, which checks the pinned cloudflared; `test-windows.sh`, which runs the Go tests natively on Windows from WSL |
| `app/` | The [desktop app](desktop-app.md), a thin client for Windows and macOS: `app/core` its rules, tested on any system, `app/src-tauri` the window and tray, `app/ui` the page it shows while Spiffa does not answer; [*Building the desktop app*](desktop-app-build.md) |
| `.github/` | `workflows/release.yml`, the one workflow, which the maintainer starts by hand ([Releases](#releases)) |

## Build
Needs Go 1.27 (the module selects the toolchain), Node.js 20.9 or later and git. Once: `cd page && npm ci`, `make derive`
for the thumbnail tools (`make check` runs it too), and
`cd derive && npx playwright-core install --only-shell chromium` for the headless shell that thumbnails, captures and
the smoke tests use (`spiffa setup` of a binary in `dist/` installs both too) unless `SPIFFA_CHROMIUM` names another.
```
make            # the page, the checks, then this machine's binary (make release)
make page       # npm run build in page/, copied into web/dist/
make derive     # npm ci in derive/, the pinned thumbnail tools, when its lockfile changed
make check      # the leak scan, vet-cross, the page and its unit tests, the thumbnail tools, gofmt, go vet, go test -race
make leaks      # the leak scan alone: home paths, private addresses, tunnel hosts, tokens, emails, plan ids, the
                # words of one kind of project that generic scenes must not take up and, from SPIFFA_LEAK_NAMES,
                # private names
make vet-cross  # go vet of the code and its tests for windows/amd64, darwin/arm64 and linux/arm64
make release    # the page, then the binary of this machine, dist/spiffa-<os>-<arch>[.exe], such as
                # dist/spiffa-linux-amd64 (the Makefile's VERSION unless given); on Linux it restarts spiffa.service
                # when spiffa install's unit runs that file (see docs/install.md)
make binary     # that binary alone, renamed over the old one only once the build succeeds
make dist       # the binaries that the installers for macOS and Windows carry, with the page make page built:
                # dist/spiffa-darwin-amd64, dist/spiffa-darwin-arm64 and dist/spiffa-windows-amd64.exe
make release-check    # rehearses a release here: see Releases
make cloudflared-pin  # before a release: is the cloudflared Spiffa downloads what GitHub says, and is a newer one out
                # (asks GitHub; DOWNLOAD=1 also downloads and checks its files)
```
The tests run real git repositories and real `spiffa` processes. The Go tests listen on ports the OS gives
(`127.0.0.1:0`, read back; a CLI test starts its `spiffa` on such a port), so two `make check` runs can run at once;
the smoke tests in `page/tests` keep to their fixed ports 7741-7753, which no Go test uses
([`docs/operations.md`, Checks](operations.md#checks)).

The Go tests run node, git, ffmpeg and ffprobe: those on the `PATH`, or the ones `SPIFFA_NODE`, `SPIFFA_FFMPEG` and
`SPIFFA_FFPROBE` name. A test whose tool is missing is skipped; `make check` sets `SPIFFA_REQUIRE_TOOLS=1`, which fails
it instead. Their test files and the smoke tests' are made once per run by the scripts in `derive/testfixtures/`:
`fixtures.mjs` the models and pictures, `media-fixtures.mjs` the video and sound.

`make vet-cross` is what keeps the code and its tests compiling on the systems `make check` does not run on. No release
builds linux/arm64, so it is the one check of the build from source there. A test that can run only on a POSIX system,
such as one that fakes a program with a shell script, calls `testenv.SkipOnWindows` with the reason.

### The smoke test of a built binary
`internal/smoketest` tries the built program as someone does who just got it: a copy of it outside the checkout, with a
home that has nothing in it and free ports. It starts Spiffa, opens the page, publishes a picture from a git repository,
asks for its threads, stops, and looks that nothing runs on. It is behind the build tag `smoke`, as it needs the program:
```
make page binary dist
SPIFFA_SMOKE_BIN=dist/spiffa-linux-amd64 go test -tags smoke ./internal/smoketest -v
SPIFFA_SMOKE_BIN=dist/spiffa-windows-amd64.exe tools/test-windows.sh -tags smoke ./internal/smoketest -v   # from WSL
```
`SPIFFA_SMOKE_SETUP=1` adds `spiffa setup`, which downloads the tools' packages and, when Playwright's cache has none, the
headless Chromium; the picture's thumbnail must then come. `SPIFFA_SMOKE_SERVICE=1` adds `spiffa install` and
`spiffa uninstall` for the user who runs it, with the standard home and port: it is for a machine that is thrown away
afterwards, and refuses to run without `CI=true`.

### Tests on Windows and macOS
On macOS and on Windows itself the Go tests run as `go test -timeout 40m ./...`, on Linux with `-race` too; with
`SPIFFA_REQUIRE_TOOLS=1` where node, git, ffmpeg, ffprobe and the headless shell are installed. They need the packages
of `page/` and `derive/` (`npm ci` in each) and the page in `web/dist/`.

From WSL, `tools/test-windows.sh [go test args ...]` runs them natively on the Windows beside it, in a copy of the
checkout that it removes again: `tools/test-windows.sh ./internal/proc -run Tree -v`. `--keep DIR` keeps the copy in DIR
for a quick next run, and `--print` only shows what it would do. Windows needs Git, and these in
`%USERPROFILE%\.cache\spiffa-wintools`, each the official archive unpacked, with no installer, no administrator and no
change to the `PATH`: Go in `go\`, Node.js in `node\` and ffmpeg in `ffmpeg\`. The script's caches are there too, so
removing that folder removes all of it. It refuses to run without a `SPIFFA_HOME` and a `SPIFFA_PORT` of the run's own.

The tests touch nothing of the Windows user's. Their profile, app data and temp folders are in the copy; `spiffa install`
and the Spiffa app are tested on stand-ins for the registry, Task Scheduler and the app; and the two tests that ask
Windows itself use a registry key and a task named `Spiffa test <number>`, which they remove. Links to folders are
junctions, which need no rights; a test that needs a symbolic link to a file is skipped where Windows does not let the
user make one (`testenv.Symlink`).
A Mac's folder for temporary files is behind a link, so a test that compares a path with what a program answers takes its
folder from `testenv.TempDir`. To see on Linux what a Mac would, run the tests with `TMPDIR` behind a link.

A test waits for what happens, not for a time, as a runner with three busy processors takes many times as long as your
machine: `derivetest.Eventually` in Go, and playwright's waits in the smoke tests, have a limit that only ends a hang.
A test listens on `127.0.0.1` alone there, as Windows' firewall asks the user about a program that listens on another
address and keeps a rule for it.

## Dev and test runs keep off the installed server
A `spiffa` built for a try, of a newer `VERSION` than the binary `spiffa install`'s unit runs, that runs with the
default `SPIFFA_HOME` and `SPIFFA_PORT` replaces the unit's server on its first command and migrates the reviews, which
the installed one then cannot open any more; an older one works against the installed server. So dev and test runs set `SPIFFA_HOME` and `SPIFFA_PORT` to
their own values, as the tests do, for example
`SPIFFA_HOME=/tmp/spiffa-dev SPIFFA_PORT=7631 dist/spiffa-linux-amd64 open`; such a run never touches the installed server
or systemd. Remote access is off in a new home. A run that turns it on takes an address and a tunnel of its own with
`SPIFFA_REMOTE_LISTEN=127.0.0.1:7632` and `SPIFFA_TUNNEL_METRICS=http://127.0.0.1:20342`.

## Keeping the agent clients right
What Spiffa knows of each agent client is one table, `Clients` in `internal/agents/agents.go`: how to find it, its files on
each system, its add command, its hook, its time limits, and the pages each fact comes from. The clients change without a
word to Spiffa: they get a new name, move a file, drop a flag. So go through the table before each release, and when
someone reports a client that does not connect.

1. **See which pages moved.** A page that leads elsewhere or is gone is the first sign of a client that changed:
   ```
   grep -o 'https://[^"]*' internal/agents/agents.go | sort -u |
     xargs -I{} curl -sL -o /dev/null -w '%{http_code} {} -> %{url_effective}\n' {}
   ```
   Windsurf's own pages lead to Devin Desktop's, which is right. Read the page of each client, moved or not, against its
   row: the file on each system, the shape of the entry, the skill folder, the hook.
2. **Ask the clients themselves**, in their newest versions. Where a client and its docs differ, the client is right: an
   opencode of version 1 knows no `--global`, which its docs give. Put the ones npm has into a scratch folder, and name the
   folders of all the programs and of `node`:
   ```
   mkdir /tmp/clients && cd /tmp/clients && npm init -y && npm install --ignore-scripts opencode-ai @google/gemini-cli @github/copilot
   ```
   `SPIFFA_REAL_CLIENTS=/tmp/clients/node_modules/.bin:<folder of claude>:<folder of codex>:<folder of node> go test
   ./internal/install -run TestRealClients -v` connects each in a home of the test's, reads it back with the client's own
   list command, connects again, and takes it back. It skips a client that is not there, so look at what it skipped.
   Without its install script opencode's program is `node_modules/opencode-linux-x64/bin/opencode`: name that folder first.
3. **Codex's configs.** `codexStarts` in `internal/install/connect_test.go` is what Codex starts with, and the same test asks
   Codex again. Our TOML library takes more than Codex does, so it is no judge of that.
4. **The stand-ins.** The other tests run `fakeClaude`, `fakeGemini` and `fakeCopilot`. When a client writes its entry
   otherwise now, change its stand-in too, or the tests go on proving the old one.
5. **Write the page**: `go test ./internal/install -run TestAgentsDocIsTheTable -update` writes the per-client parts of
   [`agents.md`](agents.md).

What to keep to:
- **No test reaches the Spiffa of your machine.** The fixture of `internal/install` has a port of its own (`testPort`), and
  fails a test whose entries or hooks start `spiffa` without a port, or name the default one.
- **`Tried`** is for a client that someone connected and worked through a review with, not for one that lists the entry.
  The page tells its readers which is which.
- **A new variable that moves a client's files** goes into the path as `${NAME:-default}`. The tests then keep it away from
  your own files by themselves (`PathEnv`), and `spiffa uninstall` finds the file again without it (`MovedTo`).
- **A changed add command or entry** reaches the people who update by itself: install replaces the entry it recorded. A
  changed `Config` path does not take the old entry along, and neither does a changed ID.
- **Cursor, Devin Desktop, Windsurf, Zed, Cline and Goose** have no command that a test can ask: their docs, and people who
  tell, are all there is.

## Releases
A release holds the Windows installer `Spiffa_<version>_x64-setup.exe`, with the `spiffa` command in it, and
`SHA256SUMS`. The workflow's `macos` input adds the signed macOS `Spiffa_<version>_universal.dmg`, which needs Apple's
secrets; until a release has it, macOS and Linux build Spiffa from source. Those six `APPLE_*` secrets are environment
secrets of the environment `release` (Settings → Environments → release → Environment secrets), which only the
`app-macos` job names: it waits for the owner's approval, and runs from main only. The API key among them is an App Store
Connect key with the lowest role that can notarise, Developer; revoke it and the certificate on any doubt. Its version is the Makefile's `VERSION`, and
its notes are that version's section of `CHANGELOG.md`.

[`.github/workflows/release.yml`](../.github/workflows/release.yml) makes it. Nothing starts it but the maintainer, by
hand, from main: no push, no pull request and no schedule. Nobody pushes a tag either: GitHub makes `v<version>` when
the maintainer publishes. Each of its steps is a make target or a command of `tools/release`
(`go run ./tools/release help`), so most of it runs on one machine too.

The skill [`.agents/skills/spiffa-release`](../.agents/skills/spiffa-release/SKILL.md) takes an agent through it;
[download.md](download.md) is the page people install from. Before the maintainer starts it:
1. **The agent clients**: go through [*Keeping the agent clients right*](#keeping-the-agent-clients-right).
2. **cloudflared**: Spiffa downloads one version of Cloudflare's `cloudflared`, which `internal/cloudflared/pin.go`
   names with the hash of each of its files. `make cloudflared-pin` asks GitHub whether the pin is what that release
   says, and whether a newer one is out. It fails when the pin is wrong, or when Cloudflare no longer supports that
   release, which it does for one year. To move the pin, write the new release's files there, run
   `make cloudflared-pin DOWNLOAD=1`, which downloads and checks each one, and turn remote access on once with it.
3. **What the docs say of downloads**: the [README](../README.md#install), [`install.md`](install.md#build-the-program),
   [`desktop-app.md`](desktop-app.md#install) and [`download.md`](download.md) say that releases hold the Windows
   installer and that macOS builds from source. Change them in the release commit of the first release with `macos`,
   once someone has installed the `.dmg` of a draft, and say there whether Spiffa has run on a real Mac.
4. **The version**: set `VERSION` in the Makefile, and rename `## Unreleased` in `CHANGELOG.md` to `## <version>`.
   `make notes` prints what the release will say.
5. **A release whose server migrates the database**: from macOS 26.4 on, launchd ends a server 60 s after it asks it to
   stop, whatever the LaunchAgent's `ExitTimeOut` says, so the 10 minutes that [`install.md`](install.md) names do not
   hold there. Time the migration on a big home, and if it can take longer, say so in the release's notes.
6. **The checks**: `make check`, then `make release-check`, which asks the Makefile and `CHANGELOG.md` whether `VERSION`
   can be released, runs the tests of `tools/release`, builds what the installers carry and looks into it: the right
   system, the page and the thumbnail tools.

The workflow then asks GitHub the rest (that it runs from main, and that the version has no tag and no release yet),
builds the page and the installers' binaries, and tests them: `make check` on Linux, the Go tests on macOS and on
Windows, and on each [the smoke test of the built program](#the-smoke-test-of-a-built-binary) with `SPIFFA_SMOKE_SETUP`
and `SPIFFA_SMOKE_SERVICE`. A test that fails stops no other, so one run shows all that is wrong on a system; what the
tests said is in the run's `logs-…` artifacts for 7 days.
Once the tests pass it builds the installer, and with `macos` the `.dmg`, with `app/tools/bundle.sh`, tries each with
`app/tools/smoke.sh` ([desktop-app-build.md](desktop-app-build.md#release-inputs)), then writes `SHA256SUMS`, checks the files with
`tools/release verify` and puts them into the one draft release of the version, at this commit. With **draft** off it
then publishes the draft, and GitHub makes the tag.

## The website
The website is made from this repository's own Markdown: the README is its landing, and the pages `site/nav.json` names
are its menu. It is static, built by Astro Starlight, and published to GitHub Pages at the address `tools/about.mjs` names (`HOMEPAGE`), from the `gh-pages` branch of a
repository of its own (`SITE_REPOSITORY`).

| Where | What |
|---|---|
| `site/` | The site: `sync.mjs` makes its pages from the repo, `nav.json` the menu and what the landing shows of the README, `steps.json` the words of the demo clips' steps, `lib/` and `src/` the rest of the build, `check.mjs`, `preview.mjs`, `publish.mjs` and `status.mjs` what the make targets below run, `tests/` its tests |
| `tools/screenshots/` | The pictures and clips of Spiffa: `story.mjs` the made-up `lantern` project they show, `shoot.mjs` the stills in `docs/img/`, `reel.mjs` filming a page frame by frame, `film.mjs` the demo clips |
| `gh-pages` | The published site, in the site's repository, and the only place in git that holds the demo clips |

The commands, in the checkout:
- `make site-deps`: installs the site's pinned tools in `site/` (`npm ci`). The site needs Node.js 22.23.4 or later, for
  `site/` only.
- `make site`: the pages from the repo's Markdown, then the build into `site/dist`, with a manifest of what it was made
  from. A link to nothing, a page in no menu or a clip without its steps' words stops it, naming the file.
- `make site-check`: builds the site, then finds what the build does not: an address without the site's base, a leak,
  a placeholder GitHub would hide, a stray copy of the site's address, the demo clips' sizes and lengths.
- `make site-preview`: serves `site/dist` at `http://127.0.0.1:4321/` until Ctrl-C.
- `make site-shots`: pictures of the main pages at 1440 and 390 px in both themes, in `site/.preview`, and what is wrong
  with them (overflow, console errors, pictures that do not load, pale links). It needs `make derive`.
- `make site-status [LIVE=1]`: whether the published site, its clips and the stills are what HEAD would make.
- `make site-publish [PUBLISH=id]`: after `site-check`, commits the site to `gh-pages` here, on top of what the site's repository has; with `PUBLISH`, that
  commit's id, it pushes it there, once main is on origin.
- `node tools/screenshots/film.mjs`: films the demo clips into `site/public/media/` with `clips.json`, each on a
  desktop's and a phone's screen in both themes, from a Spiffa of its own on its own ports. `--draft DIR` makes a quick
  look. `node tools/screenshots/shoot.mjs` takes the stills again; it writes only pictures that changed.

The rules: the clips are kept in `gh-pages` alone, never in main; what `sync.mjs` writes is never edited by hand (it is
gitignored); the site's address is in `tools/about.mjs` only; the words of a clip's steps are in `site/steps.json` only,
so they change without filming, and a film keeps only when each step starts. A change to `page/src` or
`tools/screenshots` makes the clips and stills stale until they are filmed or taken again.
