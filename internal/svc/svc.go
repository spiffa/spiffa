// Package svc controls the service that runs Spiffa's server: the systemd
// user unit, or the launchd agent on macOS, that spiffa install set up.
package svc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spiffa/spiffa/internal/links"
)

// Kind is the system that runs a service. spiffa serve is told it with
// --service.
type Kind string

const (
	Systemd Kind = "systemd"
	Launchd Kind = "launchd"
)

// ParseKind is the Kind named s.
func ParseKind(s string) (Kind, error) {
	switch k := Kind(s); k {
	case Systemd, Launchd:
		return k, nil
	}
	return "", fmt.Errorf("unknown service manager %q (systemd or launchd)", s)
}

// Runs is the Kind that started the process pid, whose environment getenv
// reads, as a service of its own; "" when none did. spiffa serve asks it
// without --service: a unit that Spiffa 0.2.4 or earlier wrote names none,
// and runs this program from an update on until spiffa install rewrites it.
// systemd sets SYSTEMD_EXEC_PID to the pid of the process it starts; that
// process's children inherit the variable, but have pids of their own.
func Runs(pid int, getenv func(string) string) Kind {
	if getenv("SYSTEMD_EXEC_PID") == strconv.Itoa(pid) {
		return Systemd
	}
	return ""
}

// Logs is where the output of the server goes that k runs for the Spiffa
// whose home is home: a command that shows the journal under systemd, else
// server.log in home, which the launchd agent names and which a server
// without a service writes to.
func (k Kind) Logs(home string) string {
	if k == Systemd {
		return "journalctl --user -u spiffa"
	}
	return filepath.Join(home, "server.log")
}

// Service is the service that runs a Spiffa's server.
type Service struct {
	Kind Kind
	// Name is the unit's name or the launchd agent's label.
	Name string
	// Program is the program it runs.
	Program string
	// File is the unit's file or the agent's property list.
	File string
	// Home is the home of the Spiffa whose service it is, and Standard the
	// one that the server of a file which names none has.
	Home, Standard string
	// Was is the home that File names while this Spiffa's, which wrote it,
	// was moved from there and no Spiffa is there any more; "" otherwise.
	Was string
	// NamedIn is the file that names the home, where it is not File: the
	// server's unit beside the quick tunnel's, which runs no Spiffa. That one
	// names it by itself where its command has the home's settings file for
	// cloudflared (configHome).
	NamedIn string
}

// Another is the error of an act on a service whose name the manager has for
// another Spiffa's: that one's is never touched.
type Another struct {
	// Name is the service's, File the one that the manager runs, and Home
	// the other Spiffa's, "" where File does not tell.
	Name, File, Home string
}

func (e Another) Error() string { return e.Whose() + " runs as the service " + e.Name + " here" }

// Whose names the other Spiffa.
func (e Another) Whose() string {
	if e.Home == "" {
		return "another Spiffa (" + e.File + ")"
	}
	return "the Spiffa of " + e.Home
}

// timeout bounds each systemctl and launchctl that asks something. One that
// starts or stops the service ends once that has, and gets StopWait more.
var timeout = 2 * time.Minute

// StopWait is how long the manager gives the server to stop before it kills
// it, as install writes it into the service's file: a migration of a big
// database, which takes minutes, is not cut short. A server that hangs ends by
// itself long before (spiffa serve). From macOS 26.4 on launchd gives nobody
// more than 60 seconds, whatever the file says, and log out and shutdown may
// give less: a migration that was cut begins anew with the next start.
const StopWait = 10 * time.Minute

// Start starts the service, unless it runs. A launchd agent that is not
// loaded, as after Stop, is loaded first.
func (s Service) Start(ctx context.Context) error {
	if err := s.Ours(ctx); err != nil {
		return err
	}
	if s.Kind != Launchd {
		return s.systemctl(ctx, "start")
	}
	if !s.Loaded(ctx) {
		if err := s.Load(ctx); err != nil {
			return err
		}
	}
	err := s.launchctl(ctx, "kickstart", s.Target())
	if err != nil {
		// Load starts it, and nothing says what launchctl answers then
		if pid, _ := s.PID(ctx); pid != 0 {
			return nil
		}
	}
	return err
}

// Session is an error where k has no session of this user's to run a
// service in, or cannot be reached from here: a systemd without the user's
// bus, as in a container or a shell without XDG_RUNTIME_DIR, and a Mac that
// nobody is logged in to, reached over ssh.
func (k Kind) Session(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if k == Launchd {
		return run(ctx, "launchctl", "print", domain())
	}
	return run(ctx, "systemctl", "--user", "show-environment")
}

// Ours is an Another where what the manager runs under the service's name is
// not this Spiffa's: another file than its File, as where two users' folders
// share one log-in session, or a file that names another home, as where two
// Spiffas of one user do. A name the manager does not know is this one's to
// take, unless a file of another's is there already. A quick tunnel that runs
// with this home's settings file is this one's, from whichever file. Every act
// on a service asks this first: the methods of Service here, and who runs
// systemctl or launchctl itself.
func (s Service) Ours(ctx context.Context) error {
	file := s.runs(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.HasConfig(file) {
		return nil
	}
	if file != "" && !links.Same(file, s.File) {
		return Another{Name: s.Name, File: file, Home: s.homeIn(file, "")}
	}
	if home := s.Named(); s.Home != "" && home != "" && !links.Same(home, s.Home) && (s.Was == "" || !links.Same(home, s.Was)) {
		return Another{Name: s.Name, File: s.File, Home: home}
	}
	return nil
}

// runs is the file that the manager has for the service's name, "" where it
// knows none or cannot be reached (Kind.Session).
func (s Service) runs(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, key := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=FragmentPath", s.Name), "FragmentPath"
	if s.Kind == Launchd {
		cmd, key = exec.CommandContext(ctx, "launchctl", "print", s.Target()), "path"
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return valueOf(string(out), key)
}

// valueOf is the value that a manager's answer said first has for key.
func valueOf(said, key string) string {
	for line := range strings.Lines(said) {
		if name, value, _ := strings.Cut(line, "="); strings.TrimSpace(name) == key {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// Named is the home that the service's File names: itself, or for the quick
// tunnel's the server's beside it where its own names none (NamedIn). Standard
// stands for one that names none; "" where there is no such file.
func (s Service) Named() string { return s.homeIn(s.File, s.Standard) }

// homeIn is the home that the service's file names, or the server's beside it
// (NamedIn), where standard stands for one that names none; "" where there is
// no such file.
func (s Service) homeIn(file, standard string) string {
	if home := s.configHome(file); home != "" {
		return home
	}
	if s.NamedIn != "" {
		file = filepath.Join(filepath.Dir(file), filepath.Base(s.NamedIn))
	}
	variables, err := s.Kind.Variables(file)
	if err != nil {
		return ""
	}
	return cmp.Or(variables["SPIFFA_HOME"], standard)
}

// configHome is the home whose settings file the quick tunnel's service in
// file runs cloudflared with, "" for the server's service, and for one that an
// older Spiffa wrote, which names none.
func (s Service) configHome(file string) string {
	if s.NamedIn == "" || file == "" {
		return ""
	}
	args, err := s.Kind.Arguments(file)
	i := slices.Index(args, "--config")
	if err != nil || i < 0 || i+1 == len(args) {
		return ""
	}
	return filepath.Dir(args[i+1])
}

// HasConfig tells whether the quick tunnel's service in file runs with this
// home's settings file, which no other's does.
func (s Service) HasConfig(file string) bool {
	home := s.configHome(file)
	return home != "" && s.Home != "" && links.Same(home, s.Home)
}

// ManagersFile is the file that the manager has for the service's name, whose
// ever it is; "" for none.
func (s Service) ManagersFile(ctx context.Context) string { return s.runs(ctx) }

// Loaded tells whether launchd has the agent.
func (s Service) Loaded(ctx context.Context) bool {
	return s.launchctl(ctx, "print", s.Target()) == nil
}

// Load has launchd take the agent from its File, which starts it.
func (s Service) Load(ctx context.Context) error {
	if err := s.Ours(ctx); err != nil {
		return err
	}
	return s.launchctl(ctx, "bootstrap", domain(), s.File)
}

// unloadWait is how long Stop waits for an agent that launchd was told to
// unload and that still ends: bootout says it is in progress, and launchd
// refuses to load the agent again until then. launchd kills what has not
// ended after StopWait.
const unloadWait = StopWait + 10*time.Second

// loadWait is how long Reload tries to load an agent that was unloaded just
// now, should launchd still refuse it. One that it refuses for good, as it
// does what the user turned off in the system's settings, is told soon.
var loadWait = 10 * time.Second

// Reload has launchd take the agent's File as it is now: it unloads the
// agent, which stops it, and loads it.
func (s Service) Reload(ctx context.Context) error {
	if err := s.Stop(ctx); err != nil {
		return err
	}
	for until := time.Now().Add(loadWait); ; {
		err := s.Load(ctx)
		if err == nil || time.Now().After(until) {
			return err
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
}

// pause waits a moment, or less when ctx ends.
func pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond):
		return nil
	}
}

// The states of a service that does not run the server (State).
var (
	// ErrStopped is a service that was stopped, or never started.
	ErrStopped = errors.New("it is stopped")
	// ErrFailing is a service whose program ends: the manager gave it up, or
	// starts it again and again.
	ErrFailing = errors.New("it failed")
)

// State is how the service is, in its manager's word, such as "active". One
// that does not run is an error: ErrStopped, ErrFailing, which its log tells
// more of, or a service its manager does not know.
func (s Service) State(ctx context.Context) (string, error) {
	if err := s.Ours(ctx); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if s.Kind == Launchd {
		out, err := exec.CommandContext(ctx, "launchctl", "print", s.Target()).Output()
		if err != nil {
			return "", ErrStopped // not loaded, as after Stop
		}
		return launchdState(string(out))
	}
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=LoadState,ActiveState,SubState", s.Name).Output()
	if err != nil {
		return "", fmt.Errorf("systemctl --user show %s: %w", s.Name, err)
	}
	return systemdState(string(out))
}

// systemdState is State from what systemctl show says. While systemd waits
// to start a service again that ended, it calls that activating, as one
// that starts for the first time.
func systemdState(said string) (string, error) {
	is := map[string]string{}
	for line := range strings.Lines(said) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		is[name] = value
	}
	switch {
	case is["LoadState"] != "loaded":
		return "", fmt.Errorf("systemd does not run it (%s)", is["LoadState"])
	case is["ActiveState"] == "failed":
		return "", ErrFailing
	case strings.HasPrefix(is["SubState"], "auto-restart"):
		return "", fmt.Errorf("%w, and systemd starts it again and again", ErrFailing)
	case is["ActiveState"] == "inactive":
		return "", ErrStopped
	}
	return is["ActiveState"], nil
}

// launchdState is State from what launchctl print says of an agent: its
// state is running while its program runs, and its last exit code is that of
// the one before, 0 of one that ended because it was asked to.
func launchdState(said string) (string, error) {
	is := map[string]string{}
	for line := range strings.Lines(said) {
		name, value, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if _, before := is[name]; ok && !before { // the agent's own come first
			is[name] = value
		}
	}
	code := is["last exit code"]
	switch {
	case is["state"] == "running":
		return "running", nil
	case code == "" || code == "0" || code == "(never exited)":
		return "", ErrStopped
	}
	return "", fmt.Errorf("%w (exit code %s), and launchd starts it again and again", ErrFailing, code)
}

// PID is the process that the manager runs for the service, 0 for none. It is
// an error where the manager cannot be asked.
func (s Service) PID(ctx context.Context) (int, error) {
	if err := s.Kind.Session(ctx); err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, key := exec.CommandContext(ctx, "systemctl", "--user", "show", "--property=MainPID", s.Name), "MainPID"
	if s.Kind == Launchd {
		cmd, key = exec.CommandContext(ctx, "launchctl", "print", s.Target()), "pid"
	}
	out, err := cmd.Output()
	if err != nil && s.Kind == Launchd {
		return 0, ctx.Err() // it has no such agent
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(cmp.Or(valueOf(string(out), key), "0"))
}

// Restart stops the service, if it runs, and starts it.
func (s Service) Restart(ctx context.Context) error {
	if err := s.Ours(ctx); err != nil {
		return err
	}
	if s.Kind != Launchd {
		return s.systemctl(ctx, "restart")
	}
	if s.launchctl(ctx, "kickstart", "-k", s.Target()) == nil {
		return nil
	}
	// not loaded, as after Stop; else Start tells what is wrong
	return s.Start(ctx)
}

// Stop stops the service, if it runs, until Start or the next log in: a
// launchd agent is unloaded, as launchd would start it again otherwise.
func (s Service) Stop(ctx context.Context) error {
	if err := s.Ours(ctx); err != nil {
		return err
	}
	if s.Kind != Launchd {
		return s.systemctl(ctx, "stop")
	}
	err := s.launchctl(ctx, "bootout", s.Target())
	// it was not loaded, or may still end
	for until := time.Now().Add(unloadWait); s.Loaded(ctx); {
		if time.Now().After(until) {
			return cmp.Or(err, errors.New("launchd does not unload "+s.Name))
		}
		if err := pause(ctx); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Logs is where the server's output goes (Kind.Logs).
func (s Service) Logs(home string) string {
	return s.Kind.Logs(home)
}

// domain is launchd's domain of this user's log-in session.
func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// Target is the launchd agent as launchctl names it.
func (s Service) Target() string { return domain() + "/" + s.Name }

func (s Service) systemctl(ctx context.Context, verb string) error {
	return run(ctx, "systemctl", "--user", verb, s.Name)
}

func (s Service) launchctl(ctx context.Context, args ...string) error {
	return run(ctx, "launchctl", args...)
}

// run runs a program; a failure reads as its output.
func run(ctx context.Context, program string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, StopWait+timeout)
	defer cancel()
	if out, err := exec.CommandContext(ctx, program, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w: %s", program, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
