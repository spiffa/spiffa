// Package install sets spiffa up on the local machine and takes it down
// again: the program on the PATH; the server, and in quick-tunnel mode its
// tunnel, as systemd user units where there is a systemd and as launchd
// agents on macOS, and the server by a log-on task on Windows; remote
// access's settings in spiffa.env; in WSL a Windows task that
// starts it at log on, and on request its keep-alive settings in
// .wslconfig; and the agent clients' MCP entries, hooks and skill (Connect).
// install.json in spiffa's home records each item with exactly what was
// written, and uninstall removes an item only while it is still so.
package install

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/client"
	"github.com/spiffa/spiffa/internal/cloudflared"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/filelock"
	"github.com/spiffa/spiffa/internal/hostos"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/proc"
	"github.com/spiffa/spiffa/internal/svc"
)

// commandTimeout bounds each program install and uninstall run. A test
// shortens it.
var commandTimeout = time.Minute

// saysAfter is how long install waits for a server that stops before it says
// so (installer.stopping).
var saysAfter = 3 * time.Second

// Env is where spiffa installs: the folders it writes in and the programs it
// runs. systemctl is found on the PATH, and the clients' commands on Path.
type Env struct {
	// OS is the system spiffa runs on (runtime.GOOS), and WSL tells that it
	// is a Linux in WSL, with a Windows beside it.
	OS  string
	WSL bool
	// WindowsDrives are where Windows' drives are mounted in WSL
	// (hostos.WindowsDrives): a client's command there is a Windows program.
	WindowsDrives []string
	// Home is the user's home: ~/.local/bin, and the clients' own folders.
	Home string
	// Getenv reads the variables that move a client's folder, such as
	// CODEX_HOME, and those of remote access (checkRemote); nil for none.
	Getenv func(string) string
	// ConfigHome is XDG_CONFIG_HOME, else ~/.config: the systemd user units.
	ConfigHome string
	// LaunchAgents is ~/Library/LaunchAgents, macOS' folder of this user's
	// launchd agents.
	LaunchAgents string
	// Path is the PATH install runs with, on which it finds the programs
	// whose folders the service's has (servicePath).
	Path string
	// SystemFolders are the system's folders of programs
	// (config.SystemFolders), and Temporary the folders whose files do not
	// stay, such as /tmp.
	SystemFolders, Temporary []string
	// Server is the server the service runs and the agents reach: its home,
	// which keeps install.json and the agents' skill, its ports and
	// cloudflared's metrics; and in its Layout this program, which is
	// installed.
	Server config.Config
	// Roots tells that SPIFFA_ROOTS was set: the server's service then carries
	// Server.Roots, the folders every project's agents may publish from,
	// and without it the server has none.
	Roots bool
	// Addresses are this machine's addresses, for direct mode's to be told
	// (machineAddresses), and WSLNAT tells whether other devices reach none of
	// them (hostos.WSLNAT); each nil for none.
	Addresses func() []string
	WSLNAT    func(context.Context) bool
	// ServerLog is where the server of Server that answers now writes its log
	// (api.Health.Log), which tells who runs it; "" when none answers. nil is
	// none.
	ServerLog func(context.Context) string
	// ServerPID is the process of the Spiffa, whoever's, that answers where
	// the server of Server is to; 0 when none does. nil is not asked.
	ServerPID func(context.Context) int
	// TakeService is Options'.
	TakeService bool
	// Download puts Spiffa's own copy of cloudflared into the home
	// (cloudflared.Get); nil has none downloaded.
	Download func(ctx context.Context, home string, progress func(done, total int64)) (string, error)
	// Answers tells whether a tunnel answers at the address of a server's
	// cloudflared metrics (metricsAnswer); nil is not asked.
	Answers func(ctx context.Context, cfg config.Config) bool
	// StopOutdated stops the server of Server when it runs with other settings
	// of remote access than these, and tells whether it did; nil for none.
	StopOutdated func(ctx context.Context, r config.Remote, changed bool) (bool, error)
	// StopServer stops the server of Server's home, whoever started it, and
	// returns once it has ended (stopServer); nil for none.
	StopServer func(ctx context.Context) (client.Stopped, error)
	// NotePrograms notes for the server which programs it is to run, and
	// tells whether that is anything new for it (setup.NotePrograms); nil
	// notes none.
	NotePrograms func(context.Context) (changed bool)
	// Linger is the file whose being there means systemd starts this user's
	// units at boot, before the user logs in.
	Linger string
	// System32 is Windows' System32 folder: schtasks.exe, conhost.exe and
	// cmd.exe; "" without a Windows in reach.
	System32 string
	// Distro is this WSL distribution's name, which the Windows task starts.
	Distro string
	// Settings are the SPIFFA_ variables install runs with that set up the
	// server, as NAME=value.
	Settings []string
	// userEnv is the Windows user's own variables.
	userEnv userEnv
	// WSLConfig is Windows' .wslconfig; "" finds it in the Windows user's
	// folder.
	WSLConfig string
	// Out is where install and uninstall tell what they do.
	Out io.Writer
}

// FromOS is the local machine's Env for the server of cfg: the system, the
// home, XDG_CONFIG_HOME, the PATH, whether SPIFFA_ROOTS is set,
// WSL_DISTRO_NAME and Windows' System32 (hostos.System32).
func FromOS(cfg config.Config, out io.Writer) (Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Env{}, fmt.Errorf("finding the home folder: %w", err)
	}
	u, err := user.Current()
	if err != nil {
		return Env{}, fmt.Errorf("finding this user: %w", err)
	}
	env := Env{
		OS:           runtime.GOOS,
		WSL:          hostos.WSL(),
		Home:         home,
		Getenv:       os.Getenv,
		ConfigHome:   os.Getenv("XDG_CONFIG_HOME"),
		LaunchAgents: filepath.Join(home, "Library", "LaunchAgents"),
		Path:         os.Getenv("PATH"),
		Temporary:    temporaryFolders(),

		SystemFolders: config.SystemFolders(runtime.GOOS),
		WindowsDrives: hostos.WindowsDrives(),
		ServerLog: func(ctx context.Context) string {
			h, err := client.New(cfg).Running(ctx)
			if err != nil || h == nil {
				return ""
			}
			return h.Log
		},
		ServerPID: func(ctx context.Context) int {
			h, err := client.New(cfg).Health(ctx)
			if err != nil || h == nil {
				return 0
			}
			return h.PID
		},
		Server:    cfg,
		Settings:  settingsOf(os.Environ()),
		userEnv:   newUserEnv(),
		Roots:     os.Getenv("SPIFFA_ROOTS") != "",
		Addresses: machineAddresses,

		Download:     cloudflared.Get,
		Answers:      metricsAnswer,
		StopOutdated: stopOutdated(cfg),
		StopServer:   stopServer(cfg, out),
		WSLNAT:       hostos.WSLNAT,
		Linger:       filepath.Join("/var/lib/systemd/linger", u.Username),
		Distro:       os.Getenv("WSL_DISTRO_NAME"),
		Out:          out,
	}
	// what needs a Windows says that there is none
	env.System32, _ = hostos.System32()
	if env.ConfigHome == "" {
		env.ConfigHome = filepath.Join(home, ".config")
	}
	return env, nil
}

// Options are install's choices.
type Options struct {
	// NoService leaves out the service that runs the server, and with it
	// the Windows task, which starts WSL for the service.
	NoService bool
	// NoWindows leaves out the Windows task.
	NoWindows bool
	// Agents are the agent clients to connect (Connect): "auto", or "", for
	// every one found, "none", or their IDs, with commas between.
	Agents string
	// WSLConfig adds WSL's keep-alive settings to .wslconfig.
	WSLConfig bool
	// TakeService has the service run this Spiffa in place of an empty one in
	// the folder that this home was moved from (installer.lives).
	TakeService bool
	// Remote is the mode of remote access; "" keeps the one there is
	// (checkRemote).
	Remote config.RemoteMode
}

// clients are the IDs that Agents names; nil for every client found.
func (o Options) clients() []string {
	if o.Agents == "auto" || o.Agents == "none" {
		return nil
	}
	var ids []string
	for id := range strings.SplitSeq(o.Agents, ",") {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// The kinds of items.
const (
	kindLink     = "link"
	kindUnit     = "systemd-unit"
	kindLaunchd  = "launchd-agent"
	kindTask     = "windows-task"
	kindUserPath = "user-path"
	// the quick tunnel's, where Spiffa's server runs it (KeepTunnel)
	kindProcess   = "tunnel-process"
	kindWSLConfig = "wslconfig"
	// a client's: its MCP entry, as its own command added it, or as a table
	// of its TOML config; and its session-start hook
	kindAgentMCP  = "agent-mcp"
	kindAgentTOML = "agent-toml"
	kindAgentHook = "agent-hook"
	// the agents' skill in spiffa's home, which every link to it names
	kindSkillCopy = "skill-copy"
)

// Item is one thing install wrote, as install.json records it.
type Item struct {
	Kind string `json:"kind"`
	// Client is the agent client the item connects (agents.Client.ID), ""
	// for one that is no client's, or every client's.
	Client string `json:"client,omitempty"`
	// Path is the link or file written, or the task's name.
	Path string `json:"path"`
	// Section is the .wslconfig section a setting is in.
	Section string `json:"section,omitempty"`
	// Content is exactly what was written: a link's target, a file's
	// content, the entry, table or line added, the task's command.
	Content string `json:"content"`
	// Pending is what spiffa is writing in place of Content, recorded before
	// it does (installer.begin) and gone once it has. So what is there after
	// an install that failed or was killed half-way is still known as
	// spiffa's, and the next one finishes it.
	Pending string `json:"pending,omitempty"`
	// Program is the program a service runs (ServerService).
	Program string `json:"program,omitempty"`
	// Restart tells that a service runs something older than what is written:
	// its program or what starts it changed, and its restart has not
	// succeeded yet. It is recorded before the change, so that an install
	// after one that failed or was killed half-way restarts it.
	Restart bool `json:"restart,omitempty"`
	// Backup is a copy of the file as it was before spiffa first changed it.
	Backup string `json:"backup,omitempty"`
	// Created tells that the file an entry, table or line is in was not
	// there before spiffa first changed it: uninstall removes it when it holds
	// nothing else.
	Created bool `json:"created,omitempty"`
	// NoFinalNewline tells that the file did not end with a newline before
	// spiffa first changed it, as uninstall leaves it again.
	NoFinalNewline bool `json:"no_final_newline,omitempty"`
}

// same tells whether two items are of the same thing.
func (it Item) same(other Item) bool {
	return it.Kind == other.Kind && it.Path == other.Path && it.Section == other.Section
}

// wrote tells whether content, as it is found, is what spiffa wrote: the
// Content, or the Pending of an install that ended before it recorded it.
func (it Item) wrote(content string) bool {
	return content == it.Content || it.Pending != "" && content == it.Pending
}

// record is install.json.
type record struct {
	Items []Item `json:"items"`
	// Choices are what the user left out of the agent clients, by their ID.
	Choices map[string]Choice `json:"choices,omitempty"`
}

// installer is one install or uninstall.
type installer struct {
	ctx  context.Context
	env  Env
	path string
	rec  record
	// remote is remote access as this install is to leave it.
	remote remoteSetup
	// theirs are the items of install.json that are another Spiffa's
	// (setTheirsApart); homes has which folders a Spiffa lives in, once asked
	// (lives), and empty is the one with a Spiffa that nobody used.
	theirs []theirItem
	homes  map[string]bool
	empty  string
	// found tells that install.json does not list the quick tunnel's service
	// (takeTunnelIn).
	found bool
	// anew tells that the service install.json lists has no file any more: what
	// this home's install wrote was taken away as a whole, as by a copy's that
	// had taken it over, and not by the user.
	anew bool
}

func open(ctx context.Context, env Env) (*installer, error) {
	in := &installer{ctx: ctx, env: env, path: filepath.Join(env.Server.Home, "install.json")}
	data, err := os.ReadFile(in.path)
	if err == nil {
		err = json.Unmarshal(data, &in.rec)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("reading %s: %w", in.path, err)
	}
	in.rec.Items = migrateItems(in.rec.Items)
	in.setTheirsApart()
	in.takeTunnelIn(false)
	return in, nil
}

// openLocked is open for what changes the home: one lock in it, held until
// unlock, has installs, connects, disconnects and uninstalls take turns, so
// that none writes over what another recorded.
func openLocked(ctx context.Context, env Env) (in *installer, unlock func(), err error) {
	home := env.Server.Home
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(home, "install.lock")
	// an ended context tries once
	tried, cancel := context.WithCancel(ctx)
	cancel()
	unlock, err = filelock.Lock(tried, path)
	if errors.Is(err, context.Canceled) && ctx.Err() == nil {
		fmt.Fprintln(env.Out, "Waiting for another spiffa install, connect or uninstall to end.")
		unlock, err = filelock.Lock(ctx, path)
	}
	if err != nil {
		return nil, nil, err
	}
	if in, err = open(ctx, env); err != nil {
		unlock()
		return nil, nil, err
	}
	return in, unlock, nil
}

// Install installs this spiffa (Env.Server's Layout.Exe). It checks first
// that what it needs is there, then writes item after item, recording each
// in install.json at once. Installing again finds what it wrote and leaves
// it, and points ~/.local/bin/spiffa at another program when that one
// installs; it never replaces what it did not write.
func Install(ctx context.Context, env Env, opts Options) error {
	env.TakeService = opts.TakeService
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return err
	}
	defer unlock()
	if err := in.checkRemote(opts); err != nil {
		return err
	}
	if opts.Remote == config.RemoteQuickTunnel {
		if err := in.getCloudflared(in.tellDownload()); err != nil {
			return err
		}
	}
	for _, it := range in.rec.Items {
		if it.Kind == kindUnit || it.Kind == kindLaunchd {
			_, err := os.Lstat(it.Path)
			in.anew = in.anew || errors.Is(err, fs.ErrNotExist)
		}
	}
	m := in.manager(opts)
	if none, ok := m.(noManager); ok && none.another != nil && opts.TakeService {
		return fmt.Errorf("--take-service takes the service over from an empty Spiffa alone, and %s is not empty, or runs", none.another.Whose())
	}
	jobs, err := in.jobs(m)
	if err != nil {
		return err
	}
	windows := env.WSL && !opts.NoWindows && m.name() != ""
	for _, check := range []func() error{
		in.checkProgram,
		func() error { return m.check(jobs) },
		func() error { return in.checkAgents(opts) },
		func() error { return in.checkWSL(opts, windows) },
	} {
		if err := check(); err != nil {
			return err
		}
	}
	steps := []func() error{in.onPath, func() error { return in.setUpRemote(m) },
		func() error { return in.tunnelConfigFor(jobs) }, func() error { return in.notePrograms(m) }, func() error { return m.install(jobs) }}
	if serviceRuns(m) {
		steps = append(steps, in.checkServicePath)
	}
	var unconnected, unsure []string
	if opts.Agents != "none" {
		steps = append(steps, func() (err error) {
			unconnected, unsure, err = in.agents(opts.clients())
			return err
		})
	}
	if opts.WSLConfig {
		steps = append(steps, in.wslconfig)
	}
	// last: Windows may refuse the task, which checkWSL cannot tell before,
	// and the rest is installed then
	if windows {
		steps = append(steps, in.wslTask)
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	last := fmt.Sprintf("Spiffa is installed from %s; %s lists what was written.", env.Server.Layout.Exe, in.path)
	if len(unconnected) > 0 {
		last += " Not connected, for what their lines say: " + strings.Join(unconnected, ", ") + "."
	}
	if len(unsure) > 0 {
		last += " Spiffa cannot tell whether these are: " + strings.Join(unsure, ", ") + "."
	}
	in.say("%s", last)
	for _, words := range in.remoteWords(m) {
		in.say("%s", words)
	}
	return nil
}

// notePrograms notes the programs for the server that m runs (Env.NotePrograms)
// before m starts it, so that it starts once with all that is new for it.
func (in *installer) notePrograms(m manager) error {
	if !serviceRuns(m) || in.env.NotePrograms == nil || !in.env.NotePrograms(in.ctx) {
		return in.ctx.Err()
	}
	return in.serverToRestart()
}

// tellDownload says that cloudflared is downloaded, once it starts.
func (in *installer) tellDownload() func(done, total int64) {
	told := false
	return func(_, total int64) {
		if !told {
			told = true
			in.say("Downloading Cloudflare's cloudflared, %d MB, for the quick tunnel.", total/1e6)
		}
	}
}

// The checks refuse an install that would stop halfway for want of a
// program or a file. checkProgram is of this program, which is installed.
func (in *installer) checkProgram() error {
	if _, err := os.Stat(in.env.Server.Layout.Exe); err != nil {
		return fmt.Errorf("finding the program to install: %w", err)
	}
	return nil
}

func (in *installer) checkAgents(opts Options) error {
	if err := CheckClients(opts.clients()); err != nil {
		return fmt.Errorf("--agents: %w", err)
	}
	return nil
}

// agents connects the clients ids, else every one found, and names the ones
// that are here, or were asked for, and end up not connected, and the ones
// of which spiffa cannot tell. What fails of one is in its line, and stops
// nothing: the next install tries it again.
func (in *installer) agents(ids []string) (unconnected, unsure []string, err error) {
	reports, err := in.connect(ids, ConnectOptions{Skill: true})
	for _, r := range reports {
		switch {
		case r.Unsure:
			unsure = append(unsure, r.Client.Name)
		case (r.Found.Here || r.asked) && !r.Choice.Disconnected && !r.Connected():
			unconnected = append(unconnected, r.Client.Name)
		}
	}
	return unconnected, unsure, err
}

// checkWSL is of the Windows beside WSL, for --wslconfig and, with task, the
// task that starts WSL at log on.
func (in *installer) checkWSL(opts Options, task bool) error {
	if opts.WSLConfig && !in.env.WSL {
		return errors.New("--wslconfig is for a Spiffa in WSL, and this system is not")
	}
	if !task {
		return nil
	}
	if in.env.Distro == "" {
		return errors.New("WSL_DISTRO_NAME is not set, so the Windows task cannot name this distribution: run spiffa install in WSL, or give --no-windows")
	}
	if in.env.System32 == "" {
		return errors.New("no Windows in reach to start WSL at log on: give --no-windows")
	}
	if _, err := os.Stat(filepath.Join(in.env.System32, "schtasks.exe")); err != nil {
		return fmt.Errorf("no Windows here to start WSL at log on (%w): give --no-windows", err)
	}
	return nil
}

// oneLine is err's text on one line.
func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}

// program is the path that the service, and the agents' entries, run spiffa
// by: one that stays when an update replaces the program. It is
// ~/.local/bin/spiffa when install links it there, else the name this
// program has on the PATH already, as an installer put it there.
func (in *installer) program() (string, error) {
	path, _ := in.place()
	return path, nil
}

// place is where program is, and whether install links it there: it does
// unless this program has that name already, by no link of install's, or
// the link is another Spiffa's, to another program: then it is this program's
// own path.
func (in *installer) place() (path string, link bool) {
	if in.env.OS == "windows" {
		return in.env.Server.Layout.Exe, false
	}
	linked := binaryPath(in.env.Home)
	if _, ours := in.earlier(Item{Kind: kindLink, Path: linked}); ours {
		return linked, true
	}
	onPath, _ := proc.LookPathIn("spiffa", in.env.Path)
	for _, path := range []string{onPath, linked} {
		if in.isThis(path) {
			return path, false
		}
	}
	if in.linkedBy(linked) != "" {
		if own, err := filepath.EvalSymlinks(in.env.Server.Layout.Exe); err == nil {
			return own, false
		}
		return in.env.Server.Layout.Exe, false
	}
	return linked, true
}

// isThis tells whether the file at path is this program.
func (in *installer) isThis(path string) bool {
	if path == "" {
		return false
	}
	this, err := os.Stat(in.env.Server.Layout.Exe)
	if err != nil {
		return false
	}
	there, err := os.Stat(path)
	return err == nil && os.SameFile(this, there)
}

// onPath puts this program on the PATH: it links ~/.local/bin/spiffa to it,
// unless the program has a name there already (place). It says so when a
// shell does not find it by that link.
// On Windows, where a link to a program needs rights few users have, its
// folder goes on the user's PATH instead (userPath).
func (in *installer) onPath() error {
	if in.env.OS == "windows" {
		return in.userPath()
	}
	path, link := in.place()
	if linked := binaryPath(in.env.Home); !link && in.linkedBy(linked) != "" && !in.isThis(linked) {
		in.say("Left %s: it is the one of the Spiffa of %s. This Spiffa runs as %s.", linked, in.linkedBy(linked), path)
		return nil
	}
	if !link {
		in.say("This spiffa is at %s already, so install links none.", path)
		return nil
	}
	// its own path: the program may have been started by the link itself
	target, err := filepath.EvalSymlinks(in.env.Server.Layout.Exe)
	if err != nil {
		return err
	}
	// the server runs the program before until it is restarted
	if earlier, ok := in.earlier(Item{Kind: kindLink, Path: path}); ok && earlier.Content != target {
		if err := in.serverToRestart(); err != nil {
			return err
		}
	}
	_, err = in.link("", path, target)
	if err != nil {
		return err
	}
	switch found, _ := proc.LookPathIn("spiffa", in.env.Path); {
	case found == "":
		in.say("%s is not on your PATH: add it, so that your shell and the agents find spiffa.", filepath.Dir(path))
	case !in.isThis(found):
		in.say("Another spiffa, %s, comes before %s on your PATH.", found, path)
	}
	return nil
}

// serverToRestart records that the server's service, when install set one
// up, is to be restarted (Item.Restart).
func (in *installer) serverToRestart() error {
	for i, it := range in.rec.Items {
		if it.Kind == kindUnit && filepath.Base(it.Path) == serverUnit || it.Kind == kindLaunchd && in.service(it).Name == launchdLabel {
			in.rec.Items[i].Restart = true
			return in.save()
		}
	}
	return nil
}

// restarted records that the service of item runs what is written.
func (in *installer) restarted(item Item) error {
	i := slices.IndexFunc(in.rec.Items, item.same)
	if i < 0 || !in.rec.Items[i].Restart {
		return nil
	}
	in.rec.Items[i].Restart = false
	return in.save()
}

// binaryPath is the link to spiffa on the PATH of the user whose home is
// home.
func binaryPath(home string) string {
	return filepath.Join(home, ".local", "bin", "spiffa")
}

// ServerService is the service that install set up to run the server of cfg:
// install.json in cfg's home lists its unit or its launchd agent, or is
// without one that is there (unlisted), whose file
// runs the server of that home on cfg's port; one that names no home runs the
// user's standard one, and one that names no port the home's own. A record of
// Spiffa 0.2.4 or earlier names no program: it is the link it made,
// ~/.local/bin/spiffa.
func ServerService(cfg config.Config) (svc.Service, bool) {
	in, err := open(context.Background(), Env{Server: cfg})
	if err != nil {
		return svc.Service{}, false
	}
	items := slices.Clone(in.rec.Items)
	if it, ok := in.unlisted(serverJobName, false); ok {
		items = append(items, it) // last, as one that is listed goes before
	}
	for _, it := range items {
		if it.Kind != kindUnit && it.Kind != kindLaunchd {
			continue
		}
		service := in.service(it)
		if service.Name != serverUnit && service.Name != launchdLabel {
			continue
		}
		variables, err := service.Kind.Variables(it.Path)
		if err != nil || !links.Same(cmp.Or(variables["SPIFFA_HOME"], service.Standard), cfg.Home) ||
			cmp.Or(variables["SPIFFA_PORT"], portSetting(cfg.Home), strconv.Itoa(config.DefaultPort)) != strconv.Itoa(cfg.Port) {
			continue
		}
		if service.Program == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return svc.Service{}, false
			}
			service.Program = binaryPath(home)
		}
		return service, true
	}
	return svc.Service{}, false
}

// service is the service of it, a unit or a launchd agent of this Spiffa's.
// What its manager runs under that name may be another's (svc.Service.Ours).
func (in *installer) service(it Item) svc.Service {
	s := in.unmoved(it)
	if it.Kind == kindUnit || it.Kind == kindLaunchd {
		s.Was = in.movedFrom(s)
	}
	return s
}

// unmoved is service without where its home was before (svc.Service.Was).
func (in *installer) unmoved(it Item) svc.Service {
	s := svc.Service{Kind: svc.Systemd, Name: filepath.Base(it.Path), Program: it.Program, File: it.Path, Home: in.env.Server.Home}
	if it.Kind == kindLaunchd {
		s.Kind, s.Name = svc.Launchd, strings.TrimSuffix(s.Name, ".plist")
	}
	s.Standard = in.standard()
	switch s.Name {
	case tunnelUnit:
		s.NamedIn = filepath.Join(filepath.Dir(it.Path), serverUnit)
	case launchdTunnelLabel:
		s.NamedIn = filepath.Join(filepath.Dir(it.Path), launchdLabel+".plist")
	}
	return s
}

// movedFrom is the home that this Spiffa's was moved from, as the file tells
// that names the home of s (svc.Service.Named): install.json lists it as this
// Spiffa wrote it, and where the home it names was, no Spiffa lives any more
// (lives). "", when the file names this home, or one that a Spiffa has.
func (in *installer) movedFrom(s svc.Service) string {
	home := s.Named()
	if home == "" || links.Same(home, s.Home) || !in.wroteFile(s) || in.lives(home) {
		return ""
	}
	return home
}

// xmlText is s as the text of an XML element.
func xmlText(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a Builder takes all of it
	return b.String()
}

// ServiceSummary names the service that install set up for the server of cfg,
// as install.json lists it, and the task that starts WSL for it, such as
// "systemd unit spiffa.service, and the WSL log-on task"; "" without one.
func ServiceSummary(cfg config.Config) string {
	in, err := open(context.Background(), Env{Server: cfg})
	if err != nil {
		return ""
	}
	service, wsl := "", ""
	for _, it := range in.rec.Items {
		switch {
		case it.Kind == kindUnit && filepath.Base(it.Path) == serverUnit:
			service = "systemd unit " + serverUnit
		case it.Kind == kindLaunchd && in.service(it).Name == launchdLabel:
			service = "LaunchAgent " + launchdLabel
		case it.Kind == kindTask && it.Path == nativeTaskName:
			service = "Windows log-on task " + nativeTaskName
		case it.Kind == kindTask && it.Path == taskName:
			wsl = ", and the WSL log-on task"
		}
	}
	if service == "" {
		return ""
	}
	return service + wsl
}

// Uninstall removes what install.json lists, the last written first: an
// item only while it is still as spiffa wrote it and no other Spiffa's
// (setTheirsApart), and units after stopping and disabling them, also the quick
// tunnel's that it does not list (takeTunnelIn). It stops this home's server,
// whoever started it. Spiffa's data stays. When it stops on an error,
// install.json keeps the items not removed yet. A client's item it could not
// remove does not stop it: the rest goes, that item stays recorded, and the
// error names it.
func Uninstall(ctx context.Context, env Env) error {
	if _, err := os.Stat(env.Server.Home); errors.Is(err, fs.ErrNotExist) {
		// no home to lock, nor anything in it
		(&installer{env: env}).say("Nothing to uninstall: %s lists nothing.", filepath.Join(env.Server.Home, "install.json"))
		return nil
	}
	in, unlock, err := openLocked(ctx, env)
	if err != nil {
		return err
	}
	defer unlock()
	// the user's choices for the clients go with the rest
	in.rec.Choices = nil
	// what is another Spiffa's is that one's to remove; of an empty one's, the
	// user may take it first (emptyWords)
	in.sayTheirs(func(Item) bool { return true })
	in.theirs = slices.DeleteFunc(in.theirs, func(it theirItem) bool { return !in.empties(it.home) })
	in.takeTunnelIn(true)
	if len(in.rec.Items) == 0 {
		if err := in.endServer(); err != nil {
			return err
		}
		if err := in.removeTunnelRest(); err != nil {
			return err
		}
		in.say("Nothing to uninstall: %s lists nothing.", in.path)
		return in.save()
	}
	items := slices.Clone(in.rec.Items)
	slices.Reverse(items)
	stopped, reload := false, false
	var failed []error
	for _, it := range items {
		var err error
		switch it.Kind {
		case kindUnit:
			if !stopped {
				reload, err = in.stopUnits(in.rec.Items...)
				stopped = true
			}
			if err == nil {
				err = in.removeService(it)
			}
		case kindLaunchd:
			err = in.removeAgent(it)
		case kindProcess:
			err = in.removeProcess()
		case kindTask:
			err = in.removeTask(it)
		case kindUserPath:
			err = in.removeUserPath(it)
		case kindWSLConfig:
			err = in.removeWSLSetting(it)
		default:
			err = in.remove(it)
		}
		if err != nil && it.Client != "" && ctx.Err() == nil {
			failed = append(failed, err)
			continue
		}
		if err == nil {
			err = in.forget(it)
		}
		if err != nil {
			return err
		}
	}
	if reload {
		if err := in.systemctl(nil, "daemon-reload"); err != nil {
			return err
		}
	}
	if err := in.endServer(); err != nil {
		return errors.Join(append(failed, err)...)
	}
	if err := in.removeTunnelRest(); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("the rest is uninstalled; spiffa uninstall again removes what is left: %w", errors.Join(failed...))
	}
	in.say("Spiffa is uninstalled; its data stays in %s.", env.Server.Home)
	return nil
}

// endServer stops the server of this home's that runs still once its service is
// gone, as one that a command started, or that a service runs which
// install.json does not list: that one's file was there before, and stays.
func (in *installer) endServer() error {
	if in.env.StopServer == nil {
		return nil
	}
	stopped, err := in.env.StopServer(in.ctx)
	switch {
	case err != nil:
		return err
	case stopped.Service != "":
		in.say("Stopped %s. Its file stays, as install.json does not list it: it starts Spiffa again at the next log in.", stopped.Service)
	case stopped.Found:
		in.say("Stopped the server.")
	}
	return nil
}

// removeTunnelRest removes what there is of the quick tunnel beside its
// service: what runs of it, what it ran with, and Spiffa's own copy of
// cloudflared.
func (in *installer) removeTunnelRest() error {
	if err := in.removeProcess(); err != nil {
		return err
	}
	return errors.Join(in.removeTunnelConfig(), cloudflared.Remove(in.env.Server.Home))
}

// remove removes a link, or an item Connect wrote, while it is still as
// spiffa wrote it.
func (in *installer) remove(it Item) error {
	switch it.Kind {
	case kindLink:
		return in.unlink(it)
	case kindAgentMCP:
		return in.removeOwnCommandMCP(it)
	case kindAgentTOML:
		return in.removeTOMLTable(it)
	case kindAgentHook:
		return in.removeHook(it)
	case kindSkillCopy:
		return in.removeSkillCopy()
	}
	return fmt.Errorf("%s lists an unknown kind of item: %s", in.path, it.Kind)
}

// begin records that spiffa is about to write item, as its Pending beside
// what an earlier install wrote. keep ends it.
func (in *installer) begin(item Item) error {
	item.Pending = item.Content
	if earlier, ok := in.earlier(item); ok {
		item.Content = earlier.Content
	}
	return in.keep(item)
}

// keep records item in install.json, in place of an earlier record of the
// same thing; a backup recorded earlier stays recorded, and so does how its
// file was before spiffa first changed it.
func (in *installer) keep(item Item) error {
	// what was another's is this one's from now on
	in.theirs = slices.DeleteFunc(in.theirs, func(it theirItem) bool { return item.same(it.Item) })
	i := slices.IndexFunc(in.rec.Items, item.same)
	if i < 0 {
		in.rec.Items = append(in.rec.Items, item)
		return in.save()
	}
	earlier := in.rec.Items[i]
	if item.Backup == "" {
		item.Backup = earlier.Backup
	}
	item.Created, item.NoFinalNewline = earlier.Created, earlier.NoFinalNewline
	in.rec.Items[i] = item
	return in.save()
}

// firstState sets on item, a part of the file data that install adds, how
// that file was before spiffa first changed it: as install.json records it
// for a part added earlier, else as data is now, nil when there is no
// file. What a client's own command wrote into it is no change of spiffa's.
func (in *installer) firstState(item *Item, data []byte, exists bool) {
	for _, it := range in.rec.Items {
		if it.Path == item.Path && it.Kind != kindAgentMCP {
			item.Created, item.NoFinalNewline = it.Created, it.NoFinalNewline
			return
		}
	}
	item.Created, item.NoFinalNewline = !exists, exists && !bytes.HasSuffix(data, []byte("\n"))
}

// putBack writes data, it's file with spiffa's part taken out, and says done.
// Once no other part of the file is recorded, the file is as it was before
// spiffa first changed it around what others wrote since: without a final
// newline when it had none, and gone when spiffa made it and nothing else is
// in it, as empty tells.
func (in *installer) putBack(it Item, data []byte, empty func([]byte) bool, done string) error {
	last := !slices.ContainsFunc(in.rec.Items, func(other Item) bool { return other.Path == it.Path && !other.same(it) })
	if last && it.Created && empty(data) {
		if err := os.Remove(it.Path); err != nil {
			return err
		}
		in.say("%s", done)
		in.say("Removed %s, which spiffa made and nothing else is in.", it.Path)
		return nil
	}
	if last && it.NoFinalNewline {
		for _, newline := range []string{"\r\n", "\n"} {
			if bytes.HasSuffix(data, []byte(newline)) {
				data = data[:len(data)-len(newline)]
				break
			}
		}
	}
	if err := writeAtomic(it.Path, data, 0o644); err != nil {
		return err
	}
	in.say("%s", done)
	return nil
}

// blank tells whether data holds nothing but white space.
func blank(data []byte) bool {
	return len(bytes.TrimSpace(data)) == 0
}

// forget takes item out of install.json.
func (in *installer) forget(item Item) error {
	in.rec.Items = slices.DeleteFunc(in.rec.Items, item.same)
	return in.save()
}

// save writes install.json, or removes it when it lists nothing.
func (in *installer) save() error {
	all := in.rec
	all.Items = slices.Clone(in.rec.Items)
	for _, it := range in.theirs {
		all.Items = append(all.Items, it.Item)
	}
	if len(all.Items) == 0 && len(all.Choices) == 0 {
		if err := os.Remove(in.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(in.env.Server.Home, 0o700); err != nil {
		return err
	}
	return writeAtomic(in.path, append(data, '\n'), 0o600)
}

// earlier is install.json's item of the same thing as item.
func (in *installer) earlier(item Item) (Item, bool) {
	i := slices.IndexFunc(in.rec.Items, item.same)
	if i < 0 {
		return Item{}, false
	}
	return in.rec.Items[i], true
}

// keepFound records item, which install finds as it would write it, only
// when install.json lists it already: one that was there before spiffa is
// someone else's, which uninstall is to leave, and install says so.
func (in *installer) keepFound(item Item, what string) error {
	if _, ok := in.earlier(item); ok {
		return in.keep(item)
	}
	in.say("Left %s as it is: it was there before spiffa, so uninstall leaves it too.", what)
	return nil
}

func (in *installer) say(format string, args ...any) {
	fmt.Fprintf(in.env.Out, format+"\n", args...)
}

// run runs a program; a failure reads as its output.
func (in *installer) run(program string, args ...string) (string, error) {
	return in.runWith(nil, program, args...)
}

// runWith is run with environ for the program's environment, nil for this
// one's.
func (in *installer) runWith(environ []string, program string, args ...string) (string, error) {
	return in.runFor(commandTimeout, environ, program, args...)
}

// runFor is runWith of a program that is to end within limit.
func (in *installer) runFor(limit time.Duration, environ []string, program string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(in.ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = environ
	out, err := output(cmd)
	if err != nil && ctx.Err() != nil && in.ctx.Err() == nil {
		err = fmt.Errorf("it did not end within %s", limit)
	}
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", filepath.Base(program), strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// stopping is act, which may have manager stop the server, and says so when
// that takes longer than a moment.
func (in *installer) stopping(manager string, act func() error) error {
	acted := make(chan error, 1)
	go func() { acted <- act() }()
	select {
	case err := <-acted:
		return err
	case <-time.After(saysAfter):
		in.say("Waiting for %s to stop what runs: the server has up to %d minutes, as a migration of its database is not cut short.", manager, int(svc.StopWait.Minutes()))
	}
	return <-acted
}

// outputWait is how long output waits for the output of a command that ended,
// when something it started holds it open.
const outputWait = 2 * time.Second

// output runs cmd, made with a context, and is what it wrote. A client's
// command may be a script that runs the program: when the context ends, what
// the command started ends with it (proc), and output returns soon after,
// whoever holds its output open. A command that ended well and left
// something running is done.
func output(cmd *exec.Cmd) ([]byte, error) {
	tree, err := proc.Prepare(cmd, proc.Options{Group: true})
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Cancel = tree.Kill
	cmd.WaitDelay = outputWait
	if err := tree.Start(); err != nil {
		return nil, err
	}
	err = cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	return out.Bytes(), err
}

// link makes path a link to target, a folder, or on Unix a file, for client
// (Item.Client). A link spiffa made before, as install.json records it, it
// points at target, and tells it did; anything else at path stops it, another
// Spiffa's as an anothersLink. It records first what it is about to make
// (begin).
func (in *installer) link(client, path, target string) (repointed bool, err error) {
	item := Item{Kind: kindLink, Client: client, Path: path, Content: target}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := in.begin(item); err != nil {
			return false, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
		if err := links.Dir(target, path); err != nil {
			return false, err
		}
		in.say("Linked %s to %s.", path, target)
	case err != nil:
		return false, err
	case !links.Is(info):
		return false, fmt.Errorf("%s is there already and spiffa did not make it: move it away, then install again", path)
	default:
		current, err := links.Target(path)
		if err != nil {
			return false, err
		}
		earlier, ok := in.earlier(item)
		if !ok {
			// the same link, by the way of a folder that is a link
			if earlier, ok = in.samePlace(item); ok && current == target {
				return false, in.keep(item)
			}
		}
		if current == target {
			return false, in.keepFound(item, path+", a link to "+target+",")
		}
		if home := in.linkedBy(path); home != "" {
			return false, anothersLink{path, home}
		}
		if !ok || !earlier.wrote(current) {
			return false, fmt.Errorf("%s links to %s, which spiffa did not make: move it away, then install again", path, current)
		}
		if err := in.begin(item); err != nil {
			return false, err
		}
		// a new link in its place at once; Windows renames nothing over a
		// junction, which goes first there
		next := path + ".spiffa-new"
		if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		if err := links.Dir(target, next); err != nil {
			return false, err
		}
		if runtime.GOOS == "windows" {
			if err := os.Remove(path); err != nil {
				return false, err
			}
		}
		if err := os.Rename(next, path); err != nil {
			return false, err
		}
		in.say("Pointed %s at %s instead of %s.", path, target, current)
		repointed = true
	}
	return repointed, in.keep(item)
}

// unlink removes a link spiffa made while it still links where spiffa made it
// link.
func (in *installer) unlink(it Item) error {
	current, err := links.Target(it.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		in.say("%s is gone already.", it.Path)
	case err == nil && in.sharesPlace(it):
		// another item is this same link, which goes with the last of them
	case err == nil && it.wrote(current):
		if err := os.Remove(it.Path); err != nil {
			return err
		}
		in.say("Removed %s.", it.Path)
	default:
		in.say("Kept %s: it is no longer spiffa's link to %s.", it.Path, it.Content)
	}
	return nil
}

// file writes a whole file, item's, with its content, and records item. One
// spiffa wrote before, as install.json records it, it rewrites, and tells it
// did; anything else at its path stops it. It records first what it is about
// to write (begin).
func (in *installer) file(item Item) (rewrote bool, err error) {
	path, content := item.Path, item.Content
	earlier, recorded := in.earlier(item)
	old, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := in.begin(item); err != nil {
			return false, err
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return false, err
		}
		if err := writeAtomic(path, []byte(content), 0o644); err != nil {
			return false, err
		}
		in.say("Wrote %s.", path)
	case err != nil:
		return false, err
	case string(old) == content:
		return false, in.keepFound(item, path)
	case recorded && earlier.wrote(string(old)):
		if err := in.begin(item); err != nil {
			return false, err
		}
		if err := writeAtomic(path, []byte(content), 0o644); err != nil {
			return false, err
		}
		in.say("Rewrote %s.", path)
		rewrote = true
	default:
		return false, fmt.Errorf("%s is there already and spiffa did not write it: move it away, then install again", path)
	}
	return rewrote, in.keep(item)
}

// removeFile removes a file spiffa wrote while it still holds what spiffa wrote.
func (in *installer) removeFile(it Item) error {
	data, err := os.ReadFile(it.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		in.say("%s is gone already.", it.Path)
	case err != nil:
		return err
	case it.wrote(string(data)):
		if err := os.Remove(it.Path); err != nil {
			return err
		}
		in.say("Removed %s.", it.Path)
	default:
		in.say("Kept %s: it was changed since spiffa wrote it.", it.Path)
	}
	return nil
}

// writeAtomic replaces the file at path with data at once, keeping its mode,
// or giving a new one perm. A link is followed: the file it names is
// written.
func writeAtomic(path string, data []byte, perm fs.FileMode) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if info, err := os.Stat(path); err == nil {
		perm = info.Mode().Perm()
	}
	next, err := tempFile(path, data, perm, true)
	if err != nil {
		return err
	}
	if err := os.Rename(next, path); err != nil {
		_ = os.Remove(next)
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// backUp copies the file at path to path.spiffa-backup, once: the backup is
// of the file as it was before spiffa first changed it. It returns the
// backup, or "" when there is no file to back up.
func backUp(path string) (string, error) {
	backup := path + ".spiffa-backup"
	if _, err := os.Lstat(backup); err == nil {
		return backup, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return backup, writeAtomic(backup, data, info.Mode().Perm())
}
