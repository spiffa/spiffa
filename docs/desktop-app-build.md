# Building the desktop app

How the [desktop app](desktop-app.md) (`app/`) is built, tested and tried, and how it works inside, for people and agents
who change it. It is built and tested on a Windows PC with WSL; the macOS one on a Mac.

## How it is made

- `app/core` (`spiffa-app-core`) holds every rule that needs no window, each system's as a function that takes the system,
  so any system tests those of all three: the watch, which decides what the window shows and when Spiffa is started
  (`watch.rs`), what starts it (`launch.rs`, and `wsl.rs` for one in WSL), setting it up (`setup.rs`), the links
  (`links.rs`), the count (`badge.rs`) and which pages the window shows itself (`window.rs`).
- `app/src-tauri` is the window, the tray and what asks the system: `main.rs`, `launch.rs`, `setup.rs`, `wsl.rs` for Windows
  alone and `macos.rs` and `cli_path.rs` for macOS alone.
- `app/ui` is the bundled page, shown until Spiffa answers. It has no way to call the app: the app has no IPC, so
  `src-tauri/capabilities` does not exist, and the page's buttons send the window to `start` or `setup` beside the page, which
  the app takes for what it is. The page asks Spiffa for nothing, and the app's CSP lets it load its own files alone.
- `app/ui-src` is what that page is drawn from, in the review page's own components, theme, fonts and logo.
  `node app/tools/ui.mjs` in the top folder (after `npm ci` in `page`) draws `index.html` and `page.css` and copies the fonts
  and the logo into `app/ui`; they are committed, as Windows' build has no Node. `fallback.js`, which shows the state that the
  app asks for, and `theme.js`, which follows the system's light or dark, are written by hand.

The app asks `spiffa start --app` which Spiffa is its own and where it answers
([*The app's start*](commands.md#the-apps-start)), as it is launched and whenever Spiffa is gone, and goes by that answer
alone. It polls `GET /api/health` there every 30 s while Spiffa is up and every 2 s while it starts; two polls in a row
without an answer count as gone. `BOOT_WAIT` (`watch.rs`), after which the window says that Spiffa isn't answering, is 90 s
until a log-on with WSL stopped is timed; it is then at least 3 times WSL's boot-to-listening time, never under 90 s.

On Windows the task `Spiffa WSL` is looked for in Windows' list of its tasks, by its name, which no language changes, and by
the name alone when Windows gives no list. Where neither tells, the app asks the `spiffa` command on Windows itself, and takes
its "not set up" for no answer: the window says that Windows does not tell, and offers to set Spiffa up on Windows only as
the second choice (`task_there` and `unsure` in `app/core/src/launch.rs`). With the task, the app runs it for the owner when nothing answers on the port expected
there (`expected_address` in `app/core/src/launch.rs`: `SPIFFA_PORT`, else 7531), and then asks `spiffa start --app` in the
distribution that the task starts; where that command cannot be asked, it goes to the expected port. By itself it asks first
whether that distribution runs (`wsl.exe --list --running`), which starts nothing, and takes a Spiffa in one that does not
for stopped (`app/core/src/wsl.rs`).

**Update the `spiffa` command before the app.** A command from before `start --app` (0.2.4 and earlier) tells the app
nothing: the app then goes to the expected port, also when that Spiffa has another, and cannot tell a Spiffa that was stopped
from one that crashed, as that `spiffa stop` leaves no note of it. So where Spiffa runs in WSL, update it there first
([*Update*](install.md#update)), then run the app's new installer. The installers that carry the command update both.

## Building and checking

- **Toolchains.** WSL: rustup in `~/.cargo` (stable, 1.100.1, with `rustfmt` and `clippy`), which builds and tests only
  the core crate `app/core` (`spiffa-app-core`); WSL never builds `src-tauri`, which would need webkit2gtk. Windows:
  rustup in `%USERPROFILE%\.cargo` (stable MSVC, 1.100.1, with `clippy`) and VS 2022 Build Tools (MSVC 14.44, SDK
  10.0.26100), plus the Tauri CLI as the crate `tauri-cli`, at the version `[workspace.metadata.tauri-cli]` in
  `app/Cargo.toml` pins (`cargo install tauri-cli --version <pin> --locked`, `%USERPROFILE%\.cargo\bin\cargo-tauri.exe`),
  run as `cargo tauri`. Windows has no Node, and the build needs none.
- **The core crate, in WSL.** In `app/`: `cargo fmt --all --check`, `cargo test --locked -p spiffa-app-core`,
  `cargo clippy --locked -p spiffa-app-core -- -D warnings`.
- **The whole app, on Windows:** `tools/win-build.sh check` (the workspace's tests
  and clippy) or `… build` (also the NSIS installer, without the `spiffa` command), from `app/` of any worktree. `cargo.exe` cannot build reliably from
  a `\\wsl$` path, so the script copies `app/` (without `target/`, `node_modules/` and
  `src-tauri/gen/`) to `%USERPROFILE%\.cache\spiffa-app-build\<branch>\app` and builds there into the one target
  `%USERPROFILE%\.cache\spiffa-app-build\target`. It stops when that drive has under 20 GB free, and when
  `src-tauri/capabilities` exists (the app has no IPC). `build` also stops, before the tests, when `cargo tauri
  --version` is not the pin, and gives the Makefile's `VERSION` (`make version`) to `cargo tauri build --config`, the
  app's one version: its crates say `0.0.0`. `build` prints
  `…/spiffa-app-build/target/release/spiffa-app.exe` (the WSL path) and
  `…/target/release/bundle/nsis/Spiffa_<version>_x64-setup.exe`. A running `spiffa-app.exe` from that target locks the
  file: quit it (its tray's **Quit**) before a build.
- **A try of the app, on Windows:** `tools/win-build.sh try --cli DIR`, with the Windows `spiffa.exe` in DIR (`make binary
  HOST=windows-amd64` in the top folder, copied under that name) and `SPIFFA_PORT` set to a port that is free. It builds the
  app as "Spiffa Dev" (`tauri.dev.conf.json`, below), runs it beside an installed one, with a home of its own, and checks by
  its log that it makes no Spiffa where there is none, starts one, shows its page, takes a link from a second launch, leaves
  Spiffa running as it ends, and leaves a stopped one until its window is opened. It installs and registers nothing, and
  removes what it made but the build, in `%USERPROFILE%\.cache\spiffa-app-build\target-dev`. It takes 2 minutes, and the
  app's window shows for some seconds of them.
- **An installer with the `spiffa` command:** `tools/win-build.sh build --with-cli DIR`, with the Windows `spiffa.exe` in DIR.
  It adds `tauri.with-cli.conf.json`: the command in `cli\`, put into `src-tauri/cli` by `tools/stage-cli.sh`, and the licence
  files. A build without it carries no command, and takes the one of an earlier installer away.
- **The `spiffa` command in the macOS app** is Tauri's external binary `spiffa`, by `tauri.macos-cli.conf.json`, beside the
  app's own program `spiffa-app` in `Contents/MacOS`. `app/core/src/cli_path.rs` has when the first start sets Spiffa up and
  which `/usr/local/bin/spiffa` it may replace, `app/src-tauri/src/cli_path.rs` does it.
- **The installer's hooks** (`src-tauri/windows/hooks.nsh`) close the app, stop Spiffa, put the command in place, set Spiffa
  up, and take that back as they uninstall. Tauri's template offers to uninstall another version before it installs, and
  runs its uninstaller as for good. `windows/English.nsh`, the installer's words in Tauri's `customLanguageFiles`, has it offer
  to install over that version, and tells an uninstaller that it runs all the same, by a variable, that it is for an update:
  that one stops Spiffa with `spiffa stop --keep-tunnel` and uninstalls nothing of it.
  `SPIFFA_PORT=… tools/hooks-test.sh OLD NEW`, two folders with a `spiffa.exe` of two
  versions each, runs them for real with nothing installed: in folders and registry keys of its own, without `spiffa
  install` and `uninstall`, and with an agent's `spiffa mcp` running meanwhile. Then it runs the installer script that the last
  `win-build.sh build --with-cli` wrote, with the test's names and no app, and clicks through its window
  (`tools/click-through.ps1`) on a desktop of its own, where nobody sees it. Windows lets nothing replace or remove a
  program that runs, but lets it be renamed: `cli\spiffa.exe` in use becomes `cli\spiffa-<n>.old`, which the next install, the
  app's next start or, after an uninstall, the user's next log-on removes.
- **The bundled page:** `node --test tools/app-page.test.mjs` in the top folder runs its script on its elements, and checks
  that `app/ui` is as `app/ui-src` draws it.
- **The bundles** are told apart by Tauri's config files in `app/src-tauri`: `tauri.conf.json` has what every system shares,
  and Tauri merges into it `tauri.windows.conf.json` (the NSIS installer, per user) on Windows and `tauri.macos.conf.json`
  (the app and its `.dmg`, for macOS 13 and later) on macOS. `Info.plist` lets WebKit load Spiffa's page, which is http on
  `127.0.0.1` (`NSAllowsLocalNetworking`): macOS allows http to every IP address with it, to names that end in `.local` and
  to names without a dot, and to no other name. The window itself shows no address but Spiffa's (`window.rs`). `tauri.dev.conf.json`, given with `--config`, makes a build for a try another app to
  the system, "Spiffa Dev", so that it runs beside the installed one and has a log and data of its own.
  `app/core/tests/bundle.rs` checks these files.
- **The icons** are drawn from `app/assets/icon.svg` with `npm run icons` in `app/` (`npm ci` first), and committed.
- **macOS code from another system:** `cargo clippy --workspace --target aarch64-apple-darwin -- -D warnings` type-checks and lints
  it, after `rustup target add aarch64-apple-darwin`, with `CC_aarch64_apple_darwin` and `AR_aarch64_apple_darwin` naming
  programs that only make an empty file where one is asked for, as nothing is linked. Building and running it needs a Mac.
- **NSIS:** the first bundle downloads Tauri's NSIS tools (`nsis-3.13.zip` and `nsis_tauri_utils.dll`, from Tauri's
  GitHub releases) into `%LOCALAPPDATA%\tauri\` by itself; later bundles reuse them.
- **The lock:** `app/Cargo.lock` is the record of what was tested. After a `Cargo.toml` change, update it in WSL with
  `cargo update --workspace` in `app/` only, never `cargo update` alone, which would move `tauri` past the CLI's 2.12.
  Windows builds use `--locked` on the copy.
- **WebGPU in the window:** WebView2 gives the page WebGPU with no flag, so the app's `WEBGPU` is `false` and the
  window keeps wry's own arguments ([measurements](notes/measurements.md#the-desktop-app)).
- **A devtools port for checks, on Windows:** `SPIFFA_APP_DEVTOOLS_PORT=<port>` (passed from WSL with
  `WSLENV=SPIFFA_PORT:SPIFFA_APP_DEVTOOLS_PORT`) starts WebView2 with `--remote-debugging-port=<port>` after wry's defaults,
  in its own data folder `%LOCALAPPDATA%\com.timokorkalainen.spiffa\webview` (WebView2 wants one per set of arguments). Its
  port listens on Windows' `127.0.0.1`; drive it from WSL through a relay that forwards a WSL port to it, with CDP
  clients on that port.

## Release inputs

The release workflow builds and checks the app with two scripts, which run on its own runners, and takes the version from
`SPIFFA_VERSION` and the Tauri CLI pin from `app/Cargo.toml`:
- `app/tools/bundle.sh windows --with-cli DIR`, with `spiffa.exe` in DIR, makes `Spiffa_<version>_x64-setup.exe`, unsigned.
- `app/tools/bundle.sh macos --with-cli DIR`, with `spiffa-darwin-amd64` and `spiffa-darwin-arm64` in DIR, makes
  `Spiffa_<version>_universal.dmg` for both kinds of Mac. Tauri signs the app and the command in it and has Apple notarise
  them; the script has the `.dmg` notarised as well. `--check-inputs` only tells which inputs are missing, and `--unsigned`
  signs ad hoc, for a try on a Mac of your own.
- `app/tools/smoke.sh windows SETUP.EXE` and `macos DMG` install the app on the runner and go through it: the first start,
  links, a second launch, an update, a stopped Spiffa, and taking it off again. It runs nowhere else.

Each bundle command checks that the command in DIR is of that version, runs the tests and clippy, and ends with
`artefact: <path>`. The Windows one runs on any Windows in Git's bash. Nobody has run the macOS ones yet.

The macOS bundle needs these as the workflow's secrets. The certificate and the key come from an Apple Developer account:

| Name | What it is | Where it comes from |
|---|---|---|
| `APPLE_CERTIFICATE` | the *Developer ID Application* certificate with its private key, a `.p12` file in base64 | Certificates, Identifiers & Profiles; exported from Keychain Access; `base64 -i certificate.p12` |
| `APPLE_CERTIFICATE_PASSWORD` | the password of that file | given as it was exported |
| `APPLE_SIGNING_IDENTITY` | the certificate's name, `Developer ID Application: <name> (<team id>)` | `security find-identity -v -p codesigning` |
| `APPLE_API_ISSUER` | the issuer id of the App Store Connect API keys | App Store Connect, Users and Access, Integrations |
| `APPLE_API_KEY` | the key's id | the same page |
| `APPLE_API_PRIVATE_KEY` | the key, its `.p8` file in base64 | downloaded once as the key is made; `base64 -i AuthKey_<id>.p8` |

What is tested where:

| What | Where |
|---|---|
| The rules of every system, the configs, the icons | any system: `cargo test -p spiffa-app-core` |
| `spiffa start --app`, `stop`, which links the app gets | any system: the Go tests |
| The Windows app: its start, page, links, a second launch, a stopped Spiffa | Windows: `win-build.sh try` |
| The installer's hooks: an update and an uninstall under a running agent, Spiffa in WSL; an update by the installer's window | Windows: `hooks-test.sh` |
| The installer itself, the `Run` value, links that start the app | the release workflow: `smoke.sh windows` |
| The macOS app | type-checked and linted on any system; run by the release workflow alone: `smoke.sh macos` |
| The macOS password prompt, the Finder showing a download, full screen, what System Settings say | nobody yet: it takes a person at a Mac |
