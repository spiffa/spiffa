package install

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// nativeTaskName is the task that starts the server where Spiffa runs on
// Windows itself.
const nativeTaskName = "Spiffa"

// logonTask runs the server on Windows itself: a task of this Windows
// user's that runs spiffa start at log on, and once now. The task carries no
// settings: the server has those of the user's own variables and of
// spiffa.env.
type logonTask struct{ in *installer }

func (logonTask) name() string { return "Windows' Task Scheduler" }

func (m logonTask) check([]job) error {
	if _, err := os.Stat(filepath.Join(m.in.env.System32, "schtasks.exe")); err != nil {
		return fmt.Errorf("no Task Scheduler to start Spiffa at log on (%w): give --no-service", err)
	}
	return nil
}

func (m logonTask) install(jobs []job) error {
	in := m.in
	for _, j := range jobs {
		if err := in.keepProcess(j); err != nil {
			return err
		}
	}
	missing, err := in.missingSettings()
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		in.say("The Windows task that starts Spiffa at log on is left out: it would run without these settings, which only this window has. Run")
		for _, s := range missing {
			in.say("  setx %s %s", s.name, windowsQuote(s.value))
		}
		in.say("and install again from a new window. Until then Spiffa starts when a command needs it.")
		return nil
	}
	program, err := in.program()
	if err != nil {
		return err
	}
	t := task{name: nativeTaskName, program: program, args: "start", file: "spiffa-task.xml",
		description: "Starts Spiffa's server at log on.", leaveOut: "--no-service", service: program}
	if runs, anothers := in.anothersTask(t); anothers && !startsSpiffa(runs) {
		in.say("The Windows task %q is another program's here (%s): it stays. Start Spiffa with spiffa start.", t.name, runs)
		return nil
	}
	if err := in.makeTask(t); err != nil {
		return err
	}
	if _, err := in.run(in.schtasks(), "/Run", "/TN", t.name); err != nil {
		return err
	}
	in.say("The Windows task %q starts Spiffa, now and at every log on: %s", t.name, t.command())
	return nil
}

// startsSpiffa tells whether a task runs a spiffa's start: whichever copy of
// it, it starts the Spiffa of this Windows user's own variables, as the one
// that install is to make does.
func startsSpiffa(command string) bool {
	program, ok := strings.CutSuffix(strings.TrimSpace(command), " start")
	program = strings.Trim(program, `" `)
	return ok && strings.HasPrefix(strings.ToLower(program[strings.LastIndexAny(program, `\/`)+1:]), "spiffa")
}

// windowsQuote is s in quotes, as a Windows program reads its arguments: a
// quote in it after a backslash, and the backslashes before a quote, the
// closing one too, doubled.
func windowsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for i := range len(s) {
		switch s[i] {
		case '\\':
			backslashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, backslashes+1))
			backslashes = 0
		default:
			backslashes = 0
		}
		b.WriteByte(s[i])
	}
	b.WriteString(strings.Repeat(`\`, backslashes))
	b.WriteByte('"')
	return b.String()
}

// missingSettings are the settings install runs with that this Windows
// user's own variables do not hold with the same value, so that a program
// Windows starts, such as the task's, would run without them.
func (in *installer) missingSettings() (missing []envVar, err error) {
	for _, s := range in.env.Settings {
		name, value, _ := strings.Cut(s, "=")
		if _, ok := in.remote.set[name]; ok {
			continue // in spiffa.env, where every server reads it
		}
		kept, _, _, err := in.env.userEnv.get(name)
		if err != nil {
			return nil, fmt.Errorf("reading this Windows user's variable %s: %w", name, err)
		}
		if kept != value {
			missing = append(missing, envVar{name, value})
		}
	}
	return missing, nil
}

// settingsOf are environ's variables that set up the server: each SPIFFA_
// variable that is not empty, but for the one that names an agent to a
// command.
func settingsOf(environ []string) []string {
	var settings []string
	for _, v := range environ {
		name, value, _ := strings.Cut(v, "=")
		if strings.HasPrefix(name, "SPIFFA_") && name != "SPIFFA_AGENT" && value != "" {
			settings = append(settings, v)
		}
	}
	slices.Sort(settings)
	return settings
}

// userEnv is this Windows user's own environment variables, which every
// program Windows starts gets: HKCU\Environment in the registry.
type userEnv interface {
	// get is the variable's value, whether Windows puts in the variables it
	// names, as in %USERPROFILE%\bin, and whether it is there.
	get(name string) (value string, expand, there bool, err error)
	set(name, value string, expand bool) error
	remove(name string) error
	// broadcast tells the running programs, such as the taskbar that starts
	// new windows, that a variable changed.
	broadcast()
}

// userPathKey is the user's own part of the PATH, as install.json names it.
const userPathKey = `HKCU\Environment\Path`

// userPath puts this program's folder on this Windows user's PATH, after
// what is there, and records it; a folder install put there before, of a
// program elsewhere, it replaces. A folder that is on it already stays.
func (in *installer) userPath() error {
	folder := windowsDir(in.env.Server.Layout.Exe)
	item := Item{Kind: kindUserPath, Path: userPathKey, Content: folder}
	list, expand, there, err := in.env.userEnv.get("Path")
	if err != nil {
		return fmt.Errorf("reading this Windows user's PATH: %w", err)
	}
	item.Created = !there
	entries := strings.Split(list, ";")
	at := func(folder string) int {
		return slices.IndexFunc(entries, func(entry string) bool { return sameFolder(entry, folder) })
	}
	earlier, ours := in.earlier(item)
	switch {
	case at(folder) >= 0 && (!ours || sameFolder(earlier.Content, folder)):
		return in.keepFound(item, folder+" on your PATH")
	case at(folder) >= 0:
		// you put this program's there yourself: install's goes
		if err := in.removeUserPath(earlier); err != nil {
			return err
		}
		return in.forget(earlier)
	case ours && at(earlier.Content) >= 0:
		entries[at(earlier.Content)] = folder
	case list == "":
		entries = []string{folder}
	case entries[len(entries)-1] == "":
		// a last semicolon stays the last
		entries = slices.Insert(entries, len(entries)-1, folder)
	default:
		entries = append(entries, folder)
	}
	if err := in.env.userEnv.set("Path", strings.Join(entries, ";"), expand); err != nil {
		return fmt.Errorf("adding %s to this Windows user's PATH: %w", folder, err)
	}
	in.env.userEnv.broadcast()
	in.say("Added %s to your PATH: a new window finds spiffa.", folder)
	return in.keep(item)
}

// removeUserPath takes the folder install added out of this Windows user's
// PATH, and leaves every other entry as it is; a PATH that install made and
// that has nothing else goes.
func (in *installer) removeUserPath(it Item) error {
	list, expand, there, err := in.env.userEnv.get("Path")
	if err != nil {
		return fmt.Errorf("reading this Windows user's PATH: %w", err)
	}
	entries := strings.Split(list, ";")
	left := slices.DeleteFunc(slices.Clone(entries), func(entry string) bool { return sameFolder(entry, it.Content) })
	if !there || len(left) == len(entries) {
		in.say("%s is not on your PATH any more.", it.Content)
		return nil
	}
	if len(left) == 0 && it.Created {
		err = in.env.userEnv.remove("Path")
	} else {
		err = in.env.userEnv.set("Path", strings.Join(left, ";"), expand)
	}
	if err != nil {
		return fmt.Errorf("taking %s out of this Windows user's PATH: %w", it.Content, err)
	}
	in.env.userEnv.broadcast()
	in.say("Took %s out of your PATH.", it.Content)
	return nil
}

// sameFolder tells whether two entries of a Windows PATH name one folder:
// without regard to case or a last backslash.
func sameFolder(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, `\`), strings.TrimRight(b, `\`))
}

// windowsDir is the folder of the Windows path path.
func windowsDir(path string) string {
	return path[:max(strings.LastIndexAny(path, `\/`), 0)]
}

// noUserEnv is userEnv where there is no Windows to have one.
type noUserEnv struct{}

var errNoUserEnv = errors.New("this system is not Windows")

func (noUserEnv) get(string) (value string, expand, there bool, err error) {
	return "", false, false, errNoUserEnv
}
func (noUserEnv) set(string, string, bool) error { return errNoUserEnv }
func (noUserEnv) remove(string) error            { return errNoUserEnv }
func (noUserEnv) broadcast()                     {}
