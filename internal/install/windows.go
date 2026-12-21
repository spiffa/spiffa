package install

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

// taskName is the Windows task that starts WSL at log on.
const taskName = "Spiffa WSL"

// headlessProbe is the word the conhost probe has WSL echo.
const headlessProbe = "spiffa-headless-probe"

// probeTimeout bounds the conhost probe.
const probeTimeout = 20 * time.Second

// windowsHost is Windows as install reaches it: the one it runs on, or the
// one beside WSL.
type windowsHost interface {
	system32() string
	// userVar is an environment variable of the Windows user's.
	userVar(name string) (string, error)
	// tempDir is the Windows user's temp folder, as this program reaches it
	// and as Windows names it.
	tempDir() (here, windows string, err error)
}

// windows is this install's Windows.
func (in *installer) windows() windowsHost {
	if in.env.OS == "windows" {
		return nativeHost{in}
	}
	return wslHost{in}
}

// nativeHost is the Windows this program runs on.
type nativeHost struct{ in *installer }

func (h nativeHost) system32() string { return h.in.env.System32 }

func (nativeHost) userVar(name string) (string, error) {
	if value := os.Getenv(name); value != "" {
		return value, nil
	}
	return "", fmt.Errorf("Windows has no variable %s", name)
}

func (nativeHost) tempDir() (here, windows string, err error) {
	return os.TempDir(), os.TempDir(), nil
}

// wslHost is the Windows beside WSL, asked through its cmd.exe and wslpath.
type wslHost struct{ in *installer }

func (h wslHost) system32() string { return h.in.env.System32 }

// userVar is what cmd.exe echoes for the variable. One that Windows does not
// have it echoes as it is asked.
func (h wslHost) userVar(name string) (string, error) {
	ctx, cancel := context.WithTimeout(h.in.ctx, commandTimeout)
	defer cancel()
	text := "%" + name + "%"
	cmd := exec.CommandContext(ctx, filepath.Join(h.system32(), "cmd.exe"), "/c", "echo "+text)
	cmd.Dir = filepath.Dir(filepath.Dir(h.system32())) // in a WSL folder cmd.exe warns that it cannot start there
	out, err := cmd.Output()
	value := strings.TrimSpace(string(out))
	if err != nil || value == "" || strings.Contains(value, "%") {
		return "", fmt.Errorf("cmd.exe says %q for %s (%v)", value, text, err)
	}
	return value, nil
}

func (h wslHost) tempDir() (here, windows string, err error) {
	if windows, err = h.userVar("TEMP"); err != nil {
		return "", "", err
	}
	dir, err := h.in.run("wslpath", "-u", windows)
	return strings.TrimSpace(dir), windows, err
}

// schtasks is Windows' program of scheduled tasks.
func (in *installer) schtasks() string {
	return filepath.Join(in.windows().system32(), "schtasks.exe")
}

// task is a Windows task that install makes: it runs program with args when
// the Windows user logs on.
type task struct {
	name, description string
	program, args     string
	// file is the name of its definition, which schtasks.exe reads from the
	// Windows user's temp folder; it is removed once the task is made.
	file string
	// leaveOut is the flag of install that leaves the task out.
	leaveOut string
	// service is the program of Spiffa's that the task starts, as install.json
	// records a service's; "" for the task that starts WSL.
	service string
}

// command is the task's command line, its program in quotes when its path
// has a space.
func (t task) command() string {
	program := t.program
	if strings.Contains(program, " ") {
		program = `"` + program + `"`
	}
	return program + " " + t.args
}

// wslTask has Windows start this distribution, without a window, when the
// user logs on, so that systemd starts spiffa's units after a reboot.
func (in *installer) wslTask() error {
	program, args := in.bootCommand()
	t := task{name: taskName, program: program, args: args, file: "spiffa-wsl-task.xml",
		description: "Starts WSL at log on, so that systemd starts Spiffa.", leaveOut: "--no-windows"}
	if runs, anothers := in.anothersTask(t); anothers {
		in.say("The Windows task %q is another Spiffa's here, and starts that one's WSL (%s): it stays, and nothing starts this one's at log on.", t.name, runs)
		return nil
	}
	if err := in.makeTask(t); err != nil {
		return fmt.Errorf("everything else is installed, but not %w", err)
	}
	in.say("The Windows task %q starts WSL at log on: %s", t.name, t.command())
	return nil
}

// makeTask makes t, in place of one of its name. The task is the Windows
// user's own: made from XML whose log-on trigger and principal are that
// user, which needs no administrator. When Windows refuses that, it is made
// with /SC ONLOGON, at any user's log on, which may need one. Either way it
// is recorded at once, as what fails after that leaves it there, and then
// checked to be there.
func (in *installer) makeTask(t task) error {
	if err := in.userTask(t); err != nil {
		in.say("Windows did not make the task %q for this Windows user alone (%v); making it at any user's log on instead.", t.name, err)
		if _, err := in.run(in.schtasks(), "/Create", "/SC", "ONLOGON", "/TN", t.name, "/TR", t.command(), "/F"); err != nil {
			return fmt.Errorf("the Windows task %q, which runs %s at log on: %w (install again in a terminal run as administrator, or leave the task out with %s)", t.name, t.command(), err, t.leaveOut)
		}
	}
	if err := in.keep(Item{Kind: kindTask, Path: t.name, Content: t.command(), Program: t.service}); err != nil {
		return err
	}
	there, err := in.taskExists(t.name)
	if err == nil && !there {
		err = errors.New("Windows made it, and does not list it")
	}
	if err != nil {
		return fmt.Errorf("the Windows task %q: %w", t.name, err)
	}
	return nil
}

// userTask makes the task from XML for the Windows user, written to that
// user's temp folder.
func (in *installer) userTask(t task) error {
	sid, err := in.userSID()
	if err != nil {
		return err
	}
	here, windows, err := in.windows().tempDir()
	if err != nil {
		return err
	}
	def, err := taskXML(sid, t)
	if err != nil {
		return err
	}
	path := filepath.Join(here, t.file)
	if err := os.WriteFile(path, def, 0o600); err != nil {
		return err
	}
	defer os.Remove(path)
	_, err = in.run(in.schtasks(), "/Create", "/TN", t.name, "/XML", strings.TrimRight(windows, `\`)+`\`+t.file, "/F")
	return err
}

// sidForm is the form of a user's security identifier.
var sidForm = regexp.MustCompile(`^S-1(-[0-9]+)+$`)

// userSID is the Windows user's security identifier, which names the user's
// account whatever letters its name has and wherever it is kept, in a domain
// or online; the name reaches WSL in a code page that may lack them.
func (in *installer) userSID() (string, error) {
	out, err := in.run(filepath.Join(in.windows().system32(), "whoami.exe"), "/user", "/fo", "csv", "/nh")
	if err != nil {
		return "", err
	}
	fields, err := csv.NewReader(strings.NewReader(out)).Read()
	if err != nil || len(fields) != 2 || !sidForm.MatchString(fields[1]) {
		return "", fmt.Errorf("whoami.exe says %q, want the user's name and SID", strings.TrimSpace(out))
	}
	return fields[1], nil
}

// taskExists tells whether Windows has the task name, by the list of every
// task: the list names them in any language, while the answer to a query of
// one that is not there is words of the Windows' own.
func (in *installer) taskExists(name string) (bool, error) {
	out, err := in.run(in.schtasks(), "/Query", "/FO", "CSV", "/NH")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(out) {
		// a line that is no CSV names no task
		if fields, err := csv.NewReader(strings.NewReader(line)).Read(); err == nil && strings.EqualFold(fields[0], `\`+name) {
			return true, nil
		}
	}
	return false, nil
}

// taskElement is an element of a task's XML with text in it.
var taskElement = regexp.MustCompile(`<(Command|Arguments)>([^<]*)</`)

// taskRuns is the command line of the Windows task name, "" where Windows
// does not tell it, as of one that is not there.
func (in *installer) taskRuns(name string) string {
	out, err := in.run(in.schtasks(), "/Query", "/TN", name, "/XML")
	if err != nil {
		return ""
	}
	// Windows writes it in UTF-16 or in the console's own code page
	var parts []string
	for _, element := range taskElement.FindAllStringSubmatch(strings.ReplaceAll(out, "\x00", ""), -1) {
		parts = append(parts, html.UnescapeString(element[2]))
	}
	return strings.Join(parts, " ")
}

// sameCommand tells whether two command lines of a Windows task are one:
// without regard to quotes, to case, and to letters outside ASCII, which
// reach this in a code page that may lack them.
func sameCommand(a, b string) bool {
	plain := func(line string) string {
		return strings.Map(func(r rune) rune {
			if r == '"' || r == ' ' || r == '?' || r > 0x7e {
				return -1
			}
			return r
		}, strings.ToLower(line))
	}
	return plain(a) == plain(b)
}

// anothersTask tells whether Windows has a task of t's name that neither
// this install is to make nor an earlier one of this home made, as another
// distribution's Spiffa did, and what it runs.
func (in *installer) anothersTask(t task) (runs string, anothers bool) {
	if runs = in.taskRuns(t.name); runs == "" || sameCommand(runs, t.command()) {
		return runs, false
	}
	earlier, ours := in.earlier(Item{Kind: kindTask, Path: t.name})
	return runs, !ours || !sameCommand(runs, earlier.Content) && !sameCommand(runs, earlier.Pending)
}

// taskDefinition is the part of Task Scheduler's task XML that spiffa writes:
// a log-on trigger and a principal of one user, and the program it runs.
type taskDefinition struct {
	XMLName     xml.Name `xml:"http://schemas.microsoft.com/windows/2004/02/mit/task Task"`
	Version     string   `xml:"version,attr"`
	Description string   `xml:"RegistrationInfo>Description"`
	Trigger     struct {
		Enabled bool
		UserID  string `xml:"UserId"`
	} `xml:"Triggers>LogonTrigger"`
	Principal struct {
		ID        string `xml:"id,attr"`
		UserID    string `xml:"UserId"`
		LogonType string
		RunLevel  string
	} `xml:"Principals>Principal"`
	Settings struct {
		MultipleInstancesPolicy    string
		DisallowStartIfOnBatteries bool
		StopIfGoingOnBatteries     bool
		Enabled                    bool
		ExecutionTimeLimit         string
		Priority                   int
	}
	Actions struct {
		Context string `xml:"Context,attr"`
		Exec    struct {
			Command   string
			Arguments string
		}
	}
}

// taskXML is the task's definition as Task Scheduler exports one: UTF-16
// with its byte order mark. It runs t's program with its args, without an
// administrator's rights, when user logs on, on batteries too.
func taskXML(user string, t task) ([]byte, error) {
	var def taskDefinition
	def.Version = "1.2"
	def.Description = t.description
	def.Trigger.Enabled = true
	def.Trigger.UserID = user
	def.Principal.ID = "Author"
	def.Principal.UserID = user
	def.Principal.LogonType = "InteractiveToken"
	def.Principal.RunLevel = "LeastPrivilege"
	def.Settings.MultipleInstancesPolicy = "IgnoreNew"
	def.Settings.Enabled = true
	// no limit, where a task's own is 3 days; and the priority of a program
	// the user starts, which what the task starts gets too, where a task's
	// own is below every other's
	def.Settings.ExecutionTimeLimit = "PT0S"
	def.Settings.Priority = 5
	def.Actions.Context = "Author"
	def.Actions.Exec.Command = t.program
	def.Actions.Exec.Arguments = t.args
	body, err := xml.MarshalIndent(def, "", "  ")
	if err != nil {
		return nil, err
	}
	text := `<?xml version="1.0" encoding="UTF-16"?>` + "\r\n" + strings.ReplaceAll(string(body), "\n", "\r\n") + "\r\n"
	data := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(text)) {
		data = binary.LittleEndian.AppendUint16(data, u)
	}
	return data, nil
}

// bootCommand is the task's program and its arguments: wsl.exe starting the
// distribution and running /bin/true, through conhost.exe --headless when
// this Windows runs programs so, else through a hidden PowerShell.
func (in *installer) bootCommand() (program, args string) {
	boot := "wsl.exe -d " + in.env.Distro + " --exec /bin/true"
	if in.headless() {
		return "conhost.exe", "--headless " + boot
	}
	return "powershell.exe", "-WindowStyle Hidden -Command " + boot
}

// headless tells whether conhost.exe --headless runs a program on this
// Windows, by having it run wsl.exe echoing a word: when it does, the word
// comes out on its output. conhost --headless ends its program when its
// input ends, so the probe keeps its input open until conhost is done.
func (in *installer) headless() bool {
	ctx, cancel := context.WithTimeout(in.ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(in.env.System32, "conhost.exe"),
		"--headless", "wsl.exe", "-d", in.env.Distro, "--exec", "/bin/echo", headlessProbe)
	if _, err := cmd.StdinPipe(); err != nil { // closed once conhost ends
		return false
	}
	out, err := cmd.Output()
	return err == nil && bytes.Contains(out, []byte(headlessProbe))
}

// removeTask deletes the task, by its name, unless it runs something else
// than spiffa made it for, as another Spiffa's that took the name. Only a list of Windows' tasks
// without it means it is gone; a Windows that does not give the list, as
// when "Access is denied", keeps it recorded.
func (in *installer) removeTask(it Item) error {
	there, err := in.taskExists(it.Path)
	if err != nil {
		return fmt.Errorf("the Windows task %q stays installed and recorded, as Windows did not tell whether it is there: %w", it.Path, err)
	}
	if !there {
		in.say("The Windows task %q is gone already.", it.Path)
		return nil
	}
	if runs := in.taskRuns(it.Path); it.Content != "" && runs != "" && !sameCommand(runs, it.Content) && !sameCommand(runs, it.Pending) {
		in.say("Kept the Windows task %q: it runs something else than spiffa made it for (%s).", it.Path, runs)
		return nil
	}
	if _, err := in.run(in.schtasks(), "/Delete", "/TN", it.Path, "/F"); err != nil {
		return err
	}
	in.say("Deleted the Windows task %q.", it.Path)
	if it.Path == nativeTaskName {
		in.say("The server it started runs until you log off; spiffa stop stops it now.")
	}
	return nil
}
