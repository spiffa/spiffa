package svc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/spiffa/spiffa/internal/testenv"
)

// TestMain lets the test binary stand in for systemctl and launchctl, which
// note their arguments in the folder SVC_FAKE names, or, with SVC_SAYS set,
// say that, and fail when SVC_SAYS_FAILS is true.
func TestMain(m *testing.M) {
	says := func(program func(args []string) int) func(args []string) int {
		return func(args []string) int {
			said, ok := os.LookupEnv("SVC_SAYS")
			if !ok {
				return program(args)
			}
			fmt.Print(said)
			if os.Getenv("SVC_SAYS_FAILS") == "true" {
				return 1
			}
			return 0
		}
	}
	testenv.Dispatch(map[string]func(args []string) int{
		"systemctl": says(func(args []string) int { return note(append([]string{"systemctl"}, args...)) }),
		"launchctl": says(launchctl),
	})
	os.Exit(m.Run())
}

func note(call []string) int {
	if wait, err := time.ParseDuration(os.Getenv("SVC_STOP_TAKES")); err == nil && (slices.Contains(call, "stop") || slices.Contains(call, "restart") || slices.Contains(call, "start")) {
		time.Sleep(wait)
	}
	line, _ := json.Marshal(call)
	f, err := os.OpenFile(filepath.Join(os.Getenv("SVC_FAKE"), "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		f.Close()
	}
	if err != nil {
		return 3
	}
	if os.Getenv("SVC_FAILS") != "" {
		os.Stderr.WriteString("Unit spiffa.service not found.\n")
		return 5
	}
	return 0
}

// launchctl keeps one agent, loaded while the file loaded is there; with
// the file slow, it takes a while to unload.
func launchctl(args []string) int {
	if code := note(append([]string{"launchctl"}, args...)); code != 0 {
		return code
	}
	loaded, ending := filepath.Join(os.Getenv("SVC_FAKE"), "loaded"), filepath.Join(os.Getenv("SVC_FAKE"), "ending")
	_, err := os.Stat(loaded)
	switch args[0] {
	case "print", "kickstart":
		if err != nil {
			return 113
		}
		if args[0] == "kickstart" && os.Getenv("SVC_KICKSTART_FAILS") != "" {
			return 37 // Operation already in progress
		}
		if args[0] == "print" {
			fmt.Println("\tpid = 4711")
		}
		// an agent that still ends is gone at the next look
		if os.Remove(ending) == nil {
			_ = os.Remove(loaded)
		}
	case "bootstrap":
		if os.Getenv("SVC_LOAD_FAILS") != "" {
			os.Stderr.WriteString("Bootstrap failed: 5: Input/output error\n")
			return 5
		}
		if err == nil || os.WriteFile(loaded, nil, 0o600) != nil {
			return 5
		}
	case "bootout":
		if err != nil {
			return 3
		}
		if slow := filepath.Join(os.Getenv("SVC_FAKE"), "slow"); os.Remove(slow) == nil {
			_ = os.WriteFile(ending, nil, 0o600)
			return 36 // Operation now in progress
		}
		if os.Remove(loaded) != nil {
			return 5
		}
	}
	return 0
}

// Each verb runs its system's command, exactly; a launchd agent that is not
// loaded is loaded first, and is stopped already.
func TestServiceCommands(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	testenv.FakeProgram(t, bin, "launchctl")
	t.Setenv("PATH", bin)
	const label = "com.example.spiffa.server"
	domain := "gui/" + strconv.Itoa(os.Getuid())
	unit := Service{Kind: Systemd, Name: "spiffa.service", File: "/h/.config/systemd/user/spiffa.service"}
	agent := Service{Kind: Launchd, Name: label, File: "/h/Library/LaunchAgents/" + label + ".plist"}
	for _, c := range []struct {
		what   string
		do     func(context.Context) error
		loaded bool
		want   []string
	}{
		{"launchd load", agent.Load, false, []string{"launchctl bootstrap " + domain + " " + agent.File}},
		{"launchd reload", agent.Reload, true, []string{"launchctl bootout " + domain + "/" + label, "launchctl bootstrap " + domain + " " + agent.File}},
		{"launchd reload of an agent not loaded", agent.Reload, false, []string{"launchctl bootout " + domain + "/" + label,
			"launchctl print " + domain + "/" + label, "launchctl bootstrap " + domain + " " + agent.File}},
		{"systemd start", unit.Start, false, []string{"systemctl --user start spiffa.service"}},
		{"systemd restart", unit.Restart, false, []string{"systemctl --user restart spiffa.service"}},
		{"systemd stop", unit.Stop, false, []string{"systemctl --user stop spiffa.service"}},
		{"launchd start", agent.Start, true, []string{"launchctl print " + domain + "/" + label, "launchctl kickstart " + domain + "/" + label}},
		{"launchd start of an agent not loaded", agent.Start, false, []string{"launchctl print " + domain + "/" + label,
			"launchctl bootstrap " + domain + " " + agent.File, "launchctl kickstart " + domain + "/" + label}},
		{"launchd restart", agent.Restart, true, []string{"launchctl kickstart -k " + domain + "/" + label}},
		{"launchd restart of an agent not loaded", agent.Restart, false, []string{"launchctl kickstart -k " + domain + "/" + label,
			"launchctl print " + domain + "/" + label, "launchctl bootstrap " + domain + " " + agent.File, "launchctl kickstart " + domain + "/" + label}},
		{"launchd stop", agent.Stop, true, []string{"launchctl bootout " + domain + "/" + label}},
		{"launchd stop of an agent not loaded", agent.Stop, false, []string{"launchctl bootout " + domain + "/" + label, "launchctl print " + domain + "/" + label}},
	} {
		dir := t.TempDir()
		t.Setenv("SVC_FAKE", dir)
		if c.loaded {
			if err := os.WriteFile(filepath.Join(dir, "loaded"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.do(t.Context()); err != nil {
			t.Errorf("%s: %v", c.what, err)
		}
		var calls []string
		data, _ := os.ReadFile(filepath.Join(dir, "calls"))
		for line := range strings.Lines(string(data)) {
			var call []string
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, strings.Join(call, " "))
		}
		// whose the service is, is asked first
		asks := "systemctl --user show --property=FragmentPath spiffa.service"
		if strings.HasPrefix(c.what, "launchd") {
			asks = "launchctl print " + domain + "/" + label
		}
		if len(calls) == 0 || calls[0] != asks {
			t.Errorf("%s began with %q, not by asking whose the service is", c.what, calls)
		}
		is := func(call string) bool { return call == asks }
		calls, c.want = slices.DeleteFunc(calls, is), slices.DeleteFunc(c.want, is)
		if !reflect.DeepEqual(calls, c.want) {
			t.Errorf("%s ran\n%s\nwant\n%s", c.what, strings.Join(calls, "\n"), strings.Join(c.want, "\n"))
		}
	}

	// an agent that takes a while to end is waited for
	dir := t.TempDir()
	t.Setenv("SVC_FAKE", dir)
	for _, name := range []string{"loaded", "slow"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := agent.Stop(t.Context()); err != nil || agent.Loaded(t.Context()) {
		t.Errorf("stopping an agent that still ends: %v, want it waited for", err)
	}

	// one that launchd takes no more is told of soon, not after a stop's wait
	old := loadWait
	loadWait = 50 * time.Millisecond
	t.Cleanup(func() { loadWait = old })
	if err := agent.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SVC_LOAD_FAILS", "1")
	if err := agent.Reload(t.Context()); err == nil || !strings.HasSuffix(err.Error(), ": Bootstrap failed: 5: Input/output error") {
		t.Errorf("reloading an agent that launchd refuses: %v, want its failure", err)
	}
	t.Setenv("SVC_LOAD_FAILS", "")

	// one that runs already is started, whatever launchctl says of that
	if err := agent.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SVC_KICKSTART_FAILS", "1")
	if err := agent.Start(t.Context()); err != nil {
		t.Errorf("starting an agent that runs: %v", err)
	}

	// a failure reads as the command and what it said
	t.Setenv("SVC_FAILS", "1")
	want := "systemctl --user start spiffa.service: exit status 5: Unit spiffa.service not found."
	if err := unit.Start(t.Context()); err == nil || err.Error() != want {
		t.Errorf("a start that fails: %v, want %s", err, want)
	}
	if err := agent.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "launchctl bootstrap "+domain) {
		t.Errorf("an agent that cannot be loaded: %v, want launchctl bootstrap's failure", err)
	}
}

// A service that its manager still stops, as while its server migrates, is
// waited for longer than any answer of the manager's is.
func TestAStopIsWaitedFor(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	t.Setenv("PATH", bin)
	t.Setenv("SVC_FAKE", t.TempDir())
	t.Setenv("SVC_STOP_TAKES", "3s")
	old := timeout
	timeout = 2 * time.Second
	t.Cleanup(func() { timeout = old })
	unit := Service{Kind: Systemd, Name: "spiffa.service", File: "/h/.config/systemd/user/spiffa.service"}
	for what, act := range map[string]func(context.Context) error{"stop": unit.Stop, "restart": unit.Restart, "start": unit.Start} {
		if err := act(t.Context()); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
}

// Only the very process systemd started is its service's: not a child of it,
// which inherits the variable, nor one that systemd has no part in.
func TestRuns(t *testing.T) {
	for _, c := range []struct {
		value string
		want  Kind
	}{{"42", Systemd}, {"41", ""}, {"", ""}} {
		getenv := func(name string) string {
			if name == "SYSTEMD_EXEC_PID" {
				return c.value
			}
			return ""
		}
		if got := Runs(42, getenv); got != c.want {
			t.Errorf("process 42 with SYSTEMD_EXEC_PID=%s is run by %q, want %q", c.value, got, c.want)
		}
	}
}

func TestParseKind(t *testing.T) {
	for _, k := range []Kind{Systemd, Launchd} {
		if got, err := ParseKind(string(k)); got != k || err != nil {
			t.Errorf("ParseKind(%s) = %q, %v", k, got, err)
		}
	}
	for _, s := range []string{"nope", "", "Systemd"} {
		if got, err := ParseKind(s); err == nil || err.Error() != "unknown service manager "+strconv.Quote(s)+" (systemd or launchd)" {
			t.Errorf("ParseKind(%q) = %q, %v; want it refused", s, got, err)
		}
	}
}

func TestLogs(t *testing.T) {
	log := filepath.Join("h", "server.log")
	for kind, want := range map[Kind]string{Systemd: "journalctl --user -u spiffa", Launchd: log, "": log} {
		if got := kind.Logs("h"); got != want {
			t.Errorf("the log of a server run by %q: %q, want %q", kind, got, want)
		}
	}
}

// Launchd's words for an agent tell one that runs, one that was stopped, and
// one whose program ends with an error again and again.
func TestLaunchdState(t *testing.T) {
	print := func(state, code string) string {
		return "gui/501/com.example.spiffa.server = {\n\tactive count = 1\n\tpath = /h/Library/LaunchAgents/com.example.spiffa.server.plist\n" +
			"\ttype = LaunchAgent\n\tstate = " + state + "\n\n\tprogram = /h/spiffa\n\truns = 7\n\tlast exit code = " + code + "\n" +
			"\n\tevent triggers = {\n\t\tother = {\n\t\t\tstate = 1\n\t\t}\n\t}\n}\n"
	}
	for _, c := range []struct {
		said, want, err string
		is              error
	}{
		{print("running", "(never exited)"), "running", "", nil},
		{print("running", "1"), "running", "", nil},
		{print("not running", "0"), "", "it is stopped", ErrStopped},
		{print("spawn scheduled", "1"), "", "it failed (exit code 1), and launchd starts it again and again", ErrFailing},
		{print("not running", "78: EX_CONFIG"), "", "it failed (exit code 78: EX_CONFIG), and launchd starts it again and again", ErrFailing},
	} {
		got, err := launchdState(c.said)
		if got != c.want || !errors.Is(err, c.is) || err != nil && err.Error() != c.err {
			t.Errorf("launchdState of\n%s= %q, %v; want %q, %q", c.said, got, err, c.want, c.err)
		}
	}
}

// The process of a service is the one its manager names, 0 for none; a manager
// that cannot be asked is an error.
func TestPID(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	testenv.FakeProgram(t, bin, "launchctl")
	t.Setenv("PATH", bin)
	for _, c := range []struct {
		kind Kind
		said string
		want int
	}{
		{Systemd, "MainPID=4242\n", 4242}, {Systemd, "MainPID=0\n", 0},
		{Launchd, "gui/501/x = {\n\tpath = /h/x.plist\n\tstate = running\n\n\tpid = 4242\n}\n", 4242}, {Launchd, "gui/501/x = {\n\tstate = not running\n}\n", 0},
	} {
		t.Setenv("SVC_SAYS", c.said)
		if got, err := (Service{Kind: c.kind, Name: "x"}).PID(t.Context()); err != nil || got != c.want {
			t.Errorf("%s says %q: the process %d, %v; want %d", c.kind, c.said, got, err, c.want)
		}
	}
	t.Setenv("SVC_SAYS_FAILS", "true")
	for _, kind := range []Kind{Systemd, Launchd} {
		if got, err := (Service{Kind: kind, Name: "x"}).PID(t.Context()); err == nil {
			t.Errorf("a %s out of reach names the process %d", kind, got)
		}
	}
}

// A service is another's where the manager runs another file under its name:
// not one that the manager does not know, nor its own file by another path.
func TestOurs(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	testenv.FakeProgram(t, bin, "launchctl")
	t.Setenv("PATH", bin)
	folder := t.TempDir()
	mine, others, link := filepath.Join(folder, "mine"), filepath.Join(folder, "others"), filepath.Join(t.TempDir(), "link")
	if err := errors.Join(os.WriteFile(mine, nil, 0o600), os.WriteFile(others, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	testenv.Symlink(t, folder, link)
	for _, s := range []Service{{Kind: Systemd, Name: "spiffa.service", File: mine}, {Kind: Launchd, Name: "com.example.spiffa.server", File: mine}} {
		for _, c := range []struct {
			runs  string
			fails bool
			ours  bool
		}{{mine, false, true}, {filepath.Join(link, "mine"), false, true}, {others, false, false}, {filepath.Join(folder, "gone"), false, false}, {"", false, true}, {others, true, true}} {
			said := "FragmentPath=" + c.runs + "\n"
			if s.Kind == Launchd {
				said = "gui/501/x = {\n\tpath = " + c.runs + "\n\tstate = running\n}\n"
			}
			t.Setenv("SVC_SAYS", said)
			t.Setenv("SVC_SAYS_FAILS", strconv.FormatBool(c.fails))
			if err := s.Ours(t.Context()); (err == nil) != c.ours || err != nil && !strings.Contains(err.Error(), c.runs) {
				t.Errorf("%s runs %q (fails: %t) under the name of %s: %v, want ours: %t", s.Kind, c.runs, c.fails, mine, err, c.ours)
			}
		}
	}
}

// The quick tunnel's service is told by the settings file in its command: it is
// this home's whichever file the manager has it from and whatever the server's
// beside it names, and another's where its command has another home's. Without
// one, as an older Spiffa wrote it, the server's beside it tells.
func TestTheTunnelsServiceIsToldByItsCommand(t *testing.T) {
	bin := t.TempDir()
	testenv.FakeProgram(t, bin, "systemctl")
	t.Setenv("PATH", bin)
	root := t.TempDir()
	mine, others, moved := filepath.Join(root, "mine"), filepath.Join(root, "others"), filepath.Join(root, "moved", "home")
	folder, link := filepath.Join(root, "units"), filepath.Join(root, "link")
	for _, dir := range []string{mine, others, folder, filepath.Dir(moved), filepath.Join(root, "elsewhere")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	testenv.Symlink(t, filepath.Dir(moved), link)
	const tunnel, server = "spiffa-tunnel.service", "spiffa.service"
	for what, c := range map[string]struct {
		names  string // the home the server's unit names
		config string // the home of the tunnel's settings file
		from   string // the folder the manager has the unit from
		was    string
		ours   bool
	}{
		"both name this home":                   {mine, mine, folder, "", true},
		"the server's names another":            {others, mine, folder, "", true},
		"it comes from another folder":          {mine, mine, filepath.Join(root, "elsewhere"), "", true},
		"its command has another's":             {mine, others, folder, "", false},
		"an older one beside this home's":       {mine, "", folder, "", true},
		"an older one beside another's":         {others, "", folder, "", false},
		"the home was moved":                    {moved, moved, folder, moved, true},
		"the home was moved, reached by a link": {filepath.Join(link, "home"), moved, folder, filepath.Join(link, "home"), true},
	} {
		command := "/bin/cloudflared tunnel"
		if c.config != "" {
			command += " --config " + c.config + "/cloudflared.yml"
		}
		for _, dir := range []string{folder, filepath.Join(root, "elsewhere")} {
			if err := errors.Join(os.WriteFile(filepath.Join(dir, server), []byte("[Service]\nEnvironment=SPIFFA_HOME="+c.names+"\n"), 0o600),
				os.WriteFile(filepath.Join(dir, tunnel), []byte("[Service]\nExecStart="+command+" --url http://127.0.0.1:7532\n"), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("SVC_SAYS", "FragmentPath="+filepath.Join(c.from, tunnel)+"\n")
		s := Service{Kind: Systemd, Name: tunnel, File: filepath.Join(folder, tunnel), Home: mine, Was: c.was, NamedIn: filepath.Join(folder, server)}
		if err := s.Ours(t.Context()); (err == nil) != c.ours {
			t.Errorf("%s: %v, want ours: %t", what, err, c.ours)
		}
	}
}
