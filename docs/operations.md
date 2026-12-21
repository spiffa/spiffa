# Running Spiffa on the local machine

How Spiffa runs after `spiffa install`, and what to do to start, stop, update, pair a device for remote access, check
and remove it. The commands, the API and every option are in the reference pages, such as
[*The spiffa command*](commands.md), [*HTTP API*](http-api.md), [*MCP tools*](mcp.md) and
[*Where data lives*](data.md); this file is the day-to-day part. It is for the owner and the agents who run Spiffa; the
overview is in the [README](../README.md).

## What runs

What `spiffa install` sets up on Linux and in WSL ([*Install*](install.md) has the steps, and every system). On macOS the
services are LaunchAgents, and on Windows without WSL a task starts the server:

| What | Where | Does |
|---|---|---|
| `spiffa.service` | `~/.config/systemd/user/spiffa.service` (systemd user unit) | `~/.local/bin/spiffa serve --service systemd`: the server on `127.0.0.1:7531` (local access: the page, the API, MCP at `/mcp`) and `127.0.0.1:7532` (the remote listener, unless remote access is off), with `SPIFFA_HOME=~/.spiffa`. Restarted 2 s after it ends, except after exit status 78 (the port is held by a program that is not a Spiffa server). |
| `spiffa-tunnel.service`, in quick-tunnel mode only | `~/.config/systemd/user/spiffa-tunnel.service` | `~/.local/bin/cloudflared tunnel --config ~/.spiffa/cloudflared.yml --no-autoupdate --metrics 127.0.0.1:20242 --url http://127.0.0.1:7532`, with an environment of its own ([below](#turning-remote-access-on-and-off)): the Cloudflare quick tunnel `https://<random>.trycloudflare.com`, through which paired devices reach Spiffa remotely. Restarted after 5 s. |
| `~/.local/bin/spiffa` | a link to the program that installed itself, such as a checkout's `dist/spiffa-linux-amd64` | the `spiffa` command, and the program the unit runs |
| On macOS | `~/Library/LaunchAgents/com.timokorkalainen.spiffa.server.plist`, and `….tunnel.plist` in quick-tunnel mode | what the two units do |
| On Windows without WSL | the task `Spiffa` in Task Scheduler | at log on, `spiffa.exe start`: the server, which runs the quick tunnel itself |
| In WSL, the Windows task `Spiffa WSL` | Task Scheduler, this Windows user's own: a log-on trigger for the user who ran install, run only while that user is logged on | at log on, `conhost.exe --headless wsl.exe -d <distribution> --exec /bin/true` (`WSL_DISTRO_NAME` at install): starts WSL without a window, and with it systemd and both units (linger is on, so they start with WSL) |
| In WSL with `--wslconfig`, `.wslconfig` | `%USERPROFILE%\.wslconfig` (in WSL, under `/mnt/c`) | `[general] instanceIdleTimeout=-1` and `[wsl2] vmIdleTimeout=-1`: WSL does not stop when idle. They apply at WSL's next restart (`wsl --shutdown`, or restarting Windows); install never restarts WSL. |
| Each agent client it finds | the client's own config, and `~/.agents/skills/spiffa` | the MCP server `spiffa`, the skill and, for Claude Code, a session-start hook ([*Agent connections*](#agent-connections)) |

`~/.spiffa/install.json` lists each of these with exactly what was written.

## Machine settings

Every machine setting, a `SPIFFA_` variable the server and the CLI read
([*SPIFFA_HOME and the machine settings*](data.md#spiffa_home-and-the-machine-settings),
[*The thumbnail tools*](data.md#the-thumbnail-tools)), can be set in the environment or in
`~/.spiffa/spiffa.env` (in `SPIFFA_HOME`): lines of `NAME=VALUE`, blank lines and `#` comments left out; the environment wins
over the file. `SPIFFA_AGENT` ([*As an agent*](commands.md#as-an-agent)) is read from the environment only.

Two kinds belong in the file, not in a shell's environment, as they are the owner's to give: the settings of remote access
([*Settings*](remote-access.md#settings)), which `spiffa install --remote` writes there, and `SPIFFA_ROOTS`, a machine's
own folders. The server and the CLI then read the same, `spiffa install` and `make release` never need them again, and a
server that an agent's command starts, which leaves out what the environment says of them, has them too:
```
# optional: folders every project's agents may publish files from, besides each project's own checkouts and the
# roots its spiffa.json gives (docs/projects.md, Publishing folders); empty by default
SPIFFA_ROOTS=/srv/shared-renders
```
Restart the server after changing it (`systemctl --user restart spiffa`); a line that is not `NAME=VALUE` with a
`SPIFFA_` variable stops Spiffa, naming the line. The server's unit sets `SPIFFA_HOME` and `SPIFFA_PORT` itself, and
`SPIFFA_ROOTS` when install ran with it set in its environment, to the values install ran with
([*Install, uninstall and the desktop app*](install.md)); as the environment wins, the server ignores those in
`spiffa.env`, while the CLI reads them. To change the port for the server, run `spiffa install` again
with the new value, which rewrites the unit and restarts it.

## Start, stop, status

These are the same on every system:
```
spiffa start      # starts it, or leaves it when it runs, and says where
spiffa stop       # stops it, until a command or an agent needs it again, or you next log in
spiffa status     # whether it runs, where, its version, its log, and how remote access is
spiffa doctor     # what works here, and what to do about the rest
```

| | Linux, and WSL | macOS | Windows without WSL |
|---|---|---|---|
| Starts by itself | when you log in, or with the machine after `loginctl enable-linger`; in WSL when you log on to Windows | when you log in | when you log on |
| Its log | `journalctl --user -u spiffa` | `~/.spiffa/server.log` | `%USERPROFILE%\.spiffa\server.log` |
| The quick tunnel's log | `journalctl --user -u spiffa-tunnel` | `~/.spiffa/tunnel.log` | `%USERPROFILE%\.spiffa\tunnel.log` |
| The service itself | `systemctl --user status spiffa` | `launchctl print gui/$(id -u)/com.timokorkalainen.spiffa.server` | `schtasks /Query /TN Spiffa` |
| Restart | `systemctl --user restart spiffa` | `spiffa stop`, then `spiffa start` | `spiffa stop`, then `spiffa start` |

Without a service, as after `install --no-service`, the first command that needs Spiffa starts it, and its log is
`server.log` as on macOS. Under systemd there is more:
```
spiffa status                                   # the server, its version, home and log, and how remote access is
systemctl --user status spiffa                  # its unit
systemctl --user restart spiffa                 # the server; a quick tunnel keeps its address
spiffa stop                                     # stops spiffa.service until a command needs the server again
systemctl --user status spiffa-tunnel           # in quick-tunnel mode: the tunnel's unit
systemctl --user restart spiffa-tunnel          # a new quick tunnel: a new address, every device pairs again
```
After `spiffa stop` the unit stays stopped until the next `spiffa` command that needs the server, which starts it through
systemd, or WSL's next start (at Windows log on, through the task).

`spiffa status` shows how remote access is, in each mode ([*Status and links*](commands.md#status-and-links)), such as
`remote: off (…)` or `remote: https://<host> (quick tunnel)`.

In quick-tunnel mode:
- Where Spiffa's server runs the tunnel itself, `spiffa stop` ends it too, and the next server starts another, at a new
  address; with `--keep-tunnel` the tunnel runs on, and the next server takes it over. The tunnel's unit it leaves, and says so; `systemctl --user stop spiffa-tunnel` closes remote access until the
  unit is started again.
- The server reads the address from cloudflared every 30 s, and sooner after a failed read ([*The remote
  listener*](http-api.md#the-remote-listener)). `spiffa status`, every link (below) and making a pairing link (`spiffa
  pair`, **Pair a device**) read it again first, at most once in 5 s.

## Logs

```
journalctl --user -u spiffa -f                  # follow the server
journalctl --user -u spiffa -u spiffa-tunnel      # in quick-tunnel mode: both units, their lines mixed in time order
```
Under the unit the server writes to the journal: the takeover of a server that ran before ("taking … over from the
server pid N, which systemd does not run"), when the remote listener cannot answer and why, and when a quick tunnel's
address is found, changes or cannot be read. `~/.spiffa/server.log` holds the output of a server that a command started in the background, which happens only
when the unit is not installed or the command is a dev build (below). `spiffa status` names the log of the server that
runs (`log: …`): `journalctl --user -u spiffa` under the unit, else its `server.log`. The message of a server failure,
which every caller gets, names no file: "the Spiffa server failed; its log says why (spiffa status shows where)".

## Turning remote access on and off

At first Spiffa answers on the local machine alone. To review from your other devices, press **Turn on remote access** in
Devices (`http://127.0.0.1:7531/devices`): the pairing code is then on the screen. It needs no account, no terminal and no
settings. `spiffa pair` asks and does the same in a terminal, and `spiffa remote quick-tunnel`, `spiffa remote off` and
`spiffa remote` (how it is) do it by name. Only the owner may, on the local machine: agents and paired devices are refused.

It opens an address on the internet through Cloudflare, a quick tunnel (`https://<random>.trycloudflare.com`), which lets
in only devices you pair; Cloudflare can read the traffic. The tunnel is made by Cloudflare's program `cloudflared`: the one
`SPIFFA_CLOUDFLARED` names, else the one on the `PATH` or in `~/.local/bin`, else Spiffa downloads one, a version it
knows by its hash, into `~/.spiffa/bin`. It is run without your own `~/.cloudflared` settings (`--config
~/.spiffa/cloudflared.yml`, which is empty), so a tunnel of yours stays as it is. Nor does it get Spiffa's environment, as it reads variables named
`TUNNEL_…` as options, some of which lead visitors to other addresses of this machine: only `PATH`, `HOME`, the proxy and
certificate variables and, on Windows, the system's folders. Once it runs, Spiffa checks that it leads to the remote
listener alone, and ends it otherwise.

The server takes its remote listener first, has the tunnel started (by the service manager where `spiffa install` set the
server up as a service, else by itself), waits until its address answers from the internet, and writes
`SPIFFA_REMOTE=quick-tunnel` into `spiffa.env` last, with no restart. Only then is the pairing code on the screen: a device
that asks for a new address too early is told that there is no such name, and it, its router or its provider remembers
that for a minute. So Spiffa does not look the name up itself either. It asks the name servers of Cloudflare's own zone,
which remember nothing, and opens the address at Cloudflare's servers; where the network blocks both, it waits 10 seconds.
What cuts it short, a failure, **Cancel** or a
machine that goes off, leaves remote access off, and Devices says why. Turning it off writes `SPIFFA_REMOTE=off` first, then
cuts every paired device off, ends every open pairing code, ends the tunnel and takes its service away; when it is back on,
its address is a new one, and each device pairs again. Off means off: it ends every process that runs with this home's
`cloudflared.yml`, also behind the shim of a version manager or a script of yours, and takes away the service that runs one,
also where `install.json` does not list it, as after a backup of the home was restored. Then it makes sure that nothing
answers at cloudflared's metrics any more. A tunnel that still does and leads to this Spiffa may be another Spiffa's on this
machine, with the same addresses: it says whose it may be, and leaves it. What it could not end Devices and `spiffa remote` tell with the reason, and turning it
off again tries again; so does the next start. It ends what runs whatever the settings say by then, as when somebody wrote
`SPIFFA_REMOTE=url` or another `SPIFFA_PORT` into `spiffa.env` meanwhile; so does `spiffa stop`. Only where the environment of
the server has `SPIFFA_REMOTE`, which goes before the file, the next start has it on again, and Off says so.

Two Spiffas on one machine, each with an `SPIFFA_HOME` of its own, keep off each other's tunnel. For both to have remote
access at once, one of them needs another `SPIFFA_REMOTE_LISTEN` and another `SPIFFA_TUNNEL_METRICS`. Until then it says
that the address is in use, or that another tunnel answers there, and takes nothing of the other's for its own.

The tunnel that a version before 0.3.0 set up stays as it was until it is turned off and on once, so that its address
stays: its unit, `spiffa-tunnel.service`, has no `--config`. So it reads your own `~/.cloudflared`, where a `config.yml` can
lead it elsewhere, and it gets your session's environment.

A line of `spiffa.env` that does not read keeps Spiffa from starting and remote access from being turned on, but not off:
Devices, `spiffa remote off` and `spiffa stop` say which line it is, go on without it, and leave it as it is.

[Remote access](remote-access.md), which Spiffa also has at `/docs/remote-access`, is the guide: the other ways in, when a
device pairs again, and what to do about each failure. Your own front door, or direct access over HTTPS, is set up with `spiffa install --remote url` or `direct`
([*Remote access*](install.md#remote-access)); the button leaves such a mode alone.

## Pairing a device for remote access

Only the owner pairs devices; agents never make pairing links. Pair only devices that are yours: one can do nearly
everything the owner can ([*Is it safe?*](remote-access.md#is-it-safe)). Either:
- open `http://127.0.0.1:7531/devices` locally and press **Pair a device**: a QR code and the link, which works
  once, for 10 minutes; or
- run `spiffa pair` in a terminal that is not an agent's: it prints the link and a QR code. Inside Claude Code or Codex
  `spiffa` runs as the agent and refuses, so use a plain terminal (or the Devices screen).

Scan the code with the device, keep or change the device name, and press **Pair this device**. The device's browser then
has a cookie for the remote address it paired on, and for no other.

In `url` and `direct` mode that address stays, and so does the pairing. **A quick tunnel** has a new address after it
restarts, as after a reboot, and no paired device gets in by itself: the cookie belongs to the old address. Pair each
device again as above (a link opened in a tab that already shows the pairing screen works too). The old entries need no
revoking: once the server finds the tunnel at a new address it revokes every device of another address itself
(`server.log`, or the journal, says how many). Devices lists them as revoked. In every mode a device that was not used for
60 days pairs again.

## Links

Every page has two links: the local link, `http://127.0.0.1:7531/…`, and the remote link, `https://<remote address>/…` with
the same path, which opens only on a paired device (above) and only while remote access is up.
```
spiffa url                          # the Assets page
spiffa url char-06                   # the asset at its newest; spiffa url char-06 3 for v3
spiffa url char-06 --thread 1a2b     # a thread, at its version; --json for the API's answer
```
prints the local link as `Local: <link>` and the remote link as `Remote: <link> (paired devices only)`, or why there is
none, such as `Remote: remote access is off (…)`. `spiffa publish`, `spiffa promote` and `spiffa open` add the remote
link, ` · remote: <link>`, after the local link while remote access is up, as the MCP tools' answers do; agents ask with
`get_link` (MCP), `spiffa url` or `GET /api/link?asset=&version=&thread=`. All of them ask the one running server, so
every session gets the same, current address. Agents are told never to keep a remote link from an earlier session, and
never to make or pass on a pairing link.

**When a quick tunnel restarts** (`systemctl --user restart spiffa-tunnel`, a reboot, cloudflared crashing) it gets a new
address: every remote link given before stops working, and so do the pairings (above). The links asked for more than 5 s
after the last read carry the new address; while cloudflared starts they say the quick tunnel is not running or
restarting. Restarting `spiffa.service` alone keeps the tunnel, its address, the links and the pairings.

## Revoking devices and tokens

- **Devices**: the Devices screen (`/devices`, local access only) lists paired devices with their last sight; **Revoke**
  closes the device's open pages at once and refuses its next request. The API: `GET /api/devices`,
  `DELETE /api/devices/<id>` (with `X-Spiffa: 1`). A device unseen for 60 days is refused by itself, and the next garbage
  collection revokes it: pair it again to use it.
- **Agent tokens**: the same screen lists them (never the token itself); or `spiffa token list` and
  `spiffa token revoke ID` in a terminal that is not an agent's. A revoked token keeps being sent by
  `spiffa token --headers-json --agent <agent>` (the MCP header helper), so MCP answers 401, until its file
  `~/.spiffa/agents/<agent>.token` is deleted; the next command then makes a new token.

## Archiving an asset

The owner takes an asset off the list (its versions and threads stay, and nothing on it awaits an agent any more):
```
curl -X POST -H 'X-Spiffa: 1' http://127.0.0.1:7531/api/assets/<slug>/-/archive
```
Agents archive their own test assets themselves: `spiffa archive <slug>` (MCP's `archive_asset`) archives at once an
asset the agent made that has nothing of the owner's on it (nothing the owner did on it, such as a thread, comment,
verdict, pick, version, resolve or Bring back; no draft of the owner's; no look the owner chose for it). Anything else
is a request: an agent's archive of any other asset, or its ask to remove a version's files (`spiffa request purge <slug>
<n>`, `request_cleanup`), waits in the Requests view, `http://127.0.0.1:7531/requests` locally or
`https://<remote address>/requests` on a paired device, until the owner allows or denies it there, as a project's
changed `spiffa.json` does; `spiffa requests` lists those waiting.

An archived asset stays archived, and its slug taken, until someone works on it again: a new version of it (an agent's
`publish_version` or `spiffa publish`, a draft too) brings it back to the list, as opening a code review again
(`spiffa open`) does, with an `asset.unarchived` event by whoever brought it back. The owner brings one back with Bring
back, under the asset list's Status filter's Archived, or:
```
curl -X POST -H 'X-Spiffa: 1' http://127.0.0.1:7531/api/assets/<slug>/-/unarchive
```

## Thumbnails and previews

The server makes thumbnails, models' stats, light copies of big models, gzip twins and note previews in its own queue
([*Thumbnails and previews*](data.md#thumbnails-and-previews)). Its tools:
- **The thumbnail tools.** `spiffa setup` ([*Setup and doctor*](commands.md#setup-and-doctor)), which `spiffa install` runs
  too, installs the pinned Node tools' packages with `npm ci`, again only when `derive/package-lock.json` changed;
  `make derive` in the checkout does the same, and `make release` does not. Without them, or with ones older than
  that file, every job fails at once, "run spiffa setup (in a checkout: make derive), then retry"; once they are
  installed, a restart queues those again. A binary outside a checkout unpacks the tools it holds into
  `SPIFFA_HOME/tools/derive`. `spiffa doctor` says which of the tools work here.
- **The browser.** Thumbnails of models, scenes' maps (`scene-map`) and note previews (a scene note's: `scene-shot`) are
  drawn in Spiffa's viewer, plain Three.js on SwiftShader, in the headless shell `SPIFFA_CHROMIUM` names, by default the
  one `spiffa setup` found to work and recorded, else the one the thumbnail tools' playwright-core installed for its own
  version (`~/.cache/ms-playwright/chromium_headless_shell-*`;
  the page's smoke tests use it too), which `spiffa setup` installs. Never in a render profile's look: that comes only from the owner's browser.
- **Caches.** The tools keep their caches in `SPIFFA_CACHE`, by default `~/.spiffa/cache`; it may be removed while the server
  is stopped. Tests and test servers use `SPIFFA_TEST_CACHE`, by default `~/.cache/spiffa-test/cache`, never this one.
- **Failures.** `curl -s http://127.0.0.1:7531/api/derivatives/<recipe>/<hash>` lists what a recipe made of a file, with
  its state and error; `curl -X POST -H 'X-Spiffa: 1' http://127.0.0.1:7531/api/derivatives/<recipe>/<hash>/retry` queues
  the failed ones again. A server started with `SPIFFA_DERIVE_LANES` (lanes separated by commas: `gltf`, `image`,
  `vips`, `browser`, `gzip`, `ffmpeg`, `transcode`, `build`) works only those lanes; without `vips` big pictures get
  no zoom tiles, without `transcode` videos no proxies ([*Media*](#media)).
- **Upright pictures.** A picture's EXIF orientation (a phone photo's) is read with its size (`files.ImageInfo`:
  JPEG, PNG eXIf, WebP, TIFF) and recorded as `meta.orientation`, its size upright as `meta.pixels`; its thumbnail,
  tiles, grid and regions are all cut from it upright (sharp's `autoOrient`), so notes, crops, the readout and agents'
  pixel words share one frame. Tiles, grid and regions are at rev 2 (`derive.UprightRev`): rev 1 cut them as stored.
  At start, the server records the orientation of each picture recorded before (`TurnPicturesUpright`): on a turned
  one, a note pinned in the stored frame (on its rev 1 tiles, on a WebP or TIFF, or by an agent) is moved upright,
  and so is a Screenshot pin on a panel that shows it; every note on it gets the upright size, and its rev 1 tiles,
  grid and regions are dropped, so none shows sideways. It runs in one write, after a snapshot of the database
  (`snapshots/spiffa-<time>-before-upright.db`, to undo a wrong turn), and logs per picture how many notes and pins
  moved and how many stayed. Notes are judged by when the picture's rev 1 tiles were done: when they were collected
  before the upgrade, notes on them count as drawn upright, so check the log's counts.
- **Zoom tiles (the `vips` lane).** A picture of role `image`, `variant:*`, `texture:*`, `render:*` or `reference`
  over 2048 px on its long side, over 4 MB, or turned by its EXIF orientation gets zoom tiles (`image-tiles`, `derive/tiles.mjs`, sharp's bundled
  libvips: nothing to install): its Deep Zoom pyramid in one zip of stored entries, tiles of 510 px with 1 px overlap
  (at most 512 px), WebP at quality 90 (alpha 100), served from the zip (`GET /api/tiles/{hash}/…`). The lane is its
  own, one job at a time at nice 10 within 10 minutes, so a big picture never holds up thumbnails. Measured 2026-12-12:
  a 4096² texture 2.6 s and 114 MB peak, a 6060 × 7640 sheet 4.0 s and 127 MB.
- **Regions and notes' crops (the `image` lane).** `image-region` (`derive/region.mjs`) cuts a part of a picture
  from the file itself, at most 4096 px on a side at native size or resized to at most 4096 on its long side: the 2D
  viewer's readout reads 256 px cells in the raw format, and is waited for up to 20 s at priority 30, ahead of
  thumbnails; a note on a picture gets its crop at priority 10 as it is written, a point's 512 × 512 at native size
  centred on it, a rectangle's padded by a tenth of its side (at least 64 px) at 1024 px on its long side
  (`internal/service/regions.go`). The crop is the note's preview, which agents get through MCP and `spiffa threads
  --images`. Measured 2026-12-12: a 256 px cell of the 6060 × 7640 sheet in 0.34 s, 87 MB peak.
- **Notes on pictures across versions.** Each `image` and `variant:*` picture gets a placement grid (`image-grid`,
  `derive/grid.mjs`): the picture fitted inside 512 × 512 as 8-bit RGBA. A note on a picture shown on another version
  is outdated when the two grids differ under its spot (a pin's box of 3 % of the picture, at least 3 × 3 cells; a
  rectangle; a Screenshot's panels on the asset) by a mean absolute difference over all cells and channels above
  `imageDiffMean` 2.0, or in any one cell's channel above `imageDiffCell` 24 (of 255; `internal/service/image_place.go`).
  Tuned on pairs of real art: a JPEG re-save stays current, a repaint is outdated
  ([measurements](notes/measurements.md#placement-grids)).
- **Notes on passages across versions.** Nothing is made for it: a passage is looked for in the text on a read, in Go
  (`internal/textmatch`, as Hypothesis anchors quotes). It is current where its start still holds the quote, or at the
  exact occurrence whose 32 code points of context before and after agree most; else moved to the best approximate
  match, with at most a quarter of its code points in errors (1 to 64), scored 50 for the quote, 20 each for the text
  before and after, 2 for nearness, and at least 0.75 similar to the quote; else outdated. The last 1024 placements are
  kept by thread and text (`textPlaces`), so a read of a text that did not change costs nothing.

## Media

Videos and sounds are read by the system's ffmpeg and ffprobe (8.0.1 on the local machine), never by the thumbnail tools:
- **The tools.** The `ffmpeg` and `ffprobe` that `spiffa setup` found to work, else the `ffmpeg` on the server's `PATH` and the
  `ffprobe` beside it, or the absolute paths `SPIFFA_FFMPEG` and `SPIFFA_FFPROBE` name. Spiffa installs neither. Without them every ffmpeg job fails at once, "ffmpeg is not
  installed: put it on the PATH or set SPIFFA_FFMPEG, then run spiffa setup", and is not tried again. The fix, on a machine without ffmpeg: an agent fetches a static linux-amd64
  ffmpeg build into `~/.cache/spiffa/ffmpeg/<version>/` and the unit is started with `SPIFFA_FFMPEG` and `SPIFFA_FFPROBE`
  naming its `ffmpeg` and `ffprobe`. Each lane stamps its failures with its own tools: the ffmpeg lanes with the first
  line of `ffmpeg -version`, read at start ("none" without ffmpeg), the other lanes with the thumbnail tools' lockfile and scripts.
  So a restart with ffmpeg found, or upgraded, queues again what failed under the old one, and only that.
- **The lanes.** `ffmpeg` runs the short jobs (stats, peaks, filmstrips, thumbnails, frames, spectrogram tiles and
  sound pictures) and `transcode` the long ones (video and sound proxies, and frame hashes), one job each at a time at
  nice 10, so a long proxy never holds up a frame.
- **What a video gets.** A file of a video type in the role `video`, `variant:*` or `reference` is queued with its
  `media-stats` (JSON: duration, the video's codec, size, turn, review rate, VFR and HDR, the sound's codec, rate,
  channels and EBU R128 loudness: integrated, range and true peak; 10 minutes), its `video-proxy` (60 minutes) and its
  `video-framehash` (30 minutes); the version's first `video` file gets the thumbnail (`video-thumb`) unless the
  version is a draft. The proxy is what every listener plays: H.264 yuv420p at the review rate, constant, no
  B-frames, a keyframe every 6 frames (so the page's median exact frame takes under 50 ms:
  [measurements](notes/measurements.md#exact-frames-and-scrubbing)), at most 1920 px on its long side, never scaled
  up, upright, an HLG or PQ source tone-mapped to SDR BT.709, AAC 192k, its index first. The review rate is the
  source's frame rate, or a variable-rate source's average snapped to the nearest standard rate, and the frames are
  renumbered on it. The frame
  hashes are the MD5 of each of the original's decoded frames at that rate, one a line, so a change of Spiffa's encoder
  never outdates a note. Once the proxy is made, its `video-filmstrip` (64 frames of 160 px in one JPEG) is cut from
  it. The thumbnail (256 px JPEG) is made from the original through the proxy's filters, and `video-frame` cuts a
  frame of the proxy as PNG by an exact seek to its start. A video also gets its sound track's `audio-peaks`, after
  its stats; a video without sound gets peaks of no channels.
- **What a sound gets.** A file of a sound type in the role `audio`, `mix:*`, `situation:*`, `variant:*` or
  `reference` is queued with its `media-stats` and its `audio-peaks` (JSON: max and min per bucket and channel, at
  most 2 channels, 200 buckets a second or fewer to stay within 120,000 buckets; 10 minutes). One over
  `SPIFFA_AUDIOCOPY_MIN` (16 MiB unless given), or of a type other than WAV, FLAC, MP3 and AAC (by its name: `.opus`,
  `.ogg`, `.m4a`), also gets an `audio-proxy` (FLAC, 48 kHz, 16-bit, at most 2 channels; 10 minutes, in `transcode`),
  which is its view, what a paired device loads. The page asks for spectrogram tiles, `GET
  /api/media/<hash>/spectrogram?tile=<i>&s=<seconds>` on both listeners (`s` a power of two from 0.5 to 64): each
  `audio-spectrogram` tile is 512 × 256 grey PNG, ffmpeg's `showspectrumpic` of the sound mixed to mono on a linear
  axis of 2048 rows, remapped in Spiffa to a pure log axis from 20 Hz to 20 kHz (or Nyquist), the last tile padded with
  silence. Each tile is drawn from one FFT window (4096 samples) and a column before its start, cropped away,
  so its first column is as bright as the rest and no line shows at a seam (a sound's start has silence before it). A tile asked for waits up to 15 s, then answers 202 with its state; a done one is kept by the browser for
  good. `audio-shot` is a range's picture for agents: 800 × 400, a waveform over the spectrogram of the range padded
  by a quarter of its length (at least 0.25 s), the range shaded and a band outlined; a range past the sound's end is
  cut at the end. A sound ffmpeg cannot read fails
  its stats and peaks at once with ffmpeg's words; a truncated WAV is read as far as its samples go.
- **Comparing two sounds.** `audio-compare` (2 minutes, in `ffmpeg`) tells whether a note's range of a sound is still
  the same in another version's sound, whose hash it is given: both are decoded mono at 48 kHz over the range and 10 s
  either side, as far as each sound goes (silence past its end, never decoded; a range past both sounds' ends is cut at
  the longer one's end), through the note's band when it has one (four cascaded 2-pole high-passes at its
  low, then four low-passes at its high, 48 dB an octave). The difference is the RMS of the two ranges' difference in
  dBFS, −200 for none. Above the tolerance, −60 dBFS, the range is looked for up to 10 s either way: the 10 ms RMS
  envelopes are cross-correlated, then the best shift is refined on the samples; a range with a flat envelope, such
  as a steady tone, places nothing, so it is never found elsewhere. The answer is `{"diffDb", "offsetMs"}`, the least
  difference and its shift (positive when the range sits later in the other sound). When the other sound's file is
  gone, never stored or collected after a purge, the comparison fails at once, "the other file is gone: <hash8>",
  and is not tried again.
- **What agents get.** Words, numbers and pictures, never sound. A note on a video or a sound without a Screenshot gets
  Spiffa's picture as its preview (`GET /api/threads/{id}/preview`), asked for the first time an agent or the page reads
  the thread: a `video-frame` of the first frame of its range, 1280 px wide, cut from the proxy once the proxy is made
  (1 minute, in `ffmpeg`; until then the preview is as the proxy is, which can take its full 60 minutes in `transcode`),
  or an `audio-shot` of its range (1 minute, in `ffmpeg`). `get_thread` and `list_threads` send it scaled to at most
  1568 px, and say "being made" until it is; `spiffa threads --images` writes `<id>-frame.png` or `<id>-sound.png`.
  Under a note on a sound comes its loudness from the file's `media-stats` on the version it is placed on, "Integrated
  −14.2 LUFS, true peak −1.0 dBTP on v4", or "being measured" while they are made. A frame or a picture that failed
  reads "Spiffa could not make it"; its row in `/api/derivatives` ([*Thumbnails and previews*](#thumbnails-and-previews)) says why.
- **Collection.** Proxies, filmstrips, video thumbnails and frames go once unused for 30 days, and a filmstrip with
  its proxy; the next read asks for the proxy again, and its filmstrip after it. A thumbnail is made from the
  original, so it outlives its proxy. Stats and frame hashes stay while their video does. Sound proxies, spectrogram
  tiles, sound pictures and comparisons go the same way; peaks stay while their file does.
- **Level matching.** Where a sound's integrated loudness is null (ffmpeg gives one even for a sound under its 3 s
  window, so this is rare), the listening room matches its level by its true peak − 10 dB, and its cell's tooltip
  says "Matched by peak: too short for LUFS" ([measurements](notes/measurements.md#sound-loudness-and-comparisons)).
- **The waveform.** The audio viewer draws its waveform with wavesurfer.js from the server's peaks
  (`page/src/media/Waveform.jsx`; [measurements](notes/measurements.md#the-waveform)).

Why these settings: [measurements](notes/measurements.md#video-proxies-hdr-and-frame-hashes).

## Captures

`spiffa capture` takes pictures of a version in Spiffa's 3D viewer, for agents and scripts
([*Capture*](commands.md#capture); the keys and `window.spiffaViewer` it drives:
[page/docs/automation.md](../page/docs/automation.md)). It runs `node derive/capture.mjs` of `SPIFFA_DERIVE` with
`SPIFFA_NODE`, on the server it starts when needed:
- **The local headless shell.** Without `--cdp` it launches `SPIFFA_CHROMIUM` (WebGL2 on SwiftShader) with a profile
  folder `spiffa-browser-*` in its `TMPDIR`, and closes the browser and removes the folder when it ends, also on Ctrl-C.
- **A GPU browser.** `--cdp ws://…` draws in the browser at that DevTools address: it opens a context of its own and
  closes only that, so the browser runs on as it was. Start that browser before taking any lock its users share; an
  address that does not answer fails at once, "no browser at <address>: …".
- **Time.** `--timeout SEC` (120 unless given) bounds the page: a view not ready by then fails naming the state it is
  in (`loading`, …), and so does a server or browser that takes the connection and never answers ("was not ready
  after 120 s: loading: …"). A page that was ready and then runs out of time in a shot says which call ("ran out of
  time after 120 s in shot front's capture(), after the page was ready: ready"). With `--copy NAME` and no done build of that copy, the build it asks for, or the one of that copy
  queued or running, is waited for within the same number of seconds first; then it fails naming `building` (with how
  the build stands) or `build-failed` (with its error).
- **Failures write nothing.** Every picture is taken before any is written. A panel in a failing state
  (`model-failed`, `purged`, `device-lost`; a draw the GPU refused is `model-failed: Couldn't draw this view (The GPU
  refused a draw …)`, and `--measure` gives it no time), a look drawn in Three.js in place of the one asked for (no build, being
  built, build failed) or a page not ready in time ends with capture.mjs's line on stderr, exit 1, no picture, and no
  folder that `--out` made. A browser gone (the GPU browser closed) fails a capture with that one line too; gone only
  after the pictures were written, it leaves a warning and the capture stands.

Judge a look that draws with WebGPU through a GPU browser (`--cdp`): the local headless shell draws WebGL2, which
hides WebGPU-only failures ([measurements](notes/measurements.md#looks-on-a-gpu)).

## Uploads

Files the owner picks or drops go to Spiffa by tus (resumable uploads) at `/api/uploads`, locally and
remotely, owner only. A dropped request (Wi-Fi to LTE, a locked screen, a reload) resumes from the bytes that arrived, also
after a server restart: partial uploads wait in `~/.spiffa/tmp/uploads/` (`<id>`, `<id>.info`, `<id>.lock` while a
request writes, `<id>.stop` when another request asked that one to stop), which the server makes as it starts and never
clears. Garbage collection removes an upload once none of its files has changed for 24 hours (`spiffa gc` counts them as
"partial uploads"), unless a request holds its lock: the collection takes the lock without waiting, so a request still
sending bytes keeps its upload however old its files look, and is never asked to stop. A lock a dead server left is
taken over. A lone `<id>.info`, `<id>.lock` or `<id>.stop` goes the same way after 24 hours. One request carries at most 64 MiB; a file may
have at most `SPIFFA_UPLOAD_MAX` bytes (default 4000000000, 4 GB; health's `uploadMax` tells the page). Once every byte
is there the file is hashed and renamed into `blobs/` within the request that sent the last bytes, whose answer names
it (header `Spiffa-Blob`). When that store fails the answer is a 500, the log has `storing upload <id>: <why>`, and the
upload stays in `tmp/uploads/` for garbage collection; the page deletes it and uploads the file afresh.

The page sends a file in pieces of 50 MiB locally and 16 MiB remotely (`page/src/uploads.js`), the first
piece with the `POST` that makes the upload. Storing a finished upload (hash, `fsync`, rename) takes seconds even for
4 GB, inside the request's 2 minutes ([measurements](notes/measurements.md#uploads)).

## Garbage collection

The server collects garbage 10 minutes after it starts and then every 6 hours: files nothing references a day after
they were stored, stale thumbnails, previews and profile builds, old pairing codes and the feedback held for idle agent
sessions; after each collection it hashes up to 2 GiB of the stored files again (the scrub), and marks and logs a file
whose bytes changed or that is gone ("blob <hash> is corrupt: …"), which it keeps as it is. The thumbnails and previews it drops
once unused for 30 days, as they are made again when asked for: thumbnails, zoom tiles (`image-tiles`), regions and
notes' crops (`image-region`), model shots and thumbnails, scene maps and shots, light copies, gzip twins, videos'
proxies, filmstrips, thumbnails and frames, and sounds' proxies, spectrogram tiles, pictures and comparisons
([*Media*](#media)). A model's
stats, a picture's placement grid, a video's or a sound's stats and peaks, and a video's frame hashes stay while their
source does. A text in git has no blob to collect: its versions'
commits are kept by refs ([*Where data lives*](#where-data-lives)). `spiffa gc --dry-run` says
what a collection now would remove (anyone's, as it changes nothing), `spiffa gc` collects now (the owner's), both on the local machine. `spiffa purge ASSET N` purges
version N's files: the next collection a day on removes them, and the version, its threads and its verdicts stay. What
is kept, and for how long: [*Garbage collection*](data.md#garbage-collection).

## Profile builds

A render profile the owner registered with `--build` is built by the server's build lane, one build at a time
([*Render profiles*](profiles.md)). Anyone may ask for one, agents too:
```
spiffa profile build mygame                     # the default arguments, as registered (--arg copy=main)
spiffa profile build mygame --copy try-sway     # another copy: --copy NAME is --arg copy=NAME
spiffa profile list                             # each profile's newest done build of its default arguments
spiffa profile builds mygame                    # its builds, the newest first: queued behind N, running for M s …
spiffa profile retire oldlook                   # a profile of no project, from before projects: no longer listed, its builds kept
curl -s http://127.0.0.1:7531/api/profiles/mygame/builds?limit=5   # the newest builds, with state, error and logUrl
spiffa publish char-06 --file model=char.glb --profile mygame --copy try-sway   # waits for a build of try-sway, then publishes
```
- **What it reads.** The profile's folder is copied when the build is asked for, into
  `~/.spiffa/tmp/build-<id>/src`: every file but the output folder; each `.git` (a repository's folder, or a worktree's
  file), so the build's `git` sees no repository; and `node_modules`, which is a link to the folder's own. Spiffa never
  writes in the folder; an edit made after asking never gets into that build. Ask again to build it:
  a build of the same arguments that is still queued then runs on the newer copy (the answer is that build), and one
  that is already running gets a new build queued behind it.
- **What it runs.** The registered command, split into words but never run by a shell, with its `{NAME}` arguments
  filled in, in the copy, at `nice 10`, with `PATH` = `SPIFFA_BUILD_PATH` and `TMPDIR` = `build-<id>/tmp`. Spiffa sets no
  variable of its own and expects no file of its own: the build is the user's.
- **The log.** Each build's `build.log` (the copy, the command line, what the command printed, and what failed) is
  kept with the build: `logUrl` in `GET /api/profiles/<id>/builds/<build>`, or
  `http://127.0.0.1:7531/api/blobs/<log>?name=build.log`. Of what the command printed it keeps the first MiB and the
  last MiB, with "… N bytes left out …" between them. A failed build says "the build failed (exit N): see the log",
  "the build timed out after N s: see the log" (the profile's timeout, `timeoutSec` in the project's `spiffa.json`, 1 to 1800,
  default 900, for the command and the storing together), or that it wrote no output folder or no entry module.
- **Restarts.** A build the server stops, or kills, is built again when the server starts, from the copy taken when it
  was asked for; the copies of queued builds are kept, every other `build-*` folder is removed. A build the server
  went away in the middle of twice (killed or crashed, not stopped) fails instead, "stopped mid-build twice: the build
  may take the server down; look at its log, then build again". A build that finds the disk full goes back to the
  queue, and the lane waits 5 minutes before the next: Spiffa's own write for it refused for want of space or quota, or
  its command saying ENOSPC or "no space left on device" while `~/.spiffa/tmp`'s disk has less than 256 MiB free with
  the build's output and scratch removed. With more room the command failed on its own (Node's "ENOSPC: System limit
  for number of file watchers reached" is no full disk), and the build fails.
- **Publishing with a build.** A version names a profile's exact build. Without a done build of the arguments asked
  for, a publish is refused in words that say whether one is queued or running ("wait for it"), the last one failed
  (its error and the last 20 lines of its log), or there is none ("build it first"). `spiffa publish --profile` waits for
  the build that is queued or running, else asks for one and waits, then publishes with it; it never queues a second
  build behind one that runs. Every 30 seconds it says how the build stands (queued behind N, running for M s, waiting
  for disk room), and after 45 minutes it stops: "the build is still <state>: spiffa publish again once it is done
  (spiffa profile builds <id>)".
- **Turning it off.** A server started with `SPIFFA_DERIVE_LANES` without `build` (for example
  `SPIFFA_DERIVE_LANES=gltf,image,gzip`) refuses every build, "the build lane is off on this server", and takes no copy;
  builds it finds queued stay queued, with their copies, until a server with the lane runs.

## A project's spiffa.json

A project's settings are its `spiffa.json`, at the root of its repository
([*Projects and spiffa.json*](projects.md)): its handle, where its `assets.json` is, the use rules for new entries, its
publishing folders, scene styles, render profiles and the guide for its agents. Every field is optional.

- **Changing them.** Commit the change on the main checkout's branch. Spiffa reads the file as committed at HEAD, never
  an edit not committed, and never writes it; the guide and the scene styles it names are read as committed in their
  own repositories.
- **Allowing them.** The next call that names the project after HEAD moved, or `spiffa project check`, files one
  request, "<handle>: settings changed", in the Requests view, with the old and the new snapshot and what the new one
  widens (new folders; new or changed profile commands). Allow makes the new snapshot the project's settings; until
  then the approved ones apply, whatever the files hold. Deny keeps them, and that exact change is not asked about
  again. A newer commit replaces the pending request.
- **When it cannot be read.** Bad JSON, an unknown field, a guide not committed, or a main checkout moved away files
  nothing and fails no call: the approved settings stay, and `spiffa project check` prints why, as
  `<handle>: spiffa.json: <error>`, until a commit fixes it.

### Its assets.json

A project keeps the list of its assets, each under a permanent UUID, in `assets.json` at the root of each checkout (or
the path its `spiffa.json` names). It is the team's file, shared through the repository; nothing of it is kept in
`~/.spiffa`. The full rules: [*A project's `assets.json`*](data.md#a-projects-assetsjson) and the sections after it.

- **What Spiffa reads.** Every 2 seconds the server reads the file of every checkout of every project it knows, and every
  30 seconds it lists the checkouts again (`git worktree list`). The main folder's entries are bound to Spiffa assets by
  id, so an entry a teammate adds appears as an asset with no versions yet, and a rename in the file renames nothing in
  Spiffa. The asset page shows the main folder's entry, and beside it what other branches hold that differs.
- **What Spiffa writes, and where.** Only on the owner's acts in Spiffa: approving a version (the entry becomes `accepted`
  and its version goes up by one), changing an entry's use on the asset page, marking or unmarking a reference picture,
  and a decision an agent writes when the owner asks for one with *Make a decision* (the owner may delete a decision).
  Spiffa writes the checkout the version was published from while that folder is there and on the same branch, else
  another checkout on that branch, else the main folder. An approval whose checkout has no file while another has one
  (a branch cut before the file came) writes the main folder's file, else the one that has it, and says where it went;
  the asset page shows that, or a write that failed, as a toast. It changes only the entries concerned and keeps the
  rest of the file byte for byte, and touches no other file but a reference picture under `referencePath`.
- **Spiffa never commits.** It never stages, commits, switches or creates a branch. Each write tells the agent
  "assets.json updated in <folder>: commit it with your work", and agents commit the file with their own work. What is
  committed and shared stays the team's choice.
- **The first fill.** A project without the file gets its first one through a request: an agent plans it
  (`spiffa assets init FOLDER --dry-run`), naming the old prefixes to strip from slugs with `--strip`, such as
  `--strip old-,draft-` (none unless given), and its dry run lists the prefixes, the entries, the merges (one object's
  assets under two stripped prefixes, such as `old-chair` and `draft-chair`, become one entry `chair`), the assets kept
  under their full slug, and those left out (parts, code reviews and test assets). The request waits in the Requests
  view with the entry counts, the prefixes and each merge, for the owner to confirm. Allow writes
  the new file into the checkout the agent named, which the owner then commits; when the project's assets changed since
  the request was filed, Allow refuses it and the request stays pending, to deny so the agent can ask again. Once any
  checkout has the file, committed or not, a fill is refused in every checkout. A fill whose file was discarded, so
  that no checkout has it, does not block the next: that one clears the entry ids the first left on the assets.
- **Which use a new entry gets.** The project's `spiffa.json` gives its use rules (`useRules`, for example `char-*` to
  `game`, `ref-*` to `reference`): the first rule that matches gives a new entry its use, else `game`. The allowed rules
  apply.
- **"Not committed yet".** An entry is marked so when it differs from the same entry in the file at its checkout's last
  commit, or is not there. It goes once the agent commits the file; Spiffa only reads git to tell.
- **The hash warnings.** An accepted entry lists the repository files the build uses. When one of them, as committed in
  a checkout, is not the file of the version the entry's number maps to, the asset page warns, for example
  "models/char.glb is not v8's model", until an agent commits the right bytes.
- **A file Spiffa cannot read.** A file with merge markers or other broken JSON is shown on the asset page with its line,
  the main folder's under the entry and another branch's among the other checkouts' lines; Spiffa writes nothing to it,
  and an approval still records its verdict.

## Where data lives

`~/.spiffa` (`SPIFFA_HOME`): `spiffa.db` (SQLite with its `-wal` and `-shm`), the files of versions in
`blobs/sha256/ab/cd/<hash>`, unfinished uploads and profile builds' copies in `tmp/`, database copies taken before
migrations in `snapshots/`, agents' tokens in `agents/<agent>.token`, the agents' skill in `skills/spiffa/`,
`install.json` and `server.log`. Code reviews and texts in git also keep refs
`refs/spiffa/<asset id>/v<n>` in their repositories (a text's in the checkout's git common dir, so they outlive the
worktree it was registered from), so old versions' commits stay; archiving the asset deletes them, Bring back writes
them again. A text in git is read from git at each version's commit, never copied into the store; a commit that deletes
or renames the file makes no version, and the asset's `meta.gitGone` names that commit until the file is back. Spiffa writes only `refs/spiffa/*`.
Uninstall leaves all of it. Every file and setting: [*Where data lives*](data.md).

## Updating after a rebuild

```
cd <checkout>/spiffa && make release
```
In a checkout that has never built the page (a new clone or worktree), run `cd page && npm ci` there once first: without
it `make release` stops at the page build with `tailwindcss: not found`, before it changes anything.
`make release` builds the new `dist/spiffa-linux-amd64` into a temporary file beside it and renames it over the old one,
so a build that fails leaves the old one, and the links to it, as they were; and when `~/.local/bin/spiffa` links to that file it runs
`systemctl --user try-restart spiffa.service`, so the unit runs the new build at once ("spiffa.service runs
dist/spiffa-linux-amd64: restarted on this build if it was running"). A quick tunnel is not restarted, so paired devices
stay paired.
On macOS run `spiffa install` after it, which starts the server on the new program; Windows without WSL and every system's steps are in
[*Update*](install.md#update).
A build from another checkout takes over only after `install` run by that build, which points
`~/.local/bin/spiffa` there and restarts `spiffa.service`.

The first start of 0.2.0 runs migration 00054 (projects), after copying the database into
`~/.spiffa/snapshots/spiffa-<UTC time>.db`, as every start with migrations to run does: slugs, aliases, code reviews and
profiles become each project's, each project gets its handle, and the profiles registered before are kept, unclaimed,
for a project's `spiffa.json` to claim. A project that claims one takes it, with its builds, from every other project:
their versions that name it show the fallback look, and those pinned to one of its builds open without its title. To go
back, stop the server and copy that snapshot over `spiffa.db` (with no `-wal` or `-shm` beside it) before starting the
older build.

0.2.0 also drops two machine settings. `SPIFFA_SCENE_STYLE` is no longer read: each project names its scene styles in
`sceneStyles` of its `spiffa.json`. And `SPIFFA_ROOTS` no longer defaults to Spiffa's cache and the temporary folder:
unset, it names no folder, so a project publishes only from its checkouts and the roots its allowed `spiffa.json` gives.
The server logs a warning at start for each (`warning: SPIFFA_SCENE_STYLE is set …`, and `warning: SPIFFA_ROOTS is not
set …` naming the projects with no allowed settings). After the update:
1. delete the `SPIFFA_SCENE_STYLE=` line from `~/.spiffa/spiffa.env` and commit `sceneStyles` (the style file's path) in
   each project's `spiffa.json`;
2. for folders every project publishes from, such as a shared render folder, set `SPIFFA_ROOTS` in `spiffa.env`; for a
   project's own output folders, commit `roots` in its `spiffa.json`;
3. restart the server, allow each project's settings request on the Requests page, and check the log for warnings left.

**Dev builds keep off the installed server.** A dev or test run sets its own `SPIFFA_HOME` and `SPIFFA_PORT`, and with
remote access on `SPIFFA_REMOTE_LISTEN` and `SPIFFA_TUNNEL_METRICS`, for example
`SPIFFA_HOME=/tmp/spiffa-dev SPIFFA_PORT=7631 dist/spiffa-linux-amd64 open`. A dev build of a newer
version on the default home and port would replace the unit's server and migrate its reviews. Why:
[*Dev and test runs keep off the installed server*](development.md#dev-and-test-runs-keep-off-the-installed-server).

## Agent connections

How to connect a client, see that it works and disconnect it is in [*Connect your agent*](agents.md), with what each client
gets and where.

- **Spiffa's tools are approved** in Codex (`default_tools_approval_mode = "approve"`) and trusted in Gemini CLI (`--trust`).
  They touch only Spiffa and files in the allowed folders ([*Publishing folders*](projects.md#publishing-folders)).
  Without it `codex exec` refuses every Spiffa tool, and an interactive session asks before each call.
- **What you changed stays.** Installing again rewrites an entry, table or hook that is still as Spiffa wrote it, and
  leaves one that you wrote or changed. An approval line you deleted from Codex's table stays deleted, and `install` says
  that Codex is connected by an entry you changed.
- **What you left out stays out**: a client you disconnected, a hook with `--no-hook`.
- **One that failed** is named by `install`, stops nothing else, and is tried again by the next one.

Non-interactive runs that worked end to end (with Claude Code 2.1.331 and Codex 0.155.1), run from a checkout
of a repository, `<checkout>`, inside the allowed folders. First an agent publishes a file and lists the threads that
await it:
```
cd <checkout>
claude -p "Use the spiffa MCP tools: publish <checkout>/README.md as text asset spiffa-selftest with note 'self test', then list awaiting threads for it." --allowedTools "mcp__spiffa__*"
```
Then the owner starts a thread on it, on the page or through the API:
```
curl -s -X POST -H 'X-Spiffa: 1' -H 'Content-Type: application/json' -d '{"body":"Which file is this?"}' \
  http://127.0.0.1:7531/api/assets/spiffa-selftest/-/threads
```
and the agent answers it:
```
claude -p "check Spiffa for spiffa-selftest and answer the thread" --allowedTools "mcp__spiffa__*"
```
The same two runs in Codex:
```
env -u CLAUDECODE codex exec -c 'mcp_servers.spiffa.default_tools_approval_mode="approve"' -C <checkout> -s read-only "Use the spiffa MCP tools: publish <checkout>/README.md as text asset spiffa-selftest with note 'self test (codex)', then list awaiting threads for it."
env -u CLAUDECODE codex exec -c 'mcp_servers.spiffa.default_tools_approval_mode="approve"' -C <checkout> -s read-only "check Spiffa for spiffa-selftest and answer the thread"
```
- `claude -p` runs inside a Claude Code session too. `--allowedTools "mcp__spiffa__*"` lets it call Spiffa's tools and
  nothing else, so it runs no shell command: the project of a new asset is any folder of the checkout (its working
  directory), which the server reads the git common dir of, so a worktree, the root and a subfolder are one project.
- `env -u CLAUDECODE` keeps a `spiffa` command that Codex runs, started from inside Claude Code, from running as
  `claude-code`.
- `codex exec` runs with the approval policy `never`, which refuses every MCP tool call that is not approved ("MCP tool
  call requires approval, but approval policy is never"). Without the approval line in the table each run needs
  `-c 'mcp_servers.spiffa.default_tools_approval_mode="approve"'`; install writes that line (above).
- The self-test asset is archived afterwards:
  `curl -s -X POST -H 'X-Spiffa: 1' http://127.0.0.1:7531/api/assets/spiffa-selftest/-/archive`.

## Desktop app

What the app shows, which Spiffa it starts, its tray, links and log, and how to install it:
[*The desktop app*](desktop-app.md). Building it: [*Building the desktop app*](desktop-app-build.md).

## Uninstall

```
spiffa uninstall
```
It stops Spiffa, whoever started it, and removes what `install.json` lists while it is still as written: the links, the
services' files, the Windows task, the agents' MCP entries, hooks and skill links, and the `.wslconfig` lines
([*Uninstall*](install.md#uninstall) has each system). The files it
edited come back byte for byte around its part; `*.spiffa-backup` copies and `~/.spiffa` stay.

## Checks

In the checkout:
```
make check                          # the leak scan, vet-cross (go vet for Windows, macOS and Linux on arm64), the page build, its unit tests, the thumbnail tools, gofmt, go vet, go test -race ./...
node page/tests/assets.smoke.mjs    # the asset list in headless Chromium (ports 7741-7743)
node page/tests/asset.smoke.mjs     # the asset page and pairing a device remotely (ports 7751-7753)
node page/tests/review.smoke.mjs    # the asset page's drafts, composers, thread links and heading (ports 7744-7746)
node page/tests/build.check.mjs     # the page build: three only in the lazy 3D chunk, the KTX2 transcoder's folder
node page/tests/model.smoke.mjs     # a model's Review tab drawn in 3D, KTX2 and meshopt, caching (ports 7760-7762)
node page/tests/viewer.smoke.mjs    # the 3D viewer: views, ortho, its address, load states, spiffaViewer, profiles, settings and build states, stats, UV layout, light copies remotely (ports 7766-7768)
node page/tests/host.smoke.mjs      # the viewer as a host: a content that is no model through its adapter, map controls, moved pins, its overlay, a gizmo (ports 7812-7814)
node page/tests/scene.smoke.mjs     # the scene viewer: Map and 3D, named cameras, layers, the seed strip, the readout, a missing draw list, capture mode (ports 7803-7805)
node page/tests/scene-notes.smoke.mjs # scene notes: pins, spans, areas, Map marks, Adjust on a prop, Screenshot, a compare panel's pin, Go to view, moved and outdated notes (ports 7806-7808)
node page/tests/remote-tls.smoke.mjs # direct mode over its self-signed HTTPS: pairing, a comment, live updates, an upload, polling when the socket is refused (ports 8180-8182)
node page/tests/pending.smoke.mjs   # an approval held for a branch, the panel's note and tooltip, spiffa assets pending and pick, done at the merge (ports 8158-8159)
```
The smoke tests run a server of their own on their own ports and home, never the installed one. Their ports,
7741-7753 and from 7760 up, are fixed and no Go test uses them: the Go tests listen on ports the OS gives
(`127.0.0.1:0`, read back; the CLI tests let such a port go and start their `spiffa` on it), from its ephemeral range
(32768-60999 on Linux), so two `make check` runs, in two worktrees, and a smoke test can run at once. They take
playwright-core from `derive/` (`make derive`; `PLAYWRIGHT_CORE` names another) and the browser from `SPIFFA_CHROMIUM`,
by default the headless shell that playwright-core installed for its own version.
Their screenshots go to `page/tests/out/`, to be looked at against `page/docs/ui-spec.md`.

To check the installed server: `spiffa doctor`, `systemctl --user is-active spiffa` (in quick-tunnel mode `spiffa-tunnel`
too), `curl -s 127.0.0.1:7531/api/health` (`"ok":true`, and how remote access is), `systemctl --user show -p NRestarts spiffa`
(it should not grow), `schtasks.exe /Query /TN "Spiffa WSL" /V /FO LIST`, and `schtasks.exe /Run /TN "Spiffa WSL"` once,
after which the same query shows `Last Result: 0`.
