# Install, uninstall and the desktop app

How to install Spiffa on your system, update it and take it off again; then, for agents and scripts and for anyone who
wants to know, exactly what `spiffa install` writes, and the links that `spiffa open` hands to the
[desktop app](desktop-app.md). What Spiffa is, is in the [README](../README.md).

Spiffa is one program, `spiffa`. It is the command, and it is the server behind the page at `http://127.0.0.1:7531`, which
only the machine it runs on reaches. Your reviews are in one folder, `~/.spiffa` (`%USERPROFILE%\.spiffa` on Windows).

## Build the program

On Windows, the installer from the [latest release](https://github.com/spiffa/spiffa/releases/latest) does all of this for you
([download.md](download.md)). On Linux, in WSL and on macOS you build `spiffa` from source for now. You need git, make,
Go 1.27 (one from 1.21 on fetches it by itself) and Node.js 20.9 or later with npm.
```
git clone https://github.com/spiffa/spiffa.git && cd spiffa
(cd page && npm ci)
make release
```
That builds the page, then the program for this machine: `dist/spiffa-linux-amd64` with an Intel or AMD processor, also in
WSL, `dist/spiffa-linux-arm64` with an ARM one, `dist/spiffa-darwin-arm64` on a Mac with Apple silicon, and
`dist/spiffa-darwin-amd64` on an Intel Mac. For Windows without WSL, `make page dist` builds `dist/spiffa-windows-amd64.exe`
(and the two for macOS) on any of them. The program needs nothing of the checkout, but the link that install makes leads
to it, so leave the file where it is, or first copy it to a folder of its own.

## Linux

1. Run the program you built: `dist/spiffa-linux-<processor> install`.
2. If it says that `~/.local/bin` is not on your `PATH`, add it, so that you and your agents find `spiffa`.
3. Open `http://127.0.0.1:7531`, or run `spiffa doctor` to see what works.

Spiffa then runs as a service of yours (a systemd user unit), starts when you log in and ends when you log out.
`loginctl enable-linger` has it start with the machine and run on. Where there is no systemd, as in many containers,
install says so, and Spiffa starts when a command needs it.

## Windows, in WSL 2

Spiffa runs in your Linux distribution, and you open it in Windows' browser at the same address.

1. The distribution needs systemd, which new ones have. `systemctl --user show-environment` tells; if it fails, add
   `[boot]` and `systemd=true` to `/etc/wsl.conf` and run `wsl --shutdown` in Windows.
2. In the distribution run `dist/spiffa-linux-<processor> install --wslconfig`.
3. Run `loginctl enable-linger` once.
4. When nothing else runs in WSL, run `wsl --shutdown` in Windows, then open WSL again: `--wslconfig`'s settings, which
   keep WSL up while you do not use it, hold from then on.

Windows now starts WSL when you log on, without a window, and Spiffa starts with it. `--no-windows` leaves that out. The
optional [desktop app](#desktop-app) is a window and a tray icon for it.

## Windows, without WSL

1. Copy `spiffa-windows-amd64.exe` to a folder it can stay in, such as `%LOCALAPPDATA%\Programs\Spiffa`, and name it
   `spiffa.exe`: install leaves the program where it is.
2. In a terminal in that folder run `.\spiffa.exe install`. No administrator is needed.
3. Open a new terminal window, where `spiffa` is found by its name, and `http://127.0.0.1:7531`.

Spiffa then starts when you log on, by a task of yours in Task Scheduler named `Spiffa`; a console window shows for a
moment. To install it with settings of your own, such as another `SPIFFA_HOME`, set them for your Windows user first
(`setx SPIFFA_HOME …`, then a new window): the task has only those, and install says so when one is missing.

## macOS

Nobody has tried Spiffa on a real Mac yet. It builds for one, and its tests cover the install with a stand-in for macOS'
own service manager; if you try it, please tell how it went.

1. Run the program you built: `dist/spiffa-darwin-<processor> install`.
2. If it says that `~/.local/bin` is not on your `PATH`, add it.
3. Open `http://127.0.0.1:7531`, or run `spiffa doctor`.

Spiffa then runs as a LaunchAgent of yours and starts when you log in.

## After the install

- **Your agents.** Install connects the ones it finds and says a line for each. For one you install later, run
  `spiffa connect`; [Connect your agent](agents.md) has each client. Then ask an agent to publish something to Spiffa.
- **Thumbnails.** Install downloads what they need last, about 135 MB, while Spiffa runs already. They need
  Node.js, and so do captures and a project's own renderer; the rest of Spiffa does not. `spiffa setup` does the same
  again: run it when you stopped the download, or installed Node.js or ffmpeg later, and when `spiffa doctor` says so after
  an update.
- **Video and sound.** Their previews need ffmpeg with ffprobe: install it, then run `spiffa setup`. Homebrew's `ffmpeg`
  reads all but HDR video; for that install its `ffmpeg-full`, and name its programs in `SPIFFA_HOME/spiffa.env`:
  `SPIFFA_FFMPEG=/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg` and `SPIFFA_FFPROBE` beside it.
- **Code reviews and projects** need git.
- **Your other devices.** Press **Turn on remote access** in Devices and scan the code: [Remote access](remote-access.md).
- **What works here.** `spiffa doctor` checks all of it and says what to do about what does not work. How to start and stop
  Spiffa and where its logs are: [*Start, stop, status*](operations.md#start-stop-status).

## Update

- **Linux and WSL:** `git pull && (cd page && npm ci) && make release` in the checkout whose program you installed. It
  restarts the service on the new one by itself.
- **macOS:** the same, then `spiffa install` again, which starts Spiffa on the new program.
- **Windows without WSL:** `spiffa stop`, put the new `spiffa.exe` in place of the old one, which Windows does not let go of
  while it runs, then `spiffa install` again.

Your reviews stay, and are brought up to date as Spiffa starts; it copies their database into `~/.spiffa/snapshots` before.
An older Spiffa, such as the `spiffa mcp` that an agent still runs, goes on with the new one's server; alone, it cannot
open the reviews any more once the new one has changed them.
Run `spiffa doctor` afterwards: when the thumbnail tools need other packages, it says to run `spiffa setup`. What changed is
in the [changelog](../CHANGELOG.md).

## What install writes

```
spiffa install [--no-windows] [--agents auto|none|CLIENT,...] [--wslconfig] [--no-service]
               [--remote off|quick-tunnel|url|direct] [--take-service]
spiffa uninstall
```
`install` installs the program it is run as, wherever that is. It needs no checkout. What it writes on each system:

| | Linux | Linux in WSL | macOS | Windows |
|---|---|---|---|---|
| On the `PATH` | `~/.local/bin/spiffa`, a link to the program, unless the program is on the `PATH` as `spiffa` already | the same | the same | the program's folder, added to your own `PATH` (`HKCU\Environment`); the program is never copied |
| The server's service | the systemd user unit `spiffa.service`, and `spiffa-tunnel.service` in quick-tunnel mode, when systemd has a session of this user's (`systemctl --user show-environment` answers) | the same | the LaunchAgent `com.timokorkalainen.spiffa.server`, and `com.timokorkalainen.spiffa.tunnel` in quick-tunnel mode, when launchd has a log-in session of this user's (`launchctl print gui/<uid>` answers) | the task `Spiffa` in Task Scheduler, run at log on and once now |
| At Windows' log-on | | the task `Spiffa WSL`, unless `--no-windows`, and only with the units, which it starts WSL for | | |
| `.wslconfig` | | with `--wslconfig` | | |
| For the agents | the MCP entry, skill and hook of each agent client found, or of those `--agents` names | the same | the same | the same |

Spiffa runs on Windows itself, with no WSL; a Spiffa in WSL is installed from inside it, as on Linux, and the two are
separate: to run both, give one of them another `SPIFFA_PORT`.

A log-in session has one service of each name. Where another Spiffa runs as it, one of another `SPIFFA_HOME` or of another
user's folder, `install` leaves that one alone, installs this one without a service, and says so: "The Spiffa of <home>
runs as the service here; start this one with spiffa start." No command of one Spiffa starts, stops, restarts, disables or
reloads the other's service, nor does `uninstall`, and `spiffa doctor` tells it apart; and its quick tunnel is then run by
its server, as where there is no service at all. Whose a service is, is told by the
file that systemd or launchd itself runs under the name and by the `SPIFFA_HOME` in it (a unit in your own folder that
names none is the standard home's), and whose a Windows task is, by what it runs.

### A home you move or copy

A home you move takes its service along. After `spiffa stop` and the move, run `spiffa install` with the new
`SPIFFA_HOME`: the unit or the LaunchAgent that this home's `install.json` lists still names the old folder, and when no
Spiffa is there any more (no `spiffa.db` and no `install.json`, links that lead nowhere included), install rewrites it for
this home, starts it again and says so; until then `spiffa doctor` says that it is still the old folder's. The quick
tunnel's service goes along; it gets a new address when its unit named the old folder, where each device pairs again.
`uninstall` stops and removes both the same way. Three things install cannot tell from a move, or asks about:
- A copy of a home whose first one you moved away since looks as that one does: the first of the two that you run
  `spiffa install` with gets the service.
- A folder on a disk that is not mounted looks gone. Install says how to give the service back once the folder is there
  again: `SPIFFA_HOME=<new> spiffa uninstall`, then `SPIFFA_HOME=<old> spiffa install`. A server that runs keeps its
  service whatever became of its folder's name: it holds the lock of its own home, and install looks whose that is.
- After a log-in between the move and the install, the service has made an empty Spiffa in the old folder: no asset,
  project, thread or device. Install leaves it the service and says so; `spiffa install --take-service` takes the service
  over from such an empty one, and from no other, and leaves its folder as it is.

Copy a home instead, as for a backup, and the two are two Spiffas. The copy's `install.json` lists what the first one's
install wrote, and all of that stays the first one's: no command of the copy changes or removes the service, the links, the
clients' entries and hooks, the Windows task or `.wslconfig`'s settings. `install` of the copy connects no client that leads to the first one, and where it is run from another program than the one
`~/.local/bin/spiffa` is of, that program is run by its own path.

### What it checks and writes, item by item

Where no service runs the server, or with `--no-service`, a command that needs the server starts it; on Windows itself
`--no-service` also removes the task of an earlier `install`, so that nothing but the app starts Spiffa as you log on.
The thumbnail tools
are `spiffa setup`'s ([*Setup and doctor*](commands.md#setup-and-doctor)), which `install` runs last, once everything is
installed and Spiffa runs: the first time it downloads about 135 MB for thumbnails and previews, says how far it is, and
then starts the server again with them; with nothing to download the service's server starts once. When that fails, as without Node.js or a network, or when you stop it with
Ctrl+C, Spiffa is installed all the same, and `spiffa setup` goes on from there.

`install` checks first that it has what it needs (the settings of remote access its mode reads, cloudflared for the quick
tunnel, and Windows' `schtasks.exe`), then writes, recording each item in `SPIFFA_HOME/install.json` with exactly what it
wrote:
- `~/.local/bin/spiffa`, the link, which the service runs, so that an update that replaces the program, or another spiffa
  that installs itself, needs no new unit. A program that has a name on the `PATH` already, as an installer gives it, is
  run by that name, and no link is written. `install` says so when `~/.local/bin` is not on the `PATH`, or when another
  `spiffa` comes before it there;
- the systemd user units: `spiffa.service` (`~/.local/bin/spiffa serve --service systemd` with the `SPIFFA_HOME`,
  `SPIFFA_PORT` install runs with, by default `~/.spiffa` and 7531, `SPIFFA_ROOTS` when install runs with it set, and a
  `PATH` of its own, below; restarted 2 s after it ends, but not after exit status 78, `RestartPreventExitStatus=78`;
  given 10 minutes to stop, `TimeoutStopSec=600`, so that a migration of a big database is not cut short, while a server
  that hangs ends by itself a minute after it was asked to)
  and, in quick-tunnel mode alone, `spiffa-tunnel.service` (cloudflared's quick tunnel to the remote listener, by default
  `http://127.0.0.1:7532`, with no settings of yours (`--config SPIFFA_HOME/cloudflared.yml`, which is empty), its metrics
  where `SPIFFA_TUNNEL_METRICS` names them, restarted after 5 s; cloudflared is `SPIFFA_CLOUDFLARED`, else the one on the
  `PATH`, else `~/.local/bin/cloudflared`, else Spiffa's own copy, `SPIFFA_HOME/bin/cloudflared`; a unit that runs one of
  these already stays as it is), enabled and started. Their paths and values are quoted and escaped as systemd reads them; a
  program whose path has a quote, an apostrophe or a backslash, which systemd refuses to run, stops install before it
  writes anything. An install again restarts a unit only when what it runs changed, so the tunnel keeps its address.
  `install.json` records a restart that is due before the change, so after an install that failed half-way the next one
  restarts it. It waits for a server that stops, and says so when that takes longer than 3 seconds. It also says so when linger is off, which you turn on yourself (`loginctl enable-linger`);
  The service's `PATH`, the LaunchAgent's too, has the folders where install finds the programs the server runs (git,
  node, npm, ffmpeg, ffprobe and cloudflared), each before any other folder with a program of that name, then
  `~/.local/bin`, then the system's. So it has programs in your own folders, as nvm, Homebrew or a version manager puts
  them, and nothing else of the window install runs in. A folder under `/tmp`, `/var/tmp`, `/run` or the temp folder is
  passed over, also when a link leads there; a link from there to a folder that stays, as fnm makes for each shell, is
  that folder. Installing again from another shell that finds the same programs leaves the unit as it is. `install` runs
  each program once on that `PATH`, and says so when one does not run there that does in your window, such as a version
  manager's shim whose manager is in another folder: link what it runs into `~/.local/bin` and install again. A Node.js or
  ffmpeg you install later, `spiffa setup` notes for the server ([*Setup and doctor*](commands.md#setup-and-doctor));
- how other devices reach Spiffa, [below](#remote-access), in `SPIFFA_HOME/spiffa.env`;
- on macOS the server's LaunchAgent, `~/Library/LaunchAgents/com.timokorkalainen.spiffa.server.plist`: `~/.local/bin/spiffa serve
  --service launchd` with the variables `spiffa.service` gets, from the log in on, started again 10 s or more after it
  ended with an error, given 10 minutes to stop (`ExitTimeOut`) as the unit is, of which macOS gives 60 seconds from 26.4
  on (a migration that was cut begins anew with the next start), its output appended to `SPIFFA_HOME/server.log`. In quick-tunnel mode a second one,
  `com.timokorkalainen.spiffa.tunnel.plist`, runs cloudflared as `spiffa-tunnel.service` does, started again however it
  ends, its output appended to `SPIFFA_HOME/tunnel.log`. `install` loads each (`launchctl bootstrap gui/<uid>`); an install
  again loads one anew only when it changed, and restarts the server's when only the program did;
- where no service runs the quick tunnel, on Windows itself and with no service at all, that Spiffa's server is to: it
  starts cloudflared detached, so that the tunnel keeps its address as the server restarts, and again when it ended, its
  output in `SPIFFA_HOME/tunnel.log`, and knows its process by its settings file, `SPIFFA_HOME/cloudflared.yml`. `SPIFFA_REMOTE=quick-tunnel` alone
  starts nothing;
- on Windows itself the program's folder, after what is on your own `PATH`, unless it is on it already: a new window
  finds `spiffa`; and the task `Spiffa`, which runs `"<spiffa.exe>" start` when you log on, as your own task, made the
  way the WSL task below is. Windows starts it with your own variables. So when install runs with a `SPIFFA_` variable
  that they do not hold with the same value, it leaves the task out and prints the `setx` lines to run first.
  `uninstall` takes the folder out of the `PATH` again, and stops the server;
- for the agent clients, what `spiffa connect` writes ([*Connect your agent*](agents.md)): for every client it finds
  (`--agents auto`, the default), for none (`--agents none`), or for those named (`--agents claude-code,codex`), each with a
  line that says what became of it:
  - the agents' skill, which the binary holds, in `SPIFFA_HOME/skills/spiffa`, where `spiffa serve` brings it up to date as
    it starts, and links to it: `~/.agents/skills/spiffa`, the folder most clients read, and one in the skill folder of a
    client that does not read that one, such as `~/.claude/skills/spiffa`. One in `~/.codex/skills`, which an earlier
    install made, goes;
  - the MCP server `spiffa`: by the client's own command, at user scope, where it has one (Claude Code, Gemini CLI,
    Copilot); for Codex a `[mcp_servers.spiffa]` table appended to `~/.codex/config.toml`;
  - for Claude Code, in `~/.claude/settings.json`, a `SessionStart` hook entry of its own (`startup|resume|compact`,
    `spiffa inbox --brief --hook --as claude-code`), every other key and hook kept.

  When `SPIFFA_HOME` or `SPIFFA_PORT` is not the default, the `spiffa` commands in them are told
  (`env SPIFFA_HOME=… SPIFFA_PORT=… spiffa …`), so that they reach the server the units run. A client whose part fails, such
  as its own command, stops nothing else: install names it, with what went wrong, and the next install tries it again.
  `install.json` records what it is about to write first, so that holds for an install that was killed half-way too, and what
  you left out of a client (`choices`), which install keeps to. Its last line names the clients that are here and not
  connected;
- with `--wslconfig`, `[general] instanceIdleTimeout=-1` and `[wsl2] vmIdleTimeout=-1` in the Windows user's
  `.wslconfig`, every other line kept. It never shuts WSL down: the settings apply at its next restart;
- in WSL, unless `--no-windows`, last, as Windows may refuse it, and the rest is installed then: the Windows task `Spiffa WSL`,
  which starts this distribution (`WSL_DISTRO_NAME`) with `wsl.exe -d <distro> --exec /bin/true` without a window, through
  `conhost.exe --headless` when a probe shows it runs programs so on this Windows, else through a hidden PowerShell. It is
  the Windows user's own task: `schtasks /Create /XML` with a log-on trigger and principal of the user's SID (`whoami
  /user`), which needs no administrator, with no time limit and at the priority of a program the user starts, from a file in the user's `%TEMP%` that is removed again. When Windows refuses that,
  install says why and makes it with `schtasks /Create /SC ONLOGON`, at any user's log on, which may need one.

Before it first changes `settings.json`, `config.toml` or `.wslconfig`, it keeps a copy, `<file>.spiffa-backup`, and it
writes each file at once (a new file renamed into place) with its mode. It never replaces what it did not write: a file
or link of someone else's in its place stops it, or costs a client its skill. An MCP entry named `spiffa` is replaced only
while it is, as data, the one `install.json` records; any other, whoever wrote it, stays. The client is connected by it
when it calls this Spiffa's address (`localhost` too) with Spiffa's own headers helper for this `SPIFFA_HOME`, or with a
token that this Spiffa made and did not revoke; or when it starts a `spiffa` with `mcp` and an agent's name for the same
home and port. A program counts as a `spiffa` when it is this one, or when its file says that it was built from the same
module: nothing that an entry names is run to find out, and no token in one is written anywhere. Of an entry that may work
in another way install says that it cannot tell. A client's file that is not plain JSON, not valid TOML, read-only or a
link that leads nowhere stays as it is, and so does one that is empty now and had settings before (its backup has them, or
Spiffa wrote into it), and a `config.toml` whose `mcp_servers` is written as one value, as Codex would not start with a
table beside it. What another program writes into such a file at the same moment is kept: install waits for a
file that is half-written, and swaps its own in only over the one it read. One lock, `SPIFFA_HOME/install.lock`, has two
installs, connects or uninstalls take turns. A `[mcp_servers.spiffa]`, or a `SessionStart` hook
entry, that an earlier install wrote, as `install.json` records it, and that is still as written, is rewritten in its
place to this install's; one changed since stays (a hook entry changed or removed since is not added again, but for
`spiffa connect CLIENT --hook` when it is gone), and install says so. An item that is already just as spiffa would write it
but that `install.json` does not list was there before spiffa: install leaves it unrecorded, so uninstall leaves it too. The
service of the quick tunnel is none of those when it runs with this home's `cloudflared.yml`, which nobody else writes.
Installing again changes nothing that is as it wrote it; another program that installs itself has `~/.local/bin/spiffa`
point at it and `spiffa.service` restarted. The server is also started again when its program was replaced in its place
since it started: install tells that by the file, whatever version it says. `make release` builds `dist/spiffa-linux-amd64` into a temporary file beside it and renames it over the old one (`make
binary`), so a build that fails leaves the old file, which `~/.local/bin/spiffa` and the unit run, as it was; when `~/.local/bin/spiffa` links to
that file, it ends with `systemctl --user try-restart spiffa.service`, so a running unit runs the new build at once, even
of the same `VERSION`.

### Remote access

The simplest way is the button in Devices ([*Turning remote access on and off*](operations.md#turning-remote-access-on-and-off)),
which installs nothing else. [Remote access](remote-access.md) is the guide: it compares the ways, has a recipe for each,
and says what to do when one fails.

`--remote` sets how other devices reach Spiffa, one mode at a time: `off`, `quick-tunnel`, `url` or `direct`
([*Settings*](remote-access.md#settings)). Without it install keeps the mode of `SPIFFA_REMOTE`, from the environment or
`spiffa.env`; with neither, the quick tunnel an install from before `SPIFFA_REMOTE` set up, which it says; else `off`.

`--remote` is the owner's: an agent is refused, and a script without a terminal adds `--owner`. The settings of remote
access in the environment do the same as `--remote`, and `SPIFFA_ROOTS` there says what every agent may publish from. So
they are the owner's too, unless `spiffa.env` holds them already.

Install keeps the mode in `SPIFFA_HOME/spiffa.env`, which the server and the `spiffa` command both read, with those of the
other settings of remote access that its environment sets; every other line of the file stays. It refuses settings the
mode cannot work with before it writes anything, and warns of a `SPIFFA_REMOTE_KEY` that everybody on the machine can read. With `--remote quick-tunnel`, and then alone, it downloads Cloudflare's
cloudflared, a version it knows by its hash, into `SPIFFA_HOME/bin` when there is none. A change restarts the server's
service; where none runs the server, it stops a server that runs with the settings before, and the next command starts it
with these. Any other mode than `quick-tunnel` stops the tunnel and removes its service. Its last lines say how remote
access is now.

## Uninstall

```
spiffa uninstall
```
It stops Spiffa and takes back what install wrote, and nothing else. Your reviews stay in `~/.spiffa`.

| | `spiffa uninstall` removes | What you may remove yourself |
|---|---|---|
| Linux and macOS | the service, `~/.local/bin/spiffa` when install linked it, and what it gave your agents | the program you built |
| Windows, in WSL 2 | the same, the Windows task `Spiffa WSL` and the lines in `.wslconfig`, from WSL's next start on | the program you built; the [desktop app](#desktop-app), in Windows' settings |
| Windows, without WSL | the task `Spiffa`, the program's folder from your `PATH`, and what it gave your agents | `spiffa.exe` |
| Everywhere | | `~/.spiffa`, **with all your reviews**; the headless Chromium in Playwright's cache ([where that is](data.md#the-thumbnail-tools)), if no other program uses it |

In detail, `uninstall` stops and disables the units, or unloads the LaunchAgents, then removes what `install.json` lists,
the last written first, each only while it is still as written (a link still to where spiffa made it link, a unit's or an agent's
file, the hook entry, MCP entry, table or line unchanged); what was changed since stays, and it says so. What is another
Spiffa's it leaves, and says whose it is: a service, skill link, MCP entry or hook that leads to another home with a Spiffa
in it, and the program's link, a Windows task, the folder on the `PATH` and `.wslconfig`'s settings while another
Spiffa's `install.json` lists them too or its service runs them. It knows of the Spiffa in the standard home and of those
that its own items and the service lead to. It also takes away the quick tunnel's service where `install.json` does not
list it, as after a backup of the home was restored. Last it stops this home's server and its quick tunnel, whoever started
them: a command, you, or a unit that `install.json` does not list, whose file stays. Where systemd
has no session of yours, as in a container, it removes the units' files and the links in `default.target.wants`; while a
server that systemd runs answers, it stops instead, as that server could not be stopped. A Windows task is gone already
only when Windows' list of its tasks, whose names no language changes, is without it; a Windows that gives no list, as
when "Access is denied", stops uninstall with Windows' message, and the task stays recorded. `install.json` also records
whether `settings.json`, `config.toml` and `.wslconfig` were there before spiffa first changed them and whether they
ended with a newline: uninstall gives each back byte for byte around spiffa's part, without a final newline when it had
none, and `settings.json` to the letter when nothing else in it changed; it removes one that spiffa made and that holds
nothing else. A client whose own command fails to remove its MCP
server does not keep the rest from going: that item stays recorded, and `uninstall` again removes it. The reviews in
`SPIFFA_HOME` and the backups stay.

## Desktop app

The optional desktop app, for Windows and macOS, is a window and a tray icon on this machine's Spiffa. It runs no server of
its own: when Spiffa does not answer, it starts it, by the `spiffa` command or, in WSL, through the `Spiffa WSL` task. Installing,
updating and uninstalling it, how it finds Spiffa, its tray, links and log: [*The desktop app*](desktop-app.md).

## App links

`spiffa open` and `spiffa compare` open what they made, unless `--no-browser`: the page of an asset in the
[desktop app](desktop-app.md)'s window when the app is installed, and any other page, or without the app, in the default
browser. When nothing opens the page, they say which address to open.

| Spiffa runs on | It knows the app by | The app gets the link through | The browser, through |
|---|---|---|---|
| Windows | the `spiffa` scheme, `HKCU\Software\Classes\spiffa`, which the app's installer registered | Windows' `rundll32.exe url.dll,FileProtocolHandler` | the same |
| Linux in WSL | the same key of the Windows it is in, which it asks `reg.exe` for | the same program of that Windows | `wslview` when it is on the `PATH`, else the same program |
| macOS | the app's identifier, `com.timokorkalainen.spiffa` | `/usr/bin/open -b com.timokorkalainen.spiffa <link>`; when that fails, the browser opens | `open` |
| Linux | there is no app | | `xdg-open` |

The app gets only the pages of the Spiffa that it shows ([*Which Spiffa it
shows*](desktop-app.md#which-spiffa-it-shows)), as its links name none: any web page may open one. Those of a Spiffa of
another home or on another port open in the browser, and so do those of a WSL distribution that the Windows task `Spiffa
WSL` does not start.

`<server>/p/<handle>/a/<slug>[/v/<n>][#t-<hex>]` becomes `spiffa://p/<handle>/a/<slug>[/v/<n>][#t-<hex>]` (and the old
`<server>/a/<slug>…` `spiffa://a/<slug>…`). Only links the app's filter takes are handed over (a handle of at most 40
characters, runs of `[a-z0-9]` joined by single `-`, or `-` for no project; each slug segment
`[a-z0-9][a-z0-9._-]*`, the slug at most 120 characters, a version of digits, a fragment `t-` and 4 to 32 hex digits, no
query): a comparison's link carries `?from=`, so it always opens in the browser. When Windows does not start the app, the
browser opens, and spiffa says why.
