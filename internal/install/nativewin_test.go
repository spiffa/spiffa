package install

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// fakeUserEnv is the Windows user's variables in a test, each with whether
// Windows puts in the variables it names.
type fakeUserEnv struct {
	values map[string]string
	expand map[string]bool
	told   int
	err    error
}

func (e *fakeUserEnv) get(name string) (value string, expand, there bool, err error) {
	value, there = e.values[name]
	return value, e.expand[name] || !there, there, e.err
}

func (e *fakeUserEnv) set(name, value string, expand bool) error {
	e.values[name], e.expand[name] = value, expand
	return e.err
}

func (e *fakeUserEnv) remove(name string) error {
	delete(e.values, name)
	return e.err
}

func (e *fakeUserEnv) broadcast() { e.told++ }

// windowsProgram is where the installer puts spiffa.exe for a user in these
// tests, and movedProgram another one. On Windows itself, where install looks
// at the program, they are files of the tests' (init, nativewin_windows_test.go).
var (
	windowsProgram = `C:\Program Files\Spiffa Ö\spiffa.exe`
	movedProgram   = `D:\tools\spiffa.exe`
)

// folderOf is the folder of the program at the Windows path path.
func folderOf(path string) string { return strings.TrimSuffix(path, `\spiffa.exe`) }

// onWindows makes the fixture's system Windows itself, with the program at
// windowsProgram, and a PATH of the user's own.
func (f *fixture) onWindows() *fakeUserEnv {
	f.spiffaEnv("") // remote access is off at first
	f.t.Helper()
	e := &fakeUserEnv{values: map[string]string{"Path": `C:\a;%USERPROFILE%\b`}, expand: map[string]bool{"Path": true}}
	f.env.OS, f.env.WSL, f.env.Distro, f.env.userEnv = "windows", false, "", e
	f.env.Server.Layout.Exe = windowsProgram
	f.program(windowsProgram)
	f.t.Chdir(f.root)
	temp := filepath.Join(f.root, "temp")
	if err := os.Mkdir(temp, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.t.Setenv("TMPDIR", temp)
	f.t.Setenv("TEMP", temp)
	f.t.Setenv("TMP", temp)
	return e
}

// program makes the program at the Windows path path, which on another system
// is the name of a file in the test's folder; on Windows itself it is there.
func (f *fixture) program(path string) {
	f.t.Helper()
	if runtime.GOOS != "windows" {
		f.write(filepath.Join(f.root, path), "", 0o755)
	}
}

// On Windows itself a task of the user's runs spiffa start at log on, by the
// whole path of the program, and once now; nothing of WSL's, systemd's or
// cloudflared's is asked for.
func TestNativeTaskKeepsProgramWhole(t *testing.T) {
	f := newFixture(t)
	f.onWindows()
	f.install(Options{Agents: "none"})
	temp := filepath.Join(f.root, "temp")
	f.wantCalls("install",
		[]string{"whoami.exe", "/user", "/fo", "csv", "/nh"},
		[]string{"schtasks.exe", "/Create", "/TN", "Spiffa", "/XML", temp + `\spiffa-task.xml`, "/F"},
		[]string{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"},
		[]string{"schtasks.exe", "/Run", "/TN", "Spiffa"},
	)
	want := fakeTask{Command: windowsProgram + " start", User: fakeWindowsSID, Program: windowsProgram}
	if tasks := f.tasks(); tasks["Spiffa"] != want || len(tasks) != 1 {
		t.Errorf("the tasks are %+v, want Spiffa alone, %+v", tasks, want)
	}
	f.wantGone(filepath.Join(temp, "spiffa-task.xml"))
	if got, want := f.recorded(), []string{`user-path HKCU\Environment\Path`, "windows-task Spiffa"}; !slices.Equal(got, want) {
		t.Errorf("install.json records %q, want %q", got, want)
	}
	if got := f.recordedContent(kindTask); got != `"`+windowsProgram+`" start` {
		t.Errorf("install.json records the task's command as %s", got)
	}

	// another Windows refuses a task of the user's: the command is quoted
	t.Setenv("SPIFFA_FAKE_USER_TASK_DENIED", "1")
	f.newCalls()
	f.install(Options{Agents: "none"})
	calls := f.newCalls()
	if want := []string{"schtasks.exe", "/Create", "/SC", "ONLOGON", "/TN", "Spiffa", "/TR", `"` + windowsProgram + `" start`, "/F"}; !slices.ContainsFunc(calls, func(c []string) bool { return slices.Equal(c, want) }) {
		t.Errorf("install ran\n%s\nwant among them %q", callLines(calls), want)
	}

	f.uninstall()
	if tasks := f.tasks(); len(tasks) != 0 {
		t.Errorf("the tasks after uninstall: %v", tasks)
	}
	f.said("spiffa stop")
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// A task that Windows made is recorded before anything else may fail, so
// that uninstall finds it: Windows' own, when it does not run it or does not
// list its tasks, and the one that starts WSL.
func TestATaskIsRecordedOnceItIsMade(t *testing.T) {
	for _, c := range []struct{ name, denied string }{{"Spiffa", "RUN"}, {"Spiffa", "QUERY"}, {"Spiffa WSL", "QUERY"}} {
		t.Run(c.name+" with "+c.denied+" denied", func(t *testing.T) {
			f := newFixture(t)
			if c.name == nativeTaskName {
				f.onWindows()
			}
			f.confined()
			t.Setenv("SPIFFA_FAKE_"+c.denied+"_DENIED", "1")
			if err := Install(t.Context(), f.env, Options{Agents: "none"}); err == nil || !strings.Contains(err.Error(), "Access is denied") {
				t.Fatalf("install with %s denied: %v", c.denied, err)
			}
			if tasks := f.tasks(); len(tasks) != 1 {
				t.Fatalf("the tasks: %v, want the one made", tasks)
			}
			if got := f.recorded(); !slices.Contains(got, "windows-task "+c.name) {
				t.Errorf("install.json records %q, want the task too", got)
			}
			t.Setenv("SPIFFA_FAKE_"+c.denied+"_DENIED", "")
			f.uninstall()
			if tasks := f.tasks(); len(tasks) != 0 {
				t.Errorf("the tasks after uninstall: %v", tasks)
			}
		})
	}
}

// --no-service, and --no-windows too, leave the task out on Windows itself.
func TestNativeInstallWithoutTheTask(t *testing.T) {
	for _, opts := range []Options{{Agents: "none", NoService: true}, {Agents: "none", NoWindows: true}} {
		f := newFixture(t)
		f.onWindows()
		f.install(opts)
		f.wantCalls("install")
		f.said("Spiffa starts when a command needs it")

		// nor do they leave the one of an earlier install, as the app's
		// installer does after one by hand
		f.install(Options{Agents: "none"})
		if tasks := f.tasks(); tasks[nativeTaskName].Command == "" {
			t.Fatalf("install made no task: %v", tasks)
		}
		f.install(opts)
		if tasks := f.tasks(); len(tasks) > 0 {
			t.Errorf("after install with %+v Windows has the tasks %v", opts, tasks)
		}
		f.said(`Deleted the Windows task "Spiffa"`)
		for _, item := range f.recorded() {
			if strings.HasPrefix(item, "windows-task") {
				t.Errorf("install.json lists %s", item)
			}
		}
	}
}

// Whether a task is there is read from the list of them all, so that it
// does not depend on the words of a Windows in another language.
func TestTaskExistsByListing(t *testing.T) {
	f := newFixture(t)
	in := &installer{ctx: t.Context(), env: f.env}
	f.write(filepath.Join(f.root, "tasks.json"), `{"Spiffa": {"Command": "x"}, "Spiffa WSL 2": {"Command": "y"}}`, 0o644)
	for name, want := range map[string]bool{"Spiffa": true, "SPIFFA": true, "Spiffa WSL": false, "ScheduledDefrag": false, "Valmis": false, "": false} {
		if got, err := in.taskExists(name); got != want || err != nil {
			t.Errorf("taskExists(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
	t.Setenv("SPIFFA_FAKE_QUERY_DENIED", "1")
	if got, err := in.taskExists("Spiffa"); got || err == nil || !strings.Contains(err.Error(), "Access is denied") {
		t.Errorf("taskExists when Windows gives no list = %v, %v; want its error", got, err)
	}
}

// A Windows that does not give its list of tasks does not tell that the
// task is gone: uninstall stops, and install.json keeps it.
func TestUninstallKeepsTaskWhenWindowsCannotTell(t *testing.T) {
	f := newFixture(t)
	e := f.onWindows()
	f.install(Options{Agents: "none"})
	recorded := f.recorded()
	t.Setenv("SPIFFA_FAKE_QUERY_DENIED", "1")
	if err := Uninstall(context.Background(), f.env); err == nil || !strings.Contains(err.Error(), `"Spiffa" stays installed and recorded`) {
		t.Errorf("uninstall when Windows cannot tell: %v", err)
	}
	if got := f.recorded(); !slices.Equal(got, recorded) {
		t.Errorf("install.json records %q, want still %q", got, recorded)
	}
	if path := e.values["Path"]; !strings.HasSuffix(path, `;`+folderOf(windowsProgram)) {
		t.Errorf("the PATH is %s before the task is gone, want it as install left it", path)
	}
}

// install appends the program's folder to the user's own PATH, with the
// variables in it left for Windows to put in, and tells the running
// programs; uninstall takes that entry out alone.
func TestUserPathEntry(t *testing.T) {
	f := newFixture(t)
	e := f.onWindows()
	before := e.values["Path"]
	opts := Options{Agents: "none", NoService: true}
	f.install(opts)
	if got, want := e.values["Path"], before+`;`+folderOf(windowsProgram); got != want || !e.expand["Path"] || e.told != 1 {
		t.Errorf("the PATH is %s (expanded %v, told %d times), want %s, expanded, told once", got, e.expand["Path"], e.told, want)
	}
	f.install(opts)
	if e.told != 1 || strings.Count(e.values["Path"], "Spiffa") != 1 {
		t.Errorf("a second install changed the PATH to %s", e.values["Path"])
	}

	// the user adds an entry after it, and writes this one another way
	e.values["Path"] = before + `;` + strings.ToLower(folderOf(windowsProgram)) + `\;C:\after`
	f.uninstall()
	if got, want := e.values["Path"], before+`;C:\after`; got != want || !e.expand["Path"] || e.told != 2 {
		t.Errorf("after uninstall the PATH is %s (expanded %v, told %d times), want %s", got, e.expand["Path"], e.told, want)
	}

	// an entry that was there before spiffa is not uninstall's to take
	e.values["Path"] = folderOf(windowsProgram) + `\`
	f.install(opts)
	f.uninstall()
	if got := e.values["Path"]; got != folderOf(windowsProgram)+`\` {
		t.Errorf("the PATH that had spiffa's folder already is %s after uninstall", got)
	}

	// a program installed from elsewhere moves the entry; a user without a
	// PATH gets one
	delete(e.values, "Path")
	f.install(opts)
	if got := e.values["Path"]; got != folderOf(windowsProgram) {
		t.Errorf("the PATH of a user without one is %s", got)
	}
	moved := movedProgram
	f.program(moved)
	f.env.Server.Layout.Exe = moved
	f.install(opts)
	if got := e.values["Path"]; got != folderOf(movedProgram) {
		t.Errorf("the PATH once another program installs itself is %s", got)
	}

	// a folder the user put there meanwhile is the user's
	e.values["Path"] = folderOf(movedProgram) + `;` + folderOf(windowsProgram)
	f.env.Server.Layout.Exe = windowsProgram
	f.install(opts)
	if got := e.values["Path"]; got != folderOf(windowsProgram) {
		t.Errorf("the PATH on which the user put this program's folder is %s", got)
	}
	f.env.Server.Layout.Exe = moved
	f.install(opts)

	e.err = errors.New("access denied")
	if err := Uninstall(context.Background(), f.env); err == nil || !strings.Contains(err.Error(), "access denied") || len(f.recorded()) != 1 {
		t.Errorf("uninstall when the PATH cannot be read: %v, want it told and recorded still", err)
	}
}

// uninstall gives the user's PATH back as it was, to the letter: with a last
// semicolon or without, empty, or not there at all.
func TestUninstallGivesThePathBack(t *testing.T) {
	const none = "\x00"
	for _, before := range []string{`C:\a;C:\b`, `C:\a;C:\b;`, `C:\a;;C:\b;;`, `C:\a`, "", ";", none} {
		f := newFixture(t)
		e := f.onWindows()
		e.values["Path"] = before
		if before == none {
			delete(e.values, "Path")
		}
		opts := Options{Agents: "none", NoService: true}
		f.install(opts)
		if !slices.Contains(strings.Split(e.values["Path"], ";"), folderOf(windowsProgram)) {
			t.Errorf("after install over %q the PATH is %q, want spiffa's folder on it", before, e.values["Path"])
		}
		// moved meanwhile
		moved := movedProgram
		f.program(moved)
		f.env.Server.Layout.Exe = moved
		f.install(opts)
		f.uninstall()
		got, there := e.values["Path"]
		if !there {
			got = none
		}
		if got != before {
			t.Errorf("the PATH %q is %q after uninstall", before, got)
		}
	}
}

// The setx lines give each value as Windows reads it in quotes: a backslash
// before a quote, the closing one too, doubled.
func TestSetxLinesAreReadBack(t *testing.T) {
	f := newFixture(t)
	f.onWindows()
	f.env.Settings = []string{`SPIFFA_CACHE=D:\cache\`, `SPIFFA_HOME=D:\my "own" reviews\\`, `SPIFFA_ROOTS=D:\a b;D:\c\d`}
	f.install(Options{Agents: "none"})
	f.said(`setx SPIFFA_CACHE "D:\cache\\"` + "\n")
	f.said(`setx SPIFFA_HOME "D:\my \"own\" reviews\\\\"` + "\n")
	f.said(`setx SPIFFA_ROOTS "D:\a b;D:\c\d"` + "\n")
}

// Windows starts the task with the user's own variables: settings that only
// the window install runs in has would not reach its server, so the task is
// left out, with what to run. Once they are the user's, it is made.
func TestCustomHomeLeavesTaskOut(t *testing.T) {
	f := newFixture(t)
	e := f.onWindows()
	f.env.Settings = []string{`SPIFFA_HOME=D:\my reviews`, "SPIFFA_PORT=7600"}
	e.values["SPIFFA_PORT"] = "7600"
	f.install(Options{Agents: "none"})
	f.wantCalls("install")
	if got := f.recorded(); !slices.Equal(got, []string{`user-path HKCU\Environment\Path`}) {
		t.Errorf("install.json records %q, want no task", got)
	}
	f.said(`setx SPIFFA_HOME "D:\my reviews"`)
	if strings.Contains(f.out.String(), "setx SPIFFA_PORT") {
		t.Errorf("install asks for a setting the user's variables hold:\n%s", f.out)
	}

	e.values["SPIFFA_HOME"] = `D:\my reviews`
	f.install(Options{Agents: "none"})
	if tasks := f.tasks(); len(tasks) != 1 {
		t.Errorf("the tasks once the setting is the user's: %v", tasks)
	}
}

func TestSettingsOf(t *testing.T) {
	got := settingsOf([]string{"PATH=/bin", "SPIFFA_PORT=7600", "SPIFFA_AGENT=codex", "SPIFFA_ROOTS=", `SPIFFA_HOME=C:\a=b`, "MY_SPIFFA_X=1"})
	if want := []string{`SPIFFA_HOME=C:\a=b`, "SPIFFA_PORT=7600"}; !slices.Equal(got, want) {
		t.Errorf("settingsOf = %q, want %q", got, want)
	}
}

func TestServiceSummary(t *testing.T) {
	f := newFixture(t)
	unit := map[string]string{"kind": "systemd-unit", "path": "/home/u/.config/systemd/user/spiffa.service"}
	tunnel := map[string]string{"kind": "systemd-unit", "path": "/home/u/.config/systemd/user/spiffa-tunnel.service"}
	agent := map[string]string{"kind": "launchd-agent", "path": "/Users/u/Library/LaunchAgents/com.timokorkalainen.spiffa.server.plist"}
	native := map[string]string{"kind": "windows-task", "path": "Spiffa"}
	wsl := map[string]string{"kind": "windows-task", "path": "Spiffa WSL"}
	for want, items := range map[string][]map[string]string{
		"systemd unit spiffa.service":                          {tunnel, unit},
		"systemd unit spiffa.service, and the WSL log-on task": {unit, tunnel, wsl},
		"LaunchAgent com.timokorkalainen.spiffa.server":        {agent},
		"Windows log-on task Spiffa":                           {native},
		"":                                                     {{"kind": "link", "path": "/home/u/.local/bin/spiffa"}},
	} {
		data, err := json.Marshal(map[string]any{"items": items})
		if err != nil {
			t.Fatal(err)
		}
		f.write(filepath.Join(f.env.Server.Home, "install.json"), string(data), 0o600)
		if got := ServiceSummary(f.env.Server); got != want {
			t.Errorf("ServiceSummary of %v = %q, want %q", items, got, want)
		}
	}
	if err := os.Remove(filepath.Join(f.env.Server.Home, "install.json")); err != nil {
		t.Fatal(err)
	}
	if got := ServiceSummary(f.env.Server); got != "" {
		t.Errorf("ServiceSummary with nothing installed = %q", got)
	}
}
