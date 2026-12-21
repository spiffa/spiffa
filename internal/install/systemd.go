package install

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spiffa/spiffa/internal/svc"
)

// The systemd user units.
const (
	serverUnit = serverJobName + ".service"
	tunnelUnit = tunnelJobName + ".service"
)

// ExitPortHeld is the exit status of spiffa serve when its port is held by a
// program it may not take over: not a Spiffa server, or the Spiffa server of
// other reviews. The server's unit is not restarted on it, as systemd would
// otherwise start it again every 2 seconds until its start limit. It is
// sysexits' EX_CONFIG: SPIFFA_PORT is to name a free port.
const ExitPortHeld = 78

// unitText is the systemd user unit that runs j.
func unitText(j job) (string, error) {
	if _, err := execProgram(j.program); err != nil {
		return "", err
	}
	run, args := j.command()
	program, err := execProgram(run)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("[Unit]\nDescription=" + j.description + "\n\n[Service]\nExecStart=" + program)
	for _, arg := range args {
		b.WriteString(" " + execArg(arg))
	}
	b.WriteString("\n")
	for _, v := range j.env {
		b.WriteString(environment(v.name, v.value))
	}
	fmt.Fprintf(&b, "Restart=always\nRestartSec=%d\n", j.restartSec)
	if j.stopSec != 0 {
		fmt.Fprintf(&b, "TimeoutStopSec=%d\n", j.stopSec)
	}
	if j.exitNoRestart != 0 {
		fmt.Fprintf(&b, "RestartPreventExitStatus=%d\n", j.exitNoRestart)
	}
	b.WriteString("\n[Install]\nWantedBy=default.target\n")
	return b.String(), nil
}

// execProgram is path as the program of a unit's ExecStart=
// (systemd.service(5)): a specifier's % doubled, and in double quotes when it
// has a space or another character systemd would read otherwise; systemd
// takes a $ in it as it is. A path with a quote, an apostrophe, a backslash
// or a control character is refused, as systemd refuses to run it.
func execProgram(path string) (string, error) {
	if strings.ContainsAny(path, "\"'\\") || strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("systemd cannot run %q: its path has a quote, an apostrophe, a backslash or a control character; install it in another folder", path)
	}
	return unitWord(path), nil
}

// execArg is arg as an argument on a unit's ExecStart= (systemd.service(5)):
// a specifier's % doubled, a variable's $ doubled, and in double quotes, with
// backslashes, quotes and control characters escaped, when it has anything
// else systemd would read otherwise.
func execArg(arg string) string {
	return unitWord(strings.ReplaceAll(arg, "$", "$$"))
}

// environment is a unit's Environment= line that sets name to value
// (systemd.exec(5)): quoted as execArg, but with $, which Environment= does
// not expand, as it is.
func environment(name, value string) string {
	return "Environment=" + unitWord(name+"="+value) + "\n"
}

// unitWord is s as one word of a unit's setting: its % doubled, and in double
// quotes, with \, " and control characters escaped, unless it has only
// letters, digits and /._-+:@=,%$.
func unitWord(s string) string {
	s = strings.ReplaceAll(s, "%", "%%")
	plain := s != ""
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		switch {
		case c == '\\' || c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, `\x%02x`, c)
		default:
			b.WriteByte(c)
		}
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("/._-+:@=,%$", c) >= 0) {
			plain = false
		}
	}
	if plain {
		return s
	}
	return `"` + b.String() + `"`
}

// systemd runs the jobs as units of this user's.
type systemd struct{ in *installer }

func (systemd) name() string { return string(svc.Systemd) }

func (systemd) check(jobs []job) error {
	for _, j := range jobs {
		if _, err := unitText(j); err != nil {
			return err
		}
	}
	return nil
}

// install writes the jobs' units, enables and starts them, and restarts
// those that run something older (Item.Restart): the server once its
// program was replaced, and a unit whose [Service] section differs from the
// one recorded. A unit rewritten with the same section, such as a new
// Description, takes the daemon-reload alone, as restarting the tunnel
// changes its address, which costs paired devices a new pairing.
func (m systemd) install(jobs []job) error {
	in := m.in
	dir := filepath.Join(in.env.ConfigHome, "systemd", "user")
	var names, restart []string
	var items []Item
	var units []svc.Service
	was := ""
	for _, j := range jobs {
		text, err := unitText(j)
		if err != nil {
			return err
		}
		name := j.name + ".service"
		names = append(names, name)
		path := filepath.Join(dir, name)
		item := Item{Kind: kindUnit, Path: path, Content: text}
		if j.name == serverJobName {
			item.Program = j.program
		}
		if earlier, ok := in.earlier(item); ok {
			item.Restart = earlier.Restart || serviceSection(earlier.Content) != serviceSection(text)
		}
		if j.name == serverJobName {
			was = in.service(item).Was
		}
		if _, err := in.file(item); err != nil {
			return err
		}
		units = append(units, in.service(item))
		if item.Restart {
			restart, items = append(restart, name), append(items, item)
		}
	}
	if err := in.systemctl(units, "daemon-reload"); err != nil {
		return err
	}
	if err := in.systemctl(units, append([]string{"enable", "--now"}, names...)...); err != nil {
		return err
	}
	if len(restart) > 0 {
		if err := in.systemctl(units, append([]string{"restart"}, restart...)...); err != nil {
			return err
		}
		for _, item := range items {
			if err := in.restarted(item); err != nil {
				return err
			}
		}
		in.say("Restarted %s, as what it runs changed.", strings.Join(restart, " and "))
	}
	in.tookAlong(serverUnit, was)
	if len(names) > 1 {
		in.say("The server (%s) and the quick tunnel (%s) run as systemd user units.", serverUnit, tunnelUnit)
	} else {
		in.say("The server runs as the systemd user unit %s.", serverUnit)
	}
	if _, err := os.Stat(in.env.Linger); err != nil {
		while, when := "you are logged in", "the machine starts"
		if in.env.WSL {
			while, when = "a WSL session is open", "WSL starts"
		}
		in.say("Linger is off for this user, so that is only while %s. `loginctl enable-linger` starts Spiffa when %s; it is a system setting, so spiffa leaves it to you.", while, when)
	}
	return nil
}

// serviceSection is the [Service] section of a unit's text, what it runs
// and how, without its header; the whole text when it has none.
func serviceSection(text string) string {
	_, section, found := strings.Cut("\n"+text, "\n[Service]\n")
	if !found {
		return text
	}
	if end := strings.Index(section, "\n["); end >= 0 {
		return section[:end]
	}
	return section
}

// stopUnits stops and disables the units among items whose files are still
// there, or that systemd has from another, and tells whether systemd is to
// read its units again. What systemd
// runs of another Spiffa's under their names it leaves as it is. Where
// systemd has no session of this user's nothing runs them: it removes the
// links by which the next log in would start them. While a server of
// systemd's answers, systemd is only out of reach, and that is an error.
func (in *installer) stopUnits(items ...Item) (reload bool, err error) {
	var names []string
	var units []svc.Service
	left := false
	for _, it := range items {
		if it.Kind != kindUnit {
			continue
		}
		unit := in.service(it)
		if _, err := os.Stat(it.Path); errors.Is(err, fs.ErrNotExist) {
			if unit.ManagersFile(in.ctx) == "" {
				continue
			}
		} else if err != nil {
			return false, err
		}
		if another, ok := errors.AsType[svc.Another](unit.Ours(in.ctx)); ok {
			in.say("Left systemd as it is: %v.", another)
			left = true
			continue
		}
		names, units = append(names, unit.Name), append(units, unit)
	}
	if len(names) == 0 {
		return !left && svc.Systemd.Session(in.ctx) == nil, nil
	}
	err = in.systemctl(units, append([]string{"disable", "--now"}, names...)...)
	if err == nil {
		in.say("Stopped and disabled %s.", strings.Join(names, " and "))
		return true, nil
	}
	noSession := svc.Systemd.Session(in.ctx)
	if noSession == nil || in.ctx.Err() != nil {
		return false, err
	}
	if in.env.ServerLog != nil && in.env.ServerLog(in.ctx) == svc.Systemd.Logs(in.env.Server.Home) {
		return false, fmt.Errorf("systemd runs the server, and cannot be reached from here to stop it: %w", noSession)
	}
	for _, name := range names {
		link := filepath.Join(in.env.ConfigHome, "systemd", "user", "default.target.wants", name)
		if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
			continue
		}
		if err := os.Remove(link); err != nil {
			return false, err
		}
	}
	in.say("Disabled %s: systemd has no session of yours here, so nothing runs them.", strings.Join(names, " and "))
	return false, nil
}

// systemctl runs systemctl --user with args for units, once each is known to
// be this Spiffa's (svc.Service.Ours). It may stop the server, which then has
// svc.StopWait.
func (in *installer) systemctl(units []svc.Service, args ...string) error {
	for _, unit := range units {
		if err := unit.Ours(in.ctx); err != nil {
			return err
		}
	}
	err := in.stopping("systemd", func() error {
		_, err := in.runFor(svc.StopWait+commandTimeout, nil, "systemctl", append([]string{"--user"}, args...)...)
		return err
	})
	if err != nil {
		return fmt.Errorf("systemd: %w", err)
	}
	return nil
}
