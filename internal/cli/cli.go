// Package cli is the spiffa command: it opens code reviews, publishes the
// versions of assets, reads and answers their threads through the local
// server, as the owner or as an agent, and runs that server.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/git"
	"github.com/spiffa/spiffa/internal/install"
	"github.com/spiffa/spiffa/internal/store"
	"golang.org/x/term"
)

// Program is the spiffa binary: its version, and the page and the tools of
// derived files built into it.
type Program struct {
	Version string
	Page    fs.FS
	// Tools are the tools spiffa serve unpacks into its home, unless it
	// runs a checkout's (layout.Layout.Unpack).
	Tools fs.FS
}

// command is one run of spiffa.
type command struct {
	Program
	cfg config.Config
	// unread is what in the settings does not read, for a command that goes on
	// without it (endsThings), nil for nothing: no server starts with it.
	unread error
	client *client.Client
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	opts   options
	// identity is who the command runs as, and why (agents.Identify).
	identity agents.Identity
	// agent is the agent the command runs as, identity.Agent: "" for the
	// owner.
	agent string
	// terminal: stdin is an interactive terminal (isTerminal), where the
	// owner's commands run without --owner (ownerGate).
	terminal bool
	// appEnv is where openLink finds Windows and the Spiffa app.
	appEnv func() (install.Env, error)
}

func usage(cfg config.Config) string {
	return config.Name + " (spiffa " + cfg.Version + `): reviews of local git branches, like GitHub PRs, and of every asset agents publish

Code reviews
  spiffa open [branch ...] [--base REF] [--repo DIR] [--title TEXT] [--note TEXT] [--no-browser]
      Opens the branches as PRs in the browser, or in the Spiffa app's window
      when the app is installed on Windows. Several branches form a stack:
      each one is diffed against the one before it, the first against --base
      (default: the repository's default branch). With no branch: the current one.
      A branch may also be given as BASE..HEAD. A review's versions are the
      heads git records: --note is the note of the version recorded now, or of
      the newest one when it has none.
  spiffa compare COMMIT [--to COMMIT] [--item N] [--review SLUG] [--no-browser]
      Opens the changes of stack item N (default 1) since an earlier commit,
      for example the head the user last reviewed (see spiffa versions).
  spiffa list [--repo DIR]             Lists code reviews.

Assets and threads
  spiffa publish ASSET --file ROLE=PATH [--file ROLE=PATH]... [--file-meta NAME=JSON]...
        [--kind KIND] [--name NAME] [--note TEXT] [--label LABEL] [--draft] [--answers ID,ID]
        [--link TYPE=ASSET]... [--source-json JSON] [--profile ID[:BUILD] [--copy NAME] [--arg NAME=VALUE]...]
        [--lod KEY=FILE[:NODES][@FROM|%SIZE]]... [--lod-json FILE|-] [--category CATEGORY] [--scene-style NAME]
      Publishes the asset's next version from local files, and makes the
      asset when it is new (give its --kind), in this checkout's project. A
      draft is a test build: never the newest version until it is promoted.
      --source-json, a JSON object such as {"commit": "..."}, says where the
      version came from. --file-meta NAME=JSON gives the file named NAME (its
      base name) its meta, a JSON object, such as {"models": ["model"]}: the
      model roles a flow map paints, when a version has several flow maps.
      A code review gets its versions from spiffa open, never from publish.
      --profile: the render profile the version is seen in, its newest done
      build of the arguments --copy NAME (--arg copy=NAME) and --arg give, else
      of its defaults, or its build BUILD (an output hash, or its first 12 hex
      digits). With no done build of them, publish waits for the one queued
      or running, else asks for one and waits for it, saying how it stands
      every 30 seconds, for 45 minutes at most; a build that fails is shown
      with the end of its log, and nothing is published.
      --lod: a model's LOD level, nearest first (spiffa lod). --category: the
      asset's category (spiffa category). --scene-style: the scene style a
      scene is drawn with, one the project's spiffa.json allows.
  spiffa publish ASSET --git FILE [--branch BRANCH] [--name NAME] [--category CATEGORY]
      Registers a text file of a checkout, such as a plan, as a text in git:
      each commit of the branch (the checkout's own by default) that changes
      the file becomes its next version, with the commit's subject as its
      note, when Spiffa reads it. Changes not committed are not in Spiffa; publish
      says so. Registering it again answers the same asset.
  spiffa promote ASSET N               Makes draft N the newest version.
  spiffa versions [ASSET] [--json]     Lists the versions, newest first; of a code
                                     review, each item's head commits. Also heads.
                                     --json: every version as the API answers it,
                                     withdrawn ones too, each with its source.
  spiffa version ASSET [N] [--json]    Prints version N's files, one a line: role,
                                     name, hash and size, or why it is missing.
                                     Without N: the newest version that is not
                                     withdrawn, a draft too. --json: the version
                                     as the API answers it.
  spiffa lod ASSET N [--lod KEY=FILE[:NODES][@FROM|%SIZE]... | --lod-json FILE|- | --keep-detected | --clear]
      Prints model version N's LOD levels, a line each: key, name, file and
      nodes, where it starts, and whether they are registered, detected or
      one a file. --lod gives one level, nearest first: KEY model or
      lod:<name>, FILE the role of a .glb of the version, NODES node names or
      paths, comma-separated, * a wildcard (none: the whole file); it starts
      from FROM metres or below SIZE percent of the view, such as
      --lod 'lod:far=model:body_far,wheel_*@14'. Nodes no level names always
      show. --lod-json: the levels as a JSON array of {key, label, file,
      nodes, from, size}. These register levels in place of the version's,
      --keep-detected the ones Spiffa detected, --clear none, so Spiffa detects
      them again; only the owner and the version's author may.
  spiffa threads [ASSET] [--version N] [--all] [--awaiting] [--json] [--images DIR]
      Prints the open threads (--all: resolved ones too; --awaiting: only those
      awaiting an agent), each spot in words, and whether a note on a model is
      current or outdated (its mesh changed since) on the latest version.
      --images DIR writes each thread's pictures into DIR: those attached, a
      note's preview, and the crops around a Screenshot's pins (--json gives
      their files in each thread's images). Without ASSET or --review SLUG:
      the code review of this checkout opened or written on last, and no
      other asset. What awaits you on every asset: spiffa inbox, then spiffa
      threads ASSET --awaiting. Also comments.
  spiffa reply ID TEXT [--resolve [--fixed-in N]]
      Answers a thread; --resolve also resolves it, --fixed-in N as fixed in
      version N, which the owner then checks.
  spiffa comment ID TEXT [--attach PATH]... [--role ROLE]
      Answers a thread with local files attached, each in the role ROLE
      (attachment unless given; --role goes with --attach) under its own
      name. TEXT - reads the text from stdin.
  spiffa resolve ID [--fixed-in N] | spiffa reopen ID
      Marks a thread resolved, fixed in version N, or open again.
  spiffa category ASSET [CATEGORY | --clear]
      Prints the asset's category, a part's with its asset's name (a part
      shows its asset's), or sets it, --clear none, and writes it into the
      asset's entry in this checkout's assets.json, to commit with your
      work. A category is lowercase words of letters, digits and '-',
      joined by '/', at most 4 levels, such as environment/trees.
      Main's assets.json entry, when it names another, wins until your
      branch merges.
  spiffa link FROM TYPE TO [--note TEXT]
      Links two assets: made_from, implements, plans, part_of, replaces, uses,
      reference or related.
  spiffa capture ASSET [N] [--role R | --lod LEVEL|auto|game] [--profile P[:BUILD]] [--copy NAME] [--view NAME|1-9]
        [--cam px,py,pz,tx,ty,tz,fov[,height]] [--thread ID] [--query 'k=v&...'] [--shots FILE|-]
        [--size WxH] [--out PATH] [--cdp WS] [--hold] [--no-overlays] [--timeout SEC] [--measure FRAMES]
        [--json]
      Takes a picture of version N (default: the newest, a draft too) in the
      3D viewer, in a local headless shell or, with --cdp, in the
      browser at that DevTools address. --view is a named view (front,
      side ...) or bookmark 1-9; --thread ID looks from that note's camera,
      view and pose, at its version unless N is given; --copy NAME draws in
      the newest done build of that copy of the look, asking for one and
      waiting for it within --timeout when there is none. --lod draws a
      level, by its key or name (far, lod:far; near is model), or lets the
      levels' distances (auto) or the look (game) choose. Other view keys
      of the address go in --query. --shots takes a JSON list of shots,
      [{"name", "view"?, "cam"?, "size"?, "step"?}], in one page load, a
      PNG each named after it in the --out folder. --hold holds the clock
      from the page's start (the look's stage and stand move only by a
      shot's step), so the same view draws the same picture each time;
      --no-overlays leaves the SVG layers (the Rig X-ray, a lineup's names)
      out of the pictures. Defaults: 1280x960, 120 s, ./<asset>-v<N>.png.
      Prints a line a picture (file, size, backend, GPU) and with --measure
      FRAMES the time a frame; --json prints the whole answer, each shot's
      panels (info()) and the page's console among it; a view that is not
      ready, or draws in Three.js in place of the look asked for, fails in
      the page's words and writes no picture.
  spiffa url [ASSET [N]] [--thread ID] [--json]
      Prints the links to the Assets page, an asset, version N or a thread:
      the local one, and the remote one, which only paired devices open,
      while remote access is up. The remote address may change (a quick
      tunnel's does whenever it restarts): ask again rather than keep it.
      publish, promote and open print the remote link too.

Agents
  spiffa wait [ASSET] [--timeout S] [--session ID] [--repo DIR]
      Waits for the owner's next feedback on ASSET, else in this checkout's
      project, that is new to the session (55 seconds unless given, at most
      3600), and prints it, or "no feedback yet".
  spiffa inbox [--brief] [--session ID] [--hook [--format text|json]]
      Prints what awaits an agent's answer in this checkout's project.
      --hook: a session-start hook (Claude Code, Codex, Gemini CLI), from the
      hook's JSON on stdin, as the agent --as names.
  spiffa mcp [--agent NAME]
      Serves Spiffa's MCP tools over stdio, as NAME, else as the agent spiffa
      runs as, for clients that start a command (spiffa connect). Its calls
      carry NAME's token from its file, which it makes once.
  spiffa connect [CLIENT...] [--hook | --no-hook] [--no-skill]
      Connects the agent clients named, else every one found here, to Spiffa:
      its MCP server, added with the client's own command where it has one;
      the agents' skill, linked where the client reads it (--no-skill: not);
      and a session-start hook, for Claude Code unless --no-hook, for Codex
      and Gemini CLI with --hook. It says a line a client: what it did, or
      why not, and fails when a client named is not connected in the end. An
      entry you wrote or changed stays. spiffa install connects the clients
      too, and keeps to what you left out; naming a client ends that.
  spiffa connect CLIENT --print [--windows] | spiffa connect --list | spiffa connect --instructions
      --print: how to add Spiffa to a client by hand: the entry, the file it
      goes in and the client's own add command. CLIENT is one --list names,
      or a name of your own for any other MCP client. --windows: for a client
      on the Windows side of a Spiffa in WSL. --list: the clients Spiffa
      knows, which of them are found here or connected, and how each is
      connected. --instructions: what to tell a client that reads no skills.
  spiffa disconnect CLIENT...            Takes back what connect gave the
                                     clients, while it is still as written,
                                     and has install leave them out.
  spiffa profile build ID [--copy NAME] [--arg NAME=VALUE]...
      Asks for a build of a render profile Spiffa builds, with its {NAME}
      arguments (--copy NAME is --arg copy=NAME), or joins one of them still
      queued; one running gets a new build behind it. The values are
      checked, and the build runs on a copy of the profile's folder taken
      now. The owner may too.
  spiffa profile retire ID
      Retires a render profile of no project, one registered before projects
      gave profiles: no longer listed, while its builds and the versions
      pinned to them stay. A project's profile is retired by removing it from
      the project's spiffa.json. The owner may too.
  spiffa profile builds ID
      Lists a profile's builds, the newest first, each with its state: queued
      behind the builds the lane runs first, waiting for disk room, running
      for how long, done or failed.
  spiffa profile check ID [--build B | --copy NAME] [--model PATH [--file ROLE=PATH]...] [--same JSON]...
        [--differ JSON]... [--camera-differs JSON] [--lod-at D=ROLE,...] [--timeout SEC] [--json]
      Runs the render-profile conformance checks on a build of the look (its
      current one, build B, or the newest done build of copy NAME; three is
      Spiffa's own Three.js) in a local headless shell: its hooks, that it
      draws, its probes, a capture, the model's node paths, its settings and
      presentation config, a lost device, the same picture twice, a capture
      at pixel ratio 2, the console and the requests. --model draws that
      file (with its --file roles) in place of Spiffa's test figure, served
      locally; --same (settings, or two lists of poses), --differ (a
      list of two settings), --camera-differs and --lod-at (3=model,200=
      lod:far) add checks. It reads the look and changes nothing. Prints a
      line a check, pass, fail or skip with its words (--json: all of it);
      fails when a check fails. Default timeout: 600 s.
  spiffa project | spiffa project add FOLDER | spiffa project check [FOLDER]
      Shows this checkout's project, its settings and its checkouts; makes the
      project of FOLDER known, as a publish from it does; or reads the
      spiffa.json of FOLDER's project again at once and prints one line: its
      settings as allowed, a request that waits for the owner, or why the file
      could not be read. FOLDER: this one by default.
  spiffa decision list ASSET
  spiffa decision add ASSET --text T --from THREAD[,THREAD] [--ref UUID]... [--retire ID]...
  spiffa decision update ASSET ID --text T --from THREAD | spiffa decision delete ASSET ID --for THREAD
      Lists the asset's decisions in its project's assets.json, one a line with
      its id; or, in answer to the owner's Make a decision on the thread
      THREAD, adds one (its text one short paragraph of at most 280
      characters, --ref the ids of reference entries it rests on, --retire
      the decisions it replaces), updates one, or deletes one. Read the list
      first and update or retire an overlapping decision rather than add one.
  spiffa assets init FOLDER [--strip PREFIX,...] [--dry-run] [--reason TEXT] [--session ID]
      Asks the owner to write the first assets.json of the project in FOLDER,
      a checkout without one: an entry for each whole asset, named by its
      slug, without the first --strip prefix it starts with (--strip
      old-,draft- names old-chair "chair"; none unless given), assets of one
      name and kind merged into one entry, accepted at v1 where a version was
      approved, else wip. --dry-run prints the plan, for the owner to confirm
      the merges. The owner writes it at once.
  spiffa assets pending [--project DIR] [--json]
      Lists the project's assets.json changes waiting for a branch: Spiffa never
      writes the main checkout, so an approval, a category, a use, a decision
      or a reference there is held. Each line: the asset, what changed, why
      and when; a picked one, where it went.
  spiffa assets pick ASSET... | spiffa assets pick --all
      Writes those pending changes into this worktree's assets.json (never the
      main checkout's), overwriting what the branch changed itself, which it
      names. Commit the file with your work; once it reaches main, the change
      is done.
  spiffa assets adopt [--project DIR] [--reason TEXT] [--session ID]
      Asks the owner to hold the main checkout's uncommitted assets.json
      changes for a branch and restore its file to HEAD's. Refused for a
      merge conflict or a file that is not JSON. The owner adopts at once.
  spiffa archive ASSET [--reason TEXT] [--session ID]
      Archives an asset you made that has nothing of the owner's on it:
      nothing they did on it (a thread, comment, verdict, pick, version,
      resolve or Bring back), no draft of theirs, no look they chose for it.
      For any other asset it asks the owner, who allows or denies the
      request in Spiffa; spiffa wait gives the session the decision. The owner
      archives at once.
  spiffa rename OLD NEW [--entry-of ASSET] [--reason TEXT] [--session ID]
      Asks the owner to rename an asset to the flat slug NEW, with its parts;
      the old slug keeps leading to it, and everything on it stays.
      --entry-of: an asset whose assets.json entry it takes, such as the
      older duplicate it replaces. spiffa wait gives the session the decision.
      The owner renames at once.
  spiffa request purge ASSET N [--reason TEXT] [--session ID]
      Asks the owner to remove the files of version N; its threads and
      verdicts stay. spiffa wait gives the session the decision.
  spiffa requests [--all]              Lists the requests waiting for the owner,
                                     the newest first; --all: every one.
  spiffa whoami [--as NAME] [--json]   Says who spiffa runs as here, and why.
  A command runs as the agent --as names, else SPIFFA_AGENT, else AI_AGENT,
  else the agent whose harness marker is set (spiffa whoami); else as the
  owner.

The owner
  The owner's commands that act at once need an interactive terminal, or
  --owner in the owner's own script: pair, remote with a mode, token list and
  revoke, purge, rename, archive, gc and assets init without --dry-run,
  profile record, assets adopt and install with --remote. --owner is refused
  where spiffa runs as an agent (spiffa whoami says which).
  spiffa pair                          Prints a link and a QR code that pair a
                                     device; with remote access off it asks first
                                     whether to turn it on.
  spiffa remote [quick-tunnel|off]     Says how other devices reach Spiffa, or turns
                                     remote access on by a Cloudflare quick tunnel,
                                     or off, as Devices does.
  spiffa token --headers-json --agent NAME | spiffa token list | spiffa token revoke ID
      Prints the agent's Authorization header, its token made once, or lists or
      revokes the agents' tokens.
  spiffa profile list | spiffa profile record ID --dir DIR --entry FILE [--source JSON]
      Lists the profiles and their current builds, or stores the files of a
      folder as a build of a profile, as they are. A project's spiffa.json
      gives its profiles. Builds: spiffa profile build and builds, under Agents.
  spiffa purge ASSET N                 Purges the files of version N: the next garbage
                                     collection a day on removes them; the version,
                                     its threads and its verdicts stay.
  spiffa gc [--dry-run]                Collects garbage now (the server does every 6
                                     hours): files nothing references a day after
                                     they were stored, stale thumbnails, previews
                                     and builds, old pairing codes and the feedback
                                     held for idle agent sessions; --dry-run says what
                                     it would remove.
  spiffa start                         Starts the local server, as a command that
                                     needs it does, and prints where it runs.
                                     The Spiffa app runs it with --app.
  spiffa status | spiffa stop            Shows or stops the local server. With
                                     spiffa install's service, stop stops the
                                     service until a command needs the server.
                                     stop --keep-tunnel, for an update, leaves a
                                     quick tunnel up, and so its address, and
                                     says so.
  spiffa serve [--service KIND]        Runs the server in the foreground; ends
                                     with status ` + strconv.Itoa(install.ExitPortHeld) + ` when the port is held by
                                     a program it may not take over. --service,
                                     systemd or launchd, is how spiffa install's
                                     service runs it.
  spiffa install [--no-windows] [--agents auto|none|CLIENT,...] [--wslconfig] [--no-service]
                 [--remote off|quick-tunnel|url|direct] [--take-service]
      Installs this spiffa: links it into ~/.local/bin, unless it is on the
      PATH already (on Windows, puts its folder on your PATH); runs the server
      as a systemd user unit, a LaunchAgent on macOS or by a log-on task on
      Windows, where you have a log-in session (else, or with --no-service,
      the server starts when a command needs it); in WSL adds a Windows task
      that starts WSL at log on;
      and connects the agent clients it finds (--agents auto, none or a
      comma-separated list of client ids; spiffa connect --list) and says
      which it skipped; all for the SPIFFA_HOME and SPIFFA_PORT it runs
      with, and SPIFFA_ROOTS when set.
      --remote sets how other devices reach Spiffa, which only you may, and
      keeps it in spiffa.env; without it that stays as it is, off at first.
      quick-tunnel downloads Cloudflare's cloudflared when there is none, and
      the service manager runs it, else Spiffa's server.
      --take-service, after you moved SPIFFA_HOME, takes the service over from
      the empty Spiffa it made in the old folder, when it did.
      --wslconfig also keeps WSL from shutting down when idle, from its next
      restart. Run again by another spiffa, it points the link there; in a
      checkout, make release restarts the unit when it runs the build just
      made.
  spiffa uninstall                     Stops Spiffa, and removes what install wrote
                                     that is still as written; the reviews stay.
  spiffa setup                         Installs what thumbnails and previews need
                                     and does not work yet: the npm packages of
                                     Spiffa's tools (about 15 MB) and a headless
                                     Chromium (about 120 MB), into Playwright's
                                     cache. spiffa install runs it last.
  spiffa doctor [--json] [--strict]    Checks Spiffa's home, server and service
                                     and the programs it uses, and says what
                                     does not work here and what to do. Fails
                                     when the home cannot be used; --strict:
                                     when anything is not ok.
  spiffa version                       Prints spiffa's version.

Your reviews stay on your machine, in ` + cfg.Home + `. The server listens on ` + cfg.URL() + `;
remote access lets in only the devices you pair.`
}

// Run runs spiffa with args and returns its exit code: 1 for an error, and
// install.ExitPortHeld when spiffa serve finds its port held by a program it
// may not take over, or its database a newer Spiffa's, unless launchd runs it
// (serve). The session-start hook (inbox --hook) never fails a session, nor
// writes to it what went wrong.
func (p Program) Run(args []string, stdout io.Writer, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := p.run(ctx, args, os.Stdin, stdout, stderr); err != nil {
		if isHook(args) {
			return 0
		}
		fmt.Fprintf(stderr, "spiffa: %v\n", err)
		_, held := errors.AsType[portHeldError](err)
		if _, newer := errors.AsType[store.Newer](err); held || newer && args[0] == "serve" {
			return install.ExitPortHeld // to try again would be no use
		}
		return 1
	}
	return 0
}

// isHook tells whether args run the session-start hook.
func isHook(args []string) bool {
	return len(args) > 0 && args[0] == "inbox" && slices.Contains(args[1:], "--hook")
}

func (p Program) run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var name string
	if len(args) > 0 {
		name, args = args[0], args[1:]
	}
	if name == "version" {
		// spiffa version with no asset is spiffa's own, which needs no config
		if o, err := parse(args); err == nil && len(o.args) == 0 {
			_, err := fmt.Fprintln(stdout, "spiffa "+p.Version)
			return err
		}
	}
	if name == "whoami" {
		// whoami reads only the environment, so it needs no config either
		opts, err := parse(args)
		if err != nil {
			return err
		}
		if !opts.set["help"] {
			c := &command{Program: p, stdin: stdin, stdout: stdout, stderr: stderr, opts: opts, terminal: isTerminal(stdin)}
			c.identify()
			return c.whoami()
		}
	}
	if opts, err := parse(args); err == nil && opts.set["app"] && !opts.set["help"] {
		switch name {
		case "start":
			return p.startForApp(ctx, opts, stdout, stderr)
		case "install":
			// as the app sets Spiffa up: that of its own Spiffa, whose
			// settings are read next
			if _, err := goByApps(ctx); err != nil {
				return err
			}
		}
	}
	// the help names the port and the home, so it needs them to be valid
	cfg, unread := config.Load(p.Version)
	if unread != nil && !endsThings(name, args) {
		return unread
	}
	opts, err := parse(args)
	if err != nil {
		return err
	}
	if unread != nil {
		if cfg, unread, err = config.LoadToEnd(p.Version); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "spiffa: %v\nspiffa: this works without it, but no server starts until it is mended\n", unread)
	}
	if endsThings(name, args) {
		at, moved := client.Where(ctx, cfg)
		if cfg = at; moved && unread == nil {
			fmt.Fprintf(stderr, "spiffa: the server of %s runs on %s, not on the port its settings name now\n", cfg.Home, cfg.URL())
		}
	}
	if name == "" || name == "help" || name == "-h" || name == "--help" || opts.set["help"] {
		_, err := fmt.Fprintln(stdout, usage(cfg))
		return err
	}
	c := &command{Program: p, cfg: cfg, unread: unread, client: client.New(cfg), stdin: stdin, stdout: stdout, stderr: stderr, opts: opts,
		terminal: onTerminal(stdin), appEnv: func() (install.Env, error) { return install.FromOS(cfg, io.Discard) }}
	if service, ok := install.ServerService(cfg); ok {
		c.client.UseService(service)
	}
	c.client.Notify(func(what string) { fmt.Fprintln(stderr, what) })
	// every request is scoped to the project of the checkout spiffa runs
	// in, or of the one --repo names
	dir, err := os.Getwd()
	if repo, named := c.value("repo"); named {
		dir, err = filepath.Abs(repo)
	}
	if err == nil {
		if top, err := git.Toplevel(ctx, dir); err == nil {
			c.client.UseProject(top)
		}
	}
	c.identify()
	if err := c.ownerGate(name); err != nil {
		return err
	}
	return c.explain(ctx, c.dispatch(ctx, name))
}

// endsThings tells whether the command ends what runs, which a mistake in the
// settings is not to keep it from: spiffa stop and spiffa remote off.
func endsThings(name string, args []string) bool {
	o, err := parse(args)
	return err == nil && !o.set["help"] && (name == "stop" && len(o.args) == 0 || name == "remote" && len(o.args) == 1 && o.args[0] == string(config.RemoteOff))
}

// onTerminal is isTerminal, which a test replaces.
var onTerminal = isTerminal

// isTerminal tells whether stdin is an interactive terminal: a file that is
// a terminal, never /dev/null (a character device too), a pipe or a reader.
func isTerminal(stdin io.Reader) bool {
	f, ok := stdin.(*os.File)
	return ok && f != nil && term.IsTerminal(int(f.Fd()))
}

// identify sets who the command runs as: the agent --as names, else the
// one the environment names (agents.Identify), else the owner.
func (c *command) identify() {
	as, _ := c.value("as")
	c.identity = agents.Identify(as, os.Getenv)
	c.agent = c.identity.Agent
}

func (c *command) dispatch(ctx context.Context, name string) error {
	args := c.opts.args
	switch name {
	case "open":
		return c.open(ctx)
	case "threads", "comments":
		return c.threads(ctx)
	case "versions", "heads":
		return c.versions(ctx)
	case "version":
		return c.showVersion(ctx)
	case "compare":
		return c.compare(ctx)
	case "reply":
		text := strings.Join(args[min(1, len(args)):], " ")
		if len(args) < 2 || strings.TrimSpace(text) == "" {
			return errors.New("usage: spiffa reply ID TEXT [--resolve [--fixed-in N]]")
		}
		return c.changeThread(ctx, args[0], text, c.has("resolve"), c.has("resolve"))
	case "comment":
		return c.comment(ctx)
	case "resolve", "reopen":
		if len(args) == 0 {
			return errThreadID
		}
		return c.changeThread(ctx, args[0], "", true, name == "resolve")
	case "publish":
		return c.publish(ctx)
	case "promote":
		return c.promote(ctx)
	case "purge":
		return c.purge(ctx)
	case "archive":
		return c.archive(ctx)
	case "rename":
		return c.rename(ctx)
	case "request":
		return c.request(ctx)
	case "requests":
		return c.requests(ctx)
	case "gc":
		return c.gc(ctx)
	case "link":
		return c.link(ctx)
	case "category":
		return c.category(ctx)
	case "capture":
		return c.capture(ctx)
	case "lod":
		return c.levels(ctx)
	case "url":
		return c.urls(ctx)
	case "wait":
		return c.wait(ctx)
	case "inbox":
		return c.inbox(ctx)
	case "pair":
		return c.pair(ctx)
	case "remote":
		return c.remoteCommand(ctx)
	case "token":
		return c.token(ctx)
	case "profile":
		return c.profile(ctx)
	case "project":
		return c.projects(ctx)
	case "decision":
		return c.decision(ctx)
	case "assets":
		return c.assets(ctx)
	case "list":
		return c.list(ctx)
	case "status":
		return c.status(ctx)
	case "stop":
		return c.stop(ctx)
	case "serve":
		return c.serve(ctx)
	case "install":
		return c.install(ctx)
	case "uninstall":
		return c.uninstall(ctx)
	case "setup":
		return c.setup(ctx)
	case "doctor":
		return c.doctor(ctx)
	case "mcp":
		return c.mcpBridge(ctx)
	case "connect":
		return c.connectClients(ctx)
	case "disconnect":
		return c.disconnect(ctx)
	case "start":
		return c.start(ctx)
	}
	return fmt.Errorf("unknown command %s\n\n%s", name, usage(c.cfg))
}

// explain adds to an error what to do about it: an agent's token that the
// server does not know is in a file to delete, a server of a newer Spiffa may
// not do what this one asks, and a database that a newer one changed starts no
// server of this one's.
func (c *command) explain(ctx context.Context, err error) error {
	if _, ok := errors.AsType[client.NotStarted](err); ok {
		if newer, ok := errors.AsType[store.Newer](store.Check(ctx, c.cfg.Home, c.cfg.Version)); ok {
			return newer
		}
	}
	he, refused := errors.AsType[*client.HTTPError](err)
	if newer := c.client.NewerRuns(); refused && newer != "" {
		return fmt.Errorf("%w (%s)", err, newer)
	}
	if refused && he.Status == http.StatusUnauthorized && c.agent != "" {
		return fmt.Errorf("%w: the token of %s in %s is revoked or unknown; delete that file and spiffa makes a new one", err, c.agent, c.tokenPath(c.agent))
	}
	return err
}

// options are the parsed arguments; a flag that takes a value must have one.
type options struct {
	args []string
	// set holds the flags without a value that were given, by name.
	set map[string]bool
	// values holds the values of each flag that takes one, in order.
	values map[string][]string
}

var (
	boolFlags = []string{"--no-browser", "--all", "--json", "--resolve", "--draft", "--awaiting", "--brief", "--hook", "--headers-json",
		"--no-windows", "--wslconfig", "--dry-run", "--status", "--no-wait",
		"--keep-detected", "--clear", "--hold", "--no-overlays", "--owner", "--print", "--list", "--instructions", "--windows", "--no-service", "--take-service",
		"--no-hook", "--no-skill", "--strict", "--app", "--unless-stopped", "--keep-tunnel"}
	valueFlags = []string{"--base", "--repo", "--title", "--review", "--to", "--item", "--as", "--kind", "--name", "--file", "--file-meta", "--note",
		"--label", "--answers", "--link", "--version", "--timeout", "--session", "--agent", "--fixed-in", "--thread", "--dir", "--build",
		"--arg", "--out", "--entry", "--source", "--copy", "--source-json", "--profile", "--images",
		"--attach", "--role", "--only", "--reason", "--dry-run-job", "--assets-path", "--use", "--text", "--from", "--ref", "--retire",
		"--for", "--strip", "--view", "--cam", "--query", "--shots", "--size", "--cdp", "--measure", "--git", "--branch", "--lod", "--lod-json",
		"--category", "--scene-style", "--entry-of", "--project", "--model", "--same", "--differ", "--camera-differs", "--lod-at",
		"--format", "--service", "--agents", "--remote"}
)

// looksLikeFlag is a word that can only be meant as a flag: -- and a
// lowercase name, with =VALUE or not. A text that starts with --, such as
// "--force is wrong", has more in it.
var looksLikeFlag = regexp.MustCompile(`^--[a-z][a-z0-9-]*(=.*)?$`)

func parse(argv []string) (options, error) {
	o := options{set: map[string]bool{}, values: map[string][]string{}}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case slices.Contains(boolFlags, a):
			o.set[strings.TrimPrefix(a, "--")] = true
		case a == "-h" || a == "--help":
			o.set["help"] = true
		case slices.Contains(valueFlags, a):
			if i+1 >= len(argv) || strings.HasPrefix(argv[i+1], "--") {
				return options{}, fmt.Errorf("%s needs a value", a)
			}
			i++
			name := strings.TrimPrefix(a, "--")
			o.values[name] = append(o.values[name], argv[i])
		case looksLikeFlag.MatchString(a):
			// a mistyped flag, such as --resolved, would otherwise be a word
			// of the text or be ignored, the command doing what it asked not to
			return options{}, fmt.Errorf("unknown flag %s", a)
		default:
			o.args = append(o.args, a)
		}
	}
	return o, nil
}

// has tells whether a flag without a value was given.
func (c *command) has(name string) bool {
	return c.opts.set[name]
}

// value is a flag's value, the last one given; an empty one counts as not
// given.
func (c *command) value(name string) (string, bool) {
	all := c.opts.values[name]
	if len(all) == 0 {
		return "", false
	}
	v := all[len(all)-1]
	return v, v != ""
}

func (c *command) println(lines ...string) {
	fmt.Fprintln(c.stdout, strings.Join(lines, "\n"))
}

// printJSON prints v as indented JSON, as --json does.
func (c *command) printJSON(v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encoding the answer: %w", err)
	}
	_, err := c.stdout.Write(buf.Bytes())
	return err
}
