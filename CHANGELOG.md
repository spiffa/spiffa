# Changes

What changed in Spiffa's releases from 0.2.1 on, newest first, for the people and agents who run, update or change it;
what 0.2.0 changed for an update is in [*Updating after a rebuild*](docs/operations.md#updating-after-a-rebuild). The
overview is in the [README](README.md).

## 0.3.0

The first release with a download: [the Windows installer](https://github.com/spiffa/spiffa/releases/tag/v0.3.0),
`Spiffa_0.3.0_x64-setup.exe`, which carries the desktop app and the `spiffa` command and sets Spiffa up. On macOS and
Linux you build Spiffa from source ([docs/download.md](docs/download.md)); a signed macOS app comes in a later release.

- Scenes are generic: props placed on a terrain, along an optional path (a corridor, a river, a track, a street). The
  draw list format is `spiffa-scene/3`: the path is `path: {points, distances, width}`, and a scene without one works
  fully. A note's spot is its point, what it is on and the prop nearest it (`near`), and on a scene with a path its
  place along it (`path: {along, side, fromEdge, above}`); a style's places along it are `{"path": …}`, and the file
  role of a project's own data behind a draw list is `data:<key>`. Spiffa reads no earlier format: a project converts
  its stored scenes once ([*Scenes and scene styles*](docs/scene-styles.md)).
- The website, made from these docs: [`docs/development.md`](docs/development.md#the-website) tells how it is built, checked,
  previewed and published, and how its demo clips are filmed.
- The Go module is `github.com/spiffa/spiffa`.
- Spiffa names its author and contact: `NOTICE`, the README's *Author and license*, `CONTRIBUTING.md`, `SECURITY.md`
  (an email fallback), the packages' author, repository and homepage, and the Windows installer's publisher.
- `spiffa` help says where reviews stay and that remote access lets in only paired devices; the installed web app
  describes all of Spiffa.
- The measurements behind the defaults are in `docs/notes/measurements.md`.
- `make check` starts with a leak scan (`make leaks`).
- In WSL, `spiffa open` and `spiffa compare` open a page that does not go to the Spiffa app in Windows' browser; until
  now it opened nowhere, without a word, unless `xdg-open` was installed. On every system, when nothing opens a page,
  they say which address to open.
- `spiffa install` installs the program it is run as, with no checkout needed, and leaves a `spiffa` that is on the
  `PATH` already as it is. It writes systemd units only where systemd has a session of the user's, and the Windows task
  only in WSL; `--no-service` leaves both out. The server's service gets a `PATH` with the folders of the
  programs it runs (git, node, ffmpeg …), wherever install finds them, and none of the window's others.
- On macOS `spiffa install` runs the server as a LaunchAgent, `com.timokorkalainen.spiffa.server`.
- A video's thumbnail is made by any ffmpeg, Homebrew's among them, which writes no WebP. An HDR video needs one built with
  zimg, such as Homebrew's `ffmpeg-full`; with another, the video says so.
- On Windows itself, without WSL, `spiffa install` puts the program's folder on your `PATH` and makes the task `Spiffa`,
  which starts the server at log on. `spiffa uninstall` finds a Windows task in any language of Windows.
- A comment, a reply or a line comment that was sent leaves its box every time, also in another tab or on another
  device that shows its draft. Until now a comment written in Conversation right after the page opened could stay in
  "Add a comment" and be sent twice. A draft cancelled just before the page is left no longer comes back.
- Node, ffmpeg and ffprobe are found on the `PATH`, and the headless Chromium is the one the thumbnail tools'
  playwright-core installed, unless their `SPIFFA_` settings name others. `SPIFFA_ROOTS` and `SPIFFA_BUILD_PATH` are
  separated as the system's `PATH` is.
- `spiffa setup` installs what thumbnails and previews need, the npm packages of the thumbnail tools and the headless
  Chromium, and only what does not work yet; `spiffa install` runs it last, and starts the server once when there was
  nothing to download. `spiffa doctor` says what works on this
  machine, what does not and what to do.
- `spiffa setup` notes the Node.js, ffmpeg and ffprobe it finds for the server, which used to look on its service's `PATH`
  alone, so that one only your window had made no thumbnails. `spiffa doctor` judges what the server uses, and says where
  your window finds something else; a service that is stopped, or that fails and is started again and again, is not ok.
- A thumbnail that could not be made because a tool could not start, such as a Node.js that an update removed, or a browser
  that is gone or lacks a library, is made once the tool works again; it used to stay missing until you asked for it.
  `spiffa capture` names the library a browser lacks, as `spiffa doctor` does. A release with other scripts of the
  thumbnail tools tries once more what the ones before failed at.
- `spiffa setup` restarts the service that runs the server, whichever copy of Spiffa you run it with, and says when Spiffa
  does not come back.
- Two Spiffas in one log-in session, such as one with another `SPIFFA_HOME`, keep off each other's service: `install` and
  `uninstall` of one used to restart, or stop and disable, the `spiffa.service` of the other. So does turning remote
  access on or off: where the other one's service has the name, the server runs the quick tunnel itself. A home
  that you moved takes its service along at the next `spiffa install`.
- A copy of `SPIFFA_HOME`, as a backup is, leaves the first one's install alone: its `uninstall` used to remove the link
  `~/.local/bin/spiffa` that the first one's service runs, the agents' entries and the Windows task. It says what it left
  and whose that is.
- `spiffa install` from another program beside another Spiffa's `~/.local/bin/spiffa` goes on, and says whose that link is;
  it used to stop there and tell you to move it.
- `spiffa install` starts the server again when its program was replaced by another of the same version.
- `spiffa install --take-service` takes the service over from the empty Spiffa that a log-in made in the folder you moved
  your home from.
- `spiffa.service` gives the server 10 minutes to stop, so that systemd does not cut a migration of a big database short
  after 90 seconds, and launchd not after 20; `spiffa install` restarts the server once for it, and leaves the tunnel as
  it is. A server that hangs ends by itself a minute after it was asked to. `spiffa stop` says what it waits for, and
  returns once the server's process has ended.
- The desktop app starts the Spiffa on Windows itself as well as the one in WSL, and goes to the port your Spiffa has. It
  leaves one that you stopped with `spiffa stop` stopped until you open the app's window or press its **Start**, and never
  starts a WSL that you shut down by itself. A link that comes while Spiffa starts has it started again when that start
  fails. `spiffa open` hands it only the pages of the Spiffa that it shows; those of another open in the browser.
- The app's own pages have the review page's look, in light and dark. Where Spiffa is not set up, an app that carries the
  `spiffa` command has a button **Set up Spiffa**; where it does not start, the page says why in a sentence, what to do,
  such as how to give Spiffa another port, and has **Try again**. Where Windows does not say whether Spiffa runs in WSL, the
  app says so, and offers to set up a Spiffa on Windows only as the second choice.
- The macOS app can carry the `spiffa` command, puts it on the `PATH` and sets Spiffa up with it at its first start; nobody
  has run it on a Mac yet. The Windows installer can carry the command too and set Spiffa up with it.
  An update closes the app and replaces the command also while agents run it; their connections go on with the new
  Spiffa. It keeps your reviews, settings, agents, remote access and its address, also when its window is clicked through;
  `spiffa stop --keep-tunnel` stops Spiffa that way.
- Only a newer Spiffa replaces a running server. An older one, such as the `spiffa mcp` an agent still ran after an
  update, used to replace the newer server with its own, which then opened the newer database. Its commands go on with
  the newer server now, and a server does not open a database that a newer Spiffa has changed: it says which version did,
  to install that one again, and how to go back to the older one, losing what was done since.
- `spiffa install --no-service` on Windows itself removes the log-on task that an earlier `spiffa install` made.
- A Spiffa that takes long to start, as after an update on a slow disk, is known as one: commands wait for it, where after
  10 seconds they said that another program held the port, agents' calls do too, and `spiffa stop` ends it, for good: what
  waited for it ends too, and says so. A service that fails as it starts is told at once.
- A server that you stop ends well also when a request was still under way, or a browser kept a connection open: it ended as
  one that failed, which `spiffa doctor` then said on Linux, and macOS started the old server again. Its log says what it
  cut.
- An agent's call right after Spiffa restarted goes to the new server; it could go to the one that was ending, and fail
  with "EOF".
- [docs/install.md](docs/install.md) goes through installing, updating and uninstalling on Linux, in WSL, on Windows without
  WSL and on macOS, and [docs/operations.md](docs/operations.md#start-stop-status) has start, stop and logs on each.
- `SPIFFA_HOME` may name the home through a link. So may whatever names a folder that agents publish from: a project or a
  folder of `SPIFFA_ROOTS` behind a link, as in a home folder on another disk or a Mac's `/tmp`, is published from by both
  its names, where one of them was refused as outside the allowed folders. A link that leads out of it still is.
- A capture or picture that fails says why; on Windows it could say "EBUSY" instead, of the browser's folder it removed.
- No page of another site can read Spiffa's data, or have it look into a folder: what browsers say of where a request comes
  from is checked for reads as for writes. On Windows a network folder is opened only when you made it a project, or named
  it in `SPIFFA_ROOTS`, and neither an agent nor a repository's `spiffa.json` gets one opened by its name.
- Spiffa's tests now run on Windows itself, which found and fixed there: a junction in a folder agents may publish from
  that led out of it was followed; a checkout's folder had two names, one with slashes; stored files could not be
  collected while Spiffa served them.
- A thumbnail or preview whose bytes were stored before, and were collected at that moment, is made; it used to fail for
  good. Two videos compared no longer log an error while the second one loads.
- `spiffa install` leaves remote access off, and no longer needs cloudflared: `--remote quick-tunnel`, `url` or `direct`
  turns it on, and `--remote off` takes the quick tunnel's service away. The choice is in `spiffa.env`, where the server
  and the CLI both read it. An update keeps the quick tunnel it finds, running and at its address.
- Remote access is one press in Devices: **Turn on remote access**, and the pairing code is on the screen. No account, no
  terminal and no settings; Spiffa brings Cloudflare's cloudflared when there is none, and runs it on macOS and Windows
  too. `spiffa pair` asks and does the same, `spiffa remote quick-tunnel` and `off` do it by name, and turning it off cuts
  every paired device off at once. Only you can, on the local machine.
- Devices says that remote access is on, at which address and what that means, and answers by itself: a device that
  scanned the code is in the list at once, and a code that was used or ran out gives way to a button for another. The
  code shows only once its address can be found from the internet. What fails is told in plain words, and the guide,
  [Remote access](docs/remote-access.md), is in Spiffa itself, at `/docs/remote-access`.
- While remote access is on, the device icon at the top of every local page has a dot, and says so.
- `spiffa stop` ends the quick tunnel too where no service runs it. An agent can no longer set how other devices reach
  Spiffa, or which folders agents may publish from (`SPIFFA_ROOTS`), by its environment: `spiffa install` refuses it, and a
  server it starts goes by `spiffa.env`.
- `spiffa stop` and turning remote access off work also when a line of `spiffa.env` does not read; they name it.
  `spiffa doctor` says how remote access is, and what to do when it does not work.
- [Remote access](docs/remote-access.md) is a full guide now: what it means for someone who has never heard of it, the three
  ways in with recipes for Tailscale, Caddy, nginx, a named Cloudflare tunnel and certificates, firewalls, WSL 2, and what
  to do about each failure.
- A paired device that was not used for 60 days pairs again.
- The pairing screen, and what Spiffa says before it turns remote access on, tell what a paired device can do: nearly
  everything you can, not only see and comment.
- Turning remote access off, and `spiffa stop`, end this Spiffa's tunnel whatever its settings and its service's files say by
  then, also when `SPIFFA_PORT` was changed meanwhile, or `install.json` lists no service, as after a backup was restored. A
  tunnel of another Spiffa on the same machine is never taken for this one's: where one still answers that may be, it says so.
- `spiffa uninstall` stops Spiffa, whoever started it. It used to leave a server running that no service ran.
- `spiffa stop` asks nothing of a program on Spiffa's port that does not name this home.
- If you update from a version before this one, run `spiffa install`. Until then remote access is off, and no device is
  revoked by that. `SPIFFA_TUNNEL_PORT` is gone: give `SPIFFA_REMOTE_LISTEN`. `GET /api/link` answers `{local, remote, state,
  why}`, and local health's `remote` replaces `tunnel` and `tunnelListening`.
- A quick tunnel gets none of the server's environment, where `TUNNEL_…` variables would change where it leads. If you
  update from a version before this one, the unit `spiffa-tunnel.service` stays as it was, so that its address stays: it
  has no `--config`, reads `~/.cloudflared` and gets your session's environment. To have the new one, turn remote access
  off and on in Devices; the address is a new one then, and each device pairs again.
- The desktop app's identifier is `com.timokorkalainen.spiffa`: its log and its window's data are in
  `%LOCALAPPDATA%\com.timokorkalainen.spiffa` now.
- **Any agent.** `spiffa install` connects every agent client it finds, and says a line for each: Claude Code, Codex,
  Gemini CLI and GitHub Copilot by themselves, and for Cursor, Devin Desktop (Windsurf), opencode, Zed, Cline and Goose it
  says what to add. Claude Code and Codex were tried; the others follow their vendors' docs. A client that fails stops nothing, and the
  next install tries it again. [Connect your agent](docs/agents.md) is the guide.
  - If you update, `spiffa install` changes this, and `spiffa uninstall` still gives every file back:
    - `--no-agents` is now `--agents none`; `--agents codex,claude-code` connects only those. Install no longer needs the
      `claude` command.
    - Claude Code's session-start hook names its agent: `spiffa inbox --brief --hook --as claude-code`.
    - Codex reads the skill from `~/.agents/skills/spiffa`; the link in `~/.codex/skills` goes.
    - `spiffa uninstall` also removes the skill's copy in `SPIFFA_HOME/skills`.
    - A `CODEX_HOME` in the shell no longer makes a command run as Codex.
    - An MCP entry named `spiffa` that you wrote or changed stays as it is. Install used to replace it.
  - `spiffa connect` connects clients without an install, prints an entry to add by hand (`--print`, and `--windows` for a
    client on Windows with Spiffa in WSL) and lists what it knows (`--list`); `spiffa disconnect` takes it back, and
    install leaves that client out from then on.
  - `spiffa mcp --agent NAME` serves the MCP tools over stdio, for a client that starts a command. No config holds a token.
  - `spiffa whoami` says which agent a command runs as, and why; more harnesses are known by their variables.
  - The owner's commands that act at once, such as `pair`, `purge` and `archive`, need a terminal, or `--owner` in a script.
    A script of yours that runs them needs `--owner` now.
  - A wait for feedback lasts as long as each client lets a tool call run: an hour in Claude Code, 9 minutes in Gemini CLI.
  - `spiffa inbox --hook` serves Codex's and Gemini CLI's session-start hooks too (`--as`, `--format json`).
  - The agents' skill is shorter, with its details in references, and the program carries it: no checkout is needed.
  - Claude Code is connected where `CLAUDE_CONFIG_DIR` has its files.
- On a phone, the X of a note's drawer closes it also once you have scrolled the note, which used to cover the X.
- A guide to start with: [What Spiffa is](docs/guide/what-is-spiffa.md), which has the words Spiffa uses and what stays on
  your machine, and [First steps](docs/guide/first-steps.md). Both were in the README until now.

## 0.2.4

- Local and remote access, in the program's own words. Every link answer and help text says local and remote, never a
  PC or a phone: `spiffa url` and MCP `get_link` answer "Local: \<URL>" and "Remote: \<URL> (paired devices only)" (or
  "Remote: the tunnel is not running or restarting"); publish, promote, open and new threads add " · remote: \<URL>";
  a failed lookup prints "spiffa: remote link unavailable: …". `GET /api/link` answers `{local, remote, tunnel}`: the
  field `phone` is now `remote`, with no alias. The tray's Pair a phone is Pair a device (rebuild and reinstall the
  app), `spiffa pair` pairs "a device", and the page's Devices, Pair and upload words follow.
- The lighter copy of a model or a sound that remote access loads (and thumbnails are drawn from) is the light copy:
  its chip, cards and errors say "Light copy".
- `spiffa install` restarts a unit only when what it runs changed: a new description no longer restarts the tunnel,
  which would give it a new address and every paired device a new pairing.
- The asset list's Latest column holds an agent's name ("v3 · 6 hours ago · Claude Code") without cutting it.
- Docs: the README is an overview for people, with screenshots; the reference moved to `docs/` (commands, MCP tools,
  HTTP API, projects, render profiles, scene styles, data, install, development) and these changes to this file.
  `tools/screenshots/` takes the README's screenshots again from a made-up demo.

## 0.2.3

- Lineups never list a draft: promoting a draft renumbers it, so a lineup naming it pointed at a version that no
  longer was. A lineup publish with a draft member is refused, naming the member ("member 2 (char-03 v3): the version
  is a draft: a lineup never lists a draft, promote it first"); the page's Add a model… lists no drafts, and on a
  draft version Four sides is off ("A lineup never lists a draft") and a row starts without it. A lineup stored
  earlier with a draft member still opens: while the draft is one its member draws, and once a promote has
  renumbered it the member is left out in its place, named "char-03 v3 · couldn't be read".
- Drafts: two projects' assets of the same slug no longer share an unsent comment. A draft's key names its asset by
  its project (`general:<handle>:<slug>/<n>`, `new:<handle>:<slug>/<n>…`, `-` for no project); the update moves each
  stored draft to the asset its last save was made on (one with none to the asset of its slug that was active last),
  and the page moves a key an older page saved with the slug alone when it reads it.
- Phone photos: a picture with an EXIF orientation is upright everywhere, as its thumbnail always was: its zoom tiles,
  placement grid, regions, note crops and Screenshots, the size Spiffa records (`meta.pixels`, with
  `meta.orientation`), and the pixels notes and agents' words name. Such a picture always gets zoom tiles, as browsers
  turn a JPEG they draw whole but not a WebP. At its first start, 0.2.3 records each recorded picture's orientation;
  on a turned one, it moves the notes and Screenshot pins pinned in the stored frame (on its zoom tiles, on a WebP or
  TIFF, or by an agent) upright, and its earlier sideways tiles, grid and regions are made again. It snapshots the
  database first (`snapshots/spiffa-<time>-before-upright.db`) and logs per picture how many notes moved.

## 0.2.2

Fixes from a bug hunt of the server, the agents' tools and the page:
- Safety and data: a prebuilt profile can no longer serve files from Spiffa's home; garbage collection no longer
  fails for good once a reply that marked a reference is deleted, and keeps each project's newest builds; a GLB with
  deep node nesting, or a sound note far past the sound's end, no longer makes the server or ffmpeg grow without
  bound; a long final upload chunk is stored.
- Feedback: a request for changes on a version that already had a newer one is waited for and listed until a version
  published after it, or the owner's verdict on a newer version after it, answers it; requests filed by agents belong to their project; `list_threads` finds threads of an
  asset outside the caller's project; the inbox keeps same-slug assets of different projects apart; passage notes
  work on text files that start with a byte-order mark.
- Projects: a bare repository's pending `assets.json` changes go to the worktree of its default branch; a handle with
  a number suffix stays within 40 characters; a code review can take a renamed asset's old slug.
- Agents: `spiffa open` opens the app again (the app takes `spiffa://p/<handle>/a/…`; rebuild the app); the CLI keeps
  the project of a `<handle>:<slug>`, takes `--repo` for the project, escapes slugs in addresses, refuses unknown
  flags and options `--git` cannot use; promoting a version that is not a draft says so.
- Page: an unsent comment follows a rename and stays with its project while a save is queued; a passage note longer
  than the server takes is refused while composing; live updates follow a project's new handle; the viewer's
  `setView` with fewer panels resolves, ghost compare follows Size (fit), pins at Size (fit) show on the visible face;
  the Files panel and settings requests show the right size and wording; pictures over 268 megapixels get a
  thumbnail, a full disk no longer hangs a tool, and a silent sound has no true peak.

## 0.2.1

- A project whose git directory is a bare repository reads its settings at the repository's default branch, the one
  `HEAD` in it names, never at the branch of a linked worktree; every linked worktree is still a publishing checkout.
  Its relative roots and profile paths resolve against the linked worktree that has that branch checked out; with
  none, they make the settings unusable ("relative paths need a checkout of \<branch>"), while absolute and `~` paths
  still work.
- A hard link to a file of Spiffa's home is refused as a publish of the file in the home is, wherever the link is.
- A `spiffa.json` root that is Spiffa's home, holds it or lies inside it makes the settings unusable, with why; a
  `SPIFFA_ROOTS` folder that does is left out with a warning at start.
- An old `/a/<slug>` that several assets have leads to the one created before the projects migration, when there is
  one; otherwise the list of the slug's projects shows No project too. The assets in no project have the address
  `/p/-/a/<slug>` (`-` is a handle no project takes), where their pages find them even when a project's asset has the
  slug too; every link Spiffa gives (CLI, MCP, `GET /api/link`, feedback words) uses it, and the old `/a/<slug>` of
  one leads there. A link's `fromHandle` and `toHandle` name each end's project, so a page opens and compares a linked
  asset in its own project, naming it `<handle>:<slug>` when that is not the page's (the API reads such a slug as
  that project's asset).
- `spiffa profile retire ID` (`POST /api/profiles/{id}/retire`) retires a profile of no project, its builds kept.

