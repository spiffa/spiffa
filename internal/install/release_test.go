package install

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/skills"
)

// release has a program in no checkout install, at path in the test's
// folder.
func (f *fixture) release(path ...string) string {
	exe := filepath.Join(append([]string{f.root}, path...)...)
	f.write(exe, "#!/bin/sh\n", 0o755)
	f.env.Server.Layout = layout.Layout{Exe: exe}
	return exe
}

// said fails the test unless install or uninstall said text.
func (f *fixture) said(text string) {
	f.t.Helper()
	if !strings.Contains(f.out.String(), text) {
		f.t.Errorf("it does not say %q:\n%s", text, f.out)
	}
}

// A program in no checkout installs as a checkout's build does: linked into
// ~/.local/bin, which the unit runs, as ServerService tells.
func TestInstallFromAReleaseBinary(t *testing.T) {
	f := newFixture(t)
	exe := f.release("downloads", "spiffa")
	f.install(Options{Agents: "none", NoWindows: true})
	link := f.home(".local", "bin", "spiffa")
	f.wantLink(link, exe)
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), f.serverUnit())
	if s, ok := ServerService(f.env.Server); !ok || s.Program != link {
		t.Errorf("ServerService = %+v %v, want its program %s", s, ok, link)
	}
	if record := f.read(filepath.Join(f.env.Server.Home, "install.json")); !strings.Contains(record, `"program": "`+link+`"`) {
		t.Errorf("install.json does not record the unit's program:\n%s", record)
	}
	f.said(f.home(".local", "bin") + " is not on your PATH")
	f.uninstall()
	f.wantGone(link)
	f.wantFile(exe, "#!/bin/sh\n")

	f.env.Server.Layout.Exe = filepath.Join(f.root, "gone")
	f.env.Path = filepath.Join(f.root, "bin")
	if err := Install(context.Background(), f.env, Options{Agents: "none", NoWindows: true}); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Errorf("installing a program that is not there: %v", err)
	}
	f.wantGone(link)
}

// A Linux that is not in WSL gets no Windows task, with no flag to leave it
// out, and has no .wslconfig to change.
func TestPlainLinuxHasNoWindowsTask(t *testing.T) {
	f := newFixture(t)
	f.env.WSL, f.env.Distro = false, ""
	f.env.Linger = filepath.Join(f.root, "linger", "nobody")
	f.install(Options{Agents: "none"})
	f.wantCalls("install", unitCalls()...)
	if got := f.recorded(); len(got) != 3 || slices.ContainsFunc(got, func(it string) bool { return strings.HasPrefix(it, kindTask) }) {
		t.Errorf("install.json records %q", got)
	}
	f.said("only while you are logged in")
	if strings.Contains(f.out.String(), "WSL") {
		t.Errorf("install speaks of WSL:\n%s", f.out)
	}

	before := f.snapshot()
	if err := Install(context.Background(), f.env, Options{WSLConfig: true}); err == nil || !strings.Contains(err.Error(), "--wslconfig") {
		t.Errorf("--wslconfig outside WSL: %v", err)
	}
	if after := f.snapshot(); !reflect.DeepEqual(after, before) {
		t.Error("install --wslconfig outside WSL wrote before it refused")
	}
}

// A program that has a name on the PATH already, as an installer gives it,
// is run by that name, and install links none.
func TestProgramOnPathIsLeftAlone(t *testing.T) {
	f := newFixture(t)
	exe := f.release("opt", "Spiffa", "spiffa")
	named := filepath.Join(f.root, "usr", "bin", "spiffa")
	if err := os.MkdirAll(filepath.Dir(named), 0o755); err != nil {
		t.Fatal(err)
	}
	testenv.Symlink(t, exe, named)
	f.env.Path = filepath.Dir(named) + string(os.PathListSeparator) + f.env.Path
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantGone(f.home(".local", "bin", "spiffa"))
	unit := fmt.Sprintf(wantServerUnit, named, f.env.Server.Home, f.servicePath())
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), unit)
	if s, ok := ServerService(f.env.Server); !ok || s.Program != named {
		t.Errorf("ServerService = %+v %v, want its program %s", s, ok, named)
	}
	if target, err := LocalTarget(f.env); err != nil || target.Spiffa != named {
		t.Errorf("the agents' clients start %q, %v; want %s", target.Spiffa, err, named)
	}
	f.uninstall()
	f.wantLink(named, exe)
}

// Another spiffa on the PATH is no name of this program: install links this
// one, and says which one a shell finds.
func TestAnotherSpiffaOnThePath(t *testing.T) {
	f := newFixture(t)
	exe := f.release("opt", "spiffa")
	other := filepath.Join(f.root, "usr", "bin", "spiffa")
	f.write(other, "#!/bin/sh\n# another\n", 0o755)
	link := f.home(".local", "bin", "spiffa")
	f.env.Path = strings.Join([]string{filepath.Dir(other), filepath.Dir(link), f.env.Path}, string(os.PathListSeparator))
	f.install(Options{Agents: "none", NoWindows: true})
	f.wantLink(link, exe)
	f.said("Another spiffa, " + other + ", comes before " + link + " on your PATH.")

	// first on the PATH, the link needs no word of it
	f.env.Path = filepath.Dir(link) + string(os.PathListSeparator) + f.env.Path
	f.out.Reset()
	f.install(Options{Agents: "none", NoWindows: true})
	if out := f.out.String(); strings.Contains(out, "on your PATH") {
		t.Errorf("install with its link first on the PATH says:\n%s", out)
	}
}

// Without a session of systemd's for this user no service runs the server,
// and no Windows task starts WSL for it; the rest is installed, and units of
// an earlier install stay.
func TestNoUserBusMeansOnDemand(t *testing.T) {
	f := newFixture(t)
	f.spiffaEnv("SPIFFA_REMOTE=off\n")
	t.Setenv("SPIFFA_FAKE_NO_BUS", "1")
	f.install(Options{})
	f.wantCalls("install", unitCalls()[0], []string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", wantClaudeMCP})
	f.wantGone(f.home(".config", "systemd"))
	f.said("Spiffa starts when a command needs it")
	f.said("Failed to connect to bus")
	if s, ok := ServerService(f.env.Server); ok {
		t.Errorf("ServerService = %+v, want none", s)
	}

	// with a session it is installed, and stays once there is none again
	t.Setenv("SPIFFA_FAKE_NO_BUS", "")
	f.install(Options{NoWindows: true, Remote: config.RemoteQuickTunnel})
	f.newCalls()
	recorded := f.recorded()
	t.Setenv("SPIFFA_FAKE_NO_BUS", "1")
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantCalls("the install without the session", unitCalls()[0])
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), f.serverUnit())
	if got := f.recorded(); !slices.Equal(got, recorded) {
		t.Errorf("install.json records %q, want still %q", got, recorded)
	}
	f.said("Left an earlier install's systemd units spiffa.service and spiffa-tunnel.service as they are")
}

// --no-service asks systemd nothing, and leaves out the units and the task.
func TestNoServiceOption(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoService: true, Agents: "none"})
	f.wantCalls("install --no-service")
	if got, want := f.recorded(), []string{"link " + f.home(".local", "bin", "spiffa"), "tunnel-process " + tunnelConfig(f.env.Server.Home)}; !slices.Equal(got, want) {
		t.Errorf("install.json records %q, want %q", got, want)
	}
	f.said("No service runs the server (--no-service): Spiffa starts when a command needs it.")
}

// Over an earlier install's service --no-service names what stays, whatever
// the system calls it.
// On Windows itself the task goes (TestNativeInstallWithoutTheTask).
func TestNoServiceNamesWhatStays(t *testing.T) {
	for what, c := range map[string]struct {
		on   func(f *fixture)
		opts Options
		want string
	}{
		"systemd's units and the WSL task": {func(*fixture) {}, Options{},
			`Left an earlier install's systemd units spiffa.service and spiffa-tunnel.service and Windows task "Spiffa WSL" as they are`},
		"a LaunchAgent": {func(f *fixture) { f.env.OS, f.env.WSL = "darwin", false; f.spiffaEnv("") }, Options{},
			"Left an earlier install's LaunchAgent com.timokorkalainen.spiffa.server as it is"},
		"nothing": {func(*fixture) {}, Options{NoService: true}, ""},
	} {
		t.Run(what, func(t *testing.T) {
			f := newFixture(t)
			c.on(f)
			c.opts.Agents = "none"
			f.install(c.opts)
			recorded := f.recorded()
			f.out.Reset()
			f.install(Options{Agents: "none", NoService: true})
			if c.want != "" {
				f.said(c.want)
				f.said("spiffa uninstall removes")
			} else if out := f.out.String(); strings.Contains(out, "Left an earlier") {
				t.Errorf("install --no-service with no service there says:\n%s", out)
			}
			if got := f.recorded(); !slices.Equal(got, recorded) {
				t.Errorf("install.json records %q, want still %q", got, recorded)
			}
		})
	}
}

// over makes the fixture's home the one an older Spiffa installed into, as
// testdata has it. testdata/spiffa-0.2.4 is what 0.2.4's own code wrote, from
// a checkout at ~/spiffa, into a scratch home with a SessionStart hook, a
// Codex setting, an MCP server and a .wslconfig of the user's (the .before
// files): spiffa install for what is on Linux's side, and the same call with
// a stand-in for Windows' programs for the task and .wslconfig.
// testdata/spiffa-before-connect is what the last install before spiffa
// connect wrote over that home: install.json still has 0.2.4's kinds of
// items. The paths are /home/u and /mnt/c/Users/u there, and the port is the
// default one, which the fixture's replaces.
func (f *fixture) over(older string) (read func(name string) string) {
	f.t.Helper()
	f.confined()
	dir := filepath.Join("testdata", older)
	here := strings.NewReplacer("/mnt/c/Users/u/.wslconfig", f.env.WSLConfig, "/home/u", f.env.Home,
		"SPIFFA_PORT=7531", "SPIFFA_PORT=9", "http://127.0.0.1:7531/", "http://127.0.0.1:9/",
		"spiffa inbox --", "env SPIFFA_PORT=9 spiffa inbox --", "spiffa token --", "env SPIFFA_PORT=9 spiffa token --",
		"/usr/bin:/bin", strings.Join(f.env.SystemFolders, string(os.PathListSeparator)))
	read = func(name string) string {
		f.t.Helper()
		return here.Replace(f.read(filepath.Join(dir, name)))
	}
	for name, to := range map[string]string{
		"install.json":          filepath.Join(f.env.Server.Home, "install.json"),
		"spiffa.service":        f.home(".config", "systemd", "user", "spiffa.service"),
		"spiffa-tunnel.service": f.home(".config", "systemd", "user", "spiffa-tunnel.service"),
		"claude.json":           f.home(".claude.json"),
		"settings.json":         f.home(".claude", "settings.json"),
		"settings.json.before":  f.home(".claude", "settings.json.spiffa-backup"),
		"config.toml":           f.home(".codex", "config.toml"),
		"config.toml.before":    f.home(".codex", "config.toml.spiffa-backup"),
		"wslconfig":             f.env.WSLConfig,
		"wslconfig.before":      f.env.WSLConfig + ".spiffa-backup",
	} {
		f.write(to, read(name), 0o600)
	}
	if older == "spiffa-0.2.4" {
		f.spiffaEnv("") // it knew no SPIFFA_REMOTE
	}
	repo := f.home("spiffa")
	f.write(filepath.Join(repo, "dist", "spiffa-linux-amd64"), "#!/bin/sh\n", 0o755)
	f.from(repo)
	var rec record
	if err := json.Unmarshal([]byte(read("install.json")), &rec); err != nil {
		f.t.Fatal(err)
	}
	tasks := map[string]fakeTask{}
	for _, it := range rec.Items {
		switch it.Kind {
		case kindLink:
			if err := os.MkdirAll(filepath.Dir(it.Path), 0o755); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(it.Content, it.Path); err != nil {
				f.t.Fatal(err)
			}
		case kindTask:
			tasks[it.Path] = fakeTask{Command: it.Content, User: fakeWindowsSID}
		}
	}
	data, err := json.Marshal(tasks)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(filepath.Join(f.root, "tasks.json"), string(data), 0o644)
	return read
}

// An update of what Spiffa 0.2.4 installed: the server's unit is rewritten
// and restarted, its quick tunnel stays, and Claude Code's MCP entry is
// replaced.
func TestReinstallOver024(t *testing.T) {
	f := newFixture(t)
	read := f.over("spiffa-0.2.4")
	link := f.home(".local", "bin", "spiffa")
	if s, ok := ServerService(f.env.Server); !ok || s.Kind != svc.Systemd || s.Program != link {
		t.Errorf("ServerService before the update = %+v %v, want systemd's unit that runs %s", s, ok, link)
	}
	f.update(read, []string{"systemctl", "--user", "restart", "spiffa.service"},
		[]string{"claude", "mcp", "remove", "--scope", "user", "spiffa"},
		[]string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", wantClaudeMCP})
}

// An update of what the last install before spiffa connect wrote, whose
// MCP entries are this one's already: no client's command runs, and the
// server, whose unit loses the setting spiffa.env has now, and gave it only as long
// to stop as systemd does, is restarted once, alone.
func TestReinstallOverTheInstallBeforeConnect(t *testing.T) {
	f := newFixture(t)
	f.update(f.over("spiffa-before-connect"), []string{"systemctl", "--user", "restart", "spiffa.service"})
}

// A server that migrates its database as install restarts its service, or
// uninstall stops it, is waited for, longer than any other command, and both
// say so.
func TestInstallWaitsForAServerThatMigrates(t *testing.T) {
	f := newFixture(t)
	f.over("spiffa-before-connect")
	old, oldSays := commandTimeout, saysAfter
	commandTimeout, saysAfter = 2*time.Second, 100*time.Millisecond
	t.Cleanup(func() { commandTimeout, saysAfter = old, oldSays })
	t.Setenv("SPIFFA_FAKE_STOP_TAKES", "3s")
	const waits = "Waiting for systemd to stop what runs: the server has up to 10 minutes, as a migration of its database is not cut short.\n"
	f.install(Options{NoWindows: true, Agents: "none"})
	f.said(waits)
	f.said("Restarted spiffa.service, as what it runs changed.")
	f.out.Reset()
	f.uninstall()
	f.said(waits)
	f.said("Stopped and disabled ")
}

// update installs over an older Spiffa's home (over), which runs calls
// beside those of every install. The tunnel's unit, whose address every
// paired device knows, stays byte for byte and runs on; Claude Code's skill
// link leads to the home's copy, and Codex's own goes, as it reads the
// shared one; the hook names its agent, in its place; Codex's table and
// .wslconfig stay as they are; install.json has the clients' items by their
// new kinds; a second install changes nothing; and uninstall gives every
// file back as it was before the first.
func (f *fixture) update(read func(name string) string, calls ...[]string) {
	t := f.t
	t.Helper()
	opts := Options{WSLConfig: true}
	f.install(opts)

	link := f.home(".local", "bin", "spiffa")
	f.wantLink(link, f.home("spiffa", "dist", "spiffa-linux-amd64"))
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), f.serverUnit())
	tunnel := f.home(".config", "systemd", "user", "spiffa-tunnel.service")
	f.wantFile(tunnel, read("spiffa-tunnel.service"))
	f.wantCalls("the update", append(append(unitCalls(), calls...), taskCalls()...)...)
	if strings.Contains(f.out.String(), tunnel) {
		t.Errorf("the update touched the tunnel's unit:\n%s", f.out)
	}

	f.wantSkill()
	copied, codexSkill := skills.Dir(f.env.Server.Home), f.home(".codex", "skills", "spiffa")
	f.wantLink(f.home(".claude", "skills", "spiffa"), copied)
	f.wantLink(f.home(".agents", "skills", "spiffa"), copied)
	f.wantGone(codexSkill)
	f.said("Removed ~/.codex/skills/spiffa: Codex reads the skill from ~/.agents/skills now.")
	const hook = "spiffa inbox --brief --hook"
	f.wantFile(f.home(".claude", "settings.json"), strings.Replace(read("settings.json"), hook, hook+" --as claude-code", 1))
	f.wantFile(f.home(".codex", "config.toml"), read("config.toml"))
	f.wantFile(f.env.WSLConfig, read("wslconfig"))
	servers := f.claudeServers()
	if !isClaudeMCP(servers["spiffa"]) || servers["blender"] == nil {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	f.said("Claude Code: connected (MCP server, skill, session-start hook).")
	f.said("Codex: connected (MCP server, skill).")

	// install.json lists the same items, each once, with what changed, and
	// the shared skill
	var before, after, want record
	for data, rec := range map[string]*record{read("install.json"): &before, f.read(filepath.Join(f.env.Server.Home, "install.json")): &after} {
		if err := json.Unmarshal([]byte(data), rec); err != nil {
			t.Fatal(err)
		}
	}
	for _, it := range before.Items {
		switch {
		case it.Path == codexSkill:
			continue
		case it.Kind == kindUnit && filepath.Base(it.Path) == serverUnit:
			it.Content, it.Program = f.serverUnit(), link
		case it.Path == f.home(".claude", "skills", "spiffa"):
			it.Client, it.Content = "claude-code", copied
		case it.Kind == "claude-mcp":
			it.Kind, it.Client, it.Content = kindAgentMCP, "claude-code", string(servers["spiffa"])
		case it.Kind == "claude-hook":
			it.Kind, it.Client, it.Content = kindAgentHook, "claude-code", strings.Replace(it.Content, hook, hook+" --as claude-code", 1)
		case it.Kind == "codex-mcp":
			it.Kind, it.Client = kindAgentTOML, "codex"
		}
		want.Items = append(want.Items, it)
	}
	want.Items = append(want.Items, Item{Kind: kindSkillCopy, Path: copied}, Item{Kind: kindLink, Path: f.home(".agents", "skills", "spiffa"), Content: copied})
	if !reflect.DeepEqual(after, want) {
		t.Errorf("install.json after the update records\n%+v\nwant\n%+v", after, want)
	}

	// the next install changes nothing
	files := f.snapshot()
	f.install(opts)
	if again := f.snapshot(); !reflect.DeepEqual(again, files) {
		t.Error("the install after the update changed files")
	}
	f.wantCalls("the install after the update", append(unitCalls(), taskCalls()...)...)

	f.uninstall()
	for name, path := range map[string]string{"settings.json.before": f.home(".claude", "settings.json"),
		"config.toml.before": f.home(".codex", "config.toml"), "wslconfig.before": f.env.WSLConfig} {
		f.wantFile(path, read(name))
	}
	if servers := f.claudeServers(); servers["spiffa"] != nil || servers["blender"] == nil {
		t.Errorf("Claude Code's MCP servers after uninstall: %s", f.read(f.home(".claude.json")))
	}
	for _, gone := range []string{link, tunnel, f.home(".claude", "skills", "spiffa"), f.home(".agents", "skills", "spiffa"),
		filepath.Join(f.env.Server.Home, "skills"), filepath.Join(f.env.Server.Home, "install.json")} {
		f.wantGone(gone)
	}
	if tasks := f.tasks(); len(tasks) != 0 {
		t.Errorf("the scheduled tasks after uninstall: %v", tasks)
	}
}
