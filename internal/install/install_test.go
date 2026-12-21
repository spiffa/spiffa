package install

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/spiffa/spiffa/internal/agents"
	"github.com/spiffa/spiffa/internal/config"
	"github.com/spiffa/spiffa/internal/layout"
	"github.com/spiffa/spiffa/internal/links"
	"github.com/spiffa/spiffa/internal/svc"
	"github.com/spiffa/spiffa/internal/testenv"
	"github.com/spiffa/spiffa/skills"
)

// TestMain lets the test binary stand in for the programs install runs. Run
// through a link named after one of them, with SPIFFA_FAKE_CALLS set, it notes
// its arguments in that file and does what the program would, in the test's
// folder only.
func TestMain(m *testing.M) {
	calls := os.Getenv("SPIFFA_FAKE_CALLS")
	if calls == "" {
		// cloudflared, which gets no variable of the tests'
		at, _ := os.ReadFile(os.Args[0] + ".calls")
		calls = string(at)
	}
	if calls != "" {
		name := filepath.Base(os.Args[0])
		if !slices.Contains(fakes, name) {
			name = strings.TrimSuffix(name, ".exe") // a program of another system's has the ending on Windows too
		}
		os.Exit(fake(name, os.Args[1:], calls))
	}
	// the tests that have a file look half-written wait no 2 seconds for it
	writeWait, staleWait = 300*time.Millisecond, 5*time.Millisecond
	code := m.Run()
	for _, dir := range programs {
		_ = os.RemoveAll(dir)
	}
	os.Exit(code)
}

// programs are the folders that hold the tests' programs on Windows, which go
// when the tests end.
var programs []string

// fakes are the programs the tests' PATH and System32 hold.
var fakes = []string{"systemctl", "journalctl", "launchctl", "claude", "schtasks.exe", "conhost.exe", "wsl.exe", "cmd.exe", "whoami.exe", "wslpath", "reg.exe", "rundll32.exe", "open"}

// The temp folder of the Windows user the fake cmd.exe names, which the fake
// wslpath finds in the test's folder.
const (
	fakeWindowsTemp = `C:\Users\u\AppData\Local\Temp`
)

// fakeWindowsSID is that user's security identifier, by which the fake
// whoami.exe and a task name the user whatever the user's name has in it.
const fakeWindowsSID = "S-1-5-21-1004336348-1177238915-682003330-1001"

// fakeWindowsVars are the Windows environment the fake cmd.exe echoes.
var fakeWindowsVars = strings.NewReplacer("%USERDOMAIN%", "PC", "%USERNAME%", "u", "%TEMP%", fakeWindowsTemp)

// fakeLinuxPath is where a Windows path X:\... is in the test's folder root,
// as wslpath -u would find it under /mnt/x.
func fakeLinuxPath(root, path string) string {
	if len(path) < 3 || path[1:3] != `:\` {
		return ""
	}
	return filepath.Join(root, strings.ToLower(path[:1]), filepath.FromSlash(strings.ReplaceAll(path[3:], `\`, "/")))
}

func fake(name string, args []string, calls string) int {
	if status, asked := fakeQuery(name, args, filepath.Dir(calls)); asked {
		return status
	}
	line, _ := json.Marshal(append([]string{name}, args...))
	f, err := os.OpenFile(calls, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		f.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	root := filepath.Dir(calls)
	switch name {
	case "systemctl":
		if os.Getenv("SPIFFA_FAKE_NO_BUS") != "" {
			fmt.Fprintln(os.Stderr, "Failed to connect to bus: No medium found")
			return 1
		}
		if verb := os.Getenv("SPIFFA_FAKE_SYSTEMCTL_FAILS"); verb != "" && slices.Contains(args, verb) {
			fmt.Fprintln(os.Stderr, "Job failed. See the journal for details.")
			return 1
		}
		if wait, err := time.ParseDuration(os.Getenv("SPIFFA_FAKE_STOP_TAKES")); err == nil && (slices.Contains(args, "restart") || slices.Contains(args, "disable")) {
			time.Sleep(wait)
		}
		if os.Getenv("SPIFFA_FAKE_MANAGER") != "" {
			fakeManager(args, root)
		}
		return 0
	case "journalctl":
		// what it has of a tunnel that Cloudflare refused, by what is asked for
		fmt.Println("quick tunnel provisioning failed with status 429")
		if slices.Contains(args, "-u") {
			fmt.Println("spiffa-tunnel.service: Failed with result 'exit-code'.")
		}
		return 0
	case "launchctl":
		return fakeLaunchctl(args, root)
	case "cloudflared", "cloudflared.exe":
		return fakeCloudflared(args)
	case "rundll32.exe":
		return 0
	case "reg.exe":
		// the Spiffa app registers the spiffa scheme in HKCU as it installs
		if os.Getenv("SPIFFA_FAKE_NO_APP") != "" {
			fmt.Fprintln(os.Stderr, "ERROR: The system was unable to find the specified registry key or value.")
			return 1
		}
		return 0
	case "open":
		if os.Getenv("SPIFFA_FAKE_NO_APP") != "" {
			fmt.Fprintln(os.Stderr, "LSCopyApplicationURLsForBundleIdentifier() failed")
			return 1
		}
		return 0
	case "claude", "gemini", "copilot":
		line := strings.Join(append([]string{name}, args...), " ")
		fails := func(setting string) bool {
			verb := os.Getenv(setting)
			if verb == "" || !strings.HasPrefix(line, verb) {
				return false
			}
			fmt.Fprintln(os.Stderr, "boom")
			return true
		}
		if fails("SPIFFA_FAKE_CLIENT_FAILS") {
			return 1
		}
		if verb := os.Getenv("SPIFFA_FAKE_CLIENT_LIES"); verb != "" && strings.HasPrefix(line, verb) {
			// as Claude Code does over a file it finds empty
			fmt.Println("done")
			return 0
		}
		status := map[string]func([]string) int{"claude": fakeClaude, "gemini": fakeGemini, "copilot": fakeCopilot}[name](args)
		if status == 0 && fails("SPIFFA_FAKE_CLIENT_DIES") {
			return 1
		}
		return status
	case "schtasks.exe":
		return fakeSchtasks(args, root)
	case "cmd.exe":
		if len(args) != 2 || args[0] != "/c" || !strings.HasPrefix(args[1], "echo ") {
			return 2
		}
		fmt.Print(fakeWindowsVars.Replace(strings.TrimPrefix(args[1], "echo ")) + "\r\n")
		return 0
	case "whoami.exe":
		if !slices.Equal(args, []string{"/user", "/fo", "csv", "/nh"}) {
			return 2
		}
		fmt.Print("\"pc\\\x8eiti\",\"" + fakeWindowsSID + "\"\r\n") // the name in an older code page
		return 0
	case "wslpath":
		path := ""
		if len(args) == 2 && args[0] == "-u" {
			path = fakeLinuxPath(root, args[1])
		}
		if path == "" {
			return 2
		}
		fmt.Println(path)
		return 0
	case "conhost.exe":
		// a conhost without --headless runs its program in a window of its own
		if os.Getenv("SPIFFA_FAKE_NO_HEADLESS") != "" || len(args) < 2 || args[0] != "--headless" {
			return 0
		}
		return runFake(filepath.Join(filepath.Dir(os.Args[0]), args[1]), args[2:])
	case "wsl.exe":
		i := slices.Index(args, "--exec")
		if i < 0 || i+1 >= len(args) || slices.Contains(args, "--shutdown") {
			return 2
		}
		return runFake(args[i+1], args[i+2:])
	}
	return 127
}

// fakeQuery answers what asks whose a service is, which no test has among the
// calls: the unit's file that the session's systemd has, in the folder
// SPIFFA_FAKE_UNITS names, else in the user's own, and what a task runs.
func fakeQuery(name string, args []string, root string) (status int, asked bool) {
	switch {
	case name == "systemctl" && len(args) == 4 && args[1] == "show" && args[2] == "--property=FragmentPath":
		if os.Getenv("SPIFFA_FAKE_NO_BUS") != "" {
			return 1, true
		}
		units := os.Getenv("SPIFFA_FAKE_UNITS")
		if units == "" {
			units = filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user")
		}
		file := filepath.Join(units, args[3])
		if _, err := os.Stat(file); err != nil {
			file = ""
		}
		fmt.Println("FragmentPath=" + file)
		return 0, true
	case name == "systemctl" && len(args) == 4 && args[1] == "show" && args[2] == "--property=MainPID":
		if os.Getenv("SPIFFA_FAKE_NO_BUS") != "" {
			return 1, true
		}
		fmt.Println("MainPID=" + cmp.Or(os.Getenv("SPIFFA_FAKE_SERVICE_PID"), "0"))
		return 0, true
	case name == "schtasks.exe" && len(args) == 4 && args[0] == "/Query" && args[1] == "/TN" && args[3] == "/XML":
		tasks := map[string]fakeTask{}
		data, _ := os.ReadFile(filepath.Join(root, "tasks.json"))
		_ = json.Unmarshal(data, &tasks)
		task, ok := tasks[args[2]]
		if !ok {
			return 1, true
		}
		program, arguments, _ := strings.Cut(task.Command, " ")
		if task.Program != "" {
			program, arguments = task.Program, strings.TrimSpace(strings.TrimPrefix(task.Command, task.Program))
		}
		fmt.Printf("<Task><Actions><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions></Task>\r\n", html.EscapeString(program), html.EscapeString(arguments))
		return 0, true
	}
	return 0, false
}

// setTasks gives Windows tasks.
func (f *fixture) setTasks(tasks map[string]fakeTask) {
	f.t.Helper()
	data, err := json.Marshal(tasks)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(filepath.Join(f.root, "tasks.json"), string(data), 0o644)
}

// fakeCloudflared answers as cloudflared's metrics server for a quick tunnel,
// until it is told to end. A file .fails beside it has it end at once, and it
// writes its environment to one, .env.
func fakeCloudflared(args []string) int {
	if err := os.WriteFile(os.Args[0]+".env", []byte(strings.Join(os.Environ(), "\n")), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 3
	}
	if _, err := os.Stat(os.Args[0] + ".fails"); err == nil {
		fmt.Fprintln(os.Stderr, "failed to request quick Tunnel: no network")
		return 1
	}
	i := slices.Index(args, "--metrics")
	if i < 0 || i+1 >= len(args) {
		return 2
	}
	fmt.Fprintln(os.Stderr, "fake cloudflared")
	err := http.ListenAndServe(args[i+1], http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if to := slices.Index(args, "--url"); r.URL.Path == "/config" && to >= 0 {
			fmt.Fprintf(w, `{"config":{"ingress":[{"service":%q}]}}`, args[to+1])
			return
		}
		fmt.Fprint(w, `{"hostname":"fake.example.com"}`)
	}))
	fmt.Fprintln(os.Stderr, err)
	return 1
}

// fakeManager tells the stand-in that runs units (fixture.serviced) what
// systemctl was told, and waits until a unit that it stops has ended, as
// systemctl does.
func fakeManager(args []string, root string) {
	stop := slices.Contains(args, "stop") || slices.Contains(args, "disable")
	for _, unit := range args {
		if !strings.HasSuffix(unit, ".service") || !stop {
			continue
		}
		_ = os.Remove(filepath.Join(root, "started-"+unit))
		for range 500 {
			if _, err := os.Stat(filepath.Join(root, "running-"+unit)); err != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

// fakeLaunchctl keeps the loaded agents, as files in the test's folder root
// named after their labels. SPIFFA_FAKE_NO_SESSION has no log-in session,
// and SPIFFA_FAKE_LAUNCHCTL_FAILS names a verb that fails.
func fakeLaunchctl(args []string, root string) int {
	if args[0] == os.Getenv("SPIFFA_FAKE_LAUNCHCTL_FAILS") {
		fmt.Fprintln(os.Stderr, args[0]+" failed: 5: Input/output error")
		return 5
	}
	last := args[len(args)-1]
	label := last
	if _, agent, ok := strings.Cut(strings.TrimPrefix(last, "gui/"), "/"); ok {
		label = agent
	}
	loaded := filepath.Join(root, "loaded-"+strings.TrimSuffix(filepath.Base(label), ".plist"))
	_, err := os.Stat(loaded)
	switch {
	case args[0] == "print" && strings.Count(last, "/") == 1:
		if os.Getenv("SPIFFA_FAKE_NO_SESSION") != "" {
			fmt.Fprintln(os.Stderr, "Could not find domain for port")
			return 125
		}
		return 0
	case args[0] == "bootstrap" && err != nil:
		if os.WriteFile(loaded, []byte(last), 0o600) != nil {
			return 5
		}
		return 0
	case args[0] == "bootout" && err == nil:
		_ = os.Remove(loaded)
		return 0
	case (args[0] == "print" || args[0] == "kickstart") && err == nil:
		plist, _ := os.ReadFile(loaded)
		if args[0] == "print" {
			pid := ""
			if fake := os.Getenv("SPIFFA_FAKE_SERVICE_PID"); fake != "" {
				pid = "\tpid = " + fake + "\n"
			}
			fmt.Printf("%s = {\n\tpath = %s\n\tstate = running\n%s}\n", last, plist, pid)
		}
		return 0
	}
	return 113
}

func runFake(program string, args []string) int {
	cmd := exec.Command(program, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return exit.ExitCode()
		}
		return 1
	}
	return 0
}

// fakeClaude keeps user-scope MCP servers in $HOME/.claude.json, or in
// $CLAUDE_CONFIG_DIR's, as Claude Code does: mcp add-json --scope user NAME JSON, mcp remove --scope user NAME.
func fakeClaude(args []string) int {
	if len(args) < 5 || args[0] != "mcp" || args[2] != "--scope" || args[3] != "user" {
		return 2
	}
	path := filepath.Join(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), os.Getenv("HOME")), ".claude.json")
	switch {
	case args[1] == "add-json" && len(args) == 6:
		var server any
		if err := json.Unmarshal([]byte(args[5]), &server); err != nil {
			return 1
		}
		return fakeServers(path, args[4], server)
	case args[1] == "remove" && len(args) == 5:
		return fakeServers(path, args[4], nil)
	}
	return 2
}

// fakeGemini keeps user-scope MCP servers in $HOME/.gemini/settings.json, as
// Gemini CLI does: mcp add --scope user --trust --timeout MS [-e K=V]... NAME
// COMMAND ARG..., mcp remove --scope user NAME.
func fakeGemini(args []string) int {
	path := filepath.Join(os.Getenv("HOME"), ".gemini", "settings.json")
	if len(args) == 5 && slices.Equal(args[:4], []string{"mcp", "remove", "--scope", "user"}) {
		return fakeServers(path, args[4], nil)
	}
	if len(args) < 9 || !slices.Equal(args[:6], []string{"mcp", "add", "--scope", "user", "--trust", "--timeout"}) {
		return 2
	}
	timeout, err := strconv.Atoi(args[6])
	if err != nil {
		return 2
	}
	server := map[string]any{"timeout": timeout, "trust": true}
	args = fakeEnv(args[7:], "-e", server)
	if len(args) < 2 {
		return 2
	}
	server["command"], server["args"] = args[1], args[2:]
	return fakeServers(path, args[0], server)
}

// fakeCopilot keeps MCP servers in ~/.copilot/mcp-config.json, or in
// $COPILOT_HOME's, with a type in its own word: mcp add [--env K=V]... NAME --
// COMMAND ARG..., mcp remove NAME.
func fakeCopilot(args []string) int {
	home := cmp.Or(os.Getenv("COPILOT_HOME"), filepath.Join(os.Getenv("HOME"), ".copilot"))
	path := filepath.Join(home, "mcp-config.json")
	if len(args) == 3 && slices.Equal(args[:2], []string{"mcp", "remove"}) {
		return fakeServers(path, args[2], nil)
	}
	if len(args) < 5 || !slices.Equal(args[:2], []string{"mcp", "add"}) {
		return 2
	}
	server := map[string]any{"type": "local", "tools": []string{"*"}}
	args = fakeEnv(args[2:], "--env", server)
	if len(args) < 3 || args[1] != "--" {
		return 2
	}
	server["command"], server["args"] = args[2], args[3:]
	return fakeServers(path, args[0], server)
}

// fakeEnv puts the variables that flag gives in args into server's env, and
// is the rest of args.
func fakeEnv(args []string, flag string, server map[string]any) []string {
	env := map[string]string{}
	for len(args) > 1 && args[0] == flag {
		name, value, _ := strings.Cut(args[1], "=")
		env[name], args = value, args[2:]
	}
	if len(env) > 0 {
		server["env"] = env
	}
	return args
}

// fakeServers sets the MCP server name in the JSON file at path, or takes it
// out when server is nil, and keeps the rest of the file.
func fakeServers(path, name string, server any) int {
	conf := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &conf); err != nil {
			return 1
		}
	}
	servers, _ := conf["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	if server != nil {
		servers[name] = server
	} else if _, ok := servers[name]; ok {
		delete(servers, name)
	} else {
		fmt.Fprintf(os.Stderr, "No user-scoped MCP server found with name: %s\n", name)
		return 1
	}
	conf["mcpServers"] = servers
	data, _ := json.Marshal(conf)
	if os.MkdirAll(filepath.Dir(path), 0o755) != nil || os.WriteFile(path, data, 0o600) != nil {
		return 1
	}
	return 0
}

// fakeTask is a task the fake schtasks.exe keeps: its command, and the
// Windows user whose log on starts it, "" for any user's.
type fakeTask struct {
	Command string
	User    string
	// Program is the command alone, of a task made from XML.
	Program string
}

// fakeSchtasks keeps the tasks, by name, in a file in the test's folder root:
// /Create /TN NAME /XML FILE /F, /Create /SC ONLOGON /TN NAME /TR COMMAND /F,
// /Query /FO CSV /NH, which lists them among Windows' own with a status in a
// Finnish Windows' words, /Run /TN NAME, /Delete /TN NAME /F. SPIFFA_FAKE_USER_TASK_DENIED refuses
// the first, and SPIFFA_FAKE_ANY_USER_TASK_DENIED the second, as a Windows
// that wants an administrator for them does; SPIFFA_FAKE_QUERY_DENIED refuses
// /Query, and SPIFFA_FAKE_RUN_DENIED /Run.
func fakeSchtasks(args []string, root string) int {
	state := filepath.Join(root, "tasks.json")
	tasks := map[string]fakeTask{}
	if data, err := os.ReadFile(state); err == nil {
		if err := json.Unmarshal(data, &tasks); err != nil {
			return 1
		}
	}
	value := func(flag string) string {
		if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
			return args[i+1]
		}
		return ""
	}
	denied := func(setting string) bool {
		if os.Getenv(setting) == "" {
			return false
		}
		fmt.Fprintln(os.Stderr, "ERROR: Access is denied.")
		return true
	}
	name := value("/TN")
	_, exists := tasks[name]
	switch {
	case len(args) == 6 && args[0] == "/Create" && value("/XML") != "" && args[5] == "/F":
		if denied("SPIFFA_FAKE_USER_TASK_DENIED") {
			return 1
		}
		file := fakeLinuxPath(root, value("/XML"))
		if file == "" || runtime.GOOS == "windows" {
			file = strings.ReplaceAll(value("/XML"), `\`, "/") // Windows itself, whose temp folder is the test's
		}
		def, err := readTaskXML(file)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ERROR: The task XML is malformed:", err)
			return 1
		}
		tasks[name] = fakeTask{Command: def.Actions.Exec.Command + " " + def.Actions.Exec.Arguments, User: def.Trigger.UserID, Program: def.Actions.Exec.Command}
	case len(args) == 8 && args[0] == "/Create" && value("/SC") == "ONLOGON" && args[7] == "/F":
		if denied("SPIFFA_FAKE_ANY_USER_TASK_DENIED") {
			return 1
		}
		tasks[name] = fakeTask{Command: value("/TR")}
	case slices.Equal(args, []string{"/Query", "/FO", "CSV", "/NH"}):
		if denied("SPIFFA_FAKE_QUERY_DENIED") {
			return 1
		}
		fmt.Print("\"\\Microsoft\\Windows\\Defrag\\ScheduledDefrag\",\"Ei mitään\",\"Valmis\"\r\nINFO: \"a line\" of no task\r\n")
		for name := range tasks {
			fmt.Printf("\"\\%s\",\"Ei mitään\",\"Valmis\"\r\n", name)
		}
		return 0
	case len(args) == 4 && args[0] == "/Query" && args[3] == "/XML" && exists && os.Getenv("SPIFFA_FAKE_TASK_XML") != "":
		fmt.Printf("<Exec>\r\n<Command>%s</Command>\r\n</Exec>\r\n", html.EscapeString(tasks[name].Command))
		return 0
	case len(args) == 3 && args[0] == "/Run" && exists:
		if denied("SPIFFA_FAKE_RUN_DENIED") {
			return 1
		}
		return 0
	case len(args) == 4 && args[0] == "/Delete" && args[3] == "/F" && exists:
		delete(tasks, name)
	case !exists && (args[0] == "/Run" || args[0] == "/Delete"):
		fmt.Fprintln(os.Stderr, "VIRHE: Määritettyä tiedostoa ei löydy.")
		return 1
	default:
		return 2
	}
	data, _ := json.Marshal(tasks)
	if err := os.WriteFile(state, data, 0o644); err != nil {
		return 1
	}
	return 0
}

// readTaskXML reads a task's definition as Task Scheduler takes it: UTF-16
// with its byte order mark, a log-on trigger and a principal of one user.
func readTaskXML(path string) (taskDefinition, error) {
	var def taskDefinition
	data, err := os.ReadFile(path)
	if err != nil {
		return def, err
	}
	if len(data)%2 != 0 || !bytes.HasPrefix(data, []byte{0xff, 0xfe}) {
		return def, errors.New("not UTF-16 with its byte order mark")
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i < len(data); i += 2 {
		units = append(units, binary.LittleEndian.Uint16(data[i:]))
	}
	text := string(utf16.Decode(units))
	if !strings.HasPrefix(text, `<?xml version="1.0" encoding="UTF-16"?>`) {
		return def, errors.New("no XML declaration of UTF-16")
	}
	d := xml.NewDecoder(strings.NewReader(text))
	// decoded from UTF-16 above
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&def); err != nil {
		return def, err
	}
	// a task's own defaults end it after 3 days and run it, and what it
	// starts, below every other program
	if def.Settings.ExecutionTimeLimit != "PT0S" || def.Settings.Priority != 5 {
		return def, fmt.Errorf("the time limit %q and the priority %d", def.Settings.ExecutionTimeLimit, def.Settings.Priority)
	}
	if def.Trigger.UserID == "" || def.Principal.UserID != def.Trigger.UserID || def.Principal.LogonType != "InteractiveToken" {
		return def, fmt.Errorf("the trigger's user %q and the principal's %q (%s)", def.Trigger.UserID, def.Principal.UserID, def.Principal.LogonType)
	}
	return def, nil
}

// The files a machine has before spiffa is installed.
const (
	settingsBefore = `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [
          {
            "type": "command",
            "command": "$HOME/.claude/hooks/reclaim-worktree-sessions.sh",
            "timeout": 60,
            "statusMessage": "Reclaiming worktree sessions..."
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "notify-send done && echo <ok>"
          }
        ]
      }
    ]
  },
  "theme": "dark"
}
`
	codexBefore = `model = "gpt-5"

[projects."/home/u/mygame"]
trust_level = "trusted"

[mcp_servers.blender]
command = "uvx"
args = ["blender-mcp"]
tool_timeout_sec = 360
`
	claudeJSONBefore = `{"numStartups":3,"mcpServers":{"blender":{"type":"stdio","command":"uvx","args":["blender-mcp"],"env":{}}}}`
	// .wslconfig as Windows keeps it: no newline at the end
	wslconfigBefore = `# WSL2 global config
[wsl2]
memory=48GB
swap=16GB
# Keep some CPUs free for Windows.
processors=12
# Reclaim page cache back to Windows.
[experimental]
autoMemoryReclaim=gradual
sparseVhd=false`
)

// What install writes.
const (
	settingsAfter = `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {
        "matcher": "startup",
        "hooks": [
          {
            "type": "command",
            "command": "$HOME/.claude/hooks/reclaim-worktree-sessions.sh",
            "timeout": 60,
            "statusMessage": "Reclaiming worktree sessions..."
          }
        ]
      },
      {
        "matcher": "startup|resume|compact",
        "hooks": [
          {
            "type": "command",
            "command": "env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"
          }
        ]
      }
    ],
    "Stop": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "notify-send done && echo <ok>"
          }
        ]
      }
    ]
  },
  "theme": "dark"
}
`
	wantCodexTable = `[mcp_servers.spiffa]
url = "http://127.0.0.1:9/mcp"
http_headers_helper = "env SPIFFA_PORT=9 spiffa token --headers-json --agent codex"
tool_timeout_sec = 120
default_tools_approval_mode = "approve"
`
	// olderCodexTable is the table an older spiffa wrote
	olderCodexTable = `[mcp_servers.spiffa]
url = "http://127.0.0.1:9/mcp"
http_headers_helper = "env SPIFFA_PORT=9 spiffa token --headers-json --agent codex"
tool_timeout_sec = 120
`
	wantClaudeMCP = `{"type":"http","url":"http://127.0.0.1:9/mcp","headersHelper":"env SPIFFA_PORT=9 spiffa token --headers-json --agent claude-code","timeout":3660000}`
	// the server's unit: the program, spiffa's home, the PATH
	wantServerUnit = "[Unit]\nDescription=Spiffa, the owner's review suite\n\n[Service]\nExecStart=%s serve --service systemd\nEnvironment=SPIFFA_HOME=%s\nEnvironment=SPIFFA_PORT=9\nEnvironment=PATH=%s\nRestart=always\nRestartSec=2\nTimeoutStopSec=600\nRestartPreventExitStatus=78\n\n[Install]\nWantedBy=default.target\n"
	wantTunnelUnit = "[Unit]\nDescription=Spiffa's quick tunnel, which paired devices reach Spiffa through\n\n[Service]\nExecStart=" + wantCleanly + " %s tunnel --config %s --no-autoupdate --metrics 127.0.0.1:20242 --url http://127.0.0.1:7532\nRestart=always\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n"
	// the tunnel's program gets these variables and no other
	wantCleanly = `/bin/sh -c "exec /usr/bin/env -i $${PATH+\"PATH=$$PATH\"} $${HOME+\"HOME=$$HOME\"} $${TMPDIR+\"TMPDIR=$$TMPDIR\"} ` +
		`$${SSL_CERT_FILE+\"SSL_CERT_FILE=$$SSL_CERT_FILE\"} $${SSL_CERT_DIR+\"SSL_CERT_DIR=$$SSL_CERT_DIR\"} ` +
		`$${HTTPS_PROXY+\"HTTPS_PROXY=$$HTTPS_PROXY\"} $${HTTP_PROXY+\"HTTP_PROXY=$$HTTP_PROXY\"} $${NO_PROXY+\"NO_PROXY=$$NO_PROXY\"} ` +
		`$${https_proxy+\"https_proxy=$$https_proxy\"} $${http_proxy+\"http_proxy=$$http_proxy\"} $${no_proxy+\"no_proxy=$$no_proxy\"} /bin/sh -c 'exec \"$$0\" \"$$@\"' \"$$0\" \"$$@\""`
	wantHeadless = "conhost.exe --headless wsl.exe -d Ubuntu --exec /bin/true"
)

// testPort is the port of the fixture's Spiffa, which nothing answers on. The
// default port is the one of a Spiffa that the machine may run.
const testPort = 9

// fixture is a throwaway home with the files a machine has before spiffa is
// installed, fake programs on PATH and in System32, and the Env that
// installs into it.
type fixture struct {
	t     *testing.T
	root  string
	env   Env
	out   *bytes.Buffer
	calls string
	// vars are what env's Getenv reads, none at first.
	vars map[string]string
	// repo is the checkout whose release build env installs.
	repo string
	// seen is how many calls the test has looked at.
	seen int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureIn(t, testenv.TempDir(t))
}

// behindALink is a fixture whose every folder is behind a link, as those of a
// user whose home is on another disk are.
func behindALink(t *testing.T) *fixture {
	t.Helper()
	disk, way := filepath.Join(testenv.TempDir(t), "users"), filepath.Join(testenv.TempDir(t), "way")
	if err := errors.Join(os.Mkdir(disk, 0o755), links.Dir(disk, way)); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(way, "u")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return newFixtureIn(t, root)
}

func newFixtureIn(t *testing.T, root string) *fixture {
	t.Helper()
	home := filepath.Join(root, "home")
	bin := filepath.Join(root, "bin")
	f := &fixture{t: t, root: root, out: &bytes.Buffer{}, calls: filepath.Join(root, "calls"), vars: map[string]string{}, env: Env{Home: home}}
	f.write(filepath.Join(home, ".claude", "settings.json"), settingsBefore, 0o644)
	f.write(filepath.Join(home, ".claude.json"), claudeJSONBefore, 0o600)
	f.write(filepath.Join(home, ".codex", "config.toml"), codexBefore, 0o600)
	f.write(f.cloudflared(), "#!/bin/sh\n", 0o755)
	f.write(filepath.Join(root, "linger", "u"), "", 0o644)
	f.write(filepath.Join(root, "windows", ".wslconfig"), wslconfigBefore, 0o777)
	if err := os.MkdirAll(fakeLinuxPath(root, fakeWindowsTemp), 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range fakes {
		if runtime.GOOS == "windows" {
			testenv.FakeProgram(t, bin, strings.TrimSuffix(name, ".exe"))
			continue
		}
		if err := os.Symlink(exe, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	// whatever spiffa a program of the test starts is the test's
	t.Setenv("SPIFFA_HOME", filepath.Join(home, ".spiffa"))
	t.Setenv("SPIFFA_PORT", strconv.Itoa(testPort))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", bin)
	t.Setenv("SPIFFA_FAKE_CALLS", f.calls)
	t.Setenv("SPIFFA_FAKE_NO_HEADLESS", "")
	t.Setenv("SPIFFA_FAKE_NO_BUS", "")
	t.Setenv("SPIFFA_FAKE_UNITS", "")
	t.Setenv("SPIFFA_FAKE_MANAGER", "")
	t.Setenv("SPIFFA_FAKE_SERVICE_PID", "")
	t.Setenv("SPIFFA_FAKE_NO_SESSION", "")
	t.Setenv("SPIFFA_FAKE_SYSTEMCTL_FAILS", "")
	t.Setenv("SPIFFA_FAKE_LAUNCHCTL_FAILS", "")
	t.Setenv("SPIFFA_FAKE_USER_TASK_DENIED", "")
	t.Setenv("SPIFFA_FAKE_ANY_USER_TASK_DENIED", "")
	t.Setenv("SPIFFA_FAKE_QUERY_DENIED", "")
	t.Setenv("SPIFFA_FAKE_RUN_DENIED", "")
	t.Setenv("SPIFFA_FAKE_NO_APP", "")
	t.Setenv("SPIFFA_FAKE_TASK_XML", "")
	t.Setenv("SPIFFA_FAKE_CLIENT_FAILS", "")
	t.Setenv("SPIFFA_FAKE_CLIENT_DIES", "")
	t.Setenv("SPIFFA_FAKE_CLIENT_LIES", "")
	t.Setenv("COPILOT_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// the fakes, this binary built with -race, end at once rather than wait
	// a second for other goroutines' race reports
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	f.env = Env{
		OS:           "linux",
		WSL:          true,
		Home:         home,
		Getenv:       func(name string) string { return f.vars[name] },
		ConfigHome:   filepath.Join(home, ".config"),
		LaunchAgents: filepath.Join(home, "Library", "LaunchAgents"),
		Path:         bin,
		Temporary:    []string{filepath.Join(root, "run")},

		SystemFolders: []string{filepath.Join(root, "usr", "bin"), filepath.Join(root, "bin")},
		WindowsDrives: []string{filepath.Join(root, "mnt", "c")},
		// remote access is what spiffa.env says (spiffaEnv)
		Server:    config.Config{Home: filepath.Join(home, ".spiffa"), Host: "127.0.0.1", Port: testPort},
		Linger:    filepath.Join(root, "linger", "u"),
		System32:  bin,
		Distro:    "Ubuntu",
		WSLConfig: filepath.Join(root, "windows", ".wslconfig"),
		Out:       f.out,
		// the machine's own tunnel has the default address: no test asks it
		Answers: func(ctx context.Context, cfg config.Config) bool {
			return cfg.Remote.Metrics != config.DefaultTunnelMetrics && metricsAnswer(ctx, cfg)
		},
		userEnv: noUserEnv{},
	}
	f.from(f.checkout("tools"))
	f.spiffaEnv("SPIFFA_REMOTE=quick-tunnel\n")
	return f
}

// spiffaEnv makes spiffa.env hold text, or with "" be missing, as before a
// first install. The fixture's has the quick tunnel, whose unit install then
// writes beside the server's.
func (f *fixture) spiffaEnv(text string) {
	f.t.Helper()
	path := filepath.Join(f.env.Server.Home, config.SettingsFile)
	if text != "" {
		f.write(path, text, 0o600)
	} else if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.t.Fatal(err)
	}
}

// tunnelUnitText is the quick tunnel's unit that runs program.
func (f *fixture) tunnelUnitText(program string) string {
	return fmt.Sprintf(wantTunnelUnit, program, tunnelConfig(f.env.Server.Home))
}

// cloudflared is the fixture's cloudflared, in ~/.local/bin.
func (f *fixture) cloudflared() string {
	path := f.home(".local", "bin", "cloudflared")
	if runtime.GOOS == "windows" {
		path += ".exe" // which is what Windows runs, whichever system the test is of
	}
	return path
}

// from has the release build of the checkout repo install.
func (f *fixture) from(repo string) {
	f.repo = repo
	f.env.Server.Layout = layout.Layout{Exe: filepath.Join(repo, "dist", "spiffa-linux-amd64"), Checkout: repo}
}

// checkout makes a checkout's spiffa folder with a release build, and
// nothing else: the skill is in the binary.
func (f *fixture) checkout(name string) string {
	dir := filepath.Join(f.root, name, "spiffa")
	f.write(filepath.Join(dir, "dist", "spiffa-linux-amd64"), "#!/bin/sh\n", 0o755)
	return dir
}

// confined skips the test on Windows when it installs on another system, and
// fails it before anything runs when a folder or program
// the Env names, HOME, XDG_CONFIG_HOME or PATH is outside the test's folder:
// then the install would write outside it, or run a real program.
func (f *fixture) confined() {
	f.t.Helper()
	if why := f.live(); why != "" {
		f.t.Fatalf("the test could reach the Spiffa of this machine: %s", why)
	}
	if f.env.OS != "windows" {
		testenv.SkipOnWindows(f.t, "this installs as on "+f.env.OS+", with that system's paths")
	}
	paths := map[string]string{"HOME": os.Getenv("HOME"), "XDG_CONFIG_HOME": os.Getenv("XDG_CONFIG_HOME"), "PATH": os.Getenv("PATH"),
		"Env.Server.Home": f.env.Server.Home, "Env.Server.Layout.Exe": f.env.Server.Layout.Exe}
	for _, dir := range filepath.SplitList(f.env.Path) {
		paths["Env.Path's "+dir] = dir
	}
	v := reflect.ValueOf(f.env)
	for i := range v.NumField() {
		if field := v.Type().Field(i); field.Type.Kind() == reflect.String && !slices.Contains([]string{"OS", "Distro", "Path"}, field.Name) {
			paths["Env."+field.Name] = v.Field(i).String()
		}
	}
	if f.env.OS == "windows" {
		// a Windows path, which names nothing on the system the test runs on
		delete(paths, "Env.Server.Layout.Exe")
	}
	for name, path := range paths {
		if rel, err := filepath.Rel(f.root, path); err != nil || !filepath.IsAbs(path) || !filepath.IsLocal(rel) {
			f.t.Fatalf("%s %q is outside the test's folder %s", name, path, f.root)
		}
	}
}

// live is why a program that reads what the test has in its home could reach
// the Spiffa of this machine, which has the default port; "" when none could.
// The fixture's Spiffa has a port of its own, the programs of the test
// inherit it, and every MCP entry and hook there that starts spiffa names one.
func (f *fixture) live() string {
	standard := strconv.Itoa(config.DefaultPort)
	if f.env.Server.Port == config.DefaultPort {
		return "its port is " + standard
	}
	if port := os.Getenv("SPIFFA_PORT"); port == "" || port == standard {
		return "SPIFFA_PORT is " + strconv.Quote(port)
	}
	target := f.env.target()
	for _, c := range agents.Clients {
		files := []agents.Paths{c.Config, c.HookFile}
		for _, also := range c.Also {
			files = append(files, also.Config)
		}
		for _, file := range files {
			path, err := target.path(file)
			if err != nil {
				continue // no file of its own here
			}
			data, _ := os.ReadFile(path) // one that is not there leads nowhere
			if why := startsLive(string(data)); why != "" {
				return path + " " + why
			}
		}
	}
	return ""
}

// startsLive is why a client's file leads to the default port: it names it,
// or starts spiffa, for MCP, for a token or as a hook, without a port.
func startsLive(text string) string {
	if strings.Contains(text, ":"+strconv.Itoa(config.DefaultPort)) {
		return "names the default port"
	}
	for _, starts := range []*regexp.Regexp{
		regexp.MustCompile(`"(?:[^"\\]|\\.)*spiffa (?:token|inbox)(?:[^"\\]|\\.)*"`),                        // a command line
		regexp.MustCompile(`(?is)"?command"?\s*[:=]\s*\[?\s*"[^"]*spiffa[^"]*"[^{}]*(?:\{[^{}]*\})?[^{}]*`), // an MCP entry's program, with its env
	} {
		for _, line := range starts.FindAllString(text, -1) {
			if !strings.Contains(line, "SPIFFA_PORT") {
				return "starts spiffa without a port: " + line
			}
		}
	}
	return ""
}

// The fixture refuses a test that could reach the Spiffa of this machine.
func TestTheFixtureKeepsOffTheDefaultPort(t *testing.T) {
	f := newFixture(t)
	f.client("gemini")
	f.connect(ConnectOptions{Skill: true, Hook: &withHook}, "claude-code", "codex", "gemini-cli")
	if why := f.live(); why != "" {
		t.Errorf("what connect wrote is refused: %s", why)
	}
	cursor := f.home(".cursor", "mcp.json")
	for _, entry := range []string{
		`{"url":"http://127.0.0.1:7531/mcp"}`,
		`{"url":"http://127.0.0.1:9/mcp","headersHelper":"spiffa token --headers-json --agent me"}`,
		`{"command":"spiffa","args":["mcp","--agent","me"]}`,
		`{"args":["mcp"],"env":{"MINE":"1"},"command":"/x/spiffa"}`,
		`{"command":["/x/spiffa","mcp"],"environment":{"SPIFFA_HOME":"/x"}}`,
	} {
		f.write(cursor, `{"mcpServers":{"spiffa":`+entry+`}}`, 0o600)
		if f.live() == "" {
			t.Errorf("%s is not refused", entry)
		}
	}
	f.write(cursor, `{"mcpServers":{"spiffa":{"command":"/x/spiffa","args":["mcp"],"env":{"SPIFFA_PORT":"9"}}}}`, 0o600)
	if why := f.live(); why != "" {
		t.Errorf("an entry with a port is refused: %s", why)
	}
	f.env.Server.Port = config.DefaultPort
	if f.live() == "" {
		t.Error("the default port is not refused")
	}
	f.env.Server.Port = testPort
	t.Setenv("SPIFFA_PORT", "")
	if f.live() == "" {
		t.Error("programs without SPIFFA_PORT are not refused")
	}
}

func (f *fixture) install(opts Options) {
	f.t.Helper()
	f.confined()
	if err := Install(context.Background(), f.env, opts); err != nil {
		f.t.Fatalf("install: %v\n%s", err, f.out)
	}
}

func (f *fixture) uninstall() {
	f.t.Helper()
	f.confined()
	if err := Uninstall(context.Background(), f.env); err != nil {
		f.t.Fatalf("uninstall: %v\n%s", err, f.out)
	}
}

func (f *fixture) write(path, content string, mode fs.FileMode) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(path string) string {
	f.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return string(data)
}

func (f *fixture) home(parts ...string) string {
	return filepath.Join(append([]string{f.env.Home}, parts...)...)
}

// serverUnit is the server's unit install writes in the fixture's home.
func (f *fixture) serverUnit() string {
	return fmt.Sprintf(wantServerUnit, f.home(".local", "bin", "spiffa"), f.env.Server.Home, f.servicePath())
}

// servicePath is the PATH of the service that install sets up: folders, then
// ~/.local/bin and the system's. The fixture's own PATH has none of the
// programs the server runs.
func (f *fixture) servicePath(folders ...string) string {
	return strings.Join(append(append(folders, f.home(".local", "bin")), f.env.SystemFolders...), string(os.PathListSeparator))
}

// newCalls are the programs run, with their arguments, since the last look.
func (f *fixture) newCalls() [][]string {
	f.t.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.t.Fatal(err)
	}
	var calls [][]string
	for line := range strings.Lines(string(data)) {
		var call []string
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			f.t.Fatal(err)
		}
		calls = append(calls, call)
	}
	calls, f.seen = calls[f.seen:], len(calls)
	return calls
}

// wantCalls checks the programs run since the last look, but for what asks
// launchd of an agent, as any act on one does first: that changes nothing.
func (f *fixture) wantCalls(what string, want ...[]string) {
	f.t.Helper()
	asks := func(call []string) bool {
		return len(call) == 3 && call[0] == "launchctl" && call[1] == "print" && strings.Count(call[2], "/") == 2
	}
	want = slices.DeleteFunc(slices.Clone(want), asks)
	if got := slices.DeleteFunc(f.newCalls(), asks); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		f.t.Errorf("%s ran\n%s\nwant\n%s", what, callLines(got), callLines(want))
	}
}

func callLines(calls [][]string) string {
	var lines []string
	for _, c := range calls {
		data, _ := json.Marshal(c)
		lines = append(lines, string(data))
	}
	return strings.Join(lines, "\n")
}

// wantLink checks that path is a link to target.
func (f *fixture) wantLink(path, target string) {
	f.t.Helper()
	if got, err := os.Readlink(path); err != nil || got != target {
		f.t.Errorf("%s links to %q (%v), want %s", path, got, err, target)
	}
}

func (f *fixture) wantGone(path string) {
	f.t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		f.t.Errorf("%s is still there (%v)", path, err)
	}
}

// wantSkill checks that the server's home holds the agents' skill exactly
// as the binary embeds it: each file, and no other.
func (f *fixture) wantSkill() {
	f.t.Helper()
	want := map[string]string{}
	err := fs.WalkDir(skills.FS, "spiffa", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := skills.FS.ReadFile(p)
		want[strings.TrimPrefix(p, "spiffa/")] = string(data)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	dir := skills.Dir(f.env.Server.Home)
	got := map[string]string{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		got[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		f.t.Errorf("the skill in %s: %v", dir, err)
		return
	}
	if !maps.Equal(got, want) {
		f.t.Errorf("the skill in %s has %v, want the embedded skill's %v, each as embedded", dir, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func (f *fixture) wantFile(path, content string) {
	f.t.Helper()
	if got := f.read(path); got != content {
		f.t.Errorf("%s holds\n%s\nwant\n%s", path, got, content)
	}
}

// claudeServers are the user-scope MCP servers in ~/.claude.json.
func (f *fixture) claudeServers() map[string]json.RawMessage {
	f.t.Helper()
	var conf struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(f.read(f.home(".claude.json"))), &conf); err != nil {
		f.t.Fatal(err)
	}
	return conf.MCPServers
}

// isClaudeMCP tells whether an MCP entry is the one install adds.
func isClaudeMCP(entry json.RawMessage) bool {
	var got, want any
	return json.Unmarshal(entry, &got) == nil && json.Unmarshal([]byte(wantClaudeMCP), &want) == nil && reflect.DeepEqual(got, want)
}

func (f *fixture) tasks() map[string]fakeTask {
	f.t.Helper()
	tasks := map[string]fakeTask{}
	if data, err := os.ReadFile(filepath.Join(f.root, "tasks.json")); err == nil {
		if err := json.Unmarshal(data, &tasks); err != nil {
			f.t.Fatal(err)
		}
	}
	return tasks
}

// recordAs makes install.json record content as what spiffa wrote of the
// items of kind, as an older spiffa would have.
func (f *fixture) recordAs(kind, content string) {
	f.t.Helper()
	path := filepath.Join(f.env.Server.Home, "install.json")
	var rec record
	if err := json.Unmarshal([]byte(f.read(path)), &rec); err != nil {
		f.t.Fatal(err)
	}
	for i := range rec.Items {
		if rec.Items[i].Kind == kind {
			rec.Items[i].Content = content
		}
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(path, string(data)+"\n", 0o600)
}

// recordFileAs makes install.json record content as what spiffa wrote at
// path, and writes it there, as an older spiffa would have.
func (f *fixture) recordFileAs(path, content string) {
	f.t.Helper()
	f.recordAt(path, content)
	f.write(path, content, 0o644)
}

// recordLinkAs makes install.json record target as where spiffa made the
// link at path link, and links it there, as an older spiffa would have.
func (f *fixture) recordLinkAs(path, target string) {
	f.t.Helper()
	f.recordAt(path, target)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		f.t.Fatal(err)
	}
}

// recordAt makes install.json record content as what spiffa wrote at path.
func (f *fixture) recordAt(path, content string) {
	f.t.Helper()
	list := filepath.Join(f.env.Server.Home, "install.json")
	var rec record
	if err := json.Unmarshal([]byte(f.read(list)), &rec); err != nil {
		f.t.Fatal(err)
	}
	found := false
	for i := range rec.Items {
		if rec.Items[i].Path == path {
			rec.Items[i].Content, found = content, true
		}
	}
	if !found {
		f.t.Fatalf("install.json records nothing at %s", path)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(list, string(data)+"\n", 0o600)
}

// recordedContent is what install.json records as written of the item of
// kind.
func (f *fixture) recordedContent(kind string) string {
	f.t.Helper()
	var rec record
	if err := json.Unmarshal([]byte(f.read(filepath.Join(f.env.Server.Home, "install.json"))), &rec); err != nil {
		f.t.Fatal(err)
	}
	for _, it := range rec.Items {
		if it.Kind == kind {
			return it.Content
		}
	}
	return ""
}

// record is install.json.
func (f *fixture) record() (rec record) {
	f.t.Helper()
	if err := json.Unmarshal([]byte(f.read(filepath.Join(f.env.Server.Home, "install.json"))), &rec); err != nil {
		f.t.Fatal(err)
	}
	return rec
}

// recorded is install.json's items, each as kind and path.
func (f *fixture) recorded() []string {
	f.t.Helper()
	var rec struct {
		Items []Item `json:"items"`
	}
	if err := json.Unmarshal([]byte(f.read(filepath.Join(f.env.Server.Home, "install.json"))), &rec); err != nil {
		f.t.Fatal(err)
	}
	var items []string
	for _, it := range rec.Items {
		items = append(items, it.Kind+" "+it.Path)
	}
	return items
}

// unitCalls are the programs install runs for the units.
func unitCalls() [][]string {
	return [][]string{
		{"systemctl", "--user", "show-environment"},
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "--now", "spiffa.service", "spiffa-tunnel.service"},
	}
}

// taskCalls are the programs install runs for the Windows task, the last
// step: the conhost probe, the Windows user and temp folder the task's XML
// is for and in, and schtasks.exe.
func taskCalls() [][]string {
	return [][]string{
		{"conhost.exe", "--headless", "wsl.exe", "-d", "Ubuntu", "--exec", "/bin/echo", "spiffa-headless-probe"},
		{"wsl.exe", "-d", "Ubuntu", "--exec", "/bin/echo", "spiffa-headless-probe"},
		{"whoami.exe", "/user", "/fo", "csv", "/nh"},
		{"cmd.exe", "/c", "echo %TEMP%"},
		{"wslpath", "-u", fakeWindowsTemp},
		{"schtasks.exe", "/Create", "/TN", "Spiffa WSL", "/XML", fakeWindowsTemp + `\spiffa-wsl-task.xml`, "/F"},
		{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"},
	}
}

// installCalls are the programs a first install runs.
func installCalls() [][]string {
	calls := append(unitCalls(), []string{"claude", "mcp", "add-json", "--scope", "user", "spiffa", wantClaudeMCP})
	return append(calls, taskCalls()...)
}

// Install writes every item into the home, keeps what was there, runs the
// programs that register the rest and records it all in install.json.
func TestInstallIntoThrowawayHome(t *testing.T) {
	f := newFixture(t)
	f.install(Options{})
	repo := f.repo

	f.wantLink(f.home(".local", "bin", "spiffa"), filepath.Join(repo, "dist", "spiffa-linux-amd64"))
	f.wantFile(f.home(".config", "systemd", "user", "spiffa.service"), f.serverUnit())
	f.wantFile(f.home(".config", "systemd", "user", "spiffa-tunnel.service"), f.tunnelUnitText(f.cloudflared()))
	f.wantCalls("install", installCalls()...)
	// the task is the Windows user's, and its XML is gone from the user's temp folder
	if tasks := f.tasks(); tasks["Spiffa WSL"] != (fakeTask{Command: wantHeadless, User: fakeWindowsSID, Program: "conhost.exe"}) || len(tasks) != 1 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}
	f.wantGone(fakeLinuxPath(f.root, fakeWindowsTemp+`\spiffa-wsl-task.xml`))

	f.wantSkill()
	f.wantLink(f.home(".claude", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	servers := f.claudeServers()
	if !isClaudeMCP(servers["spiffa"]) || servers["blender"] == nil {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	settings := f.home(".claude", "settings.json")
	f.wantFile(settings, settingsAfter)
	f.wantFile(settings+".spiffa-backup", settingsBefore)

	codex := f.home(".codex", "config.toml")
	f.wantFile(codex, codexBefore+"\n"+wantCodexTable)
	f.wantFile(codex+".spiffa-backup", codexBefore)
	if info, err := os.Stat(codex); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("config.toml's mode: %v %v", info.Mode(), err)
	}
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantGone(f.home(".codex", "skills"))
	// .wslconfig only with --wslconfig
	f.wantFile(f.env.WSLConfig, wslconfigBefore)

	want := []string{
		"link " + f.home(".local", "bin", "spiffa"),
		"systemd-unit " + f.home(".config", "systemd", "user", "spiffa.service"),
		"systemd-unit " + f.home(".config", "systemd", "user", "spiffa-tunnel.service"),
		"agent-mcp " + f.home(".claude.json"),
		"skill-copy " + skills.Dir(f.env.Server.Home),
		"link " + f.home(".agents", "skills", "spiffa"),
		"link " + f.home(".claude", "skills", "spiffa"),
		"agent-hook " + settings,
		"agent-toml " + codex,
		"windows-task Spiffa WSL",
	}
	if got := f.recorded(); !slices.Equal(got, want) {
		t.Errorf("install.json records\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if out := f.out.String(); strings.Contains(out, "linger") {
		t.Errorf("a note on linger, which is on:\n%s", out)
	}
}

// Without a conhost that runs headless, the task starts WSL through a
// hidden PowerShell; with linger off, install says what that means.
func TestLogonTaskWithoutHeadlessConhost(t *testing.T) {
	f := newFixture(t)
	t.Setenv("SPIFFA_FAKE_NO_HEADLESS", "1")
	f.env.Linger = filepath.Join(f.root, "linger", "nobody")
	f.install(Options{Agents: "none"})
	want := "powershell.exe -WindowStyle Hidden -Command wsl.exe -d Ubuntu --exec /bin/true"
	if tasks := f.tasks(); tasks["Spiffa WSL"].Command != want {
		t.Errorf("the task runs %q, want %q", tasks["Spiffa WSL"].Command, want)
	}
	if out := f.out.String(); !strings.Contains(out, "loginctl enable-linger") {
		t.Errorf("no note on linger, which is off:\n%s", out)
	}
}

// When Windows refuses a task for the Windows user alone, install makes it
// with /SC ONLOGON, at any user's log on, and says so.
func TestLogonTaskForAnyUserWhenWindowsRefusesTheUsers(t *testing.T) {
	f := newFixture(t)
	t.Setenv("SPIFFA_FAKE_USER_TASK_DENIED", "1")
	f.install(Options{Agents: "none"})
	calls := taskCalls()
	create, query := calls[:len(calls)-1], calls[len(calls)-1]
	want := append(unitCalls(), create...)
	want = append(want, []string{"schtasks.exe", "/Create", "/SC", "ONLOGON", "/TN", "Spiffa WSL", "/TR", wantHeadless, "/F"}, query)
	f.wantCalls("install", want...)
	if tasks := f.tasks(); tasks["Spiffa WSL"] != (fakeTask{Command: wantHeadless}) || len(tasks) != 1 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}
	f.wantGone(fakeLinuxPath(f.root, fakeWindowsTemp+`\spiffa-wsl-task.xml`))
	if out := f.out.String(); !strings.Contains(out, "Access is denied") || !strings.Contains(out, "any user's log on") {
		t.Errorf("install does not say why the task is any user's:\n%s", out)
	}
}

// A Windows that refuses both tasks stops install at its last step: the
// rest is installed and recorded, and the error says what is missing.
func TestARefusedLogonTaskLeavesTheRestInstalled(t *testing.T) {
	f := newFixture(t)
	t.Setenv("SPIFFA_FAKE_USER_TASK_DENIED", "1")
	t.Setenv("SPIFFA_FAKE_ANY_USER_TASK_DENIED", "1")
	f.confined()
	err := Install(context.Background(), f.env, Options{})
	if err == nil || !strings.Contains(err.Error(), `the Windows task "Spiffa WSL"`) || !strings.Contains(err.Error(), "Access is denied") || !strings.Contains(err.Error(), "--no-windows") {
		t.Fatalf("install on a Windows that refuses the task: %v\n%s", err, f.out)
	}
	if tasks := f.tasks(); len(tasks) != 0 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}
	f.wantLink(f.home(".claude", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantFile(f.home(".claude", "settings.json"), settingsAfter)
	f.wantFile(f.home(".codex", "config.toml"), codexBefore+"\n"+wantCodexTable)
	if !isClaudeMCP(f.claudeServers()["spiffa"]) {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	if got := f.recorded(); len(got) != 9 || slices.Contains(got, "windows-task Spiffa WSL") {
		t.Errorf("install.json records\n%s", strings.Join(got, "\n"))
	}
	f.uninstall()
	f.wantFile(f.home(".claude", "settings.json"), settingsBefore)
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
}

// standard is the home of this user's Spiffa that nothing names.
func standard(t *testing.T) string {
	t.Helper()
	user, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return config.DefaultHome(user)
}

// ServerService finds the server's unit that install wrote, and the program
// it runs, only for the server that unit runs: its home's reviews on its
// port.
func TestServerService(t *testing.T) {
	f := newFixture(t)
	if s, ok := ServerService(f.env.Server); ok {
		t.Errorf("before install: %+v", s)
	}
	f.install(Options{NoWindows: true, Agents: "none"})
	want := svc.Service{Kind: svc.Systemd, Name: "spiffa.service", Program: f.home(".local", "bin", "spiffa"),
		File: f.home(".config", "systemd", "user", "spiffa.service"), Home: f.env.Server.Home, Standard: standard(t)}
	if s, ok := ServerService(f.env.Server); !ok || s != want {
		t.Errorf("after install: %+v %v, want %+v", s, ok, want)
	}
	linked := f.env.Server
	linked.Home = filepath.Join(f.root, "a link to it")
	testenv.Symlink(t, f.env.Server.Home, linked.Home)
	if s, ok := ServerService(linked); !ok || s.Ours(t.Context()) != nil {
		t.Errorf("ServerService of the home named through a link = %+v %v", s, ok)
	}
	// another SPIFFA_HOME's reviews, or another port, are not the unit's
	other := f.env.Server
	other.Home = filepath.Join(f.root, "other")
	f.write(filepath.Join(other.Home, "install.json"), f.read(filepath.Join(f.env.Server.Home, "install.json")), 0o600)
	if s, ok := ServerService(other); ok {
		t.Errorf("for another home: %+v", s)
	}
	port := f.env.Server
	port.Port = 7600
	if s, ok := ServerService(port); ok {
		t.Errorf("for another port: %+v", s)
	}
	f.uninstall()
	if s, ok := ServerService(f.env.Server); ok {
		t.Errorf("after uninstall: %+v", s)
	}
}

// The service of install.json as Spiffa 0.2.4 wrote it, which names no
// program, runs the link that install made.
func TestServerServiceFrom024Record(t *testing.T) {
	f := newFixture(t)
	f.confined()
	unitFile := f.home(".config", "systemd", "user", "spiffa.service")
	unit := "[Unit]\nDescription=Spiffa, the owner's review suite\n\n[Service]\nExecStart=" + f.home(".local", "bin", "spiffa") +
		" serve\nEnvironment=SPIFFA_HOME=" + f.env.Server.Home + "\nEnvironment=SPIFFA_PORT=9\nEnvironment=SPIFFA_TUNNEL_PORT=7532\n" +
		"Environment=SPIFFA_TUNNEL_METRICS=http://127.0.0.1:20242\nRestart=always\nRestartSec=2\nRestartPreventExitStatus=78\n\n" +
		"[Install]\nWantedBy=default.target\n"
	f.write(unitFile, unit, 0o644)
	record, err := json.MarshalIndent(map[string]any{"items": []map[string]string{
		{"kind": "link", "path": f.home(".local", "bin", "spiffa"), "content": f.repo + "/dist/spiffa-linux-amd64"},
		{"kind": "systemd-unit", "path": unitFile, "content": unit},
		{"kind": "systemd-unit", "path": f.home(".config", "systemd", "user", "spiffa-tunnel.service"), "content": "[Unit]\n"},
		{"kind": "claude-mcp", "path": f.home(".claude.json"), "content": "{}"},
	}}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.env.Server.Home, "install.json"), string(record)+"\n", 0o600)
	want := svc.Service{Kind: svc.Systemd, Name: "spiffa.service", Program: f.home(".local", "bin", "spiffa"), File: unitFile,
		Home: f.env.Server.Home, Standard: standard(t)}
	if s, ok := ServerService(f.env.Server); !ok || s != want {
		t.Errorf("ServerService = %+v %v, want %+v", s, ok, want)
	}
}

// A launchd agent's service is found by its property list, with the program
// its record names.
func TestServerServiceFromALaunchdAgent(t *testing.T) {
	f := newFixture(t)
	f.env.Server.Home = filepath.Join(f.root, "a & b")
	file := f.home("Library", "LaunchAgents", "com.timokorkalainen.spiffa.server.plist")
	plist := `<dict>
	<key>EnvironmentVariables</key>
	<dict>
		<key>SPIFFA_HOME</key>
		<string>` + strings.ReplaceAll(f.env.Server.Home, "&", "&amp;") + `</string>
		<key>SPIFFA_PORT</key>
		<string>9</string>
	</dict>
</dict>
`
	f.write(file, plist, 0o644)
	record, err := json.Marshal(map[string]any{"items": []map[string]string{{"kind": "launchd-agent", "path": file, "content": plist, "program": "/opt/spiffa"}}})
	if err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.env.Server.Home, "install.json"), string(record), 0o600)
	want := svc.Service{Kind: svc.Launchd, Name: "com.timokorkalainen.spiffa.server", Program: "/opt/spiffa", File: file,
		Home: f.env.Server.Home, Standard: standard(t)}
	if s, ok := ServerService(f.env.Server); !ok || s != want {
		t.Errorf("ServerService = %+v %v, want %+v", s, ok, want)
	}
	port := f.env.Server
	port.Port = 753
	if s, ok := ServerService(port); ok {
		t.Errorf("for another port: %+v", s)
	}
}

// Uninstall removes what install wrote and nothing else: an item the user
// changed since stays, and so do spiffa's data.
func TestUninstallRemovesOnlyWhatItWrote(t *testing.T) {
	f := newFixture(t)
	f.install(Options{})
	f.newCalls()
	f.write(filepath.Join(f.env.Server.Home, "spiffa.db"), "the reviews", 0o600)
	codex := f.home(".codex", "config.toml")
	edited := strings.Replace(wantCodexTable, "tool_timeout_sec = 120", "tool_timeout_sec = 600", 1)
	f.write(codex, codexBefore+"\n"+edited, 0o600)
	elsewhere := filepath.Join(f.root, "my-skill")
	claudeSkill := f.home(".claude", "skills", "spiffa")
	if err := os.Remove(claudeSkill); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, claudeSkill); err != nil {
		t.Fatal(err)
	}

	f.uninstall()
	f.wantGone(f.home(".local", "bin", "spiffa"))
	f.wantGone(f.home(".config", "systemd", "user", "spiffa.service"))
	f.wantGone(f.home(".config", "systemd", "user", "spiffa-tunnel.service"))
	f.wantGone(f.home(".agents", "skills", "spiffa"))
	f.wantGone(filepath.Join(f.env.Server.Home, "skills"))
	f.wantLink(claudeSkill, elsewhere)
	f.wantFile(f.home(".claude", "settings.json"), settingsBefore)
	f.wantFile(codex, codexBefore+"\n"+edited)
	if servers := f.claudeServers(); servers["spiffa"] != nil || servers["blender"] == nil {
		t.Errorf("Claude Code's MCP servers: %s", f.read(f.home(".claude.json")))
	}
	if tasks := f.tasks(); len(tasks) != 0 {
		t.Errorf("the scheduled tasks: %v", tasks)
	}
	f.wantCalls("uninstall",
		[]string{"schtasks.exe", "/Query", "/FO", "CSV", "/NH"},
		[]string{"schtasks.exe", "/Delete", "/TN", "Spiffa WSL", "/F"},
		[]string{"claude", "mcp", "remove", "--scope", "user", "spiffa"},
		[]string{"systemctl", "--user", "disable", "--now", "spiffa.service", "spiffa-tunnel.service"},
		[]string{"systemctl", "--user", "daemon-reload"},
	)
	f.wantFile(filepath.Join(f.env.Server.Home, "spiffa.db"), "the reviews")
	f.wantGone(filepath.Join(f.env.Server.Home, "install.json"))
	for _, kept := range []string{codex, claudeSkill} {
		if !strings.Contains(f.out.String(), kept) {
			t.Errorf("uninstall does not say it kept %s:\n%s", kept, f.out)
		}
	}
}

// A second install finds everything as it wrote it: it changes nothing and
// records the same.
func TestInstallTwiceIsIdempotent(t *testing.T) {
	f := newFixture(t)
	f.install(Options{WSLConfig: true})
	f.newCalls()
	before := f.snapshot()
	record := f.read(filepath.Join(f.env.Server.Home, "install.json"))

	f.install(Options{WSLConfig: true})
	if after := f.snapshot(); !reflect.DeepEqual(after, before) {
		for path, content := range after {
			if before[path] != content {
				t.Errorf("the second install changed %s:\n%s\nwas\n%s", path, content, before[path])
			}
		}
		for path := range before {
			if _, ok := after[path]; !ok {
				t.Errorf("the second install removed %s", path)
			}
		}
	}
	f.wantFile(filepath.Join(f.env.Server.Home, "install.json"), record)
	f.wantCalls("the second install", append(unitCalls(), taskCalls()...)...)
}

// snapshot is every file and link of the home and of Windows, but the lock
// of installs: each one's content or target.
func (f *fixture) snapshot() map[string]string {
	f.t.Helper()
	files := map[string]string{}
	for _, dir := range []string{f.env.Home, filepath.Dir(f.env.WSLConfig)} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case path == filepath.Join(f.env.Server.Home, "install.lock"):
				return nil
			case d.Type()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				files[path] = "-> " + target
				return err
			case d.Type().IsRegular():
				data, err := os.ReadFile(path)
				files[path] = string(data)
				return err
			}
			return nil
		})
		if err != nil {
			f.t.Fatal(err)
		}
	}
	return files
}

// --wslconfig adds WSL's keep-alive settings to their sections, after a
// backup, and keeps every other line; it never shuts WSL down. Uninstall
// takes out only those lines.
func TestWslconfigKeepsOtherLinesAndBacksUp(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true, Agents: "none", WSLConfig: true})
	want := `# WSL2 global config
[wsl2]
memory=48GB
swap=16GB
# Keep some CPUs free for Windows.
processors=12
vmIdleTimeout=-1
# Reclaim page cache back to Windows.
[experimental]
autoMemoryReclaim=gradual
sparseVhd=false

[general]
instanceIdleTimeout=-1
`
	f.wantFile(f.env.WSLConfig, want)
	f.wantFile(f.env.WSLConfig+".spiffa-backup", wslconfigBefore)
	f.wantCalls("install --no-windows --agents none --wslconfig", unitCalls()...)
	if !strings.Contains(f.out.String(), "next WSL restart") {
		t.Errorf("install does not say when .wslconfig applies:\n%s", f.out)
	}

	f.uninstall()
	f.wantFile(f.env.WSLConfig, wslconfigBefore)
	f.wantFile(f.env.WSLConfig+".spiffa-backup", wslconfigBefore)

	// the backup is made once, of the file as it was before spiffa
	f.write(f.env.WSLConfig, "[wsl2]\nmemory=8GB\n", 0o777)
	f.install(Options{NoWindows: true, Agents: "none", WSLConfig: true})
	f.wantFile(f.env.WSLConfig, "[wsl2]\nmemory=8GB\nvmIdleTimeout=-1\n\n[general]\ninstanceIdleTimeout=-1\n")
	f.wantFile(f.env.WSLConfig+".spiffa-backup", wslconfigBefore)
}

// An install from another checkout points spiffa's binary link there instead,
// records it so and restarts the server on the new binary; the skill links
// stay on the home's copy; a link spiffa did not make is never replaced.
func TestInstallFromAnotherCheckoutRepoints(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	f.newCalls()
	main := f.checkout("main")
	f.from(main)
	f.install(Options{NoWindows: true})

	binary := f.home(".local", "bin", "spiffa")
	f.wantLink(binary, filepath.Join(main, "dist", "spiffa-linux-amd64"))
	f.wantLink(f.home(".claude", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantLink(f.home(".agents", "skills", "spiffa"), skills.Dir(f.env.Server.Home))
	f.wantCalls("the install from main", append(unitCalls(), []string{"systemctl", "--user", "restart", "spiffa.service"})...)
	if record := f.read(filepath.Join(f.env.Server.Home, "install.json")); strings.Contains(record, filepath.Join(f.root, "tools")) {
		t.Errorf("install.json still records the first checkout:\n%s", record)
	}

	// someone else's link stays, and install says why it stops
	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/usr/bin/true", binary); err != nil {
		t.Fatal(err)
	}
	f.confined()
	if err := Install(context.Background(), f.env, Options{NoWindows: true}); err == nil || !strings.Contains(err.Error(), binary) {
		t.Errorf("install over someone else's link: %v", err)
	}
	f.wantLink(binary, "/usr/bin/true")

	if err := os.Remove(binary); err != nil {
		t.Fatal(err)
	}
	f.uninstall()
	f.wantGone(f.home(".claude", "skills", "spiffa"))
	f.wantGone(f.home(".agents", "skills", "spiffa"))
}

// The skill links name the skill's copy in the server's home, which install
// writes from the binary: an install over an older one, whose links name a
// checkout's skill/, points them there and brings an older copy up to date.
// --agents none writes no copy.
func TestInstallLinksTheSkillsCopyInTheHome(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true, Agents: "none"})
	f.wantGone(filepath.Join(f.env.Server.Home, "skills"))

	f.install(Options{NoWindows: true})
	copied := skills.Dir(f.env.Server.Home)
	older := filepath.Join(f.repo, "skill")
	links := []string{f.home(".claude", "skills", "spiffa"), f.home(".agents", "skills", "spiffa")}
	for _, link := range links {
		f.recordLinkAs(link, older)
	}
	f.write(filepath.Join(copied, "SKILL.md"), "an older skill", 0o644)
	f.write(filepath.Join(copied, "references", "old.md"), "an older reference", 0o644)
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantSkill()
	for _, link := range links {
		f.wantLink(link, copied)
		if said := "Pointed " + link + " at " + copied + " instead of " + older; !strings.Contains(f.out.String(), said) {
			t.Errorf("install does not say %q:\n%s", said, f.out)
		}
	}

	f.uninstall()
	for _, link := range links {
		f.wantGone(link)
	}
}

// An install over an older install rewrites the Codex table the older one
// wrote, where it is, while it is as that one wrote it, and records the new
// table; uninstall then takes the new one out. A table the user changed
// since stays, and install says why.
func TestInstallRewritesItsOlderCodexTable(t *testing.T) {
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	codex := f.home(".codex", "config.toml")
	after := "\n[mcp_servers.blender2]\ncommand = \"uvx\"\n"
	f.write(codex, codexBefore+"\n"+olderCodexTable+after, 0o600)
	f.recordAs(kindAgentTOML, olderCodexTable)
	f.out.Reset()

	f.install(Options{NoWindows: true})
	f.wantFile(codex, codexBefore+"\n"+wantCodexTable+after)
	f.wantFile(codex+".spiffa-backup", codexBefore)
	if got := f.recordedContent(kindAgentTOML); got != wantCodexTable {
		t.Errorf("install.json records the table\n%s\nwant\n%s", got, wantCodexTable)
	}
	if !strings.Contains(f.out.String(), "Rewrote spiffa's MCP server in "+codex) {
		t.Errorf("install does not say it rewrote the table:\n%s", f.out)
	}
	f.uninstall()
	f.wantFile(codex, codexBefore+after)

	// a table the user changed since the older install stays
	f = newFixture(t)
	f.onPath()
	f.install(Options{NoWindows: true})
	codex = f.home(".codex", "config.toml")
	edited := strings.Replace(olderCodexTable, "tool_timeout_sec = 120", "tool_timeout_sec = 600", 1)
	f.write(codex, codexBefore+"\n"+edited, 0o600)
	f.recordAs(kindAgentTOML, olderCodexTable)
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantFile(codex, codexBefore+"\n"+edited)
	if got := f.recordedContent(kindAgentTOML); got != olderCodexTable {
		t.Errorf("install.json records the table\n%s\nwant the older one\n%s", got, olderCodexTable)
	}
	f.wantLine("Codex: connected by an entry you changed (MCP server, skill). spiffa connect codex --print shows Spiffa's.")
	if strings.Contains(f.out.String(), "Not connected") {
		t.Errorf("install's last line names a client that is connected:\n%s", f.out)
	}
}

// An install over an older install whose SessionStart hook ran another
// command gives the hook the older install wrote, while it is as written,
// the new command where it is, rather than adding a second entry, and
// records the new entry; uninstall then takes the new one out. An entry the
// user changed since stays, and install says why.
func TestInstallRewritesItsOlderSessionStartHook(t *testing.T) {
	const olderCommand = `"command": "env SPIFFA_PORT=9 spiffa inbox --hook"`
	olderEntry := `{"matcher":"startup|resume|compact","hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --hook"}]}`
	const command = `"command": "env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"`
	older := strings.Replace(settingsAfter, command, olderCommand, 1)
	f := newFixture(t)
	f.install(Options{NoWindows: true})
	settings := f.home(".claude", "settings.json")
	f.write(settings, older, 0o644)
	f.recordAs(kindAgentHook, olderEntry)
	f.out.Reset()

	f.install(Options{NoWindows: true})
	f.wantFile(settings, settingsAfter)
	f.wantFile(settings+".spiffa-backup", settingsBefore)
	if got, want := f.recordedContent(kindAgentHook), `{"matcher":"startup|resume|compact","hooks":[{"type":"command","command":"env SPIFFA_PORT=9 spiffa inbox --brief --hook --as claude-code"}]}`; got != want {
		t.Errorf("install.json records the hook %s, want %s", got, want)
	}
	if !strings.Contains(f.out.String(), "Rewrote spiffa's SessionStart hook in "+settings) {
		t.Errorf("install does not say it rewrote the hook:\n%s", f.out)
	}
	f.uninstall()
	f.wantFile(settings, settingsBefore)

	// an entry the user changed since the older install stays
	f = newFixture(t)
	f.install(Options{NoWindows: true})
	settings = f.home(".claude", "settings.json")
	edited := strings.Replace(settingsAfter, command, olderCommand+`,
            "timeout": 30`, 1)
	f.write(settings, edited, 0o644)
	f.recordAs(kindAgentHook, olderEntry)
	f.out.Reset()
	f.install(Options{NoWindows: true})
	f.wantFile(settings, edited)
	if got := f.recordedContent(kindAgentHook); got != olderEntry {
		t.Errorf("install.json records the hook %s, want the older one %s", got, olderEntry)
	}
	if note := "Left " + settings + " as it is: spiffa's SessionStart hook was changed since spiffa wrote it, and stays so"; !strings.Contains(f.out.String(), note) {
		t.Errorf("install does not say %q:\n%s", note, f.out)
	}
	f.uninstall()
	f.wantFile(settings, edited)
}

// An entry named spiffa that the user wrote stays, whether it leads to
// Spiffa or to another server, in Claude Code and in Codex, and install says
// so in their lines and its last.
func TestInstallLeavesOthersEntries(t *testing.T) {
	f := newFixture(t)
	mine := `{"mcpServers":{"spiffa":{"type":"http","url":"http://127.0.0.1:9/mcp","timeout":60000}}}`
	f.write(f.home(".claude.json"), mine, 0o600)
	f.install(Options{NoWindows: true})
	f.wantCalls("install over an entry of the user's", unitCalls()...)
	f.wantFile(f.home(".claude.json"), mine)
	f.wantLine("Claude Code: not connected: its MCP server spiffa in ~/.claude.json sends no token. Remove it and run spiffa connect claude-code again for Spiffa's own. Skill linked.")
	f.said("lists what was written. Not connected, for what their lines say: Claude Code.\n")
	f.uninstall()
	f.wantFile(f.home(".claude.json"), mine)

	f = newFixture(t)
	others := `{"mcpServers":{"spiffa":{"type":"http","url":"http://127.0.0.1:9999/mcp"}}}`
	f.write(f.home(".claude.json"), others, 0o600)
	codex := codexBefore + "\n[mcp_servers.spiffa]\nurl = \"http://127.0.0.1:9999/mcp\"\n"
	f.write(f.home(".codex", "config.toml"), codex, 0o600)
	f.install(Options{NoWindows: true})
	f.wantCalls("install over others' entries",
		[]string{"systemctl", "--user", "show-environment"},
		[]string{"systemctl", "--user", "daemon-reload"},
		[]string{"systemctl", "--user", "enable", "--now", "spiffa.service", "spiffa-tunnel.service"},
	)
	f.wantFile(f.home(".claude.json"), others)
	f.wantFile(f.home(".codex", "config.toml"), codex)
	for _, item := range f.recorded() {
		if strings.HasPrefix(item, kindAgentMCP) || strings.HasPrefix(item, kindAgentTOML) {
			t.Errorf("install.json records %s, which is someone else's", item)
		}
	}
	for _, note := range []string{"its MCP server spiffa in ~/.claude.json calls http://127.0.0.1:9999, and this", "its [mcp_servers.spiffa] in ~/.codex/config.toml calls http://127.0.0.1:9999, and this",
		"Not connected, for what their lines say: Claude Code, Codex.\n"} {
		if !strings.Contains(f.out.String(), note) {
			t.Errorf("install does not say %q:\n%s", note, f.out)
		}
	}
}

// A machine without Claude Code and Codex is installed all the same: install
// says what it looked for, and leaves no trace of a client.
func TestInstallWithoutClaude(t *testing.T) {
	f := newFixture(t)
	f.confined()
	f.without([]string{"claude"}, ".claude", ".claude.json", ".codex")
	f.install(Options{})
	f.wantLine("Claude Code: skipped: not found (no claude command, no ~/.claude).")
	f.wantLine("Codex: skipped: not found (no codex command, no ~/.codex).")
	f.wantCalls("install", append(unitCalls(), taskCalls()...)...)
	for _, path := range []string{".claude", ".claude.json", ".codex", ".agents"} {
		f.wantGone(f.home(path))
	}
	f.wantGone(filepath.Join(f.env.Server.Home, "skills"))
	if got := f.recorded(); len(got) != 4 {
		t.Errorf("install.json records\n%s", strings.Join(got, "\n"))
	}
}

// Install connects every client it finds, or the ones --agents names, which
// it checks before it writes anything.
func TestInstallConnectsWhatItFinds(t *testing.T) {
	found := func(t *testing.T) *fixture {
		f := newFixture(t)
		f.without(nil, ".codex")
		f.client("gemini")
		if err := os.Mkdir(f.home(".cursor"), 0o755); err != nil {
			t.Fatal(err)
		}
		return f
	}

	for _, auto := range []string{"", "auto"} {
		f := found(t)
		f.install(Options{NoWindows: true, Agents: auto})
		if got, want := f.connected(), []string{"claude-code", "gemini-cli"}; !slices.Equal(got, want) {
			t.Errorf("install --agents %q connects %q, want %q", auto, got, want)
		}
		f.wantLine("Gemini CLI: connected (MCP server, skill).")
		f.wantLine("Cursor: found (~/.cursor exists); add Spiffa to ~/.cursor/mcp.json yourself: spiffa connect cursor --print. Skill linked.")
		f.wantLine("Codex: skipped: not found (no codex command, no ~/.codex).")
	}

	f := found(t)
	f.install(Options{NoWindows: true, Agents: "none"})
	f.wantCalls("install --agents none", unitCalls()...)
	if got := f.recorded(); len(got) != 3 {
		t.Errorf("install --agents none records\n%s", strings.Join(got, "\n"))
	}

	f = found(t)
	f.install(Options{NoWindows: true, Agents: "copilot, gemini-cli,"})
	f.wantLine("VS Code / GitHub Copilot: not found (no copilot or code command, no ~/.copilot); add Spiffa to ~/.copilot/mcp-config.json yourself: spiffa connect copilot --print.")
	if got, want := f.connected(), []string{"gemini-cli"}; !slices.Equal(got, want) {
		t.Errorf("install --agents copilot,gemini-cli connects %q, want %q", got, want)
	}
	f.said("lists what was written. Not connected, for what their lines say: VS Code / GitHub Copilot.\n")
	if strings.Contains(f.out.String(), "Claude Code:") {
		t.Errorf("install --agents copilot,gemini-cli speaks of Claude Code:\n%s", f.out)
	}

	f = found(t)
	before := f.snapshot()
	f.confined()
	if err := Install(context.Background(), f.env, Options{Agents: "codex,nope"}); err == nil || err.Error() != "--agents: unknown client nope (spiffa connect --list)" {
		t.Errorf("install --agents codex,nope: %v", err)
	}
	if after := f.snapshot(); !reflect.DeepEqual(after, before) {
		t.Error("install --agents with an unknown client wrote before it refused")
	}
}
